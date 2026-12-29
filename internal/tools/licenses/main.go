// Command licenses writes the licenses of the software that the binaries of Toki
// and its editor include. Run it in the root of the repository, after npm install.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/romshark/toki/internal/licenses"
)

const (
	// The editor embeds the directory, which puts the licenses into every binary.
	outPath = "editor/app/static/THIRD_PARTY_LICENSES.txt"
	// tokiPath is a copy of the license of Toki. Go embeds no file of a parent directory.
	tokiPath = "editor/app/static/LICENSE.txt"

	textsDir = "internal/tools/licenses/texts"
	jsDir    = "editor/js"
)

var regexpLicenseFile = regexp.MustCompile(
	`(?i)^(licen[cs]e|copying|notice)(\.(txt|md))?$`)

// licenseTexts tells licenses by a phrase that only their texts contain.
var licenseTexts = []struct{ id, phrase string }{
	{"Apache-2.0", "Apache License Version 2.0, January 2004"},
	{"BSD-2-Clause", "Redistributions in binary form must reproduce the above " +
		"copyright notice, this list of conditions and the following disclaimer in " +
		"the documentation and/or other materials provided with the distribution. " +
		"THIS SOFTWARE"},
	{"BSD-3-Clause", "may be used to endorse or promote products"},
	{"ISC", "Permission to use, copy, modify, and/or distribute this software"},
	{"MIT", "Permission is hereby granted, free of charge, to any person obtaining " +
		"a copy of this software and associated documentation files"},
	{"OFL-1.1", "SIL OPEN FONT LICENSE Version 1.1"},
	{"Unicode-3.0", "UNICODE LICENSE V3"},
}

// component is a piece of third-party software without its licenses.
type component struct {
	licenses.Component
	dirs []string // The directories to search for its licenses.
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	all, err := components()
	if err != nil {
		return err
	}
	complete := make([]licenses.Component, len(all))
	for i, c := range all {
		texts, err := c.licenseTexts()
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		c.Text = strings.Join(texts, "\n\n"+strings.Repeat("-", 80)+"\n\n")
		if c.License = identify(c.Text); c.License == "" {
			return fmt.Errorf("%s: unknown license", c.Name)
		}
		complete[i] = c.Component
	}
	err = os.WriteFile(outPath, []byte(licenses.Format(complete)), 0o644)
	if err != nil {
		return err
	}
	toki, err := os.ReadFile("LICENSE")
	if err != nil {
		return err
	}
	return os.WriteFile(tokiPath, toki, 0o644)
}

// identify returns the SPDX identifiers of the licenses in text.
func identify(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	var ids []string
	for _, l := range licenseTexts {
		if strings.Contains(text, l.phrase) {
			ids = append(ids, l.id)
		}
	}
	return strings.Join(ids, ", ")
}

// licenseTexts returns the distinct texts of the license files
// in the directories of c.
func (c component) licenseTexts() ([]string, error) {
	var texts []string
	for _, dir := range c.dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !regexpLicenseFile.MatchString(e.Name()) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				return nil, err
			}
			b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
			text := strings.Trim(string(b), "\n")
			if !slices.Contains(texts, text) {
				texts = append(texts, text)
			}
		}
	}
	if len(texts) == 0 {
		return nil, errors.New("no license file found")
	}
	return texts, nil
}

