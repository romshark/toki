package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/romshark/datapages"

	"github.com/romshark/toki/editor/app/template"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
)

// pause runs a function once calls to [pause.restart] pause for delay.
// The App lock guards it.
type pause struct {
	delay time.Duration
	last  time.Time   // Last restart.
	timer *time.Timer // Nil when idle.
}

// restart runs f after delay, counted from the last restart.
// f must check [pause.over] first.
func (p *pause) restart(f func()) {
	p.last = time.Now()
	if p.timer == nil {
		p.timer = time.AfterFunc(p.delay, f)
	}
}

// over reports whether the pause is over. If not, it waits for the rest.
func (p *pause) over() bool {
	if wait := p.delay - time.Since(p.last); wait > 0 {
		p.timer.Reset(wait)
		return false
	}
	p.timer = nil
	return true
}

func (p *pause) stop() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

// save writes the edits into the catalogs and schedules a build,
// which reports to the tabs through updated.
func (a *App) save(updated datapages.Dispatcher[EventUpdated]) {
	a.lock.Lock()
	defer a.lock.Unlock()
	a.notify = updated
	unwritten := len(a.unwritten)
	_ = a.writeEditsLocked() // Failures show in the navbar.
	if len(a.unwritten) < unwritten {
		a.scheduleBuildLocked()
	}
}

func (a *App) scheduleBuildLocked() {
	a.buildPause.restart(a.buildBundle)
}

// buildBundle regenerates the Go bundle from the catalogs.
func (a *App) buildBundle() {
	a.lock.Lock()
	if a.closed || !a.buildPause.over() || a.dir == "" || a.BuildBundle == nil {
		a.lock.Unlock()
		return
	}
	env, dir, bundlePkgPath := a.env, a.dir, a.bundlePkgPath
	a.builds.Add(1)
	a.lock.Unlock()
	defer a.builds.Done()

	err := a.runBuild(env, dir, bundlePkgPath)

	a.lock.Lock()
	if a.dir != dir {
		a.lock.Unlock()
		return // The user opened another project.
	}
	buildErr := ""
	if err != nil {
		buildErr = err.Error()
	}
	changed := buildErr != a.buildErr
	a.buildErr = buildErr
	notify := a.notify
	a.lock.Unlock()
	// Dispatch without a.lock, which the tabs take to render.
	if changed && notify != nil {
		// The request that gave the dispatcher is over.
		_ = notify.DispatchCtx(context.Background(), EventUpdated{})
	}
}

// runBuild calls a.BuildBundle, turning a panic, which would end the editor,
// into an error.
func (a *App) runBuild(env []string, dir, bundlePkgPath string) (err error) {
	a.buildLock.Lock()
	defer a.buildLock.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return a.BuildBundle(env, dir, bundlePkgPath)
}

// Close writes pending edits, stops scheduling and waits for running builds.
func (a *App) Close() error {
	a.lock.Lock()
	a.closed = true
	a.buildPause.stop()
	err := a.writeEditsLocked()
	a.lock.Unlock()
	a.builds.Wait()
	return err
}

func (a *App) saveStatusLocked() template.SaveStatus {
	return template.SaveStatus{WriteErr: a.writeErr, BuildErr: a.buildErr}
}

// writeEditsLocked writes a.unwritten into the catalogs.
// Messages it fails to write stay for the next try.
func (a *App) writeEditsLocked() error {
	if len(a.unwritten) == 0 {
		return nil
	}
	byLocale := make(map[string][]*template.ICUMessage)
	for m := range a.unwritten {
		byLocale[m.Catalog.Locale] = append(byLocale[m.Catalog.Locale], m)
	}
	var errs []error
	for locale, msgs := range byLocale {
		if err := writeCatalogEdits(a.catalogPaths[locale], msgs); err != nil {
			errs = append(errs, fmt.Errorf("writing catalog %s: %w", locale, err))
			continue
		}
		for _, m := range msgs {
			delete(a.unwritten, m)
		}
	}
	err := errors.Join(errs...)
	a.writeErr = ""
	if err != nil {
		a.writeErr = err.Error()
	}
	return err
}

// writeCatalogEdits writes msgs into the .arb file at path,
// drafts as [codeparse.AttrDraft].
func writeCatalogEdits(path string, msgs []*template.ICUMessage) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	file, err := arb.NewDecoder().Decode(bytes.NewReader(content))
	if err != nil {
		return err
	}
	for _, m := range msgs {
		msg := file.Messages[m.ID]
		if m.Draft() {
			codeparse.SetDraft(&msg, m.Message)
		} else {
			codeparse.ClearDraft(&msg)
			msg.ICUMessage = m.Message
			if m.Message != "" {
				codeparse.ClearPrevious(&msg)
			} else if m.PreviousMessage != "" {
				// An earlier write may have removed it.
				codeparse.SetPrevious(&msg, m.PreviousSource, m.PreviousMessage)
			}
		}
		file.Messages[m.ID] = msg
	}
	var buf bytes.Buffer
	if err := arb.Encode(&buf, file, "\t"); err != nil {
		return err
	}
	return writeFileAtomic(path, buf.Bytes())
}

// writeFileAtomic replaces the file at path with data, keeping its permissions.
func writeFileAtomic(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	// Hidden, and not an .arb file to the catalog scan.
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
