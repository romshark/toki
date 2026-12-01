// Package testmod creates Go modules for the tests that run toki generate.
package testmod

import (
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/romshark/toki"
)

// Init creates the module name in dir. Its go.mod requires package toki,
// which the bundle package that toki generate writes imports, from this
// repository.
func Init(tb testing.TB, dir, name string) {
	tb.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("locating the repository of toki")
	}
	repo := filepath.Join(filepath.Dir(file), "..", "..")
	path := reflect.TypeFor[toki.Reader]().PkgPath()
	run(tb, dir, "go", "mod", "init", name)
	run(tb, dir, "go", "mod", "edit",
		"-require="+path+"@v0.0.0", "-replace="+path+"="+repo)
}

func run(tb testing.TB, dir, name string, args ...string) {
	tb.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}
