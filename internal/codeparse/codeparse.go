package codeparse

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"iter"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/internal/log"
	"github.com/romshark/toki/internal/sync"
	tikutil "github.com/romshark/toki/internal/tik"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	tik "github.com/romshark/tik/tik-go"
	"golang.org/x/tools/go/packages"
)

const (
	FuncTypeString = "String"
	FuncTypeWrite  = "Write"
)

var (
	ErrCantUnpackCompositeLiteral = errors.New("can't unpack composite literal")
	ErrTIKCollision               = errors.New("TIK collision")
	ErrTIKInMultipleDomains       = errors.New("TIK used in multiple domains")
	ErrBundleNotImported          = errors.New(
		"package main uses TIKs but doesn't import the bundle package")
)

// The types of package toki that the parser recognizes.
var (
	typeReader   = reflect.TypeFor[toki.Reader]()
	typeString   = reflect.TypeFor[toki.String]()
	typeCurrency = reflect.TypeFor[toki.Currency]()
)

type Statistics struct {
	StringCalls    atomic.Int64
	WriteCalls     atomic.Int64
	FilesTraversed atomic.Int64
}

type Parser struct {
	hasher        *xxhash.Digest
	tikParser     *tik.Parser
	icuDecoder    *icumsg.Tokenizer
	icuTranslator *tik.ICUTranslator
}

// ICUTranslator returns the parser's TIK-to-ICU translator.
func (p *Parser) ICUTranslator() *tik.ICUTranslator { return p.icuTranslator }

// ICUTokenizer returns the parser's ICU message tokenizer.
func (p *Parser) ICUTokenizer() *icumsg.Tokenizer { return p.icuDecoder }

// NewParser creates a new source code parser.
func NewParser(
	hasher *xxhash.Digest,
	tikParser *tik.Parser,
	translatorICU *tik.ICUTranslator,
) *Parser {
	return &Parser{
		hasher:        hasher,
		tikParser:     tikParser,
		icuDecoder:    new(icumsg.Tokenizer),
		icuTranslator: translatorICU,
	}
}

type FnOnSrcErr func(pos token.Position, err error)

type Text struct {
	Position  token.Position   // Of the first call.
	Positions []token.Position // Of all calls, Position first.
	TIK       tik.TIK
	IDHash    string
	Comments  []string // The distinct comments above the calls, in call order.
	Domain    *Domain  // The domain this text belongs to (nil if none).
}

// Description returns the description of t in the catalogs.
func (t Text) Description() string { return strings.Join(t.Comments, " ") }

func (t Text) Context() string {
	f := t.TIK.Tokens[0]
	if f.Type != tik.TokenTypeContext {
		return ""
	}
	return f.String(t.TIK.Raw)
}

type SourceError struct {
	token.Position
	Err error
}

type CatalogStatistics struct {
	// MessagesIncomplete counts messages that are blank or miss required
	// plural/select options (see [Catalog.CountIncomplete]).
	MessagesIncomplete atomic.Int64
	// MessagesMissing counts native-locale messages that are present as TIKs
	// in source code but absent from the ARB. An out-of-date bundle — fixed
	// by re-running `toki generate`, not by repair.
	MessagesMissing atomic.Int64
	// MessagesCorrupt counts native-locale messages that exist in the ARB
	// but disagree with the source-code TIK. Two sub-cases:
	//  1. Locked mismatch — [tikutil.ProducesCompleteICU] returns true (the TIK
	//     fully determines the ICU) but the ARB value differs from the expected one.
	//  2. Placeholder mismatch — the message's placeholder metadata doesn't
	//     match what the TIK expects (see [PlaceholdersMismatch]).
	// True corruption — fixed by `toki repair`.
	MessagesCorrupt atomic.Int64
}

type Catalog struct {
	CatalogStatistics
	ARB         *arb.File
	ARBFilePath string
	// ARBChecksum is the xxhash of the ARB file as read, 0 if it wasn't read.
	ARBChecksum uint64
}

func NewScan(defaultLocale locale.Tag, tokiVersion string) *Scan {
	return &Scan{
		DefaultLocale: defaultLocale,
		TokiVersion:   tokiVersion,
		Texts:         sync.NewSlice[Text](0),
		TextIndexByID: sync.NewMap[string, int](0),
		SourceErrors:  sync.NewSlice[SourceError](0),
		Catalogs:      sync.NewSlice[*Catalog](0),
	}
}

type Scan struct {
	Statistics
	TokiVersion   string
	DefaultLocale locale.Tag
	Texts         *sync.Slice[Text]
	TextIndexByID *sync.Map[string, int]
	SourceErrors  *sync.Slice[SourceError]
	Catalogs      *sync.Slice[*Catalog]
	Domains       *DomainTree // Domain hierarchy discovered during scan.
}

