package driverext

import (
	"strings"
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"
)

func TestNVIDIAIMEX(t *testing.T) {
	decode, ok := LookupIMEX("compute-domain.nvidia.com")
	if !ok {
		t.Fatal("missing decoder")
	}
	for _, driver := range []string{"gpu.nvidia.com", "other.compute-domain.nvidia.com"} {
		if _, ok := LookupIMEX(driver); ok {
			t.Fatal("matched unrelated driver")
		}
	}
	for _, tc := range []struct {
		kind string
		id   *int64
		bad  bool
	}{
		{"channel", ptr.To(int64(0)), false}, {"daemon", ptr.To(int64(1)), false},
		{"imex-channel", nil, false}, {"channel", nil, true}, {"unknown", nil, true},
		{"channel", ptr.To(int64(-1)), true},
	} {
		d := resourcev1.Device{Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{"type": {StringValue: &tc.kind}}}
		if tc.id != nil {
			d.Attributes["id"] = resourcev1.DeviceAttribute{IntValue: tc.id}
		}
		got, err := decode(d)
		if (err != nil) != tc.bad {
			t.Fatalf("%s: %v", tc.kind, err)
		}
		if !tc.bad && (got.Kind != tc.kind || (got.PublishedID == nil) != (tc.id == nil)) {
			t.Fatalf("%+v", got)
		}
	}
	d := resourcev1.Device{Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{"type": {StringValue: ptr.To("channel")}, "id": {StringValue: ptr.To("0")}}}
	if _, err := decode(d); err == nil {
		t.Fatal("accepted string id")
	}
	d.Attributes["id"] = resourcev1.DeviceAttribute{IntValue: ptr.To(int64(0))}
	d.Attributes["compute-domain.nvidia.com/id"] = resourcev1.DeviceAttribute{IntValue: ptr.To(int64(2))}
	if _, err := decode(d); err == nil {
		t.Fatal("accepted conflicting id")
	} else if strings.Contains(err.Error(), "id is missing") {
		t.Fatalf("conflicting IDs incorrectly reported as missing: %v", err)
	}
	qualified := resourcev1.Device{Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
		"compute-domain.nvidia.com/type":     {StringValue: ptr.To("channel")},
		"compute-domain.nvidia.com/id":       {IntValue: ptr.To(int64(0))},
		"compute-domain.nvidia.com/cliqueID": {StringValue: ptr.To("clique-a")},
	}}
	if got, err := decode(qualified); err != nil || got.PublishedID == nil || *got.PublishedID != 0 || got.CliqueID != "clique-a" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestMalformedIMEXRetainsIndependentFields(t *testing.T) {
	decode, _ := LookupIMEX("compute-domain.nvidia.com")
	d := resourcev1.Device{Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
		"type": {StringValue: ptr.To("channel")}, "id": {StringValue: ptr.To("wrong")}, "cliqueID": {StringValue: ptr.To("valid-clique")},
	}}
	got, err := decode(d)
	if err == nil || got.CliqueID != "valid-clique" || got.PublishedID != nil {
		t.Fatalf("%+v %v", got, err)
	}
	d.Attributes["type"] = resourcev1.DeviceAttribute{BoolValue: ptr.To(true)}
	d.Attributes["id"] = resourcev1.DeviceAttribute{IntValue: ptr.To(int64(0))}
	got, err = decode(d)
	if err == nil || got.PublishedID == nil || got.CliqueID != "valid-clique" {
		t.Fatalf("%+v %v", got, err)
	}
}
