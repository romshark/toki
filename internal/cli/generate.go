package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/romshark/toki"
	editorapp "github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/internal/agentskills"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/gengo"
	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/internal/log"
	"github.com/romshark/toki/internal/sync"
	tikutil "github.com/romshark/toki/internal/tik"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	"github.com/romshark/tik/tik-go"
	"golang.org/x/mod/modfile"
)

// Generate implements both the `toki generate` and the `toki lint` commands.
type Generate struct {
	hasher           *xxhash.Digest
	icuTokenizer     *icumsg.Tokenizer
	tikParser        *tik.Parser
	tikICUTranslator *tik.ICUTranslator
}

// Run runs the command of osArgs, logging in the language of tr.
func (g *Generate) Run(
	osArgs, env []string, tr toki.Reader, lintOnly bool,
	stderr, stdout io.Writer, now time.Time,
) (result Result) {
	result.Start = now
	flags := newFlagSet(osArgs[1])
	conf, err := config.ParseCLIArgsGenerate(tr, flags, osArgs[2:])
	if err != nil {
		result.Err = flagError(tr, flags, stdout, err)
		return result
	}
	result.Config = conf
	result.JSON = conf.JSON

	log.SetWriter(stderr, env, conf.JSON)
	tr = logReader(tr, conf.JSON)

	switch {
	case conf.QuietMode:
		log.SetMode(log.ModeQuiet) // Disable logging.
	case conf.VerboseMode:
		log.SetMode(log.ModeVerbose)
	}

	if lintOnly {
		// Log message of toki lint, which checks without writing files.
		log.Info(tr.String("linting mode"))
	}

	// The bundle package lives in the module, not the working directory.
	bundleDir := filepath.Join(conf.ModPath, conf.BundlePkgPath)

	if !lintOnly {
		// Create bundle package directory if it doesn't exist yet.
		if err := prepareBundlePackageDir(tr, bundleDir); err != nil {
			result.Err = err
			return result
		}
	}

	// Read/create head.txt.
	createIfNotExist := !lintOnly
	headTxt, err := readOrCreateHeadTxt(tr, bundleDir, createIfNotExist)
	if err != nil {
		result.Err = err
		return result
	}

	if !lintOnly {
		// Generate a .tokidomain.yml file at the module root if one doesn't exist.
		if err := generateTokiDomainFile(conf.ModPath); err != nil {
			result.Err = fmt.Errorf("generating %s: %w",
				codeparse.DomainFileName, err)
			return result
		}

		mainBundleFile := filepath.Join(bundleDir, MainBundleFileGo)
		if _, err := os.Stat(mainBundleFile); errors.Is(err, os.ErrNotExist) {
			// Require the locale parameter in this case.
			if conf.Locale == locale.Root {
				result.Err = ErrMissingLocaleParam
				return result
			}

			scan := codeparse.NewScan(conf.Locale, Version)
			// Create the empty bundle and import it in the main packages
			// before loading them.
			if err := generateGoBundle(bundleDir, scan, headTxt); err != nil {
				result.Err = err
				return result
			}
			if err := importBundle(tr, env, conf); err != nil {
				result.Err = fmt.Errorf("importing the bundle package: %w", err)
				return result
			}
		} else if err != nil {
			result.Err = fmt.Errorf(
				"checking main bundle file %q: %w",
				mainBundleFile, err,
			)
			return result
		}
	}

	parser := codeparse.NewParser(g.hasher, g.tikParser, g.tikICUTranslator)

	// Parse source code and bundle.
	result.Scan, result.Err = parser.Parse(
		env, conf.ModPath, ".", conf.BundlePkgPath, conf.TrimPath,
	)
	if result.Err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrAnalyzingSource, result.Err)
		return result
	}
	scan := result.Scan
	if scan.SourceErrors.Len() > 0 {
		result.Err = ErrSourceErrors
		return result
	}

	// Refuse to run if the bundle is corrupt — generate can only fix
	// missing entries, not resolve ARB/TIK disagreements. See `toki repair`.
	var corruptTotal int64
	for c := range scan.Catalogs.SeqRead() {
		corruptTotal += c.MessagesCorrupt.Load()
	}
	if corruptTotal > 0 {
		result.Err = &BundleCorruptError{Corrupt: corruptTotal}
		return result
	}

	// A message with arguments that its TIK doesn't give renders wrong or panics.
	invalid, err := logInvalidMessages(tr, scan, g.tikICUTranslator)
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrAnalyzingSource, err)
		return result
	}
	if invalid {
		result.Err = ErrInvalidMessages
		return result
	}

	if conf.Locale != locale.Root {
		// Locale parameter provided.
		if scan.DefaultLocale != locale.Root && conf.Locale != scan.DefaultLocale {
			// The bundle package already existed
			// but the locale parameter doesn't match its default locale.
			result.Err = &LocaleMismatchError{
				Flag:      conf.Locale.String(),
				Bundle:    scan.DefaultLocale.String(),
				BundlePkg: conf.BundlePkgPath,
			}
			return result
		}
		scan.DefaultLocale = conf.Locale
	} else {
		// Locale parameter not provided.
		if scan.DefaultLocale == locale.Root {
			// Bundle didn't exist yet so the locale parameter must be provided.
			result.Err = ErrMissingLocaleParam
			return result
		}
	}

	var nativeARB *arb.File
	for catalog := range scan.Catalogs.SeqRead() {
		if catalog.ARB.Locale == scan.DefaultLocale {
			nativeARB = catalog.ARB
		}
	}

	if nativeARB == nil {
		nativeARBFilePath, err := filepath.Abs(filepath.Join(
			bundleDir,
			gengo.FileNameWithLocale(scan.DefaultLocale, "catalog", ".arb"),
		))
		if err != nil {
			panic(err)
		}

		// Make a new one.
		nativeARB = &arb.File{
			Locale:       scan.DefaultLocale,
			LastModified: now,
			Messages:     make(map[string]arb.Message, scan.TextIndexByID.Len()),
		}
		setARBMetadata(nativeARB)

		scan.Catalogs.Append(&codeparse.Catalog{
			ARB:         nativeARB,
			ARBFilePath: nativeARBFilePath,
		})
	}

	// Check for new messages and repair corrupt native messages.
	defaultLocale := scan.DefaultLocale
	texts := make([]codeparse.Text, 0, scan.TextIndexByID.Len())
	for id, index := range scan.TextIndexByID.SeqRead() {
		text := scan.Texts.At(index)
		texts = append(texts, text)
		if _, ok := nativeARB.Messages[id]; !ok {
			// Text not in native catalog. Add it.
			result.NewTexts = append(result.NewTexts, text)
			newMsg, err := g.newARBMsg(defaultLocale, text)
			if err != nil {
				result.Err = fmt.Errorf("%w: %w", ErrAnalyzingSource, err)
				return result
			}
			// Verbose log message about a TIK that is new in the source code.
			log.Verbose(tr.String("new TIK"),
				slog.String("position", log.FmtPos(text.Position)),
				slog.String("id", newMsg.ID))
			nativeARB.Messages[newMsg.ID] = newMsg
		} else {
			// Repair corrupt native locale messages:
			//  1. Empty - always repopulate from TIK.
			//  2. Locked mismatch - ProducesCompleteICU is true but ICU differs.
			msg := nativeARB.Messages[id]
			expectedICU := g.tikICUTranslator.TIK2ICU(text.TIK)
			needsRepair := msg.ICUMessage == "" ||
				(tikutil.ProducesCompleteICU(defaultLocale, text.TIK) &&
					msg.ICUMessage != expectedICU)
			if needsRepair {
				newMsg, err := g.newARBMsg(defaultLocale, text)
				if err != nil {
					result.Err = fmt.Errorf("%w: %w", ErrAnalyzingSource, err)
					return result
				}
				nativeARB.Messages[id] = newMsg
			}
		}
	}
	catalogs := slices.Collect(scan.Catalogs.SeqRead())
	_ = sync.Each(len(catalogs), func(i int) error {
		syncCatalog(catalogs[i], texts, defaultLocale)
		return nil
	})

	replaced := make(map[string]bool) // IDs that changed TIKs replace.
	for _, c := range keepChangedTranslations(scan, nativeARB, result.NewTexts) {
		// Log message. A changed TIK gets new messages, which keep
		// the translations of the old TIK as outdated until confirmed.
		log.Info(tr.String("changed TIK: its translations are outdated"),
			slog.String("position", log.FmtPos(c.text.Position)),
			slog.String("previous-source", c.previousSource),
			slog.String("source", nativeARB.Messages[c.text.IDHash].ICUMessage),
			slog.String("locales", strings.Join(c.locales, ", ")))
		result.ChangedTIKs++
		replaced[c.previousID] = true
	}

	// Delete unused messages.
	var unused []string
	for id := range nativeARB.Messages {
		if _, ok := scan.TextIndexByID.Get(id); !ok {
			unused = append(unused, id)
		}
	}
	slices.Sort(unused)
	for _, id := range unused {
		msg := nativeARB.Messages[id]
		removed := RemovedTIK{ID: id, Source: msg.ICUMessage}
		if !replaced[id] {
			removed.Locales = translatedLocales(scan, nativeARB, id)
		}
		if removed.Locales != nil {
			// Log message about a TIK removed from the source code
			// that no changed TIK replaces.
			log.Warn(tr.String("removed TIK: its translations are deleted"),
				slog.String("id", id),
				slog.String("source", msg.ICUMessage),
				slog.String("locales", strings.Join(removed.Locales, ", ")))
		} else {
			// Verbose log message about a TIK that the source code no longer uses.
			log.Verbose(tr.String("unused TIK"),
				slog.String("id", id),
				slog.String("message", msg.ICUMessage),
			)
		}
		// Delete the message in all catalogs, including the native one.
		for c := range scan.Catalogs.Seq() {
			delete(c.ARB.Messages, id)
		}
		result.Removed = append(result.Removed, removed)
	}

	// (Re-)Generate .arb files.
	if !lintOnly {
		if err := writeARBFiles(bundleDir, scan.Catalogs); err != nil {
			result.Err = err
			return result
		}

		if err := writeMissingARBFilesAndUpdateCatalogs(
			tr, now, bundleDir, scan.DefaultLocale, conf.Translations,
			nativeARB, scan.Catalogs,
		); err != nil {
			result.Err = err
			return result
		}

		// Generate the Go bundle before clearing the old one
		// to keep it if generation fails.
		versionChanged := scan.TokiVersion == "" || scan.TokiVersion != Version
		files, err := renderGoBundle(bundleDir, scan, headTxt, versionChanged)
		if err != nil {
			result.Err = err
			return result
		}

		if versionChanged {
			// Clear generated files on version mismatch.
			if err := deleteAllTokiGeneratedFiles(bundleDir); err != nil {
				result.Err = fmt.Errorf("removing sources of existing bundle: %w", err)
				return result
			}
		}

		if err := writeGoFiles(bundleDir, files); err != nil {
			result.Err = err
			return result
		}

		if conf.AISkills {
			if err := writeAgentSkills(tr, conf, scan.DefaultLocale); err != nil {
				result.Err = fmt.Errorf("writing AI agent skills: %w", err)
				return result
			}
		}
	}

	// Synchronization added and removed messages since parsing counted them.
	catalogs = slices.Collect(scan.Catalogs.SeqRead())
	_ = sync.Each(len(catalogs), func(i int) error {
		catalogs[i].CountIncomplete()
		return nil
	})

	if !conf.QuietMode && conf.VerboseMode {
		// Report incomplete messages in verbose mode.
		for catalog := range scan.Catalogs.SeqRead() {
			for _, msg := range catalog.ARB.Messages {
				errs := icu.AnalysisReport(catalog.ARB.Locale,
					msg.ICUMessage, msg.ICUMessageTokens,
					codeparse.ICUSelectOptions)
				for _, errMsg := range errs {
					log.Warn(errMsg,
						slog.String("id", msg.ID))
				}
			}
		}
	}

	if conf.RequireComplete && result.Err == nil {
		for catalog := range scan.Catalogs.SeqRead() {
			if catalog.MessagesIncomplete.Load() > 0 {
				result.Err = ErrBundleIncomplete
				return result
			}
		}
	}

	return result
}

