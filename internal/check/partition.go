package check

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/utils/ptr"

	"github.com/johnahull/k8s-dra-inspect/internal/adapters/host"
	"github.com/johnahull/k8s-dra-inspect/internal/driverext"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

// NamePartition identifies the targeted host-backed profile check.
const NamePartition = "check.partition"

// PartitionComparison retains partial observations when full verification is unavailable.
type PartitionComparison struct {
	Expected  string       `json:"expected,omitempty"`
	Attribute string       `json:"attribute,omitempty"`
	Observed  string       `json:"observed,omitempty"`
	Status    model.Status `json:"status"`
	Reason    string       `json:"reason,omitempty"`
}

// PartitionPeer is one GPU's independent memory comparison.
type PartitionPeer struct {
	BDF    string              `json:"bdf"`
	Memory PartitionComparison `json:"memory"`
}

// PartitionHive is coverage of the current AMD hive-wide memory requirement.
type PartitionHive struct {
	ID       string          `json:"id,omitempty"`
	Peers    []PartitionPeer `json:"peers"`
	Status   model.Status    `json:"status"`
	Complete bool            `json:"complete"`
	Reason   string          `json:"reason,omitempty"`
}

// Partition compares allocated AMD profiles with captured per-GPU sysfs values.
// A mismatch describes the observation, not whether NodePrepareResources finished.
func Partition(target, namespace string) Check {
	return func(_ context.Context, snap model.Snapshot) []model.Result {
		if r, bad := Need(snap, NamePartition, "resourceclaims"); bad {
			return r
		}
		targets, out := partitionTargets(snap, target, namespace)
		idx := model.NewAllocationDeviceIndex(snap)
		pools := model.SelectGenerations(snap)
		ev, unavailable, haveHost := loadHost(snap, NamePartition)
		hostReason := ""
		if !haveHost {
			hostReason, _ = unavailable[0].Details["reason"].(string)
		}
		for _, t := range targets {
			c := t.claim
			claimName := c.Namespace + "/" + c.Name
			if c.Status.Allocation == nil {
				out = append(out, single(NamePartition, model.StatusUnavailable, claimName, "claim is not allocated")...)
				continue
			}
			if len(c.Status.Allocation.Devices.Results) == 0 {
				out = append(out, single(NamePartition, model.StatusUnavailable, claimName, "allocation has no device results")...)
			}
			for _, a := range c.Status.Allocation.Devices.Results {
				r := model.Result{Check: NamePartition, Subject: claimName + "/" + a.Request + ":" + devName(a), Details: map[string]any{
					"claim": claimName, "request": a.Request, "driver": a.Driver, "pool": a.Pool, "device": a.Device,
				}}
				out = append(out, partitionDevice(snap, idx, pools, ev, hostReason, t.pods, c.Status.Allocation.NodeSelector, a, r))
			}
		}
		slices.SortFunc(out, func(a, b model.Result) int { return strings.Compare(a.Subject, b.Subject) })
		return out
	}
}

func partitionUnavailable(r model.Result, reason string) model.Result {
	if bdf, _ := r.Details["bdf"].(string); bdf != "" {
		reason = bdf + ": " + reason
	}
	if p, ok := r.Details["profile"].(driverext.AMDPartitionProfile); ok {
		reason += fmt.Sprintf(" (allocated %s/%s)", orUnknownMode(p.Compute.Value), orUnknownMode(p.Memory.Value))
	}
	r.Status = model.StatusUnavailable
	r.Details["reason"] = reason
	r.Findings = []model.Finding{{Kind: model.KindUnavailable, Status: r.Status, Text: reason}}
	return r
}

