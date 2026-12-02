package driverext

import (
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"
	"testing"
)

func TestPartitionPublication(t *testing.T) {
	s := testutil.PartitionFixture()
	for _, tc := range []struct {
		name, driver, want string
		dev                resourcev1.Device
		bad                bool
	}{
		{"synthetic", "gpu.amd.com", "amd-synthetic", s.ResourceSlices[0].Spec.Devices[0], false},
		{"dynamic", "gpu.nvidia.com", "dynamic", s.ResourceSlices[1].Spec.Devices[0], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ok, err := DecodePartitionPublication(tc.driver, tc.dev)
			if !ok || p.Kind != tc.want || (err != nil) != tc.bad {
				t.Fatalf("%#v %v", p, err)
			}
		})
	}
	amd := *s.ResourceSlices[0].Spec.Devices[0].DeepCopy()
	delete(amd.Attributes, "computePartition")
	delete(amd.Attributes, "memoryPartition")
	amd.Attributes["type"] = resourcev1.DeviceAttribute{StringValue: ptr.To("amdgpu-partition")}
	amd.Attributes["partitionProfile"] = resourcev1.DeviceAttribute{StringValue: ptr.To("opaque-profile")}
	p, _, err := DecodePartitionPublication("gpu.amd.com", amd)
	if err != nil || p.Kind != "instance" || p.Profile != "opaque-profile" {
		t.Fatalf("legacy %#v %v", p, err)
	}
	mig := *s.ResourceSlices[1].Spec.Devices[0].DeepCopy()
	mig.ConsumesCounters = nil
	mig.Attributes["uuid"] = resourcev1.DeviceAttribute{StringValue: ptr.To("MIG-00000000-0000-4000-8000-000000000002")}
	p, _, err = DecodePartitionPublication("gpu.nvidia.com", mig)
	if err != nil || p.Kind != "instance" {
		t.Fatalf("static %#v %v", p, err)
	}
	for _, tc := range []string{"bad uuid", "typed uuid", "conflict"} {
		t.Run(tc, func(t *testing.T) {
			d := *mig.DeepCopy()
			switch tc {
			case "bad uuid":
				d.Attributes["uuid"] = resourcev1.DeviceAttribute{StringValue: ptr.To("bogus")}
			case "typed uuid":
				d.Attributes["uuid"] = resourcev1.DeviceAttribute{IntValue: ptr.To(int64(3))}
			case "conflict":
				d.Attributes["gpu.nvidia.com/parentUUID"] = resourcev1.DeviceAttribute{StringValue: ptr.To("different")}
			}
			p, _, err := DecodePartitionPublication("gpu.nvidia.com", d)
			if err == nil || p.Kind != "unknown" {
				t.Fatalf("accepted malformed %#v", p)
			}
		})
	}
}
