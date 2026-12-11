package clipboard

import (
	"errors"
	"os/exec"
	"slices"
	"testing"
)

func TestClipboard_Copy(t *testing.T) {
	errRun := errors.New("exit status 1")

	tests := []struct {
		name      string
		installed []string
		runErr    error
		wantName  string
		wantArgs  []string
		wantErr   error
	}{
		{
			name:      "uses pbcopy when available",
			installed: []string{"pbcopy", "xclip"},
			wantName:  "/bin/pbcopy",
			wantArgs:  []string{},
		},
		{
			name:      "falls back to xclip with clipboard selection",
			installed: []string{"xclip", "xsel"},
			wantName:  "/bin/xclip",
			wantArgs:  []string{"-selection", "clipboard"},
		},
		{
			name:      "uses xsel when it is the only command",
			installed: []string{"xsel"},
			wantName:  "/bin/xsel",
			wantArgs:  []string{"--clipboard", "--input"},
		},
		{
			name:      "returns ErrNoCommand when no command is installed",
			installed: nil,
			wantErr:   ErrNoCommand,
		},
		{
			name:      "returns the command error",
			installed: []string{"pbcopy"},
			runErr:    errRun,
			wantName:  "/bin/pbcopy",
			wantArgs:  []string{},
			wantErr:   errRun,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotName, gotStdin string
			var gotArgs []string
			c := &Clipboard{
				lookPath: func(file string) (string, error) {
					if slices.Contains(tt.installed, file) {
						return "/bin/" + file, nil
					}
					return "", exec.ErrNotFound
				},
				run: func(name string, args []string, stdin []byte) error {
					gotName, gotArgs, gotStdin = name, args, string(stdin)
					return tt.runErr
				},
			}

			err := c.Copy("/tmp/a.png")

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Copy() error = %v, want %v", err, tt.wantErr)
			}
			if gotName != tt.wantName {
				t.Errorf("command = %q, want %q", gotName, tt.wantName)
			}
			if tt.wantName != "" {
				if !slices.Equal(gotArgs, tt.wantArgs) {
					t.Errorf("args = %v, want %v", gotArgs, tt.wantArgs)
				}
				if gotStdin != "/tmp/a.png" {
					t.Errorf("stdin = %q, want %q", gotStdin, "/tmp/a.png")
				}
			}
		})
	}
}
