package analyze

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/johnahull/k8s-dra-inspect/internal/driverext"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

// PartitionAllocation retains every allocation, including independent masked shares.
type PartitionAllocation struct {
	Claim     string                                         `json:"claim"`
	Request   string                                         `json:"request,omitempty"`
	Pods      []string                                       `json:"pods,omitempty"`
	Admin     bool                                           `json:"admin"`
	Dedicated bool                                           `json:"dedicated"`
	Consumed  map[resourcev1.QualifiedName]resource.Quantity `json:"consumed,omitempty"`
}

type PartitionDevice struct {
	driverext.PartitionPublication
	Name              string                                                 `json:"name"`
	Shared            bool                                                   `json:"shared"`
	Capacity          map[resourcev1.QualifiedName]resourcev1.DeviceCapacity `json:"capacity,omitempty"`
	Allocations       []PartitionAllocation                                  `json:"allocations"`
	Taints            []DeviceTaint                                          `json:"taints,omitempty"`
	RemainingCapacity map[string]string                                      `json:"remainingCapacity,omitempty"`
}

// PartitionSlots distinguishes logical capacity from published physical instances.
type PartitionSlots struct {
	Profile string `json:"profile,omitempty"`
	Unit    string `json:"unit"`
	Total   int64  `json:"total"`
	Used    int64  `json:"used"`
	Free    *int64 `json:"free"`
	// Cells are allocation legend indexes, not hardware partition IDs.
	Cells []int `json:"cells,omitempty"`
}

type PartitionGPU struct {
	Driver            string            `json:"driver"`
	Pool              string            `json:"pool"`
	Scope             model.NodeScope   `json:"nodeScope"`
	GPU               string            `json:"gpu"`
	BDF               string            `json:"bdf,omitempty"`
	State             string            `json:"state"`
	Devices           []PartitionDevice `json:"devices"`
	Slots             []PartitionSlots  `json:"slots"`
	RemainingCounters map[string]string `json:"remainingCounters,omitempty"`
	Warnings          []string          `json:"warnings,omitempty"`
	Failures          []string          `json:"failures,omitempty"`
}

type PartitionInventory struct {
	GPUs        []PartitionGPU
	Pending     []string
	Unavailable []string
}

type partitionPool struct {
	devices  map[string]resourcev1.Device
	sets     map[string]map[string]resource.Quantity
	used     map[string]resource.Quantity
	problems []string
}

