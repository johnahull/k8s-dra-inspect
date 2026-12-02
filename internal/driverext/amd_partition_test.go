package driverext

import (
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"
)

func TestAMDPartitionProfile(t *testing.T) {
	device := func() resourcev1.Device {
		return resourcev1.Device{Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
			"computePartition":                {StringValue: ptr.To("dpx")},
			"gpu.amd.com/memoryPartition":     {StringValue: ptr.To("nps2")},
			"resource.kubernetes.io/pciBusID": {StringValue: ptr.To("0000:1B:00.0")},
		}}
	}
	t.Run("normalizes published values and keeps provenance", func(t *testing.T) {
		got := DecodeAMDPartition(device())
		if got.Compute.Value != "DPX" || got.Memory.Value != "NPS2" || got.PCI.Value != "0000:1b:00.0" || got.Compute.Key != "computePartition" || got.Memory.Key != "gpu.amd.com/memoryPartition" {
			t.Fatalf("%+v", got)
		}
	})
	for _, tc := range []struct {
		name  string
		key   resourcev1.QualifiedName
		value resourcev1.DeviceAttribute
	}{
		{"conflict", "gpu.amd.com/computePartition", resourcev1.DeviceAttribute{StringValue: ptr.To("cpx")}},
		{"wrong type", "computePartition", resourcev1.DeviceAttribute{IntValue: ptr.To(int64(2))}},
		{"mixed type", "computePartition", resourcev1.DeviceAttribute{StringValue: ptr.To("dpx"), BoolValue: ptr.To(true)}},
		{"unknown mode", "computePartition", resourcev1.DeviceAttribute{StringValue: ptr.To("UNKNOWN")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := device()
			d.Attributes[tc.key] = tc.value
			got := DecodeAMDPartition(d)
			if got.Compute.Error == "" || got.Compute.Value != "" || got.Memory.Value != "NPS2" {
				t.Fatalf("%+v", got)
			}
		})
	}
	t.Run("AMD PCI fallback and conflicts", func(t *testing.T) {
		d := device()
		delete(d.Attributes, "resource.kubernetes.io/pciBusID")
		d.Attributes["pciAddr"] = resourcev1.DeviceAttribute{StringValue: ptr.To("0000:1b:00.0")}
		if got := DecodeAMDPartition(d); got.PCI.Value != "0000:1b:00.0" || got.PCI.Key != "pciAddr" {
			t.Fatalf("%+v", got)
		}
		d.Attributes["pciBusID"] = resourcev1.DeviceAttribute{StringValue: ptr.To("0000:2b:00.0")}
		if got := DecodeAMDPartition(d); got.PCI.Error == "" || got.PCI.Value != "" {
			t.Fatalf("%+v", got)
		}
		d.Attributes["pciAddr"] = resourcev1.DeviceAttribute{StringValue: ptr.To("../../etc/passwd")}
		delete(d.Attributes, "pciBusID")
		if got := DecodeAMDPartition(d); got.PCI.Error == "" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("missing does not invent an expected profile", func(t *testing.T) {
		got := DecodeAMDPartition(resourcev1.Device{})
		if got.Compute.Error == "" || got.Memory.Error == "" || got.PCI.Error == "" {
			t.Fatalf("%+v", got)
		}
	})
}
