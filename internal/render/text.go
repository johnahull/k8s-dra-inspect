package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/johnahull/k8s-dra-inspect/internal/model"
)

// Style selects colour and the wrap width of a Printer. Width 0 never wraps.
type Style struct {
	Color bool
	Width int
}

// Span is text the Printer has already neutralised and styled. Line passes
// Spans through untouched; every other argument is cleaned first. The field
// is unexported, so only Printer methods can mint a Span and so put escape
// sequences into the output.
type Span struct{ s string }

func (s Span) String() string { return s.s }

// DefaultListWidth is where List wraps when Style.Width is 0.
const DefaultListWidth = 100

// Printer is the only way text views write output. It neutralises every
// string with Clean before adding glyphs or colour. Clean turns control and
// format characters, including the zero-width joiners U+200D and U+200C, into
// U+FFFD: emoji ZWJ sequences render split. That is deliberate; resistance to
// spoofing and escape injection wins over emoji fidelity in a diagnostic tool.
type Printer struct {
	w   io.Writer
	st  Style
	err error
}

// NewPrinter writes to w in the given style.
func NewPrinter(w io.Writer, st Style) *Printer { return &Printer{w: w, st: st} }

// Err returns the first write error.
func (p *Printer) Err() error { return p.err }

func (p *Printer) emit(s string) {
	if p.err == nil {
		_, p.err = io.WriteString(p.w, strings.TrimRight(s, " ")+"\n")
	}
}

func (p *Printer) sgr(code, s string) Span {
	s = Clean(s)
	if !p.st.Color {
		return Span{s}
	}
	return Span{"\x1b[" + code + "m" + s + "\x1b[0m"}
}

// Bold and Dim style s.
func (p *Printer) Bold(s string) Span { return p.sgr("1", s) }
func (p *Printer) Dim(s string) Span  { return p.sgr("2", s) }

// Banner prints "═══ title ═══" in bold cyan.
func (p *Printer) Banner(title string) {
	p.emit(p.sgr("1;36", "═══ "+title+" ═══").String())
}

// Info marks a neutral note that is neither a pass nor a problem (for example
// "nothing to compare"); Note and Marker accept it like a status.
const Info model.Status = "info"

// Marker is the status glyph: ✓ pass, ! warn, ✗ fail, ? unavailable, E error, · info.
func (p *Printer) Marker(s model.Status) Span {
	switch s {
	case model.StatusPass:
		return p.Tint(Green, "✓")
	case model.StatusWarn:
		return p.Tint(Yellow, "!")
	case model.StatusFail:
		return p.Tint(Red, "✗")
	case model.StatusError:
		return p.Tint(Red, "E")
	case model.StatusUnavailable:
		return p.Tint(Yellow, "?")
	case Info:
		return p.sgr("2", "·")
	}
	return p.sgr("2", "?")
}

// Branch is the tree connector for an entry; Trunk is the continuation
// prefix for the lines under it.
func (p *Printer) Branch(last bool) Span {
	if last {
		return Span{"└─ "}
	}
	return Span{"├─ "}
}

func (p *Printer) Trunk(last bool) Span {
	if last {
		return Span{"   "}
	}
	return Span{"│  "}
}

// Blank prints an empty line.
func (p *Printer) Blank() { p.emit("") }

// Line prints one logical line, never wrapped. format must be a constant;
// string-like arguments are cleaned, Spans pass through.
func (p *Printer) Line(indent int, format string, args ...any) {
	safe := make([]any, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case Span, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, nil:
			safe[i] = a
		case string:
			safe[i] = Clean(v)
		default: // errors, Stringers, slices, structs: format first, then clean
			safe[i] = Clean(fmt.Sprint(v))
		}
	}
	p.emit(strings.Repeat(" ", indent) + fmt.Sprintf(Clean(format), safe...))
}

// Prose prints a sentence, wrapped at Style.Width (when > 0) with the
// continuation lines indented by indent+hanging. A word wider than the line
// overflows rather than being split.
func (p *Printer) Prose(indent, hanging int, text string) {
	p.wrap("", 0, indent, hanging, p.st.Width, strings.Fields(Clean(text)))
}

// ProseAt prints prose wrapped at width when no terminal width is known, or
// at the narrower configured terminal width when one is available.
func (p *Printer) ProseAt(indent, hanging, width int, text string) {
	limit := width
	if p.st.Width > 0 && (limit <= 0 || p.st.Width < limit) {
		limit = p.st.Width
	}
	p.wrap("", 0, indent, hanging, limit, strings.Fields(Clean(text)))
}

// Note prints a status marker and a sentence; continuation lines align under
// the text, not the marker.
func (p *Printer) Note(indent int, s model.Status, text string) {
	p.wrap(p.Marker(s).String()+" ", 2, indent, 2, p.st.Width, strings.Fields(Clean(text)))
}

// List prints "label: a, b, c" for one group of devices. It wraps at
// Style.Width, or DefaultListWidth when that is 0, with the continuation lines
// indented two more than the first. Items are whole tokens, never split, and
// the first line always starts with the label so the group greps. An empty
// list prints "label: (none)", or nothing without a label.
func (p *Printer) List(indent int, label string, items []string) {
	limit := p.st.Width
	if limit <= 0 {
		limit = DefaultListWidth
	}
	toks := strings.Fields(Clean(label))
	if len(toks) > 0 {
		toks[len(toks)-1] += ":"
	}
	if len(items) == 0 {
		if len(toks) == 0 {
			return
		}
		toks = append(toks, "(none)")
	}
	for i, it := range items {
		it = Clean(it)
		if i < len(items)-1 {
			it += ","
		}
		toks = append(toks, it)
	}
	p.wrap("", 0, indent, 2, limit, toks)
}

// wrap prints lead (already styled, leadW columns wide) then the tokens,
// breaking before a token that would pass limit columns (0 = never break).
func (p *Printer) wrap(lead string, leadW, indent, hanging, limit int, toks []string) {
	pad := func(n int) string { return strings.Repeat(" ", n) }
	line, w := pad(indent)+lead, indent+leadW
	empty := true // no word on this line yet
	for _, word := range toks {
		ww := cond.StringWidth(word)
		if !empty && limit > 0 && w+1+ww > limit {
			p.emit(line)
			line, w, empty = pad(indent+hanging), indent+hanging, true
		}
		if !empty {
			line, w = line+" ", w+1
		}
		line, w, empty = line+word, w+ww, false
	}
	p.emit(line)
}
