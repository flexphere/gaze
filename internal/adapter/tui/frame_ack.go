package tui

import (
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	// frameAckTimeout bounds how long a frame waits for the terminal's
	// reply before the next frame is drawn anyway.
	frameAckTimeout = time.Second

	// frameFlushDelay replaces frameAckTimeout once the terminal has not
	// replied to a frame (e.g. no window shows the terminal). It only needs
	// to outlast one Bubbletea flush (60 fps), so that the frame is written
	// before it is dropped from the view.
	frameFlushDelay = 50 * time.Millisecond
)

// frameAck sends one frame at a time to terminals that draw images slowly
// and asynchronously (xterm.js), so that key repeat does not queue up frames
// in the terminal. The renderer asks for a reply to each frame (no q=2), and
// xterm.js's image addon sends it after the frame is drawn. While a frame is
// in flight, newer views are only marked dirty, and the latest one is
// rendered when the reply arrives.
//
// It is a pointer in Model, which Bubbletea copies by value, so that every
// copy sees the same state. Bubbletea calls Update and View on one goroutine.
type frameAck struct {
	waiting  bool   // a frame was sent and the terminal has not answered yet
	dirty    bool   // the view changed while waiting
	quitting bool   // quit was requested while waiting
	seq      int    // identifies the frame being waited for, for the timeout
	frameID  string // image ID of the frame being waited for; "" if unknown
	view     string // View output while waiting, see Model.View
	replied  bool   // the terminal has replied to a frame at least once
	silent   bool   // the last frame timed out without a reply

	// Bubbletea has no parser for APC sequences, so a reply
	// (ESC _ G i=<id>;OK ESC \) arrives as the keys alt+_, the reply text
	// (split at spaces) and alt+\. inReply is true between the first and the
	// last of them, and reply collects the text.
	inReply bool
	reply   strings.Builder
}

// frameAckTimeoutMsg stops waiting for the frame seq.
type frameAckTimeoutMsg struct {
	seq int
}

// EnableFrameAck makes the model send one frame at a time and wait for the
// terminal to draw it. Use it with renderers for xterm.js.
func (m *Model) EnableFrameAck() {
	m.ack = &frameAck{}
}

// frameIDPattern finds the image ID of a frame that asks for a reply. The
// frame comes first in the output, before the minimap.
var frameIDPattern = regexp.MustCompile(`\x1b_Gi=(\d+),a=T`)

// replyIDPattern finds the image ID in a reply such as "Gi=3;OK".
var replyIDPattern = regexp.MustCompile(`^Gi=(\d+)[,;]`)

// consumeReplyKey feeds key to the reply parser. It returns consumed when
// key belongs to a graphics reply, and done when it completed one, which
// is then in a.reply.
func (a *frameAck) consumeReplyKey(key tea.KeyMsg) (consumed, done bool) {
	switch {
	case key.Alt && key.Type == tea.KeyRunes && string(key.Runes) == "_":
		a.inReply = true
		a.reply.Reset()
		return true, false
	case !a.inReply:
		return false, false
	case key.Alt && key.Type == tea.KeyRunes && string(key.Runes) == "\\":
		a.inReply = false
		return true, strings.HasPrefix(a.reply.String(), "G")
	case !key.Alt && key.Type == tea.KeyRunes:
		a.reply.WriteString(string(key.Runes))
		return true, false
	case !key.Alt && key.Type == tea.KeySpace:
		a.reply.WriteByte(' ')
		return true, false
	default:
		// Not a reply after all (e.g. the user typed alt+_).
		a.inReply = false
		return false, false
	}
}

// handleFrameReply finishes the frame in flight after the terminal replied
// to it. Replies to earlier frames are ignored: Bubbletea sends a frozen
// view again when it repaints (e.g. on resize), and a reply can come after
// the timeout. Taking them for the current frame would drop that frame from
// the view before Bubbletea has written it.
func (m Model) handleFrameReply() (tea.Model, tea.Cmd) {
	m.ack.replied = true
	m.ack.silent = false
	if match := replyIDPattern.FindStringSubmatch(m.ack.reply.String()); m.ack.frameID != "" &&
		(match == nil || match[1] != m.ack.frameID) {
		return m, nil
	}
	return m.finishFrame()
}

// handleFrameAckTimeout finishes the frame in flight when the terminal did
// not reply in time.
func (m Model) handleFrameAckTimeout(msg frameAckTimeoutMsg) (tea.Model, tea.Cmd) {
	if !m.ack.waiting || msg.seq != m.ack.seq {
		return m, nil
	}
	m.ack.silent = true
	return m.finishFrame()
}

// finishFrame stops waiting and renders the latest view when it changed
// meanwhile.
func (m Model) finishFrame() (tea.Model, tea.Cmd) {
	if !m.ack.waiting {
		return m, nil
	}
	m.ack.waiting = false
	m.ack.view = ""
	// The terminal keeps the image in its cells, so the frame is dropped from
	// the view. Leaving it would send the whole frame again whenever
	// Bubbletea redraws the status bar line.
	m.renderedFrame = ""
	if m.ack.quitting {
		return m, tea.Quit
	}
	if !m.ack.dirty {
		return m, nil
	}
	m.ack.dirty = false
	return m, m.updateFrame()
}

// waitForFrame marks frame as sent and returns the command that ends the
// wait when the terminal does not reply.
func (a *frameAck) waitForFrame(frame string) tea.Cmd {
	a.waiting = true
	a.frameID = ""
	if match := frameIDPattern.FindStringSubmatch(frame); match != nil {
		a.frameID = match[1]
	}
	a.seq++
	seq := a.seq
	timeout := frameAckTimeout
	if a.silent {
		timeout = frameFlushDelay
	}
	return tea.Tick(timeout, func(time.Time) tea.Msg {
		return frameAckTimeoutMsg{seq: seq}
	})
}
