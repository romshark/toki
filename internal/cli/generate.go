package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// Generate implements the commands that bring the bundle in line with the source
// code: `toki init`, `toki add`, `toki generate` and `toki lint`.
type Generate struct {
	hasher           *xxhash.Digest
	icuTokenizer     *icumsg.Tokenizer
	tikParser        *tik.Parser
	tikICUTranslator *tik.ICUTranslator
}

func newGenerate() *Generate {
	return &Generate{
		hasher:           xxhash.New(),
		icuTokenizer:     new(icumsg.Tokenizer),
		tikParser:        tik.NewParser(tik.DefaultConfig),
		tikICUTranslator: tik.NewICUTranslator(tik.DefaultConfig),
	}
}

// op is what a run of [Generate.run] does besides bringing the bundle
// in line with the source code.
type op struct {
	lint   bool         // Check without writing any files, for toki lint.
	create locale.Tag   // The default locale of the bundle to create, for toki init.
	add    []locale.Tag // The locales of the catalogs to add, for toki add.
}

// generateFlagConflicts holds the pairs of flags of toki generate and toki lint
// that exclude each other.
var generateFlagConflicts = [][2]string{{"q", "v"}, {"q", "stat"}}

// Run runs toki generate, or toki lint if lintOnly, with the arguments osArgs,
// logging in the language of tr.
func (g *Generate) Run(
	osArgs, env []string, tr toki.Reader, lintOnly bool,
	stderr, stdout io.Writer, now time.Time,
) Result {
	flags := newFlagSet(osArgs[1])
	conf, err := config.ParseCLIArgsGenerate(tr, flags, osArgs[2:])
	if err := flagError(tr, flags, stdout, err, 0); err != nil {
		return Result{Err: err}
	}
	if err := flagConflict(flags, generateFlagConflicts); err != nil {
		return Result{Err: err}
	}
	return g.run(conf, op{lint: lintOnly}, ".", env, tr, stderr, now)
}

// Init runs toki init with the arguments osArgs, logging in the language of tr.
// It creates the bundle unless it exists, and writes the skills.
func (g *Generate) Init(
	osArgs, env []string, tr toki.Reader, stderr, stdout io.Writer, now time.Time,
) Result {
	fs := newFlagSet("init")
	// The usage of a flag. Keep BCP 47 and "und", the undetermined locale.
	localeFlag := fs.String("l", "", tr.String(
		"default locale of the original source code texts in non-und BCP 47"))
	bundlePkg := config.BundlePkgFlag(tr, fs)
	// The usage of a flag. Keep the paths .claude/skills and .agents/skills.
	aiSkills := fs.Bool("ai-skills", true, tr.String(
		"writes skills for AI coding agents to .claude/skills and .agents/skills "+
			"in the module, replacing earlier versions"))
	if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:]), 0); err != nil {
		return Result{Err: err}
	}
	var flagLocale locale.Tag
	if *localeFlag != "" {
		var err error
		if flagLocale, err = config.ParseLocaleFlag("l", *localeFlag); err != nil {
			return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)}
		}
	}

	log.SetWriter(stderr, env, false)
	modDir, err := findModule(".")
	if err != nil {
		return Result{Err: err}
	}
	defaultLocale, err := readDefaultLocale(filepath.Join(modDir, *bundlePkg))
	var r Result
	switch {
	case err != nil:
		return Result{Err: err}
	case defaultLocale == locale.Root && flagLocale == locale.Root:
		return Result{Err: ErrMissingLocaleParam}
	case defaultLocale == locale.Root:
		defaultLocale = flagLocale
		conf := &config.ConfigGenerate{BundlePkgPath: *bundlePkg}
		r = g.run(conf, op{create: flagLocale}, modDir, env, tr, stderr, now)
		if r.Err != nil {
			return r
		}
	case flagLocale != locale.Root && flagLocale != defaultLocale:
		return Result{Err: &LocaleMismatchError{
			Flag:      flagLocale.String(),
			Bundle:    defaultLocale.String(),
			BundlePkg: *bundlePkg,
		}}
	}
	if *aiSkills {
		if err := writeAgentSkills(tr, modDir, *bundlePkg, defaultLocale); err != nil {
			r.Err = fmt.Errorf("writing AI agent skills: %w", err)
		}
	}
	return r
}

