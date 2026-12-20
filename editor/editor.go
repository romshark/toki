package editor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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

// BuildBundleFunc regenerates the Go bundle from the catalogs.
type BuildBundleFunc func(env []string, modDir, bundlePkgPath string) error

// RepairBundleFunc fixes corrupt native-locale entries by regenerating them
// from TIK source. Returns the number of messages repaired
// (0 if the bundle is already consistent).
type RepairBundleFunc func(env []string, modDir, bundlePkgPath string) (int, error)

// RegenerateBundleFunc runs `toki generate` programmatically — adds missing
// native ARB entries and regenerates the Go bundle.
type RegenerateBundleFunc func(env []string, modDir, bundlePkgPath string) error

// Setup creates the App and datapages Server for the given directory.
func Setup(
	dir, bundlePkgPath, version string, env []string,
	buildBundle BuildBundleFunc,
	repairBundle RepairBundleFunc,
	regenerateBundle RegenerateBundleFunc,
) (*app.App, datapages.Server, error) {
	a := app.NewApp(dir, bundlePkgPath, env)
	a.Version = version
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
		datapages.WithMiddleware(noBFCache),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("creating server: %w", err)
	}
	return a, s, nil
}

// Listen serves s on host until ctx is done. Once s accepts connections,
// it returns the address s bound, as 127.0.0.1:52417 for 127.0.0.1:0,
// and a channel that receives the error of ListenAndServe.
// ListenAndServe binds before it serves and reports the bound address through Addr.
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
// Once s accepts connections, it calls listening with the address s bound.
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
