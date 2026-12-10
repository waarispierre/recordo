// Package termscreen turns a terminal snapshot into a grid of styled cells.
//
// A snapshot is what Rex's `format` method returns with format=vt: escape sequences
// that, written to a blank terminal, redraw the live screen. That output is canonical —
// palette (OSC 4), modes (DECSET), SGR runs, CR LF between rows, cursor-forward for runs
// of blank cells, and a final cursor position — so this is a small replay of exactly
// that vocabulary, not a general terminal emulator. Anything else is skipped.
//
// The package is pure: no OS, no fonts, no I/O. Drawing the grid lives in the slice that
// records terminals.
package termscreen

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// ColorKind says how a Color is to be resolved.
type ColorKind uint8

const (
	// Default is the terminal's default foreground or background, depending on use.
	Default ColorKind = iota
	// Indexed is an entry in the 256-colour palette.
	Indexed
	// RGB is a direct (true) colour.
	RGB
)

// Color is a cell colour before it is resolved against the palette and theme.
type Color struct {
	Kind    ColorKind
	Index   uint8
	R, G, B uint8
}

// Attr is a bit set of text attributes.
type Attr uint16

const (
	Bold Attr = 1 << iota
	Faint
	Italic
	Underline
	Blink
	Inverse
	Invisible
	Strike
)

// Cell is one character cell.
type Cell struct {
	// Text is the grapheme drawn in the cell; "" is a blank. The right half of a wide
	// character has Text "" and Wide false; its left half has Wide true.
	Text string
	Wide bool
	FG   Color
	BG   Color
	Attr Attr
}

// RGBColor is a resolved 8-bit colour.
type RGBColor struct{ R, G, B uint8 }

// Screen is a parsed snapshot.
type Screen struct {
	Cols, Rows int
	// Cells is row-major, Cols*Rows long.
	Cells []Cell
	// CursorX and CursorY are zero-based cell coordinates.
	CursorX, CursorY int
	CursorVisible    bool
	// AltScreen is true while a full-screen program (an editor, top) owns the screen.
	AltScreen bool
	// Palette starts as xterm's and takes any OSC 4 entries in the snapshot.
	Palette [256]RGBColor
	// FG and BG are the default colours when the snapshot set them (OSC 10 and 11).
	FG, BG *RGBColor
}

// At is the cell at column x, row y.
func (s *Screen) At(x, y int) *Cell { return &s.Cells[y*s.Cols+x] }

