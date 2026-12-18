//go:build !windows

package tui

import (
	"os"
	"testing"
	"time"
)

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

func TestHasCellSizeAndDeviceAttributesReplies(t *testing.T) {
	for _, tt := range []struct {
		reply string
		want  bool
	}{
		{"\x1b[6;34;16t", false},
		{"\x1b[?62;22c", false},
		{"\x1b[6;34;16t\x1b[?62;22c", true},
		{"\x1b[?62;22c\x1b[6;34;16t", true},
	} {
		if got := hasCellSizeAndDeviceAttributesReplies([]byte(tt.reply)); got != tt.want {
			t.Errorf("replies %q: got %v, want %v", tt.reply, got, tt.want)
		}
	}
}

func TestReadQueryReplyWaitsForBothReplies(t *testing.T) {
	for _, tt := range []struct{ name, first, second string }{
		{"cell size first", "\x1b[6;34;16t", "\x1b[?62;22c"},
		{"device attributes first", "\x1b[?62;22c", "\x1b[6;34;16t"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			if _, err := writer.WriteString(tt.first); err != nil {
				t.Fatal(err)
			}
			ch := make(chan error, 1)
			go func() {
				_, err := readQueryReply(int(reader.Fd()), time.Second, hasCellSizeAndDeviceAttributesReplies)
				ch <- err
			}()
			select {
			case err := <-ch:
				t.Fatalf("returned after one reply: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := writer.WriteString(tt.second); err != nil {
				t.Fatal(err)
			}
			if err := <-ch; err != nil {
				t.Fatal(err)
			}
		})
	}
}
