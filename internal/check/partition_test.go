package check

import (
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	"github.com/johnahull/k8s-dra-inspect/internal/adapters/host"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

const partitionBDF = "0000:1b:00.0"
const partitionPeer = "0000:2b:00.0"

func partitionFixture() (model.Snapshot, host.Evidence) {
	d := dev("virtual-dpx-nps2", attrs{"computePartition": str("dpx"), "memoryPartition": str("nps2"), pciKey: str(partitionBDF)})
	r := res("gpu", d.Name)
	r.Driver = "gpu.amd.com"
	s := snapOf([]resourcev1.ResourceSlice{slicePool("s", r.Driver, "p", 1, 1, d)}, claim("demo", "c", nil, r))
	e := hostEv()
	for _, bdf := range []string{partitionBDF, partitionPeer} {
		e.PCI[bdf] = host.PCIDevice{Driver: "amdgpu", AMDPartition: &host.AMDPartition{
			Compute: host.PartitionMode{Value: "DPX"}, Memory: host.PartitionMode{Value: "NPS2"},
			HiveID: "42", HiveMembers: []string{partitionBDF, partitionPeer},
		}}
	}
	return s, e
}

func TestPartitionComparisons(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*model.Snapshot, *host.Evidence)
		status model.Status
		reason string
	}{
		{"match", func(*model.Snapshot, *host.Evidence) {}, model.StatusPass, ""},
		{"compute mismatch", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionBDF].AMDPartition.Compute.Value = "CPX" }, model.StatusFail, "CPX"},
		{"local memory mismatch", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionBDF].AMDPartition.Memory.Value = "NPS1" }, model.StatusFail, "NPS1"},
		{"peer memory mismatch", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionPeer].AMDPartition.Memory.Value = "NPS1" }, model.StatusFail, partitionPeer},
		{"peer compute independent", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionPeer].AMDPartition.Compute.Value = "CPX" }, model.StatusPass, ""},
		{"another hive ignored", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI["0000:3b:00.0"] = host.PCIDevice{AMDPartition: &host.AMDPartition{Memory: host.PartitionMode{Value: "NPS4"}, HiveID: "99"}}
		}, model.StatusPass, ""},
		{"missing compute", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI[partitionBDF].AMDPartition.Compute = host.PartitionMode{Error: "unreadable"}
		}, model.StatusUnavailable, "compute"},
		{"unknown compute", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionBDF].AMDPartition.Compute.Value = "UNKNOWN" }, model.StatusUnavailable, "compute"},
		{"wrong dimension", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionBDF].AMDPartition.Compute.Value = "NPS2" }, model.StatusUnavailable, "compute"},
		{"missing memory", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI[partitionBDF].AMDPartition.Memory = host.PartitionMode{Error: "unreadable"}
		}, model.StatusUnavailable, "memory"},
		{"peer unreadable", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI[partitionPeer].AMDPartition.Memory = host.PartitionMode{Error: "unreadable"}
		}, model.StatusUnavailable, partitionPeer},
		{"peer absent", func(_ *model.Snapshot, e *host.Evidence) { delete(e.PCI, partitionPeer) }, model.StatusUnavailable, partitionPeer},
		{"missing hive", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionBDF].AMDPartition.HiveID = "" }, model.StatusUnavailable, "hive"},
		{"incomplete hive", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionBDF].AMDPartition.HiveError = "incomplete" }, model.StatusUnavailable, "hive"},
		{"wrong peer hive", func(_ *model.Snapshot, e *host.Evidence) { e.PCI[partitionPeer].AMDPartition.HiveID = "99" }, model.StatusUnavailable, "hive"},
		{"hive omits self", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI[partitionBDF].AMDPartition.HiveMembers = []string{partitionPeer}
		}, model.StatusUnavailable, "hive"},
		{"known mismatch beats incomplete hive", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI[partitionBDF].AMDPartition.Compute.Value = "CPX"
			e.PCI[partitionBDF].AMDPartition.HiveError = "incomplete"
		}, model.StatusFail, "CPX"},
		{"local memory mismatch beats missing hive", func(_ *model.Snapshot, e *host.Evidence) {
			e.PCI[partitionBDF].AMDPartition.Memory.Value = "NPS1"
			e.PCI[partitionBDF].AMDPartition.HiveMembers = nil
		}, model.StatusFail, "NPS1"},
		{"old evidence", func(_ *model.Snapshot, e *host.Evidence) {
			e.Version = 1
			e.PCI[partitionBDF] = host.PCIDevice{Driver: "amdgpu"}
		}, model.StatusUnavailable, "partition evidence"},
		{"off node", func(_ *model.Snapshot, e *host.Evidence) { e.NodeName = "node-b" }, model.StatusUnavailable, "node-b"},
		{"host GPU absent", func(_ *model.Snapshot, e *host.Evidence) { delete(e.PCI, partitionBDF) }, model.StatusUnavailable, "not found"},
		{"unallocated", func(s *model.Snapshot, _ *host.Evidence) { s.ResourceClaims[0].Status.Allocation = nil }, model.StatusUnavailable, "not allocated"},
		{"empty allocation", func(s *model.Snapshot, _ *host.Evidence) { s.ResourceClaims[0].Status.Allocation.Devices.Results = nil }, model.StatusUnavailable, "no device"},
		{"admin access", func(s *model.Snapshot, _ *host.Evidence) {
			s.ResourceClaims[0].Status.Allocation.Devices.Results[0].AdminAccess = ptr.To(true)
		}, model.StatusUnavailable, "administrative"},
		{"missing expected memory", func(s *model.Snapshot, _ *host.Evidence) {
			delete(s.ResourceSlices[0].Spec.Devices[0].Attributes, "memoryPartition")
		}, model.StatusUnavailable, "memoryPartition"},
		{"missing BDF", func(s *model.Snapshot, _ *host.Evidence) {
			delete(s.ResourceSlices[0].Spec.Devices[0].Attributes, pciKey)
		}, model.StatusUnavailable, "attribute"},
		{"unsupported NVIDIA", func(s *model.Snapshot, _ *host.Evidence) {
			s.ResourceClaims[0].Status.Allocation.Devices.Results[0].Driver = "gpu.nvidia.com"
		}, model.StatusUnavailable, "unsupported"},
		{"missing device", func(s *model.Snapshot, _ *host.Evidence) { s.ResourceSlices[0].Spec.Devices = nil }, model.StatusUnavailable, "not published"},
		{"incomplete pool", func(s *model.Snapshot, _ *host.Evidence) { s.ResourceSlices[0].Spec.Pool.ResourceSliceCount = 2 }, model.StatusUnavailable, "incomplete"},
		{"invalid pool", func(s *model.Snapshot, _ *host.Evidence) {
			s.ResourceSlices[0].Spec.Devices = append(s.ResourceSlices[0].Spec.Devices, s.ResourceSlices[0].Spec.Devices[0])
		}, model.StatusUnavailable, "invalid"},
		{"stale device", func(s *model.Snapshot, _ *host.Evidence) {
			s.ResourceSlices = append(s.ResourceSlices, slicePool("new", "gpu.amd.com", "p", 2, 1, dev("other", nil)))
		}, model.StatusUnavailable, "stale"},
		{"unknown node", func(s *model.Snapshot, _ *host.Evidence) { s.ResourceSlices[0].Spec.NodeName = nil }, model.StatusUnavailable, "node"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, e := partitionFixture()
			tc.modify(&s, &e)
			r := one(t, Partition("c", "demo"), withHost(s, e))
			wantStatus(t, r, tc.status, tc.reason)
			if r.Subject == "" {
				t.Fatal("lost allocation identity")
			}
		})
	}
}

