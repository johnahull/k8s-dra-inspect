package render

import "strings"

// Tone is a trusted terminal palette; unknown values are neutral.
type Tone uint8

const (
	Neutral Tone = iota
	Green
	Blue
	Red
	Yellow
	Muted
)

func tint(t Tone, s string, color bool) string {
	code := ""
	switch t {
	case Green:
		code = "32"
	case Blue:
		code = "34"
	case Red:
		code = "31"
	case Yellow:
		code = "33"
	case Muted:
		code = "2"
	}
	if !color || code == "" || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// Tint cleans text before applying a trusted tone.
func (p *Printer) Tint(t Tone, s string) Span { return Span{tint(t, Clean(s), p.st.Color)} }

// Join composes only already-cleaned spans, preserving their styling.
func Join(spans ...Span) Span {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.s)
	}
	return Span{b.String()}
}

// StatusTone maps check verdicts, rather than arbitrary user text, to colors.
func StatusTone(s string) Tone {
	switch s {
	case "pass":
		return Green
	case "warn", "unavailable":
		return Yellow
	case "fail", "error":
		return Red
	}
	return Neutral
}
