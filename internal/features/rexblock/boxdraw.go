package rexblock

import (
	"image"
	"math"
)

// Box-drawing, block and braille characters are drawn here rather than from the font.
// Fonts draw them to the em box, not the cell, so with any line spacing at all the
// borders of a TUI come out dashed, with a gap between every row. Terminals draw them
// procedurally for the same reason.

// Arm weights.
const (
	none = iota
	light
	heavy
	double
)

// arms is the up, right, down, left weight of a line character.
type arms [4]uint8

// lineArms covers U+2500–U+257F. Dashed lines draw solid; double lines draw as two thin
// strokes.
func lineArms(ch rune) (arms, bool) {
	const L, H, D = light, heavy, double
	switch ch {
	case '─', '┄', '┈', '╌':
		return arms{0, L, 0, L}, true
	case '━', '┅', '┉', '╍':
		return arms{0, H, 0, H}, true
	case '│', '┆', '┊', '╎':
		return arms{L, 0, L, 0}, true
	case '┃', '┇', '┋', '╏':
		return arms{H, 0, H, 0}, true
	case '┌', '╭':
		return arms{0, L, L, 0}, true
	case '┍':
		return arms{0, H, L, 0}, true
	case '┎':
		return arms{0, L, H, 0}, true
	case '┏':
		return arms{0, H, H, 0}, true
	case '┐', '╮':
		return arms{0, 0, L, L}, true
	case '┑':
		return arms{0, 0, L, H}, true
	case '┒':
		return arms{0, 0, H, L}, true
	case '┓':
		return arms{0, 0, H, H}, true
	case '└', '╰':
		return arms{L, L, 0, 0}, true
	case '┕':
		return arms{L, H, 0, 0}, true
	case '┖':
		return arms{H, L, 0, 0}, true
	case '┗':
		return arms{H, H, 0, 0}, true
	case '┘', '╯':
		return arms{L, 0, 0, L}, true
	case '┙':
		return arms{L, 0, 0, H}, true
	case '┚':
		return arms{H, 0, 0, L}, true
	case '┛':
		return arms{H, 0, 0, H}, true
	case '├':
		return arms{L, L, L, 0}, true
	case '┣':
		return arms{H, H, H, 0}, true
	case '┤':
		return arms{L, 0, L, L}, true
	case '┫':
		return arms{H, 0, H, H}, true
	case '┬':
		return arms{0, L, L, L}, true
	case '┳':
		return arms{0, H, H, H}, true
	case '┴':
		return arms{L, L, 0, L}, true
	case '┻':
		return arms{H, H, 0, H}, true
	case '┼':
		return arms{L, L, L, L}, true
	case '╋':
		return arms{H, H, H, H}, true
	case '═':
		return arms{0, D, 0, D}, true
	case '║':
		return arms{D, 0, D, 0}, true
	case '╔', '╒', '╓':
		return arms{0, D, D, 0}, true
	case '╗', '╕', '╖':
		return arms{0, 0, D, D}, true
	case '╚', '╘', '╙':
		return arms{D, D, 0, 0}, true
	case '╝', '╛', '╜':
		return arms{D, 0, 0, D}, true
	case '╠', '╞', '╟':
		return arms{D, D, D, 0}, true
	case '╣', '╡', '╢':
		return arms{D, 0, D, D}, true
	case '╦', '╤', '╥':
		return arms{0, D, D, D}, true
	case '╩', '╧', '╨':
		return arms{D, D, 0, D}, true
	case '╬', '╪', '╫':
		return arms{D, D, D, D}, true
	case '╴':
		return arms{0, 0, 0, L}, true
	case '╵':
		return arms{L, 0, 0, 0}, true
	case '╶':
		return arms{0, L, 0, 0}, true
	case '╷':
		return arms{0, 0, L, 0}, true
	case '╸':
		return arms{0, 0, 0, H}, true
	case '╹':
		return arms{H, 0, 0, 0}, true
	case '╺':
		return arms{0, H, 0, 0}, true
	case '╻':
		return arms{0, 0, H, 0}, true
	case '╼':
		return arms{0, H, 0, L}, true
	case '╽':
		return arms{L, 0, H, 0}, true
	case '╾':
		return arms{0, L, 0, H}, true
	case '╿':
		return arms{H, 0, L, 0}, true
	}
	// The remaining mixed-weight joints (┝ ┞ ┟ …) draw light.
	switch {
	case ch >= '├' && ch <= '┣':
		return arms{L, L, L, 0}, true
	case ch >= '┤' && ch <= '┫':
		return arms{L, 0, L, L}, true
	case ch >= '┬' && ch <= '┳':
		return arms{0, L, L, L}, true
	case ch >= '┴' && ch <= '┻':
		return arms{L, L, 0, L}, true
	case ch >= '┼' && ch <= '╋':
		return arms{L, L, L, L}, true
	}
	return arms{}, false
}

