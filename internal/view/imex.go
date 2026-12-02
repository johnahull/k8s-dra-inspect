package view

import (
	"fmt"

	"github.com/johnahull/k8s-dra-inspect/internal/inspect"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
)

// IMEX renders only inspector results, so all formats use the same analysis.
func IMEX(p *render.Printer, _ model.Snapshot, results []model.Result) {
	p.Banner("DRA IMEX Inventory")
	p.Line(0, "Counts describe published DRA devices; runtime readiness and physical channel totals are unknown.")
	for _, r := range results {
		if r.Status == model.StatusUnavailable {
			continue
		}
		p.Blank()
		if r.Details["state"] == "not-published" {
			p.Line(0, "%s", detStr(r, "reason"))
			continue
		}
		p.Line(0, "%s (pool %s, driver %s)", detStr(r, "scope"), detStr(r, "pool"), detStr(r, "driver"))
		allocated := "unknown"
		if r.Details["allocatedChannelDevices"] != nil {
			allocated = fmt.Sprint(r.Details["allocatedChannelDevices"])
		}
		p.Line(2, "Published: %v channel devices, %v daemon devices; allocated channel devices: %s", r.Details["publishedChannelDevices"], r.Details["publishedDaemonDevices"], allocated)
		var d decoder
		for _, dev := range detail[[]inspect.IMEXDeviceDetail](&d, r, "devices") {
			id := "unknown"
			if dev.PublishedID != nil {
				id = fmt.Sprint(*dev.PublishedID)
			}
			p.Line(4, "%s: type=%s publishedID=%s shared=%t", dev.Name, dev.Kind, id, dev.AllowMultipleAllocations)
			if dev.CliqueID != "" {
				p.Line(6, "cliqueID=%s", dev.CliqueID)
			}
			for _, claim := range dev.Claims {
				p.Line(6, "claim: %s", claim)
			}
		}
		notes(p, 2, r, nil)
		d.flush(p, 2)
	}
}