// Parse parses Go source code and ARB files to produce a Scan.
// If dir is non-empty, package loading is rooted there instead of the
// process working directory. Callers should prefer passing dir over
// using os.Chdir, which is process-global and unsafe in servers.
// The positions in the scan are absolute.
func (p *Parser) Parse(
	env []string, dir, pathPattern, bundlePkgPath string,
) (scan *Scan, err error) {
	fset := token.NewFileSet()

	// go list reports package directories spelled like an absolute dir,
	// even through symlinks, which the bundle detection relies on.
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving directory: %w", err)
	}

	// packages.Load runs go list in dir.
	// Joining it yields the same path as the bundle's Dir.
	bundleDir := filepath.Join(dir, bundlePkgPath)

	// Without NeedDeps, dependency types come from export data instead of
	// being type-checked from source, which takes most of the time.
	conf := &packages.Config{
		Dir: dir,
		Mode: packages.NeedFiles |
			packages.NeedImports |
			packages.NeedSyntax |
			packages.NeedTypes |
			packages.NeedTypesInfo |
			packages.NeedCompiledGoFiles |
			packages.NeedName |
			packages.NeedModule,
		Fset:    fset,
		Overlay: stubOverlay(bundleDir),
		Tests:   true,
		Env:     env,
	}
	pkgs, err := packages.Load(conf, pathPattern+"/...")
	for _, pkg := range pkgs {
		if errs := packageErrors(pkg); len(errs) > 0 {
			return nil, fmt.Errorf("errors in package %q: %v", pkg.Name, errs)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("loading packages: %w", err)
	}

	scan = &Scan{
		Texts:         sync.NewSlice[Text](0),
		TextIndexByID: sync.NewMap[string, int](0),
		SourceErrors:  sync.NewSlice[SourceError](0),
		Catalogs:      sync.NewSlice[*Catalog](1),
	}

	pkgBundle := findBundlePkg(bundleDir, pkgs)
	if pkgBundle != nil {
		log.Verbose("bundle detected", slog.String("directory", pkgBundle.Dir))
		scan.TokiVersion = getConstantValue(pkgBundle, "TokiVersion")
		defaultLocaleString := getConstantValue(pkgBundle, "DefaultLocale")
		defaultLocale, err := icu.ParseLocale(defaultLocaleString)
		if err != nil {
			return nil, fmt.Errorf("invalid DefaultLocale value: %w", err)
		}
		scan.DefaultLocale = defaultLocale

		err = p.CollectARBFiles(pkgBundle.Dir, scan)
		if err != nil {
			return scan, fmt.Errorf("searching .arb files: %w", err)
		}
	}

	// Discover TIK domains from .tokidomain files.
	if modDir := moduleDir(pkgs); modDir != "" {
		domains, err := DiscoverDomains(modDir)
		if err != nil {
			return scan, fmt.Errorf("discovering domains: %w", err)
		}
		scan.Domains = domains
	}

	filesWithTIKs := p.collectTexts(fset, pkgs, dir, bundleDir, scan)

	// Without a bundle, there's nothing to import.
	if pkgBundle != nil {
		checkBundleImports(fset, pkgs, pkgBundle.PkgPath, filesWithTIKs, scan)
	}

	if err := p.upgradeMessages(scan); err != nil {
		return scan, err
	}
	p.classifyNativeMessages(scan)

	return scan, nil
}

// stubOverlay returns the overlay for [packages.Load] that replaces each catalog
// file of bundleDir with a stub declaring only its catalog, which is all that
// bundle_gen.go refers to. Toki reads only constants of the bundle, and parsing
// and compiling the message writers takes most of the time for large bundles.
func stubOverlay(bundleDir string) map[string][]byte {
	entries, err := os.ReadDir(bundleDir)
	if err != nil {
		return nil // No bundle yet.
	}
	overlay := map[string][]byte{}
	for _, e := range entries {
		catalog, ok := strings.CutSuffix(e.Name(), "_gen.go")
		if !ok || !strings.HasPrefix(catalog, "catalog_") {
			continue
		}
		path := filepath.Join(bundleDir, e.Name())
		pkg, err := catalogPackage(path)
		if err != nil {
			continue // Leave the file to go list, which reports its errors.
		}
		overlay[path] = fmt.Appendf(nil,
			"package %s\n\nimport tokiruntime %q\n\nvar %s tokiruntime.Catalog\n",
			pkg, runtimePath, catalog)
	}
	return overlay
}

// runtimePath is the import path of the package that catalog files import.
const runtimePath = "github.com/romshark/toki/runtime"

// catalogPackage returns the name in the package clause of the catalog file at path
// without reading the file beyond its imports. It fails if they lack [runtimePath],
// which the stub needs.
func catalogPackage(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	var name string
	s := bufio.NewScanner(f)
	for s.Scan() && s.Text() != ")" { // The end of the imports.
		if n, ok := strings.CutPrefix(s.Text(), "package "); ok {
			name = strings.TrimSpace(n)
		}
		if name != "" && strings.HasSuffix(s.Text(), `"`+runtimePath+`"`) {
			return name, nil
		}
	}
	if err := s.Err(); err != nil {
		return "", err
	}
	return "", errors.New("no package clause or import of package runtime")
}

