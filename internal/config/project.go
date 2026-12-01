package config

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/romshark/toki/internal/detect"
)

// ProjectFileName is the name of the file in the module root that configures
// the plugins of the module.
const ProjectFileName = "toki.yml"

var (
	ErrPluginNameEmpty    = errors.New("plugin name must not be empty")
	ErrPluginNameTaken    = errors.New("plugin is listed twice")
	ErrPluginNoExtensions = errors.New(
		"plugin needs extensions, or a source and a bundle")
	ErrPluginSourceBundle = errors.New(
		"plugin needs both a source and a bundle, or neither")
)

// StandardPlugins lists the plugins that Toki runs for the files of their
// extensions without configuration.
var StandardPlugins = []Plugin{{
	Name:       "typescript",
	Extensions: slices.Concat(detect.TypeScript.Extensions, detect.JavaScript.Extensions),
	Install:    "go install github.com/romshark/toki/cmd/toki-plugin-typescript@latest",
}}

// Project configures Toki for a module.
type Project struct {
	// Plugins lists the plugins, which provide support for programming languages
	// other than Go: the standard plugins and the plugins of the project file.
	Plugins []Plugin

	// Ignore lists the slash-separated paths, relative to the module root,
	// that the detection of languages leaves out.
	Ignore []string
}

// Plugin configures a plugin, the process that finds the TIKs of the source code
// in a language other than Go and generates its bundle.
type Plugin struct {
	// Name is the name of the plugin, as typescript.
	Name string `yaml:"name"`

	// Command runs the plugin in the module root. It defaults to
	// toki-plugin-<name>, which the PATH holds.
	Command []string `yaml:"command"`

	// Extensions lists the extensions of the source files of the plugin,
	// as ".ts". The plugin groups the files of the module with these
	// extensions into projects.
	Extensions []string `yaml:"extensions"`

	// Source and Bundle name the directories of the source code and of the bundle
	// of the only project of the plugin, relative to the module root,
	// instead of the projects that the plugin finds.
	Source string `yaml:"source"`
	Bundle string `yaml:"bundle"`

	// Install is the command that installs a standard plugin.
	Install string `yaml:"-"`
}

// Executable returns the command that runs p.
func (p Plugin) Executable() []string {
	if len(p.Command) > 0 {
		return p.Command
	}
	return []string{"toki-plugin-" + p.Name}
}

// projectFile is the content of the project file.
type projectFile struct {
	Plugins []Plugin `yaml:"plugins"`
	Ignore  []string `yaml:"ignore"`
}

// ReadProject reads the project file of the module in modDir, which overrides
// the standard plugins and adds plugins and paths to ignore.
// A module without one has the standard plugins.
func ReadProject(modDir string) (*Project, error) {
	filePath := filepath.Join(modDir, ProjectFileName)
	var f projectFile
	data, err := os.ReadFile(filePath)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		err = yaml.UnmarshalWithOptions(data, &f, yaml.DisallowUnknownField())
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", filePath, err)
		}
	}
	p := &Project{Plugins: slices.Clone(StandardPlugins)}
	for _, i := range f.Ignore {
		p.Ignore = append(p.Ignore, path.Clean(filepath.ToSlash(i)))
	}
	listed := make(map[string]struct{}, len(f.Plugins))
	for i, c := range f.Plugins {
		c.Name = strings.TrimSpace(c.Name)
		if err := checkPlugin(c, listed); err != nil {
			return nil, fmt.Errorf("%s: plugin %d: %w", filePath, i, err)
		}
		listed[c.Name] = struct{}{}
		if c.Source != "" {
			c.Source = filepath.Clean(filepath.FromSlash(c.Source))
			c.Bundle = filepath.Clean(filepath.FromSlash(c.Bundle))
		}
		j := slices.IndexFunc(p.Plugins, func(s Plugin) bool { return s.Name == c.Name })
		if j < 0 {
			p.Plugins = append(p.Plugins, c)
			continue
		}
		// The project file overrides what it sets of the standard plugin.
		s := &p.Plugins[j]
		if c.Command != nil {
			s.Command = c.Command
		}
		if c.Extensions != nil {
			s.Extensions = c.Extensions
		}
		s.Source, s.Bundle = c.Source, c.Bundle
	}
	return p, nil
}

// checkPlugin returns an error if c, a plugin of the project file, is invalid.
// listed holds the names of the plugins before it.
func checkPlugin(c Plugin, listed map[string]struct{}) error {
	if c.Name == "" {
		return ErrPluginNameEmpty
	}
	if _, ok := listed[c.Name]; ok {
		return fmt.Errorf("%w: %s", ErrPluginNameTaken, c.Name)
	}
	if (c.Source == "") != (c.Bundle == "") {
		return fmt.Errorf("%w: %s", ErrPluginSourceBundle, c.Name)
	}
	standard := slices.ContainsFunc(StandardPlugins,
		func(s Plugin) bool { return s.Name == c.Name })
	if !standard && len(c.Extensions) == 0 && c.Source == "" {
		return fmt.Errorf("%w: %s", ErrPluginNoExtensions, c.Name)
	}
	return nil
}