// boxGlyph draws ch into a w×h coverage mask, or returns nil when ch is not drawn here.
func boxGlyph(ch rune, w, h, stroke int) *image.Alpha {
	switch {
	case ch >= 0x2500 && ch <= 0x257f:
		a, ok := lineArms(ch)
		if !ok {
			return nil
		}
		m := image.NewAlpha(image.Rect(0, 0, w, h))
		if ch >= '╭' && ch <= '╰' {
			drawArc(m, ch, stroke)
		} else {
			drawArms(m, a, stroke)
		}
		return m
	case ch >= 0x2580 && ch <= 0x259f:
		return blockGlyph(ch, w, h)
	case ch >= 0x2800 && ch <= 0x28ff:
		return brailleGlyph(ch, w, h, stroke)
	}
	return nil
}

func fill(m *image.Alpha, r image.Rectangle, v uint8) {
	r = r.Intersect(m.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := m.Pix[(y-m.Rect.Min.Y)*m.Stride:]
		for x := r.Min.X; x < r.Max.X; x++ {
			if row[x-m.Rect.Min.X] < v {
				row[x-m.Rect.Min.X] = v
			}
		}
	}
}

// drawArms draws each arm from the cell centre to its edge. Arms overlap at the centre,
// so joints close without special cases.
func drawArms(m *image.Alpha, a arms, stroke int) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	cx, cy := w/2, h/2
	thick := func(wt uint8) int {
		if wt == heavy {
			return stroke * 2
		}
		return stroke
	}
	// lines yields the offsets of the one or two parallel strokes of an arm.
	lines := func(wt uint8) []int {
		if wt == double {
			return []int{-stroke, stroke}
		}
		return []int{0}
	}
	for dir, wt := range a {
		if wt == none {
			continue
		}
		t := thick(wt)
		reach := t / 2
		if wt == double {
			reach = stroke + stroke/2 + 1
		}
		for _, off := range lines(wt) {
			switch dir {
			case 0: // up
				x := cx - t/2 + off
				fill(m, image.Rect(x, 0, x+t, cy+reach+1), 0xff)
			case 2: // down
				x := cx - t/2 + off
				fill(m, image.Rect(x, cy-reach, x+t, h), 0xff)
			case 1: // right
				y := cy - t/2 + off
				fill(m, image.Rect(cx-reach, y, w, y+t), 0xff)
			case 3: // left
				y := cy - t/2 + off
				fill(m, image.Rect(0, y, cx+reach+1, y+t), 0xff)
			}
		}
	}
}

