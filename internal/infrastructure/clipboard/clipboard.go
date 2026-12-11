// Package clipboard writes text and images to the system clipboard through
// the platform's clipboard command.
package clipboard

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strings"
)

// candidates lists the clipboard commands to try for text, in order.
// pbcopy is macOS; wl-copy is Wayland; xclip and xsel are X11.
var candidates = [][]string{
	{"pbcopy"},
	{"wl-copy"},
	{"xclip", "-selection", "clipboard"},
	{"xsel", "--clipboard", "--input"},
}

// imageCandidate is a command that puts PNG data on the clipboard.
type imageCandidate struct {
	name string
	args []string
	// fromFile is true when the command reads the PNG from a file whose path
	// is appended to args, and false when it reads the PNG from stdin.
	fromFile bool
}

// imageCandidates lists the clipboard commands to try for images, in order.
// pbcopy only accepts text, so macOS goes through osascript, which reads the
// PNG from a file. xsel is absent because it cannot set a MIME type.
var imageCandidates = []imageCandidate{
	{
		name: "osascript",
		args: []string{
			"-e", "on run argv",
			"-e", "set the clipboard to (read (POSIX file (item 1 of argv)) as «class PNGf»)",
			"-e", "end run",
		},
		fromFile: true,
	},
	{name: "wl-copy", args: []string{"--type", "image/png"}},
	{name: "xclip", args: []string{"-selection", "clipboard", "-t", "image/png"}},
}

// ErrNoCommand is returned when none of the text clipboard commands is installed.
var ErrNoCommand = errors.New("no clipboard command found (tried pbcopy, wl-copy, xclip, xsel)")

// ErrNoImageCommand is returned when none of the image clipboard commands is installed.
var ErrNoImageCommand = errors.New("no clipboard command for images found (tried osascript, wl-copy, xclip)")

// Clipboard copies data by handing it to the first available clipboard command.
type Clipboard struct {
	lookPath func(file string) (string, error)
	run      func(name string, args []string, stdin []byte) error
}

// New creates a Clipboard that runs real commands.
func New() *Clipboard {
	return &Clipboard{lookPath: exec.LookPath, run: runCommand}
}

// Copy writes text to the clipboard.
func (c *Clipboard) Copy(text string) error {
	for _, cand := range candidates {
		path, err := c.lookPath(cand[0])
		if err != nil {
			continue
		}
		if err := c.run(path, cand[1:], []byte(text)); err != nil {
			return fmt.Errorf("running %s: %w", cand[0], err)
		}
		return nil
	}
	return ErrNoCommand
}

// CopyImage writes img to the clipboard as PNG, whatever format it was
// loaded from, because PNG is the format every candidate command accepts.
func (c *Clipboard) CopyImage(img image.Image) error {
	for _, cand := range imageCandidates {
		path, err := c.lookPath(cand.name)
		if err != nil {
			continue
		}

		data, err := encodePNG(img)
		if err != nil {
			return err
		}
		if cand.fromFile {
			err = c.runWithFile(path, cand.args, data)
		} else {
			err = c.run(path, cand.args, data)
		}
		if err != nil {
			return fmt.Errorf("running %s: %w", cand.name, err)
		}
		return nil
	}
	return ErrNoImageCommand
}

// runWithFile writes data to a temporary file, runs the command with the
// file path appended to args, and removes the file.
func (c *Clipboard) runWithFile(name string, args []string, data []byte) (err error) {
	f, err := os.CreateTemp("", "gaze-*.png")
	if err != nil {
		return fmt.Errorf("creating temporary file: %w", err)
	}
	defer func() {
		if rmErr := os.Remove(f.Name()); rmErr != nil && err == nil {
			err = fmt.Errorf("removing temporary file: %w", rmErr)
		}
	}()

	if _, err := f.Write(data); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return fmt.Errorf("writing temporary file: %w", errors.Join(err, closeErr))
		}
		return fmt.Errorf("writing temporary file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing temporary file: %w", err)
	}

	fileArgs := append(append([]string{}, args...), f.Name())
	return c.run(name, fileArgs, nil)
}

// encodePNG encodes img with the fastest compression: the data only passes
// through the clipboard, so the time to copy matters more than its size.
func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encoding image as PNG: %w", err)
	}
	return buf.Bytes(), nil
}

func runCommand(name string, args []string, stdin []byte) error {
	cmd := exec.Command(name, args...) //nolint:gosec // name comes from the fixed candidates lists
	cmd.Stdin = bytes.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
