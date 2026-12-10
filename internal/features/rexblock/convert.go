package rexblock

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/waarispierre/recordo/internal/domain/config"
	"github.com/waarispierre/recordo/internal/domain/frames"
	"github.com/waarispierre/recordo/internal/domain/session"
	"github.com/waarispierre/recordo/internal/domain/telemetry"
	"github.com/waarispierre/recordo/internal/domain/termscreen"
	"github.com/waarispierre/recordo/internal/platform/ffmpeg"
	"github.com/waarispierre/recordo/internal/platform/rex"
)

// ConvertOptions control how the terminal text is drawn. Left at their defaults, the
// text matches the Rex app: its font, its cell size and its theme's colours, as recorded
// in the log header.
type ConvertOptions struct {
	// FontPath is a TTF, OTF or TTC file. "" uses Rex's font, or Go Mono when that is
	// unknown or not installed.
	FontPath string
	// FontSize is in points. 0 matches the cell size Rex drew the pane at, or 14 when that
	// is unknown.
	FontSize float64
	// Scale is pixels per point. Text is drawn at this density so it stays sharp when the
	// camera zooms in; it is lowered automatically to keep the video within MaxW×MaxH.
	Scale float64
	// FPS is the capture's frame rate. The render resamples to its own rate.
	FPS int
	// NoHeader leaves out the Rex pane header, drawing only the terminal.
	NoHeader bool
}

// DefaultConvertOptions are the defaults for `recordo rex`.
func DefaultConvertOptions() ConvertOptions {
	return ConvertOptions{Scale: 2, FPS: 30}
}

// The largest capture to produce: VideoToolbox's H.264 encoder, which the capture
// uses, tops out at 4096 pixels on a side; 4K UHD leaves headroom and is still far
// beyond the detail a zoomed camera needs.
const (
	MaxW = 3840
	MaxH = 2160
)

// ConvertReport describes a converted recording.
type ConvertReport struct {
	W, H       int
	Cols, Rows int
	Frames     int
	Snapshots  int
	Keystrokes int
	Scale      float64
	// Font names the font the text was drawn in.
	Font string
	// Notes are what could not be matched to Rex, such as a font that is not installed.
	Notes []string
}

