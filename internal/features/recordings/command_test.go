package recordings

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/waarispierre/recordo/internal/cli"
	"github.com/waarispierre/recordo/internal/domain/session"
)

// sandboxHome points HOME (and so the config and recordings folders) at a temp dir.
func sandboxHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

// recording makes a fake session folder with the given files.
func recording(t *testing.T, home, name string, files ...string) string {
	t.Helper()
	dir := filepath.Join(home, "Movies", "Recordo", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPruneNeverTouchesAnUnrenderedRecording(t *testing.T) {
	home := sandboxHome(t)
	rendered := recording(t, home, "2026-01-01_10-00-00", "capture.mp4", "frames.json", "export.mp4")
	rawOnly := recording(t, home, "2026-01-02_10-00-00", "capture.mp4", "frames.json")
	if err := cmdPrune(false, 0, false, true); err != nil {
		t.Fatal(err)
	}
	if cli.Exists(filepath.Join(rendered, "capture.mp4")) || !cli.Exists(filepath.Join(rendered, "export.mp4")) {
		t.Error("rendered recording should lose its raw capture but keep the export")
	}
	if !cli.Exists(filepath.Join(rawOnly, "capture.mp4")) {
		t.Error("an unrendered recording is the only copy and must be left alone")
	}
}

func TestPruneAllRemovesWholeRecordings(t *testing.T) {
	home := sandboxHome(t)
	dir := recording(t, home, "2026-01-01_10-00-00", "capture.mp4", "export.mp4")
	if err := cmdPrune(false, 0, true, true); err != nil {
		t.Fatal(err)
	}
	if cli.Exists(dir) {
		t.Fatal("--all should remove the folder")
	}
}

func TestDeleteByNumberNameAndPath(t *testing.T) {
	home := sandboxHome(t)
	old := recording(t, home, "2024-01-01_10-00-00", "capture.mp4")
	mid := recording(t, home, "2024-01-02_10-00-00_demo", "capture.mp4", "export.mp4")
	newest := recording(t, home, "2024-01-03_10-00-00", "capture.mp4")
	var trashed []string
	saved := trash
	trash = func(s *session.Session) error { trashed = append(trashed, s.Dir); return nil }
	t.Cleanup(func() { trash = saved })

	// 1 is the newest, as `recordo list` numbers them; the same recording twice is
	// deleted once.
	if err := cmdDelete([]string{"1", "2024-01-02_10-00-00_demo", newest}, true, nil); err != nil {
		t.Fatal(err)
	}
	if len(trashed) != 2 || trashed[0] != newest || trashed[1] != mid {
		t.Errorf("trashed %v", trashed)
	}

	// Without --yes, anything but y cancels.
	trashed = nil
	if err := cmdDelete([]string{old}, false, bufio.NewReader(strings.NewReader("n\n"))); err != nil {
		t.Fatal(err)
	}
	if len(trashed) != 0 {
		t.Error("a cancelled delete deleted something")
	}

	// Nothing outside the recordings folder, and nothing at all if one argument is bad.
	for _, args := range [][]string{{"9"}, {"nope"}, {home}, {"1", "nope"}} {
		if err := cmdDelete(args, true, nil); err == nil {
			t.Errorf("%v should fail", args)
		}
	}
	if len(trashed) != 0 {
		t.Errorf("a failed delete trashed %v", trashed)
	}
}
