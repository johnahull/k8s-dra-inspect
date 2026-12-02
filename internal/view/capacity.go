package view

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
)

// Capacity prints each device whose capacity is consumed: consumed of
// published with what remains, the claims using it, then the findings.
func Capacity(p *render.Printer, _ model.Snapshot, results []model.Result) {
	eachResult(p, "Device Capacity", results, "no device allocations to check", func(r model.Result, d *decoder) {
		p.Line(0, "%s", p.Bold(r.Subject))
		caps := detail[map[string]map[string]string](d, r, "capacities")
		if len(caps) == 0 {
			p.Line(2, "%s", detStr(r, "summary"))
		}
		for _, name := range slices.Sorted(maps.Keys(caps)) {
			c := caps[name]
			if r.Details["accountingComplete"] == false {
				p.Line(2, "%s: %s of %s recorded as consumed (recorded remainder %s; actual remaining unknown)", name, c["consumed"], c["published"], c["remaining"])
			} else {
				p.Line(2, "%s: %s of %s consumed (remaining %s)", name, c["consumed"], c["published"], c["remaining"])
			}
		}
		for _, by := range detail[[]string](d, r, "allocatedBy") {
			p.Line(2, "used by %s", by)
		}
		policy := map[string]int{}
		contexts := map[string]bool{}
		count := 0
		for _, f := range r.Findings {
			if f.Kind == model.KindCapacityPolicy {
				policy[f.Head]++
				count++
				for _, context := range f.Items {
					contexts[context] = true
				}
			}
		}
		if count > 0 {
			p.Note(2, model.StatusWarn, fmt.Sprintf("%d current-policy comparisons need attention; historical policy unknown", count))
			for _, summary := range slices.Sorted(maps.Keys(policy)) {
				p.Prose(4, 2, fmt.Sprintf("%s (%s)", summary, model.Plural(policy[summary], "allocation record", "allocation records")))
			}
			contextKeys := slices.Sorted(maps.Keys(contexts))
			if len(contextKeys) == 1 && !strings.Contains(contextKeys[0], "unavailable") {
				p.Prose(4, 2, contextKeys[0])
			}
			p.Line(4, "Claim and timing details: -o json")
		}
		if notes(p, 2, r, nil, model.KindCapacityPolicy) == 0 {
			if len(caps) > 0 {
				p.Note(2, model.StatusPass, "within published capacity")
			} else {
				p.Note(2, render.Info, "allocation observed in collected claims")
			}
		}
	})
}
