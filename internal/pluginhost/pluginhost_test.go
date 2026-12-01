package pluginhost_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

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
	pluginpb.UnimplementedPluginServer
}

func (fakePlugin) Analyze(
	_ context.Context, req *pluginpb.AnalyzeRequest,
) (*pluginpb.AnalyzeResponse, error) {
	// Prints must not corrupt the protocol.
	fmt.Println("analyzing")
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

func fakeConfig() config.Plugin {
	return config.Plugin{
		Name: "fake", Source: "src", Bundle: "bundle", Command: []string{os.Args[0]},
	}
}

func TestAnalyzeGenerate(t *testing.T) {
	t.Setenv(envFakePlugin, "serve")
	dir := t.TempDir()

	res, err := pluginhost.Analyze(t.Context(), dir, fakeConfig(), os.Stderr)
	require.NoError(t, err)
	require.Len(t, res.Texts, 1)
	require.Equal(t, "Hello {text}", res.Texts[0].Tik)
	require.Equal(t, filepath.Join(dir, "src", "a.ts"), res.Texts[0].Position.File)
	require.Equal(t, []string{"A greeting."}, res.Texts[0].Comments)

	gen, err := pluginhost.Generate(t.Context(), dir, fakeConfig(), os.Stderr,
		&pluginpb.GenerateRequest{DefaultLocale: "en"})
	require.NoError(t, err)
	require.Len(t, gen.Files, 1)
	require.Equal(t, filepath.Join(dir, "bundle")+" en", string(gen.Files[0].Content))
}

func TestPluginError(t *testing.T) {
	t.Setenv(envFakePlugin, "serve")
	_, err := pluginhost.Generate(t.Context(), t.TempDir(), fakeConfig(), os.Stderr,
		new(pluginpb.GenerateRequest))
	require.ErrorIs(t, err, pluginhost.ErrPlugin)
	require.EqualError(t, err, "plugin fake: no default locale")
}

func TestHandshakeError(t *testing.T) {
	t.Setenv(envFakePlugin, "no-handshake")
	_, err := pluginhost.Analyze(t.Context(), t.TempDir(), fakeConfig(), os.Stderr)
	require.ErrorIs(t, err, pluginhost.ErrHandshake)
}

func TestExecutableNotFound(t *testing.T) {
	p := config.Plugin{Name: "doesnotexist", Bundle: "b"}
	_, err := pluginhost.Analyze(t.Context(), t.TempDir(), p, os.Stderr)
	require.ErrorIs(t, err, pluginhost.ErrPlugin)
	require.ErrorContains(t, err, "toki-plugin-doesnotexist")
}
