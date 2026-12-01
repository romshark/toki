package pluginhost_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/pluginhost"
	"github.com/romshark/toki/plugin"
	"github.com/romshark/toki/plugin/pluginpb"
)

// envFakePlugin makes the test binary serve fakePlugin instead of running tests.
const envFakePlugin = "TOKI_TEST_FAKE_PLUGIN"

func TestMain(m *testing.M) {
	switch os.Getenv(envFakePlugin) {
	case "serve":
		if err := plugin.Serve(fakePlugin{}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "no-handshake":
		fmt.Println("hello")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakePlugin struct {
	pluginpb.UnimplementedPluginServiceServer
}

// Discover makes the directory of each file a project
// with the bundle in its subdirectory bundle.
func (fakePlugin) Discover(
	_ context.Context, req *pluginpb.DiscoverRequest,
) (*pluginpb.DiscoverResponse, error) {
	res := &pluginpb.DiscoverResponse{Warnings: []string{"a warning"}}
	seen := make(map[string]bool)
	for _, f := range req.Files {
		dir := filepath.Dir(f)
		if !seen[dir] {
			seen[dir] = true
			res.Projects = append(res.Projects, &pluginpb.Project{
				SourceDir: dir, BundleDir: filepath.Join(dir, "bundle"),
			})
		}
	}
	return res, nil
}

func (fakePlugin) Analyze(
	_ context.Context, req *pluginpb.AnalyzeRequest,
) (*pluginpb.AnalyzeResponse, error) {
	// Prints must not corrupt the protocol.
	fmt.Println("analyzing")
	if filepath.Base(req.SourceDir) == "nobundle" {
		return nil, status.Error(codes.FailedPrecondition, "no bundle")
	}
	return &pluginpb.AnalyzeResponse{
		Texts: []*pluginpb.Text{{
			Tik: "Hello {text}",
			Position: &pluginpb.Position{
				File: filepath.Join(req.SourceDir, "a.ts"), Line: 1, Column: 2,
			},
			Comments: []string{"A greeting."},
		}},
		FilesTraversed: 1,
	}, nil
}

func (fakePlugin) Generate(
	_ context.Context, req *pluginpb.GenerateRequest,
) (*pluginpb.GenerateResponse, error) {
	if req.DefaultLocale == "" {
		return nil, errors.New("no default locale")
	}
	return &pluginpb.GenerateResponse{Files: []*pluginpb.File{{
		Path: "bundle.txt", Content: []byte(req.BundleDir + " " + req.DefaultLocale),
	}}}, nil
}

func fakePluginConfig() config.Plugin {
	return config.Plugin{
		Name: "fake", Extensions: []string{".fk"}, Command: []string{os.Args[0]},
	}
}

func fakeProject() pluginhost.Project {
	return pluginhost.Project{Plugin: fakePluginConfig(), Source: "src", Bundle: "bundle"}
}

func TestAnalyzeGenerate(t *testing.T) {
	t.Setenv(envFakePlugin, "serve")
	dir := t.TempDir()

	res, err := pluginhost.Analyze(t.Context(), dir, fakeProject(), os.Stderr)
	require.NoError(t, err)
	require.Len(t, res.Texts, 1)
	require.Equal(t, "Hello {text}", res.Texts[0].Tik)
	require.Equal(t, filepath.Join(dir, "src", "a.ts"), res.Texts[0].Position.File)
	require.Equal(t, []string{"A greeting."}, res.Texts[0].Comments)

	gen, err := pluginhost.Generate(t.Context(), dir, fakeProject(), os.Stderr,
		&pluginpb.GenerateRequest{DefaultLocale: "en"})
	require.NoError(t, err)
	require.Len(t, gen.Files, 1)
	require.Equal(t, filepath.Join(dir, "bundle")+" en", string(gen.Files[0].Content))
}

func TestAnalyzeBundleMissing(t *testing.T) {
	t.Setenv(envFakePlugin, "serve")
	p := fakeProject()
	p.Source = "nobundle"
	_, err := pluginhost.Analyze(t.Context(), t.TempDir(), p, os.Stderr)
	require.ErrorIs(t, err, pluginhost.ErrBundleMissing)
}

func TestPluginError(t *testing.T) {
	t.Setenv(envFakePlugin, "serve")
	_, err := pluginhost.Generate(t.Context(), t.TempDir(), fakeProject(), os.Stderr,
		new(pluginpb.GenerateRequest))
	require.ErrorIs(t, err, pluginhost.ErrPlugin)
	require.EqualError(t, err, "plugin fake: no default locale")
}

func TestHandshakeError(t *testing.T) {
	t.Setenv(envFakePlugin, "no-handshake")
	_, err := pluginhost.Analyze(t.Context(), t.TempDir(), fakeProject(), os.Stderr)
	require.ErrorIs(t, err, pluginhost.ErrHandshake)
}

func TestExecutableNotFound(t *testing.T) {
	p := pluginhost.Project{Plugin: config.Plugin{Name: "doesnotexist"}, Bundle: "b"}
	_, err := pluginhost.Analyze(t.Context(), t.TempDir(), p, os.Stderr)
	require.ErrorIs(t, err, pluginhost.ErrPlugin)
	require.ErrorContains(t, err, "toki-plugin-doesnotexist")
}

// writeFiles writes an empty file at each of paths in dir.
func writeFiles(t *testing.T, dir string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		p = filepath.Join(dir, filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, nil, 0o644))
	}
}

func TestResolve(t *testing.T) {
	t.Setenv(envFakePlugin, "serve")
	dir := t.TempDir()
	writeFiles(t, dir,
		"go.mod", "main.go", "view.templ",
		"app/a.fk", "app/b.fk", "app/eslint.config.js", "lib/c.fk",
		"scripts/release.py", "scripts/b.py", "native/engine.cpp",
		// Left out.
		".hidden/x.py", "_old/x.py", "testdata/x.py", "vendor/x.py",
		"app/node_modules/x.py", "nested/go.mod", "nested/x.py",
		"generated/x.py", "generated.py",
	)
	project := &config.Project{
		Plugins: []config.Plugin{fakePluginConfig()},
		Ignore:  []string{"generated", "generated.py"},
	}
	r, err := pluginhost.Resolve(t.Context(), dir, "tokibundle", project, os.Stderr)
	require.NoError(t, err)

	fake := fakePluginConfig()
	require.Equal(t, []pluginhost.Project{
		{Plugin: fake, Source: "app", Bundle: filepath.Join("app", "bundle")},
		{Plugin: fake, Source: "lib", Bundle: filepath.Join("lib", "bundle")},
	}, r.Projects)
	// Files in the directory of a project belong to it, as app/eslint.config.js.
	require.Equal(t, []pluginhost.Unsupported{
		{Language: "Python", Files: []string{"scripts/b.py", "scripts/release.py"}},
		{Language: "C++", Files: []string{"native/engine.cpp"}},
	}, r.Unsupported)
	require.Equal(t,
		[]pluginhost.Warning{{Plugin: "fake", Message: "a warning"}}, r.Warnings)
}

func TestResolveExplicitProject(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "go.mod", "web/a.fk")
	p := fakePluginConfig()
	p.Command = []string{"doesnotexist"} // The explicit project needs no discovery.
	p.Source, p.Bundle = "web", filepath.Join("web", "tokibundle")
	project := &config.Project{Plugins: []config.Plugin{p}}
	r, err := pluginhost.Resolve(t.Context(), dir, "tokibundle", project, os.Stderr)
	require.NoError(t, err)
	require.Equal(t, []pluginhost.Project{
		{Plugin: p, Source: "web", Bundle: filepath.Join("web", "tokibundle")},
	}, r.Projects)
}

