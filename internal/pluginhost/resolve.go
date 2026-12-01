package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/detect"
)

var (
	ErrNotInstalled     = errors.New("plugin isn't installed")
	ErrBundleOutside    = errors.New("plugin bundle must be in the module")
	ErrBundleTaken      = errors.New("plugin bundle is the bundle of another project")
	ErrBundleInGoBundle = errors.New("plugin bundle must not be in the Go bundle package")
)

// Resolution is what [Resolve] finds.
type Resolution struct {
	// Projects lists the projects of the plugins.
	Projects []Project

	// Unsupported lists the files of the languages that neither Toki nor a plugin
	// supports, in the order of [detect.Languages].
	Unsupported []Unsupported

	// Warnings lists the warnings of the plugins about their files.
	Warnings []Warning
}

// Unsupported lists the files of a language that neither Toki nor a plugin
// supports.
type Unsupported struct {
	Language string

	// Files lists the slash-separated paths of the files, relative to the module root.
	Files []string
}

// Warning is the warning of a plugin about its files.
type Warning struct {
	Plugin, Message string
}

// Resolve finds the projects of the plugins of project, the configuration of the
// module in modDir, by the extensions of the files of the module, which the plugins
// group into projects. goBundle is the path of the Go bundle package relative to
// modDir. The plugins write their logs to stderr.
//
// Resolve returns [ErrNotInstalled] for a standard plugin with files of its
// extensions that isn't installed: without it, toki generate would remove the
// messages of the texts of the files.
func Resolve(
	ctx context.Context, modDir, goBundle string, project *config.Project,
	stderr io.Writer,
) (*Resolution, error) {
	files, err := detect.Files(modDir, project.Ignore)
	if err != nil {
		return nil, fmt.Errorf("listing the files of the module: %w", err)
	}
	r := new(Resolution)
	supported := make(map[string]struct{}) // The extensions of the plugins.
	for _, p := range project.Plugins {
		for _, e := range p.Extensions {
			supported[e] = struct{}{}
		}
		if p.Source != "" {
			r.Projects = append(r.Projects,
				Project{Plugin: p, Source: p.Source, Bundle: p.Bundle})
			continue
		}
		var pluginFiles []string
		for _, f := range files {
			if slices.Contains(p.Extensions, path.Ext(f)) {
				pluginFiles = append(pluginFiles,
					filepath.Join(modDir, filepath.FromSlash(f)))
			}
		}
		if len(pluginFiles) == 0 {
			continue
		}
		res, err := Discover(ctx, modDir, p, pluginFiles, stderr)
		if errors.Is(err, exec.ErrNotFound) && p.Install != "" {
			first, _ := filepath.Rel(modDir, pluginFiles[0])
			return nil, fmt.Errorf("%w: %s: found %s: install it with %s, "+
				"or list the files under ignore in %s",
				ErrNotInstalled, p.Name, first, p.Install, config.ProjectFileName)
		}
		if err != nil {
			return nil, err
		}
		for _, d := range res.Projects {
			proj := Project{Plugin: p}
			if proj.Source, err = localPath(modDir, d.SourceDir); err != nil {
				return nil, fmt.Errorf("plugin %s: source: %w", p.Name, err)
			}
			if proj.Bundle, err = localPath(modDir, d.BundleDir); err != nil {
				return nil, fmt.Errorf("%w: plugin %s: %w", ErrBundleOutside, p.Name, err)
			}
			r.Projects = append(r.Projects, proj)
		}
		for _, w := range res.Warnings {
			r.Warnings = append(r.Warnings, Warning{Plugin: p.Name, Message: w})
		}
	}
	if err := checkBundles(goBundle, r.Projects); err != nil {
		return nil, err
	}
	r.Unsupported = unsupported(files, supported, r.Projects)
	return r, nil
}

// localPath returns path relative to modDir, which must hold it.
func localPath(modDir, path string) (string, error) {
	rel, err := filepath.Rel(modDir, path)
	if err != nil {
		return "", err
	}
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s is outside of %s", path, modDir)
	}
	return rel, nil
}

// checkBundles returns an error if two projects share a bundle or a bundle is or
// is in the Go bundle package at goBundle, whose generated files would replace
// each other's.
func checkBundles(goBundle string, projects []Project) error {
	bundles := make(map[string]struct{}, len(projects))
	for _, p := range projects {
		if _, ok := bundles[p.Bundle]; ok {
			return fmt.Errorf("%w: plugin %s: %s",
				ErrBundleTaken, p.Plugin.Name, p.Bundle)
		}
		bundles[p.Bundle] = struct{}{}
		rel, err := filepath.Rel(filepath.Clean(goBundle), p.Bundle)
		if err == nil && filepath.IsLocal(rel) {
			return fmt.Errorf("%w: plugin %s: %s",
				ErrBundleInGoBundle, p.Plugin.Name, p.Bundle)
		}
	}
	return nil
}

// unsupported returns the files of the languages that neither Toki nor a plugin
// supports: the files of known languages without a builtin support, whose
// extensions are not in supported and that are outside of the source directories
// of projects. Files in the source directory of a project belong to it.
func unsupported(
	files []string, supported map[string]struct{}, projects []Project,
) []Unsupported {
	byLanguage := make(map[string][]string)
	for _, f := range files {
		l, ok := detect.LanguageOf(f)
		if !ok || l.Builtin {
			continue
		}
		if _, ok := supported[path.Ext(f)]; ok {
			continue
		}
		inProject := slices.ContainsFunc(projects, func(p Project) bool {
			src := filepath.ToSlash(p.Source)
			return src == "." || f == src || strings.HasPrefix(f, src+"/")
		})
		if !inProject {
			byLanguage[l.Name] = append(byLanguage[l.Name], f)
		}
	}
	var u []Unsupported
	for _, l := range detect.Languages {
		if files := byLanguage[l.Name]; len(files) > 0 {
			u = append(u, Unsupported{Language: l.Name, Files: files})
		}
	}
	return u
}
