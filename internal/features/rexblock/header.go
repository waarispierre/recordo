package rexblock

import (
	"image"
	"image/color"
	"math"
	"os"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"
)

// The pane header is drawn into the capture the way the Rex app draws a pane: the
// terminal's title on the left and the pane controls on the right, on the terminal's own
// background. The focus border is left out. The measurements are in points from the
// pane's outer edge, taken from the app.
const (
	headerPt         = 34   // outer top edge to the first terminal row
	titleLeftPt      = 13   // outer left edge to the title, or to its status symbol
	titleTextPt      = 34   // outer left edge to the title text after a status symbol
	titleAfterTermPt = 30.5 // outer left edge to the title text after the ">_" icon
	titleBasePt      = 23   // outer top edge to the title's baseline
	titleSizePt      = 14   // title font size
	symbolSizePt     = 18   // font size for a status symbol, about 13 points tall
	symbolBoldPt     = 0.7  // how far the symbol is smeared to match Rex's heavy icon
	iconCenterPt     = 17.5 // outer top edge to the icons' centre line
	iconRightPt      = 18.5 // outer right edge to the last icon's centre
	iconPitchPt      = 24   // between icon centres
	iconStrokePt     = 1    // icon line width
	iconAlpha        = 0.7  // icons are the title colour at this opacity
	titleGapPt       = 16   // least space between the title and the first icon
)

// titleFonts are tried for the header title: the macOS UI font first.
var titleFonts = []string{
	"/System/Library/Fonts/SFNS.ttf",
	"/System/Library/Fonts/Helvetica.ttc",
}

// paneHeader draws the Rex pane header above a terminal grid.
type paneHeader struct {
	scale  float64 // pixels per point
	title  []*faceFont
	text   color.RGBA
	icon   color.RGBA
	bg     color.RGBA
	canvas *image.RGBA // set while drawing
}

func newPaneHeader(scale float64, theme Theme, text color.RGBA) *paneHeader {
	h := &paneHeader{
		scale: scale, text: text, bg: theme.BG,
		icon: mixA(text, theme.BG, iconAlpha),
	}
	px := titleSizePt * scale
	paths := append(append([]string{}, titleFonts...), fallbackFonts...)
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil {
			if f, err := parseFont(b); err == nil {
				if ff, err := newFaceFont(f, px); err == nil {
					h.title = append(h.title, ff)
				}
			}
		}
	}
	if f, err := parseFont(goregular.TTF); err == nil {
		if ff, err := newFaceFont(f, px); err == nil {
			h.title = append(h.title, ff)
		}
	}
	return h
}

// height is the space the header takes above the terminal grid, in pixels.
func (h *paneHeader) height() int { return int(math.Round(headerPt * h.scale)) }

// draw paints the title and controls onto dst, whose bounds are the pane.
// app is the program status's app, which picks the status icon; "" for none.
func (h *paneHeader) draw(dst *image.RGBA, title, app string) {
	h.canvas = dst
	r := dst.Rect
	s := h.scale

	right := float64(r.Max.X) - iconRightPt*s
	cy := float64(r.Min.Y) + iconCenterPt*s
	icons := []func(cx, cy float64){h.iconClose, h.iconExpand, h.iconFloat, h.iconSplitDown, h.iconSplitRight}
	for i, draw := range icons {
		draw(right-float64(i)*iconPitchPt*s, cy)
	}
	firstIcon := right - float64(len(icons)-1)*iconPitchPt*s - 7*s
	x := float64(r.Min.X) + titleLeftPt*s
	// A title that leads with a symbol and a space — "✳ Fix login" from Claude Code —
	// shows the symbol as the pane's status icon, ahead of the text.
	// Rex puts an icon before the title: the program's own when it reported a status,
	// such as Claude Code's, and a terminal prompt otherwise.
	if icon, ok := appIcons[app]; ok {
		h.drawSymbol(dst, icon, x+6*s, cy)
		x = float64(r.Min.X) + titleTextPt*s
	} else {
		h.iconTerminal(x+6.5*s, cy+0.5*s)
		x = float64(r.Min.X) + titleAfterTermPt*s
	}
	h.drawTitle(dst, title, x, float64(r.Min.Y)+titleBasePt*s, firstIcon-titleGapPt*s)
}

// appIcons is the header icon Rex shows for a program that reports a status, by the app
// it reports.
var appIcons = map[string]rune{
	"claude-code": '✳',
}

