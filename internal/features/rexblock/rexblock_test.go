package rexblock

import (
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/waarispierre/recordo/internal/domain/frames"
	"github.com/waarispierre/recordo/internal/domain/session"
	"github.com/waarispierre/recordo/internal/domain/telemetry"
	"github.com/waarispierre/recordo/internal/domain/termscreen"
	"github.com/waarispierre/recordo/internal/platform/ffmpeg"
	"github.com/waarispierre/recordo/internal/platform/rex"
)

func zshFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../domain/termscreen/testdata/zsh.vt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// draw renders a screen onto a fresh canvas, saving it as a PNG when RECORDO_TEST_PNG
// names a directory, for eyeballing.
func drawScreen(t *testing.T, s *termscreen.Screen) (*image.RGBA, *Rasterizer, Theme) {
	t.Helper()
	r, err := NewRasterizer("", 28)
	if err != nil {
		t.Fatal(err)
	}
	theme := themeFor(s)
	w, h := r.Size(s.Cols, s.Rows)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r.Draw(img, image.Point{}, s, theme)
	if dir := os.Getenv("RECORDO_TEST_PNG"); dir != "" {
		f, err := os.Create(filepath.Join(dir, t.Name()+".png"))
		if err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
	return img, r, theme
}

func TestRasterizeSnapshot(t *testing.T) {
	s := termscreen.Parse(zshFixture(t), 80, 24)
	img, r, theme := drawScreen(t, s)

	// An empty cell is the theme background.
	if got := img.RGBAAt(r.CellW*70+1, r.CellH*20+1); got != theme.BG {
		t.Errorf("blank cell = %v, want background %v", got, theme.BG)
	}
	// The true-colour word "true" has orange pixels somewhere in its four cells.
	y := -1
	for row := range s.Rows {
		if strings.HasPrefix(s.Line(row), "true inv") {
			y = row
		}
	}
	if y < 0 {
		t.Fatal("styled row missing")
	}
	if !anyPixel(img, image.Rect(0, y*r.CellH, 4*r.CellW, (y+1)*r.CellH), func(c color.RGBA) bool {
		return c.R > 200 && c.G > 60 && c.G < 140 && c.B < 60
	}) {
		t.Error("no orange pixels in the true-colour word")
	}
	// "inv" is inverse: its cells are filled with the text colour.
	if got := img.RGBAAt(5*r.CellW+1, y*r.CellH+1); got != theme.FG {
		t.Errorf("inverse cell background = %v, want foreground %v", got, theme.FG)
	}
	// 👍🏽 in cells 20–21 is a colour emoji: a warm skin tone, not grey text.
	if !anyPixel(img, image.Rect(20*r.CellW, y*r.CellH, 22*r.CellW, (y+1)*r.CellH), func(c color.RGBA) bool {
		return int(c.R)-int(c.B) > 60
	}) {
		t.Error("👍🏽 is not drawn in colour")
	}
	// The cursor (2,8) is a block in the text colour.
	if got := img.RGBAAt(2*r.CellW+1, 8*r.CellH+1); got != theme.FG {
		t.Errorf("cursor cell = %v, want %v", got, theme.FG)
	}
}

// A vertical box line must reach both edges of its cell, or a TUI border is dashed.
func TestBoxDrawingFillsTheCell(t *testing.T) {
	s := termscreen.Parse("╭──╮\r\n│  │\r\n╰──╯\x1b[?25l", 4, 3)
	img, r, theme := drawScreen(t, s)
	x := r.CellW / 2
	for py := r.CellH; py < 2*r.CellH; py++ {
		if c := img.RGBAAt(x, py); c == theme.BG {
			if c2 := img.RGBAAt(x-1, py); c2 == theme.BG {
				t.Fatalf("gap in │ at y=%d", py)
			}
		}
	}
	// The rounded corner joins the horizontal line to its right.
	if !anyPixel(img, image.Rect(r.CellW-1, r.CellH/2-r.stroke, r.CellW+1, r.CellH/2+r.stroke+1), func(c color.RGBA) bool { return c != theme.BG }) {
		t.Error("╭ does not reach its right edge")
	}
}

func TestBlockElements(t *testing.T) {
	if m := boxGlyph('█', 10, 20, 1); m.AlphaAt(0, 0).A != 0xff || m.AlphaAt(9, 19).A != 0xff {
		t.Error("full block is not full")
	}
	if m := boxGlyph('▀', 10, 20, 1); m.AlphaAt(5, 9).A != 0xff || m.AlphaAt(5, 10).A != 0 {
		t.Error("upper half block has the wrong extent")
	}
	if m := boxGlyph('▏', 16, 20, 1); m.AlphaAt(0, 5).A != 0xff || m.AlphaAt(3, 5).A != 0 {
		t.Error("left eighth block has the wrong extent")
	}
	if boxGlyph('a', 10, 20, 1) != nil {
		t.Error("a letter was drawn as a box glyph")
	}
	if m := boxGlyph('⣿', 10, 20, 1); m == nil || m.AlphaAt(10/4, 20/8).A == 0 {
		t.Error("braille dot 1 missing")
	}
}

func TestTypingDetector(t *testing.T) {
	var d typingDetector
	at := func(x, y int) *termscreen.Screen {
		return &termscreen.Screen{CursorX: x, CursorY: y, CursorVisible: true}
	}
	count := func(evs []telemetry.Event, k telemetry.EventKind) int {
		n := 0
		for _, e := range evs {
			if e.Kind == k {
				n++
			}
		}
		return n
	}
	ms := func(n uint64) uint64 { return n * 1_000_000 }

	ev, key := d.observe(ms(1000), at(2, 5), 0, 0)
	if key || count(ev, telemetry.Move) != 1 {
		t.Errorf("first observation: key=%v events=%v", key, ev)
	}
	ev, key = d.observe(ms(1100), at(3, 5), 0, 0)
	if !key || count(ev, telemetry.Down) != 1 {
		t.Errorf("one cell right should be a keystroke and a click: %v", ev)
	}
	// Another keystroke 50ms later is counted, but does not click again.
	ev, key = d.observe(ms(1150), at(4, 5), 0, 0)
	if !key || count(ev, telemetry.Down) != 0 {
		t.Errorf("rapid keystroke should not click again: %v", ev)
	}
	// Output scrolling the cursor down a row is not typing.
	ev, key = d.observe(ms(2000), at(0, 6), 0, 0)
	if key || count(ev, telemetry.Down) != 0 || count(ev, telemetry.Move) != 1 {
		t.Errorf("newline: key=%v events=%v", key, ev)
	}
	// A big jump along the row (a redraw) is not typing either.
	if _, key = d.observe(ms(3000), at(40, 6), 0, 0); key {
		t.Error("a 40-cell jump counted as a keystroke")
	}
	// Backspace is.
	if _, key = d.observe(ms(4000), at(39, 6), 0, 0); !key {
		t.Error("backspace did not count")
	}
	// A hidden cursor moves nothing.
	hidden := at(10, 10)
	hidden.CursorVisible = false
	if ev, _ = d.observe(ms(5000), hidden, 0, 0); len(ev) != 0 {
		t.Errorf("hidden cursor produced %v", ev)
	}
}

func TestParseLog(t *testing.T) {
	const good = `{"block_id":"block:x","label":"shell"}
{"t_ns":100,"cols":80,"rows":24,"vt":"a"}
{"t_ns":200,"cols":80,"rows":24,"vt":"b"}
{"t_ns":500,"end":true}
`
	l, err := parseLog(strings.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	if l.Header.BlockID != "block:x" || len(l.Frames) != 2 || l.EndNs != 500 {
		t.Errorf("parsed %+v", l)
	}
	// A crash leaves no end line and maybe a torn last line; what came before is kept.
	torn := strings.Join(strings.Split(good, "\n")[:3], "\n") + "\n" + `{"t_ns":300,"cols":8`
	l, err = parseLog(strings.NewReader(torn))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Frames) != 2 || l.EndNs != 200 {
		t.Errorf("torn log: %d frames, end %d", len(l.Frames), l.EndNs)
	}
	if _, err := parseLog(strings.NewReader(`{"block_id":"b"}` + "\n")); err == nil {
		t.Error("a log with no snapshots should fail")
	}
}

func TestLayoutCapsSize(t *testing.T) {
	fonts, err := LoadFonts("", "")
	if err != nil {
		t.Fatal(err)
	}
	sz := sizing{fontPt: 14}
	small, err := layout(fonts, sz, nil, 2, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if small.scale != 2 || small.w%2 != 0 || small.h%2 != 0 {
		t.Errorf("80×24: scale %v, %dx%d", small.scale, small.w, small.h)
	}
	huge, err := layout(fonts, sz, nil, 2, 400, 120)
	if err != nil {
		t.Fatal(err)
	}
	if huge.w > MaxW || huge.h > MaxH || huge.scale >= 2 {
		t.Errorf("400×120: scale %v, %dx%d", huge.scale, huge.w, huge.h)
	}
}

// Matching Rex's cell size: the grid is exactly the cells Rex drew, at the scale.
func TestLayoutMatchesRexCells(t *testing.T) {
	fonts, err := LoadFonts("", "")
	if err != nil {
		t.Fatal(err)
	}
	lay, err := layout(fonts, sizing{cellW: 7, cellH: 14}, nil, 2, 110, 69)
	if err != nil {
		t.Fatal(err)
	}
	if lay.ras.CellW != 14 || lay.ras.CellH != 28 {
		t.Errorf("cell = %dx%d px, want 14x28", lay.ras.CellW, lay.ras.CellH)
	}
}

func TestFindFamily(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Menlo.ttc"); err != nil {
		t.Skip("Menlo not installed")
	}
	f, err := findFamily("Menlo")
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range f.styles {
		if s == nil {
			t.Errorf("Menlo style %d missing", i)
		}
	}
	if f.synthBold {
		t.Error("Menlo has a bold; it should not be faked")
	}
	if _, err := findFamily("No Such Font Family"); err == nil {
		t.Error("a missing family should fail")
	}
}

func TestHeaderTitleFallsBackToLabel(t *testing.T) {
	if got := headerTitle("", "brew upgrade"); got != "brew upgrade" {
		t.Errorf("empty title: %q", got)
	}
	if got := headerTitle("  ", "shell"); got != "shell" {
		t.Errorf("blank title: %q", got)
	}
	if got := headerTitle("vim main.go", "shell"); got != "vim main.go" {
		t.Errorf("set title: %q", got)
	}
}

func TestLookTheme(t *testing.T) {
	th, ok := lookTheme(rex.Look{Background: "#0d1117", Foreground: "#e6edf3", Cursor: "#2f81f7", CursorText: "#eff8ff"})
	if !ok || th.BG != (color.RGBA{0x0d, 0x11, 0x17, 0xff}) || th.Cursor != (color.RGBA{0x2f, 0x81, 0xf7, 0xff}) {
		t.Errorf("theme = %+v %v", th, ok)
	}
	if _, ok := lookTheme(rex.Look{}); ok {
		t.Error("an empty look is not a theme")
	}
}

func TestPaneHeader(t *testing.T) {
	theme := Theme{FG: color.RGBA{0xe6, 0xed, 0xf3, 0xff}, BG: color.RGBA{0x0d, 0x11, 0x17, 0xff}}
	h := newPaneHeader(2, theme, theme.FG)
	img := image.NewRGBA(image.Rect(0, 0, 2*792, 2*60))
	draw.Draw(img, img.Rect, image.NewUniform(theme.BG), image.Point{}, draw.Src)
	h.draw(img, "Recordo block recording in rex", "claude-code")
	if dir := os.Getenv("RECORDO_TEST_PNG"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "header.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
	// Claude Code's status puts its icon before the title, where Rex draws it.
	symbol := image.Rect(2*13, 2*11, 2*26, 2*24)
	if !anyPixel(img, symbol, func(c color.RGBA) bool { return c.R > 200 }) {
		t.Error("no status icon for claude-code")
	}
	// No focus border: the edge is the terminal background.
	if c := img.RGBAAt(1, 60); c != theme.BG {
		t.Errorf("left edge = %v, want background", c)
	}
	// The title is drawn in the text colour 13pt in.
	if !anyPixel(img, image.Rect(2*13, 2*8, 2*120, 2*24), func(c color.RGBA) bool { return c.R > 200 && c.G > 200 }) {
		t.Error("no title text")
	}
	// The close icon sits 18.5pt from the right edge, at the icons' centre line.
	if !anyPixel(img, image.Rect(2*792-2*22, 2*14, 2*792-2*15, 2*21), func(c color.RGBA) bool { return c.R > 100 }) {
		t.Error("no close icon")
	}
	// The terminal starts below the header.
	if top := h.height(); top != 2*headerPt {
		t.Errorf("header inset = %d", top)
	}
	// Without a status, Rex's ">_" terminal icon, in the dimmer icon colour, and the
	// title after it.
	draw.Draw(img, img.Rect, image.NewUniform(theme.BG), image.Point{}, draw.Src)
	h.draw(img, "vmss-scaling", "")
	if dir := os.Getenv("RECORDO_TEST_PNG"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "header-shell.png")); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
		}
	}
	if !anyPixel(img, symbol, func(c color.RGBA) bool { return c.R > 120 && c.R < 200 }) {
		t.Error("no terminal icon for a pane without a status")
	}
	if !anyPixel(img, image.Rect(2*30, 2*11, 2*60, 2*24), func(c color.RGBA) bool { return c.R > 200 }) {
		t.Error("the title should follow the icon")
	}
	// A title too long for the space is cut short before the icons.
	h.draw(img, strings.Repeat("long title ", 40), "")
	if anyPixel(img, image.Rect(2*792-2*130, 2*8, 2*792-2*125, 2*24), func(c color.RGBA) bool { return c.R > 200 }) {
		t.Error("the title ran into the icons")
	}
}

