package editor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/datapages"
	"github.com/romshark/datapages/modules/messaging"
	"github.com/romshark/datapages/modules/messaging/inmem"
	"github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/editor/app/datapagesgen"
	"github.com/romshark/toki/editor/app/datapagesgen/assets"
	"github.com/romshark/toki/editor/indexdb"
	tokisqinn "github.com/romshark/toki/editor/sqinn"
	"github.com/romshark/toki/internal/codeparse"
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

// CleanGeneratedFunc deletes stale generated Go files and creates a minimal bundle.
type CleanGeneratedFunc func(bundlePkgPath string, defaultLocale locale.Tag) error

// GenerateBundleFunc generates Go code from a scan.
type GenerateBundleFunc func(bundlePkgPath string, scan *codeparse.Scan) error

// ApplyChangesAndBuildFunc persists the supplied ARB edits and regenerates
// the Go bundle, returning the post-build scan.
type ApplyChangesAndBuildFunc func(
	env []string, modDir, bundlePkgPath string, defaultLocale locale.Tag,
	edits []app.BundleEdit,
) (*codeparse.Scan, error)

// RepairBundleFunc fixes corrupt native-locale entries by regenerating them
// from TIK source. Returns the number of messages repaired (0 if the bundle
// is already consistent).
type RepairBundleFunc func(env []string, modDir, bundlePkgPath string) (int, error)

// RegenerateBundleFunc runs `toki generate` programmatically — adds missing
// native ARB entries and regenerates the Go bundle.
type RegenerateBundleFunc func(env []string, modDir, bundlePkgPath string) error

// Setup creates the App and datapages Server for the given directory.
func Setup(
	dir, bundlePkgPath, version string, env []string,
	cleanGenerated CleanGeneratedFunc,
	generateBundle GenerateBundleFunc,
	applyChangesAndBuild ApplyChangesAndBuildFunc,
	repairBundle RepairBundleFunc,
	regenerateBundle RegenerateBundleFunc,
) (*app.App, datapages.Server, error) {
	// Extract the custom sqinn binary (built with FTS5 support).
	sqinnPath, err := tokisqinn.Path()
	if err != nil {
		log.Warn("custom sqinn not available, using default", err)
	}

	// Open or create the index database.
	var db *indexdb.DB
	if dir != "" {
		dbPath := filepath.Join(dir, ".toki", "index.db")
		var err error
		db, err = indexdb.Open(dbPath, sqinnPath)
		if err != nil {
			log.Error("opening index database", err)
		}
	}

	a := app.NewApp(dir, bundlePkgPath, env, db)
	a.Version = version
	a.SqinnPath = sqinnPath
	a.CleanGenerated = cleanGenerated
	a.GenerateGoBundle = generateBundle
	a.ApplyChangesAndBuild = applyChangesAndBuild
	a.RepairBundle = repairBundle
	a.RegenerateBundle = regenerateBundle

	// Start initialization asynchronously so the server can show
	// a loading screen while the index DB is being rebuilt.
	a.SetLoading(true)
	go func() {
		defer a.SetLoading(false)
		_ = a.TryInit()
	}()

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

// RunServer starts the HTTP server on the given address and blocks until interrupted.
func RunServer(s datapages.Server, host string) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	err := s.ListenAndServe(ctx, host)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("listening and serving HTTP", err)
		return 1
	}
	return 0
}