// syncCatalog adds the messages of texts that catalog lacks, blank unless
// it's the catalog of defaultLocale. In the others, it updates the description,
// as the comments may have changed, and the placeholders.
func syncCatalog(
	catalog *codeparse.Catalog, texts []codeparse.Text, defaultLocale locale.Tag,
) {
	for _, text := range texts {
		id := text.IDHash
		if msg, ok := catalog.ARB.Messages[id]; ok {
			changed := codeparse.SetPlaceholders(&msg, text.TIK)
			if description := text.Description(); msg.Description != description {
				msg.Description, changed = description, true
			}
			// Translated by hand since it became outdated.
			if msg.ICUMessage != "" && codeparse.ClearPrevious(&msg) {
				changed = true
			}
			if changed {
				catalog.ARB.Messages[id] = msg
			}
			continue
		}
		if catalog.ARB.Locale == defaultLocale {
			continue
		}
		catalog.ARB.Messages[id] = arb.Message{
			ID:           id,
			Description:  text.Description(),
			Type:         arb.MessageTypeText,
			Context:      text.Context(),
			Placeholders: codeparse.Placeholders(text.TIK),
		}
	}
}

// logInvalidMessages logs the errors of the invalid messages of scan
// in the language of tr and reports whether there were any.
// It checks the catalogs in parallel.
func logInvalidMessages(
	tr toki.Reader, scan *codeparse.Scan, translator *tik.ICUTranslator,
) (bool, error) {
	texts := slices.Collect(scan.Texts.SeqRead())
	sigs := make([]icu.Signature, len(texts))
	for i, t := range texts {
		sig, err := icu.TIKSignature(translator, t.TIK)
		if err != nil {
			return false, err
		}
		sigs[i] = sig
	}

	catalogs := slices.Collect(scan.Catalogs.SeqRead())
	// errs[c][i] holds the errors of the message of texts[i] in catalogs[c].
	errs := make([][][]error, len(catalogs))
	_ = sync.Each(len(catalogs), func(c int) error {
		errs[c] = make([][]error, len(texts))
		for i, t := range texts {
			msg := catalogs[c].ARB.Messages[t.IDHash]
			if msg.ICUMessage == "" {
				continue
			}
			errs[c][i] = slices.DeleteFunc(
				messageErrors(catalogs[c].ARB.Locale, msg, sigs[i]),
				func(err error) bool {
					o, ok := err.(*OptionError)
					return ok && o.Invalid == "" // Incomplete, not invalid.
				})
		}
		return nil
	})

	found := false
	for i, t := range texts {
		for c, catalog := range catalogs {
			for _, err := range errs[c][i] {
				found = true
				log.Error(errorText(tr, err), nil,
					slog.String("locale", catalog.ARB.Locale.String()),
					slog.String("id", t.IDHash))
			}
		}
	}
	return found, nil
}

