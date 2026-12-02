package inspect

import (
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
)

func imexFixture(t *testing.T) model.Snapshot {
	t.Helper()
	return testutil.LoadFixture(t, "testdata/fixtures/imex")
}

func TestIMEXInventoryAndRedaction(t *testing.T) {
	s := imexFixture(t)
	for _, snap := range []model.Snapshot{s, model.Redact(s)} {
		rs := IMEX().Run(snap)
		if len(rs) != 2 {
			t.Fatalf("%+v", rs)
		}
		if rs[0].Details["allocatedChannelDevices"] != 1 || rs[1].Details["publishedChannelDevices"] != 1 {
			t.Fatalf("%+v", rs)
		}
		ds := rs[1].Details["devices"].([]IMEXDeviceDetail)
		if ds[0].PublishedID != nil || !ds[0].AllowMultipleAllocations {
			t.Fatalf("%+v", ds)
		}
	}
}

func TestIMEXAllocationSemantics(t *testing.T) {
	for _, admin := range []bool{false, true} {
		s := imexFixture(t)
		c := s.ResourceClaims[0].DeepCopy()
		c.Status.Allocation.Devices.Results[0].AdminAccess = &admin
		// Repeated allocation references and shares still occupy one channel device.
		r := c.Status.Allocation.Devices.Results[0]
		r.ShareID = ptr.To(types.UID("share-a"))
		c.Status.Allocation.Devices.Results = append(c.Status.Allocation.Devices.Results, r)
		s.ResourceClaims = []resourcev1.ResourceClaim{*c, *c.DeepCopy()}
		want := 1
		if admin {
			want = 0
		}
		if got := IMEX().Run(s)[0].Details["allocatedChannelDevices"]; got != want {
			t.Fatalf("admin=%v got=%v", admin, got)
		}
		s.Namespace = "scoped"
		s.ResourceClaims = nil
		s.GlobalAllocations = []resourcev1.AllocationResult{*c.Status.Allocation}
		s.Collection["globalallocations"] = model.CollectionStatus{State: model.StateOK}
		if got := IMEX().Run(s)[0].Details["allocatedChannelDevices"]; got != want {
			t.Fatalf("foreign admin=%v got=%v", admin, got)
		}
	}
}

func TestIMEXPartialAndAbsent(t *testing.T) {
	s := imexFixture(t)
	s.Collection["resourceclaims"] = model.CollectionStatus{State: model.StateForbidden, Reason: "denied"}
	rs := IMEX().Run(s)
	if len(rs) != 3 || rs[0].Status != model.StatusUnavailable || rs[1].Details["allocatedChannelDevices"] != nil || rs[1].Details["publishedChannelDevices"] != 1 {
		t.Fatalf("%+v", rs)
	}
	s.ResourceSlices = nil
	if rs = IMEX().Run(s); len(rs) != 1 || rs[0].Details["state"] != "not-published" {
		t.Fatalf("%+v", rs)
	}
	s.Collection["resourceslices"] = model.CollectionStatus{State: model.StateForbidden}
	if IMEX().Run(s)[0].Status != model.StatusUnavailable {
		t.Fatal("missing slices passed")
	}
}

