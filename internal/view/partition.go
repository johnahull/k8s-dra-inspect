package view

import (
	"fmt"

	"github.com/johnahull/k8s-dra-inspect/internal/check"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
)

// Partition keeps allocated expectations separate from host observations.
func Partition(p *render.Printer, _ model.Snapshot, results []model.Result) {
	eachResult(p, "GPU Partition Check", results, "no allocated profiles to verify", func(r model.Result, d *decoder) {
		p.Line(0, "%s", p.Bold(detStr(r, "claim")))
		for _, pod := range detail[[]string](d, r, "pods") {
			p.Line(2, "pod: %s", pod)
		}
		p.Line(2, "request %s: %s/%s/%s", detStr(r, "request"), detStr(r, "driver"), detStr(r, "pool"), detStr(r, "device"))
		p.Line(2, "node: %s, BDF: %s", detStr(r, "nodeName"), detStr(r, "bdf"))
		for _, dimension := range []string{"compute", "memory"} {
			c := detail[check.PartitionComparison](d, r, dimension)
			text := fmt.Sprintf("%s: allocated %s, observed %s", dimension, orUnknown(c.Expected), orUnknown(c.Observed))
			if c.Reason != "" {
				text += " (" + c.Reason + ")"
			}
			p.Note(2, c.Status, text)
		}
		h := detail[check.PartitionHive](d, r, "hive")
		p.Line(2, "hive %s memory: %s (coverage complete: %s)", orUnknown(h.ID), h.Status, yesNo(h.Complete))
		for _, peer := range h.Peers {
			text := peer.BDF + ": observed " + orUnknown(peer.Memory.Observed)
			if peer.Memory.Reason != "" {
				text += " (" + peer.Memory.Reason + ")"
			}
			p.Note(4, peer.Memory.Status, text)
		}
		if !h.Complete {
			p.Note(2, model.StatusUnavailable, "hive verification is incomplete")
		}
		p.Note(2, render.Info, detStr(r, "note"))
	})
}