// components returns the third-party software in the binaries by name.
func components() ([]component, error) {
	var all []component
	for _, f := range []func() ([]component, error){goModules, npmPackages, others} {
		c, err := f()
		if err != nil {
			return nil, err
		}
		all = append(all, c...)
	}
	slices.SortFunc(all, func(a, b component) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return all, nil
}

// goModules returns the modules that the commands link on any system of a release.
func goModules() ([]component, error) {
	type module struct {
		Path, Version, Dir string
		Main               bool
	}
	dirs := map[module]map[string]struct{}{}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			cmd := exec.Command("go", "list", "-deps", "-json=Dir,Module",
				"./cmd/toki", "./cmd/editor")
			// Without cgo, go list leaves out the desktop app.
			cmd.Env = append(os.Environ(),
				"GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=1")
			cmd.Stderr = os.Stderr
			out, err := cmd.Output()
			if err != nil {
				return nil, fmt.Errorf("go list for %s/%s: %w", goos, goarch, err)
			}
			for d := json.NewDecoder(bytes.NewReader(out)); ; {
				var pkg struct {
					Dir    string
					Module *module // nil for the standard library.
				}
				if err := d.Decode(&pkg); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					return nil, fmt.Errorf("decoding go list: %w", err)
				}
				if pkg.Module == nil || pkg.Module.Main {
					continue
				}
				m := *pkg.Module
				if dirs[m] == nil {
					dirs[m] = map[string]struct{}{}
				}
				// Copied code has its license next to it, below the root of the module.
				for dir := pkg.Dir; len(dir) >= len(m.Dir); dir = filepath.Dir(dir) {
					dirs[m][dir] = struct{}{}
				}
			}
		}
	}
	modules := make([]component, 0, len(dirs))
	for m, d := range dirs {
		modules = append(modules, component{
			Component: licenses.Component{
				Name: m.Path, Version: m.Version, Type: licenses.TypeGo,
			},
			dirs: slices.Sorted(maps.Keys(d)),
		})
	}
	return modules, nil
}

// npmPackages returns the packages that the scripts of the editor depend on.
func npmPackages() ([]component, error) {
	b, err := os.ReadFile(filepath.Join(jsDir, "package-lock.json"))
	if err != nil {
		return nil, err
	}
	var lock struct {
		Packages map[string]struct {
			Version string
			Dev     bool
		}
	}
	if err := json.Unmarshal(b, &lock); err != nil {
		return nil, fmt.Errorf("decoding package-lock.json: %w", err)
	}
	var packages []component
	for dir, p := range lock.Packages {
		name, ok := strings.CutPrefix(dir, "node_modules/")
		if !ok || p.Dev {
			continue
		}
		packages = append(packages, component{
			Component: licenses.Component{
				Name: name, Version: "v" + p.Version, Type: licenses.TypeBrowser,
			},
			dirs: []string{filepath.Join(jsDir, dir)},
		})
	}
	return packages, nil
}

// others returns the software that no package manager knows.
// Its licenses are in textsDir.
func others() ([]component, error) {
	datastar, err := find("editor/app/static/datastar.js", `// Datastar (v[\d.]+)`)
	if err != nil {
		return nil, err
	}
	lucide, err := find("editor/app/static/icons/bell.svg", `lucide-static (v[\d.]+)`)
	if err != nil {
		return nil, err
	}
	cldrDir, err := exec.Command("go", "list", "-m", "-f={{.Dir}}",
		"github.com/romshark/cldr").Output()
	if err != nil {
		return nil, fmt.Errorf("go list for cldr: %w", err)
	}
	cldr, err := find(
		filepath.Join(strings.TrimSpace(string(cldrDir)), "locale/locale_gen.go"),
		`CLDR Version: ([\d.]+)`)
	if err != nil {
		return nil, err
	}
	var all []component
	for _, c := range []licenses.Component{
		{Name: "Datastar", Version: datastar, Type: licenses.TypeBrowser},
		{Name: "Fira Code", Version: "v6.002", Type: licenses.TypeAsset},
		{Name: licenses.GoStandardLibrary, Type: licenses.TypeGo},
		{Name: "Lucide", Version: lucide, Type: licenses.TypeAsset},
		{Name: "Unicode CLDR", Version: cldr, Type: licenses.TypeAsset},
	} {
		all = append(all, component{c, []string{filepath.Join(textsDir, c.Name)}})
	}
	return all, nil
}

// find returns the first group of expr in the file at path.
func find(path, expr string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(expr).FindSubmatch(b)
	if m == nil {
		return "", fmt.Errorf("%s doesn't match %q", path, expr)
	}
	return string(m[1]), nil
}