// packageErrors returns the errors of pkg. It drops the compiler output
// that go list adds when it builds export data, if the type checker
// reported the same errors.
func packageErrors(pkg *packages.Package) []packages.Error {
	typeChecked := slices.ContainsFunc(pkg.Errors, func(e packages.Error) bool {
		return e.Kind == packages.TypeError
	})
	if !typeChecked {
		return pkg.Errors
	}
	return slices.DeleteFunc(slices.Clone(pkg.Errors), func(e packages.Error) bool {
		// "# " and the package path head the compiler output.
		return e.Kind == packages.ListError && strings.HasPrefix(e.Msg, "# ")
	})
}

func findBundlePkg(bundleDir string, pkgs []*packages.Package) *packages.Package {
	for _, pkg := range pkgs {
		if isPkgBundle(bundleDir, pkg) {
			return pkg
		}
	}
	return nil
}

// getConstantValue returns the literal value of the constant name declared in package p.
// Empty string is returned if it isn't found, isn't a constant, or has no value.
func getConstantValue(p *packages.Package, name string) string {
	if p == nil || p.Types == nil {
		return ""
	}
	obj := p.Types.Scope().Lookup(name)
	c, ok := obj.(*types.Const)
	if !ok {
		return ""
	}
	val := c.Val()
	if val == nil {
		return ""
	}
	if val.Kind() == constant.String {
		return constant.StringVal(val)
	}
	return val.String()
}

var selectOptionsGender = []string{"male", "female"}

func ICUSelectOptions(argName string) (
	[]string, icumsg.OptionsPresencePolicy, icumsg.OptionUnknownPolicy,
) {
	if strings.HasSuffix(argName, "_gender") {
		return selectOptionsGender,
			icumsg.OptionsPresencePolicyRequired,
			icumsg.OptionUnknownPolicyReject
	}
	return nil, 0, 0
}

var replacerCatalogSuffix = strings.NewReplacer("-", "_")

// CatalogSuffix returns the suffix of the files and the Go variable
// of the catalog of t, as pt_br for pt-BR.
func CatalogSuffix(t locale.Tag) string {
	return strings.ToLower(replacerCatalogSuffix.Replace(t.String()))
}

// FileNameWithLocale returns the name of the file of the catalog of t
// with prefix and extension, as catalog_pt_br.arb.
func FileNameWithLocale(t locale.Tag, prefix, extension string) string {
	return fmt.Sprintf("%s_%s%s", prefix, CatalogSuffix(t), extension)
}

// CollectARBFiles adds the catalogs of the .arb files in bundlePkgDir to scan
// in the order of their names. It reads them in parallel.
// A catalog whose file name isn't [FileNameWithLocale] of its locale is an error:
// Toki would write the catalog to a second file.
func (p *Parser) CollectARBFiles(bundlePkgDir string, scan *Scan) error {
	var names []string
	var tags []locale.Tag
	err := forFileInDir(bundlePkgDir, func(fileName string) error {
		if filepath.Ext(fileName) != ".arb" {
			return nil
		}

		withoutExt := strings.TrimSuffix(fileName, ".arb")
		withoutPrefix, ok := strings.CutPrefix(withoutExt, "catalog_")
		tag, err := icu.ParseLocale(withoutPrefix)
		if !ok || err != nil {
			log.Verbose("ignoring inactive translation file",
				slog.String("file", fileName))
			return nil
		}
		if want := FileNameWithLocale(tag, "catalog", ".arb"); fileName != want {
			return fmt.Errorf("catalog of %s must be named %s: %s",
				tag.String(), want, fileName)
		}

		log.Verbose("translation file detected",
			slog.String("locale", tag.String()),
			slog.String("file", fileName))
		names, tags = append(names, fileName), append(tags, tag)
		return nil
	})
	if err != nil {
		return err
	}

	catalogs := make([]*Catalog, len(names))
	err = sync.Each(len(names), func(i int) (err error) {
		catalogs[i], err = readCatalog(filepath.Join(bundlePkgDir, names[i]), tags[i])
		return err
	})
	// Without the catalogs from the first that failed on, as reading in order would.
	for _, c := range catalogs {
		if c == nil {
			break
		}
		scan.Catalogs.Append(c)
	}
	return err
}

// readCatalog reads the catalog of locale tag from the .arb file at path.
func readCatalog(path string, tag locale.Tag) (*Catalog, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// A decoder keeps state between calls.
	arbFile, err := arb.NewDecoder().Decode(bytes.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("parsing .arb file: %w", err)
	}

	if arbFile.Locale != tag {
		return nil, fmt.Errorf("locale in ARB file (%s) differs from file name (%s): %s",
			arbFile.Locale.String(), tag.String(), filepath.Base(path))
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("determining absolute file path: %w", err)
	}

	catalog := &Catalog{
		ARB:         arbFile,
		ARBFilePath: absPath,
		ARBChecksum: xxhash.Sum64(content),
	}
	catalog.CountIncomplete()
	return catalog, nil
}

