package cli

import (
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"strings"
	"testing"
)

func TestCapacityPolicyWarningFormats(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/capacity/pass")
	def := resource.MustParse("50Gi")
	s.ResourceSlices[0].Spec.Devices[0].Capacity["size"] = resourcev1.DeviceCapacity{Value: resource.MustParse("100Gi"), RequestPolicy: &resourcev1.CapacityRequestPolicy{Default: &def, ValidValues: []resource.Quantity{def}}}
	for _, format := range []string{"text", "table", "json"} {
		out, code := cmdRun(t, s, "check", "capacity", "--strict", "-o", format)
		if code != 0 || (format != "table" && !strings.Contains(out, "current")) {
			t.Fatalf("%s: %d %s", format, code, out)
		}
		if format != "table" && !strings.Contains(out, "historical policy") {
			t.Fatal(out)
		}
		testutil.Golden(t, "check-capacity-policy."+format, []byte(out))
	}
}

func TestCapacityPolicyTextIsCompact(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/capacity/pass")
	def := resource.MustParse("50Gi")
	s.ResourceSlices[0].Spec.Devices[0].Capacity["size"] = resourcev1.DeviceCapacity{Value: resource.MustParse("100Gi"), RequestPolicy: &resourcev1.CapacityRequestPolicy{Default: &def, ValidValues: []resource.Quantity{def}}}
	out, code := cmdRun(t, s, "check", "capacity")
	if code != 0 || strings.Count(out, "historical policy") != 1 || strings.Contains(out, "allocationTimestamp unavailable") {
		t.Fatal(out)
	}
}

func TestCapacityPolicyGroupsRepeatedValuesAndRetainsFailures(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/capacity/pass")
	def := resource.MustParse("50Gi")
	s.ResourceSlices[0].Spec.Devices[0].Capacity["size"] = resourcev1.DeviceCapacity{Value: resource.MustParse("100Gi"), RequestPolicy: &resourcev1.CapacityRequestPolicy{Default: &def, ValidValues: []resource.Quantity{def}}}
	s.ResourceClaims[1] = *s.ResourceClaims[0].DeepCopy()
	s.ResourceClaims[1].Name = "second"
	out, code := cmdRun(t, s, "check", "capacity")
	if code != 0 || strings.Count(out, "size recorded 40Gi") != 1 || !strings.Contains(strings.Join(strings.Fields(out), " "), "2 allocation records") {
		t.Fatal(out)
	}
	s.ResourceClaims[0].Status.Allocation.Devices.Results[0].ConsumedCapacity["size"] = resource.MustParse("200Gi")
	out, code = cmdRun(t, s, "check", "capacity")
	if code != 1 || !strings.Contains(out, "more than the published") || !strings.Contains(out, "exceeds the published") {
		t.Fatal(out)
	}
}
