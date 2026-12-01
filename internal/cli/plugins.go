package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/language"

	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/pluginhost"
	"github.com/romshark/toki/plugin"
	"github.com/romshark/toki/plugin/pluginpb"
)

var ErrPluginFilePath = errors.New("plugin file path must be relative and local")

// bootstrapPluginBundles writes an empty bundle for each plugin of the module in
// modDir whose bundle has no generated files yet, which lets the source code
// import it before the plugin analyzes the source code. goBundle is the path
// of the Go bundle package relative to modDir. The plugins write their logs
// to stderr.
func bootstrapPluginBundles(
	stderr io.Writer, modDir, goBundle string, defaultLocale language.Tag,
	headTxt []string,
) error {
	project, err := config.ReadProject(modDir)
	if err != nil {
		return err
	}
	for _, p := range project.Plugins {
		if err := p.CheckBundle(goBundle); err != nil {
			return err
		}
		dir := filepath.Join(modDir, p.Bundle)
		has, err := hasGeneratedFiles(dir)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		res, err := pluginhost.Generate(context.Background(), modDir, p, stderr,
			&pluginpb.GenerateRequest{
				TokiVersion:   Version,
				DefaultLocale: defaultLocale.String(),
				Header:        headTxt,
			})
		if err != nil {
			return err
		}
		if err := writePluginBundle(dir, res.Files); err != nil {
			return fmt.Errorf("plugin %s: %w", p.Name, err)
		}
	}
	return nil
}

// generatePluginBundles writes the bundle of each plugin of scan.
// The plugins write their logs to stderr.
func generatePluginBundles(
	stderr io.Writer, scan *codeparse.Scan, headTxt []string,
) error {
	for _, ps := range scan.Plugins {
		req, err := pluginGenerateRequest(scan, ps, headTxt)
		if err != nil {
			return fmt.Errorf("plugin %s: %w", ps.Plugin.Name, err)
		}
		res, err := pluginhost.Generate(
			context.Background(), ps.ModDir, ps.Plugin, stderr, req)
		if err != nil {
			return err
		}
		dir := filepath.Join(ps.ModDir, ps.Plugin.Bundle)
		if err := writePluginBundle(dir, res.Files); err != nil {
			return fmt.Errorf("plugin %s: %w", ps.Plugin.Name, err)
		}
	}
	return nil
}

// pluginGenerateRequest returns the request that generates the bundle of the
// plugin of ps: the messages of its texts in each catalog of scan.
func pluginGenerateRequest(
	scan *codeparse.Scan, ps codeparse.PluginScan, headTxt []string,
) (*pluginpb.GenerateRequest, error) {
	texts := make([]codeparse.Text, len(ps.IDs))
	for i, id := range ps.IDs {
		texts[i] = scan.Texts.At(scan.TextIndexByID.GetValue(id))
	}
	slices.SortFunc(texts, func(a, b codeparse.Text) int {
		return cmp.Compare(a.TIK.Raw, b.TIK.Raw)
	})
	req := &pluginpb.GenerateRequest{
		TokiVersion:   Version,
		DefaultLocale: scan.DefaultLocale.String(),
		Header:        headTxt,
	}
	for c := range scan.Catalogs.SeqRead() {
		catalog := &pluginpb.Catalog{
			Locale:   c.ARB.Locale.String(),
			Messages: make([]*pluginpb.Message, len(texts)),
		}
		for i, t := range texts {
			msg := c.ARB.Messages[t.IDHash]
			parts, err := pluginhost.Parts(msg.ICUMessage, msg.ICUMessageTokens)
			if err != nil {
				return nil, fmt.Errorf("message %s (%s): %w",
					t.IDHash, catalog.Locale, err)
			}
			catalog.Messages[i] = &pluginpb.Message{Tik: t.TIK.Raw, Parts: parts}
		}
		req.Catalogs = append(req.Catalogs, catalog)
	}
	slices.SortFunc(req.Catalogs, func(a, b *pluginpb.Catalog) int {
		return cmp.Compare(a.Locale, b.Locale)
	})
	return req, nil
}

// writePluginBundle writes files into dir and deletes the generated files
// in dir that files no longer holds. It leaves subdirectories alone, which may
// hold the bundles of other plugins.
func writePluginBundle(dir string, files []*pluginpb.File) error {
	paths := make(map[string]struct{}, len(files))
	for _, f := range files {
		p := filepath.FromSlash(f.Path)
		if !filepath.IsLocal(p) {
			return fmt.Errorf("%w: %q", ErrPluginFilePath, f.Path)
		}
		paths[filepath.Join(dir, p)] = struct{}{}
	}
	for path, err := range generatedFiles(dir) {
		if err != nil {
			return fmt.Errorf("deleting stale generated files: %w", err)
		}
		if _, ok := paths[path]; ok {
			continue
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("deleting stale generated files: %w", err)
		}
	}
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, f.Content, 0o644); err != nil {
			return fmt.Errorf("writing generated code: %w", err)
		}
	}
	return nil
}

// hasGeneratedFiles reports whether dir holds a file that Toki generated.
func hasGeneratedFiles(dir string) (bool, error) {
	for _, err := range generatedFiles(dir) {
		return true, err
	}
	return false, nil
}

// generatedFiles yields the path of each file in dir, but not in its subdirectories,
// that Toki generated. A dir that doesn't exist holds none.
func generatedFiles(dir string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			yield("", err)
			return
		}
		for _, e := range entries {
			if !e.Type().IsRegular() {
				continue
			}
			path := filepath.Join(dir, e.Name())
			generated, err := isGeneratedFile(path)
			if (generated || err != nil) && !yield(path, err) {
				return
			}
		}
	}
}

// isGeneratedFile reports whether the first line of the file at path holds
// [plugin.GeneratedMarker].
func isGeneratedFile(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return strings.Contains(line, plugin.GeneratedMarker), nil
}
