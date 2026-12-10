package rexblock

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/gomonobolditalic"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/waarispierre/recordo/internal/domain/termscreen"
	"github.com/waarispierre/recordo/internal/platform/macos"
)

// fallbackFonts are tried, in order, for characters the main font lacks, after any Nerd
// Font the user has installed (see nerdFont). They ship with macOS; any that are missing
// are skipped. Colour emoji are bitmaps x/image cannot read; CoreText draws those (see
// macos.Emoji).
var fallbackFonts = []string{
	"/System/Library/Fonts/Menlo.ttc",
	"/System/Library/Fonts/Apple Symbols.ttf",
	"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
}

// Theme is the terminal's default colours. A zero Cursor draws the cursor as inverse
// video.
type Theme struct {
	FG, BG             color.RGBA
	Cursor, CursorText color.RGBA
}

// faceFont pairs a drawable face with its font, which answers "do you have this
// character?" — a face alone draws the .notdef box for missing ones.
type faceFont struct {
	face font.Face
	font *sfnt.Font
	buf  sfnt.Buffer
}

func (f *faceFont) has(r rune) bool {
	i, err := f.font.GlyphIndex(&f.buf, r)
	return err == nil && i != 0
}

type glyphKey struct {
	text  string
	style uint8
	cells uint8
}

// glyph is a cached drawing of a grapheme, positioned relative to its cell's top-left
// corner: a coverage mask painted in the text colour, or a colour emoji drawn as is.
type glyph struct {
	mask  *image.Alpha // nil draws nothing
	color *image.RGBA  // a colour emoji; takes the place of mask
}

// Rasterizer draws termscreen grids into RGBA images at a fixed cell size.
type Rasterizer struct {
	// styles are regular, bold, italic and bold italic.
	styles [4]*faceFont
	// synthBold double-strikes bold text, for a custom font that has no bold of its own.
	synthBold bool
	fallback  []*faceFont
	loadedFB  bool
	px        float64

	CellW, CellH int
	ascent       int
	stroke       int
	cache        map[glyphKey]glyph
}

// Fonts is a font family's four styles, ready to be sized.
type Fonts struct {
	// styles are regular, bold, italic and bold italic; a missing style is the regular.
	styles [4]*sfnt.Font
	// synthBold double-strikes bold text, for a family with no bold of its own.
	synthBold bool
	// Name says where the fonts came from, for messages.
	Name string
}

// LoadFonts loads the font file at path, or else the installed family named family, or
// else the built-in Go Mono.
func LoadFonts(path, family string) (*Fonts, error) {
	switch {
	case path != "":
		return loadFontFile(path)
	case family != "":
		return findFamily(family)
	}
	f := &Fonts{Name: "Go Mono"}
	for i, ttf := range [][]byte{gomono.TTF, gomonobold.TTF, gomonoitalic.TTF, gomonobolditalic.TTF} {
		font, err := parseFont(ttf)
		if err != nil {
			return nil, err
		}
		f.styles[i] = font
	}
	return f, nil
}

func loadFontFile(path string) (*Fonts, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("font: %w", err)
	}
	regular, err := parseFont(b)
	if err != nil {
		return nil, fmt.Errorf("font %s: %w", path, err)
	}
	f := &Fonts{styles: [4]*sfnt.Font{regular, regular, regular, regular}, synthBold: true, Name: filepath.Base(path)}
	// A family installed as Name-Regular.ttf usually has Name-Bold.ttf and friends
	// beside it; use them rather than faking bold and dropping italic.
	for i, suffix := range []string{"", "Bold", "Italic", "BoldItalic"} {
		if i == 0 {
			continue
		}
		sib, ok := sibling(path, suffix)
		if !ok {
			continue
		}
		if b, err := os.ReadFile(sib); err == nil {
			if font, err := parseFont(b); err == nil {
				f.styles[i] = font
				if i == 1 {
					f.synthBold = false
				}
			}
		}
	}
	return f, nil
}

// NewRasterizer loads fontPath (or Go Mono when "") at px pixels per em.
func NewRasterizer(fontPath string, px float64) (*Rasterizer, error) {
	f, err := LoadFonts(fontPath, "")
	if err != nil {
		return nil, err
	}
	return f.Rasterizer(px, 0, 0)
}

