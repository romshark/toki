package editor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/romshark/datapages"
	"github.com/romshark/datapages/modules/messaging"
	"github.com/romshark/datapages/modules/messaging/inmem"
	"github.com/romshark/morpheus/neo"
	"github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/editor/app/datapagesgen"
	"github.com/romshark/toki/editor/app/datapagesgen/assets"
	"github.com/romshark/toki/internal/buildinfo"
	"github.com/romshark/toki/internal/log"
)

// noBFCache disables the browser's back/forward cache on HTML responses so
// back-nav re-requests fresh data. Static assets keep their normal caching.
func noBFCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, assets.URLPrefix) {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// hostCheck rejects requests for hosts that [allowedHost] denies,
// which blocks DNS rebinding.
func hostCheck(listen string) func(http.Handler) http.Handler {
	listenHost, _, _ := net.SplitHostPort(listen)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowedHost(r.Host, listenHost) {
				http.Error(w, "host not allowed", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// allowedHost reports whether host, the Host of a request, is an IP address,
// localhost, a subdomain of localhost or listenHost.
func allowedHost(host, listenHost string) bool {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.TrimSuffix(strings.ToLower(name), ".")
	return net.ParseIP(strings.Trim(name, "[]")) != nil ||
		name == "localhost" || strings.HasSuffix(name, ".localhost") ||
		name != "" && strings.EqualFold(name, listenHost)
}

// BuildBundleFunc regenerates the Go bundle from the catalogs.
type BuildBundleFunc func(env []string, modDir, bundlePkgPath string) error

// RepairBundleFunc fixes corrupt native-locale entries by regenerating them
// from TIK source. Returns the number of messages repaired
// (0 if the bundle is already consistent).
type RepairBundleFunc func(env []string, modDir, bundlePkgPath string) (int, error)

// RegenerateBundleFunc runs `toki generate` programmatically — adds missing
// native ARB entries and regenerates the Go bundle.
type RegenerateBundleFunc func(env []string, modDir, bundlePkgPath string) error

// Setup creates the App and datapages Server for the given directory,
// to be served on listen.
func Setup(
	dir, bundlePkgPath string, build buildinfo.Info, listen string, env []string,
	buildBundle BuildBundleFunc,
	repairBundle RepairBundleFunc,
	regenerateBundle RegenerateBundleFunc,
) (*app.App, datapages.Server, error) {
	a := app.NewApp(dir, bundlePkgPath, env)
	a.Build = build
	a.BuildBundle = buildBundle
	a.RepairBundle = repairBundle
	a.RegenerateBundle = regenerateBundle

	// Start initialization asynchronously so the server can show
	// a loading screen while it scans the module.
	a.SetLoading(true)
	go func() {
		defer a.SetLoading(false)
		_ = a.TryInit()
	}()

	// [neo.Icon] inlines the SVG of an icon instead of fetching it on the client.
	icons, err := fs.Sub(app.StaticFS, "static/icons")
	if err != nil {
		return nil, nil, fmt.Errorf("opening icons: %w", err)
	}
	neo.SetIconFS(icons)

	s, err := datapages.NewServer[
		app.App,
		datapages.DisableSessions,
		datapages.DisablePrometheus,
		datapagesgen.Server,
	](a, inmem.New(messaging.DefaultBrokerChanBuffer),
		datapages.WithAssets(app.StaticFS, false),
		// Self-hosted: the editor must work offline. It loads Datastar after
		// Morpheus, which data-bind on Morpheus elements needs.
		datapages.WithDatastarJS(assets.Path("datastar-morpheus.js")),
		datapages.WithMiddleware(hostCheck(listen), noBFCache),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("creating server: %w", err)
	}
	return a, s, nil
}

// Listen serves s on host until ctx is done. Once s accepts connections,
// it returns the bound address and a channel with the error of
// [datapages.Server.ListenAndServe].
func Listen(
	ctx context.Context, s datapages.Server, host string,
) (addr string, served <-chan error, err error) {
	serveErr := make(chan error, 1)
	go func() { serveErr <- s.ListenAndServe(ctx, host) }()

	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if addr := s.Addr(); addr != "" {
			return addr, serveErr, nil
		}
		select {
		case err := <-serveErr:
			return "", nil, err
		case <-tick.C:
		}
	}
}

// RunServer serves s on host until interrupted, then closes a.
// It calls listening with the bound address once s accepts connections.
func RunServer(
	a *app.App, s datapages.Server, host string, listening func(addr string),
) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	addr, served, err := Listen(ctx, s, host)
	if err == nil {
		listening(addr)
		err = <-served
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("listening and serving HTTP", err)
		return 1
	}
	if err := a.Close(); err != nil {
		log.Error("writing edits", err)
		return 1
	}
	return 0
}
