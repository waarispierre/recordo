package rex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CellSize is a terminal's grid and the size of one cell in points, as the Rex app
// showing it reports them.
type CellSize struct {
	Cols   int     `json:"columns"`
	Rows   int     `json:"rows"`
	CellW  float64 `json:"cell_width_px"`
	CellH  float64 `json:"cell_height_px"`
	Client *string `json:"owner"`
}

// Size is b's grid and cell size. A block no app is showing reports a placeholder cell
// size; Client is nil then.
func (c *Client) Size(ctx context.Context, b Block) (CellSize, error) {
	out, err := c.run(ctx, "block", "call", "-s", b.ID, "-b", b.ID, "size")
	if err != nil {
		return CellSize{}, err
	}
	var s CellSize
	if err := json.Unmarshal(out, &s); err != nil {
		return CellSize{}, fmt.Errorf("rex size: %w", err)
	}
	return s, nil
}

// Look is how the Rex app draws terminals: its theme's default colours (as #rrggbb)
// and its terminal font.
type Look struct {
	ThemeID    string `json:"theme_id,omitempty"`
	Background string `json:"background,omitempty"`
	Foreground string `json:"foreground,omitempty"`
	Cursor     string `json:"cursor,omitempty"`
	CursorText string `json:"cursor_text,omitempty"`
	FontName   string `json:"font_name,omitempty"`
	// UIText is the app's own text colour, such as a pane header's title.
	UIText string `json:"ui_text,omitempty"`
}

const appDefaults = "com.superlogical.rex"

// AppLook reads the theme and font the Rex app on this Mac uses, from its preferences
// and the theme list inside the app bundle. Neither is part of Rex's API, so this is
// best effort: whatever it cannot find is left empty, and the error says what failed.
func AppLook() (Look, error) {
	var l Look
	l.FontName = readDefault(appDefaults, "Workspace.terminalFontName")

	appearance := readDefault(appDefaults, "Workspace.appearance")
	if appearance != "dark" && appearance != "light" {
		// "system", or unset: follow macOS.
		appearance = "light"
		if strings.EqualFold(readDefault("-g", "AppleInterfaceStyle"), "dark") {
			appearance = "dark"
		}
	}
	l.ThemeID = readDefault(appDefaults, "Workspace."+appearance+"ThemeID")
	if l.ThemeID == "" {
		return l, errors.New("the Rex app has no theme set")
	}

	path, err := themesFile()
	if err != nil {
		return l, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return l, err
	}
	var themes []struct {
		ID     string `json:"id"`
		Source struct {
			Background string `json:"background"`
			Foreground string `json:"foreground"`
			Cursor     string `json:"cursor"`
			CursorText string `json:"cursorText"`
		} `json:"source"`
		CSS map[string]string `json:"cssVariables"`
	}
	if err := json.Unmarshal(b, &themes); err != nil {
		return l, fmt.Errorf("read Rex themes: %w", err)
	}
	for _, t := range themes {
		if t.ID == l.ThemeID {
			l.Background, l.Foreground = t.Source.Background, t.Source.Foreground
			l.Cursor, l.CursorText = t.Source.Cursor, t.Source.CursorText
			l.UIText = cssHex(t.CSS["--super-text"])
			return l, nil
		}
	}
	return l, fmt.Errorf("Rex theme %q not found in the app", l.ThemeID)
}

// themesFile is the theme list in the Rex app bundle.
func themesFile() (string, error) {
	home, _ := os.UserHomeDir()
	for _, app := range []string{"/Applications/Rex.app", filepath.Join(home, "Applications", "Rex.app")} {
		p := filepath.Join(app, "Contents", "Resources", "SuperUI_SuperDesignTokens.bundle",
			"Contents", "Resources", "themes.json")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("Rex.app not found in /Applications")
}

// readDefault reads one preference with /usr/bin/defaults, "" when unset.
func readDefault(domain, key string) string {
	out, err := exec.Command("/usr/bin/defaults", "read", domain, key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// cssHex turns a theme's "47 129 247" channel triple into "#2f81f7"; "" if it is not one.
func cssHex(v string) string {
	var r, g, b int
	if n, err := fmt.Sscanf(v, "%d %d %d", &r, &g, &b); err != nil || n != 3 {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", r&0xff, g&0xff, b&0xff)
}