func TestPartitionPartialEvidenceAndNoHost(t *testing.T) {
	s, e := partitionFixture()
	e.PCI[partitionPeer].AMDPartition.Memory = host.PartitionMode{Error: "unreadable"}
	r := one(t, Partition("demo/c", ""), withHost(s, e))
	compute := r.Details["compute"].(PartitionComparison)
	if compute.Status != model.StatusPass || compute.Observed != "DPX" {
		t.Fatalf("%+v", r)
	}
	for _, part := range []string{partitionBDF, "DPX", "NPS2", partitionPeer} {
		if !strings.Contains(fmt.Sprint(r.Details["reason"]), part) {
			t.Fatalf("missing partial evidence %s: %+v", part, r)
		}
	}
	r = one(t, Partition("c", "demo"), s)
	wantStatus(t, r, model.StatusUnavailable, "no host evidence")
	if r.Details["bdf"] != partitionBDF {
		t.Fatalf("lost allocated metadata: %+v", r)
	}
}

func TestPartitionPodMappingAndAmbiguity(t *testing.T) {
	s, e := partitionFixture()
	s.Pods = []model.PodRef{podOn("demo", "app", uidA, "node-a", "c", "missing")}
	rs := run(Partition("app", "demo"), withHost(s, e))
	if len(rs) != 2 {
		t.Fatalf("missing unresolved claim: %+v", rs)
	}
	var pass, unavailable int
	for _, r := range rs {
		if r.Status == model.StatusPass {
			pass++
		}
		if r.Status == model.StatusUnavailable {
			unavailable++
		}
	}
	if pass != 1 || unavailable != 1 {
		t.Fatalf("%+v", rs)
	}
	s.Pods[0].ResourceClaims = s.Pods[0].ResourceClaims[:1]
	s.Pods[0].NodeName = "node-b"
	wantStatus(t, one(t, Partition("app", "demo"), withHost(s, e)), model.StatusUnavailable, "node-b")
	s.Pods[0].NodeName = ""
	wantStatus(t, one(t, Partition("app", "demo"), withHost(s, e)), model.StatusUnavailable, "not scheduled")
	s.Pods = []model.PodRef{podOn("other", "c", uidA, "node-a")}
	wantStatus(t, one(t, Partition("c", ""), withHost(s, e)), model.StatusUnavailable, "ambiguous")
	// Targeted checks do not need outside-namespace allocation accounting.
	s.Namespace = "demo"
	s.Collection["globalallocations"] = model.CollectionStatus{State: model.StateForbidden}
	wantStatus(t, one(t, Partition("c", "demo"), withHost(s, e)), model.StatusPass, "")
}

