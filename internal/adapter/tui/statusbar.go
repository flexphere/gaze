package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	statusStyle = lipgloss.NewStyle().
			Background(lipgloss.Color("236")).
			Foreground(lipgloss.Color("252")).
			Padding(0, 1)

	fileStyle = lipgloss.NewStyle().
			Bold(true)

	zoomStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("214"))

	dimStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("244"))

	errStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("203"))
)

const ellipsis = "…"

func (m Model) statusBar() string {
	filename := filepath.Base(m.image.Path)
	zoom := m.viewport.ZoomPercentage()
	dims := fmt.Sprintf("%dx%d", m.image.Width, m.image.Height)

	rect := m.viewport.VisibleRect()
	pos := fmt.Sprintf("(%d,%d)", rect.Min.X, rect.Min.Y)

	left := fileStyle.Render(filename) + " " +
		dimStyle.Render(dims) + " " +
		dimStyle.Render(strings.ToUpper(m.image.Format))

	right := dimStyle.Render(pos) + " " +
		zoomStyle.Render(fmt.Sprintf("%d%%", zoom))
	if m.paused {
		right = zoomStyle.Render("PAUSED") + " " + right
	}

	if m.statusLabel != "" {
		left = m.statusMessage(m.viewport.TermWidth - lipgloss.Width(right) - 3)
	}

	gap := m.viewport.TermWidth - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		gap = 1
	}

	bar := left + strings.Repeat(" ", gap) + right
	return statusStyle.Render(bar)
}

// statusMessage renders the transient message within width cells. A copied
// path is cut from the front so the file name stays visible; an error is cut
// from the end.
func (m Model) statusMessage(width int) string {
	style := zoomStyle
	if m.statusErr {
		style = errStyle
	}
	label := style.Render(m.statusLabel)

	textWidth := width - lipgloss.Width(label) - 1
	if textWidth <= 0 {
		return label
	}
	text := truncateTail(m.statusText, textWidth)
	if !m.statusErr {
		text = truncateHead(m.statusText, textWidth)
	}
	return label + " " + fileStyle.Render(text)
}

// truncateHead drops runes from the front of s so it fits in width cells,
// marking the cut with an ellipsis.
func truncateHead(s string, width int) string {
	if lipgloss.Width(s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(ellipsis+string(r)) > width {
		r = r[1:]
	}
	return ellipsis + string(r)
}

// truncateTail drops runes from the end of s so it fits in width cells,
// marking the cut with an ellipsis.
func truncateTail(s string, width int) string {
	if lipgloss.Width(s) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)+ellipsis) > width {
		r = r[:len(r)-1]
	}
	return string(r) + ellipsis
}
