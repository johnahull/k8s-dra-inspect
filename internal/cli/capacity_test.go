package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
	"github.com/johnahull/k8s-dra-inspect/internal/snapshot"
	"github.com/johnahull/k8s-dra-inspect/internal/testutil"
)

func TestCapacityWholeReplayAndOutput(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/capacity/whole")
	for _, format := range []string{"text", "table", "json"} {
		out, code := cmdRun(t, s, "check", "capacity", "-o", format)
		if code != 0 || !strings.Contains(out, "spx-0") || strings.Contains(out, "unallocated-synthetic") {
			t.Fatalf("%d %s", code, out)
		}
		redacted, rCode := cmdRun(t, model.Redact(s), "check", "capacity", "-o", format)
		if rCode != code || redacted != out {
			t.Fatal("redaction changed capacity results")
		}
	}
	var b bytes.Buffer
	if err := snapshot.Capture(&b, model.Redact(s)); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "capacity.json")
	if err := os.WriteFile(f, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runSnap(t, snapDeps(t, model.Snapshot{}), "check", "capacity", "--from", f, "-o", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, "whole-device") {
		t.Fatalf("%d %s %s", code, errOut, out)
	}
}

func TestCapacityMissingSharedUsageOutput(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/capacity/pass")
	s.ResourceClaims[1].Status.Allocation.Devices.Results[0].ConsumedCapacity = nil
	for _, format := range []string{"text", "table", "json"} {
		out, code := cmdRun(t, s, "check", "capacity", "-o", format, "--strict")
		if code != 0 || !strings.Contains(out, "not recorded") {
			t.Fatalf("%d %s", code, out)
		}
		if format == "text" && (!strings.Contains(out, "actual remaining unknown") || strings.Contains(out, "within published capacity")) {
			t.Fatal(out)
		}
	}
}
