// Package driverext interprets driver-specific metadata in standard DRA objects.
// Decoders are pure: collection, allocation accounting and rendering belong to callers.
package driverext

import (
	"errors"
	"fmt"
	"reflect"

	resourcev1 "k8s.io/api/resource/v1"
)

// IMEXDevice describes published metadata, not runtime readiness or channel capacity.
type IMEXDevice struct {
	Kind        string `json:"kind"`
	PublishedID *int64 `json:"publishedID"`
	CliqueID    string `json:"cliqueID,omitempty"`
}

// IMEXDecoder interprets a device, retaining known fields even on malformed input.
type IMEXDecoder func(resourcev1.Device) (IMEXDevice, error)

var imexDecoders = map[string]IMEXDecoder{"compute-domain.nvidia.com": decodeNVIDIAIMEX}

// LookupIMEX selects a compiled-in decoder by exact DRA driver name.
func LookupIMEX(driver string) (IMEXDecoder, bool) {
	d, ok := imexDecoders[driver]
	return d, ok
}

func nvidiaAttribute(d resourcev1.Device, name string) (resourcev1.DeviceAttribute, bool, error) {
	a, bare := d.Attributes[resourcev1.QualifiedName(name)]
	b, qualified := d.Attributes[resourcev1.QualifiedName("compute-domain.nvidia.com/"+name)]
	if bare && qualified && !reflect.DeepEqual(a, b) {
		return resourcev1.DeviceAttribute{}, false, fmt.Errorf("conflicting %s attributes", name)
	}
	if qualified {
		return b, true, nil
	}
	return a, bare, nil
}

func decodeNVIDIAIMEX(d resourcev1.Device) (IMEXDevice, error) {
	var out IMEXDevice
	var problems []error
	a, ok, err := nvidiaAttribute(d, "type")
	if err != nil {
		problems = append(problems, err)
	} else if !ok || a.StringValue == nil || !reflect.DeepEqual(a, resourcev1.DeviceAttribute{StringValue: a.StringValue}) {
		problems = append(problems, errors.New("type must be a string"))
	} else {
		out.Kind = *a.StringValue
		switch out.Kind {
		case "channel", "daemon", "imex-channel":
		default:
			problems = append(problems, fmt.Errorf("unsupported IMEX device type %q", out.Kind))
		}
	}
	a, ok, err = nvidiaAttribute(d, "id")
	if err != nil {
		problems = append(problems, err)
	} else if ok {
		if a.IntValue == nil || *a.IntValue < 0 || !reflect.DeepEqual(a, resourcev1.DeviceAttribute{IntValue: a.IntValue}) {
			problems = append(problems, errors.New("id must be a non-negative integer"))
		} else {
			id := *a.IntValue
			out.PublishedID = &id
		}
	} else if out.Kind == "channel" || out.Kind == "daemon" {
		problems = append(problems, errors.New("id is missing"))
	}
	a, ok, err = nvidiaAttribute(d, "cliqueID")
	if err != nil {
		problems = append(problems, err)
	} else if ok {
		if a.StringValue == nil || !reflect.DeepEqual(a, resourcev1.DeviceAttribute{StringValue: a.StringValue}) {
			problems = append(problems, errors.New("cliqueID must be a string"))
		} else {
			out.CliqueID = *a.StringValue
		}
	}
	return out, errors.Join(problems...)
}
