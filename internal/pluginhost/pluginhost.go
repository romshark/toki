// Package pluginhost runs the plugins of a module, which provide Toki with support
// for programming languages other than Go, over the protocol of package [pluginpb].
package pluginhost

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/pipeconn"
	"github.com/romshark/toki/plugin"
	"github.com/romshark/toki/plugin/pluginpb"
)

var (
	ErrPlugin    = errors.New("plugin")
	ErrHandshake = errors.New("plugin didn't start the protocol")

	// ErrBundleMissing is the error of Analyze for source code that imports
	// a bundle that doesn't exist yet.
	ErrBundleMissing = errors.New("plugin bundle doesn't exist")
)

// ExitTimeout is how long a plugin gets to exit after Toki closes its standard
// input before Toki kills it.
var ExitTimeout = 10 * time.Second

// Project is source code that a plugin localizes, with a bundle of its own.
type Project struct {
	Plugin config.Plugin

	// Source and Bundle are the directories of the source code and of the bundle,
	// relative to the module root.
	Source, Bundle string
}

// Discover runs plugin p of the module in modDir and returns the projects that
// files, the absolute paths of the files with the extensions of p, belong to.
// The plugin writes its logs to stderr.
func Discover(
	ctx context.Context, modDir string, p config.Plugin, files []string,
	stderr io.Writer,
) (res *pluginpb.DiscoverResponse, err error) {
	if modDir, err = filepath.Abs(modDir); err != nil {
		return nil, err
	}
	err = run(modDir, p, stderr, func(c pluginpb.PluginServiceClient) error {
		res, err = c.Discover(ctx, &pluginpb.DiscoverRequest{
			ModuleDir: modDir, Files: files,
		})
		return err
	})
	return res, err
}

// Analyze runs the plugin of project p of the module in modDir and returns the
// texts of the source code of p. It returns [ErrBundleMissing] for source code
// that imports its bundle before it exists. The plugin writes its logs to stderr.
func Analyze(
	ctx context.Context, modDir string, p Project, stderr io.Writer,
) (res *pluginpb.AnalyzeResponse, err error) {
	if modDir, err = filepath.Abs(modDir); err != nil {
		return nil, err
	}
	err = run(modDir, p.Plugin, stderr, func(c pluginpb.PluginServiceClient) error {
		res, err = c.Analyze(ctx, &pluginpb.AnalyzeRequest{
			SourceDir: filepath.Join(modDir, p.Source),
			BundleDir: filepath.Join(modDir, p.Bundle),
		})
		return err
	})
	return res, err
}

// Generate runs the plugin of project p of the module in modDir and returns the
// files of the bundle of p for req, whose directories it sets. The plugin writes
// its logs to stderr.
func Generate(
	ctx context.Context, modDir string, p Project, stderr io.Writer,
	req *pluginpb.GenerateRequest,
) (res *pluginpb.GenerateResponse, err error) {
	if modDir, err = filepath.Abs(modDir); err != nil {
		return nil, err
	}
	req.SourceDir = filepath.Join(modDir, p.Source)
	req.BundleDir = filepath.Join(modDir, p.Bundle)
	err = run(modDir, p.Plugin, stderr, func(c pluginpb.PluginServiceClient) error {
		res, err = c.Generate(ctx, req)
		return err
	})
	return res, err
}

// run starts plugin p in modDir, calls call with its client and stops it.
func run(
	modDir string, p config.Plugin, stderr io.Writer,
	call func(pluginpb.PluginServiceClient) error,
) error {
	err := runProcess(modDir, p.Executable(), stderr, call)
	if err != nil {
		return fmt.Errorf("%w %s: %w", ErrPlugin, p.Name, err)
	}
	return nil
}

func runProcess(
	dir string, command []string, stderr io.Writer,
	call func(pluginpb.PluginServiceClient) error,
) error {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	// The plugin exits when its standard input closes.
	// Wait closes the pipes, which is why it follows all reads.
	wait := func() error {
		_ = stdin.Close()
		timer := time.AfterFunc(ExitTimeout, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		return cmd.Wait()
	}

	r := bufio.NewReader(stdout)
	line, err := r.ReadString('\n')
	if strings.TrimSuffix(line, "\n") != plugin.Handshake {
		if err == nil || errors.Is(err, io.EOF) {
			err = fmt.Errorf("%w: it wrote %q", ErrHandshake, line)
		}
		if waitErr := wait(); waitErr != nil {
			err = fmt.Errorf("%w: %w", err, waitErr)
		}
		return err
	}

	conn := pipeconn.New(r, stdin, stdin.Close)
	cc, err := grpc.NewClient("passthrough:///plugin",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return conn, nil
		}),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(plugin.MaxMessageSize),
			grpc.MaxCallSendMsgSize(plugin.MaxMessageSize),
		),
	)
	if err != nil {
		_ = wait()
		return err
	}
	err = call(pluginpb.NewPluginServiceClient(cc))
	_ = cc.Close()
	waitErr := wait()
	if err != nil {
		return rpcError(err)
	}
	if waitErr != nil {
		return fmt.Errorf("exiting: %w", waitErr)
	}
	return nil
}

// rpcError returns the message of err, the error of a call. An error that the plugin
// returned has the code Unknown, which the message leaves out.
// The code FailedPrecondition is [ErrBundleMissing].
func rpcError(err error) error {
	s, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch s.Code() {
	case codes.Unknown:
		return errors.New(s.Message())
	case codes.FailedPrecondition:
		return fmt.Errorf("%w: %s", ErrBundleMissing, s.Message())
	}
	return fmt.Errorf("%s: %s", s.Code(), s.Message())
}