// CountIncomplete sets MessagesIncomplete to the number of messages in c
// that are blank or lack plural or select options.
func (c *Catalog) CountIncomplete() {
	var n int64
	for _, msg := range c.ARB.Messages {
		if isMsgIncomplete(c.ARB.Locale, &msg) {
			n++
		}
	}
	c.MessagesIncomplete.Store(n)
}

func isMsgIncomplete(locale locale.Tag, msg *arb.Message) bool {
	if msg.ICUMessage == "" {
		return true // The bundle treats empty messages as missing translations.
	}
	for _, p := range icu.Analyze(
		locale, msg.ICUMessage, msg.ICUMessageTokens, ICUSelectOptions,
	) {
		if p.Missing != nil {
			return true
		}
	}
	return false
}

// classifyNativeMessages counts native-locale messages that are either
// missing from the ARB (out of date — see [CatalogStatistics.MessagesMissing])
// or corrupt (present but disagreeing with the TIK — see
// [CatalogStatistics.MessagesCorrupt]).
// Must be called after CollectARBFiles, collectTexts and upgradeMessages.
func (p *Parser) classifyNativeMessages(scan *Scan) {
	var nativeCatalog *Catalog
	for c := range scan.Catalogs.SeqRead() {
		if c.ARB.Locale == scan.DefaultLocale {
			nativeCatalog = c
			break
		}
	}
	if nativeCatalog == nil {
		return
	}
	for _, i := range scan.TextIndexByID.SeqRead() {
		t := scan.Texts.At(i)
		msg := nativeCatalog.ARB.Messages[t.IDHash]
		expectedICU := p.icuTranslator.TIK2ICU(t.TIK)
		switch {
		case msg.ICUMessage == "":
			// Out of date: TIK exists in source but ARB has no entry.
			nativeCatalog.MessagesMissing.Add(1)
		case tikutil.ProducesCompleteICU(scan.DefaultLocale, t.TIK) &&
			msg.ICUMessage != expectedICU:
			// Corrupt: locked message doesn't match expected ICU.
			nativeCatalog.MessagesCorrupt.Add(1)
		case PlaceholdersMismatch(t.TIK, msg):
			// Corrupt: missing or wrong placeholder metadata.
			nativeCatalog.MessagesCorrupt.Add(1)
		}
	}
}

// PlaceholdersMismatch returns true if the message's placeholder metadata
// doesn't match what the TIK expects (wrong count or missing entries).
func PlaceholdersMismatch(tk tik.TIK, msg arb.Message) bool {
	n := 0
	for range tk.Placeholders() {
		name := fmt.Sprintf("var%d", n)
		if _, ok := msg.Placeholders[name]; !ok {
			return true
		}
		n++
	}
	return len(msg.Placeholders) != n
}

// Placeholders returns the placeholder metadata of the messages of tk.
func Placeholders(tk tik.TIK) map[string]arb.Placeholder {
	placeholders := make(map[string]arb.Placeholder)
	for i, placeholder := range tk.Placeholders() {
		var pl arb.Placeholder
		switch placeholder.Type {
		case tik.TokenTypeText:
			pl.Description = "arbitrary string"
			pl.Type = arb.PlaceholderString
		case tik.TokenTypeTextWithGender:
			pl.Description = "arbitrary string with gender information"
			pl.Type = arb.PlaceholderString
		case tik.TokenTypeInteger:
			pl.Description = "integer"
			pl.Type = arb.PlaceholderInt
			pl.Example = "42"
		case tik.TokenTypeNumber:
			pl.Description = "number"
			pl.Type = arb.PlaceholderNum
			pl.Example = "3.14"
		case tik.TokenTypeCardinalPluralStart:
			pl.Description = "cardinal plural"
			pl.Type = arb.PlaceholderNum
			pl.Example = "2"
		case tik.TokenTypeOrdinal:
			pl.Description = "ordinal"
			pl.Type = arb.PlaceholderNum
			pl.Example = "4"
		case tik.TokenTypeDateFull,
			tik.TokenTypeDateLong,
			tik.TokenTypeDateMedium,
			tik.TokenTypeDateShort:
			pl.Description = "date"
			pl.IsCustomDateFormat = true
			pl.Type = arb.PlaceholderDateTime
		case tik.TokenTypeTimeFull,
			tik.TokenTypeTimeLong,
			tik.TokenTypeTimeMedium,
			tik.TokenTypeTimeShort:
			pl.Description = "time"
			pl.IsCustomDateFormat = true
			pl.Type = arb.PlaceholderDateTime
		case tik.TokenTypeCurrency:
			pl.Description = "currency with amount"
			pl.Type = arb.PlaceholderNum
			pl.Example = "USD(4.00)"
		}
		placeholders[fmt.Sprintf("var%d", i)] = pl
	}
	return placeholders
}

