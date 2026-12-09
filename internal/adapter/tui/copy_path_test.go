package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var ctrlOKey = tea.KeyMsg{Type: tea.KeyCtrlO}

func TestUpdate_CopyPath(t *testing.T) {
	tests := []struct {
		name      string
		copyErr   error
		wantLabel string
		wantText  string
		wantErr   bool
	}{
		{name: "shows the copied path", wantLabel: "Copied:", wantText: "test.png"},
		{name: "shows the error without entering the error screen", copyErr: errors.New("no clipboard"), wantLabel: "Copy failed:", wantText: "no clipboard", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel()
			cp := &mockCopyPath{err: tt.copyErr}
			m.copyPath = cp

			_, cmd := m.Update(ctrlOKey)
			if cmd == nil {
				t.Fatal("ctrl+o should return a copy command")
			}
			if cp.calls != 0 {
				t.Fatal("copy should run in the command, not in Update")
			}
			msg := cmd()
			if cp.calls != 1 {
				t.Fatalf("copy called %d times, want 1", cp.calls)
			}

			updated, clearCmd := m.Update(msg)
			um := updated.(Model)
			if clearCmd == nil {
				t.Error("copy result should schedule clearing the message")
			}
			if um.err != nil {
				t.Errorf("err = %v, want nil", um.err)
			}
			if um.statusLabel != tt.wantLabel || um.statusText != tt.wantText || um.statusErr != tt.wantErr {
				t.Errorf("status = (%q, %q, %v), want (%q, %q, %v)",
					um.statusLabel, um.statusText, um.statusErr, tt.wantLabel, tt.wantText, tt.wantErr)
			}
			bar := um.statusBar()
			if !strings.Contains(bar, tt.wantLabel) || !strings.Contains(bar, tt.wantText) {
				t.Errorf("status bar %q should contain %q and %q", bar, tt.wantLabel, tt.wantText)
			}
		})
	}
}

func TestUpdate_ClearStatus(t *testing.T) {
	m := newTestModel()

	updated, _ := m.Update(copyResultMsg{path: "/a.png"})
	first := updated.(Model)
	updated, _ = first.Update(copyResultMsg{path: "/b.png"})
	second := updated.(Model)

	// The clear tick of the first message must not erase the second one.
	updated, _ = second.Update(clearStatusMsg{gen: first.statusGen})
	um := updated.(Model)
	if um.statusText != "/b.png" {
		t.Fatalf("statusText = %q, want %q", um.statusText, "/b.png")
	}

	updated, _ = um.Update(clearStatusMsg{gen: second.statusGen})
	um = updated.(Model)
	if um.statusLabel != "" || um.statusText != "" {
		t.Errorf("status = (%q, %q), want cleared", um.statusLabel, um.statusText)
	}
	if !strings.Contains(um.statusBar(), "test.png") {
		t.Error("status bar should show the file name again after clearing")
	}
}

func TestStatusBar_LongPathFitsWidth(t *testing.T) {
	m := newTestModel()
	m.viewport.SetTerminalSize(40, 23)
	updated, _ := m.Update(copyResultMsg{path: "/very/long/directory/name/that/does/not/fit/image.png"})
	um := updated.(Model)

	bar := um.statusBar()
	if w := lipgloss.Width(bar); w > 40 {
		t.Errorf("status bar width = %d, want <= 40", w)
	}
	if !strings.Contains(bar, "…") || !strings.Contains(bar, "image.png") {
		t.Errorf("status bar %q should keep the file name and mark the cut", bar)
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name  string
		fn    func(string, int) string
		in    string
		width int
		want  string
	}{
		{"head keeps short text", truncateHead, "/a.png", 10, "/a.png"},
		{"head cuts the front", truncateHead, "/abc/def.png", 8, "…def.png"},
		{"tail keeps short text", truncateTail, "boom", 10, "boom"},
		{"tail cuts the end", truncateTail, "no clipboard", 6, "no cl…"},
		{"zero width leaves only the ellipsis", truncateHead, "/abc", 0, "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.fn(tt.in, tt.width); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
