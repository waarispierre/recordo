// Package recordings is the recordings slice: list past recordings and prune them.
package recordings

import (
	"bufio"
	"fmt"
	"github.com/waarispierre/recordo/internal/cli"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/waarispierre/recordo/internal/domain/session"
)

// listed is what `recordo list` shows, newest first: recordings that still have a
// capture. Its numbering, from 1, is what `recordo delete` accepts.
func listed() ([]*session.Session, error) {
	all, err := session.All()
	if err != nil {
		return nil, err
	}
	var shown []*session.Session
	for _, s := range session.NewestFirst(all) {
		if cli.Exists(s.Capture()) {
			shown = append(shown, s)
		}
	}
	return shown, nil
}

func cmdList() error {
	shown, err := listed()
	if err != nil {
		return err
	}
	root, err := session.RecordingsDir()
	if err != nil {
		return err
	}
	if len(shown) == 0 {
		cli.Say("no recordings yet — run %s", cli.Cyan.Render("recordo"))
		return nil
	}
	fmt.Println()
	cli.Say("%s", cli.Dim.Render(root))
	now := time.Now()
	width := 0
	for _, s := range shown {
		width = max(width, len([]rune(s.DisplayName(now))))
	}
	digits := len(strconv.Itoa(len(shown)))
	for i, s := range shown {
		state := cli.Yellow.Render("raw only")
		if s.HasExport() {
			state = cli.Green.Render("rendered")
		}
		name := s.DisplayName(now)
		pad := strings.Repeat(" ", width-len([]rune(name)))
		// The number is what `recordo delete` takes; the folder name is what
		// `recordo render <path>` and friends take.
		cli.Say("%s  %s%s  %s  %s", cli.Dim.Render(fmt.Sprintf("%*d", digits, i+1)),
			cli.Cyan.Render(name), pad, state, cli.Dim.Render(filepath.Base(s.Dir)))
	}
	fmt.Println()
	return nil
}

// trash moves a recording to the Trash; tests replace it.
var trash = (*session.Session).Trash

func deleteCommand() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete <recording>...",
		Aliases: []string{"rm"},
		Short:   "Move recordings to the Trash",
		Long: "Move recordings to the Trash, rendered video and all. A recording is its number " +
			"in `recordo list`, its folder name, or the path to its folder. The Trash keeps " +
			"them until you empty it.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdDelete(args, yes, bufio.NewReader(os.Stdin))
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func cmdDelete(args []string, yes bool, in *bufio.Reader) error {
	targets, err := resolve(args)
	if err != nil {
		return err
	}
	now := time.Now()
	var bytes uint64
	fmt.Println()
	for _, s := range targets {
		bytes += s.Bytes()
		cli.Say("%s  %s", cli.Cyan.Render(s.DisplayName(now)), cli.Dim.Render(filepath.Base(s.Dir)))
	}
	fmt.Println()
	cli.Say("%d recording(s), %.1f MB, to the Trash", len(targets), float64(bytes)/1_048_576)
	fmt.Println()
	if !yes {
		fmt.Print("  " + cli.Bold.Render("delete? [y/N]:") + " ")
		line, _ := in.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			cli.Say("cancelled")
			return nil
		}
	}
	for _, s := range targets {
		if err := trash(s); err != nil {
			return err
		}
		cli.Say("%s %s", cli.Tick, s.DisplayName(now))
	}
	return nil
}

// resolve turns delete's arguments into recordings: a number from `recordo list`, a
// folder name in the recordings folder, or a path to a recording folder. Anything that
// is not a recording fails the whole command before anything is deleted.
func resolve(args []string) ([]*session.Session, error) {
	shown, err := listed()
	if err != nil {
		return nil, err
	}
	root, err := session.RecordingsDir()
	if err != nil {
		return nil, err
	}
	var out []*session.Session
	seen := map[string]bool{}
	for _, a := range args {
		var dir string
		if n, err := strconv.Atoi(a); err == nil {
			if n < 1 || n > len(shown) {
				return nil, fmt.Errorf("no recording %d — `recordo list` shows %d", n, len(shown))
			}
			dir = shown[n-1].Dir
		} else {
			dir = a
			if !strings.ContainsRune(a, os.PathSeparator) {
				dir = filepath.Join(root, a)
			}
			if dir, err = filepath.Abs(dir); err != nil {
				return nil, err
			}
			// Only folders that are recordings: this moves whole directories.
			if filepath.Dir(dir) != root {
				return nil, fmt.Errorf("%s is not in %s", a, root)
			}
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				return nil, fmt.Errorf("no recording %q", a)
			}
		}
		if !seen[dir] {
			seen[dir] = true
			out = append(out, &session.Session{Dir: dir})
		}
	}
	return out, nil
}

func pruneCommand() *cobra.Command {
	var olderThan uint
	var all, yes bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Delete raw captures, keeping the rendered videos",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmdPrune(cmd.Flags().Changed("older-than"), int64(olderThan), all, yes)
		},
	}
	cmd.Flags().UintVar(&olderThan, "older-than", 0, "only recordings at least this many days old")
	cmd.Flags().BoolVar(&all, "all", false, "delete the rendered videos too — removes the recordings entirely")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func cmdPrune(byAge bool, olderThan int64, all, yes bool) error {
	sessions, err := session.All()
	if err != nil {
		return err
	}
	var targets []*session.Session
	var freed uint64
	for _, s := range sessions {
		if byAge {
			age, ok := s.AgeDays()
			if !ok || age < olderThan {
				continue
			}
		}
		// Without --all, only touch recordings that have already been rendered, so
		// pruning can never destroy the only copy of something.
		if !all && !(s.HasExport() && s.RawBytes() > 0) {
			continue
		}
		targets = append(targets, s)
		if all {
			freed += s.Bytes()
		} else {
			freed += s.RawBytes()
		}
	}
	if len(targets) == 0 {
		cli.Say("nothing to prune")
		return nil
	}

	fmt.Println()
	for _, s := range targets {
		action := cli.Yellow.Render("drop raw capture")
		if all {
			action = cli.Red.Render("delete entirely")
		}
		cli.Say("%s  %s", cli.Cyan.Render(s.DisplayName(time.Now())), action)
	}
	fmt.Println()
	cli.Say("%d recording(s), %.1f MB", len(targets), float64(freed)/1_048_576)
	fmt.Println()
	if all {
		cli.Say("%s this removes the rendered videos too", cli.Red.Render("!"))
		fmt.Println()
	}
	if !yes {
		fmt.Print("  " + cli.Bold.Render("proceed? [y/N]:") + " ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			cli.Say("cancelled")
			return nil
		}
	}
	for _, s := range targets {
		if all {
			if err := os.RemoveAll(s.Dir); err != nil {
				return fmt.Errorf("remove %s: %w", s.Dir, err)
			}
		} else if err := s.DropRaw(); err != nil {
			return err
		}
	}
	cli.Say("%s freed %.1f MB", cli.Tick, float64(freed)/1_048_576)
	return nil
}

// Commands are `recordo list` and `recordo prune`.
func Commands() []*cobra.Command {
	return []*cobra.Command{
		{
			Use: "list", Short: "List past recordings", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error { return cmdList() },
		},
		pruneCommand(),
		deleteCommand(),
	}
}