// SetPlaceholders sets the placeholder metadata of msg to that of tk
// and reports whether it changed.
func SetPlaceholders(msg *arb.Message, tk tik.TIK) bool {
	placeholders := Placeholders(tk)
	if maps.EqualFunc(msg.Placeholders, placeholders, func(a, b arb.Placeholder) bool {
		return reflect.DeepEqual(a, b)
	}) {
		return false
	}
	msg.Placeholders = placeholders
	return true
}

// collectTexts adds the TIKs of pkgs to scan and returns the files using TIKs.
// Its errors and logs show positions relative to dir.
func (p *Parser) collectTexts(
	fset *token.FileSet, pkgs []*packages.Package, dir, bundleDir string, scan *Scan,
) (filesWithTIKs map[string]struct{}) {
	filesWithTIKs = make(map[string]struct{})
	seenFiles := make(map[string]struct{})
	textIndexByTIK := make(map[string]int)
	for _, pkg := range pkgs {
		if isPkgBundle(bundleDir, pkg) || isPkgToki(pkg) {
			continue
		}
		for iFile, file := range pkg.Syntax {
			filePath := pkg.CompiledGoFiles[iFile]
			if _, ok := seenFiles[filePath]; ok {
				continue
			}
			seenFiles[filePath] = struct{}{}

			scan.FilesTraversed.Add(1)
			var fileDomain *Domain
			if scan.Domains != nil {
				// cgo compiles a copy in the build cache.
				// Its //line directive names the source file.
				src := fset.Position(file.Package).Filename
				fileDomain = scan.Domains.ForDir(filepath.Dir(src))
			}
			var codeStarts map[int]token.Pos // Computed at the first TIK.
			for _, decl := range file.Decls {
				ast.Inspect(decl, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok {
						return true
					}

					selector, ok := call.Fun.(*ast.SelectorExpr)
					if !ok { // Not a function selector.
						return true
					}

					obj := pkg.TypesInfo.Uses[selector.Sel]
					if obj == nil { // Not the right package and type.
						return true
					}

					methodType, ok := obj.Type().(*types.Signature)
					if !ok {
						return true
					}

					recv := methodType.Recv()
					if recv == nil || !isTokiType(recv.Type(), typeReader) {
						return true // Not the right receiver type.
					}

					funcType := selector.Sel.Name
					posCall := fset.Position(call.Pos())
					argumentOffset := 0
					var tikVal tik.TIK
					switch funcType {
					case FuncTypeString:
						scan.StringCalls.Add(1)
					case FuncTypeWrite:
						argumentOffset = 1
						scan.WriteCalls.Add(1)
					default:
						return true // Not the right methods.
					}
					filesWithTIKs[filePath] = struct{}{}

					tikVal, ok = p.parseTIK(fset, pkg, call, argumentOffset,
						func(pos token.Position, err error) {
							scan.SourceErrors.Append(SourceError{
								Position: pos, Err: fmt.Errorf("TIK: %w", err),
							})
						})
					if !ok {
						return false
					}

					if codeStarts == nil {
						codeStarts = lineCodeStarts(fset, file)
					}
					comment := leadingComment(fset, file, codeStarts, call)

					id := HashMessage(p.hasher, fileDomain, tikVal.Raw)
					log.Verbose(funcType,
						slog.String("pos", log.FmtPos(RelPosition(dir, posCall))))
					_ = scan.TextIndexByID.Access(func(s map[string]int) error {
						if existingIdx, ok := s[id]; ok {
							existing := scan.Texts.At(existingIdx)
							if existing.TIK.Raw != tikVal.Raw {
								scan.SourceErrors.Append(SourceError{
									Position: posCall,
									Err: fmt.Errorf(
										"%w: %q collides with %q (at %s)",
										ErrTIKCollision,
										tikVal.Raw,
										existing.TIK.Raw,
										RelPosition(dir, existing.Position),
									),
								})
								return nil
							}
							known := slices.Contains(existing.Comments, comment)
							return scan.Texts.Access(func(texts []Text) error {
								t := &texts[existingIdx]
								t.Positions = append(t.Positions, posCall)
								if comment != "" && !known {
									t.Comments = append(t.Comments, comment)
								}
								return nil
							})
						}
						// Each domain gives the TIK a different ID, but the bundle
						// looks up translations by TIK and can't tell them apart.
						if existingIdx, ok := textIndexByTIK[tikVal.Raw]; ok {
							existing := scan.Texts.At(existingIdx)
							scan.SourceErrors.Append(SourceError{
								Position: posCall,
								Err: fmt.Errorf(
									"%w: %q (also at %s)",
									ErrTIKInMultipleDomains,
									tikVal.Raw,
									RelPosition(dir, existing.Position),
								),
							})
							return nil
						}
						text := Text{
							Position:  posCall,
							Positions: []token.Position{posCall},
							IDHash:    id,
							TIK:       tikVal,
							Domain:    fileDomain,
						}
						if comment != "" {
							text.Comments = []string{comment}
						}
						index := scan.Texts.Append(text)
						s[id] = index
						textIndexByTIK[tikVal.Raw] = index
						return nil
					})

					return true
				})
			}
			log.Verbose("traversed file", slog.String("file", filePath))
		}
	}
	return filesWithTIKs
}