// Partitions uses only DRA objects, deliberately ignoring all adapter evidence.
func Partitions(s model.Snapshot) PartitionInventory {
	out := PartitionInventory{}
	cur, sel := model.CurrentSlices(s)
	pools := map[model.PoolKey]*partitionPool{}
	for _, sl := range cur {
		k := model.PoolKey{sl.Spec.Driver, sl.Spec.Pool.Name}
		p := pools[k]
		if p == nil {
			p = &partitionPool{devices: map[string]resourcev1.Device{}, sets: map[string]map[string]resource.Quantity{}, used: map[string]resource.Quantity{}}
			pools[k] = p
		}
		if sel[k].Incomplete || sel[k].Invalid {
			p.problems = append(p.problems, "pool is incomplete or invalid")
		}
		for _, cs := range sl.Spec.SharedCounters {
			if _, ok := p.sets[cs.Name]; ok {
				p.problems = append(p.problems, "duplicate counter set "+cs.Name)
			}
			p.sets[cs.Name] = map[string]resource.Quantity{}
			for n, c := range cs.Counters {
				p.sets[cs.Name][n] = c.Value
			}
		}
		for _, d := range sl.Spec.Devices {
			p.devices[d.Name] = d
		}
	}
	for _, p := range pools {
		for _, d := range p.devices {
			consumedSets := map[string]bool{}
			for _, cc := range d.ConsumesCounters {
				if consumedSets[cc.CounterSet] {
					p.problems = append(p.problems, "duplicate counter consumption "+d.Name+"/"+cc.CounterSet)
				}
				consumedSets[cc.CounterSet] = true
				if len(cc.Counters) == 0 {
					p.problems = append(p.problems, "empty counter consumption "+cc.CounterSet)
				}
				for n, c := range cc.Counters {
					v, ok := p.sets[cc.CounterSet][n]
					if !ok || v.Sign() < 0 || c.Value.Sign() < 0 {
						p.problems = append(p.problems, "invalid counter reference "+cc.CounterSet+"/"+n)
					}
				}
				if len(p.sets[cc.CounterSet]) == 0 {
					p.problems = append(p.problems, "missing counter set "+cc.CounterSet)
				}
			}
		}
	}
	for _, key := range []string{"resourceslices", "resourceclaims", "pods", "devicetaintrules"} {
		if s.Collection[key].State != model.StateOK {
			out.Unavailable = append(out.Unavailable, key+": "+s.Collection[key].Reason+" (not fully collected)")
		}
	}
	_, coverage := model.DeviceUsage(s, nil)
	if !coverage.Available {
		out.Unavailable = append(out.Unavailable, coverage.Reason)
	}
	data := FromModel(s)
	users, _ := ClaimPodNames(s)
	claimMap := MapClaims(data.Pods, data.NamespaceClaims())
	for _, m := range claimMap.Missing {
		out.Pending = append(out.Pending, m.Pod.Namespace+"/"+m.Pod.Name+" claim "+m.PodClaim+": "+m.Reason)
	}
	allocations := map[model.DeviceKey][]PartitionAllocation{}
	seen := map[model.DeviceKey]bool{}
	for _, c := range data.ResourceClaims {
		if c.Status.Allocation == nil || len(c.Status.Allocation.Devices.Results) == 0 {
			out.Pending = append(out.Pending, c.Namespace+"/"+c.Name+": unallocated")
			continue
		}
		masked := c.Namespace == "" && c.Name == "allocated outside namespace"
		for _, r := range c.Status.Allocation.Devices.Results {
			a := PartitionAllocation{Claim: c.Namespace + "/" + c.Name, Request: r.Request, Admin: r.AdminAccess != nil && *r.AdminAccess, Dedicated: r.ShareID == nil, Consumed: r.ConsumedCapacity}
			if masked {
				a.Claim = "allocated outside namespace"
				a.Request = ""
			} else {
				for _, pod := range users[a.Claim] {
					a.Pods = append(a.Pods, c.Namespace+"/"+pod)
				}
			}
			k := model.DeviceKey{Driver: r.Driver, Pool: r.Pool, Device: r.Device}
			allocations[k] = append(allocations[k], a)
			if a.Admin {
				continue
			}
			p := pools[model.PoolKey{r.Driver, r.Pool}]
			if p == nil {
				out.Unavailable = append(out.Unavailable, "unresolved allocation "+r.Driver+"/"+r.Pool+"/"+r.Device)
				continue
			}
			d, ok := p.devices[r.Device]
			if !ok {
				p.problems = append(p.problems, "unresolved allocation "+r.Device)
				out.Unavailable = append(out.Unavailable, "unresolved allocation "+r.Driver+"/"+r.Pool+"/"+r.Device)
				continue
			}
			if seen[k] {
				continue
			}
			seen[k] = true
			for _, cc := range d.ConsumesCounters {
				for n, c := range cc.Counters {
					key := cc.CounterSet + "/" + n
					v := p.used[key]
					v.Add(c.Value)
					p.used[key] = v
				}
			}
		}
	}
	groups := map[string]*PartitionGPU{}
	for _, sl := range cur {
		for _, d := range sl.Spec.Devices {
			pub, supported, err := driverext.DecodePartitionPublication(sl.Spec.Driver, d)
			if !supported {
				continue
			}
			scope := model.ScopeOf(&sl, &d)
			raw, _ := json.Marshal(scope)
			key := sl.Spec.Driver + "/" + sl.Spec.Pool.Name + "/" + string(raw) + "/" + pub.GPU
			g := groups[key]
			if g == nil {
				g = &PartitionGPU{Driver: sl.Spec.Driver, Pool: sl.Spec.Pool.Name, Scope: scope, GPU: pub.GPU, BDF: pub.BDF, State: "unallocated", Devices: []PartitionDevice{}, Slots: []PartitionSlots{}}
				groups[key] = g
			}
			if err != nil {
				g.Warnings = append(g.Warnings, d.Name+": "+err.Error())
			}
			if pub.BDF != "" {
				if g.BDF != "" && g.BDF != pub.BDF {
					g.Warnings = append(g.Warnings, "conflicting GPU BDFs")
				}
				g.BDF = pub.BDF
			}
			a := allocations[model.DeviceKey{Driver: sl.Spec.Driver, Pool: sl.Spec.Pool.Name, Device: d.Name}]
			for _, v := range a {
				if !v.Admin {
					g.State = "allocated"
				}
			}
			g.Devices = append(g.Devices, PartitionDevice{PartitionPublication: pub, Name: d.Name, Shared: d.AllowMultipleAllocations != nil && *d.AllowMultipleAllocations, Capacity: d.Capacity, Allocations: a, Taints: TaintsOf(DeviceRef{Slice: &sl, Device: &d}, data.DeviceTaintRules)})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		g := groups[key]
		p := pools[model.PoolKey{g.Driver, g.Pool}]
		g.Warnings = append(g.Warnings, p.problems...)
		if s.Collection["resourceslices"].State != model.StateOK {
			g.Warnings = append(g.Warnings, "ResourceSlice collection incomplete")
		}
		if !coverage.Available {
			g.Warnings = append(g.Warnings, "allocation coverage incomplete")
			if g.State == "unallocated" {
				g.State = "unknown"
			}
		}
		slices.SortFunc(g.Devices, func(a, b PartitionDevice) int { return strings.Compare(a.Name, b.Name) })
		for i := range g.Devices {
			slices.SortStableFunc(g.Devices[i].Allocations, func(a, b PartitionAllocation) int {
				return strings.Compare(a.Claim+"/"+a.Request, b.Claim+"/"+b.Request)
			})
		}
		summarizePartitionGPU(g, p)
		g.Warnings = slices.Compact(slices.Sorted(slices.Values(g.Warnings)))
		if len(g.Warnings) > 0 || len(g.Failures) > 0 {
			for i := range g.Devices {
				g.Devices[i].RemainingCapacity = nil
			}
			for i := range g.Slots {
				g.Slots[i].Free = nil
				g.Slots[i].Cells = nil
			}
			g.RemainingCounters = nil
			if len(g.Warnings) > 0 {
				out.Unavailable = append(out.Unavailable, g.GPU+": "+strings.Join(g.Warnings, "; "))
			}
		}
		out.GPUs = append(out.GPUs, *g)
	}
	slices.Sort(out.Pending)
	out.Unavailable = slices.Compact(slices.Sorted(slices.Values(out.Unavailable)))
	return out
}

func summarizePartitionGPU(g *PartitionGPU, p *partitionPool) {
	profiles := map[string]bool{}
	whole, child := false, false
	instance := PartitionSlots{Unit: "instances"}
	dynamic := false
	instances := map[string]bool{}
	counterSets := map[string]bool{}
	for di := range g.Devices {
		d := &g.Devices[di]
		dev := p.devices[d.Name]
		ordinary, dedicated := 0, false
		for _, a := range d.Allocations {
			if !a.Admin {
				ordinary++
				dedicated = dedicated || a.Dedicated
			}
		}
		if ordinary > 0 {
			if d.Kind == "whole" {
				whole = true
			} else {
				child = true
			}
		}
		for _, cc := range dev.ConsumesCounters {
			counterSets[cc.CounterSet] = true
		}
		if ordinary > 1 && (!d.Shared || dedicated) {
			g.Failures = append(g.Failures, d.Name+": conflicting exclusive allocations")
		}
		if (d.Kind == "instance" || d.Kind == "dynamic") && d.Shared && ordinary > 0 && !dedicated {
			partitionSharedCapacity(g, d)
		}
		switch d.Kind {
		case "amd-synthetic":
			if ordinary > 0 {
				profiles[d.Profile] = true
			}
			cap, ok := dev.Capacity["partitions"]
			if !ok {
				cap, ok = dev.Capacity[resourcev1.QualifiedName(g.Driver+"/partitions")]
			}
			total, integer := cap.Value.AsInt64()
			if !ok || !integer || total <= 0 {
				g.Warnings = append(g.Warnings, d.Name+": missing positive integer partitions capacity")
				continue
			}
			if ordinary == 0 {
				continue
			}
			slot := PartitionSlots{Unit: "partitions", Profile: d.Profile, Total: total}
			legend := 0
			for _, a := range d.Allocations {
				if a.Admin {
					continue
				}
				legend++
				if a.Dedicated {
					slot.Used = total
					if total <= 32 {
						slot.Cells = make([]int, int(total))
						for i := range slot.Cells {
							slot.Cells[i] = legend
						}
					}
					break
				}
				q, found := a.Consumed["partitions"]
				if !found {
					q, found = a.Consumed[resourcev1.QualifiedName(g.Driver+"/partitions")]
				}
				n, valid := q.AsInt64()
				if !found || !valid || n <= 0 {
					g.Warnings = append(g.Warnings, d.Name+": unknown partition consumption")
					continue
				}
				if n > math.MaxInt64-slot.Used {
					g.Warnings = append(g.Warnings, d.Name+": partition consumption overflows")
					continue
				}
				slot.Used += n
				if total <= 32 && n <= 32 {
					for range n {
						slot.Cells = append(slot.Cells, legend)
					}
				}
			}
			if dedicated && ordinary > 1 {
				g.Failures = append(g.Failures, d.Name+": conflicting dedicated allocations")
			}
			free := total - slot.Used
			slot.Free = &free
			if free < 0 {
				g.Failures = append(g.Failures, d.Name+": over capacity")
			}
			if total <= 32 && free >= 0 {
				for range free {
					slot.Cells = append(slot.Cells, 0)
				}
			}
			g.Slots = append(g.Slots, slot)
		case "instance":
			if d.InstanceUUID != "" {
				id := strings.ToLower(d.InstanceUUID)
				if instances[id] {
					g.Warnings = append(g.Warnings, "duplicate concrete MIG UUID "+d.InstanceUUID)
					continue
				}
				instances[id] = true
			}
			instance.Total++
			if ordinary > 0 {
				instance.Used++
			}
			if dedicated && ordinary > 1 {
				g.Failures = append(g.Failures, d.Name+": conflicting dedicated allocations")
			}
		case "dynamic":
			dynamic = true
		}
	}
	if len(profiles) > 1 {
		g.Failures = append(g.Failures, "conflicting allocated profiles")
	}
	if whole && child {
		g.Failures = append(g.Failures, "whole GPU and child allocations conflict")
	}
	if instance.Total > 0 {
		free := instance.Total - instance.Used
		if whole {
			free = 0
		}
		instance.Free = &free
		g.Slots = append(g.Slots, instance)
	}
	if dynamic {
		g.RemainingCounters = map[string]string{}
		for set := range counterSets {
			for n, total := range p.sets[set] {
				key := set + "/" + n
				remaining := total.DeepCopy()
				remaining.Sub(p.used[key])
				if remaining.Sign() < 0 {
					g.Failures = append(g.Failures, "counter over capacity "+key)
				}
				g.RemainingCounters[key] = remaining.String()
			}
		}
	}
	if whole && len(g.Slots) == 0 && !dynamic {
		zero := int64(0)
		g.Slots = append(g.Slots, PartitionSlots{Unit: "whole GPUs", Total: 1, Used: 1, Free: &zero})
	}
	if g.State == "unallocated" && instance.Total == 0 && !dynamic {
		synthetic := false
		for _, d := range g.Devices {
			synthetic = synthetic || d.Kind == "amd-synthetic"
		}
		if !synthetic {
			one := int64(1)
			g.Slots = append(g.Slots, PartitionSlots{Unit: "whole GPUs", Total: 1, Free: &one})
		}
	}
}

// Shared capacity is consumed per allocation; physical counters are charged elsewhere once per device.
func partitionSharedCapacity(g *PartitionGPU, d *PartitionDevice) {
	d.RemainingCapacity = map[string]string{}
	if len(d.Capacity) == 0 {
		g.Warnings = append(g.Warnings, d.Name+": missing share capacity")
	}
	for name, cap := range d.Capacity {
		used := resource.Quantity{}
		valid := cap.Value.Sign() >= 0
		for _, a := range d.Allocations {
			if a.Admin {
				continue
			}
			q, ok := partitionConsumed(a.Consumed, g.Driver, string(name))
			if !ok || q.Sign() < 0 {
				valid = false
				continue
			}
			used.Add(q)
		}
		if !valid {
			g.Warnings = append(g.Warnings, d.Name+": unknown share consumption")
			continue
		}
		remaining := cap.Value.DeepCopy()
		remaining.Sub(used)
		d.RemainingCapacity[string(name)] = remaining.String()
		if remaining.Sign() < 0 {
			g.Failures = append(g.Failures, d.Name+": share capacity exceeded")
		}
	}
}

func partitionConsumed(consumed map[resourcev1.QualifiedName]resource.Quantity, driver, name string) (resource.Quantity, bool) {
	if q, ok := consumed[resourcev1.QualifiedName(name)]; ok {
		return q, true
	}
	if domain, bare, qualified := strings.Cut(name, "/"); qualified {
		if domain == driver {
			q, ok := consumed[resourcev1.QualifiedName(bare)]
			return q, ok
		}
	} else {
		q, ok := consumed[resourcev1.QualifiedName(driver+"/"+name)]
		return q, ok
	}
	return resource.Quantity{}, false
}

// PartitionSummary is the same concise accounting used by table and text.
func PartitionSummary(g PartitionGPU) string {
	var parts []string
	for _, d := range g.Devices {
		for _, k := range slices.Sorted(maps.Keys(d.RemainingCapacity)) {
			parts = append(parts, d.Name+" consumable "+k+" remaining "+d.RemainingCapacity[k])
		}
	}
	for _, s := range g.Slots {
		free := "unknown"
		if s.Free != nil {
			free = fmt.Sprint(*s.Free)
		}
		parts = append(parts, fmt.Sprintf("%s %s: allocated %d / %d, free %s", s.Profile, s.Unit, s.Used, s.Total, free))
	}
	if len(g.RemainingCounters) > 0 {
		for _, k := range slices.Sorted(maps.Keys(g.RemainingCounters)) {
			parts = append(parts, k+" remaining "+g.RemainingCounters[k])
		}
	}
	if len(parts) == 0 {
		return g.State + "; fixed slots N/A"
	}
	return strings.TrimSpace(strings.Join(parts, "; "))
}
