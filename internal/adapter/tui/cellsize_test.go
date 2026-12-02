//go:build !windows

package tui

import "testing"

func TestParseCellSizeReply(t *testing.T) {
	tests := []struct {
		name       string
		reply      string
		wantWidth  float64
		wantHeight float64
		wantOK     bool
	}{
		{"cell size reply", "\x1b[6;34;16t", 16, 34, true},
		{"cell size reply followed by device attributes", "\x1b[6;34;16t\x1b[?62;22c", 16, 34, true},
		{"cell size reply after other bytes", "x\x1b[6;20;10t", 10, 20, true},
		{"device attributes only", "\x1b[?62;22c", 0, 0, false},
		{"empty", "", 0, 0, false},
		{"unterminated reply", "\x1b[6;34;16", 0, 0, false},
		{"missing width", "\x1b[6;34t", 0, 0, false},
		{"zero width", "\x1b[6;34;0t", 0, 0, false},
		{"zero height", "\x1b[6;0;16t", 0, 0, false},
		{"non-numeric field", "\x1b[6;a;16t", 0, 0, false},
		{"window size reply", "\x1b[4;600;800t", 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h, ok := parseCellSizeReply([]byte(tt.reply))
			if w != tt.wantWidth || h != tt.wantHeight || ok != tt.wantOK {
				t.Errorf("parseCellSizeReply(%q) = (%v, %v, %v), want (%v, %v, %v)",
					tt.reply, w, h, ok, tt.wantWidth, tt.wantHeight, tt.wantOK)
			}
		})
	}
}

func TestHasDeviceAttributesReply(t *testing.T) {
	tests := []struct {
		name  string
		reply string
		want  bool
	}{
		{"device attributes reply", "\x1b[?62;22c", true},
		{"after cell size reply", "\x1b[6;34;16t\x1b[?62;22c", true},
		{"partial device attributes reply", "\x1b[?62;22", false},
		{"cell size reply only", "\x1b[6;34;16t", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasDeviceAttributesReply([]byte(tt.reply)); got != tt.want {
				t.Errorf("hasDeviceAttributesReply(%q) = %v, want %v", tt.reply, got, tt.want)
			}
		})
	}
}