// checkBundleImports reports each main package that uses TIKs without importing
// bundlePath, each directly or through its imports. Tests are exempt.
func checkBundleImports(
	fset *token.FileSet, pkgs []*packages.Package, bundlePath string,
	filesWithTIKs map[string]struct{}, scan *Scan,
) {
	// Without NeedDeps, imports are stubs with only an ID.
	// Imports outside pkgs have no scanned TIKs and aren't followed.
	byID := make(map[string]*packages.Package, len(pkgs))
	for _, pkg := range pkgs {
		byID[pkg.ID] = pkg
	}
	// reaches returns whether has holds for a package or any it imports.
	reaches := func(has func(*packages.Package) bool) func(*packages.Package) bool {
		memo := make(map[*packages.Package]bool)
		var visit func(pkg *packages.Package) bool
		visit = func(pkg *packages.Package) bool {
			if r, ok := memo[pkg]; ok {
				return r
			}
			r := has(pkg)
			for _, imported := range pkg.Imports {
				if r {
					break
				}
				if loaded, ok := byID[imported.ID]; ok {
					r = visit(loaded)
				}
			}
			memo[pkg] = r
			return r
		}
		return visit
	}
	usesTIKs := reaches(func(pkg *packages.Package) bool {
		return slices.ContainsFunc(pkg.CompiledGoFiles, func(file string) bool {
			_, ok := filesWithTIKs[file]
			return ok
		})
	})
	importsBundle := reaches(func(pkg *packages.Package) bool {
		_, ok := pkg.Imports[bundlePath]
		return ok
	})
	for _, pkg := range pkgs {
		if pkg.Name != "main" || isPkgTest(pkg) || len(pkg.Syntax) == 0 {
			continue
		}
		if !usesTIKs(pkg) || importsBundle(pkg) {
			continue
		}
		scan.SourceErrors.Append(SourceError{
			Position: fset.Position(mainFile(pkg).Package),
			Err:      fmt.Errorf("%w: add import _ %q", ErrBundleNotImported, bundlePath),
		})
	}
}

// isPkgTest reports whether pkg is a test variant, an external test package
// or a generated test main.
func isPkgTest(pkg *packages.Package) bool {
	return pkg.ID != pkg.PkgPath || strings.HasSuffix(pkg.ID, ".test")
}

// mainFile returns the file declaring func main, else the first one.
func mainFile(pkg *packages.Package) *ast.File {
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv == nil && fn.Name.Name == "main" {
				return file
			}
		}
	}
	return pkg.Syntax[0]
}

func mustFmtExpr(e ast.Expr) string {
	var b bytes.Buffer
	err := format.Node(&b, token.NewFileSet(), e)
	if err != nil {
		panic(err)
	}
	return b.String()
}

