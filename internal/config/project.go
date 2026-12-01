package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
)

// ProjectFileName is the name of the file in the module root that configures
// the plugins of the module.
const ProjectFileName = "toki.yml"

var (
	ErrPluginNameEmpty   = errors.New("plugin name must not be empty")
	ErrPluginBundleEmpty = errors.New("plugin bundle must not be empty")
	ErrPluginBundleTaken = errors.New("plugin bundle is the bundle of another plugin")

	ErrPluginBundleInGoBundle = errors.New(
		"plugin bundle must not be in the Go bundle package")
)

// Project configures Toki for a module.
type Project struct {
	// Plugins lists the plugins, which provide support for programming languages
	// other than Go.
	Plugins []Plugin `yaml:"plugins"`
}

// Plugin configures a plugin, the process that finds the TIKs of the source code
// in a language other than Go and generates its bundle.
type Plugin struct {
	// Name is the name of the plugin, as typescript.
	Name string `yaml:"name"`

	// Source is the directory of the source code, relative to the module root.
	// It defaults to the module root.
	Source string `yaml:"source"`

	// Bundle is the directory of the bundle, relative to the module root.
	Bundle string `yaml:"bundle"`

	// Command runs the plugin in the module root. It defaults to
	// toki-plugin-<name>, which the PATH holds.
	Command []string `yaml:"command"`
}

// CheckBundle returns an error if the bundle of p is or is in the Go bundle
// package at goBundle, relative to the module root.
// Their generated files would replace each other's.
func (p Plugin) CheckBundle(goBundle string) error {
	rel, err := filepath.Rel(filepath.Clean(goBundle), p.Bundle)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	return fmt.Errorf("%w: plugin %s: %s", ErrPluginBundleInGoBundle, p.Name, p.Bundle)
}

// Executable returns the command that runs p.
func (p Plugin) Executable() []string {
	if len(p.Command) > 0 {
		return p.Command
	}
	return []string{"toki-plugin-" + p.Name}
}

// ReadProject reads the project file of the module in modDir.
// A module without one has no plugins.
func ReadProject(modDir string) (*Project, error) {
	path := filepath.Join(modDir, ProjectFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return new(Project), nil
	}
	if err != nil {
		return nil, err
	}
	var p Project
	err = yaml.UnmarshalWithOptions(data, &p, yaml.DisallowUnknownField())
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	bundles := make(map[string]struct{}, len(p.Plugins))
	for i := range p.Plugins {
		pl := &p.Plugins[i]
		pl.Name = strings.TrimSpace(pl.Name)
		if pl.Name == "" {
			return nil, fmt.Errorf("%s: plugin %d: %w", path, i, ErrPluginNameEmpty)
		}
		if strings.TrimSpace(pl.Bundle) == "" {
			return nil, fmt.Errorf("%s: plugin %s: %w",
				path, pl.Name, ErrPluginBundleEmpty)
		}
		pl.Source = filepath.Clean(filepath.FromSlash(pl.Source))
		pl.Bundle = filepath.Clean(filepath.FromSlash(pl.Bundle))
		if _, ok := bundles[pl.Bundle]; ok {
			return nil, fmt.Errorf("%s: plugin %s: %w: %s",
				path, pl.Name, ErrPluginBundleTaken, pl.Bundle)
		}
		bundles[pl.Bundle] = struct{}{}
	}
	return &p, nil
}
