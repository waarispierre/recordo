package rexblock

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/waarispierre/recordo/internal/platform/rex"
)

// terminal.jsonl is the raw record of a terminal recording: one JSON object per line.
//
//	{"block_id": …, "label": …, "title": …}              header, first line
//	{"t_ns": …, "cols": 80, "rows": 24, "vt": "…"}        each change to the screen
//	{"t_ns": …, "end": true}                              when recording stopped
//
// Times are mach nanoseconds, the timebase every other sidecar uses. Keeping the text
// rather than only the converted video means a recording can be converted again with
// another font or size without recording it again.

// Header describes the recorded block, and how Rex drew it, so a conversion — now or
// later — matches what was on screen.
type Header struct {
	BlockID string `json:"block_id"`
	Label   string `json:"label,omitempty"`
	Title   string `json:"title,omitempty"`
	// Look is the Rex app's theme colours and font; empty where they could not be read.
	Look rex.Look `json:"look,omitzero"`
	// CellW and CellH are one cell's size in points as the Rex app drew it, 0 when no
	// app was showing the pane.
	CellW float64 `json:"cell_w,omitempty"`
	CellH float64 `json:"cell_h,omitempty"`
}

// Frame is one snapshot of the screen.
type Frame struct {
	TNs  uint64 `json:"t_ns"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	VT   string `json:"vt"`
	// Title is the terminal's new title when it changed at this frame, else nil.
	Title *string `json:"title,omitempty"`
	// Status is the program status when it changed at this frame, else nil.
	Status *rex.ProgramStatus `json:"status,omitempty"`
}

type endLine struct {
	TNs uint64 `json:"t_ns"`
	End bool   `json:"end"`
}

// Log is a parsed terminal.jsonl.
type Log struct {
	Header Header
	Frames []Frame
	// EndNs is when recording stopped; the last frame holds until then.
	EndNs uint64
}

// logWriter appends to terminal.jsonl as the recording runs, so a crash loses at most the
// snapshot being written.
type logWriter struct {
	f   *os.File
	w   *bufio.Writer
	enc *json.Encoder
}

func createLog(path string, h Header) (*logWriter, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", path, err)
	}
	w := bufio.NewWriter(f)
	lw := &logWriter{f: f, w: w, enc: json.NewEncoder(w)}
	lw.enc.SetEscapeHTML(false)
	if err := lw.enc.Encode(h); err != nil {
		_ = f.Close()
		return nil, err
	}
	return lw, nil
}

func (l *logWriter) frame(f Frame) error { return l.enc.Encode(f) }

func (l *logWriter) close(endNs uint64) error {
	err := l.enc.Encode(endLine{TNs: endNs, End: true})
	if ferr := l.w.Flush(); err == nil {
		err = ferr
	}
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	return err
}

// ReadLog parses terminal.jsonl. A log cut short by a crash has no end line; it then
// ends at its last frame.
func ReadLog(path string) (*Log, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	return parseLog(f)
}

func parseLog(r io.Reader) (*Log, error) {
	dec := json.NewDecoder(bufio.NewReader(r))
	l := &Log{}
	if err := dec.Decode(&l.Header); err != nil {
		return nil, fmt.Errorf("terminal log header: %w", err)
	}
	for {
		var line struct {
			Frame
			End bool `json:"end"`
		}
		err := dec.Decode(&line)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// A torn final line from a crash: keep what came before it.
			if errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return nil, fmt.Errorf("terminal log: %w", err)
		}
		if line.End {
			l.EndNs = line.TNs
			break
		}
		l.Frames = append(l.Frames, line.Frame)
	}
	if len(l.Frames) == 0 {
		return nil, errors.New("the terminal log holds no snapshots — nothing was recorded")
	}
	if last := l.Frames[len(l.Frames)-1].TNs; l.EndNs < last {
		l.EndNs = last
	}
	return l, nil
}
