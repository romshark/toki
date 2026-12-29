// Package buildinfo describes a build of Toki.
package buildinfo

import (
	"fmt"
	"runtime"
	"strings"
)

// Devel is the version of a build without one.
const Devel = "(devel)"

// Info describes a build. Commit and Date are empty if unknown.
type Info struct {
	Version string // Such as "v1.2.3", or [Devel].
	Commit  string
	Date    string // In RFC 3339.
}

// String returns the lines that toki version prints.
func (i Info) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Toki %s\n", i.Version)
	if i.Commit != "" {
		fmt.Fprintf(&b, "commit: %s\n", i.Commit)
	}
	if i.Date != "" {
		fmt.Fprintf(&b, "built:  %s\n", i.Date)
	}
	fmt.Fprintf(&b, "go:     %s %s/%s\n",
		runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return b.String()
}
