package check

import (
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"

	"github.com/johnahull/k8s-dra-inspect/internal/analyze"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

type partitionTarget struct {
	claim *resourcev1.ResourceClaim
	pods  []*corev1.Pod
}

func partitionTargets(snap model.Snapshot, target, namespace string) ([]partitionTarget, []model.Result) {
	ns, name := namespace, target
	if a, b, ok := strings.Cut(target, "/"); ok {
		ns, name = a, b
	}
	if name == "" {
		return nil, single(NamePartition, model.StatusUnavailable, target, "a pod or claim name is required")
	}
	wanted := map[string]bool{}
	namespaces := map[string]bool{}
	var pods []*corev1.Pod
	for i := range snap.ResourceClaims {
		c := &snap.ResourceClaims[i]
		if c.Name == name && (ns == "" || c.Namespace == ns) {
			wanted[c.Namespace+"/"+c.Name] = true
			namespaces[c.Namespace] = true
		}
	}
	if snap.Collection["pods"].State == model.StateOK {
		for _, p := range snap.Pods {
			if p.Name == name && (ns == "" || p.Namespace == ns) {
				pods = append(pods, p.Pod())
				namespaces[p.Namespace] = true
			}
		}
	} else if len(wanted) == 0 {
		r, _ := Need(snap, NamePartition, "pods")
		return nil, r
	}
	if len(namespaces) > 1 {
		return nil, single(NamePartition, model.StatusUnavailable, target, "target is ambiguous across namespaces; use namespace/name or -n")
	}
	claims := make([]*resourcev1.ResourceClaim, len(snap.ResourceClaims))
	for i := range snap.ResourceClaims {
		claims[i] = &snap.ResourceClaims[i]
	}
	mapping := analyze.MapClaims(pods, claims)
	var out []partitionTarget
	for _, use := range mapping.Claims {
		var consumers []*corev1.Pod
		for _, c := range use.Consumers {
			if c.Pod != nil {
				consumers = append(consumers, c.Pod)
			}
		}
		if wanted[use.Claim.Namespace+"/"+use.Claim.Name] || len(consumers) > 0 {
			out = append(out, partitionTarget{claim: use.Claim, pods: consumers})
		}
	}
	var results []model.Result
	for _, missing := range mapping.Missing {
		subject := missing.Pod.Namespace + "/" + missing.Pod.Name + "/" + missing.PodClaim
		results = append(results, single(NamePartition, model.StatusUnavailable, subject, missing.Reason)...)
	}
	if len(out) == 0 && len(results) == 0 {
		reason := "no pod or claim named " + target
		if len(pods) > 0 {
			reason = "pod has no ResourceClaims to verify"
		}
		results = single(NamePartition, model.StatusUnavailable, target, reason)
	}
	slices.SortFunc(out, func(a, b partitionTarget) int {
		return strings.Compare(a.claim.Namespace+"/"+a.claim.Name, b.claim.Namespace+"/"+b.claim.Name)
	})
	return out, results
}
