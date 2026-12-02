package view

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"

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
		stateTone := render.Muted
		switch g.State {
		case "allocated":
			stateTone = render.Blue
		case "unknown":
			stateTone = render.Yellow
		}
		p.Line(4, "└─ GPU %s (%s)", identity, p.Tint(stateTone, g.State))
		p.Line(6, "%s", analyze.PartitionSummary(g))
		for _, slot := range g.Slots {
			if len(slot.Cells) > 0 && len(slot.Cells) <= 32 {
				var cells []render.Span
				for _, cell := range slot.Cells {
					if cell == 0 {
						cells = append(cells, p.Tint(render.Green, "[·]"))
					} else {
						cells = append(cells, p.Tint(render.Blue, fmt.Sprintf("[%d]", cell)))
					}
				}
				p.Line(6, "%s %s", slot.Profile, render.Join(cells...))
				p.Line(8, "· free; numbers identify allocations, not physical partition IDs")
			}
		}
		offered := []string{}
		dynamic := false
		visible := []analyze.PartitionDevice{}
		for _, d := range g.Devices {
			if d.Profile != "" {
				offered = append(offered, d.Profile)
			}
			if d.Kind == "dynamic" {
				dynamic = true
				if len(d.Allocations) == 0 && len(d.Taints) == 0 {
					continue
				}
			}
			visible = append(visible, d)
		}
		for i, d := range visible {
			last := i == len(visible)-1
			trunk := p.Trunk(last)
			badge := p.Tint(render.Muted, "[offered]")
			for _, a := range d.Allocations {
				if !a.Admin {
					badge = p.Tint(render.Blue, "[allocated]")
					break
				}
			}
			taintBadge := p.Tint(render.Neutral, "")
			if len(d.Taints) > 0 {
				tone, glyph := render.Muted, "·"
				for _, t := range d.Taints {
					tt, gg := partitionTaintStyle(t)
					if tt == render.Red {
						tone, glyph = tt, gg
						break
					}
					if tt == render.Yellow {
						tone, glyph = tt, gg
					}
				}
				taintBadge = p.Tint(tone, " ["+glyph+" tainted]")
			}
			p.Line(6, "%s%s: %s %s %s%s", p.Branch(last), d.Name, d.Kind, d.Profile, badge, taintBadge)
			children := len(d.Allocations) + len(d.Taints) + len(d.RemainingCapacity)
			child := 0
			legend := 0
			for _, a := range d.Allocations {
				label := "admin"
				if !a.Admin {
					legend++
					label = fmt.Sprint(legend)
				}
				child++
				lastChild := child == children
				p.Line(6, "%s%s%s → claim %s request %s (dedicated=%t)", trunk, p.Branch(lastChild), label, a.Claim, a.Request, a.Dedicated)
				for j, pod := range a.Pods {
					p.Line(6, "%s%s%sPod %s", trunk, p.Trunk(lastChild), p.Branch(j == len(a.Pods)-1), pod)
				}
			}
			for _, t := range d.Taints {
				child++
				tone, glyph := partitionTaintStyle(t)
				p.Line(6, "%s%s%s taint: %s", trunk, p.Branch(child == children), p.Tint(tone, glyph), t.String())
			}
			for _, k := range slices.Sorted(maps.Keys(d.RemainingCapacity)) {
				child++
				p.Line(6, "%s%sconsumable share capacity %s remaining %s", trunk, p.Branch(child == children), k, d.RemainingCapacity[k])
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

func partitionTaintStyle(t analyze.DeviceTaint) (render.Tone, string) {
	if t.Blocks() {
		return render.Red, "✗"
	}
	if t.Effect == resourcev1.DeviceTaintEffectNone {
		return render.Muted, "·"
	}
	return render.Yellow, "?"
}
