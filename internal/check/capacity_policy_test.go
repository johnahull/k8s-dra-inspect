package check

import (
	"bytes"
	"encoding/json"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
	"time"
)

func TestCapacityCurrentPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, request, used, def string
		values                   []string
		min, max, step           string
		unknown, sub             bool
		want                     model.Status
	}{
		{name: "matching default", used: "152", def: "152", values: []string{"152"}, want: model.StatusPass},
		{name: "drift", used: "76", def: "152", values: []string{"152"}, want: model.StatusWarn},
		{name: "validValues rounding", request: "77", used: "152", def: "76", values: []string{"76", "152"}, want: model.StatusPass},
		{name: "larger allowed but wrong rounding", request: "75", used: "152", def: "76", values: []string{"76", "152"}, want: model.StatusWarn},
		{name: "explicit not default", request: "76", used: "76", def: "152", values: []string{"76", "152"}, sub: true, want: model.StatusPass},
		{name: "omitted full", used: "304", want: model.StatusPass},
		{name: "omitted partial", used: "76", want: model.StatusWarn},
		{name: "unknown request", used: "76", unknown: true, want: model.StatusPass},
		{name: "unknown policy conflict", used: "76", def: "152", values: []string{"152"}, unknown: true, want: model.StatusWarn},
		{name: "step", request: "11", used: "14", def: "10", min: "10", max: "30", step: "4", want: model.StatusPass},
		{name: "below min rounded", request: "1", used: "10", def: "10", min: "10", max: "30", step: "4", want: model.StatusPass},
		{name: "step conflict", request: "11", used: "12", def: "10", min: "10", max: "30", step: "4", want: model.StatusWarn},
		{name: "fractional legacy", request: "250m", used: "1", def: "200m", min: "200m", max: "2", step: "100m", want: model.StatusPass},
		{name: "fractional enabled", request: "250m", used: "300m", def: "200m", min: "200m", max: "2", step: "100m", want: model.StatusPass},
		{name: "equivalent quantities", used: "1024Mi", def: "1Gi", want: model.StatusPass},
		{name: "explicit zero", request: "0", used: "0", def: "152", want: model.StatusPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var policy *resourcev1.CapacityRequestPolicy
			if tc.def != "" {
				v := q(tc.def)
				policy = &resourcev1.CapacityRequestPolicy{Default: &v}
			}
			for _, v := range tc.values {
				policy.ValidValues = append(policy.ValidValues, q(v))
			}
			if tc.min != "" {
				mi, ma, st := q(tc.min), q(tc.max), q(tc.step)
				policy.ValidRange = &resourcev1.CapacityRequestPolicyRange{Min: &mi, Max: &ma, Step: &st}
			}
			sl := []resourcev1.ResourceSlice{slice("current", "p", 1, 1, capDev("gpu", map[string]string{"cu": "304"}, map[string]*resourcev1.CapacityRequestPolicy{"cu": policy}))}
			if tc.used == "1024Mi" {
				sl[0].Spec.Devices[0].Capacity["cu"] = resourcev1.DeviceCapacity{Value: q("2Gi"), RequestPolicy: policy}
			}
			r := consumed("gpu", map[string]string{"cu": tc.used})
			c := claim("ns", "claim", nil, r)
			req := resourcev1.DeviceRequest{Name: "r", Exactly: &resourcev1.ExactDeviceRequest{}}
			if tc.request != "" {
				req.Exactly.Capacity = &resourcev1.CapacityRequirements{Requests: map[resourcev1.QualifiedName]resource.Quantity{resourcev1.QualifiedName(drv + "/cu"): q(tc.request)}}
			}
			if tc.sub {
				req.FirstAvailable = []resourcev1.DeviceSubRequest{{Name: "selected", Capacity: req.Exactly.Capacity}}
				req.Exactly = nil
				c.Status.Allocation.Devices.Results[0].Request = "r/selected"
			}
			if !tc.unknown {
				c.Spec.Devices.Requests = []resourcev1.DeviceRequest{req}
			}
			allocatedAt := metav1.NewTime(time.Date(2026, 12, 2, 16, 26, 39, 0, time.UTC))
			createdAt := metav1.NewTime(time.Date(2026, 12, 2, 16, 27, 50, 0, time.UTC))
			c.Status.Allocation.AllocationTimestamp = &allocatedAt
			sl[0].CreationTimestamp = createdAt
			s := snapOf(sl, c)
			before, _ := json.Marshal(s)
			got := capOne(t, s)
			if got.Status != tc.want {
				t.Fatalf("%+v", got)
			}
			if tc.want == model.StatusWarn {
				for _, want := range []string{"current", "historical policy", "ns/claim", "cu", "2026-12-02T16:26:39Z", "2026-12-02T16:27:50Z"} {
					if !strings.Contains(strings.ToLower(got.Details["reason"].(string)), strings.ToLower(want)) {
						t.Fatalf("missing %s: %+v", want, got)
					}
				}
			}
			after, _ := json.Marshal(s)
			if !bytes.Equal(after, before) {
				t.Fatal("mutated input")
			}
		})
	}
}

