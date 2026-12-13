package cli

import (
	"io"
	"os"

	"github.com/fatih/color"
	"github.com/mattn/go-isatty"

	"github.com/romshark/toki/internal/environ"
)

// colorful reports whether a command colors the text it writes to w, as [NO_COLOR]
// and [FORCE_COLOR] describe: when w is a terminal other than TERM=dumb,
// or when env sets FORCE_COLOR. A NO_COLOR in env turns the colors off in any case.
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

// newColor returns the color of attrs, which colors text only when enabled.
func newColor(enabled bool, attrs ...color.Attribute) *color.Color {
	c := color.New(attrs...)
	if enabled {
		c.EnableColor()
	} else {
		c.DisableColor()
	}
	return c
}
