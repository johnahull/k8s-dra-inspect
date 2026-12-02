package cli

import (
	"bytes"
	"encoding/json"
	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/johnahull/k8s-dra-inspect/internal/adapters"
	"github.com/johnahull/k8s-dra-inspect/internal/adapters/host"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/snapshot"
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
)

func TestPartitionsTreeAttachesTaintsToDevice(t *testing.T) {
	s := testutil.PartitionFixture()
	for i := range s.ResourceSlices[0].Spec.Devices {
		s.ResourceSlices[0].Spec.Devices[i].Taints = []resourcev1.DeviceTaint{{Key: "gpu.amd.com/memory-partition-conflict", Value: "nps1", Effect: resourcev1.DeviceTaintEffectNoExecute}}
	}
	for _, name := range []string{"app-a", "app-b"} {
		s.Pods = append(s.Pods, model.PodRef{Namespace: "demo", Name: name, ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To("first")}}})
	}
	out, code := inspectRun(t, s, "partitions", "-o", "text")
	if code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	for _, want := range []string{
		"      ├─ offered-cpx: amd-synthetic CPX/NPS1",
		"      │  ├─ 1 → claim demo/first",
		"      │  │  ├─ Pod demo/app-a",
		"      │  │  └─ Pod demo/app-b",
		"      │  └─ ✗ taint: gpu.amd.com/memory-partition-conflict=nps1:NoExecute",
		"      └─ offered-dpx: amd-synthetic DPX/NPS1 [offered] [✗ tainted]\n         └─ ✗ taint:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestPartitionsGolden(t *testing.T) {
	s := testutil.PartitionFixture()
	for _, format := range []string{"text", "table", "json"} {
		out, code := inspectRun(t, s, "partitions", "-o", format)
		if code != 0 {
			t.Fatalf("%d %s", code, out)
		}
		testutil.Golden(t, "inspect-partitions."+format, []byte(out))
		s.Evidence = map[string]json.RawMessage{"host": json.RawMessage(`{"version":999,"error":"must be ignored"}`)}
		out2, code := inspectRun(t, s, "partitions", "-o", format)
		if code != 0 || out2 != out {
			t.Fatal("host evidence influenced inventory")
		}
	}
}

func TestPartitionsFailures(t *testing.T) {
	for _, scenario := range []string{"overcapacity", "profiles", "parent-child"} {
		t.Run(scenario, func(t *testing.T) {
			s := testutil.PartitionFixture()
			r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
			switch scenario {
			case "overcapacity":
				r.ConsumedCapacity["partitions"] = resource.MustParse("9")
			case "profiles":
				r.Device = "offered-dpx"
				r.ConsumedCapacity = map[resourcev1.QualifiedName]resource.Quantity{"partitions": resource.MustParse("1")}
				s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
			case "parent-child":
				parent := *s.ResourceSlices[0].Spec.Devices[0].DeepCopy()
				parent.Name = "whole"
				delete(parent.Attributes, "computePartition")
				delete(parent.Attributes, "memoryPartition")
				s.ResourceSlices[0].Spec.Devices = append(s.ResourceSlices[0].Spec.Devices, parent)
				r.Device = "whole"
				r.ShareID = nil
				r.ConsumedCapacity = nil
				s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
			}
			for _, format := range []string{"text", "table", "json"} {
				out, code := inspectRun(t, s, "partitions", "-o", format, "--strict")
				if code != 1 {
					t.Fatalf("%s exit %d %s", format, code, out)
				}
			}
		})
	}
	s := testutil.PartitionFixture()
	s.ResourceClaims = nil
	s.ResourceSlices[0].Spec.Devices[0].Capacity["partitions"] = resourcev1.DeviceCapacity{Value: resource.MustParse("64")}
	s.ResourceSlices[0].Spec.Devices[0].Attributes["computePartition"] = resourcev1.DeviceAttribute{StringValue: ptr.To("cpx")}
	out, code := inspectRun(t, s, "partitions", "--strict")
	if code != 0 || !strings.Contains(out, "Offered alternatives") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestPartitionsReplayAndPartial(t *testing.T) {
	s := testutil.PartitionFixture()
	s.Evidence = map[string]json.RawMessage{"host": json.RawMessage(`{"version":999}`)}
	var b bytes.Buffer
	if err := snapshot.Capture(&b, s); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	d := snapDeps(t, model.Snapshot{})
	d.NewHost = func(host.Config) adapters.Adapter { t.Fatal("constructed host adapter"); return nil }
	out, errOut, code := runSnap(t, d, "inspect", "partitions", "--from", path, "-n", "demo", "-o", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, "remainingCounters") || strings.Contains(out, "must be ignored") {
		t.Fatalf("%d %s %s", code, errOut, out)
	}
	s.Collection["resourceclaims"] = model.CollectionStatus{State: model.StateForbidden, Reason: "claims denied"}
	for _, format := range []string{"text", "table", "json"} {
		out, code := inspectRun(t, s, "partitions", "-o", format, "--strict")
		if code != 3 || !strings.Contains(out, "claims denied") || !strings.Contains(out, "0000:1b:00.0") {
			t.Fatalf("%d %s", code, out)
		}
		testutil.Golden(t, "inspect-partitions-partial."+format, []byte(out))
	}
}

func TestPartitionsReviewExitCodes(t *testing.T) {
	for _, scenario := range []string{"dynamic over capacity", "dynamic missing consumption", "profile conflict missing capacity"} {
		t.Run(scenario, func(t *testing.T) {
			s := testutil.PartitionFixture()
			want := 1
			if scenario == "profile conflict missing capacity" {
				r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
				r.Device = "offered-dpx"
				s.ResourceClaims[0].Status.Allocation.Devices.Results = append(s.ResourceClaims[0].Status.Allocation.Devices.Results, r)
				s.ResourceSlices[0].Spec.Devices[1].Capacity = nil
			} else {
				d := &s.ResourceSlices[1].Spec.Devices[0]
				d.AllowMultipleAllocations = ptr.To(true)
				d.Capacity = map[resourcev1.QualifiedName]resourcev1.DeviceCapacity{"shares": {Value: resource.MustParse("8")}}
				r := s.ResourceClaims[0].Status.Allocation.Devices.Results[0]
				r.Driver = "gpu.nvidia.com"
				r.Pool = "node-b"
				r.Device = d.Name
				r.ConsumedCapacity = map[resourcev1.QualifiedName]resource.Quantity{"shares": resource.MustParse("5")}
				r2 := *r.DeepCopy()
				s.ResourceClaims[0].Status.Allocation.Devices.Results = []resourcev1.DeviceRequestAllocationResult{r, r2}
				if scenario == "dynamic missing consumption" {
					want = 3
					for i := range s.ResourceClaims[0].Status.Allocation.Devices.Results {
						s.ResourceClaims[0].Status.Allocation.Devices.Results[i].ConsumedCapacity = nil
					}
				}
			}
			for _, format := range []string{"text", "table", "json"} {
				out, code := inspectRun(t, s, "partitions", "-o", format, "--strict")
				if code != want {
					t.Fatalf("%s got %d want %d: %s", format, code, want, out)
				}
			}
		})
	}
}
