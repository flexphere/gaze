package clipboard

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"slices"
	"strings"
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

func TestClipboard_CopyImage(t *testing.T) {
	errRun := errors.New("exit status 1")
	osascriptArgs := []string{
		"-e", "on run argv",
		"-e", "set the clipboard to (read (POSIX file (item 1 of argv)) as «class PNGf»)",
		"-e", "end run",
	}

	tests := []struct {
		name      string
		installed []string
		runErr    error
		wantName  string
		wantArgs  []string
		// wantFile is true when the PNG is passed as a file path appended to
		// wantArgs, and false when it is passed on stdin.
		wantFile bool
		wantErr  error
	}{
		{
			name:      "passes a PNG file to osascript when available",
			installed: []string{"osascript", "xclip"},
			wantName:  "/bin/osascript",
			wantArgs:  osascriptArgs,
			wantFile:  true,
		},
		{
			name:      "pipes PNG to wl-copy with the image MIME type",
			installed: []string{"wl-copy", "xclip"},
			wantName:  "/bin/wl-copy",
			wantArgs:  []string{"--type", "image/png"},
		},
		{
			name:      "pipes PNG to xclip with the image MIME type",
			installed: []string{"xclip", "xsel", "pbcopy"},
			wantName:  "/bin/xclip",
			wantArgs:  []string{"-selection", "clipboard", "-t", "image/png"},
		},
		{
			name:      "returns ErrNoImageCommand when only text commands are installed",
			installed: []string{"pbcopy", "xsel"},
			wantErr:   ErrNoImageCommand,
		},
		{
			name:      "returns the error of a command that reads stdin",
			installed: []string{"xclip"},
			runErr:    errRun,
			wantName:  "/bin/xclip",
			wantArgs:  []string{"-selection", "clipboard", "-t", "image/png"},
			wantErr:   errRun,
		},
		{
			name:      "returns the error of a command that reads a file",
			installed: []string{"osascript"},
			runErr:    errRun,
			wantName:  "/bin/osascript",
			wantArgs:  osascriptArgs,
			wantFile:  true,
			wantErr:   errRun,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())

			src := image.NewRGBA(image.Rect(0, 0, 3, 2))
			src.Set(1, 1, color.RGBA{R: 255, A: 255})

			var gotName, gotFile string
			var gotArgs []string
			var gotPNG []byte
			c := &Clipboard{
				lookPath: func(file string) (string, error) {
					if slices.Contains(tt.installed, file) {
						return "/bin/" + file, nil
					}
					return "", exec.ErrNotFound
				},
				run: func(name string, args []string, stdin []byte) error {
					gotName, gotArgs, gotPNG = name, args, stdin
					if tt.wantFile {
						// The file only exists while the command runs.
						gotFile = args[len(args)-1]
						gotArgs = args[:len(args)-1]
						data, err := os.ReadFile(gotFile)
						if err != nil {
							t.Fatalf("reading the file passed to the command: %v", err)
						}
						if len(stdin) != 0 {
							t.Errorf("stdin has %d bytes, want none", len(stdin))
						}
						gotPNG = data
					}
					return tt.runErr
				},
			}

			err := c.CopyImage(src)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("CopyImage() error = %v, want %v", err, tt.wantErr)
			}
			if gotName != tt.wantName {
				t.Errorf("command = %q, want %q", gotName, tt.wantName)
			}
			if tt.wantName == "" {
				return
			}
			if !slices.Equal(gotArgs, tt.wantArgs) {
				t.Errorf("args = %v, want %v", gotArgs, tt.wantArgs)
			}

			decoded, err := png.Decode(bytes.NewReader(gotPNG))
			if err != nil {
				t.Fatalf("command did not receive a PNG: %v", err)
			}
			if decoded.Bounds() != src.Bounds() {
				t.Errorf("bounds = %v, want %v", decoded.Bounds(), src.Bounds())
			}
			if r, _, _, a := decoded.At(1, 1).RGBA(); r != 0xffff || a != 0xffff {
				t.Errorf("pixel (1,1) = r %#x a %#x, want opaque red", r, a)
			}

			if tt.wantFile {
				if !strings.HasSuffix(gotFile, ".png") {
					t.Errorf("file = %q, want a .png suffix", gotFile)
				}
				if _, err := os.Stat(gotFile); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("temporary file %q should be removed, stat error = %v", gotFile, err)
				}
			}
		})
	}
}