// Convert draws a terminal recording's snapshot log into capture.mp4 and writes the
// frames.json, telemetry.json and meta.json the render reads, so a terminal recording
// renders exactly like a screen recording. The text cursor stands in for the mouse:
// it is what the camera follows, and typing is what zooms it in.
func Convert(s *session.Session, opts ConvertOptions, progress func(done, total int)) (rep ConvertReport, err error) {
	log, err := ReadLog(s.Terminal())
	if err != nil {
		return rep, err
	}
	if opts.FPS <= 0 {
		opts.FPS = 30
	}
	if opts.Scale <= 0 {
		opts.Scale = 2
	}
	for _, f := range log.Frames {
		rep.Cols, rep.Rows = max(rep.Cols, f.Cols), max(rep.Rows, f.Rows)
	}
	rep.Snapshots = len(log.Frames)

	fonts, err := LoadFonts(opts.FontPath, log.Header.Look.FontName)
	if err != nil {
		if opts.FontPath != "" {
			return rep, err
		}
		rep.Notes = append(rep.Notes, err.Error()+", so the text is in Go Mono")
		if fonts, err = LoadFonts("", ""); err != nil {
			return rep, err
		}
	}
	rep.Font = fonts.Name
	sz := sizing{fontPt: opts.FontSize}
	if sz.fontPt <= 0 {
		sz.cellW, sz.cellH = log.Header.CellW, log.Header.CellH
		if sz.cellW <= 0 || sz.cellH <= 0 {
			sz.fontPt = 14
		}
	}

	theme, ok := lookTheme(log.Header.Look)
	if !ok {
		theme = themeFor(termscreen.Parse(log.Frames[0].VT, log.Frames[0].Cols, log.Frames[0].Rows))
		rep.Notes = append(rep.Notes, "Rex's theme was not recorded, so its colours are guessed from the palette")
	}
	var frame *frameSpec
	if !opts.NoHeader {
		frame = paneFrame(log.Header.Look, theme)
	}

	lay, err := layout(fonts, sz, frame, opts.Scale, rep.Cols, rep.Rows)
	if err != nil {
		return rep, err
	}
	rep.W, rep.H, rep.Scale = lay.w, lay.h, lay.scale
	ras := lay.ras
	title := log.Header.Title
	var status rex.ProgramStatus
	canvas := image.NewRGBA(image.Rect(0, 0, lay.w, lay.h))
	bg := image.NewUniform(theme.BG)

	t0 := log.Frames[0].TNs
	step := 1e9 / float64(opts.FPS)
	total := int(float64(log.EndNs-t0)/step) + 1

	enc, err := startEncoder(s.Capture(), lay.w, lay.h, opts.FPS)
	if err != nil {
		return rep, err
	}
	defer func() {
		if cerr := enc.finish(); err == nil {
			err = cerr
		}
		if err != nil {
			// A half-written capture would make the folder look like a finished recording
			// to `recordo render`; terminal.jsonl is kept, so convert can run again.
			_ = os.Remove(s.Capture())
		}
	}()

	var (
		frameLog = make([]frames.Record, 0, total)
		events   []telemetry.Event
		typing   = typingDetector{}
		next     = 0 // index of the next snapshot not yet applied
		shown    = -1
		toPoints = func(cx, cy int) (float64, float64) {
			x := float64(lay.origin.X) + (float64(cx)+0.5)*float64(ras.CellW)
			y := float64(lay.origin.Y) + (float64(cy)+0.5)*float64(ras.CellH)
			return x / lay.scale, y / lay.scale
		}
		screen *termscreen.Screen
	)
	for i := range total {
		t := t0 + uint64(math.Round(float64(i)*step))
		// Apply every snapshot up to this frame's time. Skipped ones still count for the
		// cursor, so quick typing between two frames is not lost to the camera.
		for next < len(log.Frames) && log.Frames[next].TNs <= t {
			f := log.Frames[next]
			screen = termscreen.Parse(f.VT, f.Cols, f.Rows)
			if f.Title != nil {
				title = *f.Title
			}
			if f.Status != nil {
				status = *f.Status
			}
			x, y := toPoints(screen.CursorX, screen.CursorY)
			ev, keystroke := typing.observe(f.TNs, screen, x, y)
			events = append(events, ev...)
			if keystroke {
				rep.Keystrokes++
			}
			next++
		}
		if next-1 != shown {
			shown = next - 1
			draw.Draw(canvas, canvas.Rect, bg, image.Point{}, draw.Src)
			ras.Draw(canvas, lay.origin, screen, theme)
			if lay.header != nil {
				lay.header.draw(canvas, headerTitle(title, log.Header.Label), status.App)
			}
		}
		if err := enc.write(canvas.Pix); err != nil {
			return rep, err
		}
		tt := t
		frameLog = append(frameLog, frames.Record{PtsNs: &tt, DisplayTimeNs: &tt})
		if progress != nil {
			progress(i+1, total)
		}
	}
	rep.Frames = total

	if err := enc.finish(); err != nil {
		return rep, err
	}
	if err := session.Restrict(s.Capture()); err != nil {
		return rep, err
	}

	pw, ph := float64(lay.w)/lay.scale, float64(lay.h)/lay.scale
	m := map[string]any{
		"display_w": pw,
		"display_h": ph,
		"capture_w": lay.w,
		"capture_h": lay.h,
		"scale":     lay.scale,
		"origin_x":  0,
		"origin_y":  0,
		"source_w":  pw,
		"source_h":  ph,
		// No drawn window frame under chrome = "auto": the capture has Rex's pane
		// header. See config.ResolveChrome.
		"bundle_id":  config.RexBlockBundleID,
		"app_name":   "Rex",
		"web_rect":   nil,
		"microphone": nil,
		"webcam":     nil,
		"pauses":     []any{},
		// A terminal recording holds the camera still unless --zoom asks otherwise.
		"zoom_percent": 0,
		"rex_block":    log.Header.BlockID,
		"rex_label":    log.Header.Label,
		"terminal":     map[string]any{"cols": rep.Cols, "rows": rep.Rows, "font": rep.Font},
	}
	tel := telemetry.Telemetry{Events: events, TapInstalled: true}
	for path, v := range map[string]any{s.Telemetry(): tel, s.Frames(): frameLog, s.Meta(): m} {
		if err := writeJSON(path, v); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

type layoutResult struct {
	ras    *Rasterizer
	scale  float64
	origin image.Point // the grid's top-left corner
	header *paneHeader // nil without the pane frame
	w, h   int
}

// frameSpec is what the pane header needs before the scale is known.
type frameSpec struct {
	theme Theme
	text  color.RGBA
}

// paneFrame prepares the Rex pane header in the theme's colours.
func paneFrame(l rex.Look, theme Theme) *frameSpec {
	f := &frameSpec{theme: theme, text: theme.FG}
	if c, ok := hexColour(l.UIText); ok {
		f.text = c
	}
	return f
}

// sizing is how big to draw text: a font size in points, or else Rex's cell size in
// points to match.
type sizing struct {
	fontPt       float64
	cellW, cellH float64
}

// layout picks the drawing scale: scale unless the grid would exceed MaxW×MaxH, in which
// case the largest scale that fits. Cell sizes are whole pixels, so the fit is checked
// against the real rasterizer rather than computed once.
func layout(fonts *Fonts, sz sizing, frame *frameSpec, scale float64, cols, rows int) (layoutResult, error) {
	for range 8 {
		var ras *Rasterizer
		var err error
		if sz.fontPt > 0 {
			ras, err = fonts.Rasterizer(sz.fontPt*scale, 0, 0)
		} else {
			ras, err = fonts.Rasterizer(0, int(math.Round(sz.cellW*scale)), int(math.Round(sz.cellH*scale)))
		}
		if err != nil {
			return layoutResult{}, err
		}
		// One cell of breathing room around the grid, like a terminal's own padding;
		// the pane header, when there is one, takes the top.
		pad := ras.CellW
		left, top, right, bottom := pad, pad, pad, pad
		var header *paneHeader
		if frame != nil {
			header = newPaneHeader(scale, frame.theme, frame.text)
			top = header.height()
		}
		gw, gh := ras.Size(cols, rows)
		w, h := even(left+gw+right), even(top+gh+bottom)
		if w <= MaxW && h <= MaxH {
			return layoutResult{ras: ras, scale: scale, origin: image.Pt(left, top), header: header, w: w, h: h}, nil
		}
		scale *= math.Min(float64(MaxW)/float64(w), float64(MaxH)/float64(h)) * 0.99
	}
	return layoutResult{}, fmt.Errorf("a %d×%d terminal is too large to draw within %d×%d", cols, rows, MaxW, MaxH)
}

// headerTitle is what the pane header shows: the terminal's title, or the pane's label
// while no program has set one, as Rex does.
func headerTitle(title, label string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return label
}

// lookTheme is the Rex theme's colours, false when the log did not record them.
func lookTheme(l rex.Look) (Theme, bool) {
	bg, ok1 := hexColour(l.Background)
	fg, ok2 := hexColour(l.Foreground)
	if !ok1 || !ok2 {
		return Theme{}, false
	}
	t := Theme{FG: fg, BG: bg}
	if c, ok := hexColour(l.Cursor); ok {
		t.Cursor = c
		t.CursorText = bg
		if ct, ok := hexColour(l.CursorText); ok {
			t.CursorText = ct
		}
	}
	return t, true
}

func hexColour(s string) (color.RGBA, bool) {
	h, ok := strings.CutPrefix(s, "#")
	if !ok || len(h) != 6 {
		return color.RGBA{}, false
	}
	n, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 0xff}, true
}

func even(n int) int { return n + n%2 }

// themeFor guesses default colours for a recording made without Rex's theme. Rex's
// snapshot carries its palette but not the default foreground and background, so they
// come from palette entries 0 and 7.
func themeFor(s *termscreen.Screen) Theme {
	t := Theme{FG: rgba(s.Palette[7]), BG: rgba(s.Palette[0])}
	if s.FG != nil {
		t.FG = rgba(*s.FG)
	}
	if s.BG != nil {
		t.BG = rgba(*s.BG)
	}
	t.BG.A, t.FG.A = 0xff, 0xff
	if t.BG == t.FG {
		t.FG = color.RGBA{0xee, 0xee, 0xee, 0xff}
	}
	return t
}

// typingDetector turns text-cursor movement into the telemetry the camera expects. The
// cursor's position is reported as mouse moves, so the camera follows it. A step of one
// or two cells along a row is a keystroke and is reported as a click, which is what
// zooms the camera in; output scrolling past moves the cursor by whole rows and does
// not. Keystrokes are thinned to a few a second: each one only needs to keep the zoom
// held, not restart it.
type typingDetector struct {
	have       bool
	cx, cy     int
	visible    bool
	lastClick  uint64
	clickEvery uint64
}

func (d *typingDetector) observe(t uint64, s *termscreen.Screen, x, y float64) (out []telemetry.Event, keystroke bool) {
	if d.clickEvery == 0 {
		d.clickEvery = 200_000_000
	}
	moved := !d.have || s.CursorX != d.cx || s.CursorY != d.cy
	if s.CursorVisible && moved {
		out = append(out, telemetry.Event{TNs: t, Kind: telemetry.Move, X: x, Y: y})
	}
	if d.have && d.visible && s.CursorVisible && s.CursorY == d.cy {
		if dx := s.CursorX - d.cx; dx != 0 && dx >= -2 && dx <= 2 {
			keystroke = true
			if t-d.lastClick >= d.clickEvery || d.lastClick == 0 {
				d.lastClick = t
				out = append(out,
					telemetry.Event{TNs: t, Kind: telemetry.Down, X: x, Y: y},
					telemetry.Event{TNs: t, Kind: telemetry.Up, X: x, Y: y})
			}
		}
	}
	d.have, d.cx, d.cy, d.visible = true, s.CursorX, s.CursorY, s.CursorVisible
	return out, keystroke
}

// videoCodec encodes the capture: VideoToolbox, as the render does, which keeps libx264
// (GPL) out of the picture. Tests swap it where VideoToolbox is unavailable.
var videoCodec = []string{"-c:v", "h264_videotoolbox"}

// encoder pipes raw RGBA frames into ffmpeg.
type encoder struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	done  bool
	err   error
}

