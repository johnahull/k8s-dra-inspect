package inspect

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/structured"

	"github.com/johnahull/k8s-dra-inspect/internal/analyze"
	"github.com/johnahull/k8s-dra-inspect/internal/driverext"
	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/render"
)

// IMEXDeviceDetail retains each device's published metadata and allocation references.
type IMEXDeviceDetail struct {
	driverext.IMEXDevice
	Name                     string   `json:"name"`
	AllowMultipleAllocations bool     `json:"allowMultipleAllocations"`
	Claims                   []string `json:"claims"`
	Warning                  string   `json:"warning,omitempty"`
}

type imexGroup struct {
	result                       model.Result
	devices                      []IMEXDeviceDetail
	channels, daemons, allocated int
	cliques                      map[string]bool
}

// IMEX reports published channel devices, not physical channel totals or readiness.
func IMEX() Inspector {
	return Inspector{Spec: Spec{
		Columns: []render.Column{{Header: "SCOPE", Min: 8}, {Header: "POOL", Min: 8}, {Header: "DAEMONS", Min: 7}, {Header: "CHANNEL DEVS", Min: 12}, {Header: "ALLOCATED", Min: 9}, {Header: "CLIQUE", Min: 6}, {Header: "STATUS", Min: 6}, {Header: "NOTE", Min: 8, Truncate: render.TruncateTail}},
		Row: func(r model.Result) []string {
			usage := "unknown"
			if r.Details["allocatedChannelDevices"] != nil {
				usage = str(r, "allocatedChannelDevices")
			}
			return []string{str(r, "scope"), str(r, "pool"), str(r, "publishedDaemonDevices"), str(r, "publishedChannelDevices"), usage, str(r, "cliques"), string(r.Status), str(r, "reason")}
		},
	}, Run: runIMEX}
}

func runIMEX(s model.Snapshot) []model.Result {
	if r, ok := unavailable(s, NameIMEX); ok {
		return r
	}
	cur, sel := model.CurrentSlices(s)
	data := analyze.FromModel(s)
	allocations := analyze.BuildAllocations(data.ResourceClaims, true)
	usage, scope := model.DeviceUsage(s, nil)
	groups := map[string]*imexGroup{}
	seen := map[model.DeviceKey]bool{}
	slices.SortFunc(cur, func(a, b resourcev1.ResourceSlice) int { return strings.Compare(a.Name, b.Name) })
	for _, sl := range cur {
		decode, ok := driverext.LookupIMEX(sl.Spec.Driver)
		if !ok {
			continue
		}
		pool := sel[model.PoolKey{sl.Spec.Driver, sl.Spec.Pool.Name}]
		addGroup := func(ns model.NodeScope) *imexGroup {
			// Keep selector structure in the key; a selector is not a separate device per matching node.
			keyBytes, _ := json.Marshal(ns)
			key := sl.Spec.Driver + "/" + sl.Spec.Pool.Name + "/" + string(keyBytes)
			g := groups[key]
			if g != nil {
				return g
			}
			g = &imexGroup{result: model.Result{Check: NameIMEX, Status: model.StatusPass, Subject: sl.Spec.Driver + "/" + sl.Spec.Pool.Name + "/" + ns.String(), Details: map[string]any{"driver": sl.Spec.Driver, "pool": sl.Spec.Pool.Name, "scope": ns.String(), "generation": pool.Gen, "nodeScope": ns}}, cliques: map[string]bool{}}
			if pool.Incomplete {
				imexWarn(g, model.KindIncomplete, incompleteReason(sl.Spec.Pool.Name))
			}
			if pool.Invalid {
				imexWarn(g, model.KindInvalid, invalidReason(sl.Spec.Pool.Name, pool))
			}
			groups[key] = g
			return g
		}
		if len(sl.Spec.Devices) == 0 {
			addGroup(model.NodeScope{NodeName: stringValue(sl.Spec.NodeName), AllNodes: sl.Spec.AllNodes != nil && *sl.Spec.AllNodes, NodeSelector: sl.Spec.NodeSelector})
		}
		for _, dev := range sl.Spec.Devices {
			g := addGroup(model.ScopeOf(&sl, &dev))
			deviceKey := model.DeviceKey{Driver: sl.Spec.Driver, Pool: sl.Spec.Pool.Name, Device: dev.Name}
			if seen[deviceKey] {
				continue
			}
			seen[deviceKey] = true
			info, err := decode(dev)
			item := IMEXDeviceDetail{IMEXDevice: info, Name: dev.Name, AllowMultipleAllocations: dev.AllowMultipleAllocations != nil && *dev.AllowMultipleAllocations, Claims: []string{}}
			if scope.Available {
				item.Claims = append(item.Claims, usage[model.DeviceKey{Driver: sl.Spec.Driver, Pool: sl.Spec.Pool.Name, Device: dev.Name}].Claims...)
			}
			if err != nil {
				item.Warning = err.Error()
				imexWarn(g, model.KindInvalid, dev.Name+": "+err.Error())
			}
			switch info.Kind {
			case "channel", "imex-channel":
				g.channels++
				if allocations.InUse(structured.MakeDeviceID(sl.Spec.Driver, sl.Spec.Pool.Name, dev.Name)) {
					g.allocated++
				}
			case "daemon":
				g.daemons++
			}
			if info.CliqueID != "" {
				g.cliques[info.CliqueID] = true
			}
			g.devices = append(g.devices, item)
		}
	}
	if len(groups) == 0 {
		return []model.Result{{Check: NameIMEX, Status: model.StatusPass, Details: map[string]any{"state": "not-published", "reason": "no IMEX resources published"}}}
	}
	out := []model.Result{}
	if !scope.Available {
		out = append(out, model.Result{Check: NameIMEX, Subject: "usage", Status: model.StatusUnavailable, Details: map[string]any{"reason": scope.Reason}, Findings: []model.Finding{{Status: model.StatusUnavailable, Kind: model.KindUnavailable, Text: scope.Reason}}})
	}
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		g := groups[key]
		slices.SortFunc(g.devices, func(a, b IMEXDeviceDetail) int { return strings.Compare(a.Name, b.Name) })
		d := g.result.Details
		d["devices"], d["publishedChannelDevices"], d["publishedDaemonDevices"] = g.devices, g.channels, g.daemons
		d["allocatedChannelDevices"] = nil
		d["usageAvailable"] = scope.Available
		if scope.Available {
			d["allocatedChannelDevices"] = g.allocated
		} else {
			d["usageReason"] = scope.Reason
		}
		d["cliqueIDs"] = slices.Sorted(maps.Keys(g.cliques))
		d["cliques"] = strings.Join(d["cliqueIDs"].([]string), ",")
		out = append(out, g.result)
	}
	return out
}

func stringValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func imexWarn(g *imexGroup, kind model.Kind, reason string) {
	g.result.Status = model.StatusWarn
	g.result.Findings = append(g.result.Findings, model.Finding{Status: model.StatusWarn, Kind: kind, Text: reason})
	if old, _ := g.result.Details["reason"].(string); old != "" {
		reason = fmt.Sprintf("%s; %s", old, reason)
	}
	g.result.Details["reason"] = reason
}
