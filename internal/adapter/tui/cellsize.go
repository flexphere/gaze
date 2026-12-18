//go:build !windows

package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

const (
	defaultCellWidth  = 8.0
	defaultCellHeight = 16.0

	// cellSizeQueryTimeout bounds how long ProbeCellSize waits for the terminal to reply.
	cellSizeQueryTimeout = 500 * time.Millisecond
)

var (
	// cellSizeQuery asks for the cell size in pixels (CSI 16 t), then for the
	// primary device attributes (CSI c). Nearly every terminal answers the
	// latter, so its reply tells that the terminal has answered everything it
	// is going to answer, without waiting for the timeout.
	cellSizeQuery = []byte("\x1b[16t\x1b[c")

	errCellSizeQueryTimeout = errors.New("terminal did not reply in time")
	errNoCellSizeReply      = errors.New("terminal did not report its cell size")
)

// probedCellWidth and probedCellHeight hold the cell size the terminal
// reported to ProbeCellSize; zero when it has not reported one.
var probedCellWidth, probedCellHeight float64

// QueryCellSize returns the terminal cell pixel dimensions using TIOCGWINSZ.
// When TIOCGWINSZ reports no pixel dimensions, it returns the size
// ProbeCellSize obtained from the terminal, or falls back to 8x16.
func QueryCellSize() (cellWidth, cellHeight float64) {
	if w, h, ok := cellSizeFromWinsize(); ok {
		return w, h
	}

	if probedCellWidth > 0 && probedCellHeight > 0 {
		return probedCellWidth, probedCellHeight
	}

	return defaultCellWidth, defaultCellHeight
}

// ProbeCellSize asks the terminal for its cell size with CSI 16 t when
// TIOCGWINSZ reports no pixel dimensions, and keeps the answer for
// QueryCellSize. Some terminals and multiplexers leave ws_xpixel and
// ws_ypixel at zero while still answering CSI 16 t.
//
// It reads the reply from the terminal, so call it before the TUI starts
// reading input. When the terminal does not answer, QueryCellSize keeps
// falling back to 8x16.
func ProbeCellSize() {
	probeCellSize(hasDeviceAttributesReply)
}

// ProbeCellSizeAwaitingReply is ProbeCellSize for terminals where the device
// attributes reply comes before the cell size reply. In Paseo the daemon
// that owns the pty answers CSI c at once, while CSI 16 t is answered by the
// xterm.js in the app window after a round trip; ProbeCellSize would stop at
// the first reply and fall back to 8x16, which distorts the aspect ratio.
// This waits for both replies, up to the same timeout.
func ProbeCellSizeAwaitingReply() {
	probeCellSize(hasCellSizeAndDeviceAttributesReplies)
}

func hasCellSizeAndDeviceAttributesReplies(reply []byte) bool {
	return hasCellSizeReply(reply) && hasDeviceAttributesReply(reply)
}

func probeCellSize(done func(reply []byte) bool) {
	if _, _, ok := cellSizeFromWinsize(); ok {
		return
	}

	if w, h, err := queryCellSizeFromTerminal(done); err == nil {
		probedCellWidth, probedCellHeight = w, h
	}
}

// QueryTerminalSize returns the terminal size in columns and rows using TIOCGWINSZ.
// Returns (0, 0) if the terminal size cannot be determined.
func QueryTerminalSize() (cols, rows int) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0
	}
	if ws.Col == 0 || ws.Row == 0 {
		return 0, 0
	}
	return int(ws.Col), int(ws.Row)
}

func cellSizeFromWinsize() (cellWidth, cellHeight float64, ok bool) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, false
	}

	if ws.Xpixel == 0 || ws.Ypixel == 0 || ws.Col == 0 || ws.Row == 0 {
		return 0, 0, false
	}

	return float64(ws.Xpixel) / float64(ws.Col), float64(ws.Ypixel) / float64(ws.Row), true
}

func queryCellSizeFromTerminal(done func(reply []byte) bool) (cellWidth, cellHeight float64, err error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return 0, 0, fmt.Errorf("opening terminal: %w", err)
	}
	defer func() {
		if closeErr := tty.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("closing terminal: %w", closeErr)
		}
	}()

	state, err := term.MakeRaw(tty.Fd())
	if err != nil {
		return 0, 0, fmt.Errorf("making terminal raw: %w", err)
	}
	defer func() {
		if restoreErr := term.Restore(tty.Fd(), state); restoreErr != nil && err == nil {
			err = fmt.Errorf("restoring terminal: %w", restoreErr)
		}
	}()

	if _, err := tty.Write(cellSizeQuery); err != nil {
		return 0, 0, fmt.Errorf("writing cell size query: %w", err)
	}

	reply, err := readQueryReply(int(tty.Fd()), cellSizeQueryTimeout, done)
	if err != nil && !errors.Is(err, errCellSizeQueryTimeout) {
		return 0, 0, err
	}

	w, h, ok := parseCellSizeReply(reply)
	if !ok {
		return 0, 0, errNoCellSizeReply
	}
	return w, h, nil
}

// readQueryReply reads from fd until done reports the reply complete or
// timeout passes.
func readQueryReply(fd int, timeout time.Duration, done func(reply []byte) bool) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	var reply []byte
	chunk := make([]byte, 64)

	for !done(reply) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return reply, errCellSizeQueryTimeout
		}

		// select(2) rather than poll(2): poll on macOS does not support terminals.
		var readable unix.FdSet
		readable.Set(fd)
		tv := unix.NsecToTimeval(remaining.Nanoseconds())
		n, err := unix.Select(fd+1, &readable, nil, nil, &tv)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return reply, fmt.Errorf("waiting for terminal reply: %w", err)
		}
		if n == 0 {
			return reply, errCellSizeQueryTimeout
		}

		read, err := unix.Read(fd, chunk)
		if err != nil {
			return reply, fmt.Errorf("reading terminal reply: %w", err)
		}
		reply = append(reply, chunk[:read]...)
	}

	return reply, nil
}

// hasDeviceAttributesReply reports whether reply holds a complete primary
// device attributes reply (CSI ? ... c).
func hasDeviceAttributesReply(reply []byte) bool {
	start := bytes.Index(reply, []byte("\x1b[?"))
	return start >= 0 && bytes.IndexByte(reply[start:], 'c') >= 0
}

// hasCellSizeReply reports whether reply holds a complete CSI 16 t reply.
func hasCellSizeReply(reply []byte) bool {
	_, _, ok := parseCellSizeReply(reply)
	return ok
}

// parseCellSizeReply extracts the cell size from a CSI 16 t reply
// (CSI 6 ; height ; width t) found in reply.
func parseCellSizeReply(reply []byte) (cellWidth, cellHeight float64, ok bool) {
	const prefix = "\x1b[6;"
	start := bytes.Index(reply, []byte(prefix))
	if start < 0 {
		return 0, 0, false
	}

	body := reply[start+len(prefix):]
	end := bytes.IndexByte(body, 't')
	if end < 0 {
		return 0, 0, false
	}

	fields := strings.Split(string(body[:end]), ";")
	if len(fields) != 2 {
		return 0, 0, false
	}

	height, err := strconv.Atoi(fields[0])
	if err != nil || height <= 0 {
		return 0, 0, false
	}
	width, err := strconv.Atoi(fields[1])
	if err != nil || width <= 0 {
		return 0, 0, false
	}

	return float64(width), float64(height), true
}
