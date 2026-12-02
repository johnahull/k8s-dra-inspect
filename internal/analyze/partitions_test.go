package analyze

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
)

func TestPartitionAccounting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*model.Snapshot)
		free    int64
		unknown bool
	}{
		{"four of eight", func(*model.Snapshot) {}, 4, false},
		{"dedicated on shareable", func(s *model.Snapshot) { s.ResourceClaims[0].Status.Allocation.Devices.Results[0].ShareID = nil }, 0, false},
		{"empty consumption", func(s *model.Snapshot) {
			s.ResourceClaims[0].Status.Allocation.Devices.Results[0].ConsumedCapacity = nil
		}, 0, true},
		{"fractional", func(s *model.Snapshot) {
			s.ResourceClaims[0].Status.Allocation.Devices.Results[0].ConsumedCapacity["partitions"] = resource.MustParse("0.5")
		}, 0, true},
		{"over capacity", func(s *model.Snapshot) {
			s.ResourceClaims[0].Status.Allocation.Devices.Results[0].ConsumedCapacity["partitions"] = resource.MustParse("9")
		}, 0, true},
		{"incomplete", func(s *model.Snapshot) { s.ResourceSlices[0].Spec.Pool.ResourceSliceCount = 2 }, 0, true},
		{"missing allocation", func(s *model.Snapshot) {
			r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
			r.Device = "missing"
			s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
		}, 0, true},
		{"missing global coverage", func(s *model.Snapshot) { s.Namespace = "demo"; delete(s.Collection, "globalallocations") }, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testutil.PartitionFixture()
			tc.change(&s)
			inv := Partitions(s)
			g := inv.GPUs[0]
			if len(g.Slots) != 1 {
				t.Fatalf("slots %#v", g)
			}
			f := g.Slots[0].Free
			if (f == nil) != tc.unknown || f != nil && *f != tc.free {
				t.Fatalf("free %v want %d unknown %t: %#v", f, tc.free, tc.unknown, g)
			}
			if tc.unknown && len(inv.Unavailable) == 0 && len(g.Failures) == 0 {
				t.Fatal("missing unavailable")
			}
		})
	}
}

func TestPartitionMaskedSharesAndCounters(t *testing.T) {
	s := testutil.PartitionFixture()
	s.Namespace = "demo"
	r := s.ResourceClaims[0].Status.Allocation.DeepCopy()
	r.Devices.Results[0].ConsumedCapacity["partitions"] = resource.MustParse("1")
	s.GlobalAllocations = []resourcev1.AllocationResult{*r.DeepCopy(), *r.DeepCopy()}
	inv := Partitions(s)
	g := inv.GPUs[0]
	if g.Slots[0].Free == nil || *g.Slots[0].Free != 2 || len(g.Devices[0].Allocations) != 3 {
		t.Fatalf("masked accounting %#v", g)
	}
	raw, _ := json.Marshal(inv)
	if strings.Contains(string(raw), "share-1") {
		t.Fatal("leaked share identity")
	}
	// Repeated shared allocations consume published device counters once, not per share.
	s.ResourceSlices[1].Spec.Devices[0].AllowMultipleAllocations = ptr.To(true)
	s.ResourceSlices[1].Spec.Devices[0].Capacity = map[resourcev1.QualifiedName]resourcev1.DeviceCapacity{"shares": {Value: resource.MustParse("8")}}
	nr := r.Devices.Results[0]
	nr.Driver = "gpu.nvidia.com"
	nr.Pool = "node-b"
	nr.Device = "candidate-a"
	nr.ShareID = ptr.To(types.UID("nvidia-share"))
	nr.ConsumedCapacity = map[resourcev1.QualifiedName]resource.Quantity{"shares": resource.MustParse("2")}
	s.GlobalAllocations = append(s.GlobalAllocations, resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{Results: []resourcev1.DeviceRequestAllocationResult{nr, nr}}})
	inv = Partitions(s)
	if inv.GPUs[1].RemainingCounters["gpu/memory"] != "6" {
		t.Fatalf("counters %#v", inv.GPUs[1])
	}
	nr.AdminAccess = ptr.To(true)
	nr.Device = "candidate-b"
	s.GlobalAllocations = append(s.GlobalAllocations, resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{Results: []resourcev1.DeviceRequestAllocationResult{nr}}})
	if got := Partitions(s).GPUs[1].RemainingCounters["gpu/memory"]; got != "6" {
		t.Fatalf("admin consumed counters %s", got)
	}
}