// Rasterizer sizes the fonts. With cellW and cellH zero the text is px pixels per em and
// the cell follows the font's metrics. Otherwise the cell is exactly cellW×cellH pixels,
// as the terminal being matched draws it, and the text is sized to fill its width.
func (f *Fonts) Rasterizer(px float64, cellW, cellH int) (*Rasterizer, error) {
	if cellW > 0 {
		probe, err := newFaceFont(f.styles[0], 100)
		if err != nil {
			return nil, err
		}
		adv, ok := probe.face.GlyphAdvance('0')
		if !ok || adv <= 0 {
			return nil, fmt.Errorf("%s has no digits, so it cannot set the cell width", f.Name)
		}
		px = float64(cellW) * 100 / (float64(adv) / 64)
	}
	r := &Rasterizer{px: px, synthBold: f.synthBold, cache: map[glyphKey]glyph{}}
	for i, font := range f.styles {
		if font == nil {
			font = f.styles[0]
		}
		ff, err := newFaceFont(font, px)
		if err != nil {
			return nil, err
		}
		r.styles[i] = ff
	}

	m := r.styles[0].face.Metrics()
	adv, ok := r.styles[0].face.GlyphAdvance('0')
	if !ok {
		return nil, fmt.Errorf("%s has no digits, so it cannot set the cell width", f.Name)
	}
	r.CellW = max(adv.Round(), 1)
	r.ascent = m.Ascent.Ceil()
	r.CellH = max(m.Height.Ceil(), r.ascent+m.Descent.Ceil(), 1)
	if cellW > 0 && cellH > 0 {
		// Centre the font's ascent and descent in the given line height, as terminals do.
		textH := m.Ascent.Ceil() + m.Descent.Ceil()
		r.CellW, r.CellH = cellW, cellH
		r.ascent = m.Ascent.Ceil() + (cellH-textH)/2
	}
	r.stroke = max(int(math.Round(px/14)), 1)
	return r, nil
}

// sibling is the style variant beside a "-Regular" font file, such as
// JetBrainsMono-Bold.ttf for JetBrainsMono-Regular.ttf.
func sibling(path, style string) (string, bool) {
	dir, base := filepath.Split(path)
	ext := filepath.Ext(base)
	stem, ok := strings.CutSuffix(strings.TrimSuffix(base, ext), "-Regular")
	if !ok {
		return "", false
	}
	p := filepath.Join(dir, stem+"-"+style+ext)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// nerdFont is a Nerd Font in the user's font folder, for the icons shell prompts such as
// starship draw from the Private Use Area. "" when there is none.
func nerdFont() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, pattern := range []string{"*NerdFontMono-Regular.*", "*NerdFont-Regular.*", "*Nerd*Regular.*"} {
		if m, _ := filepath.Glob(filepath.Join(home, "Library", "Fonts", pattern)); len(m) > 0 {
			return m[0]
		}
	}
	return ""
}

func parseFont(b []byte) (*sfnt.Font, error) {
	if f, err := opentype.Parse(b); err == nil {
		return f, nil
	}
	c, err := opentype.ParseCollection(b)
	if err != nil {
		return nil, err
	}
	return c.Font(0)
}

func newFaceFont(f *sfnt.Font, px float64) (*faceFont, error) {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	return &faceFont{face: face, font: f}, nil
}

func (r *Rasterizer) loadFallbacks() {
	if r.loadedFB {
		return
	}
	r.loadedFB = true
	paths := fallbackFonts
	if nf := nerdFont(); nf != "" {
		paths = append([]string{nf}, paths...)
	}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		f, err := parseFont(b)
		if err != nil {
			continue
		}
		if ff, err := newFaceFont(f, r.px); err == nil {
			r.fallback = append(r.fallback, ff)
		}
	}
}

// Size is the pixel size of a cols×rows grid.
func (r *Rasterizer) Size(cols, rows int) (int, int) { return cols * r.CellW, rows * r.CellH }

