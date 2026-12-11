package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

var yKey = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}

func TestUpdate_CopyImage(t *testing.T) {
	tests := []struct {
		name      string
		copyErr   error
		wantLabel string
		wantText  string
		wantErr   bool
	}{
		{name: "shows the file name of the copied image", wantLabel: "Copied image:", wantText: "test.png"},
		{name: "shows the error without entering the error screen", copyErr: errors.New("no clipboard"), wantLabel: "Copy failed:", wantText: "no clipboard", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel()
			ci := &mockCopyImage{err: tt.copyErr}
			m.copyImage = ci

			_, cmd := m.Update(yKey)
			if cmd == nil {
				t.Fatal("y should return a copy command")
			}
			if ci.calls != 0 {
				t.Fatal("copy should run in the command, not in Update")
			}
			msg := cmd()
			if ci.calls != 1 {
				t.Fatalf("copy called %d times, want 1", ci.calls)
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

func TestUpdate_CopyImage_AnimatedCopiesShownFrame(t *testing.T) {
	m := newAnimatedTestModel(3)
	ci := &mockCopyImage{}
	m.copyImage = ci

	updated, _ := m.Update(frameTickMsg{gen: m.animGen})
	m = updated.(Model)
	if m.frameIndex != 1 {
		t.Fatalf("frameIndex = %d, want 1", m.frameIndex)
	}

	_, cmd := m.Update(yKey)
	if cmd == nil {
		t.Fatal("y should return a copy command")
	}
	cmd()

	if !slices.Equal(ci.frames, []int{1}) {
		t.Errorf("copied frames = %v, want [1]", ci.frames)
	}
}