func startEncoder(dst string, w, h, fps int) (*encoder, error) {
	bin, err := ffmpeg.Require("ffmpeg")
	if err != nil {
		return nil, err
	}
	if err := ffmpeg.CheckNotOptionLike("output", dst); err != nil {
		return nil, err
	}
	// Text is mostly flat colour that barely changes, so even this rate is far more than
	// it uses; it only matters for the moments a whole screen scrolls.
	bps := max(8_000_000, w*h*fps/8)
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "rawvideo", "-pix_fmt", "rgba", "-s", fmt.Sprintf("%dx%d", w, h), "-r", strconv.Itoa(fps),
		"-i", "-"}
	args = append(args, videoCodec...)
	args = append(args, "-b:v", strconv.Itoa(bps), "-pix_fmt", "yuv420p", "-movflags", "+faststart", dst)
	cmd := exec.Command(bin, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}
	return &encoder{cmd: cmd, stdin: stdin}, nil
}

func (e *encoder) write(pix []byte) error {
	if _, err := e.stdin.Write(pix); err != nil {
		if errors.Is(err, syscall.EPIPE) {
			return e.finish()
		}
		return fmt.Errorf("write frame to ffmpeg: %w", err)
	}
	return nil
}

// finish closes the pipe and waits for ffmpeg. It is safe to call twice.
func (e *encoder) finish() error {
	if e.done {
		return e.err
	}
	e.done = true
	_ = e.stdin.Close()
	if err := e.cmd.Wait(); err != nil {
		// ffmpeg's first complaint names the cause; the rest is its unwinding.
		msg := err.Error()
		if b, ok := e.cmd.Stderr.(*limitedBuffer); ok {
			if first, _, _ := strings.Cut(strings.TrimSpace(string(b.b)), "\n"); first != "" {
				msg = first
			}
		}
		e.err = fmt.Errorf("encode capture: %s", msg)
	}
	return e.err
}

// limitedBuffer keeps the first few kB of ffmpeg's errors.
type limitedBuffer struct{ b []byte }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := 4096 - len(l.b); room > 0 {
		l.b = append(l.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return session.WritePrivate(path, b)
}
