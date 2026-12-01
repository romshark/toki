// Package typescript is the Toki plugin of TypeScript. It finds the TIKs of the
// source code with the type checker of TypeScript 7 and generates a bundle
// of TypeScript modules: a runtime, whose types check the arguments of TIKs as
// the source code is written, and a module of each catalog, which a reader
// imports on demand.
package typescript

import (
	"context"
	"io"

	"github.com/romshark/toki/plugin/pluginpb"
)

// Server serves the plugin.
type Server struct {
	pluginpb.UnimplementedPluginServiceServer

	// Stderr receives the warnings of the plugin.
	Stderr io.Writer
}

func (s *Server) Discover(
	_ context.Context, req *pluginpb.DiscoverRequest,
) (*pluginpb.DiscoverResponse, error) {
	return discover(req.ModuleDir, req.Files, s.Stderr)
}

func (s *Server) Analyze(
	ctx context.Context, req *pluginpb.AnalyzeRequest,
) (*pluginpb.AnalyzeResponse, error) {
	return analyze(ctx, req.SourceDir, req.BundleDir, s.Stderr)
}

func (s *Server) Generate(
	_ context.Context, req *pluginpb.GenerateRequest,
) (*pluginpb.GenerateResponse, error) {
	return &pluginpb.GenerateResponse{
		Files: generate(req, importExtension(req.SourceDir, s.Stderr)),
	}, nil
}

// importExtension returns the extension of the paths that the modules of the source
// code in dir import each other with: ".ts" if its configuration allows it, else ".js".
func importExtension(dir string, stderr io.Writer) string {
	config, err := loadConfig(dir, newHost(dir), stderr)
	if err != nil || !config.CompilerOptions().GetAllowImportingTsExtensions() {
		return ".js"
	}
	return ".ts"
}