// drawSymbol draws r centred on (cx, cy), in the title colour.
func (h *paneHeader) drawSymbol(dst *image.RGBA, r rune, cx, cy float64) {
	ff := h.faceFor(r)
	if ff == nil {
		return
	}
	face, err := newFaceFont(ff.font, symbolSizePt*h.scale)
	if err != nil {
		return
	}
	b, _, ok := face.face.GlyphBounds(r)
	if !ok {
		return
	}
	w := float64(b.Max.X-b.Min.X) / 64
	ht := float64(b.Max.Y-b.Min.Y) / 64
	dot := fixed.Point26_6{
		X: fixed.Int26_6((cx-w/2)*64) - b.Min.X,
		Y: fixed.Int26_6((cy-ht/2)*64) - b.Min.Y,
	}
	// Symbol fonts draw these thin; Rex's status icon is heavy. Drawing the glyph a few
	// times around its centre thickens every stroke evenly.
	k := fixed.Int26_6(symbolBoldPt * h.scale * 64)
	for _, o := range []fixed.Point26_6{{}, {X: k}, {X: -k}, {Y: k}, {Y: -k}} {
		drawGlyph(dst, face.face, dot.Add(o), r, h.text)
	}
}

// drawGlyph draws r with its origin at dot, blended in linear light, and returns its
// advance.
func drawGlyph(dst *image.RGBA, face font.Face, dot fixed.Point26_6, r rune, c color.RGBA) fixed.Int26_6 {
	dr, mask, maskp, adv, ok := face.Glyph(dot, r)
	if !ok {
		return adv
	}
	if a, isAlpha := mask.(*image.Alpha); isAlpha {
		blendMask(dst, dr, a, maskp, c)
	}
	return adv
}

// drawTitle writes title from x on the baseline y, cut short with an ellipsis before
// maxX.
func (h *paneHeader) drawTitle(dst *image.RGBA, title string, x, y, maxX float64) {
	if len(h.title) == 0 {
		return
	}
	runes := []rune(title)
	width := func(rs []rune) float64 {
		w := 0.0
		for _, r := range rs {
			if ff := h.faceFor(r); ff != nil {
				if a, ok := ff.face.GlyphAdvance(r); ok {
					w += float64(a) / 64
				}
			}
		}
		return w
	}
	if x+width(runes) > maxX {
		for len(runes) > 0 && x+width(append(runes, '…')) > maxX {
			runes = runes[:len(runes)-1]
		}
		runes = append(runes, '…')
	}
	// Blended in linear light, the system font's regular weight comes out as heavy as
	// the medium Rex draws, so it needs no faking.
	dot := fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
	for _, r := range runes {
		ff := h.faceFor(r)
		if ff == nil {
			continue
		}
		dot.X += drawGlyph(dst, ff.face, dot, r, h.text)
	}
}

func (h *paneHeader) faceFor(r rune) *faceFont {
	for _, ff := range h.title {
		if ff.has(r) {
			return ff
		}
	}
	return nil
}

// The controls. Each is centred on (cx, cy) in pixels; shapes are given in points
// relative to that centre, as measured in the app (about 13×10 points each).

func (h *paneHeader) iconSplitRight(cx, cy float64) {
	h.box(cx, cy, 0, 0, 12, 9)
	h.line(cx, cy, 0, -4.5, 0, 4.5)
}

func (h *paneHeader) iconSplitDown(cx, cy float64) {
	h.box(cx, cy, 0, 0, 12, 9)
	h.line(cx, cy, -6, 0, 6, 0)
}

func (h *paneHeader) iconFloat(cx, cy float64) {
	s := h.scale
	// The back window shows only where the front one does not cover it.
	h.box(cx, cy, -1.5, -1.5, 9, 8)
	fillRoundRect(h.canvas, cx+(1.5-4.75)*s, cy+(1.5-4)*s, 9.5*s, 8*s, 1.5*s, h.bg)
	h.box(cx, cy, 1.5, 1.5, 9.5, 8)
}

func (h *paneHeader) iconExpand(cx, cy float64) {
	const a, head = 5.0, 3.5
	h.line(cx, cy, -1, -1, -a, -a)
	h.line(cx, cy, -a, -a, -a+head, -a)
	h.line(cx, cy, -a, -a, -a, -a+head)
	h.line(cx, cy, 1, 1, a, a)
	h.line(cx, cy, a, a, a-head, a)
	h.line(cx, cy, a, a, a, a-head)
}

// iconTerminal is Rex's ">_" for a pane with no program status: a chevron and an
// underscore.
func (h *paneHeader) iconTerminal(cx, cy float64) {
	const w = 1.6
	h.lineW(cx, cy, -6, -4.5, 0.5, 0, w)
	h.lineW(cx, cy, 0.5, 0, -6, 4.5, w)
	h.lineW(cx, cy, 0.5, 4.5, 6, 4.5, w)
}

