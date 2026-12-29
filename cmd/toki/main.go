package main

import (
	"os"
	"time"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/cli"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.
	"github.com/romshark/toki/internal/uilang"
)

// Set by goreleaser via -ldflags -X.
var version, commit, date string

func main() {
	if version != "" {
		cli.Version, cli.Commit, cli.Date = version, commit, date
	} else {
		// When built with "go install" the ldflags are not set.
		cli.UseBuildInfo()
	}
	toki.MissingTranslation = writeMissingTIK(toki.MissingTranslation)
	env := os.Environ()
	// Speak the language of the terminal.
	tr := uilang.Reader(uilang.FromEnv(env)...)
	r, exitCode := cli.Run(os.Args, env, tr, os.Stdin, os.Stderr, os.Stdout, time.Now())
	r.Print(tr, os.Stdout)
	os.Exit(exitCode)
}