func TestIMEXGenerationAndScope(t *testing.T) {
	s := imexFixture(t)
	old := s.ResourceSlices[0].DeepCopy()
	old.Name = "stale"
	old.Spec.Pool.Generation = 0
	s.ResourceSlices = append(s.ResourceSlices, *old)
	s.ResourceSlices[0].Spec.Pool.ResourceSliceCount = 2
	s.ResourceSlices[0].Spec.PerDeviceNodeSelection = ptr.To(true)
	s.ResourceSlices[0].Spec.NodeName = nil
	s.ResourceSlices[0].Spec.Devices[0].NodeSelector = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "rack", Operator: corev1.NodeSelectorOpIn, Values: []string{"a"}}}}}}
	s.ResourceSlices[0].Spec.Devices[1].AllNodes = ptr.To(true)
	rs := IMEX().Run(s)
	if len(rs) != 3 {
		t.Fatalf("%+v", rs)
	}
	total := 0
	for _, r := range rs {
		total += r.Details["publishedChannelDevices"].(int)
		if r.Details["pool"] == "node-a" && r.Status != model.StatusWarn {
			t.Fatal("missing incomplete warning")
		}
	}
	if total != 2 {
		t.Fatalf("stale counted: %d", total)
	}
	// Duplicate current names make the pool invalid without inflating counts.
	s = imexFixture(t)
	s.ResourceSlices[0].Spec.Devices = append(s.ResourceSlices[0].Spec.Devices, s.ResourceSlices[0].Spec.Devices[0])
	r := IMEX().Run(s)[0]
	if r.Status != model.StatusWarn || r.Details["publishedChannelDevices"] != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestIMEXDuplicateAcrossScopes(t *testing.T) {
	s := imexFixture(t)
	sl := &s.ResourceSlices[0]
	sl.Spec.PerDeviceNodeSelection = ptr.To(true)
	sl.Spec.NodeName = nil
	sl.Spec.Devices[0].NodeName = ptr.To("a")
	duplicate := *sl.Spec.Devices[0].DeepCopy()
	duplicate.NodeName = ptr.To("b")
	sl.Spec.Devices = append(sl.Spec.Devices, duplicate)
	total := 0
	for _, r := range IMEX().Run(s) {
		if r.Details["pool"] == "node-a" {
			total += r.Details["publishedChannelDevices"].(int)
		}
	}
	if total != 1 {
		t.Fatalf("duplicate device counted %d times", total)
	}
}

func TestIMEXMissingGlobalUsageAndUnknownType(t *testing.T) {
	s := imexFixture(t)
	s.Namespace = "example"
	s.ResourceSlices[0].Spec.Devices[0].Attributes["type"] = resourcev1.DeviceAttribute{StringValue: ptr.To("future-type")}
	rs := IMEX().Run(s)
	if rs[0].Status != model.StatusUnavailable || rs[1].Status != model.StatusWarn || rs[1].Details["allocatedChannelDevices"] != nil {
		t.Fatalf("%+v", rs)
	}
	if got := rs[1].Details["devices"].([]IMEXDeviceDetail)[0]; got.Kind != "future-type" || got.Warning == "" {
		t.Fatalf("%+v", got)
	}
}

func TestIMEXSharedOnlyAndForeignPrivacy(t *testing.T) {
	s := imexFixture(t)
	c := &s.ResourceClaims[0]
	r := &c.Status.Allocation.Devices.Results[0]
	r.Pool, r.Device = "node-b", "channel"
	r.ShareID = ptr.To(types.UID("share-a"))
	other := c.DeepCopy()
	other.Name = "private-claim"
	other.Namespace = "private-namespace"
	other.Status.Allocation.Devices.Results[0].ShareID = ptr.To(types.UID("share-b"))
	s.ResourceClaims = append(s.ResourceClaims, *other)
	if got := IMEX().Run(s)[1].Details["allocatedChannelDevices"]; got != 1 {
		t.Fatalf("shared-only allocations counted as %v devices", got)
	}
	s.Namespace = "example"
	s.ResourceClaims = s.ResourceClaims[:1]
	s.GlobalAllocations = []resourcev1.AllocationResult{model.AllocationSummary(*other.Status.Allocation)}
	s.Collection["globalallocations"] = model.CollectionStatus{State: model.StateOK}
	rs := IMEX().Run(s)
	b, err := json.Marshal(rs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "private-") || !strings.Contains(string(b), "allocated outside namespace") {
		t.Fatalf("foreign identity was not masked: %s", b)
	}
	if rs[1].Details["allocatedChannelDevices"] != 1 {
		t.Fatalf("%+v", rs)
	}
}