// Add runs toki add with the arguments osArgs, logging in the language of tr.
func (g *Generate) Add(
	osArgs, env []string, tr toki.Reader, stderr, stdout io.Writer, now time.Time,
) Result {
	fs := newFlagSet("add")
	bundlePkg := config.BundlePkgFlag(tr, fs)
	err := fs.Parse(osArgs[2:])
	if err := flagError(tr, fs, stdout, err, math.MaxInt); err != nil {
		return Result{Err: err}
	}
	if fs.NArg() == 0 {
		return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs, ErrNoLocales)}
	}
	var locales []locale.Tag
	for _, arg := range fs.Args() {
		l, err := config.ParseLocaleFlag("locale", arg)
		if err != nil {
			return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)}
		}
		if !slices.Contains(locales, l) {
			locales = append(locales, l)
		}
	}
	conf := &config.ConfigGenerate{BundlePkgPath: *bundlePkg}
	return g.run(conf, op{add: locales}, ".", env, tr, stderr, now)
}

// run brings the bundle of the module that holds dir in line with its source code,
// with conf and as o says. It logs in the language of tr.
func (g *Generate) run(
	conf *config.ConfigGenerate, o op, dir string, env []string, tr toki.Reader,
	stderr io.Writer, now time.Time,
) (result Result) {
	result.Start = now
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

	if o.lint {
		// Log message of toki lint, which checks without writing files.
		log.Verbose(tr.String("linting mode"))
	}

	modDir, err := findModule(dir)
	if err != nil {
		result.Err = err
		return result
	}
	bundleDir := filepath.Join(modDir, conf.BundlePkgPath)

	if o.create != locale.Root {
		// Create the bundle and import it in the main packages before loading them.
		err := createBundle(tr, env, modDir, conf.BundlePkgPath, o.create)
		if err != nil {
			result.Err = err
			return result
		}
	} else if _, err := os.Stat(filepath.Join(bundleDir, MainBundleFileGo)); err != nil {
		result.Err = ErrNoBundle
		if !errors.Is(err, os.ErrNotExist) {
			result.Err = fmt.Errorf("checking the bundle: %w", err)
		}
		return result
	}

	headTxt, err := readHeadTxt(tr, bundleDir)
	if err != nil {
		result.Err = err
		return result
	}

	parser := codeparse.NewParser(g.hasher, g.tikParser, g.tikICUTranslator)

	// Parse source code and bundle.
	result.ModDir = modDir
	result.Scan, result.Err = parser.Parse(env, modDir, ".", conf.BundlePkgPath)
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

	if scan.DefaultLocale == locale.Root {
		// The bundle package isn't one, as after a failed toki init.
		result.Err = ErrNoBundle
		return result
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
				slog.String("position", fmtPos(modDir, text.Position)),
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
	sync.For(len(catalogs), func(i int) {
		syncCatalog(catalogs[i], texts, defaultLocale)
	})

	replaced := make(map[string]bool) // IDs that changed TIKs replace.
	for _, c := range keepChangedTranslations(scan, nativeARB, result.NewTexts) {
		// Log message. A changed TIK gets new messages, which keep
		// the translations of the old TIK as outdated until confirmed.
		log.Info(tr.String("changed TIK: its translations are outdated"),
			slog.String("position", fmtPos(modDir, c.text.Position)),
			slog.String("previous-source", c.previousSource),
			slog.String("source", nativeARB.Messages[c.text.IDHash].ICUMessage),
			slog.String("locales", strings.Join(c.locales, ", ")))
		result.ChangedTIKs++
		replaced[c.previousID] = true
	}

	// Delete unused messages, which a merge can leave in any catalog.
	var unused []string
	for c := range scan.Catalogs.SeqRead() {
		for id := range c.ARB.Messages {
			if _, ok := scan.TextIndexByID.Get(id); !ok {
				unused = append(unused, id)
			}
		}
	}
	slices.Sort(unused)
	unused = slices.Compact(unused)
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
	if !o.lint {
		if err := writeARBFiles(bundleDir, scan.Catalogs); err != nil {
			result.Err = err
			return result
		}

		err := addCatalogs(tr, now, bundleDir, o.add, nativeARB, scan.Catalogs)
		if err != nil {
			result.Err = err
			return result
		}

		// Render the Go bundle before deleting the stale files
		// to keep them if rendering fails.
		versionChanged := scan.TokiVersion == "" || scan.TokiVersion != Version
		files, err := renderGoBundle(bundleDir, scan, headTxt, versionChanged)
		if err != nil {
			result.Err = err
			return result
		}

		// Stale are the files of deleted catalogs
		// and those that earlier versions of Toki wrote.
		if err := deleteGeneratedFiles(bundleDir, files); err != nil {
			result.Err = fmt.Errorf("removing stale generated files: %w", err)
			return result
		}

		if err := writeGoFiles(bundleDir, files); err != nil {
			result.Err = err
			return result
		}
	}

	// Synchronization added and removed messages since parsing counted them.
	catalogs = slices.Collect(scan.Catalogs.SeqRead())
	sync.For(len(catalogs), func(i int) { catalogs[i].CountIncomplete() })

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

	// The bundle panics on a TIK missing from the catalog of the default locale.
	if o.lint && len(result.NewTexts) > 0 {
		result.Err = ErrBundleOutdated
		return result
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
	sync.For(len(catalogs), func(c int) {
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

// deleteGeneratedFiles deletes the Go files that Toki generated in dir,
// except those of keep.
func deleteGeneratedFiles(dir string, keep []goFile) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := filepath.Join(dir, e.Name())
		if e.IsDir() || filepath.Ext(name) != ".go" ||
			slices.ContainsFunc(keep, func(f goFile) bool { return f.path == name }) {
			continue
		}
		generated, err := isGenerated(name)
		if err != nil {
			return err
		}
		if generated {
			if err := os.Remove(name); err != nil {
				return fmt.Errorf("deleting file: %w", err)
			}
		}
	}
	return nil
}

// isGenerated reports whether Toki generated the Go file name.
func isGenerated(name string) (bool, error) {
	// legacyHeader starts the files of earlier versions of Toki.
	const legacyHeader = "// Generated by github.com/romshark/toki. DO NOT EDIT"
	file, err := os.Open(name)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return false, scanner.Err()
	}
	l := scanner.Text()
	return l == gengo.Header || strings.HasPrefix(l, legacyHeader), nil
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

// addCatalogs writes a blank catalog for each of locales that has none in catalogs
// and adds it to them. It logs in the language of tr.
func addCatalogs(
	tr toki.Reader, now time.Time, bundleDir string, locales []locale.Tag,
	nativeARB *arb.File, catalogs *sync.Slice[*codeparse.Catalog],
) error {
	for _, l := range locales {
		if hasCatalog(catalogs, l) {
			// Log message of toki add about a locale that has a catalog,
			// which it skips.
			log.Info(tr.String("catalog exists"), slog.String("locale", l.String()))
			continue
		}
		newFile := nativeARB.Copy(func(m *arb.Message) {
			m.ICUMessage = ""
			m.ICUMessageTokens = nil
			m.ICUMessageError = nil
		})
		newFile.Locale = l
		newFile.LastModified = now
		setARBMetadata(newFile)
		var buf bytes.Buffer
		if err := arb.Encode(&buf, newFile, "\t"); err != nil {
			return fmt.Errorf("encoding new .arb catalog (%q): %w", l.String(), err)
		}
		path := filepath.Join(bundleDir, gengo.FileNameWithLocale(l, "catalog", ".arb"))
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			return fmt.Errorf("writing new .arb catalog (%q): %w", l.String(), err)
		}
		catalogs.Append(&codeparse.Catalog{ARB: newFile, ARBFilePath: path})
		// Log message of toki add about the catalog of a locale that it created.
		log.Info(tr.String("added catalog"), slog.String("locale", l.String()))
	}
	return nil
}

// hasCatalog reports whether catalogs holds the catalog of l.
func hasCatalog(catalogs *sync.Slice[*codeparse.Catalog], l locale.Tag) bool {
	for c := range catalogs.SeqRead() {
		if c.ARB.Locale == l {
			return true
		}
	}
	return false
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

// writeAgentSkills writes the skills for AI coding agents into the module in modDir,
// with the bundle package bundlePkg, and logs the files it changed
// in the language of tr.
func writeAgentSkills(
	tr toki.Reader, modDir, bundlePkg string, defaultLocale locale.Tag,
) error {
	modulePath, err := readModulePath(modDir)
	if err != nil {
		return err
	}
	bundleDir := path.Clean(filepath.ToSlash(bundlePkg))
	var flags string
	if bundleDir != config.DefaultBundlePkgPath {
		flags = " -b " + bundleDir
	}
	written, err := agentskills.Write(modDir, agentskills.Project{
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

// importBundle adds the import of the bundle package bundlePkg to the main packages
// of the module in modDir, logging each changed file in the language of tr.
func importBundle(tr toki.Reader, env []string, modDir, bundlePkg string) error {
	modulePath, err := readModulePath(modDir)
	if err != nil {
		return err
	}
	bundlePath := path.Join(modulePath, filepath.ToSlash(bundlePkg))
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

// createBundle creates the bundle package bundlePkg of the module in modDir with
// the default locale defaultLocale: its directory, head.txt and empty Go code.
// It also creates the domain file of the module unless it exists and imports
// the bundle package in the main packages. It logs in the language of tr.
func createBundle(
	tr toki.Reader, env []string, modDir, bundlePkg string, defaultLocale locale.Tag,
) error {
	bundleDir := filepath.Join(modDir, bundlePkg)
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		return fmt.Errorf("creating the bundle package directory: %w", err)
	}
	headTxt := filepath.Join(bundleDir, "head.txt")
	if _, err := os.Stat(headTxt); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(headTxt, nil, 0o644); err != nil {
			return fmt.Errorf("creating head.txt: %w", err)
		}
	}
	if err := generateTokiDomainFile(modDir); err != nil {
		return fmt.Errorf("generating %s: %w", codeparse.DomainFileName, err)
	}
	scan := codeparse.NewScan(defaultLocale, Version)
	if err := generateGoBundle(bundleDir, scan, nil); err != nil {
		return err
	}
	// Log message of toki init about the bundle package it created.
	log.Info(tr.String("created the bundle package"),
		slog.String("path", filepath.ToSlash(bundlePkg)))
	if err := importBundle(tr, env, modDir, bundlePkg); err != nil {
		return fmt.Errorf("importing the bundle package: %w", err)
	}
	return nil
}

// readDefaultLocale returns the default locale of the bundle package in bundleDir,
// or [locale.Root] if there's none.
func readDefaultLocale(bundleDir string) (locale.Tag, error) {
	f, err := parser.ParseFile(token.NewFileSet(),
		filepath.Join(bundleDir, MainBundleFileGo), nil, parser.SkipObjectResolution)
	if errors.Is(err, os.ErrNotExist) {
		return locale.Root, nil
	} else if err != nil {
		return locale.Root, fmt.Errorf("reading the bundle: %w", err)
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, spec := range g.Specs {
			v := spec.(*ast.ValueSpec)
			for i, name := range v.Names {
				if name.Name != "DefaultLocale" || i >= len(v.Values) {
					continue
				}
				lit, ok := v.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					break
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					break
				}
				return icu.ParseLocale(value)
			}
		}
	}
	return locale.Root, fmt.Errorf("reading the bundle: no DefaultLocale in %s",
		MainBundleFileGo)
}

// CleanGenerated deletes stale generated Go files and creates a minimal
// empty bundle so the package compiles for codeparse.
// This handles the case where existing generated code has compile errors.
//
// defaultLocale must be the actual default locale of the bundle
// (not guessed from ARB file order).
func CleanGenerated(bundlePkgPath string, defaultLocale locale.Tag) error {
	if err := deleteGeneratedFiles(bundlePkgPath, nil); err != nil {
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
	conf := &config.ConfigGenerate{
		BundlePkgPath: bundlePkgPath, QuietMode: true,
	}
	// The run writes nothing: its error goes to the editor.
	r := newGenerate().run(conf, op{}, modDir, env, toki.Default(),
		io.Discard, time.Now())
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
	scan, err := parser.Parse(env, modDir, "./...", bundlePkgPath)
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

// renderGoBundle generates the Go bundle and catalog files of scan
// without touching the existing ones. Unless rewrite is set,
// it leaves out the content of the files that are up to date.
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
		if !rewrite {
			if file, err := os.ReadFile(files[i].path); err == nil &&
				bytes.Equal(file, buf.Bytes()) {
				return nil
			}
		}
		files[i].content = buf.Bytes()
		return nil
	})
	return files, err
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

// readHeadTxt reads the lines of the head.txt file in bundleDir,
// logging in the language of tr if there's none.
func readHeadTxt(tr toki.Reader, bundleDir string) ([]string, error) {
	fc, err := os.ReadFile(filepath.Join(bundleDir, "head.txt"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Log message. Keep head.txt, the name of a file.
		log.Warn(tr.String("head.txt not found"))
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading head.txt: %w", err)
	case len(fc) == 0:
		return nil, nil
	}
	lines := strings.Split(strings.TrimSuffix(string(fc), "\n"), "\n")
	for i, l := range lines {
		// Go doesn't allow these in comments.
		if !utf8.ValidString(l) || strings.ContainsAny(l, "\x00\uFEFF") {
			return nil, fmt.Errorf("head.txt line %d: invalid character", i+1)
		}
	}
	return lines, nil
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