// Draw paints s with its top-left cell at origin. Cells past the grid are left alone.
func (r *Rasterizer) Draw(dst *image.RGBA, origin image.Point, s *termscreen.Screen, theme Theme) {
	if s.FG != nil {
		theme.FG = rgba(*s.FG)
	}
	if s.BG != nil {
		theme.BG = rgba(*s.BG)
	}
	for y := range s.Rows {
		for x := range s.Cols {
			c := s.At(x, y)
			if x > 0 && c.Text == "" && s.At(x-1, y).Wide {
				continue // drawn with its left half
			}
			cells := 1
			if c.Wide {
				cells = 2
			}
			fg, bg := r.colours(c, s, theme)
			if s.CursorVisible && x == s.CursorX && y == s.CursorY {
				if theme.Cursor.A != 0 {
					fg, bg = theme.CursorText, theme.Cursor
				} else {
					fg, bg = bg, fg
				}
			}
			at := origin.Add(image.Pt(x*r.CellW, y*r.CellH))
			cell := image.Rect(0, 0, cells*r.CellW, r.CellH).Add(at)
			draw.Draw(dst, cell, image.NewUniform(bg), image.Point{}, draw.Src)
			if c.Attr&termscreen.Invisible != 0 {
				continue
			}
			src := image.NewUniform(fg)
			if c.Text != "" && c.Text != " " {
				style := uint8(0)
				if c.Attr&termscreen.Bold != 0 {
					style |= 1
				}
				if c.Attr&termscreen.Italic != 0 {
					style |= 2
				}
				if g := r.glyph(c.Text, style, cells); g.color != nil {
					draw.Draw(dst, g.color.Rect.Add(at), g.color, image.Point{}, draw.Over)
				} else if g.mask != nil {
					b := g.mask.Bounds().Add(at)
					blendMask(dst, b, g.mask, g.mask.Bounds().Min, fg)
					if style&1 != 0 && r.synthBold && !isBoxOrBlock(c.Text) {
						blendMask(dst, b.Add(image.Pt(r.stroke, 0)), g.mask, g.mask.Bounds().Min, fg)
					}
				}
			}
			if c.Attr&termscreen.Underline != 0 {
				y0 := at.Y + min(r.ascent+r.stroke, r.CellH-r.stroke)
				draw.Draw(dst, image.Rect(cell.Min.X, y0, cell.Max.X, y0+r.stroke), src, image.Point{}, draw.Over)
			}
			if c.Attr&termscreen.Strike != 0 {
				y0 := at.Y + r.ascent*2/3
				draw.Draw(dst, image.Rect(cell.Min.X, y0, cell.Max.X, y0+r.stroke), src, image.Point{}, draw.Over)
			}
		}
	}
}

// colours resolves a cell's foreground and background, applying inverse and faint.
func (r *Rasterizer) colours(c *termscreen.Cell, s *termscreen.Screen, theme Theme) (color.RGBA, color.RGBA) {
	resolve := func(col termscreen.Color, def color.RGBA) color.RGBA {
		switch col.Kind {
		case termscreen.Indexed:
			return rgba(s.Palette[col.Index])
		case termscreen.RGB:
			return color.RGBA{col.R, col.G, col.B, 0xff}
		}
		return def
	}
	fg, bg := resolve(c.FG, theme.FG), resolve(c.BG, theme.BG)
	if c.Attr&termscreen.Inverse != 0 {
		fg, bg = bg, fg
	}
	if c.Attr&termscreen.Faint != 0 {
		fg = mix(fg, bg, 0.5)
	}
	return fg, bg
}

// glyph returns the cached mask for a grapheme, drawing it on first use.
func (r *Rasterizer) glyph(text string, style uint8, cells int) glyph {
	key := glyphKey{text, style, uint8(cells)}
	if g, ok := r.cache[key]; ok {
		return g
	}
	g := r.render(text, style, cells)
	r.cache[key] = g
	return g
}