func (p *Parser) parseTIK(
	fileset *token.FileSet, pkg *packages.Package, call *ast.CallExpr,
	methodArgumentOffset int, onSrcErr FnOnSrcErr,
) (tk tik.TIK, ok bool) {
	arg := call.Args[methodArgumentOffset]
	pos := fileset.Position(arg.Pos())
	tv, ok := pkg.TypesInfo.Types[arg]
	if !ok {
		onSrcErr(pos, errors.New("no type info"))
		return tk, false
	}

	if tv.Value == nil {
		onSrcErr(pos, errors.New("not a constant"))
		return tk, false
	}

	if tv.Type.String() != "string" {
		onSrcErr(pos, errors.New("not a string constant"))
		return tk, false
	}

	tikStr := constant.StringVal(tv.Value)

	tk, err := p.tikParser.Parse(tikStr)
	if err != nil {
		onSrcErr(pos, err)
		return tk, false
	}

	var placeholders []tik.Token
	{
		count := 0
		for range tk.Placeholders() {
			count++
		}
		placeholders = make([]tik.Token, count)
	}
	for i, p := range tk.Placeholders() {
		placeholders[i] = p
	}

	ok = true
	index := 0
	seq, err := iterArgs(call, methodArgumentOffset)
	if err != nil {
		onSrcErr(pos, err)
		return tk, false
	}
	for arg := range seq {
		idx := index
		index++
		if idx >= len(placeholders) {
			onSrcErr(pos, fmt.Errorf(
				"arg %s doesn't match any TIK placeholder",
				mustFmtExpr(arg),
			))
			ok = false
			continue
		}

		placeholder := placeholders[idx]
		switch placeholder.Type {
		case tik.TokenTypeTextWithGender:
			if typName, isStr := isTokiTypeArg(pkg, arg, typeString); !isStr {
				onSrcErr(pos, fmt.Errorf(
					"arg %d must be a String with gender but received: %s",
					idx, typName))
				ok = false
				continue
			}
		case tik.TokenTypeText:
			if typName, isStr := isString(pkg, arg); !isStr {
				onSrcErr(pos, fmt.Errorf("arg %d must be a string but received: %s",
					idx, typName))
				ok = false
				continue
			}

		case tik.TokenTypeInteger:
			if typName, isInt := isInteger(pkg, arg); !isInt {
				onSrcErr(pos, fmt.Errorf("arg %d must be an integer but received: %s",
					idx, typName))
				ok = false
				continue
			}

		case tik.TokenTypeNumber:
			if typName, isFloat := isFloat(pkg, arg); !isFloat {
				onSrcErr(pos, fmt.Errorf("arg %d must be a float but received: %s",
					idx, typName))
				ok = false
				continue
			}

		case tik.TokenTypeCardinalPluralStart,
			tik.TokenTypeOrdinal:
			if typName, isNum := isNumeric(pkg, arg); !isNum {
				onSrcErr(pos, fmt.Errorf("arg %d must be numeric but received: %s",
					idx, typName))
				ok = false
				continue
			}

		case tik.TokenTypeDateFull,
			tik.TokenTypeDateLong,
			tik.TokenTypeDateMedium,
			tik.TokenTypeDateShort,
			tik.TokenTypeTimeFull,
			tik.TokenTypeTimeLong,
			tik.TokenTypeTimeMedium,
			tik.TokenTypeTimeShort:
			if typName, isTime := isTime(pkg, arg); !isTime {
				onSrcErr(pos, fmt.Errorf("arg %d must be time.Time but received: %s",
					idx, typName))
				ok = false
				continue
			}

		case tik.TokenTypeCurrency:
			if typName, isCurrency := isTokiTypeArg(pkg, arg, typeCurrency); !isCurrency {
				onSrcErr(pos, fmt.Errorf(
					"arg %d must be Currency but received: %s",
					idx, typName))
				ok = false
				continue
			}
		}
	}

	offset := index
	if d := len(placeholders) - offset; d > 0 {
		for i, placeholder := range placeholders[offset:] {
			onSrcErr(pos, fmt.Errorf("missing argument %d for placeholder (%s)",
				offset+i, placeholder.Type.String()))
			ok = false
		}
	}

	return tk, ok
}

func iterArgs(call *ast.CallExpr, argOffset int) (iter.Seq[ast.Expr], error) {
	if len(call.Args)+argOffset < 2 {
		return func(yield func(ast.Expr) bool) {}, nil
	}
	isEllipsis := call.Ellipsis.IsValid() // true if passed as slice...
	if isEllipsis && argOffset+1 < len(call.Args) {
		secondArg := call.Args[argOffset+1]
		compositeLit, ok := secondArg.(*ast.CompositeLit)
		if !ok {
			return nil, ErrCantUnpackCompositeLiteral
		}
		// A key may reorder or skip arguments.
		isKeyed := func(e ast.Expr) bool { _, ok := e.(*ast.KeyValueExpr); return ok }
		if slices.ContainsFunc(compositeLit.Elts, isKeyed) {
			return nil, ErrCantUnpackCompositeLiteral
		}
		return func(yield func(ast.Expr) bool) {
			for _, e := range compositeLit.Elts {
				// each elt is an ast.Expr, could be an identifier, call, etc.
				if !yield(e) {
					break
				}
			}
		}, nil
	}
	return func(yield func(ast.Expr) bool) {
		// Iterate over variadic arguments like: foo.String("msg", a, b, c)
		for _, a := range call.Args[argOffset+1:] {
			if !yield(a) {
				break
			}
		}
	}, nil
}

func HashMessage(hash *xxhash.Digest, domain *Domain, tik string) string {
	hash.Reset()
	if domain != nil {
		hashDomainChain(hash, domain)
	}
	_, _ = hash.WriteString(tik)
	return fmt.Sprintf("msg%x", hash.Sum64())
}

// hashDomainChain writes each domain name in root-to-leaf order separated by \x00.
func hashDomainChain(hash *xxhash.Digest, d *Domain) {
	if d.Parent != nil {
		hashDomainChain(hash, d.Parent)
	}
	_, _ = hash.WriteString(d.Name)
	_, _ = hash.WriteString("\x00")
}

func isString(pkg *packages.Package, expr ast.Expr) (actualTypeName string, ok bool) {
	tv, found := pkg.TypesInfo.Types[expr]
	if !found || tv.Type == nil {
		return "", false
	}

	if b, ok := tv.Type.Underlying().(*types.Basic); ok && b.Kind() == types.String {
		return "string", true
	}

	return tv.Type.String(), false
}

// isTokiType reports whether t is the type of package toki that rt reflects.
func isTokiType(t types.Type, rt reflect.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Pkg() != nil && obj.Pkg().Path() == rt.PkgPath() && obj.Name() == rt.Name()
}

