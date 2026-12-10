// Package rexblock records a Rex terminal block (a pane) as text and renders it like any
// other recording.
//
// Recording reads the block's screen through the rex CLI as it changes and keeps every
// snapshot in terminal.jsonl. Converting draws those snapshots into capture.mp4 with
// synthetic frames.json, telemetry.json and meta.json, so the render — camera, chrome,
// background — is the same code a screen recording goes through. Because the text is
// redrawn, it is sharp at any zoom, and the pane need not be on screen while recording.
package rexblock

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/waarispierre/recordo/internal/domain/session"
	"github.com/waarispierre/recordo/internal/platform/clock"
	"github.com/waarispierre/recordo/internal/platform/rex"
)

// ErrSelf is returned for the block recordo itself runs in: recording it would record
// recordo's own progress output rather than the terminal session around it.
var ErrSelf = errors.New("that is the pane recordo is running in — run recordo from another pane " +
	"and point it at this one")

// RecordOptions are the caller's hooks into a recording.
type RecordOptions struct {
	// IntervalMs is how often the screen is polled for changes.
	IntervalMs int
	// ZoomBlock zooms the block to fill its tab while recording, so its size cannot
	// change halfway through, and restores the layout afterwards.
	ZoomBlock bool
	// OnStart is called once snapshots are flowing.
	OnStart func(b rex.Block, title string)
	// Stop blocks until the recording should end. ended closes if the block goes away
	// first.
	Stop func(ended <-chan struct{})
	// Warn reports something that degraded the recording without failing it.
	Warn func(string)
}

// Resolve finds a recordable block by ID, ID suffix or label.
func Resolve(ctx context.Context, c *rex.Client, target string) (rex.Block, error) {
	b, err := c.Inspect(ctx, target)
	if err != nil {
		return b, err
	}
	if !b.IsTerminal() {
		return b, fmt.Errorf("block %s is a %s, not a terminal", b.Short(), b.Creator)
	}
	if b.ID == rex.Self() {
		return b, ErrSelf
	}
	return b, nil
}

// Candidates are the terminal blocks in this session that could be recorded: every
// terminal but recordo's own.
func Candidates(ctx context.Context, c *rex.Client) ([]rex.Block, error) {
	all, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	self := rex.Self()
	var out []rex.Block
	for _, b := range all {
		if b.IsTerminal() && b.ID != self && b.Placement != "detached" {
			out = append(out, b)
		}
	}
	return out, nil
}

// Record records b into s until opts.Stop returns, writing terminal.jsonl. It returns
// how many snapshots were captured.
func Record(ctx context.Context, s *session.Session, c *rex.Client, b rex.Block, opts RecordOptions) (int, error) {
	if b.ID == rex.Self() {
		return 0, ErrSelf
	}
	warn := opts.Warn
	if warn == nil {
		warn = func(string) {}
	}
	title := c.Title(ctx, b)

	if opts.ZoomBlock {
		restore, err := zoom(ctx, c, b)
		if err != nil {
			warn("could not zoom the pane, recording it at its current size: " + err.Error())
		} else {
			// A cancelled ctx must not stop the layout coming back.
			defer func() {
				if err := restore(context.WithoutCancel(ctx)); err != nil {
					warn("could not restore the pane layout: " + err.Error())
				}
			}()
		}
	}

	h := Header{BlockID: b.ID, Label: b.Label, Title: title}
	look, err := rex.AppLook()
	if err != nil {
		warn("could not read Rex's theme and font, so the colours and font may differ: " + err.Error())
	}
	h.Look = look
	// Read after any zoom, so the cell size is the one being recorded.
	if size, err := c.Size(ctx, b); err == nil && size.Client != nil {
		h.CellW, h.CellH = size.CellW, size.CellH
	}
	lw, err := createLog(s.Terminal(), h)
	if err != nil {
		return 0, err
	}

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	first := make(chan struct{})
	ended := make(chan struct{})
	var (
		streamErr error
		writeErr  error
		count     int
	)
	go func() {
		defer close(ended)
		streamErr = c.Stream(streamCtx, b, opts.IntervalMs, func(snap rex.Snapshot) error {
			if err := lw.frame(Frame{TNs: clock.NowNanos(), Cols: snap.Cols, Rows: snap.Rows, VT: snap.VT, Title: snap.Title, Status: snap.Status}); err != nil {
				writeErr = err
				return err
			}
			count++
			if count == 1 {
				close(first)
			}
			return nil
		})
	}()

	// Recording has begun once the first snapshot is in: until then there is nothing to
	// show, and a block that cannot be read fails here rather than after the take.
	select {
	case <-first:
	case <-ended:
		_ = lw.close(clock.NowNanos())
		if streamErr != nil {
			return 0, streamErr
		}
		return 0, errors.New("the terminal stream ended before anything was recorded")
	case <-time.After(10 * time.Second):
		cancel()
		<-ended
		_ = lw.close(clock.NowNanos())
		return 0, errors.New("rex sent nothing for 10 seconds — is the server running?")
	}

	if opts.OnStart != nil {
		opts.OnStart(b, title)
	}
	opts.Stop(ended)
	endNs := clock.NowNanos()
	cancel()
	<-ended

	if err := lw.close(endNs); err != nil {
		return count, err
	}
	if writeErr != nil {
		return count, writeErr
	}
	if streamErr != nil {
		// The block closed or rex went away mid-take: everything up to then is kept.
		warn("recording ended early: " + streamErr.Error())
	}
	return count, nil
}

// zoom zooms b to fill its tab and returns how to put the layout back the way it was —
// including a different block that was zoomed before.
func zoom(ctx context.Context, c *rex.Client, b rex.Block) (func(context.Context) error, error) {
	before, err := c.ZoomedBlock(ctx, b)
	if err != nil {
		return nil, err
	}
	if before == b.ID {
		return func(context.Context) error { return nil }, nil
	}
	if err := c.Zoom(ctx, b.ID, true); err != nil {
		return nil, err
	}
	// The app resizes the terminal after the zoom; give it a moment so the take does not
	// open on the old size reflowing into the new one.
	time.Sleep(250 * time.Millisecond)
	return func(ctx context.Context) error {
		if before != "" {
			return c.Zoom(ctx, before, true)
		}
		return c.Zoom(ctx, b.ID, false)
	}, nil
}
