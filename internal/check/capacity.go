package check

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

type capDevice struct {
	kinds    map[string]bool
	complete bool
	ref      model.AllocationDevice
	consumed map[resourcev1.QualifiedName]*resource.Quantity
	by       map[string]bool
	fs       []finding
}

// Capacity reports whole-device allocations and verifies recorded consumable capacity: each consumed value
// must be published by the device and fit within it, as must the per-device
// sum over every allocated claim. Of the device's requestPolicy only
// validRange min and max are checked; step, validValues and default are
// NOT validated, nor are claim capacity requests (only what the allocation
// recorded as consumed).
func Capacity() Check {
	return func(_ context.Context, snap model.Snapshot) []model.Result {
		if r, ok := Need(snap, NameCapacity, "resourceslices"); ok {
			return r
		}
		if r, ok := needAllocations(snap, NameCapacity); ok {
			return r
		}
		idx := model.NewAllocationDeviceIndex(snap)
		devs := map[string]*capDevice{}
		for _, c := range allocated(snap) {
			for _, r := range c.Status.Allocation.Devices.Results {
				if len(r.ConsumedCapacity) == 0 && r.AdminAccess != nil && *r.AdminAccess {
					continue
				}
				key := devName(r)
				d := devs[key]
				if d == nil {
					d = &capDevice{ref: idx.Resolve(r.Driver, r.Pool, r.Device), consumed: map[resourcev1.QualifiedName]*resource.Quantity{}, by: map[string]bool{}, kinds: map[string]bool{}, complete: true}
					devs[key] = d
					switch d.ref.State {
					case model.DeviceMissing:
						d.fs = append(d.fs, finding{status: model.StatusFail, kind: model.KindMissingDevice, reason: fmt.Sprintf("allocated device %s is not in any ResourceSlice", key)})
					case model.DeviceStale:
						d.fs = append(d.fs, finding{status: model.StatusWarn, kind: model.KindStaleDevice, reason: fmt.Sprintf("allocated device %s is only in a stale generation of its pool", key)})
					}
				}
				d.by[c.Namespace+"/"+c.Name] = true
				if len(r.ConsumedCapacity) == 0 {
					kind := "unknown"
					switch {
					case d.ref.State != model.DeviceCurrent:
						d.complete = false
					case d.ref.Device.AllowMultipleAllocations != nil && *d.ref.Device.AllowMultipleAllocations:
						kind = "shared"
						if len(d.ref.Device.Capacity) > 0 {
							d.complete = false
							d.fs = append(d.fs, finding{status: model.StatusWarn, kind: model.KindCapacity, reason: fmt.Sprintf("claim %s/%s: consumption not recorded for shareable device %s; numeric totals cover recorded consumption only", c.Namespace, c.Name, key)})
						}
					case r.ShareID != nil:
						d.complete = false
						d.fs = append(d.fs, finding{status: model.StatusWarn, kind: model.KindInvalid, reason: fmt.Sprintf("claim %s/%s has a share ID but %s is not published as shareable; allocation type is unknown", c.Namespace, c.Name, key)})
					default:
						kind = "whole-device"
					}
					d.kinds[kind] = true
					continue
				}
				d.kinds["consumable"] = true
				if d.ref.State == model.DeviceMissing {
					continue
				}
				for _, name := range slices.Sorted(maps.Keys(r.ConsumedCapacity)) {
					v := r.ConsumedCapacity[name]
					k, ok := resolveKey(d.ref.Device.Capacity, r.Driver, string(name))
					if !ok {
						d.fs = append(d.fs, finding{status: model.StatusFail, kind: model.KindCapacity, reason: fmt.Sprintf("consumed capacity %s is not published by %s", name, key)})
						continue
					}
					pub := d.ref.Device.Capacity[k]
					if v.Cmp(pub.Value) > 0 {
						d.fs = append(d.fs, finding{status: model.StatusFail, kind: model.KindCapacity, reason: fmt.Sprintf("claim %s/%s consumes %s of %s, more than the published %s", c.Namespace, c.Name, v.String(), k, pub.Value.String())})
					}
					if p := pub.RequestPolicy; p != nil && p.ValidRange != nil {
						if m := p.ValidRange.Min; m != nil && v.Cmp(*m) < 0 {
							d.fs = append(d.fs, finding{status: model.StatusFail, kind: model.KindCapacity, reason: fmt.Sprintf("claim %s/%s consumes %s of %s, below the policy minimum %s", c.Namespace, c.Name, v.String(), k, m.String())})
						}
						if m := p.ValidRange.Max; m != nil && v.Cmp(*m) > 0 {
							d.fs = append(d.fs, finding{status: model.StatusFail, kind: model.KindCapacity, reason: fmt.Sprintf("claim %s/%s consumes %s of %s, above the policy maximum %s", c.Namespace, c.Name, v.String(), k, m.String())})
						}
					}
					if d.consumed[k] == nil {
						d.consumed[k] = &resource.Quantity{Format: v.Format}
					}
					d.consumed[k].Add(v)
				}
			}
		}
		if len(devs) == 0 {
			return single(NameCapacity, model.StatusPass, "", "no device allocations to check")
		}
		out := make([]model.Result, 0, len(devs))
		for _, key := range slices.Sorted(maps.Keys(devs)) {
			d := devs[key]
			caps := map[string]map[string]string{}
			for k, used := range d.consumed {
				pub := d.ref.Device.Capacity[k].Value
				rem := pub.DeepCopy()
				rem.Sub(*used)
				caps[string(k)] = map[string]string{"published": pub.String(), "consumed": used.String(), "remaining": rem.String()}
				if used.Cmp(pub) > 0 {
					d.fs = append(d.fs, finding{status: model.StatusFail, kind: model.KindCapacity, reason: fmt.Sprintf("total consumed %s of %s exceeds the published %s", used.String(), k, pub.String())})
				}
			}
			var sum []string
			for _, n := range slices.Sorted(maps.Keys(caps)) {
				sum = append(sum, fmt.Sprintf("%s %s/%s", n, caps[n]["consumed"], caps[n]["published"]))
			}
			kind := "unknown"
			if d.kinds["consumable"] {
				kind = "consumable"
			} else if len(d.kinds) == 1 {
				for k := range d.kinds {
					kind = k
				}
			}
			if len(d.kinds) > 1 && (d.kinds["whole-device"] || d.kinds["unknown"]) {
				kind = "unknown"
				d.complete = false
				d.fs = append(d.fs, finding{status: model.StatusWarn, kind: model.KindInvalid, reason: "inconsistent allocation records; allocation type is unknown"})
			}
			summary := strings.Join(sum, ", ")
			if summary == "" {
				switch kind {
				case "whole-device":
					summary = "whole device allocated (non-shareable)"
				case "shared":
					summary = "shared device allocated (no recorded consumable quantities)"
				default:
					summary = "device allocated (allocation type unknown)"
				}
			}
			det := map[string]any{"summary": summary, "allocationType": kind, "accountingComplete": d.complete, "capacities": caps, "allocatedBy": nonNil(slices.Sorted(maps.Keys(d.by)))}
			st := worst(d.fs)
			res := model.Result{Check: NameCapacity, Status: st, Subject: key, Details: det}
			if st != model.StatusPass {
				det["reason"] = reasons(d.fs)
				res.Findings = findingsOf(d.fs)
			}
			out = append(out, res)
		}
		return out
	}
}