// isTokiTypeArg reports whether e has the toki type rt, and returns the name of e's type.
func isTokiTypeArg(
	pkg *packages.Package, e ast.Expr, rt reflect.Type,
) (actualTypeName string, ok bool) {
	tv, found := pkg.TypesInfo.Types[e]
	if !found || tv.Type == nil {
		return "", false
	}
	return tv.Type.String(), isTokiType(tv.Type, rt)
}

func isInteger(pkg *packages.Package, expr ast.Expr) (actualTypeName string, ok bool) {
	tv, ok := pkg.TypesInfo.Types[expr]
	if !ok || tv.Type == nil {
		return "", false
	}

	switch t := tv.Type.Underlying().(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Int, types.Int8, types.Int16, types.Int32, types.Int64,
			types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64,
			types.Uintptr:
			return tv.Type.String(), true
		}
	}
	return tv.Type.String(), false
}

func isFloat(pkg *packages.Package, expr ast.Expr) (actualTypeName string, ok bool) {
	tv, ok := pkg.TypesInfo.Types[expr]
	if !ok || tv.Type == nil {
		return "", false
	}

	switch t := tv.Type.Underlying().(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Float32, types.Float64:
			return tv.Type.String(), true
		}
	}
	return tv.Type.String(), false
}

func isNumeric(pkg *packages.Package, expr ast.Expr) (actualTypeName string, ok bool) {
	tv, ok := pkg.TypesInfo.Types[expr]
	if !ok || tv.Type == nil {
		return "", false
	}

	switch t := tv.Type.Underlying().(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Int, types.Int8, types.Int16, types.Int32, types.Int64,
			types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64,
			types.Uintptr, types.Float32, types.Float64:
			return tv.Type.String(), true
		}
	}
	return tv.Type.String(), false
}

func isTime(pkg *packages.Package, expr ast.Expr) (actualTypeName string, ok bool) {
	tv, found := pkg.TypesInfo.Types[expr]
	if !found || tv.Type == nil {
		return "", false
	}

	named, ok := types.Unalias(tv.Type).(*types.Named)
	if !ok {
		return tv.Type.String(), false
	}

	obj := named.Obj()
	if obj.Pkg() == nil {
		return tv.Type.String(), false
	}

	if obj.Pkg().Path() == "time" && obj.Name() == "Time" {
		return obj.Pkg().Name() + "." + obj.Name(), true // "time.Time"
	}

	// It's a named type, but not time.Time
	return obj.Pkg().Name() + "." + obj.Name(), false
}

// moduleDir returns the module root directory from the first package that has
// module information, or "" if none do.
func moduleDir(pkgs []*packages.Package) string {
	for _, pkg := range pkgs {
		if pkg.Module != nil && pkg.Module.Dir != "" {
			return pkg.Module.Dir
		}
	}
	return ""
}

// isPkgToki reports whether pkg is package toki or its external test.
// Their TIKs aren't the module's texts.
func isPkgToki(pkg *packages.Package) bool {
	path := typeReader.PkgPath()
	return pkg.PkgPath == path || pkg.PkgPath == path+"_test"
}

// isPkgBundle reports whether pkg is the bundle package or one of its test variants.
// bundleDir must be absolute and clean, like the Dir reported by go list.
func isPkgBundle(bundleDir string, pkg *packages.Package) bool {
	return pkg.Dir == bundleDir
}

// RelPosition returns pos with its file relative to dir and slash-separated,
// as cmd/app/main.go. A file outside dir stays as it is.
func RelPosition(dir string, pos token.Position) token.Position {
	if rel, err := filepath.Rel(dir, pos.Filename); err == nil && filepath.IsLocal(rel) {
		pos.Filename = filepath.ToSlash(rel)
	}
	return pos
}

// leadingComment returns the text of the comment group of file that ends on
// the line above call and starts a line, without directives such as //go:.
// codeStarts are the [lineCodeStarts] of file.
func leadingComment(
	fset *token.FileSet, file *ast.File, codeStarts map[int]token.Pos, call ast.Expr,
) string {
	line := fset.Position(call.Pos()).Line
	for _, cg := range file.Comments {
		if cg.Pos() >= call.Pos() {
			break
		}
		if fset.Position(cg.End()).Line != line-1 {
			continue
		}
		start, ok := codeStarts[fset.Position(cg.Pos()).Line]
		if ok && start < cg.Pos() {
			return "" // The comment of the code before it on its line.
		}
		return strings.Join(strings.Fields(cg.Text()), " ")
	}
	return ""
}

// lineCodeStarts returns the position of the first code on each line of file.
func lineCodeStarts(fset *token.FileSet, file *ast.File) map[int]token.Pos {
	starts := make(map[int]token.Pos)
	add := func(p token.Pos) {
		line := fset.Position(p).Line
		if s, ok := starts[line]; !ok || p < s {
			starts[line] = p
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n.(type) {
		case nil, *ast.CommentGroup:
			return false
		}
		add(n.Pos())
		add(n.End() - 1) // A closing bracket.
		return true
	})
	return starts
}

func forFileInDir(dir string, fn func(fileName string) error) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			if err := fn(entry.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}
