package cli

import (
	"io"
	"os"

	"github.com/fatih/color"
	"github.com/mattn/go-isatty"

	"github.com/romshark/toki/internal/environ"
)

// colorful reports whether to color the output to w,
// following [NO_COLOR] and [FORCE_COLOR].
//
// [NO_COLOR]: https://no-color.org
// [FORCE_COLOR]: https://force-color.org
func colorful(env []string, w io.Writer) bool {
	switch {
	case environ.Lookup(env, "NO_COLOR") != "":
		return false
	case environ.Lookup(env, "FORCE_COLOR") != "":
		return true
	case environ.Lookup(env, "TERM") == "dumb":
		return false
	}
	f, ok := w.(*os.File)
	return ok && (isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd()))
}

// newColor returns attrs as a color that is on exactly when enabled.
// It overrides [color.NoColor], which only looks at os.Stdout.
func newColor(enabled bool, attrs ...color.Attribute) *color.Color {
	c := color.New(attrs...)
	if enabled {
		c.EnableColor()
	} else {
		c.DisableColor()
	}
	return c
}
