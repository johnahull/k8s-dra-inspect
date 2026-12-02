package host

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
)

func amdHost(t *testing.T) *testutil.FakeHost {
	t.Helper()
	h := testutil.NewFakeHost(t)
	for _, bdf := range []string{"0000:1b:00.0", "0000:2b:00.0"} {
		h.PCI(bdf, "0", "0x1002", "0x74a1", "amdgpu", "")
		h.File("sys/devices/pci0000:3a/"+bdf+"/current_compute_partition", "DPX\n")
		h.File("sys/devices/pci0000:3a/"+bdf+"/current_memory_partition", "NPS2\n")
	}
	base := "sys/devices/pci0000:3a/0000:1b:00.0/xgmi_hive_info"
	h.File(base+"/xgmi_hive_id", "12345\n")
	h.Symlink(base+"/node1", "..")
	h.Symlink(base+"/node2", "../../0000:2b:00.0")
	h.Symlink("sys/devices/pci0000:3a/0000:2b:00.0/xgmi_hive_info", "../0000:1b:00.0/xgmi_hive_info")
	return h
}

func TestAMDPartitionEvidence(t *testing.T) {
	ev := collect(t, amdHost(t), "node-a")
	for _, bdf := range []string{"0000:1b:00.0", "0000:2b:00.0"} {
		p := ev.PCI[bdf].AMDPartition
		if p == nil || p.Compute.Value != "DPX" || p.Memory.Value != "NPS2" || p.HiveID != "12345" || strings.Join(p.HiveMembers, ",") != "0000:1b:00.0,0000:2b:00.0" || p.HiveError != "" {
			t.Fatalf("%s: %+v", bdf, p)
		}
	}
	// New fields must not prevent old readers from using the other PCI evidence.
	b, _ := json.Marshal(ev)
	var old struct {
		Version int
		PCI     map[string]struct{ Driver string }
	}
	if err := json.Unmarshal(b, &old); err != nil || old.Version != 2 || old.PCI["0000:1b:00.0"].Driver != "amdgpu" {
		t.Fatalf("%+v %v", old, err)
	}
}

func TestAMDPartitionEvidenceUnavailableAndConfined(t *testing.T) {
	for _, tc := range []string{"missing", "empty", "oversized", "symlink", "hive escape", "missing peer", "duplicate peer", "hive missing self", "malformed hive", "unreadable"} {
		t.Run(tc, func(t *testing.T) {
			h := amdHost(t)
			base := "sys/devices/pci0000:3a/0000:1b:00.0/"
			file := h.Root + "/" + base + "current_compute_partition"
			switch tc {
			case "missing":
				_ = os.Remove(file)
			case "empty":
				h.File(base+"current_compute_partition", "\n")
			case "oversized":
				h.File(base+"current_compute_partition", strings.Repeat("SECRET", 20000))
			case "symlink":
				_ = os.Remove(file)
				h.Symlink(base+"current_compute_partition", "/etc/passwd")
			case "hive escape":
				h.Symlink(base+"xgmi_hive_info/node3", t.TempDir())
			case "missing peer":
				h.Symlink(base+"xgmi_hive_info/node3", "../../0000:9b:00.0")
			case "duplicate peer":
				h.Symlink(base+"xgmi_hive_info/node3", "..")
			case "hive missing self":
				_ = os.Remove(h.Root + "/" + base + "xgmi_hive_info/node1")
			case "malformed hive":
				h.File(base+"xgmi_hive_info/xgmi_hive_id", "SECRET")
			case "unreadable":
				if os.Geteuid() == 0 {
					t.Skip("root bypasses permissions")
				}
				if err := os.Chmod(file, 0); err != nil {
					t.Fatal(err)
				}
			}
			ev := collect(t, h, "n")
			p := ev.PCI["0000:1b:00.0"].AMDPartition
			if p == nil {
				t.Fatal("missing diagnostic evidence")
			}
			if strings.Contains(tc, "hive") || tc == "missing peer" || tc == "duplicate peer" {
				if p.HiveError == "" {
					t.Fatalf("incomplete hive accepted: %+v", p)
				}
			} else if p.Compute.Error == "" || p.Compute.Value != "" {
				t.Fatalf("unreadable mode accepted: %+v", p)
			}
			b, _ := json.Marshal(ev)
			if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), h.Root) {
				t.Fatalf("unsanitized evidence: %s", b)
			}
		})
	}
}
