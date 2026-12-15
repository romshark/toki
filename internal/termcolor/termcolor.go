// Package termcolor colors output as [NO_COLOR] and [FORCE_COLOR] ask.
//
// [NO_COLOR]: https://no-color.org
// [FORCE_COLOR]: https://force-color.org
package termcolor

import (
	"io"
	"os"

	"github.com/fatih/color"
	"github.com/mattn/go-isatty"

	"github.com/romshark/toki/internal/environ"
)

// Enabled reports whether to color the output to w in the environment env.
func Enabled(env []string, w io.Writer) bool {
	switch {
	case environ.Lookup(env, "NO_COLOR") != "":
		return false
	case environ.Lookup(env, "FORCE_COLOR") != "":
		return true
	case environ.Lookup(env, "TERM") == "dumb":
		return false
	}
	return IsTerminal(w)
}

// IsTerminal reports whether w is a terminal.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && (isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd()))
}

// New returns attrs as a color that is on exactly when enabled.
// It overrides [color.NoColor], which only looks at os.Stdout.
func New(enabled bool, attrs ...color.Attribute) *color.Color {
	c := color.New(attrs...)
	if enabled {
		c.EnableColor()
	} else {
		c.DisableColor()
	}
	return c
}
