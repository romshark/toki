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

// save writes the edits into the catalogs and schedules a build if it wrote
// an applied draft. Tabs learn of the build through updated.
func (a *App) save(updated datapages.Dispatcher[EventUpdated]) {
	a.lock.Lock()
	defer a.lock.Unlock()
	a.notify = updated
	applied, _ := a.writeEditsLocked() // Failures show in the navbar.
	if applied {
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
	_, err := a.writeEditsLocked()
	a.lock.Unlock()
	a.builds.Wait()
	return err
}

func (a *App) saveStatusLocked() template.SaveStatus {
	s := template.SaveStatus{WriteErr: a.writeErr, BuildErr: a.buildErr}
	for _, tk := range a.tiks {
		for _, m := range tk.ICU {
			switch {
			case m.CanApply():
				s.NumDrafts++
			case m.Draft() && !m.IsReadOnly:
				s.NumInvalidDrafts++
			}
		}
	}
	return s
}

// draftsLocked lists, by TIK, the drafts that can be applied.
func (a *App) draftsLocked() []template.TIKDrafts {
	var list []template.TIKDrafts
	for _, tk := range a.tiks {
		var drafts []template.MessageDraft
		for _, m := range tk.ICU {
			if m.CanApply() {
				drafts = append(drafts, template.MessageDraft{
					Locale: m.Catalog.Locale, Active: m.Active, Draft: m.Message,
				})
			}
		}
		if drafts != nil {
			list = append(list,
				template.TIKDrafts{ID: tk.ID, TIK: tk.TIK, Drafts: drafts})
		}
	}
	return list
}

// writeEditsLocked writes a.unwritten into the catalogs, keeping what fails
// for the next try, and reports whether it wrote an applied draft.
func (a *App) writeEditsLocked() (applied bool, err error) {
	if len(a.unwritten) == 0 {
		return false, nil
	}
	byLocale := make(map[string]map[*template.ICUMessage]bool)
	for m, active := range a.unwritten {
		if byLocale[m.Catalog.Locale] == nil {
			byLocale[m.Catalog.Locale] = make(map[*template.ICUMessage]bool)
		}
		byLocale[m.Catalog.Locale][m] = active
	}
	var errs []error
	for locale, msgs := range byLocale {
		if err := writeCatalogEdits(a.catalogPaths[locale], msgs); err != nil {
			errs = append(errs, fmt.Errorf("writing catalog %s: %w", locale, err))
			continue
		}
		for m, active := range msgs {
			applied = applied || active
			delete(a.unwritten, m)
		}
	}
	err = errors.Join(errs...)
	a.writeErr = ""
	if err != nil {
		a.writeErr = err.Error()
	}
	return applied, err
}

// writeCatalogEdits writes the drafts of msgs into the .arb file at path,
// and the active messages of those that msgs maps to true.
func writeCatalogEdits(path string, msgs map[*template.ICUMessage]bool) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	file, err := arb.NewDecoder().Decode(bytes.NewReader(content))
	if err != nil {
		return err
	}
	for m, active := range msgs {
		msg := file.Messages[m.ID]
		if active {
			msg.ICUMessage = m.Active
			if m.Active != "" {
				codeparse.ClearPrevious(&msg)
			} else if m.PreviousMessage != "" {
				// An earlier write may have removed it.
				codeparse.SetPrevious(&msg, m.PreviousSource, m.PreviousMessage)
			}
		}
		if m.Draft() {
			codeparse.SetDraft(&msg, m.Message)
		} else {
			codeparse.ClearDraft(&msg)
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