// drawArc draws a rounded corner (╭ ╮ ╯ ╰): a quarter circle around the cell centre,
// joined to the two cell edges it connects by straight runs.
func drawArc(m *image.Alpha, ch rune, stroke int) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	cx, cy := float64(w/2)+0.5, float64(h/2)+0.5
	if stroke%2 == 0 {
		cx, cy = float64(w/2), float64(h/2)
	}
	r := math.Min(float64(w), float64(h)) / 2
	// sx, sy point from the cell centre toward the arc's own centre.
	var sx, sy float64
	switch ch {
	case '╭':
		sx, sy = 1, 1
	case '╮':
		sx, sy = -1, 1
	case '╯':
		sx, sy = -1, -1
	case '╰':
		sx, sy = 1, -1
	}
	ax, ay := cx+sx*r, cy+sy*r
	half := float64(stroke) / 2
	for y := range h {
		for x := range w {
			px, py := float64(x)+0.5, float64(y)+0.5
			var d float64
			switch {
			case (px-ax)*sx <= 0 && (py-ay)*sy <= 0:
				// In the arc's quadrant: distance to the circle.
				d = math.Abs(math.Hypot(px-ax, py-ay) - r)
			case (px-ax)*sx > 0 && math.Abs(py-cy) <= half+1:
				// The straight run toward the horizontal edge.
				d = math.Abs(py - cy)
			case (py-ay)*sy > 0 && math.Abs(px-cx) <= half+1:
				// The straight run toward the vertical edge.
				d = math.Abs(px - cx)
			default:
				continue
			}
			cov := math.Max(0, math.Min(1, half+0.5-d))
			if cov > 0 {
				i := y*m.Stride + x
				m.Pix[i] = max(m.Pix[i], uint8(cov*255))
			}
		}
	}
}

// blockGlyph draws U+2580–U+259F: halves, eighths, shades and quadrants.
func blockGlyph(ch rune, w, h int) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	eighthH := func(n int) int { return int(math.Round(float64(h*n) / 8)) }
	eighthW := func(n int) int { return int(math.Round(float64(w*n) / 8)) }
	switch {
	case ch == '▀':
		fill(m, image.Rect(0, 0, w, h/2), 0xff)
	case ch >= '▁' && ch <= '█':
		n := int(ch-'▁') + 1
		fill(m, image.Rect(0, h-eighthH(n), w, h), 0xff)
	case ch >= '▉' && ch <= '▏':
		n := 8 - int(ch-'▉') - 1
		fill(m, image.Rect(0, 0, eighthW(n), h), 0xff)
	case ch == '▐':
		fill(m, image.Rect(w/2, 0, w, h), 0xff)
	case ch == '░' || ch == '▒' || ch == '▓':
		fill(m, m.Rect, uint8(0x40*(int(ch-'░')+1)))
	case ch == '▔':
		fill(m, image.Rect(0, 0, w, eighthH(1)), 0xff)
	case ch == '▕':
		fill(m, image.Rect(w-eighthW(1), 0, w, h), 0xff)
	default:
		// Quadrants: bits are upper-left, upper-right, lower-left, lower-right.
		quads := map[rune]uint8{
			'▖': 0b0010, '▗': 0b0001, '▘': 0b1000, '▙': 0b1011, '▚': 0b1001,
			'▛': 0b1110, '▜': 0b1101, '▝': 0b0100, '▞': 0b0110, '▟': 0b0111,
		}
		q, ok := quads[ch]
		if !ok {
			return nil
		}
		hw, hh := w/2, h/2
		if q&0b1000 != 0 {
			fill(m, image.Rect(0, 0, hw, hh), 0xff)
		}
		if q&0b0100 != 0 {
			fill(m, image.Rect(hw, 0, w, hh), 0xff)
		}
		if q&0b0010 != 0 {
			fill(m, image.Rect(0, hh, hw, h), 0xff)
		}
		if q&0b0001 != 0 {
			fill(m, image.Rect(hw, hh, w, h), 0xff)
		}
	}
	return m
}

// brailleGlyph draws U+2800–U+28FF as a 2×4 grid of dots, which is what graphing TUIs
// such as btop rely on.
func brailleGlyph(ch rune, w, h, stroke int) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	bits := uint8(ch - 0x2800)
	// Dot numbering: 1 2 3 7 down the left column, 4 5 6 8 down the right.
	pos := [8][2]int{{0, 0}, {0, 1}, {0, 2}, {1, 0}, {1, 1}, {1, 2}, {0, 3}, {1, 3}}
	dot := max(stroke*2, min(w, h)/5)
	for i, p := range pos {
		if bits&(1<<i) == 0 {
			continue
		}
		cx := w * (1 + 2*p[0]) / 4
		cy := h * (1 + 2*p[1]) / 8
		fill(m, image.Rect(cx-dot/2, cy-dot/2, cx-dot/2+dot, cy-dot/2+dot), 0xff)
	}
	return m
}
