package view

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/johnahull/k8s-dra-inspect/internal/analyze"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
)

// Partitions renders only analyzer results, never ResourceSlices or host evidence.
func Partitions(p *render.Printer, _ model.Snapshot, results []model.Result) {
	p.Banner("DRA GPU Partition Inventory")
	p.Line(0, "Published/allocated DRA data only; free means unallocated, not guaranteed schedulability.")
	for _, r := range results {
		if r.Status == model.StatusUnavailable {
			continue
		}
		var dec decoder
		g := detail[analyze.PartitionGPU](&dec, r, "inventory")
		if g.GPU == "" {
			p.Line(0, "%s: %s", r.Subject, detStr(r, "summary"))
			continue
		}
		p.Blank()
		p.Line(0, "%s", g.Scope.String())
		p.Line(2, "└─ %s/%s", g.Driver, g.Pool)
		identity := g.GPU
		if g.BDF != "" && g.BDF != g.GPU {
			identity += " (" + g.BDF + ")"
		}
		p.Line(4, "└─ GPU %s (%s)", identity, g.State)
		p.Line(6, "%s", analyze.PartitionSummary(g))
		for _, slot := range g.Slots {
			if len(slot.Cells) > 0 && len(slot.Cells) <= 32 {
				var cells strings.Builder
				for _, cell := range slot.Cells {
					if cell == 0 {
						cells.WriteString("[·]")
					} else {
						fmt.Fprintf(&cells, "[%d]", cell)
					}
				}
				p.Line(6, "%s %s", slot.Profile, cells.String())
				p.Line(8, "· free; numbers identify allocations, not physical partition IDs")
			}
		}
		offered := []string{}
		dynamic := false
		for _, d := range g.Devices {
			if d.Profile != "" {
				offered = append(offered, d.Profile)
			}
			if d.Kind == "dynamic" {
				dynamic = true
				if len(d.Allocations) == 0 {
					continue
				}
			}
			p.Line(6, "├─ %s: %s %s", d.Name, d.Kind, d.Profile)
			legend := 0
			for _, a := range d.Allocations {
				label := "admin"
				if !a.Admin {
					legend++
					label = fmt.Sprint(legend)
				}
				p.Line(8, "%s → claim %s request %s (dedicated=%t)", label, a.Claim, a.Request, a.Dedicated)
				for _, pod := range a.Pods {
					p.Line(10, "└─ Pod %s", pod)
				}
			}
			for _, t := range d.Taints {
				p.Line(8, "taint: %s", t.String())
			}
			for _, k := range slices.Sorted(maps.Keys(d.RemainingCapacity)) {
				p.Line(8, "consumable share capacity %s remaining %s", k, d.RemainingCapacity[k])
			}
		}
		if g.State == "unallocated" || dynamic {
			slices.Sort(offered)
			p.Line(6, "Offered alternatives (not additive): %s", strings.Join(slices.Compact(offered), ", "))
		}
		for _, w := range g.Warnings {
			p.Note(6, model.StatusWarn, w)
		}
		for _, f := range g.Failures {
			p.Note(6, model.StatusFail, f)
		}
		dec.flush(p, 6)
	}
}