func (h *paneHeader) iconClose(cx, cy float64) {
	const a = 4.5
	h.line(cx, cy, -a, -a, a, a)
	h.line(cx, cy, -a, a, a, -a)
}

// box strokes a w×ht rounded rectangle centred (ox, oy) points from (cx, cy).
func (h *paneHeader) box(cx, cy, ox, oy, w, ht float64) {
	s := h.scale
	strokeRoundRect(h.canvas, cx+(ox-w/2)*s, cy+(oy-ht/2)*s, w*s, ht*s, 2*s, iconStrokePt*s, h.icon)
}

// line strokes from (x0, y0) to (x1, y1), in points from (cx, cy).
func (h *paneHeader) line(cx, cy, x0, y0, x1, y1 float64) {
	h.lineW(cx, cy, x0, y0, x1, y1, iconStrokePt)
}

// lineW is line with a stroke width in points.
func (h *paneHeader) lineW(cx, cy, x0, y0, x1, y1, width float64) {
	s := h.scale
	strokeLine(h.canvas, cx+x0*s, cy+y0*s, cx+x1*s, cy+y1*s, width*s, h.icon)
}

// strokeRoundRect strokes the rounded rectangle whose stroke centre line is (x, y, w, h)
// with corner radius r, anti-aliased.
func strokeRoundRect(dst *image.RGBA, x, y, w, ht, r, width float64, c color.RGBA) {
	cx, cy := x+w/2, y+ht/2
	shade(dst, x-width, y-width, w+2*width, ht+2*width, c, func(px, py float64) float64 {
		d := math.Abs(sdRoundRect(px-cx, py-cy, w/2, ht/2, r))
		return width/2 + 0.5 - d
	})
}

// fillRoundRect fills a rounded rectangle, anti-aliased.
func fillRoundRect(dst *image.RGBA, x, y, w, ht, r float64, c color.RGBA) {
	cx, cy := x+w/2, y+ht/2
	shade(dst, x-1, y-1, w+2, ht+2, c, func(px, py float64) float64 {
		return 0.5 - sdRoundRect(px-cx, py-cy, w/2, ht/2, r)
	})
}

// strokeLine draws a segment with round ends, anti-aliased.
func strokeLine(dst *image.RGBA, x0, y0, x1, y1, width float64, c color.RGBA) {
	minX, maxX := math.Min(x0, x1)-width, math.Max(x0, x1)+width
	minY, maxY := math.Min(y0, y1)-width, math.Max(y0, y1)+width
	dx, dy := x1-x0, y1-y0
	l2 := dx*dx + dy*dy
	shade(dst, minX, minY, maxX-minX, maxY-minY, c, func(px, py float64) float64 {
		t := 0.0
		if l2 > 0 {
			t = math.Max(0, math.Min(1, ((px-x0)*dx+(py-y0)*dy)/l2))
		}
		d := math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
		return width/2 + 0.5 - d
	})
}

// sdRoundRect is the signed distance from (px, py), relative to the centre, to a rounded
// rectangle with half-size (hw, hh) and corner radius r.
func sdRoundRect(px, py, hw, hh, r float64) float64 {
	r = math.Min(r, math.Min(hw, hh))
	qx, qy := math.Abs(px)-(hw-r), math.Abs(py)-(hh-r)
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	return outside + math.Min(math.Max(qx, qy), 0) - r
}

// shade blends c over every pixel in the box by coverage(pixel centre), clamped to 0–1,
// in linear light like text (see blendMask).
func shade(dst *image.RGBA, x, y, w, ht float64, c color.RGBA, coverage func(px, py float64) float64) {
	b := image.Rect(int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+w)), int(math.Ceil(y+ht))).Intersect(dst.Rect)
	for py := b.Min.Y; py < b.Max.Y; py++ {
		for px := b.Min.X; px < b.Max.X; px++ {
			a := math.Max(0, math.Min(1, coverage(float64(px)+0.5, float64(py)+0.5)))
			if a == 0 {
				continue
			}
			i := dst.PixOffset(px, py)
			p := dst.Pix[i : i+4 : i+4]
			t := float32(a)
			p[0] = fromLinear(toLinear[p[0]] + (toLinear[c.R]-toLinear[p[0]])*t)
			p[1] = fromLinear(toLinear[p[1]] + (toLinear[c.G]-toLinear[p[1]])*t)
			p[2] = fromLinear(toLinear[p[2]] + (toLinear[c.B]-toLinear[p[2]])*t)
			p[3] = 0xff
		}
	}
}

// mixA is fg at opacity a over bg.
func mixA(fg, bg color.RGBA, a float64) color.RGBA { return mix(bg, fg, a) }