func TestPartitionCounterIntegrity(t *testing.T) {
	for _, test := range []string{"duplicate", "reference", "stale"} {
		t.Run(test, func(t *testing.T) {
			s := testutil.PartitionFixture()
			switch test {
			case "duplicate":
				s.ResourceSlices[1].Spec.SharedCounters = append(s.ResourceSlices[1].Spec.SharedCounters, s.ResourceSlices[1].Spec.SharedCounters[0])
			case "reference":
				s.ResourceSlices[1].Spec.Devices[0].ConsumesCounters[0].CounterSet = "missing"
			case "stale":
				old := *s.ResourceSlices[1].DeepCopy()
				s.ResourceSlices[1].Spec.Pool.Generation = 2
				s.ResourceSlices[1].Spec.Devices = nil
				s.ResourceSlices = append(s.ResourceSlices, old)
				r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
				r.Driver = "gpu.nvidia.com"
				r.Pool = "node-b"
				r.Device = "candidate-a"
				s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
			}
			inv := Partitions(s)
			if test != "stale" && len(inv.GPUs[1].RemainingCounters) > 0 {
				t.Fatal("false remaining")
			}
			if len(inv.Unavailable) == 0 {
				t.Fatal("missing unavailable")
			}
		})
	}
}

func TestPartitionAlternativesLegacyAndHost(t *testing.T) {
	s := testutil.PartitionFixture()
	s.ResourceClaims = nil
	before := Partitions(s)
	if len(before.GPUs[0].Slots) != 0 || before.GPUs[0].State != "unallocated" {
		t.Fatal("summed alternative profiles")
	}
	s.Evidence = map[string]json.RawMessage{"host": json.RawMessage(`{"invalid":true}`)}
	if !reflect.DeepEqual(before, Partitions(s)) {
		t.Fatal("host affected inventory")
	}
	legacy := Partitions(testutil.LoadFixture(t, "testdata/fixtures/xe9680"))
	if len(legacy.GPUs) == 0 {
		t.Fatal("legacy AMD missing")
	}
	kinds := map[string]bool{}
	for _, g := range legacy.GPUs {
		for _, d := range g.Devices {
			kinds[d.Kind] = true
		}
	}
	if !kinds["whole"] {
		t.Fatalf("legacy kinds %v", kinds)
	}
}

func TestPartitionStaticMIGAndShares(t *testing.T) {
	s := testutil.PartitionFixture()
	s.ResourceClaims = nil
	for i := range s.ResourceSlices[1].Spec.Devices {
		d := &s.ResourceSlices[1].Spec.Devices[i]
		d.ConsumesCounters = nil
		uuid := "MIG-00000000-0000-4000-8000-000000000002"
		if i == 1 {
			uuid = "MIG-00000000-0000-4000-8000-000000000003"
			d.Attributes["profile"] = resourcev1.DeviceAttribute{StringValue: ptr.To("2g.20gb")}
		}
		d.Attributes["uuid"] = resourcev1.DeviceAttribute{StringValue: ptr.To(uuid)}
	}
	d := &s.ResourceSlices[1].Spec.Devices[0]
	d.AllowMultipleAllocations = ptr.To(true)
	d.Capacity = map[resourcev1.QualifiedName]resourcev1.DeviceCapacity{"shares": {Value: resource.MustParse("8")}}
	s.GlobalAllocations = []resourcev1.AllocationResult{{Devices: resourcev1.DeviceAllocationResult{Results: []resourcev1.DeviceRequestAllocationResult{{Driver: "gpu.nvidia.com", Pool: "node-b", Device: d.Name, ShareID: ptr.To(types.UID("a")), ConsumedCapacity: map[resourcev1.QualifiedName]resource.Quantity{"shares": resource.MustParse("2")}}}}}}
	inv := Partitions(s)
	g := inv.GPUs[1]
	if len(g.Slots) != 1 || g.Slots[0].Total != 2 || g.Slots[0].Used != 1 || g.Slots[0].Free == nil || *g.Slots[0].Free != 1 || g.Devices[0].RemainingCapacity["shares"] != "6" {
		t.Fatalf("static %#v", g)
	}
	// Parent publication isn't another MIG instance; its own taints don't propagate.
	parent := *d.DeepCopy()
	parent.Name = "parent"
	parent.Attributes = map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{"type": {StringValue: ptr.To("gpu")}, "uuid": {StringValue: ptr.To(g.GPU)}}
	parent.Taints = []resourcev1.DeviceTaint{{Key: "example.com/blocked", Effect: resourcev1.DeviceTaintEffectNoSchedule}}
	s.ResourceSlices[1].Spec.Devices = append(s.ResourceSlices[1].Spec.Devices, parent)
	g = Partitions(s).GPUs[1]
	if g.Slots[0].Total != 2 || len(g.Devices[0].Taints) != 0 {
		t.Fatal("parent counted or taint propagated")
	}
}

func TestPartitionCellBoundAndProfiles(t *testing.T) {
	s := testutil.PartitionFixture()
	s.ResourceSlices[0].Spec.Devices[0].Capacity["partitions"] = resourcev1.DeviceCapacity{Value: resource.MustParse("64")}
	g := Partitions(s).GPUs[0]
	if len(g.Slots[0].Cells) != 0 || g.Slots[0].Free == nil || *g.Slots[0].Free != 60 {
		t.Fatal("large diagram")
	}
	r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
	r.Device = "offered-dpx"
	r.ConsumedCapacity = map[resourcev1.QualifiedName]resource.Quantity{"partitions": resource.MustParse("1")}
	s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
	g = Partitions(s).GPUs[0]
	if len(g.Failures) == 0 || g.Slots[0].Free != nil {
		t.Fatal("conflicting profiles were free")
	}
}

func TestPartitionReviewAvailability(t *testing.T) {
	for _, scenario := range []string{"slice collection", "duplicate instance UUID", "duplicate consumption allocated", "duplicate consumption unallocated"} {
		t.Run(scenario, func(t *testing.T) {
			s := testutil.PartitionFixture()
			switch scenario {
			case "slice collection":
				s.Collection["resourceslices"] = model.CollectionStatus{State: model.StateError, Reason: "interrupted list"}
			case "duplicate instance UUID":
				for i := range s.ResourceSlices[1].Spec.Devices {
					d := &s.ResourceSlices[1].Spec.Devices[i]
					d.ConsumesCounters = nil
					d.Attributes["uuid"] = resourcev1.DeviceAttribute{StringValue: ptr.To("MIG-00000000-0000-4000-8000-000000000002")}
				}
			default:
				d := &s.ResourceSlices[1].Spec.Devices[0]
				d.ConsumesCounters = append(d.ConsumesCounters, d.ConsumesCounters[0])
				if scenario == "duplicate consumption allocated" {
					r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
					r.Driver = "gpu.nvidia.com"
					r.Pool = "node-b"
					r.Device = d.Name
					r.ShareID = nil
					s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
				}
			}
			inv := Partitions(s)
			if len(inv.Unavailable) == 0 {
				t.Fatal("missing unavailable")
			}
			for i, g := range inv.GPUs {
				if scenario != "slice collection" && i == 0 {
					continue
				}
				if len(g.Warnings) == 0 || len(g.RemainingCounters) > 0 {
					t.Fatalf("availability remains %#v", g)
				}
				for _, slot := range g.Slots {
					if slot.Free != nil || len(slot.Cells) > 0 {
						t.Fatal("false free slots")
					}
				}
				for _, d := range g.Devices {
					if len(d.RemainingCapacity) > 0 {
						t.Fatal("false free share capacity")
					}
				}
			}
		})
	}
}

func TestPartitionDynamicSharedCapacity(t *testing.T) {
	for _, scenario := range []string{"over capacity", "missing consumption", "qualified capacity", "qualified consumption"} {
		t.Run(scenario, func(t *testing.T) {
			s := testutil.PartitionFixture()
			d := &s.ResourceSlices[1].Spec.Devices[0]
			d.AllowMultipleAllocations = ptr.To(true)
			d.Capacity = map[resourcev1.QualifiedName]resourcev1.DeviceCapacity{"shares": {Value: resource.MustParse("8")}}
			name := resourcev1.QualifiedName("shares")
			if scenario == "qualified capacity" {
				d.Capacity["gpu.nvidia.com/shares"] = d.Capacity["shares"]
				delete(d.Capacity, "shares")
			}
			if scenario == "qualified consumption" {
				name = "gpu.nvidia.com/shares"
			}
			r := resourcev1.DeviceRequestAllocationResult{Driver: "gpu.nvidia.com", Pool: "node-b", Device: d.Name, ShareID: ptr.To(types.UID("first")), ConsumedCapacity: map[resourcev1.QualifiedName]resource.Quantity{name: resource.MustParse("2")}}
			if scenario == "over capacity" {
				r.ConsumedCapacity[name] = resource.MustParse("5")
			}
			if scenario == "missing consumption" {
				r.ConsumedCapacity = nil
			}
			r2 := *r.DeepCopy()
			r2.ShareID = ptr.To(types.UID("second"))
			s.GlobalAllocations = []resourcev1.AllocationResult{{Devices: resourcev1.DeviceAllocationResult{Results: []resourcev1.DeviceRequestAllocationResult{r, r2}}}}
			g := Partitions(s).GPUs[1]
			switch scenario {
			case "over capacity":
				if len(g.Failures) == 0 {
					t.Fatal("missed capacity violation")
				}
			case "missing consumption":
				if len(g.Warnings) == 0 || len(g.RemainingCounters) > 0 {
					t.Fatal("missing consumption accepted")
				}
			default:
				if len(g.Warnings) > 0 || g.RemainingCounters["gpu/memory"] != "6" {
					t.Fatalf("alias/counter accounting %#v", g)
				}
				remaining := g.Devices[0].RemainingCapacity[string(name)]
				if remaining == "" {
					remaining = g.Devices[0].RemainingCapacity["gpu.nvidia.com/shares"]
				}
				if remaining == "" {
					remaining = g.Devices[0].RemainingCapacity["shares"]
				}
				if remaining != "4" {
					t.Fatalf("remaining %#v", g.Devices[0].RemainingCapacity)
				}
			}
		})
	}
}