func deleteAllTokiGeneratedFiles(dir string) error {
	// legacyHeader starts the files of earlier versions of Toki.
	const legacyHeader = "// Generated by github.com/romshark/toki. DO NOT EDIT"
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer func() { _ = file.Close() }()

		scanner := bufio.NewScanner(file)
		if !scanner.Scan() {
			return nil
		}
		if l := scanner.Text(); l == gengo.Header || strings.HasPrefix(l, legacyHeader) {
			_ = file.Close()
			if err := os.Remove(path); err != nil {
				return fmt.Errorf("deleting file: %w", err)
			}
		}
		return nil
	})
}

// writeARBFiles writes the .arb files of catalogs that differ from the files
// they were read from. It encodes them in parallel.
func writeARBFiles(bundlePkgPath string, catalogs *sync.Slice[*codeparse.Catalog]) error {
	all := slices.Collect(catalogs.SeqRead())
	return sync.Each(len(all), func(i int) error {
		catalog := all[i]
		locale := catalog.ARB.Locale
		setARBMetadata(catalog.ARB)
		var buf bytes.Buffer
		if err := arb.Encode(&buf, catalog.ARB, "\t"); err != nil {
			return fmt.Errorf("encoding .arb catalog (%q): %w", locale.String(), err)
		}
		if xxhash.Sum64(buf.Bytes()) == catalog.ARBChecksum {
			return nil
		}
		name := gengo.FileNameWithLocale(locale, "catalog", ".arb")
		err := os.WriteFile(filepath.Join(bundlePkgPath, name), buf.Bytes(), 0o644)
		if err != nil {
			return fmt.Errorf("writing .arb catalog (%q): %w", locale.String(), err)
		}
		return nil
	})
}

