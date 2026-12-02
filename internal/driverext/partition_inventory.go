package driverext

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
)

// PartitionPublication describes published resources, never live hardware.
type PartitionPublication struct {
	Kind         string `json:"kind"`
	GPU          string `json:"gpu"`
	BDF          string `json:"bdf,omitempty"`
	Profile      string `json:"profile,omitempty"`
	InstanceUUID string `json:"instanceUUID,omitempty"`
}

var inventoryUUID = regexp.MustCompile(`^(GPU|MIG)-[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// DecodePartitionPublication recognizes only the two GPU drivers' typed metadata.
func DecodePartitionPublication(driver string, d resourcev1.Device) (p PartitionPublication, supported bool, err error) {
	if driver != "gpu.amd.com" && driver != "gpu.nvidia.com" {
		return p, false, nil
	}
	supported = true
	attr := func(name string) string {
		var value string
		seen := false
		for _, key := range []string{name, driver + "/" + name} {
			a, ok := d.Attributes[resourcev1.QualifiedName(key)]
			if !ok {
				continue
			}
			if a.StringValue == nil || !reflect.DeepEqual(a, resourcev1.DeviceAttribute{StringValue: a.StringValue}) {
				err = fmt.Errorf("%s must be a scalar string", key)
				continue
			}
			if seen && value != *a.StringValue {
				err = fmt.Errorf("conflicting %s attributes", name)
			}
			value = *a.StringValue
			seen = true
		}
		return value
	}
	kind := attr("type")
	if driver == "gpu.amd.com" {
		a := DecodeAMDPartition(d)
		p.GPU = a.PCI.Value
		p.BDF = p.GPU
		hasModes := false
		for _, key := range []string{"computePartition", "memoryPartition", "gpu.amd.com/computePartition", "gpu.amd.com/memoryPartition"} {
			if _, ok := d.Attributes[resourcev1.QualifiedName(key)]; ok {
				hasModes = true
			}
		}
		switch {
		case a.Compute.Error == "" && a.Memory.Error == "":
			p.Kind = "amd-synthetic"
			p.Profile = a.Compute.Value + "/" + a.Memory.Value
		case hasModes:
			err = fmt.Errorf("incomplete or malformed synthetic AMD profile")
		case kind == "amdgpu-partition":
			p.Kind = "instance"
			p.Profile = attr("partitionProfile")
		case kind == "amdgpu":
			p.Kind = "whole"
			p.Profile = attr("partitionProfile")
		default:
			err = fmt.Errorf("unsupported AMD profile metadata")
		}
		if a.PCI.Error != "" {
			err = fmt.Errorf("%s", a.PCI.Error)
		}
	} else {
		uuid, parent := attr("uuid"), attr("parentUUID")
		p.BDF = attr("pciBusID")
		if standard, ok := d.Attributes["resource.kubernetes.io/pciBusID"]; ok {
			if standard.StringValue == nil || !reflect.DeepEqual(standard, resourcev1.DeviceAttribute{StringValue: standard.StringValue}) {
				err = fmt.Errorf("pciBusID must be a scalar string")
			} else if p.BDF != "" && p.BDF != *standard.StringValue {
				err = fmt.Errorf("conflicting PCI BDFs")
			} else {
				p.BDF = *standard.StringValue
			}
		}
		p.Profile = attr("profile")
		switch kind {
		case "gpu":
			p.GPU = uuid
			p.Kind = "whole"
			if !strings.HasPrefix(uuid, "GPU-") || !inventoryUUID.MatchString(uuid) || parent != "" {
				err = fmt.Errorf("invalid GPU identity")
			}
		case "mig":
			_, uuidBare := d.Attributes["uuid"]
			_, uuidQualified := d.Attributes["gpu.nvidia.com/uuid"]
			p.GPU = parent
			if !strings.HasPrefix(parent, "GPU-") || !inventoryUUID.MatchString(parent) || p.Profile == "" {
				err = fmt.Errorf("invalid MIG parent or profile")
			}
			switch {
			case strings.HasPrefix(uuid, "MIG-") && inventoryUUID.MatchString(uuid) && len(d.ConsumesCounters) == 0:
				p.Kind = "instance"
				p.InstanceUUID = uuid
			case !uuidBare && !uuidQualified && len(d.ConsumesCounters) > 0:
				p.Kind = "dynamic"
			default:
				err = fmt.Errorf("contradictory or invalid MIG publication")
			}
		default:
			err = fmt.Errorf("unsupported NVIDIA device type %q", kind)
		}
	}
	if p.GPU == "" {
		p.GPU = "unresolved:" + d.Name
		if err == nil {
			err = fmt.Errorf("missing GPU identity")
		}
	}
	if err != nil {
		p.Kind = "unknown"
	}
	return p, supported, err
}
