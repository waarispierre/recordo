// Package rex drives the Rex terminal multiplexer through its `rex` command.
//
// Only the documented CLI is used, never the server's socket: Rex is in preview and its
// wire protocols are not published. Snapshots stream from one long-lived `rex do` Lua
// script (stream.lua), which keeps the cost of a frame well under a millisecond instead
// of a process launch per frame.
package rex

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

//go:embed stream.lua
var streamScript string

// TerminalCreator is the creator name of Rex's terminal blocks.
const TerminalCreator = "com.superlogical.terminal"

// Block is a Rex block (a pane).
type Block struct {
	ID        string `json:"block_id"`
	Label     string `json:"label"`
	Creator   string `json:"creator_name"`
	WindowID  string `json:"window_id"`
	Placement string `json:"placement"`
	SessionID string `json:"-"`
}

// IsTerminal reports whether the block is a terminal, the only kind that can be recorded.
func (b Block) IsTerminal() bool { return b.Creator == TerminalCreator }

// Short is the block ID's last eight characters, the form Rex itself accepts as a suffix.
func (b Block) Short() string {
	if len(b.ID) <= 8 {
		return b.ID
	}
	return b.ID[len(b.ID)-8:]
}

// Self is the block this process runs in, or "" outside Rex.
func Self() string { return os.Getenv("REX_BLOCK") }

// Client runs the rex command.
type Client struct {
	bin string
}

// Find locates the rex command on PATH.
func Find() (*Client, error) {
	bin, err := exec.LookPath("rex")
	if err != nil {
		return nil, errors.New("rex not found on PATH — recording a terminal needs Rex " +
			"(https://www.superlogical.com/rex)")
	}
	return &Client{bin: bin}, nil
}

// run executes rex and returns its stdout, folding stderr into the error.
func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stderr.String()), "Error: "))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("rex %s: %s", args[0], msg)
	}
	return out, nil
}

// Inspect resolves a block by full ID, ID suffix or label. A suffix or label is looked up
// in the session holding this process's own block; a full ID can be in any session.
func (c *Client) Inspect(ctx context.Context, target string) (Block, error) {
	args := []string{"block", "inspect", target, "--json"}
	if strings.HasPrefix(target, "block:") {
		// A full block ID also names the session that holds it.
		args = append(args, "-s", target)
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return Block{}, err
	}
	var v struct {
		SessionID string `json:"session_id"`
		Block     Block  `json:"block"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return Block{}, fmt.Errorf("rex block inspect: %w", err)
	}
	v.Block.SessionID = v.SessionID
	return v.Block, nil
}

// List is every block in the session holding this process's own block.
func (c *Client) List(ctx context.Context) ([]Block, error) {
	out, err := c.run(ctx, "block", "ls", "--json")
	if err != nil {
		return nil, err
	}
	var v struct {
		Blocks []Block `json:"blocks"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("rex block ls: %w", err)
	}
	return v.Blocks, nil
}

// Title is the terminal's title, as its program set it. Errors yield "".
func (c *Client) Title(ctx context.Context, b Block) string {
	out, err := c.run(ctx, "block", "call", "-s", b.ID, "-b", b.ID, "title")
	if err != nil {
		return ""
	}
	var v struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(out, &v)
	return v.Title
}

// ZoomedBlock is the block zoomed to fill b's window, or "" when none is.
func (c *Client) ZoomedBlock(ctx context.Context, b Block) (string, error) {
	out, err := c.run(ctx, "session", "inspect", b.ID, "--json")
	if err != nil {
		return "", err
	}
	var v struct {
		Windows []struct {
			WindowID      string `json:"window_id"`
			ZoomedBlockID string `json:"zoomed_block_id"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", fmt.Errorf("rex session inspect: %w", err)
	}
	for _, w := range v.Windows {
		if w.WindowID == b.WindowID {
			return w.ZoomedBlockID, nil
		}
	}
	return "", nil
}

// Zoom zooms a block to fill its window, or undoes that.
func (c *Client) Zoom(ctx context.Context, blockID string, on bool) error {
	flag := "--off"
	if on {
		flag = "--on"
	}
	_, err := c.run(ctx, "zoom", "-s", blockID, blockID, flag)
	return err
}

// Snapshot is one change to a terminal's live screen.
type Snapshot struct {
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	VT   string `json:"vt"`
	// Title is the terminal's title when it changed since the last snapshot, else nil.
	Title *string `json:"title,omitempty"`
	// Status is the program status when it changed since the last snapshot, else nil.
	Status *ProgramStatus `json:"status,omitempty"`
}

// ProgramStatus is what a program in a terminal reports about itself, such as Claude
// Code saying it is working. Rex shows it as the pane header's icon. Both are "" when no
// program has reported one.
type ProgramStatus struct {
	App   string `json:"app"`
	State string `json:"state"`
}

// Stream sends b's screen to onSnapshot each time it changes, polling every interval
// milliseconds, until ctx is cancelled (a nil error) or the block goes away. onSnapshot
// runs on the calling goroutine and should be quick: the next snapshot waits for it.
func (c *Client) Stream(ctx context.Context, b Block, intervalMs int, onSnapshot func(Snapshot) error) error {
	cmd := exec.CommandContext(ctx, c.bin, "do", "-s", b.ID, "-",
		"block="+b.ID, "ms="+strconv.Itoa(max(intervalMs, 1)))
	cmd.Stdin = strings.NewReader(streamScript)
	// Its own process group, so the Ctrl-C that stops a recording reaches recordo only
	// and the stream is ended by cancelling ctx, not torn down by the terminal.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start rex: %w", err)
	}

	// A full-screen snapshot is a few kB, but a wide terminal full of colour can run far
	// larger, so read whole lines rather than through a fixed-size Scanner buffer.
	r := bufio.NewReaderSize(stdout, 256<<10)
	var readErr error
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var s Snapshot
			if jerr := json.Unmarshal(line, &s); jerr != nil {
				readErr = fmt.Errorf("rex stream: unexpected output %.80q", line)
				break
			}
			if cerr := onSnapshot(s); cerr != nil {
				readErr = cerr
				break
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}
	if readErr != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return nil
	case readErr != nil:
		return readErr
	case waitErr != nil:
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stderr.String()), "Error: "))
		if msg == "" {
			msg = waitErr.Error()
		}
		return fmt.Errorf("terminal stream ended: %s", msg)
	}
	return errors.New("terminal stream ended")
}
