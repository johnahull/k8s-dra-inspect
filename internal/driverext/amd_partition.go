package driverext

import (
	"reflect"
	"regexp"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
)

// PartitionAttribute is an allocated profile value and its published source.
type PartitionAttribute struct {
	Value string `json:"value,omitempty"`
	Key   string `json:"key,omitempty"`
	Error string `json:"error,omitempty"`
}

// AMDPartitionProfile describes the offered profile, never observed hardware.
type AMDPartitionProfile struct {
	Compute PartitionAttribute `json:"compute"`
	Memory  PartitionAttribute `json:"memory"`
	PCI     PartitionAttribute `json:"pci"`
}

var (
	amdComputeMode = regexp.MustCompile(`^(SPX|DPX|TPX|QPX|CPX)$`)
	amdMemoryMode  = regexp.MustCompile(`^NPS[1248]$`)
	amdBDF         = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
)

// DecodeAMDPartition reads only known AMD/standard attributes. Independent
// fields survive malformed metadata so partial evidence stays useful.
func DecodeAMDPartition(d resourcev1.Device) AMDPartitionProfile {
	return AMDPartitionProfile{
		Compute: amdPartitionAttribute(d, amdComputeMode, false, "gpu.amd.com/computePartition", "computePartition"),
		Memory:  amdPartitionAttribute(d, amdMemoryMode, false, "gpu.amd.com/memoryPartition", "memoryPartition"),
		PCI:     amdPartitionAttribute(d, amdBDF, true, "resource.kubernetes.io/pciBusID", "gpu.amd.com/pciBusID", "pciBusID", "gpu.amd.com/pciAddr", "pciAddr"),
	}
}

func amdPartitionAttribute(d resourcev1.Device, valid *regexp.Regexp, lower bool, keys ...string) PartitionAttribute {
	var out PartitionAttribute
	for _, key := range keys {
		a, ok := d.Attributes[resourcev1.QualifiedName(key)]
		if !ok {
			continue
		}
		if a.StringValue == nil || !reflect.DeepEqual(a, resourcev1.DeviceAttribute{StringValue: a.StringValue}) {
			return PartitionAttribute{Error: key + " must be a scalar string"}
		}
		value := strings.ToUpper(strings.TrimSpace(*a.StringValue))
		if lower {
			value = strings.ToLower(value)
		}
		if !valid.MatchString(value) {
			return PartitionAttribute{Error: key + " is missing or has an unsupported value"}
		}
		if out.Key != "" && out.Value != value {
			return PartitionAttribute{Error: "conflicting " + out.Key + " and " + key + " attributes"}
		}
		if out.Key == "" {
			out = PartitionAttribute{Value: value, Key: key}
		}
	}
	if out.Key == "" {
		out.Error = "no " + keys[len(keys)-1] + " attribute published"
	}
	return out
}