func partitionDevice(snap model.Snapshot, idx model.AllocationDeviceIndex, pools map[model.PoolKey]model.PoolSel, ev host.Evidence, hostReason string, pods []*corev1.Pod, allocationSelector *corev1.NodeSelector, a resourcev1.DeviceRequestAllocationResult, r model.Result) model.Result {
	if a.Driver != "gpu.amd.com" {
		return partitionUnavailable(r, "partition readback is unsupported for driver "+a.Driver)
	}
	if rs, bad := Need(snap, NamePartition, "resourceslices"); bad {
		return partitionUnavailable(r, rs[0].Details["reason"].(string))
	}
	d := idx.Resolve(a.Driver, a.Pool, a.Device)
	switch d.State {
	case model.DeviceMissing:
		return partitionUnavailable(r, "allocated device is not published in ResourceSlices")
	case model.DeviceStale:
		return partitionUnavailable(r, "allocated device is only published in a stale pool generation")
	}
	pool := pools[model.PoolKey{a.Driver, a.Pool}]
	if pool.Invalid || pool.Incomplete {
		return partitionUnavailable(r, "allocated device's pool is invalid or incomplete")
	}
	profile := driverext.DecodeAMDPartition(d.Device)
	r.Details["profile"] = profile
	r.Details["bdf"] = profile.PCI.Value
	if profile.PCI.Error != "" {
		return partitionUnavailable(r, profile.PCI.Error)
	}
	node := model.ScopeOf(d.Slice, &d.Device)
	nodeName := node.NodeName
	if nodeName == "" && node.NodeSelector != nil && snap.Collection["nodes"].State == model.StateOK {
		nodes := make([]*corev1.Node, len(snap.Nodes))
		for i := range snap.Nodes {
			nodes[i] = &snap.Nodes[i]
		}
		if names, err := node.Nodes(nodes); err == nil && len(names) == 1 {
			nodeName = names[0]
		}
	}
	if nodeName == "" {
		return partitionUnavailable(r, "allocated device is not tied to one known node")
	}
	r.Details["nodeName"] = nodeName
	if allocationSelector != nil {
		if rs, bad := Need(snap, NamePartition, "nodes"); bad {
			return partitionUnavailable(r, "cannot verify allocation node selector: "+rs[0].Details["reason"].(string))
		}
		var actual *corev1.Node
		for i := range snap.Nodes {
			if snap.Nodes[i].Name == nodeName {
				actual = &snap.Nodes[i]
				break
			}
		}
		if actual == nil {
			return partitionUnavailable(r, "cannot verify allocation node selector: node "+nodeName+" is not in the snapshot")
		}
		if matches, err := (model.NodeScope{NodeSelector: allocationSelector}).Matches(actual); err != nil || !matches {
			return partitionUnavailable(r, "allocation node selector does not establish placement on node "+nodeName)
		}
	}
	var podNames []string
	for _, p := range pods {
		podNames = append(podNames, p.Namespace+"/"+p.Name)
		if p.Spec.NodeName == "" {
			return partitionUnavailable(r, "pod "+p.Namespace+"/"+p.Name+" is not scheduled")
		}
		if p.Spec.NodeName != nodeName {
			return partitionUnavailable(r, "pod "+p.Namespace+"/"+p.Name+" is on node "+p.Spec.NodeName+" but device is on node "+nodeName)
		}
	}
	slices.Sort(podNames)
	if len(podNames) > 0 {
		r.Details["pods"] = podNames
	}
	if hostReason != "" {
		return partitionUnavailable(r, hostReason)
	}
	if ev.NodeName != nodeName {
		return partitionUnavailable(r, offNodeReason(ev.NodeName, "device", nodeName))
	}
	hardware, ok := ev.PCI[profile.PCI.Value]
	if !ok {
		return partitionUnavailable(r, "device not found in host evidence")
	}
	p := hardware.AMDPartition
	if p == nil {
		return partitionUnavailable(r, "no AMD partition evidence for device; recapture on the node with amdgpu sysfs available")
	}
	if ptr.Deref(a.AdminAccess, false) {
		profile.Compute.Error = "administrative access does not require the advertised profile to be applied"
		profile.Memory.Error = profile.Compute.Error
		r.Details["adminAccess"] = true
	}
	compute := comparePartition(profile.Compute, p.Compute, true)
	memory := comparePartition(profile.Memory, p.Memory, false)
	hive := comparePartitionHive(ev, profile.PCI.Value, p, profile.Memory)
	r.Details["compute"], r.Details["memory"], r.Details["hive"] = compute, memory, hive
	r.Status = worst([]finding{{status: compute.Status}, {status: memory.Status}, {status: hive.Status}})
	summary := fmt.Sprintf("%s: allocated %s/%s, observed %s/%s; hive memory %s", profile.PCI.Value,
		orUnknownMode(profile.Compute.Value), orUnknownMode(profile.Memory.Value), orUnknownMode(compute.Observed), orUnknownMode(memory.Observed), hive.Status)
	r.Details["summary"] = summary
	if r.Status != model.StatusPass {
		var reasons []string
		for _, dimension := range []struct {
			name string
			c    PartitionComparison
		}{{"compute", compute}, {"memory", memory}} {
			if dimension.c.Reason != "" {
				reasons = append(reasons, dimension.name+": "+dimension.c.Reason)
			}
		}
		if hive.Reason != "" {
			reasons = append(reasons, "hive: "+hive.Reason)
		}
		reason := summary + "; " + strings.Join(reasons, "; ")
		r.Details["reason"] = reason
		kind := model.KindOther
		if r.Status == model.StatusUnavailable {
			kind = model.KindUnavailable
		}
		r.Findings = []model.Finding{{Kind: kind, Status: r.Status, Text: reason}}
	}
	r.Details["note"] = "observed at collection time; allocation does not prove hardware preparation has completed"
	return r
}

