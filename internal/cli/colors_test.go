package cli

import (
	"strings"
	"testing"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"
)

func stripPalette(s string) string {
	for _, code := range []string{"0", "1", "2", "31", "32", "33", "34", "1;36"} {
		s = strings.ReplaceAll(s, "\x1b["+code+"m", "")
	}
	return s
}

func TestSemanticColorsCLI(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	s := testutil.PartitionFixture()
	for _, command := range [][]string{{"inspect", "partitions"}, {"inspect", "claims"}, {"inspect", "map"}, {"inspect", "devices"}, {"inspect", "pools"}, {"check", "capacity"}} {
		for _, format := range []string{"text", "table", "json"} {
			args := append(append([]string{}, command...), "-o", format)
			plain := textRun(t, s, 40, false, args...)
			colored := textRun(t, s, 40, true, args...)
			if stripPalette(colored) != plain {
				t.Fatalf("%v colored differs from plain", args)
			}
			if strings.ContainsAny(stripPalette(colored), "\x1b") {
				t.Fatalf("unexpected escape: %q", colored)
			}
			if format == "json" && colored != plain {
				t.Fatal("JSON styling")
			}
			if got := textRun(t, s, 40, true, append(args, "--no-color")...); got != plain {
				t.Fatal("--no-color")
			}
			t.Setenv("NO_COLOR", "1")
			if got := textRun(t, s, 40, true, args...); got != plain {
				t.Fatal("NO_COLOR")
			}
			t.Setenv("NO_COLOR", "")
		}
	}
}

func TestPartitionBadgeEvidence(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	for _, scenario := range []string{"blocking", "none", "unknown", "admin", "partial", "hostile"} {
		t.Run(scenario, func(t *testing.T) {
			s := testutil.PartitionFixture()
			effect := resourcev1.DeviceTaintEffectNoExecute
			if scenario == "none" {
				effect = resourcev1.DeviceTaintEffectNone
			}
			if scenario == "unknown" {
				effect = "FutureEffect"
			}
			taint := resourcev1.DeviceTaint{Key: "example.com/test", Effect: effect}
			s.ResourceSlices[0].Spec.Devices[0].Taints = []resourcev1.DeviceTaint{taint}
			// A tainted unused dynamic candidate must remain visible; its clean sibling stays summarized.
			s.ResourceSlices[1].Spec.Devices[0].Taints = []resourcev1.DeviceTaint{taint}
			if scenario == "admin" {
				s.ResourceClaims[0].Status.Allocation.Devices.Results[0].AdminAccess = ptr.To(true)
			}
			if scenario == "partial" {
				s.Collection["resourceclaims"] = model.CollectionStatus{State: model.StateForbidden, Reason: "denied"}
			}
			if scenario == "hostile" {
				s.ResourceSlices[0].Spec.Devices[0].Taints[0].Value = "\x1b[35m\u202e"
				s.ResourceClaims[0].Name = "bad\x1b[35m"
			}
			out := textRun(t, s, 80, true, "inspect", "partitions")
			plain := stripPalette(out)
			if !strings.Contains(plain, "candidate-a: dynamic") || strings.Contains(plain, "candidate-b: dynamic") {
				t.Fatal(plain)
			}
			if strings.ContainsAny(plain, "\x1b\u202e") {
				t.Fatalf("escape injection: %q", out)
			}
			if scenario == "admin" && strings.Contains(plain, "[allocated]") {
				t.Fatal(plain)
			}
			if scenario == "partial" && strings.Contains(out, "\x1b[32m[·]") {
				t.Fatal("unknown free capacity painted green")
			}
			if scenario == "blocking" && !strings.Contains(plain, "[allocated] [✗ tainted]") {
				t.Fatal(plain)
			}
			if scenario == "none" && !strings.Contains(out, "\x1b[2m [· tainted]") {
				t.Fatal(out)
			}
			if scenario == "unknown" && !strings.Contains(out, "\x1b[33m [? tainted]") {
				t.Fatal(out)
			}
		})
	}
}

func TestStaticMIGPartitionColors(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	s := testutil.PartitionFixture()
	for i := range s.ResourceSlices[1].Spec.Devices {
		d := &s.ResourceSlices[1].Spec.Devices[i]
		d.ConsumesCounters = nil
		uuid := "MIG-00000000-0000-4000-8000-000000000002"
		if i == 1 {
			uuid = "MIG-00000000-0000-4000-8000-000000000003"
		}
		d.Attributes["uuid"] = resourcev1.DeviceAttribute{StringValue: ptr.To(uuid)}
	}
	s.ResourceClaims[0].Status.Allocation.Devices.Results = []resourcev1.DeviceRequestAllocationResult{{Driver: "gpu.nvidia.com", Pool: "node-b", Device: "candidate-a", Request: "gpu"}}
	out := textRun(t, s, 80, true, "inspect", "partitions")
	if !strings.Contains(out, "\x1b[34m[allocated]\x1b[0m") || !strings.Contains(out, "instances: allocated 1 / 2, free 1") {
		t.Fatal(out)
	}
	if !strings.Contains(stripPalette(out), "candidate-a: instance") {
		t.Fatal(out)
	}
}
