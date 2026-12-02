package host

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// PartitionMode records a per-GPU observation, including why it was unreadable.
type PartitionMode struct {
	Value string `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// AMDPartition keeps memory observations per GPU even when verification must
// cover the whole hive. Missing evidence in older snapshots is not a match.
type AMDPartition struct {
	Compute     PartitionMode `json:"compute"`
	Memory      PartitionMode `json:"memory"`
	HiveID      string        `json:"hiveID,omitempty"`
	HiveMembers []string      `json:"hiveMembers,omitempty"`
	HiveError   string        `json:"hiveError,omitempty"`
}

var hiveNodeRE = regexp.MustCompile(`^node[0-9]+$`)

func readPartitionMode(path string) PartitionMode {
	s, err := readSmall(path)
	if err != nil {
		return PartitionMode{Error: "sysfs value is missing or unreadable"}
	}
	s = strings.ToUpper(s)
	switch s {
	case "SPX", "DPX", "TPX", "QPX", "CPX", "NPS1", "NPS2", "NPS4", "NPS8":
		return PartitionMode{Value: s}
	default:
		return PartitionMode{Error: "sysfs value is empty, unknown or unsupported"}
	}
}

func (a *Adapter) collectAMDPartitions(ev *Evidence) {
	paths := map[string]string{}
	for bdf := range ev.PCI {
		if dir, ok := a.confine(filepath.Join(a.root(), "sys/bus/pci/devices", bdf)); ok {
			paths[dir] = bdf
		}
	}
	for dir, bdf := range paths {
		d := ev.PCI[bdf]
		if d.Driver != "amdgpu" {
			continue
		}
		p := &AMDPartition{
			Compute: readPartitionMode(filepath.Join(dir, "current_compute_partition")),
			Memory:  readPartitionMode(filepath.Join(dir, "current_memory_partition")),
		}
		a.collectAMDHive(p, dir, bdf, paths)
		d.AMDPartition = p
		ev.PCI[bdf] = d
	}
}

func (a *Adapter) collectAMDHive(p *AMDPartition, deviceDir, self string, paths map[string]string) {
	p.HiveError = "hive membership is missing, unreadable or incomplete"
	dir, ok := a.confine(filepath.Join(deviceDir, "xgmi_hive_info"))
	if !ok {
		return
	}
	id, err := readSmall(filepath.Join(dir, "xgmi_hive_id"))
	if err != nil {
		return
	}
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil || n == 0 {
		return
	}
	p.HiveID = strconv.FormatUint(n, 10)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	complete := true
	seen := map[string]bool{}
	for _, entry := range entries {
		if !hiveNodeRE.MatchString(entry.Name()) {
			continue
		}
		peer, ok := a.confine(filepath.Join(dir, entry.Name()))
		bdf := paths[peer]
		if !ok || bdf == "" || seen[bdf] {
			complete = false
			continue
		}
		seen[bdf] = true
		p.HiveMembers = append(p.HiveMembers, bdf)
	}
	slices.Sort(p.HiveMembers)
	if complete && seen[self] {
		p.HiveError = ""
	}
}
