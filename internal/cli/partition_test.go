package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
)

func partitionHost(t *testing.T) *testutil.FakeHost {
	t.Helper()
	h := testutil.NewFakeHost(t)
	for _, bdf := range []string{"0000:1b:00.0", "0000:2b:00.0"} {
		h.PCI(bdf, "0", "0x1002", "0x74a1", "amdgpu", "")
		h.File("sys/devices/pci0000:3a/"+bdf+"/current_compute_partition", "DPX\n")
		h.File("sys/devices/pci0000:3a/"+bdf+"/current_memory_partition", "NPS2\n")
	}
	base := "sys/devices/pci0000:3a/0000:1b:00.0/xgmi_hive_info"
	h.File(base+"/xgmi_hive_id", "42\n")
	h.Symlink(base+"/node1", "..")
	h.Symlink(base+"/node2", "../../0000:2b:00.0")
	h.Symlink("sys/devices/pci0000:3a/0000:2b:00.0/xgmi_hive_info", "../0000:1b:00.0/xgmi_hive_info")
	return h
}

func TestPartitionOutputAndExit(t *testing.T) {
	for _, scenario := range []string{"match", "mismatch", "partial", "off-node", "unallocated", "old-snapshot"} {
		t.Run(scenario, func(t *testing.T) {
			h := partitionHost(t)
			s := testutil.LoadFixture(t, "testdata/fixtures/partition")
			wantCode := 0
			switch scenario {
			case "mismatch":
				h.File("sys/devices/pci0000:3a/0000:2b:00.0/current_memory_partition", "NPS1\n")
				wantCode = 1
			case "partial":
				if err := os.Remove(h.Root + "/sys/devices/pci0000:3a/0000:2b:00.0/current_memory_partition"); err != nil {
					t.Fatal(err)
				}
			case "off-node":
				s.ResourceSlices[0].Spec.NodeName = strpCLI("node-b.example.com")
			case "unallocated":
				s.ResourceClaims[0].Status.Allocation = nil
			}
			if scenario != "old-snapshot" {
				s.Evidence = map[string]model.Evidence{"host": hostEvidence(t, h)}
			}
			for _, format := range []string{"text", "table", "json"} {
				out, errOut, code := runHost(t, s, noHost(t), "check", "partition", "demo/partition-consumer", "--from", "x.json", "-o", format)
				if code != wantCode || errOut != "" {
					t.Fatalf("%s: exit=%d stderr=%s\n%s", format, code, errOut, out)
				}
				ext := map[string]string{"text": "text", "table": "txt", "json": "json"}[format]
				testutil.Golden(t, "check-partition-"+scenario+"."+ext, []byte(out))
				_, _, strict := runHost(t, s, noHost(t), "check", "partition", "partition-consumer", "-n", "demo", "--from", "x.json", "--strict", "-o", format)
				wantStrict := wantCode
				if scenario != "match" && scenario != "mismatch" {
					wantStrict = 3
				}
				if strict != wantStrict {
					t.Fatalf("strict exit=%d want=%d", strict, wantStrict)
				}
			}
		})
	}
}

func strpCLI(s string) *string { return &s }

func TestPartitionLiveCaptureReplay(t *testing.T) {
	h := partitionHost(t)
	s := testutil.LoadFixture(t, "testdata/fixtures/partition")
	args := []string{"check", "partition", "demo/partition-app", "-o", "json"}
	live, errOut, code := runHost(t, s, (&recorder{}).New, append(args, "--host-root", h.Root, "--node-name", hostNode)...)
	if code != 0 || errOut != "" {
		t.Fatalf("exit=%d stderr=%s\n%s", code, errOut, live)
	}
	path, _ := captureWithAdapters(t, s, h.Root)
	deps := snapDeps(t, model.Snapshot{})
	deps.NewHost = noHost(t)
	replay, errOut, code := runSnap(t, deps, append(args, "--from", path)...)
	if code != 0 || errOut != "" || decodeResults(t, live) != decodeResults(t, replay) {
		t.Fatalf("replay differs: code=%d stderr=%s\nlive=%s\nreplay=%s", code, errOut, live, replay)
	}
	for _, flag := range []string{"--host-root", "--node-name"} {
		_, errOut, code = runSnap(t, deps, append(args, "--from", path, flag, "x")...)
		if code != 2 || !strings.Contains(errOut, "cannot be used with --from") {
			t.Fatalf("%s: exit=%d stderr=%s", flag, code, errOut)
		}
	}
}

func TestPartitionHelpAndArgs(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/partition")
	for _, args := range [][]string{{"check", "partition"}, {"check", "partition", "a", "b"}} {
		if _, _, code := runHost(t, s, noHost(t), args...); code != 2 {
			t.Fatalf("%v: exit=%d", args, code)
		}
	}
	out, errOut, code := runHost(t, s, noHost(t), "check", "partition", "--help")
	if code != 0 || errOut != "" {
		t.Fatalf("%d %s", code, errOut)
	}
	for _, word := range []string{"--host-root", "--node-name", "--from", "hive", "preparation", "NVIDIA"} {
		if !strings.Contains(out, word) {
			t.Errorf("help lacks %s: %s", word, out)
		}
	}
}