func (r *Rasterizer) render(text string, style uint8, cells int) glyph {
	ch, _ := utf8.DecodeRuneInString(text)
	w := cells * r.CellW
	if m := boxGlyph(ch, w, r.CellH, r.stroke); m != nil {
		return glyph{mask: m}
	}
	// Emoji take two cells, or one with a variation selector asking for emoji style.
	// CoreText decides: it draws only what Apple Color Emoji has as a picture, so wide
	// text such as CJK falls through to the fonts below.
	if cells == 2 || strings.ContainsRune(text, '\uFE0F') {
		if img, ok := macos.Emoji(text, w, r.CellH); ok {
			return glyph{color: img}
		}
	}
	ff := r.styles[style]
	if !ff.has(ch) {
		ff = r.fallbackFor(ch)
		if ff == nil {
			return glyph{}
		}
	}
	dot := fixed.Point26_6{Y: fixed.I(r.ascent)}
	// A wide character in a font that draws it narrow is centred in its two cells.
	if adv, ok := ff.face.GlyphAdvance(ch); ok && cells > 1 {
		if gap := fixed.I(w) - adv; gap > 0 {
			dot.X = gap / 2
		}
	}
	dr, mask, maskp, _, ok := ff.face.Glyph(dot, ch)
	if !ok || dr.Empty() {
		return glyph{}
	}
	// The face reuses its mask buffer, so the cache needs its own copy.
	a := image.NewAlpha(dr)
	draw.Draw(a, dr, mask, maskp, draw.Src)
	return glyph{mask: a}
}

// fallbackFor is the first fallback font that has ch, or nil.
func (r *Rasterizer) fallbackFor(ch rune) *faceFont {
	r.loadFallbacks()
	for _, fb := range r.fallback {
		if fb.has(ch) {
			return fb
		}
	}
	return nil
}

// blendMask paints c through mask onto dst over rectangle r, mixing in linear light
// rather than on sRGB values. That is how macOS draws text: light text on a dark ground
// keeps its full weight at the antialiased edges instead of thinning out, which is what
// makes it look crisp.
func blendMask(dst *image.RGBA, r image.Rectangle, mask *image.Alpha, mp image.Point, c color.RGBA) {
	clipped := r.Intersect(dst.Rect)
	mp = mp.Add(clipped.Min.Sub(r.Min))
	cr, cg, cb := toLinear[c.R], toLinear[c.G], toLinear[c.B]
	for y := 0; y < clipped.Dy(); y++ {
		mrow := mask.Pix[mask.PixOffset(mp.X, mp.Y+y):]
		drow := dst.Pix[dst.PixOffset(clipped.Min.X, clipped.Min.Y+y):]
		for x := 0; x < clipped.Dx(); x++ {
			a := mrow[x]
			if a == 0 {
				continue
			}
			p := drow[x*4 : x*4+4 : x*4+4]
			if a == 0xff {
				p[0], p[1], p[2] = c.R, c.G, c.B
				continue
			}
			t := float32(a) / 255
			p[0] = fromLinear(toLinear[p[0]] + (cr-toLinear[p[0]])*t)
			p[1] = fromLinear(toLinear[p[1]] + (cg-toLinear[p[1]])*t)
			p[2] = fromLinear(toLinear[p[2]] + (cb-toLinear[p[2]])*t)
		}
	}
}

// toLinear maps an sRGB byte to linear light, 0–1.
var toLinear = func() (t [256]float32) {
	for i := range t {
		v := float64(i) / 255
		if v <= 0.04045 {
			t[i] = float32(v / 12.92)
		} else {
			t[i] = float32(math.Pow((v+0.055)/1.055, 2.4))
		}
	}
	return t
}()

// fromLinearLUT maps linear light, in 4096 steps, back to an sRGB byte.
var fromLinearLUT = func() (t [4096]uint8) {
	for i := range t {
		v := float64(i) / 4095
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		t[i] = uint8(math.Round(v * 255))
	}
	return t
}()

func fromLinear(v float32) uint8 {
	return fromLinearLUT[int(max(0, min(v, 1))*4095+0.5)]
}

func rgba(c termscreen.RGBColor) color.RGBA { return color.RGBA{c.R, c.G, c.B, 0xff} }

func mix(a, b color.RGBA, t float64) color.RGBA {
	l := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-t) + float64(y)*t)) }
	return color.RGBA{l(a.R, b.R), l(a.G, b.G), l(a.B, b.B), 0xff}
}

func isBoxOrBlock(text string) bool {
	ch, _ := utf8.DecodeRuneInString(text)
	return (ch >= 0x2500 && ch <= 0x259f) || (ch >= 0x2800 && ch <= 0x28ff)
}
