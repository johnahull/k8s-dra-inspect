package render

import (
	"bytes"
	"strings"
	"testing"
)

func TestToneSafetyAndComposition(t *testing.T) {
	p, b := newP(Style{Color: true})
	p.Line(0, "%s", Join(p.Tint(Blue, "[1]"), p.Tint(Green, "[·]"), p.Tint(Tone(99), "\x1b[31m")))
	if !strings.Contains(b.String(), "\x1b[34m[1]\x1b[0m\x1b[32m[·]\x1b[0m�[31m") {
		t.Fatal(b.String())
	}
}

func TestTableTonesPreserveLayout(t *testing.T) {
	cols := []Column{{Header: "STATE", Min: 1, Max: 4, Tone: StatusTone}, {Header: "END", Min: 1, Tone: StatusTone}}
	rows := [][]string{{"unavailable", "pass"}, {"fail", ""}, {"示例加速器", "warn"}, {"\x1b[31m", ""}}
	var plain, colored bytes.Buffer
	if err := Table(&plain, cols, rows, TableOptions{Width: 12}); err != nil {
		t.Fatal(err)
	}
	if err := Table(&colored, cols, rows, TableOptions{Width: 12, Color: true}); err != nil {
		t.Fatal(err)
	}
	got := colored.String()
	for _, code := range []string{"1", "31", "32", "33", "0"} {
		got = strings.ReplaceAll(got, "\x1b["+code+"m", "")
	}
	if got != plain.String() {
		t.Fatalf("layout mismatch:\n%q\n%q", got, plain.String())
	}
	if !strings.Contains(colored.String(), "\x1b[33muna…\x1b[0m") {
		t.Fatal(colored.String())
	}
}