func TestResolveNotInstalled(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "go.mod", "web/a.fk")
	p := fakePluginConfig()
	p.Command, p.Install = []string{"doesnotexist"}, "go install example.com/fake"
	project := &config.Project{Plugins: []config.Plugin{p}}
	_, err := pluginhost.Resolve(t.Context(), dir, "tokibundle", project, os.Stderr)
	require.ErrorIs(t, err, pluginhost.ErrNotInstalled)
	require.ErrorContains(t, err, "go install example.com/fake")
}

func TestResolveBundles(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, "go.mod")
	resolve := func(bundles ...string) error {
		var project config.Project
		for i, b := range bundles {
			p := fakePluginConfig()
			p.Name = fmt.Sprintf("fake%d", i)
			p.Source, p.Bundle = ".", filepath.FromSlash(b)
			project.Plugins = append(project.Plugins, p)
		}
		_, err := pluginhost.Resolve(t.Context(), dir, "tokibundle", &project, os.Stderr)
		return err
	}
	require.NoError(t, resolve("web/tokibundle", "app/tokibundle"))
	require.ErrorIs(t, resolve("web/b", "web/b"), pluginhost.ErrBundleTaken)
	require.ErrorIs(t, resolve("tokibundle"), pluginhost.ErrBundleInGoBundle)
	require.ErrorIs(t, resolve("tokibundle/ts"), pluginhost.ErrBundleInGoBundle)
}
