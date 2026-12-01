package typescript

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/romshark/toki/plugin/pluginpb"
)

// DirBundle is the name of the directory of a bundle.
const DirBundle = "tokibundle"

// discover returns the projects of files, the TypeScript files of the module in
// moduleDir: the directories of the nearest tsconfig.json of each file.
// It writes warnings about the configurations to stderr.
func discover(
	moduleDir string, files []string, stderr io.Writer,
) (*pluginpb.DiscoverResponse, error) {
	hasConfig := make(map[string]bool) // By directory.
	configIn := func(dir string) bool {
		has, ok := hasConfig[dir]
		if !ok {
			_, err := os.Stat(filepath.Join(dir, FileConfig))
			has = err == nil
			hasConfig[dir] = has
		}
		return has
	}
	projects := make(map[string]struct{})
	var orphans []string
	for _, f := range files {
		for dir := filepath.Dir(f); ; dir = filepath.Dir(dir) {
			if configIn(dir) {
				projects[dir] = struct{}{}
				break
			}
			if dir == moduleDir || dir == filepath.Dir(dir) {
				orphans = append(orphans, f)
				break
			}
		}
	}
	res := new(pluginpb.DiscoverResponse)
	for _, dir := range slices.Sorted(maps.Keys(projects)) {
		root, err := sourceRoot(dir, stderr)
		if err != nil {
			return nil, err
		}
		res.Projects = append(res.Projects, &pluginpb.Project{
			SourceDir: dir, BundleDir: filepath.Join(root, DirBundle),
		})
	}
	if len(orphans) > 0 {
		rel, _ := filepath.Rel(moduleDir, orphans[0])
		subject := rel + " belongs"
		if len(orphans) > 1 {
			subject = fmt.Sprintf("%s and %d more files belong", rel, len(orphans)-1)
		}
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"%s to no project: no %s is in the directories above", subject, FileConfig))
	}
	return res, nil
}

// sourceRoot returns the directory that holds the source files of the project
// in dir: its rootDir, or else the common directory of its input files, which
// TypeScript takes as the rootDir. In it, the bundle leaves the layout of the
// output alone.
func sourceRoot(dir string, stderr io.Writer) (string, error) {
	config, err := loadConfig(dir, newHost(dir), stderr)
	if err != nil {
		return "", err
	}
	if root := config.CompilerOptions().RootDir; root != "" {
		return filepath.FromSlash(root), nil
	}
	var common []string
	for _, f := range config.FileNames() {
		if strings.HasSuffix(f, ".d.ts") || strings.Contains(f, "/node_modules/") {
			continue
		}
		parts := strings.Split(path.Dir(f), "/")
		if common == nil {
			common = parts
			continue
		}
		n := 0
		for n < len(common) && n < len(parts) && common[n] == parts[n] {
			n++
		}
		common = common[:n]
	}
	if len(common) == 0 {
		return dir, nil
	}
	return filepath.FromSlash(strings.Join(common, "/")), nil
}