func TestPartitionGeneratedClaim(t *testing.T) {
	s, e := partitionFixture()
	s.Pods = []model.PodRef{{Namespace: "demo", Name: "app", UID: types.UID(uidA), NodeName: "node-a", ResourceClaims: []corev1.PodResourceClaim{{Name: "gpu", ResourceClaimTemplateName: ptr.To("template")}}}}
	wantStatus(t, one(t, Partition("app", "demo"), withHost(s, e)), model.StatusUnavailable, "not created")
	s.Pods[0].ResourceClaimStatuses = []corev1.PodResourceClaimStatus{{Name: "gpu", ResourceClaimName: ptr.To("c")}}
	s.ResourceClaims[0].OwnerReferences = []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: "app", UID: types.UID(uidA), Controller: ptr.To(true)}}
	wantStatus(t, one(t, Partition("app", "demo"), withHost(s, e)), model.StatusPass, "")
	s.ResourceClaims[0].OwnerReferences[0].UID = "different"
	wantStatus(t, one(t, Partition("app", "demo"), withHost(s, e)), model.StatusUnavailable, "owner")
}

func TestPartitionNodeSelectorAndPerDeviceNode(t *testing.T) {
	s, e := partitionFixture()
	sl := &s.ResourceSlices[0]
	sl.Spec.NodeName = nil
	sl.Spec.NodeSelector = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "gpu", Operator: corev1.NodeSelectorOpIn, Values: []string{"amd"}}}}}}
	s.Nodes = []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "node-a", Labels: map[string]string{"gpu": "amd"}}}}
	wantStatus(t, one(t, Partition("c", "demo"), withHost(s, e)), model.StatusPass, "")
	s.Nodes = append(s.Nodes, corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-b", Labels: map[string]string{"gpu": "amd"}}})
	wantStatus(t, one(t, Partition("c", "demo"), withHost(s, e)), model.StatusUnavailable, "node")
	sl.Spec.NodeSelector = nil
	sl.Spec.PerDeviceNodeSelection = ptr.To(true)
	sl.Spec.Devices[0].NodeName = ptr.To("node-a")
	wantStatus(t, one(t, Partition("c", "demo"), withHost(s, e)), model.StatusPass, "")
}

func TestPartitionAllocationNodeSelector(t *testing.T) {
	for _, tc := range []struct {
		name, node string
		nodes      bool
		status     model.Status
	}{
		{"excludes evidence node", "node-b", true, model.StatusUnavailable},
		{"matches evidence node", "node-a", true, model.StatusPass},
		{"missing node observation", "node-a", false, model.StatusUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, e := partitionFixture()
			s.ResourceClaims[0].Status.Allocation.NodeSelector = &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{tc.node}}}}}}
			if tc.nodes {
				s.Nodes = []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "node-a"}}}
			}
			wantStatus(t, one(t, Partition("c", "demo"), withHost(s, e)), tc.status, "")
		})
	}
}

func TestPartitionReconcilesHiveMembership(t *testing.T) {
	for _, tc := range []struct {
		name                string
		missingID, mismatch bool
		status              model.Status
	}{
		{"contradictory mirror with mismatch", false, true, model.StatusFail},
		{"contradictory mirror with matching modes", false, false, model.StatusUnavailable},
		{"missing peer ID preserves mismatch", true, true, model.StatusFail},
		{"missing peer ID leaves corroboration unavailable", true, false, model.StatusUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, e := partitionFixture()
			if tc.missingID {
				e.PCI[partitionPeer].AMDPartition.HiveID = ""
				e.PCI[partitionPeer].AMDPartition.HiveError = "unreadable"
			} else {
				e.PCI[partitionBDF].AMDPartition.HiveMembers = []string{partitionBDF}
			}
			if tc.mismatch {
				e.PCI[partitionPeer].AMDPartition.Memory.Value = "NPS1"
			}
			r := one(t, Partition("c", "demo"), withHost(s, e))
			wantStatus(t, r, tc.status, partitionPeer)
			h := r.Details["hive"].(PartitionHive)
			if h.Complete || len(h.Peers) != 2 || h.Peers[1].Memory.Observed == "" {
				t.Fatalf("lost partial observations: %+v", h)
			}
			if tc.mismatch && h.Peers[1].Memory.Status != model.StatusFail {
				t.Fatalf("known mismatch hidden: %+v", h)
			}
		})
	}
}
