// Package detect finds the programming languages of a module by the extensions
// of its files.
package detect

import (
	"bytes"
	"io/fs"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// Language is a programming language or a technology of source files.
type Language struct {
	Name string

	// Extensions lists the extensions of the files of the language, as ".ts".
	Extensions []string

	// Builtin reports whether Toki supports the language without a plugin.
	Builtin bool
}

// TypeScript and JavaScript are the languages of the standard plugin typescript.
var (
	TypeScript = Language{
		Name: "TypeScript", Extensions: []string{".ts", ".tsx", ".mts", ".cts"},
	}
	JavaScript = Language{
		Name: "JavaScript", Extensions: []string{".js", ".jsx", ".mjs", ".cjs"},
	}
)

// Languages lists the languages that Toki recognizes.
var Languages = []Language{
	{Name: "Go", Extensions: []string{".go"}, Builtin: true},
	// Templ compiles templates into Go code, which Toki reads.
	{Name: "templ", Extensions: []string{".templ"}, Builtin: true},
	TypeScript,
	JavaScript,
	{Name: "Svelte", Extensions: []string{".svelte"}},
	{Name: "Vue", Extensions: []string{".vue"}},
	{Name: "Python", Extensions: []string{".py"}},
	{Name: "PHP", Extensions: []string{".php"}},
	{Name: "Ruby", Extensions: []string{".rb"}},
	{Name: "Rust", Extensions: []string{".rs"}},
	{Name: "Zig", Extensions: []string{".zig"}},
	{Name: "C", Extensions: []string{".c", ".h"}},
	{Name: "C++", Extensions: []string{".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx"}},
	{Name: "Qt QML", Extensions: []string{".qml"}},
	{Name: "Java", Extensions: []string{".java"}},
	{Name: "Kotlin", Extensions: []string{".kt", ".kts"}},
	{Name: "Swift", Extensions: []string{".swift"}},
	{Name: "Dart", Extensions: []string{".dart"}},
	{Name: "C#", Extensions: []string{".cs"}},
	{Name: "OCaml", Extensions: []string{".ml", ".mli"}},
	{Name: "Lua", Extensions: []string{".lua"}},
	{Name: "PL/SQL", Extensions: []string{".pls", ".plsql", ".pks", ".pkb"}},
}

// LanguageOf returns the language of the file at path by its extension.
func LanguageOf(path string) (Language, bool) {
	ext := filepath.Ext(path)
	for _, l := range Languages {
		for _, e := range l.Extensions {
			if e == ext {
				return l, true
			}
		}
	}
	return Language{}, false
}

// Files returns the slash-separated paths, relative to modDir, of the files of
// the module in modDir. In a git repository, it leaves out the files that git
// ignores. Like the go command for the pattern ./..., it leaves out the files and
// directories whose names start with "." or "_", testdata and vendor directories
// and nested modules. It also leaves out node_modules directories and the paths
// of ignore, which are slash-separated and relative to modDir. A path of ignore
// that names a directory leaves out its files.
func Files(modDir string, ignore []string) ([]string, error) {
	all, ok := gitFiles(modDir)
	if !ok {
		var err error
		if all, err = walk(modDir); err != nil {
			return nil, err
		}
	}
	// A directory with a go.mod file, other than the root, holds a nested module.
	var skip []string
	for _, p := range all {
		if path.Base(p) == "go.mod" && p != "go.mod" {
			skip = append(skip, path.Dir(p))
		}
	}
	for _, p := range ignore {
		skip = append(skip, path.Clean(p))
	}
	files := make([]string, 0, len(all))
	for _, p := range all {
		if !skipped(p, skip) {
			files = append(files, p)
		}
	}
	return files, nil
}

// skipped reports whether the file at path p is left out.
func skipped(p string, skip []string) bool {
	for e := range strings.SplitSeq(p, "/") {
		switch {
		case strings.HasPrefix(e, "."), strings.HasPrefix(e, "_"),
			e == "testdata", e == "vendor", e == "node_modules":
			return true
		}
	}
	for _, s := range skip {
		if p == s || strings.HasPrefix(p, s+"/") {
			return true
		}
	}
	return false
}

// gitFiles returns the files in dir that git tracks or doesn't ignore. ok is false
// if dir isn't in a git repository or git isn't available.
func gitFiles(dir string) (files []string, ok bool) {
	cmd := exec.Command("git", "ls-files", "-z",
		"--cached", "--others", "--exclude-standard")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	for p := range bytes.SplitSeq(out, []byte{0}) {
		if len(p) > 0 {
			files = append(files, string(p))
		}
	}
	return files, true
}

// walk returns the regular files in dir.
func walk(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != dir && skipped(d.Name()+"/", nil) {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	return files, err
}
