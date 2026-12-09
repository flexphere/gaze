// Package clipboard writes text to the system clipboard through the
// platform's clipboard command.
package clipboard

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// candidates lists the clipboard commands to try, in order.
// pbcopy is macOS; wl-copy is Wayland; xclip and xsel are X11.
var candidates = [][]string{
	{"pbcopy"},
	{"wl-copy"},
	{"xclip", "-selection", "clipboard"},
	{"xsel", "--clipboard", "--input"},
}

// ErrNoCommand is returned when none of the clipboard commands is installed.
var ErrNoCommand = errors.New("no clipboard command found (tried pbcopy, wl-copy, xclip, xsel)")

// Clipboard copies text by piping it to the first available clipboard command.
type Clipboard struct {
	lookPath func(file string) (string, error)
	run      func(name string, args []string, stdin string) error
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
		if err := c.run(path, cand[1:], text); err != nil {
			return fmt.Errorf("running %s: %w", cand[0], err)
		}
		return nil
	}
	return ErrNoCommand
}

func runCommand(name string, args []string, stdin string) error {
	cmd := exec.Command(name, args...) //nolint:gosec // name comes from the fixed candidates list
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
