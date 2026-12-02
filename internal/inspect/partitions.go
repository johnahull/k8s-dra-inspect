package inspect

import (
	"strings"

	"github.com/johnahull/k8s-dra-inspect/internal/analyze"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
)

// Partitions inventories published GPU resources without collecting host evidence.
func Partitions() Inspector {
	return Inspector{Spec: Spec{
		Columns: []render.Column{{Header: "NODE", Min: 8}, {Header: "DRIVER/POOL", Min: 12}, {Header: "GPU", Min: 12}, {Header: "CAPACITY", Min: 24}, {Header: "STATUS", Min: 7, Tone: render.StatusTone}},
		Row: func(r model.Result) []string {
			return []string{str(r, "scope"), str(r, "pool"), r.Subject, strings.Trim(str(r, "summary")+"; "+str(r, "reason"), "; "), string(r.Status)}
		},
	}, Run: func(s model.Snapshot) []model.Result {
		inventory := analyze.Partitions(s)
		out := []model.Result{}
		for _, g := range inventory.GPUs {
			status := model.StatusPass
			if len(g.Warnings) > 0 || len(inventory.Unavailable) > 0 {
				status = model.StatusWarn
			}
			if len(g.Failures) > 0 {
				status = model.StatusFail
			}
			reasons := append(append([]string{}, g.Warnings...), g.Failures...)
			out = append(out, model.Result{Check: NamePartitions, Status: status, Subject: g.GPU, Details: map[string]any{"scope": g.Scope.String(), "pool": g.Driver + "/" + g.Pool, "inventory": g, "summary": analyze.PartitionSummary(g), "reason": strings.Join(reasons, "; ")}})
		}
		if len(inventory.Pending) > 0 {
			out = append(out, model.Result{Check: NamePartitions, Status: model.StatusWarn, Subject: "pending claims", Details: map[string]any{"summary": strings.Join(inventory.Pending, "; "), "pending": inventory.Pending}})
		}
		for _, reason := range inventory.Unavailable {
			out = append(out, model.Result{Check: NamePartitions, Status: model.StatusUnavailable, Subject: "coverage", Details: map[string]any{"reason": reason}})
		}
		if len(out) == 0 {
			out = append(out, model.Result{Check: NamePartitions, Status: model.StatusPass, Details: map[string]any{"summary": "no GPU partition resources published"}})
		}
		return out
	}}
}
