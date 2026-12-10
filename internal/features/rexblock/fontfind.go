package rexblock

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// fontDirs are where macOS keeps installed fonts, user fonts first.
func fontDirs() []string {
	dirs := []string{"/Library/Fonts", "/System/Library/Fonts", "/System/Library/Fonts/Supplemental"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append([]string{filepath.Join(home, "Library", "Fonts")}, dirs...)
	}
	return dirs
}

// findFamily finds the installed font family named family — "Menlo", "JetBrainsMono
// Nerd Font" — and its bold and italic styles.
//
// Reading every installed font to learn its name would mean hundreds of megabytes, so
// files are shortlisted by name first: a family's files are, in practice, named after
// it. Each shortlisted font's own name table then decides.
func findFamily(family string) (*Fonts, error) {
	want := squash(family)
	f := &Fonts{Name: family}
	found := false
	for _, dir := range fontDirs() {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext != ".ttf" && ext != ".otf" && ext != ".ttc" && ext != ".otc" {
				continue
			}
			if !strings.HasPrefix(squash(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))), want) {
				continue
			}
			for _, font := range fontsIn(filepath.Join(dir, e.Name())) {
				var buf sfnt.Buffer
				name := firstName(font, &buf, sfnt.NameIDTypographicFamily, sfnt.NameIDFamily)
				if squash(name) != want {
					continue
				}
				style := styleIndex(firstName(font, &buf, sfnt.NameIDTypographicSubfamily, sfnt.NameIDSubfamily))
				if style >= 0 && f.styles[style] == nil {
					f.styles[style] = font
					found = true
				}
			}
		}
		if found {
			// One directory's copy of the family, not a mix of two installs.
			break
		}
	}
	if f.styles[0] == nil {
		for _, s := range f.styles {
			if s != nil {
				f.styles[0] = s
				break
			}
		}
	}
	if f.styles[0] == nil {
		return nil, fmt.Errorf("font %q is not installed", family)
	}
	f.synthBold = f.styles[1] == nil
	return f, nil
}

// fontsIn is every font in a file: one, or several for a collection.
func fontsIn(path string) []*sfnt.Font {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if f, err := opentype.Parse(b); err == nil {
		return []*sfnt.Font{f}
	}
	c, err := opentype.ParseCollection(b)
	if err != nil {
		return nil
	}
	var out []*sfnt.Font
	for i := range c.NumFonts() {
		if f, err := c.Font(i); err == nil {
			out = append(out, f)
		}
	}
	return out
}

func firstName(f *sfnt.Font, buf *sfnt.Buffer, ids ...sfnt.NameID) string {
	for _, id := range ids {
		if n, err := f.Name(buf, id); err == nil && n != "" {
			return n
		}
	}
	return ""
}

// styleIndex maps a subfamily name to regular (0), bold (1), italic (2) or bold italic
// (3). Other weights — Light, Medium, ExtraBold — are -1: they are not what a terminal
// draws.
func styleIndex(sub string) int {
	switch squash(sub) {
	case "regular", "roman", "book", "normal":
		return 0
	case "bold":
		return 1
	case "italic", "oblique":
		return 2
	case "bolditalic", "boldoblique":
		return 3
	}
	return -1
}

// squash lowercases and drops spaces, hyphens and underscores, so "JetBrainsMono Nerd
// Font" matches JetBrainsMonoNerdFont-Regular.ttf.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '_':
			return -1
		}
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}
