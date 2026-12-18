package tui

import (
	"fmt"
	"strings"
)

const minTermWidth = 20
const minTermHeight = 5

// Kitty image placements and the minimap's CSI cursor move shift the cursor,
// but Bubbletea's line-diff renderer assumes the cursor stays where its own
// text output leaves it. Saving and restoring the cursor around the frame
// keeps Bubbletea's row tracking correct so the status bar is not drawn on
// unexpected rows.
const (
	saveCursor    = "\x1b7" // DECSC
	restoreCursor = "\x1b8" // DECRC
)

// View renders the current state to a string.
func (m Model) View() string {
	if m.err != nil {
		return fmt.Sprintf("Error: %v\nPress q to quit.\n", m.err)
	}

	if !m.ready {
		return "Loading..."
	}

	if m.viewport.TermWidth < minTermWidth || m.viewport.TermHeight < minTermHeight {
		return "Terminal too small. Please resize."
	}

	if m.ack != nil {
		return m.ackedView()
	}

	// Pad with newlines so the status bar lands on the last terminal row
	// (TermHeight excludes the status bar row).
	return saveCursor + m.renderedFrame + restoreCursor +
		strings.Repeat("\n", m.viewport.TermHeight) +
		m.statusBar()
}

// ackedView renders the view for terminals that attach images to cells
// (xterm.js). Bubbletea erases the rest of every line it redraws (EL), which
// in such terminals erases the image too. The frame therefore goes on the
// last line, before the status bar, so that it is drawn after Bubbletea has
// redrawn the image rows.
//
// While a frame is in flight the view is frozen: a changed status bar would
// make Bubbletea send the line, and with it the whole frame, again.
func (m Model) ackedView() string {
	if m.ack.waiting && m.ack.view != "" {
		return m.ack.view
	}
	view := strings.Repeat("\n", m.viewport.TermHeight)
	if m.renderedFrame != "" {
		view += saveCursor + m.renderedFrame + restoreCursor
	}
	view += m.statusBar()
	if m.ack.waiting {
		m.ack.view = view
	}
	return view
}
