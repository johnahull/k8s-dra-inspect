package check

import (
	"fmt"
	"math"
	"strings"
	"time"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

func capacityPolicyFinding(c resourcev1.ResourceClaim, r resourcev1.DeviceRequestAllocationResult, ref model.AllocationDevice, name resourcev1.QualifiedName, value resource.Quantity) *finding {
	var requirements *resourcev1.CapacityRequirements
	known := false
	for _, req := range c.Spec.Devices.Requests {
		if req.Name == r.Request && req.Exactly != nil {
			requirements, known = req.Exactly.Capacity, true
		}
		for _, sub := range req.FirstAvailable {
			if r.Request == req.Name+"/"+sub.Name {
				requirements, known = sub.Capacity, true
			}
		}
	}
	var requested *resource.Quantity
	if requirements != nil {
		for key, q := range requirements.Requests {
			if resolved, ok := resolveKey(ref.Device.Capacity, r.Driver, string(key)); ok && resolved == name {
				v := q.DeepCopy()
				requested = &v
			}
		}
	}
	pub := ref.Device.Capacity[name]
	// Snapshots do not record the fractional-capacity feature gate.
	integer := capacityPolicyMode(pub, requested, known, value.DeepCopy(), false)
	milli := capacityPolicyMode(pub, requested, known, value.DeepCopy(), true)
	if integer == "" || milli == "" {
		return nil
	}
	verdict := "conflicts with current policy"
	if strings.Contains(integer, "comparison unavailable") || strings.Contains(milli, "comparison unavailable") {
		verdict = "current policy comparison unavailable"
	}
	comparison := integer
	if milli != integer {
		comparison += "; milli mode: " + milli
	}
	allocated, created, slice := "unavailable", "unavailable", "unavailable"
	chronology := ""
	if a := c.Status.Allocation; a != nil && a.AllocationTimestamp != nil && !a.AllocationTimestamp.IsZero() {
		allocated = a.AllocationTimestamp.Time.UTC().Format(time.RFC3339Nano)
	}
	if ref.Slice != nil {
		slice = fmt.Sprintf("%s pool generation %d", ref.Slice.Name, ref.Slice.Spec.Pool.Generation)
		if !ref.Slice.CreationTimestamp.IsZero() {
			created = ref.Slice.CreationTimestamp.Time.UTC().Format(time.RFC3339Nano)
			if a := c.Status.Allocation; a != nil && a.AllocationTimestamp != nil && !a.AllocationTimestamp.IsZero() && a.AllocationTimestamp.Before(&ref.Slice.CreationTimestamp) {
				chronology = "; allocation predates current slice creation"
			}
		}
	}
	return &finding{status: model.StatusWarn, kind: model.KindCapacityPolicy, head: fmt.Sprintf("%s recorded %s: %s", name, value.String(), comparison), items: []string{fmt.Sprintf("slice %s; allocated %s; slice created %s%s", slice, allocated, created, chronology)}, reason: fmt.Sprintf("claim %s/%s request %s device %s capacity %s recorded %s %s: %s; slice %s; allocationTimestamp %s; slice CreationTimestamp %s%s; historical policy unknown", c.Namespace, c.Name, r.Request, devName(r), name, value.String(), verdict, comparison, slice, allocated, created, chronology)}
}

// An empty result means this mode explains both consumption and policy membership.
func capacityPolicyMode(pub resourcev1.DeviceCapacity, requested *resource.Quantity, known bool, recorded resource.Quantity, fractional bool) string {
	p := pub.RequestPolicy.DeepCopy()
	var problems []string
	if known {
		expected := pub.Value.DeepCopy()
		available := true
		if requested == nil {
			if p != nil && p.Default != nil {
				expected = p.Default.DeepCopy()
			}
		} else {
			expected = requested.DeepCopy()
			if p != nil && p.ValidRange != nil {
				expected, _, available = capacityPolicyRange(expected, p.ValidRange, fractional)
			} else if p != nil && len(p.ValidValues) > 0 {
				var best *resource.Quantity
				for _, q := range p.ValidValues {
					if q.Cmp(*requested) >= 0 && (best == nil || q.Cmp(*best) < 0) {
						v := q.DeepCopy()
						best = &v
					}
				}
				if best != nil {
					expected = best.DeepCopy()
				}
			}
		}
		if !available {
			problems = append(problems, "current expected consumption comparison unavailable (unsafe range arithmetic)")
		} else if recorded.Cmp(expected) != 0 {
			problems = append(problems, "current expected consumption "+expected.String())
		}
	}
	if p != nil && p.ValidRange != nil {
		v := p.ValidRange
		if v.Min != nil && recorded.Cmp(*v.Min) < 0 {
			problems = append(problems, "current allowed minimum "+v.Min.String())
		}
		if v.Max != nil && recorded.Cmp(*v.Max) > 0 {
			problems = append(problems, "current allowed maximum "+v.Max.String())
		}
		_, aligned, safe := capacityPolicyRange(recorded, v, fractional)
		if !safe {
			problems = append(problems, "current policy comparison unavailable (unsafe range arithmetic)")
		} else if !aligned && v.Step != nil {
			problems = append(problems, "current allowed step "+v.Step.String()+" from minimum "+v.Min.String())
		}
	} else if p != nil && len(p.ValidValues) > 0 {
		allowed, member := make([]string, 0, len(p.ValidValues)), false
		for _, q := range p.ValidValues {
			allowed = append(allowed, q.String())
			member = member || recorded.Cmp(q) == 0
		}
		if !member {
			problems = append(problems, "current allowed validValues ["+strings.Join(allowed, ", ")+"]")
		}
	}
	return strings.Join(problems, "; ")
}

// Match v0.37.2 roundUpRange/useMilli, guarding malformed bounds and overflow.
func capacityPolicyRange(q resource.Quantity, v *resourcev1.CapacityRequestPolicyRange, fractional bool) (resource.Quantity, bool, bool) {
	if q.Sign() < 0 || (v.Min != nil && v.Min.Sign() < 0) || (v.Max != nil && (v.Max.Sign() < 0 || (v.Min != nil && v.Max.Cmp(*v.Min) < 0))) || (v.Step != nil && v.Step.Sign() <= 0) {
		return q, false, false
	}
	if v.Min == nil {
		return q, true, v.Step == nil
	}
	if q.Cmp(*v.Min) < 0 {
		return v.Min.DeepCopy(), false, true
	}
	if v.Step == nil {
		return q.DeepCopy(), true, true
	}
	safeMilli := func(q resource.Quantity) bool {
		copy := q.DeepCopy()
		return copy.Cmp(*resource.NewMilliQuantity(copy.MilliValue(), copy.Format)) == 0
	}
	useMilli := fractional
	for _, bound := range []*resource.Quantity{v.Min, v.Max, v.Step} {
		if bound != nil && !safeMilli(*bound) {
			useMilli = false
		}
	}
	stepCopy := v.Step.DeepCopy()
	useMilli = useMilli && stepCopy.MilliValue() >= 1
	read := func(q resource.Quantity) (int64, bool) {
		q = q.DeepCopy()
		if useMilli {
			if !safeMilli(q) {
				return 0, false
			}
			return q.MilliValue(), true
		}
		if q.CmpInt64(math.MaxInt64) > 0 {
			return 0, false
		}
		return q.Value(), true
	}
	amount, okQ := read(q)
	min, okMin := read(*v.Min)
	step, okStep := read(*v.Step)
	if !okQ || !okMin || !okStep || amount < min || min < 0 || step <= 0 {
		return q, false, false
	}
	delta := amount - min
	n, aligned := delta/step, delta%step == 0
	if !aligned {
		n++
	}
	if n > (math.MaxInt64-min)/step {
		return q, false, false
	}
	rounded := min + n*step
	if useMilli {
		return *resource.NewMilliQuantity(rounded, v.Step.Format), aligned, true
	}
	return *resource.NewQuantity(rounded, v.Step.Format), aligned, true
}
