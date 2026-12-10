package termscreen

import (
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// lines.vt is a real Rex snapshot of a loop printing green numbered lines.
func TestParseRexSnapshot(t *testing.T) {
	s := Parse(fixture(t, "lines.vt"), 80, 24)

	if got := s.Line(0); !strings.HasPrefix(got, "line ") || len(got) != len("line 733 10:21:27.767745000") {
		t.Errorf("row 0 = %q, want a numbered line with its timestamp", got)
	}
	c := s.At(0, 0)
	if c.FG != (Color{Kind: Indexed, Index: 2}) {
		t.Errorf("row 0 colour = %+v, want palette 2", c.FG)
	}
	// The timestamp after the SGR reset is in the default colour.
	if fg := s.At(9, 0).FG; fg.Kind != Default {
		t.Errorf("timestamp colour = %+v, want default", fg)
	}
	// The snapshot ends with CUP 24;1.
	if s.CursorX != 0 || s.CursorY != 23 {
		t.Errorf("cursor = %d,%d, want 0,23", s.CursorX, s.CursorY)
	}
	// Rex's theme replaces the palette.
	if got, want := s.Palette[0], (RGBColor{0x1d, 0x1f, 0x21}); got != want {
		t.Errorf("palette[0] = %v, want %v", got, want)
	}
	if s.AltScreen {
		t.Error("alt screen set on a plain shell snapshot")
	}
}

// zsh.vt holds true colour, attributes, wide CJK and an emoji with a skin-tone modifier.
func TestParseStylesAndWideCharacters(t *testing.T) {
	s := Parse(fixture(t, "zsh.vt"), 80, 24)

	// The printed line: "true inv dim 世界 ✓ 👍🏽".
	y := -1
	for row := range s.Rows {
		if strings.HasPrefix(s.Line(row), "true inv dim") {
			y = row
			break
		}
	}
	if y < 0 {
		t.Fatalf("styled line not found; screen:\n%s", dump(s))
	}
	tr := s.At(0, y)
	if tr.FG != (Color{Kind: RGB, R: 255, G: 100, B: 0}) {
		t.Errorf("true colour = %+v", tr.FG)
	}
	if tr.Attr&(Bold|Italic|Underline) != Bold|Italic|Underline {
		t.Errorf("attrs = %b, want bold|italic|underline", tr.Attr)
	}
	if s.At(5, y).Attr&Inverse == 0 {
		t.Error("inv is not inverse")
	}
	if s.At(9, y).Attr&Faint == 0 {
		t.Error("dim is not faint")
	}
	// 世 is two cells wide: its right half is an empty continuation.
	wide := s.At(13, y)
	if wide.Text != "世" || !wide.Wide {
		t.Errorf("cell 13 = %+v, want wide 世", wide)
	}
	if next := s.At(15, y); next.Text != "界" {
		t.Errorf("cell 15 = %q, want 界", next.Text)
	}
	if got := s.Line(y); got != "true inv dim 世界 ✓ 👍🏽" {
		t.Errorf("line = %q", got)
	}
	if s.CursorX != 2 || s.CursorY != 8 {
		t.Errorf("cursor = %d,%d, want 2,8", s.CursorX, s.CursorY)
	}
}

func TestAltScreenAndHiddenCursor(t *testing.T) {
	s := Parse("\x1b[?1049h\x1b[?25lPID\x1b[6CCOMMAND\r\n\x1b[7m%CPU\x1b[0m\x1b[2;79H\x1b(B", 80, 3)
	if !s.AltScreen {
		t.Error("alt screen not set")
	}
	if s.CursorVisible {
		t.Error("cursor visible after ?25l")
	}
	if got := s.Line(0); got != "PID      COMMAND" {
		t.Errorf("row 0 = %q (cursor-forward must leave blanks)", got)
	}
	if s.CursorX != 78 || s.CursorY != 1 {
		t.Errorf("cursor = %d,%d", s.CursorX, s.CursorY)
	}
}

func TestPendingWrap(t *testing.T) {
	// Filling a row exactly, then CR LF, must not leave an empty row between.
	s := Parse("abcd\r\nef", 4, 3)
	if s.Line(0) != "abcd" || s.Line(1) != "ef" {
		t.Errorf("rows = %q, %q", s.Line(0), s.Line(1))
	}
	// A soft-wrapped row continues on the next.
	s = Parse("abcdef", 4, 3)
	if s.Line(0) != "abcd" || s.Line(1) != "ef" {
		t.Errorf("soft wrap rows = %q, %q", s.Line(0), s.Line(1))
	}
}

func TestExtendedColourForms(t *testing.T) {
	for _, tc := range []struct {
		seq  string
		want Color
	}{
		{"\x1b[38;5;196mx", Color{Kind: Indexed, Index: 196}},
		{"\x1b[38:5:196mx", Color{Kind: Indexed, Index: 196}},
		{"\x1b[38;2;1;2;3mx", Color{Kind: RGB, R: 1, G: 2, B: 3}},
		{"\x1b[38:2::1:2:3mx", Color{Kind: RGB, R: 1, G: 2, B: 3}},
		{"\x1b[38:2:1:2:3mx", Color{Kind: RGB, R: 1, G: 2, B: 3}},
		{"\x1b[1;38;2;1;2;3;4mx", Color{Kind: RGB, R: 1, G: 2, B: 3}},
	} {
		s := Parse(tc.seq, 4, 1)
		if got := s.At(0, 0).FG; got != tc.want {
			t.Errorf("%q: fg = %+v, want %+v", tc.seq, got, tc.want)
		}
	}
	// The parameters after a colour still apply.
	s := Parse("\x1b[38;5;1;4mx", 4, 1)
	if s.At(0, 0).Attr&Underline == 0 {
		t.Error("underline after 38;5;1 was dropped")
	}
}

func TestDefaultColours(t *testing.T) {
	s := Parse("\x1b]10;rgb:ff/ff/ff\x1b\\\x1b]11;#102030\x07", 2, 1)
	if s.FG == nil || *s.FG != (RGBColor{255, 255, 255}) {
		t.Errorf("fg = %v", s.FG)
	}
	if s.BG == nil || *s.BG != (RGBColor{0x10, 0x20, 0x30}) {
		t.Errorf("bg = %v", s.BG)
	}
	if c, ok := parseXColor("rgb:ffff/8000/0"); !ok || c != (RGBColor{255, 128, 0}) {
		t.Errorf("16-bit components = %v %v", c, ok)
	}
}

func dump(s *Screen) string {
	var b strings.Builder
	for y := range s.Rows {
		b.WriteString(s.Line(y))
		b.WriteByte('\n')
	}
	return b.String()
}