func comparePartition(expected driverext.PartitionAttribute, observed host.PartitionMode, compute bool) PartitionComparison {
	c := PartitionComparison{Expected: expected.Value, Attribute: expected.Key, Status: model.StatusUnavailable}
	value := strings.ToUpper(strings.TrimSpace(observed.Value))
	valid := slices.Contains([]string{"NPS1", "NPS2", "NPS4", "NPS8"}, value)
	if compute {
		valid = slices.Contains([]string{"SPX", "DPX", "TPX", "QPX", "CPX"}, value)
	}
	if observed.Error == "" && valid {
		c.Observed = value
	}
	switch {
	case expected.Error != "":
		c.Reason = expected.Error
	case expected.Value == "":
		c.Reason = "expected mode unavailable"
	case observed.Error != "":
		c.Reason = observed.Error
	case !valid:
		c.Reason = "observed mode is missing, unknown or unsupported"
	case expected.Value != value:
		c.Status = model.StatusFail
		c.Reason = "expected " + expected.Value + ", observed " + value
	default:
		c.Status = model.StatusPass
	}
	return c
}

// Today's AMD memory requirement spans the actual hive. Per-GPU observations
// stay independent so a future per-GPU requirement only changes this comparison.
func comparePartitionHive(ev host.Evidence, self string, p *host.AMDPartition, expected driverext.PartitionAttribute) PartitionHive {
	h := PartitionHive{ID: p.HiveID, Peers: []PartitionPeer{}, Status: model.StatusPass, Complete: true}
	var reasons []string
	incomplete := func(reason string) {
		h.Complete = false
		h.Status = worst([]finding{{status: h.Status}, {status: model.StatusUnavailable}})
		reasons = append(reasons, reason)
	}
	if p.HiveID == "" || p.HiveError != "" || !slices.Contains(p.HiveMembers, self) {
		incomplete("hive membership is missing, unreadable or incomplete")
	}
	memberSet := map[string]bool{self: true}
	for _, bdf := range p.HiveMembers {
		memberSet[bdf] = true
	}
	// Hive directories are mirrored. Include corroborating evidence so an
	// incomplete view on the allocated GPU cannot hide a captured peer.
	if p.HiveID != "" {
		for bdf, device := range ev.PCI {
			if peer := device.AMDPartition; peer != nil && peer.HiveID == p.HiveID {
				memberSet[bdf] = true
				for _, member := range peer.HiveMembers {
					memberSet[member] = true
				}
			}
		}
	}
	members := slices.Sorted(maps.Keys(memberSet))
	for _, bdf := range members {
		peer := ev.PCI[bdf].AMDPartition
		c := PartitionComparison{Expected: expected.Value, Attribute: expected.Key, Status: model.StatusUnavailable, Reason: "memory partition evidence unavailable"}
		if peer != nil {
			c = comparePartition(expected, peer.Memory, false)
			if p.HiveID == "" || (peer.HiveID != "" && peer.HiveID != p.HiveID) {
				c.Status, c.Reason = model.StatusUnavailable, "conflicting or missing hive identity"
			}
			mirror := slices.Clone(peer.HiveMembers)
			slices.Sort(mirror)
			if peer.HiveID == "" || peer.HiveError != "" || !slices.Equal(mirror, members) {
				incomplete(bdf + ": hive membership is unavailable or inconsistent with captured peers " + strings.Join(members, ", "))
			}
		}
		h.Peers = append(h.Peers, PartitionPeer{BDF: bdf, Memory: c})
		if c.Status == model.StatusUnavailable {
			h.Complete = false
		}
		h.Status = worst([]finding{{status: h.Status}, {status: c.Status}})
		if c.Reason != "" {
			reasons = append(reasons, bdf+": "+c.Reason)
		}
	}
	h.Reason = strings.Join(reasons, "; ")
	return h
}

func orUnknownMode(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
