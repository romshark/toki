package main

import (
	"os"
	"runtime/debug"
	"time"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/cli"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.
	"github.com/romshark/toki/internal/uilang"
)

// Set by goreleaser via -ldflags -X, with version as the tag, as v1.2.3.
var version, commit, date string

func main() {
	// When built with "go install" the ldflags are not set.
	// Fall back to the build info embedded by the Go toolchain.
	if version == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			version = info.Main.Version
			for _, s := range info.Settings {
				switch s.Key {
				case "vcs.revision":
					commit = s.Value
				case "vcs.time":
					date = s.Value
				}
			}
		}
	}

	cli.Version = version
	cli.Commit = commit
	cli.Date = date
	toki.MissingTranslation = writeMissingTIK(toki.MissingTranslation)
	env := os.Environ()
	// Speak the language of the terminal.
	tr := uilang.Reader(uilang.FromEnv(env)...)
	r, exitCode := cli.Run(os.Args, env, tr, os.Stdin, os.Stderr, os.Stdout, time.Now())
	r.Print(tr, os.Stdout)
	os.Exit(exitCode)
}
