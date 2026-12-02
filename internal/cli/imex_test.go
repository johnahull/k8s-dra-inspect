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

func TestIMEXGolden(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/imex")
	for _, format := range []string{"text", "table", "json"} {
		out, code := inspectRun(t, s, "imex", "-o", format)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		testutil.Golden(t, "inspect-imex."+format, []byte(out))
		out2, code := inspectRun(t, model.Redact(s), "imex", "-o", format)
		if code != 0 || out2 != out {
			t.Fatal("redacted replay changed inventory")
		}
	}
}

func TestIMEXUnavailableAndReplay(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/imex")
	s.Collection["resourceclaims"] = model.CollectionStatus{State: model.StateForbidden, Reason: "claims denied"}
	for _, format := range []string{"text", "table", "json"} {
		out, code := inspectRun(t, s, "imex", "-o", format, "--strict")
		if code != 3 || !strings.Contains(out, "node-a") || !strings.Contains(out, "claims denied") {
			t.Fatalf("%s exit %d: %s", format, code, out)
		}
	}
	s = model.Redact(testutil.LoadFixture(t, "testdata/fixtures/imex"))
	var b bytes.Buffer
	if err := snapshot.Capture(&b, s); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "imex.json")
	if err := os.WriteFile(f, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runSnap(t, snapDeps(t, model.Snapshot{}), "inspect", "imex", "--from", f, "-o", "json")
	if code != 0 || errOut != "" || !strings.Contains(out, "publishedChannelDevices") {
		t.Fatalf("%d %s %s", code, errOut, out)
	}
}

func TestIMEXGPUsDoNotImplyIMEX(t *testing.T) {
	s := testutil.LoadFixture(t, "testdata/fixtures/xe9680")
	out, code := inspectRun(t, s, "imex")
	if code != 0 || !strings.Contains(out, "no IMEX resources published") {
		t.Fatalf("%d %s", code, out)
	}
}