// Line is row y as plain text, trailing blanks trimmed. Wide characters appear once.
func (s *Screen) Line(y int) string {
	var b strings.Builder
	for x := range s.Cols {
		c := s.At(x, y)
		switch {
		case c.Text != "":
			b.WriteString(c.Text)
		case x > 0 && s.At(x-1, y).Wide:
			// Right half of a wide character: already written.
		default:
			b.WriteByte(' ')
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// Parse replays a snapshot onto a blank cols×rows screen.
func Parse(vt string, cols, rows int) *Screen {
	cols, rows = max(cols, 1), max(rows, 1)
	s := &Screen{
		Cols: cols, Rows: rows,
		Cells:         make([]Cell, cols*rows),
		CursorVisible: true,
		Palette:       XtermPalette(),
	}
	p := &replay{s: s}
	parser := ansi.NewParser()
	var state byte
	for len(vt) > 0 {
		seq, width, n, next := ansi.DecodeSequence(vt, state, parser)
		state = next
		vt = vt[n:]
		switch {
		case width > 0:
			p.print(seq, width)
		case len(seq) == 1 && seq[0] < 0x20:
			p.control(seq[0])
		case ansi.HasCsiPrefix(seq):
			p.csi(ansi.Cmd(parser.Command()), parser.Params())
		case ansi.HasOscPrefix(seq):
			p.osc(seq)
		}
	}
	s.CursorX, s.CursorY = p.x, p.y
	return s
}

// replay is the parser's write state: the pen and the cursor.
type replay struct {
	s           *Screen
	x, y        int
	pendingWrap bool
	pen         Cell
}

func (p *replay) print(g string, width int) {
	s := p.s
	if p.pendingWrap {
		p.pendingWrap = false
		p.x = 0
		p.lineFeed()
	}
	if width > 1 && p.x+width > s.Cols {
		// A wide character that does not fit wraps whole, as terminals do.
		p.x = 0
		p.lineFeed()
	}
	c := p.pen
	c.Text, c.Wide = g, width > 1
	*s.At(p.x, p.y) = c
	for i := 1; i < width && p.x+i < s.Cols; i++ {
		rest := p.pen
		*s.At(p.x+i, p.y) = rest
	}
	p.x += width
	if p.x >= s.Cols {
		p.x = s.Cols - 1
		p.pendingWrap = true
	}
}

func (p *replay) control(b byte) {
	switch b {
	case '\r':
		p.x, p.pendingWrap = 0, false
	case '\n', '\v', '\f':
		p.pendingWrap = false
		p.lineFeed()
	case '\b':
		p.x, p.pendingWrap = max(p.x-1, 0), false
	case '\t':
		p.x, p.pendingWrap = min((p.x/8+1)*8, p.s.Cols-1), false
	}
}

// lineFeed moves down a row, scrolling the screen up at the bottom. A snapshot never
// scrolls in practice — it is exactly one screen — but a stray trailing newline must not
// index past the grid.
func (p *replay) lineFeed() {
	s := p.s
	if p.y < s.Rows-1 {
		p.y++
		return
	}
	copy(s.Cells, s.Cells[s.Cols:])
	clear(s.Cells[(s.Rows-1)*s.Cols:])
}

func (p *replay) csi(cmd ansi.Cmd, params ansi.Params) {
	s := p.s
	n := func(i, def int) int {
		v, _, _ := params.Param(i, def)
		return v
	}
	switch cmd.Prefix() {
	case '?':
		set := cmd.Final() == 'h'
		if cmd.Final() != 'h' && cmd.Final() != 'l' {
			return
		}
		for i := range params {
			switch params[i].Param(0) {
			case 25:
				s.CursorVisible = set
			case 47, 1047, 1049:
				s.AltScreen = set
			}
		}
		return
	case 0:
	default:
		return
	}
	if cmd.Intermediate() != 0 {
		return
	}
	p.pendingWrap = false
	switch cmd.Final() {
	case 'm':
		p.sgr(params)
	case 'H', 'f':
		p.y = clampInt(n(0, 1)-1, 0, s.Rows-1)
		p.x = clampInt(n(1, 1)-1, 0, s.Cols-1)
	case 'A':
		p.y = max(p.y-max(n(0, 1), 1), 0)
	case 'B':
		p.y = min(p.y+max(n(0, 1), 1), s.Rows-1)
	case 'C':
		p.x = min(p.x+max(n(0, 1), 1), s.Cols-1)
	case 'D':
		p.x = max(p.x-max(n(0, 1), 1), 0)
	case 'G', '`':
		p.x = clampInt(n(0, 1)-1, 0, s.Cols-1)
	case 'd':
		p.y = clampInt(n(0, 1)-1, 0, s.Rows-1)
	case 'K':
		p.eraseLine(n(0, 0))
	case 'J':
		p.eraseDisplay(n(0, 0))
	}
}

// blank is an erased cell: erasing paints the current background, as terminals do.
func (p *replay) blank() Cell { return Cell{BG: p.pen.BG} }

func (p *replay) eraseLine(mode int) {
	s := p.s
	from, to := p.x, s.Cols
	switch mode {
	case 1:
		from, to = 0, p.x+1
	case 2:
		from = 0
	}
	for x := from; x < to; x++ {
		*s.At(x, p.y) = p.blank()
	}
}

func (p *replay) eraseDisplay(mode int) {
	s := p.s
	switch mode {
	case 0:
		p.eraseLine(0)
		for i := (p.y + 1) * s.Cols; i < len(s.Cells); i++ {
			s.Cells[i] = p.blank()
		}
	case 1:
		for i := 0; i < p.y*s.Cols; i++ {
			s.Cells[i] = p.blank()
		}
		p.eraseLine(1)
	case 2, 3:
		for i := range s.Cells {
			s.Cells[i] = p.blank()
		}
	}
}

// sgr applies Select Graphic Rendition. Extended colours accept both the semicolon form
// (38;2;r;g;b) and the colon form (38:2::r:g:b), which differ in whether a colour-space
// slot is present.
func (p *replay) sgr(params ansi.Params) {
	if len(params) == 0 {
		p.pen = Cell{}
		return
	}
	for i := 0; i < len(params); i++ {
		code := params[i].Param(0)
		switch {
		case code == 0:
			p.pen = Cell{}
		case code == 1:
			p.pen.Attr |= Bold
		case code == 2:
			p.pen.Attr |= Faint
		case code == 3:
			p.pen.Attr |= Italic
		case code == 4:
			// 4:0 turns underline off; any other style (curly, dotted…) draws as a line.
			if params[i].HasMore() && i+1 < len(params) {
				i++
				if params[i].Param(1) == 0 {
					p.pen.Attr &^= Underline
					continue
				}
			}
			p.pen.Attr |= Underline
		case code == 5 || code == 6:
			p.pen.Attr |= Blink
		case code == 7:
			p.pen.Attr |= Inverse
		case code == 8:
			p.pen.Attr |= Invisible
		case code == 9:
			p.pen.Attr |= Strike
		case code == 21:
			p.pen.Attr |= Underline
		case code == 22:
			p.pen.Attr &^= Bold | Faint
		case code == 23:
			p.pen.Attr &^= Italic
		case code == 24:
			p.pen.Attr &^= Underline
		case code == 25:
			p.pen.Attr &^= Blink
		case code == 27:
			p.pen.Attr &^= Inverse
		case code == 28:
			p.pen.Attr &^= Invisible
		case code == 29:
			p.pen.Attr &^= Strike
		case code >= 30 && code <= 37:
			p.pen.FG = Color{Kind: Indexed, Index: uint8(code - 30)}
		case code == 39:
			p.pen.FG = Color{}
		case code >= 40 && code <= 47:
			p.pen.BG = Color{Kind: Indexed, Index: uint8(code - 40)}
		case code == 49:
			p.pen.BG = Color{}
		case code >= 90 && code <= 97:
			p.pen.FG = Color{Kind: Indexed, Index: uint8(code - 90 + 8)}
		case code >= 100 && code <= 107:
			p.pen.BG = Color{Kind: Indexed, Index: uint8(code - 100 + 8)}
		case code == 38 || code == 48 || code == 58:
			c, used := extendedColor(params[i:])
			i += used
			switch code {
			case 38:
				p.pen.FG = c
			case 48:
				p.pen.BG = c
			}
			// 58 is underline colour; the underline is drawn in the text colour.
		}
	}
}

// extendedColor reads a 38/48/58 colour starting at params[0] (the 38 itself) and
// returns how many further parameters it consumed.
func extendedColor(params ansi.Params) (Color, int) {
	colon := params[0].HasMore()
	if len(params) < 2 {
		return Color{}, 0
	}
	switch params[1].Param(0) {
	case 5:
		if len(params) < 3 {
			return Color{}, 1
		}
		return Color{Kind: Indexed, Index: uint8(clampInt(params[2].Param(0), 0, 255))}, 2
	case 2:
		// The colon form may carry a colour-space id before r:g:b. It is present when
		// the sub-parameter run holds four values after the 2.
		first := 2
		if colon {
			run := 1
			for j := 1; j < len(params) && params[j].HasMore(); j++ {
				run++
			}
			if run >= 5 {
				first = 3
			}
		}
		if len(params) < first+3 {
			return Color{}, len(params) - 1
		}
		ch := func(j int) uint8 { return uint8(clampInt(params[first+j].Param(0), 0, 255)) }
		return Color{Kind: RGB, R: ch(0), G: ch(1), B: ch(2)}, first + 2
	}
	return Color{}, 1
}

// osc handles palette (4) and default colour (10, 11) settings.
func (p *replay) osc(seq string) {
	body := strings.TrimPrefix(seq, "\x1b]")
	body = strings.TrimSuffix(strings.TrimSuffix(body, "\x1b\\"), "\x07")
	cmd, rest, ok := strings.Cut(body, ";")
	if !ok {
		return
	}
	switch cmd {
	case "4":
		parts := strings.Split(rest, ";")
		for j := 0; j+1 < len(parts); j += 2 {
			idx, err := strconv.Atoi(parts[j])
			if err != nil || idx < 0 || idx > 255 {
				continue
			}
			if c, ok := parseXColor(parts[j+1]); ok {
				p.s.Palette[idx] = c
			}
		}
	case "10", "11":
		if c, ok := parseXColor(rest); ok {
			if cmd == "10" {
				p.s.FG = &c
			} else {
				p.s.BG = &c
			}
		}
	}
}

// parseXColor reads the `rgb:rr/gg/bb` and `#rrggbb` forms. Components of 1–4 hex
// digits are scaled to 8 bits, as XParseColor does.
func parseXColor(v string) (RGBColor, bool) {
	if hex, ok := strings.CutPrefix(v, "#"); ok && len(hex) == 6 {
		n, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return RGBColor{}, false
		}
		return RGBColor{uint8(n >> 16), uint8(n >> 8), uint8(n)}, true
	}
	rest, ok := strings.CutPrefix(v, "rgb:")
	if !ok {
		return RGBColor{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return RGBColor{}, false
	}
	var out [3]uint8
	for i, part := range parts {
		if len(part) < 1 || len(part) > 4 {
			return RGBColor{}, false
		}
		n, err := strconv.ParseUint(part, 16, 16)
		if err != nil {
			return RGBColor{}, false
		}
		maxV := uint64(1)<<(4*len(part)) - 1
		out[i] = uint8((n*255 + maxV/2) / maxV)
	}
	return RGBColor{out[0], out[1], out[2]}, true
}

// XtermPalette is xterm's default 256-colour palette.
func XtermPalette() [256]RGBColor {
	var p [256]RGBColor
	base := [16]RGBColor{
		{0x00, 0x00, 0x00}, {0xcd, 0x00, 0x00}, {0x00, 0xcd, 0x00}, {0xcd, 0xcd, 0x00},
		{0x00, 0x00, 0xee}, {0xcd, 0x00, 0xcd}, {0x00, 0xcd, 0xcd}, {0xe5, 0xe5, 0xe5},
		{0x7f, 0x7f, 0x7f}, {0xff, 0x00, 0x00}, {0x00, 0xff, 0x00}, {0xff, 0xff, 0x00},
		{0x5c, 0x5c, 0xff}, {0xff, 0x00, 0xff}, {0x00, 0xff, 0xff}, {0xff, 0xff, 0xff},
	}
	copy(p[:], base[:])
	steps := [6]uint8{0x00, 0x5f, 0x87, 0xaf, 0xd7, 0xff}
	for i := range 216 {
		p[16+i] = RGBColor{steps[i/36], steps[(i/6)%6], steps[i%6]}
	}
	for i := range 24 {
		v := uint8(8 + 10*i)
		p[232+i] = RGBColor{v, v, v}
	}
	return p
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }
