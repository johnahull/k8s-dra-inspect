package testutil

import (
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

// PartitionFixture is a small DRA-only mixed-vendor inventory for rendering and accounting tests.
func PartitionFixture() model.Snapshot {
	s := model.Snapshot{Collection: map[string]model.CollectionStatus{}}
	for _, k := range []string{"resourceslices", "resourceclaims", "pods", "devicetaintrules", "globalallocations"} {
		s.Collection[k] = model.CollectionStatus{State: model.StateOK}
	}
	attrs := func(values map[string]string) map[resourcev1.QualifiedName]resourcev1.DeviceAttribute {
		a := map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{}
		for k, v := range values {
			a[resourcev1.QualifiedName(k)] = resourcev1.DeviceAttribute{StringValue: ptr.To(v)}
		}
		return a
	}
	amd := resourcev1.Device{Name: "offered-cpx", AllowMultipleAllocations: ptr.To(true), Attributes: attrs(map[string]string{"type": "amdgpu", "computePartition": "cpx", "memoryPartition": "nps1", "pciAddr": "0000:1b:00.0"}), Capacity: map[resourcev1.QualifiedName]resourcev1.DeviceCapacity{"partitions": {Value: resource.MustParse("8")}}}
	alternative := *amd.DeepCopy()
	alternative.Name = "offered-dpx"
	alternative.Attributes["computePartition"] = resourcev1.DeviceAttribute{StringValue: ptr.To("dpx")}
	alternative.Capacity["partitions"] = resourcev1.DeviceCapacity{Value: resource.MustParse("2")}
	s.ResourceSlices = append(s.ResourceSlices, resourcev1.ResourceSlice{ObjectMeta: metav1.ObjectMeta{Name: "amd"}, Spec: resourcev1.ResourceSliceSpec{Driver: "gpu.amd.com", Pool: resourcev1.ResourcePool{Name: "node-a", Generation: 1, ResourceSliceCount: 1}, NodeName: ptr.To("node-a"), Devices: []resourcev1.Device{amd, alternative}}})
	parent := "GPU-00000000-0000-4000-8000-000000000001"
	mig := resourcev1.Device{Name: "candidate-a", Attributes: attrs(map[string]string{"type": "mig", "parentUUID": parent, "profile": "1g.10gb"}), ConsumesCounters: []resourcev1.DeviceCounterConsumption{{CounterSet: "gpu", Counters: map[string]resourcev1.Counter{"memory": {Value: resource.MustParse("1")}}}}}
	mig2 := *mig.DeepCopy()
	mig2.Name = "candidate-b"
	s.ResourceSlices = append(s.ResourceSlices, resourcev1.ResourceSlice{ObjectMeta: metav1.ObjectMeta{Name: "nvidia"}, Spec: resourcev1.ResourceSliceSpec{Driver: "gpu.nvidia.com", Pool: resourcev1.ResourcePool{Name: "node-b", Generation: 1, ResourceSliceCount: 1}, NodeName: ptr.To("node-b"), Devices: []resourcev1.Device{mig, mig2}, SharedCounters: []resourcev1.CounterSet{{Name: "gpu", Counters: map[string]resourcev1.Counter{"memory": {Value: resource.MustParse("7")}}}}}})
	s.ResourceClaims = []resourcev1.ResourceClaim{{ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "first"}, Status: resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{Results: []resourcev1.DeviceRequestAllocationResult{{Request: "gpu", Driver: "gpu.amd.com", Pool: "node-a", Device: "offered-cpx", ShareID: ptr.To(types.UID("share-1")), ConsumedCapacity: map[resourcev1.QualifiedName]resource.Quantity{"partitions": resource.MustParse("4")}}}}}}}}
	return s
}
