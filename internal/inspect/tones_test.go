package inspect

import (
	"github.com/johnahull/k8s-dra-inspect/internal/render"
	"testing"
)

func TestExplicitColumnTones(t *testing.T) {
	for _, tc := range []struct {
		fn     func(string) render.Tone
		values map[string]render.Tone
	}{
		{mapStateTone, map[string]render.Tone{"allocated": render.Blue, "pending": render.Yellow, "missing": render.Yellow, "not created": render.Yellow, "error": render.Red}},
		{deviceStateTone, map[string]render.Tone{"Free": render.Green, "Allocated": render.Blue, "Shared": render.Blue, "Tainted": render.Red, "Unavailable": render.Yellow}},
		{poolStateTone, map[string]render.Tone{"Complete": render.Green, "Invalid": render.Yellow, "Incomplete": render.Yellow}},
		{claimAllocationTone, map[string]render.Tone{"yes": render.Blue, "no": render.Yellow}},
	} {
		for value, want := range tc.values {
			if got := tc.fn(value); got != want {
				t.Errorf("%s: %v want %v", value, got, want)
			}
		}
		if tc.fn("future") != render.Neutral {
			t.Error("unknown vocabulary must remain neutral")
		}
	}
}