func TestCapacityPolicyEmptySPXAndMissingTimes(t *testing.T) {
	def := q("152")
	sl := []resourcev1.ResourceSlice{slice("s", "p", 1, 1, capDev("spx", map[string]string{"cu": "304"}, map[string]*resourcev1.CapacityRequestPolicy{"cu": {Default: &def, ValidValues: []resource.Quantity{def}}}))}
	s := snapOf(sl, claim("ns", "spx", nil, res("r", "spx")))
	if got := capOne(t, s); got.Status != model.StatusPass || len(got.Findings) != 0 {
		t.Fatalf("SPX: %+v", got)
	}
	s.ResourceClaims[0].Status.Allocation.Devices.Results[0] = consumed("spx", map[string]string{"cu": "76"})
	got := capOne(t, s)
	if got.Status != model.StatusWarn || !strings.Contains(got.Details["reason"].(string), "historical policy") {
		t.Fatalf("%+v", got)
	}
}

func TestCapacityPolicyTotalFailurePriority(t *testing.T) {
	def := q("10Gi")
	pol := map[string]*resourcev1.CapacityRequestPolicy{"size": {Default: &def, ValidValues: []resource.Quantity{def}}}
	got := capOne(t, snapOf(memPool(pol), claim("ns", "a", nil, consumed("mem", map[string]string{"size": "60Gi"})), claim("ns", "b", nil, consumed("mem", map[string]string{"size": "60Gi"}))))
	wantStatus(t, got, model.StatusFail, "120Gi")
	if got.Details["capacities"].(map[string]map[string]string)["size"]["remaining"] != "-20Gi" {
		t.Fatal(got)
	}
}

func TestCapacityPolicyUnsafeComparison(t *testing.T) {
	zero, step := q("0"), q("1")
	sl := []resourcev1.ResourceSlice{slice("s", "p", 1, 1, capDev("gpu", map[string]string{"cu": "1e26"}, map[string]*resourcev1.CapacityRequestPolicy{"cu": {Default: &zero, ValidRange: &resourcev1.CapacityRequestPolicyRange{Min: &zero, Step: &step}}}))}
	c := claim("ns", "large", nil, consumed("gpu", map[string]string{"cu": "1e25"}))
	c.Spec.Devices.Requests = []resourcev1.DeviceRequest{{Name: "r", Exactly: &resourcev1.ExactDeviceRequest{Capacity: &resourcev1.CapacityRequirements{Requests: map[resourcev1.QualifiedName]resource.Quantity{"cu": q("1e25")}}}}}
	got := capOne(t, snapOf(sl, c))
	reason := got.Details["reason"].(string)
	if got.Status != model.StatusWarn || !strings.Contains(reason, "comparison unavailable") || strings.Contains(reason, "conflicts with current policy") {
		t.Fatal(reason)
	}
}