// writeMissingARBFilesAndUpdateCatalogs writes a catalog for each locale of
// translations that has none, logging in the language of tr.
func writeMissingARBFilesAndUpdateCatalogs(
	tr toki.Reader, now time.Time, bundlePkgPath string, defaultLocale locale.Tag,
	translations []locale.Tag, nativeARB *arb.File,
	catalogs *sync.Slice[*codeparse.Catalog],
) error {
	missing := make(map[locale.Tag]struct{}, len(translations))
	for _, t := range translations {
		missing[t] = struct{}{}
	}
	delete(missing, defaultLocale) // Ignore the default locale, it's the native catalog.

	for catalog := range catalogs.SeqRead() {
		// Ignore locales of already existing catalogs.
		delete(missing, catalog.ARB.Locale)
	}
	for locale := range missing {
		// Log message about the catalog of a locale that toki generate creates.
		log.Info(tr.String("generate new catalog"),
			slog.String("locale", locale.String()))

		name := gengo.FileNameWithLocale(locale, "catalog", ".arb")
		filePath := filepath.Join(bundlePkgPath, name)
		filePath, err := filepath.Abs(filePath)
		if err != nil {
			panic(err)
		}

		err = func() error {
			f, err := os.OpenFile(filePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return fmt.Errorf("opening new .arb catalog (%q): %w",
					locale.String(), err)
			}
			defer func() {
				if err := f.Close(); err != nil {
					// Log message about an error of the file system.
					log.Error(tr.String("closing new catalog .arb file"), err)
				}
			}()

			newFile := nativeARB.Copy(func(m *arb.Message) {
				// Reset the message, don't copy from native.
				m.ICUMessage = ""
				m.ICUMessageTokens = nil
				m.ICUMessageError = nil
			})
			newFile.Locale = locale
			newFile.LastModified = now
			setARBMetadata(newFile)
			if err := arb.Encode(f, newFile, "\t"); err != nil {
				return fmt.Errorf("encoding new .arb catalog (%q): %w",
					locale.String(), err)
			}

			// Add a new catalog.
			catalogs.Append(&codeparse.Catalog{
				ARB:         newFile,
				ARBFilePath: filePath,
			})

			return nil
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

func setARBMetadata(f *arb.File) {
	if f.CustomAttributes == nil {
		f.CustomAttributes = make(map[string]any, 2)
	}
	f.CustomAttributes["@@x-generator"] = "github.com/romshark/toki"
	f.CustomAttributes["@@x-generator-version"] = Version
}

// generateTokiDomainFile creates a .tokidomain.yml file at modPath if one does not
// already exist. The domain name is derived from the Go module name.
func generateTokiDomainFile(modPath string) error {
	domainFilePath := filepath.Join(modPath, codeparse.DomainFileName)
	if _, err := os.Stat(domainFilePath); err == nil {
		return nil // Already exists, don't overwrite.
	}

	modulePath, err := readModulePath(modPath)
	if err != nil {
		return err
	}
	// Use the last path segment of the module path as the domain name.
	name := path.Base(modulePath)

	content := fmt.Sprintf(`# The TIK domain for this directory tree.
# The description provides context for translators working on this domain.
# Also see: https://github.com/romshark/tik/blob/main/SPECIFICATION.md#domains

# This defines the name of the domain.
name: %s

# The description provides translators with additional context and instructions on
# how to translate within a directory tree, such as the expected tone, style,
# target audience, or terminology conventions.
description: ""
`, name)
	return os.WriteFile(domainFilePath, []byte(content), 0o644)
}

// readModulePath returns the module path that the go.mod file in modDir declares.
func readModulePath(modDir string) (string, error) {
	goModPath := filepath.Join(modDir, "go.mod")
	goModData, err := os.ReadFile(goModPath)
	if err != nil {
		return "", fmt.Errorf("reading go.mod: %w", err)
	}
	mf, err := modfile.Parse(goModPath, goModData, nil)
	if err != nil {
		return "", fmt.Errorf("parsing go.mod: %w", err)
	}
	return mf.Module.Mod.Path, nil
}

// writeAgentSkills writes the skills for AI coding agents into the module
// and logs the files it changed in the language of tr.
func writeAgentSkills(
	tr toki.Reader, conf *config.ConfigGenerate, defaultLocale locale.Tag,
) error {
	modulePath, err := readModulePath(conf.ModPath)
	if err != nil {
		return err
	}
	bundleDir := path.Clean(filepath.ToSlash(conf.BundlePkgPath))
	var flags string
	if bundleDir != config.DefaultBundlePkgPath {
		flags = " -b " + bundleDir
	}
	written, err := agentskills.Write(conf.ModPath, agentskills.Project{
		BundleDir:        bundleDir,
		BundleImportPath: path.Join(modulePath, bundleDir),
		DefaultLocale:    defaultLocale.String(),
		NativeCatalog:    gengo.FileNameWithLocale(defaultLocale, "catalog", ".arb"),
		Flags:            flags,
		Version:          releaseVersion(),
	})
	for _, f := range written {
		// Log message about a skill file for AI coding agents that toki wrote.
		log.Info(tr.String("wrote AI agent skill"), slog.String("file", f))
	}
	return err
}

// importBundle adds the bundle import to the main packages,
// logging each changed file in the language of tr.
func importBundle(tr toki.Reader, env []string, conf *config.ConfigGenerate) error {
	modDir, err := filepath.Abs(conf.ModPath)
	if err != nil {
		return err
	}
	modulePath, err := readModulePath(modDir)
	if err != nil {
		return err
	}
	bundlePath := path.Join(modulePath, filepath.ToSlash(conf.BundlePkgPath))
	changed, err := addBundleImport(env, modDir, bundlePath)
	for _, f := range changed {
		if rel, err := filepath.Rel(modDir, f); err == nil {
			f = rel
		}
		// Log message about a main package whose file toki generate gave the
		// import of the bundle package.
		log.Info(tr.String("added the bundle package import"), slog.String("file", f))
	}
	return err
}

// prepareBundlePackageDir creates the directory of the bundle package,
// logging in the language of tr.
func prepareBundlePackageDir(tr toki.Reader, bundlePkgPath string) error {
	if _, err := os.Stat(bundlePkgPath); errors.Is(err, os.ErrNotExist) {
		// Verbose log message.
		log.Verbose(tr.String("create new bundle package"),
			slog.String("path", bundlePkgPath))
	}
	if err := os.MkdirAll(bundlePkgPath, 0o755); err != nil {
		return fmt.Errorf("mkdir: bundle package path: %w", err)
	}
	return nil
}

// CleanGenerated deletes stale generated Go files and creates a minimal
// empty bundle so the package compiles for codeparse.
// This handles the case where existing generated code has compile errors.
//
// defaultLocale must be the actual default locale of the bundle
// (not guessed from ARB file order).
func CleanGenerated(bundlePkgPath string, defaultLocale locale.Tag) error {
	if err := deleteAllTokiGeneratedFiles(bundlePkgPath); err != nil {
		return fmt.Errorf("deleting stale generated files: %w", err)
	}

	emptyScan := codeparse.NewScan(defaultLocale, Version)
	if err := generateGoBundle(bundlePkgPath, emptyScan, nil); err != nil {
		return fmt.Errorf("generating empty bundle: %w", err)
	}
	return nil
}

// RegenerateBundle runs the same logic as `toki generate` but invoked
// programmatically: walks source code, adds missing native-locale ARB entries,
// ensures every non-native catalog mirrors the set of TIK IDs,
// writes the ARB files, and regenerates the Go bundle. Refuses when the
// bundle is corrupt (see [ErrBundleCorrupt]) — run [RepairBundle] first.
//
// modDir is the absolute path to the Go module root.
// bundlePkgPath is the bundle package path relative to modDir.
func RegenerateBundle(env []string, modDir, bundlePkgPath string) error {
	g := &Generate{
		hasher:           xxhash.New(),
		icuTokenizer:     new(icumsg.Tokenizer),
		tikParser:        tik.NewParser(tik.DefaultConfig),
		tikICUTranslator: tik.NewICUTranslator(tik.DefaultConfig),
	}
	// The editor can't know whether the project runs `toki generate`
	// with -ai-skills=false, which is why it leaves the skills alone.
	osArgs := []string{
		"toki", "generate", "-m", modDir, "-b", bundlePkgPath, "-q", "-ai-skills=false",
	}
	// The run writes nothing: its error goes to the editor.
	r := g.Run(osArgs, env, toki.Default(), false, io.Discard, io.Discard, time.Now())
	return r.Err
}

// GenerateBundle generates Go code from the scan data.
// It reads head.txt from the bundle directory and generates the Go bundle
// and per-locale catalog files.
func GenerateBundle(bundlePkgPath string, scan *codeparse.Scan) error {
	headTxtPath := filepath.Join(bundlePkgPath, "head.txt")
	var headTxtLines []string
	if fc, err := os.ReadFile(headTxtPath); err == nil && len(fc) > 0 {
		headTxtLines = strings.Split(string(fc), "\n")
	}
	return generateGoBundle(bundlePkgPath, scan, headTxtLines)
}

// ApplyChangesAndBuild applies in-memory ARB message edits, writes the
// updated .arb files to disk, cleans stale generated Go, re-parses the
// source (picking up the new ARB content), and regenerates the Go bundle.
// Returns the post-build scan so callers (the editor) can refresh their
// in-memory state. Returns an error without touching any files
// if an edit isn't a valid ICU message.
//
// modDir is the absolute path to the Go module root.
// bundlePkgPath is the bundle package path relative to modDir (e.g. "tokibundle").
// defaultLocale is used by CleanGenerated to produce a minimal valid bundle.
func ApplyChangesAndBuild(
	env []string, modDir, bundlePkgPath string, defaultLocale locale.Tag,
	edits []editorapp.BundleEdit,
) (*codeparse.Scan, error) {
	// Generation renders messages from their tokens, not their text.
	var tokenizer icumsg.Tokenizer
	editTokens := make([][]icumsg.Token, len(edits))
	for i, e := range edits {
		tag, err := locale.Parse(e.Locale)
		if err != nil {
			return nil, fmt.Errorf("parsing locale of edit %q: %w", e.TIKID, err)
		}
		editTokens[i], err = tokenizer.Tokenize(tag, nil, e.Message)
		if err != nil {
			return nil, fmt.Errorf("parsing edited message %q (%s): %w",
				e.TIKID, e.Locale, err)
		}
	}

	absBundlePkg := filepath.Join(modDir, bundlePkgPath)

	// Clean stale generated Go so codeparse can succeed.
	if err := CleanGenerated(absBundlePkg, defaultLocale); err != nil {
		return nil, fmt.Errorf("cleaning generated files: %w", err)
	}

	// Parse source (reads current .arb files from disk).
	parser := codeparse.NewParser(
		xxhash.New(),
		tik.NewParser(tik.DefaultConfig),
		tik.NewICUTranslator(tik.DefaultConfig),
	)
	scan, err := parser.Parse(env, modDir, "./...", bundlePkgPath, false)
	if err != nil {
		return nil, fmt.Errorf("analyzing source: %w", err)
	}

	catalogs := make(map[string]*codeparse.Catalog, scan.Catalogs.Len())
	for c := range scan.Catalogs.Seq() {
		catalogs[c.ARB.Locale.String()] = c
	}
	var changed []*codeparse.Catalog
	for i, e := range edits {
		c := catalogs[e.Locale]
		msg := c.ARB.Messages[e.TIKID]
		msg.ICUMessage = e.Message
		msg.ICUMessageTokens = editTokens[i]
		msg.ICUMessageError = nil
		if e.Message != "" {
			codeparse.ClearPrevious(&msg)
		}
		c.ARB.Messages[e.TIKID] = msg
		if !slices.Contains(changed, c) {
			changed = append(changed, c)
		}
	}
	if err := saveCatalogs(absBundlePkg, scan, changed); err != nil {
		return nil, err
	}
	return scan, nil
}

// goFile is a generated Go file.
type goFile struct {
	path    string
	content []byte // nil if the file is up to date.
}

func generateGoBundle(
	bundlePkgPath string, scan *codeparse.Scan, headTxtLines []string,
) error {
	files, err := renderGoBundle(bundlePkgPath, scan, headTxtLines, false)
	if err != nil {
		return err
	}
	return writeGoFiles(bundlePkgPath, files)
}

// renderGoBundle generates and formats the Go bundle and catalog files
// of scan without touching the existing ones. Unless rewrite is set,
// it leaves out the content of the files that are up to date.
// It renders the files in parallel since formatting takes most of the time.
func renderGoBundle(
	bundlePkgPath string, scan *codeparse.Scan, headTxtLines []string, rewrite bool,
) ([]goFile, error) {
	pkgName := filepath.Base(bundlePkgPath)
	catalogs := slices.Collect(scan.Catalogs.SeqRead())
	files := make([]goFile, 1+len(catalogs))
	err := sync.Each(len(files), func(i int) error {
		// A writer holds the state of one file.
		w := gengo.NewWriter(Version, scan)
		var buf bytes.Buffer
		name := MainBundleFileGo
		if i == 0 {
			w.WritePackageBundle(&buf, pkgName, headTxtLines)
		} else {
			locale := catalogs[i-1].ARB.Locale
			name = gengo.FileNameWithLocale(locale, "catalog", "_gen.go")
			w.WritePackageCatalog(&buf, locale, pkgName, headTxtLines)
		}
		files[i].path = filepath.Join(bundlePkgPath, name)
		if !rewrite && isUpToDate(files[i].path, buf.Bytes()) {
			return nil
		}
		formatted, err := format.Source(buf.Bytes())
		if err != nil {
			return fmt.Errorf("formatting %s: %w", name, err)
		}
		files[i].content = appendChecksum(formatted, buf.Bytes())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// checksumPrefix starts the last line of a generated Go file. Its checksum covers
// the unformatted code and the rest of the file, which are up to date if it matches.
const checksumPrefix = "\n// Checksum: "

// checksum returns the checksum of a Go file with content formatted from unformatted.
func checksum(unformatted, content []byte) uint64 {
	h := xxhash.New()
	_, _ = h.Write(unformatted)
	_, _ = h.Write(content)
	return h.Sum64()
}

// appendChecksum appends the checksum line to formatted, formatted from unformatted.
func appendChecksum(formatted, unformatted []byte) []byte {
	sum := checksum(unformatted, formatted)
	return fmt.Appendf(formatted, "%s%016x\n", checksumPrefix, sum)
}

// isUpToDate reports whether the Go file at path was formatted from unformatted
// and is unchanged since.
func isUpToDate(path string, unformatted []byte) bool {
	file, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lineLen := len(checksumPrefix) + 16 + len("\n")
	if len(file) < lineLen {
		return false
	}
	content, line := file[:len(file)-lineLen], file[len(file)-lineLen:]
	hex, ok := bytes.CutPrefix(line, []byte(checksumPrefix))
	if !ok {
		return false
	}
	sum, err := strconv.ParseUint(string(hex[:16]), 16, 64)
	return err == nil && sum == checksum(unformatted, content)
}

// writeGoFiles writes the files that aren't up to date into the bundle package
// directory, creating it if needed.
func writeGoFiles(bundlePkgPath string, files []goFile) error {
	if err := os.MkdirAll(bundlePkgPath, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if f.content == nil {
			continue
		}
		if err := os.WriteFile(f.path, f.content, 0o644); err != nil {
			return fmt.Errorf("writing generated code: %w", err)
		}
	}
	return nil
}

// readOrCreateHeadTxt reads the head.txt file if it exists, otherwise creates it.
// It logs in the language of tr.
func readOrCreateHeadTxt(
	tr toki.Reader, bundleDir string, createIfNotExist bool,
) ([]string, error) {
	headFilePath := filepath.Join(bundleDir, "head.txt")
	if fc, err := os.ReadFile(headFilePath); errors.Is(err, os.ErrNotExist) {
		if !createIfNotExist {
			// Log message. Keep head.txt, the name of a file.
			log.Warn(tr.String("head.txt not found"))
			return nil, nil
		}

		// Log message. Keep head.txt, the name of a file.
		log.Warn(tr.String("head.txt not found, creating a new one"))
		f, err := os.Create(headFilePath)
		if err != nil {
			return nil, fmt.Errorf("creating head.txt file: %w", err)
		}
		if err := f.Close(); err != nil {
			// Log message about an error of the file system.
			log.Error(tr.String("closing head.txt file"), err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("reading head.txt: %w", err)
	} else if len(fc) > 0 {
		return strings.Split(string(fc), "\n"), nil
	}
	return nil, nil
}

func completeness(catalog *codeparse.Catalog) float64 {
	c := float64(1)
	total := float64(len(catalog.ARB.Messages))
	if total > 0 {
		complete := total - float64(catalog.MessagesIncomplete.Load())
		c = complete / total
	}
	return c
}

func (g *Generate) newARBMsg(
	locale locale.Tag, text codeparse.Text,
) (msg arb.Message, err error) {
	icuMsg := g.tikICUTranslator.TIK2ICU(text.TIK)

	msg.ID = codeparse.HashMessage(g.hasher, text.Domain, text.TIK.Raw)

	icuTokens, err := g.icuTokenizer.Tokenize(locale, nil, icuMsg)
	if err != nil {
		return arb.Message{ID: msg.ID}, err
	}

	return arb.Message{
		ID:               msg.ID,
		ICUMessage:       icuMsg,
		ICUMessageTokens: icuTokens,
		Description:      text.Description(),
		Type:             arb.MessageTypeText,
		Context:          text.Context(),
		Placeholders:     codeparse.Placeholders(text.TIK),
	}, nil
}