// TestConvert runs the whole conversion through ffmpeg, when it is installed.
func TestConvert(t *testing.T) {
	bin, ok := ffmpeg.Find("ffmpeg")
	if !ok {
		t.Skip("ffmpeg not installed")
	}
	// VideoToolbox is unreachable from some sandboxes; ffmpeg's own MPEG-4 encoder
	// exercises everything else the same way.
	probe := exec.Command(bin, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=s=64x64:d=0.1",
		"-c:v", "h264_videotoolbox", "-f", "null", "-")
	if probe.Run() != nil {
		t.Log("VideoToolbox unavailable; encoding with mpeg4")
		saved := videoCodec
		videoCodec = []string{"-c:v", "mpeg4"}
		t.Cleanup(func() { videoCodec = saved })
	}
	s := &session.Session{Dir: t.TempDir()}
	lw, err := createLog(s.Terminal(), Header{BlockID: "block:test", Label: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	const sec = uint64(1_000_000_000)
	base := 50 * sec
	prompt := "\x1b[32m❯\x1b[0m "
	typed := ""
	for i, ch := range "echo hi" {
		typed += string(ch)
		if err := lw.frame(Frame{TNs: base + uint64(i)*sec/10, Cols: 40, Rows: 10,
			VT: prompt + typed + "\x1b[1;" + itoa(3+len(typed)) + "H"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := lw.frame(Frame{TNs: base + sec, Cols: 40, Rows: 10, VT: prompt + typed + "\r\nhi\r\n" + prompt + "\x1b[3;3H"}); err != nil {
		t.Fatal(err)
	}
	if err := lw.close(base + 2*sec); err != nil {
		t.Fatal(err)
	}

	opts := DefaultConvertOptions()
	opts.Scale = 1
	rep, err := Convert(s, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Frames != 61 || rep.Keystrokes != 6 {
		t.Errorf("frames %d keystrokes %d, want 61 and 6", rep.Frames, rep.Keystrokes)
	}
	w, h, dur, err := ffmpeg.ProbeVideo(s.Capture())
	if err != nil {
		t.Fatal(err)
	}
	if int(w) != rep.W || int(h) != rep.H || dur < 1.9 || dur > 2.2 {
		t.Errorf("capture %dx%d %.2fs, want %dx%d ~2s", w, h, dur, rep.W, rep.H)
	}

	var fl []frames.Record
	readJSONFile(t, s.Frames(), &fl)
	if len(fl) != rep.Frames || *fl[0].DisplayTimeNs != base {
		t.Errorf("frames.json: %d records, first at %d", len(fl), *fl[0].DisplayTimeNs)
	}
	var tel telemetry.Telemetry
	readJSONFile(t, s.Telemetry(), &tel)
	if tel.Count(telemetry.Down) == 0 || tel.Count(telemetry.Move) == 0 {
		t.Errorf("telemetry: %d moves, %d clicks", tel.Count(telemetry.Move), tel.Count(telemetry.Down))
	}
	var m map[string]any
	readJSONFile(t, s.Meta(), &m)
	if m["bundle_id"] != "recordo.rex-block" || m["source_w"].(float64) != float64(rep.W) || m["zoom_percent"] != float64(0) {
		t.Errorf("meta = %v", m)
	}
	for _, p := range []string{s.Capture(), s.Meta(), s.Terminal()} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v mode %v, want 0600", filepath.Base(p), err, info.Mode().Perm())
		}
	}
}

func readJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func anyPixel(img *image.RGBA, r image.Rectangle, ok func(color.RGBA) bool) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if ok(img.RGBAAt(x, y)) {
				return true
			}
		}
	}
	return false
}

func itoa(n int) string { return strconv.Itoa(n) }
