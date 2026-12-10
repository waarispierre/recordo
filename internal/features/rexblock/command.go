package rexblock

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/waarispierre/recordo/internal/cli"
	"github.com/waarispierre/recordo/internal/domain/session"
	"github.com/waarispierre/recordo/internal/features/render"
	"github.com/waarispierre/recordo/internal/platform/rex"
)

// Command is `recordo rex [block]`.
func Command() *cobra.Command {
	conv := DefaultConvertOptions()
	var fps int
	var fillTab bool
	cmd := &cobra.Command{
		Use:   "rex [block]",
		Short: "Record a Rex terminal pane",
		Long: "Record a terminal pane (a block) in Rex, then render it with the same camera, " +
			"chrome and background as a screen recording.\n\n" +
			"The pane's text is recorded rather than its pixels, so it is redrawn sharp at any " +
			"zoom and the pane does not need to be on screen. It is drawn in the Rex app's font, " +
			"cell size and theme colours. The camera holds still; --zoom 45 makes it follow the " +
			"text cursor and zoom in while you type.\n\n" +
			"BLOCK is a block ID, the end of one, or a label, as `rex block ls` shows them. " +
			"Without it, recordo lists the terminals in this Rex session and asks. Run recordo " +
			"from a different pane than the one you record.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			conv.FPS = fps
			return run(cmd, args, conv, fillTab)
		},
	}
	f := cmd.Flags()
	f.StringVar(&conv.FontPath, "font", "", "draw text with this TTF/OTF/TTC font instead of Rex's")
	f.Float64Var(&conv.FontSize, "font-size", 0, "text size in points (default: match Rex)")
	f.IntVar(&fps, "fps", conv.FPS, "how many times a second to capture the pane")
	f.BoolVar(&fillTab, "fill-tab", false, "zoom the pane to fill its tab while recording, so its size cannot change")
	f.BoolVar(&conv.NoHeader, "no-header", false, "draw only the terminal, without Rex's pane header")
	cmd.AddCommand(listCommand(), convertCommand())
	return cmd
}

func convertCommand() *cobra.Command {
	conv := DefaultConvertOptions()
	cmd := &cobra.Command{
		Use:   "convert [recording-folder]",
		Short: "Draw a terminal recording again, then render it",
		Long: "Draw a terminal recording's text into video again — with another font or size, or " +
			"after a conversion failed — then render it. Defaults to the most recent recording.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := ""
			if len(args) == 1 {
				dir = args[0]
			} else {
				latest, err := latestTerminal()
				if err != nil {
					return err
				}
				dir = latest
			}
			s := &session.Session{Dir: dir}
			if !cli.Exists(s.Terminal()) {
				return fmt.Errorf("%s is not a terminal recording (it has no terminal.jsonl)", dir)
			}
			fmt.Println()
			cli.Say("%s %s", cli.Green.Bold(true).Render("converting"), cli.Dim.Render(s.Dir))
			return finish(cmd, s, conv, -1)
		},
	}
	f := cmd.Flags()
	f.StringVar(&conv.FontPath, "font", "", "draw text with this TTF/OTF/TTC font instead of Rex's")
	f.Float64Var(&conv.FontSize, "font-size", 0, "text size in points (default: match Rex)")
	f.BoolVar(&conv.NoHeader, "no-header", false, "draw only the terminal, without Rex's pane header")
	return cmd
}

// latestTerminal is the newest recording folder that holds a terminal log.
func latestTerminal() (string, error) {
	all, err := session.All()
	if err != nil {
		return "", err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if cli.Exists(all[i].Terminal()) {
			return all[i].Dir, nil
		}
	}
	return "", fmt.Errorf("no terminal recordings yet — run `recordo rex` to make one")
}

func listCommand() *cobra.Command {
	return &cobra.Command{
		Use: "ls", Short: "List the Rex terminal panes recordo can record", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := rex.Find()
			if err != nil {
				return err
			}
			blocks, err := Candidates(cmd.Context(), c)
			if err != nil {
				return err
			}
			if len(blocks) == 0 {
				cli.Say("no other terminal panes in this Rex session")
				return nil
			}
			for _, b := range blocks {
				cli.Say("%s  %s", cli.Cyan.Render(b.Short()), describe(cmd.Context(), c, b))
			}
			return nil
		},
	}
}

func run(cmd *cobra.Command, args []string, conv ConvertOptions, fillTab bool) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if cli.Opt.Mic || cli.Opt.Webcam {
		return fmt.Errorf("voice over and the webcam are not supported for terminal recordings yet")
	}
	if conv.FPS < 1 || conv.FPS > 60 {
		return fmt.Errorf("--fps must be between 1 and 60")
	}
	cfg, _, err := cli.LoadConfig()
	if err != nil {
		return err
	}
	c, err := rex.Find()
	if err != nil {
		return err
	}
	stdin := bufio.NewReader(os.Stdin)

	var b rex.Block
	if len(args) == 1 {
		b, err = Resolve(ctx, c, args[0])
	} else {
		b, err = choose(ctx, c, stdin)
	}
	if err != nil {
		return err
	}
	if conv.FontPath != "" {
		// Fail before recording, not after.
		if _, err := LoadFonts(conv.FontPath, ""); err != nil {
			return err
		}
	}

	s, err := session.Create()
	if err != nil {
		return err
	}
	fmt.Println()
	cli.Say("%s %s", cli.Bold.Render(""), cli.Dim.Render(cli.Version))
	if cfg.Audio.Microphone || cfg.Webcam.Enabled {
		cli.Say("%s voice over and the webcam are not recorded with a terminal yet", cli.Warn)
	}

	n, err := Record(ctx, s, c, b, RecordOptions{
		IntervalMs: 1000 / conv.FPS,
		ZoomBlock:  fillTab,
		OnStart: func(b rex.Block, title string) {
			cli.Say("%s %s", cli.Green.Bold(true).Render("recording"), cli.Dim.Render(label(b, title)))
			fmt.Println()
		},
		Stop: func(ended <-chan struct{}) { cli.WaitForStop(stdin, cli.Opt.Seconds, ended) },
		Warn: func(msg string) { cli.Say("%s %s", cli.Warn, msg) },
	})
	if err != nil {
		if n == 0 {
			// Nothing was recorded: leave no empty folder in the recordings list.
			_ = os.Remove(s.Terminal())
			_ = os.Remove(s.Dir)
		}
		return err
	}
	return finish(cmd, s, conv, n)
}

// finish converts a recorded terminal into a capture and renders it. snapshots is how
// many were just recorded, or -1 when converting an old recording.
func finish(cmd *cobra.Command, s *session.Session, conv ConvertOptions, snapshots int) error {
	start := time.Now()
	rep, err := Convert(s, conv, func(done, total int) {
		if done%30 == 0 || done == total {
			lipgloss.Printf("\r  %s %3d%%", cli.Dim.Render("drawing"), 100*done/max(total, 1))
		}
	})
	fmt.Print("\r\033[K")
	if err != nil {
		return fmt.Errorf("%w — the recording is kept; try again with `recordo rex convert %s`", err, s.Dir)
	}
	if snapshots < 0 {
		snapshots = rep.Snapshots
	}
	cli.Say("%s %d snapshots · %d×%d cells · %s · drawn in %s", cli.Dot, snapshots, rep.Cols, rep.Rows,
		rep.Font, time.Since(start).Truncate(100*time.Millisecond))
	for _, note := range rep.Notes {
		cli.Say("%s %s", cli.Warn, note)
	}
	if cli.Opt.NoRender {
		cli.Say("%s %s", cli.Cyan.Render("saved"), s.Dir)
		return nil
	}
	noWebcam := false
	return render.Present(s, s.Export(), cli.ZoomOverride(cmd), &noWebcam)
}

// choose lists the session's terminals and asks which to record. A single candidate is
// taken without asking.
func choose(ctx context.Context, c *rex.Client, in *bufio.Reader) (rex.Block, error) {
	blocks, err := Candidates(ctx, c)
	if err != nil {
		return rex.Block{}, err
	}
	switch len(blocks) {
	case 0:
		return rex.Block{}, fmt.Errorf("no other terminal panes in this Rex session — split one off " +
			"(`rex split`) and run recordo here again, or name a block in another session by its full ID")
	case 1:
		return blocks[0], nil
	}
	fmt.Println()
	cli.Say("%s", cli.Bold.Render("which pane should I record?"))
	fmt.Println()
	for i, b := range blocks {
		cli.Say("%s  %s", cli.Cyan.Render(fmt.Sprintf("%2d", i+1)), describe(ctx, c, b))
	}
	lipgloss.Printf("\n  %s ", cli.Bold.Render("choice:"))
	line, _ := in.ReadString('\n')
	choice, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || choice < 1 || choice > len(blocks) {
		return rex.Block{}, fmt.Errorf("no option %q", strings.TrimSpace(line))
	}
	return blocks[choice-1], nil
}

func describe(ctx context.Context, c *rex.Client, b rex.Block) string {
	return label(b, c.Title(ctx, b)) + " " + cli.Dim.Render(b.Short())
}

func label(b rex.Block, title string) string {
	switch {
	case title != "" && b.Label != "" && title != b.Label:
		return b.Label + " — " + title
	case title != "":
		return title
	case b.Label != "":
		return b.Label
	}
	return b.Short()
}
