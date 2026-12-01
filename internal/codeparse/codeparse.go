package codeparse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"io"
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
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/log"
	"github.com/romshark/toki/internal/pluginhost"
	"github.com/romshark/toki/internal/sync"
	tikutil "github.com/romshark/toki/internal/tik"
	"github.com/romshark/toki/plugin/pluginpb"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/icumsg"
	tik "github.com/romshark/tik/tik-go"
	"golang.org/x/text/language"
	"golang.org/x/tools/go/packages"
)

const (
	FuncTypeString = "String"
	FuncTypeWrite  = "Write"
)

var (
	ErrUnsupportedSelectOption    = errors.New("unsupported select option")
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
	arbDecoder    *arb.Decoder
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
		arbDecoder:    arb.NewDecoder(),
		icuDecoder:    new(icumsg.Tokenizer),
		icuTranslator: translatorICU,
	}
}

type FnOnSrcErr func(pos token.Position, err error)

type Text struct {
	Position token.Position
	TIK      tik.TIK
	IDHash   string
	Comments []string
	Domain   *Domain // The domain this text belongs to (nil if none).
}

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
	// plural/select options (see [IsMsgIncomplete]).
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
}

func NewScan(defaultLocale language.Tag, tokiVersion string) *Scan {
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
	DefaultLocale language.Tag
	Texts         *sync.Slice[Text]
	TextIndexByID *sync.Map[string, int]
	SourceErrors  *sync.Slice[SourceError]
	Catalogs      *sync.Slice[*Catalog]
	Domains       *DomainTree // Domain hierarchy discovered during scan.

	// Plugins holds the results of the projects of the plugins of the module.
	Plugins []PluginScan

	// Unsupported lists the files of the languages that neither Toki nor a plugin
	// supports.
	Unsupported []pluginhost.Unsupported

	// PluginWarnings lists the warnings of the plugins about their files.
	PluginWarnings []pluginhost.Warning
}

// Parse parses Go source code and ARB files to produce a Scan, and runs the plugins
// of the module, which add the texts of the source code in other languages.
// The plugins write their logs to pluginStderr.
// If dir is non-empty, package loading is rooted there instead of the
// process working directory. Callers should prefer passing dir over
// using os.Chdir, which is process-global and unsafe in servers.
func (p *Parser) Parse(
	env []string, dir, pathPattern, bundlePkgPath string, trimpath bool,
	pluginStderr io.Writer,
) (scan *Scan, err error) {
	fset := token.NewFileSet()

	// go list reports package directories spelled like an absolute dir,
	// even through symlinks, which the bundle detection relies on.
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving directory: %w", err)
	}

	conf := &packages.Config{
		Dir: dir,
		Mode: packages.NeedFiles |
			packages.NeedImports |
			packages.NeedSyntax |
			packages.NeedTypes |
			packages.NeedTypesInfo |
			packages.NeedCompiledGoFiles |
			packages.NeedDeps |
			packages.NeedName |
			packages.NeedModule,
		Fset:  fset,
		Tests: true,
		Env:   env,
	}
	pkgs, err := packages.Load(conf, pathPattern+"/...")
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			return nil, fmt.Errorf("errors in package %q: %v", pkg.Name, pkg.Errors)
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

	// packages.Load runs go list in dir.
	// Joining it yields the same path as the bundle's Dir.
	bundleDir := filepath.Join(dir, bundlePkgPath)
	pkgBundle := findBundlePkg(bundleDir, pkgs)
	if pkgBundle != nil {
		log.Verbose("bundle detected", slog.String("directory", pkgBundle.Dir))
		scan.TokiVersion = getConstantValue(pkgBundle, "TokiVersion")
		defaultLocaleString := getConstantValue(pkgBundle, "DefaultLocale")
		defaultLocale, err := language.Parse(defaultLocaleString)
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

	// Trim positions relative to the directory the pattern is rooted in.
	trimDir := filepath.Join(dir, strings.TrimSuffix(pathPattern, "/..."))
	texts := newTextSet(p.hasher, scan)
	filesWithTIKs := p.collectTexts(fset, pkgs, bundleDir, trimDir, trimpath, texts)

	// Without a bundle, there's nothing to import.
	if pkgBundle != nil {
		checkBundleImports(fset, pkgs, pkgBundle.PkgPath, filesWithTIKs,
			trimDir, trimpath, scan)
	}

	if err := p.collectPluginsTexts(
		dir, bundlePkgPath, trimDir, trimpath, pluginStderr, texts,
	); err != nil {
		return scan, err
	}

	p.classifyNativeMessages(scan)

	return scan, nil
}

// PluginScan is the result of a project of a plugin.
type PluginScan struct {
	Project pluginhost.Project

	// ModDir is the absolute path of the module root.
	ModDir string

	// IDs lists the IDs of the texts of the source code of the project, sorted.
	IDs []string

	// BundleMissing reports whether the source code imports the bundle of the
	// project, which doesn't exist yet. The project has no texts.
	BundleMissing bool
}

// collectPluginsTexts runs the plugins of the module in dir, whose Go bundle
// package is at bundlePkgPath relative to dir, and adds their texts to texts.
// The plugins write their logs to stderr.
func (p *Parser) collectPluginsTexts(
	dir, bundlePkgPath, trimDir string, trimpath bool, stderr io.Writer,
	texts *textSet,
) error {
	scan := texts.scan
	project, err := config.ReadProject(dir)
	if err != nil {
		return err
	}
	ctx := context.Background()
	r, err := pluginhost.Resolve(ctx, dir, bundlePkgPath, project, stderr)
	if err != nil {
		return err
	}
	scan.Unsupported, scan.PluginWarnings = r.Unsupported, r.Warnings
	for _, proj := range r.Projects {
		res, err := pluginhost.Analyze(ctx, dir, proj, stderr)
		if errors.Is(err, pluginhost.ErrBundleMissing) {
			scan.Plugins = append(scan.Plugins,
				PluginScan{Project: proj, ModDir: dir, BundleMissing: true})
			continue
		}
		if err != nil {
			return err
		}
		scan.Plugins = append(scan.Plugins, p.collectPluginTexts(
			dir, proj, res, trimDir, trimpath, texts))
	}
	return nil
}

// collectPluginTexts adds the texts and source errors of res, the result of
// project proj of the module in modDir, to texts.
func (p *Parser) collectPluginTexts(
	modDir string, proj pluginhost.Project, res *pluginpb.AnalyzeResponse,
	trimDir string, trimpath bool, texts *textSet,
) PluginScan {
	scan := texts.scan
	position := func(pos *pluginpb.Position) token.Position {
		filename := pos.GetFile()
		if trimpath {
			filename = mustTrimPath(trimDir, filename)
		}
		return token.Position{
			Filename: filename, Line: int(pos.GetLine()), Column: int(pos.GetColumn()),
		}
	}
	ids := make(map[string]struct{}, len(res.Texts))
	for _, t := range res.Texts {
		pos := position(t.Position)
		tk, err := p.tikParser.Parse(t.Tik)
		if err != nil {
			scan.SourceErrors.Append(SourceError{
				Position: pos, Err: fmt.Errorf("TIK: %w", err),
			})
			continue
		}
		var domain *Domain
		if scan.Domains != nil {
			domain = scan.Domains.ForDir(filepath.Dir(t.Position.GetFile()))
		}
		id := texts.add(Text{
			Position: pos, TIK: tk, Comments: t.Comments, Domain: domain,
		})
		if id != "" {
			ids[id] = struct{}{}
		}
	}
	for _, e := range res.Errors {
		scan.SourceErrors.Append(SourceError{
			Position: position(e.Position), Err: errors.New(e.Message),
		})
	}
	scan.FilesTraversed.Add(res.FilesTraversed)
	return PluginScan{Project: proj, ModDir: modDir, IDs: slices.Sorted(maps.Keys(ids))}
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

func (p *Parser) CollectARBFiles(bundlePkgDir string, scan *Scan) error {
	return forFileInDir(bundlePkgDir, func(fileName string) error {
		if filepath.Ext(fileName) != ".arb" {
			return nil
		}

		withoutExt := strings.TrimSuffix(fileName, ".arb")
		withoutPrefix, ok := strings.CutPrefix(withoutExt, "catalog_")
		locale, err := language.Parse(withoutPrefix)
		if !ok || err != nil {
			log.Verbose("ignoring inactive translation file",
				slog.String("file", fileName))
			return nil
		}

		log.Verbose("translation file detected",
			slog.String("locale", locale.String()),
			slog.String("file", fileName))

		path := filepath.Join(bundlePkgDir, fileName)
		f, err := os.OpenFile(path, os.O_RDONLY, 0o644)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()

		arbFile, err := p.arbDecoder.Decode(f)
		if err != nil {
			return fmt.Errorf("parsing .arb file: %w", err)
		}

		if arbFile.Locale != locale {
			return fmt.Errorf("locale in ARB file (%s) differs from file name (%s): %s",
				arbFile.Locale.String(), locale.String(), fileName)
		}

		absPath, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("determining absolute file path: %w", err)
		}

		catalog := &Catalog{ARB: arbFile, ARBFilePath: absPath}

		for _, msg := range arbFile.Messages {
			incomplete := IsMsgIncomplete(scan, arbFile, fileName, &msg)
			if incomplete {
				catalog.MessagesIncomplete.Add(1)
			}
		}

		scan.Catalogs.Append(catalog)

		return nil
	})
}

// IsMsgIncomplete reports whether msg is blank or misses required plural or
// select options. Select options msg mustn't use become source errors in scan.
func IsMsgIncomplete(
	scan *Scan, arbFile *arb.File, fileName string, msg *arb.Message,
) bool {
	return isMsgIncomplete(arbFile.Locale, msg,
		func(indexArgument, indexOption int) error {
			name := msg.ICUMessageTokens[indexArgument+1].String(
				msg.ICUMessage, msg.ICUMessageTokens,
			)
			scan.SourceErrors.Append(SourceError{
				Err: fmt.Errorf("%w: %q", ErrUnsupportedSelectOption, name),
				Position: token.Position{
					Filename: fileName,
				},
			})
			return nil
		})
}

// CountIncomplete sets MessagesIncomplete to the number of messages in c
// that [IsMsgIncomplete] reports. Unlike IsMsgIncomplete, it doesn't report
// rejected select options, which parsing already did.
func (c *Catalog) CountIncomplete() {
	var n int64
	for _, msg := range c.ARB.Messages {
		if isMsgIncomplete(c.ARB.Locale, &msg,
			func(indexArgument, indexOption int) error { return nil }) {
			n++
		}
	}
	c.MessagesIncomplete.Store(n)
}

func isMsgIncomplete(
	locale language.Tag, msg *arb.Message,
	onRejected func(indexArgument, indexOption int) error,
) bool {
	if msg.ICUMessage == "" {
		return true // The bundle treats empty messages as missing translations.
	}
	incomplete := false
	_, _ = icumsg.Analyze(
		locale, msg.ICUMessage, msg.ICUMessageTokens,
		ICUSelectOptions,
		func(index int) error { incomplete = true; return nil },
		onRejected,
	)
	return incomplete
}

// classifyNativeMessages counts native-locale messages that are either
// missing from the ARB (out of date — see [CatalogStatistics.MessagesMissing])
// or corrupt (present but disagreeing with the TIK — see
// [CatalogStatistics.MessagesCorrupt]).
// Must be called after both CollectARBFiles and collectTexts.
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

// textSet adds texts to a scan. Texts of the same TIK in the same domain
// share their ID and are added once.
type textSet struct {
	hasher     *xxhash.Digest
	scan       *Scan
	indexByTIK map[string]int
}

func newTextSet(hasher *xxhash.Digest, scan *Scan) *textSet {
	return &textSet{hasher: hasher, scan: scan, indexByTIK: make(map[string]int)}
}

// add adds t to the scan unless the scan has its ID and returns its ID.
// It returns "" for a TIK whose ID collides with another one and for a TIK of
// another domain, which it reports as source errors.
func (s *textSet) add(t Text) (id string) {
	scan := s.scan
	t.IDHash = HashMessage(s.hasher, t.Domain, t.TIK.Raw)
	_ = scan.TextIndexByID.Access(func(byID map[string]int) error {
		if existingIdx, ok := byID[t.IDHash]; ok {
			existing := scan.Texts.At(existingIdx)
			if existing.TIK.Raw != t.TIK.Raw {
				scan.SourceErrors.Append(SourceError{
					Position: t.Position,
					Err: fmt.Errorf(
						"%w: %q collides with %q (at %s)",
						ErrTIKCollision,
						t.TIK.Raw,
						existing.TIK.Raw,
						existing.Position,
					),
				})
				return nil
			}
			id = t.IDHash
			return nil
		}
		// Each domain gives the TIK a different ID, but the bundle
		// looks up translations by TIK and can't tell them apart.
		if existingIdx, ok := s.indexByTIK[t.TIK.Raw]; ok {
			existing := scan.Texts.At(existingIdx)
			scan.SourceErrors.Append(SourceError{
				Position: t.Position,
				Err: fmt.Errorf(
					"%w: %q (also at %s)",
					ErrTIKInMultipleDomains,
					t.TIK.Raw,
					existing.Position,
				),
			})
			return nil
		}
		index := scan.Texts.Append(t)
		byID[t.IDHash] = index
		s.indexByTIK[t.TIK.Raw] = index
		id = t.IDHash
		return nil
	})
	return id
}

// collectTexts adds the TIKs of pkgs to texts and returns the files using TIKs.
func (p *Parser) collectTexts(
	fset *token.FileSet, pkgs []*packages.Package,
	bundleDir, trimDir string, trimpath bool,
	texts *textSet,
) (filesWithTIKs map[string]struct{}) {
	scan := texts.scan
	filesWithTIKs = make(map[string]struct{})
	seenFiles := make(map[string]struct{})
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
				fileDomain = scan.Domains.ForDir(filepath.Dir(filePath))
			}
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

					if trimpath {
						posCall.Filename = mustTrimPath(trimDir, posCall.Filename)
					}

					log.Verbose(funcType,
						slog.String("pos", log.FmtPos(posCall)))
					texts.add(Text{
						Position: posCall,
						TIK:      tikVal,
						Comments: findLeadingComments(fset, file, call),
						Domain:   fileDomain,
					})

					return true
				})
			}
			log.Verbose("traversed file", slog.String("file", filePath))
		}
	}
	return filesWithTIKs
}

// checkBundleImports reports each main package that uses TIKs, itself or
// through its imports, without importing bundlePath. Tests are exempt.
func checkBundleImports(
	fset *token.FileSet, pkgs []*packages.Package, bundlePath string,
	filesWithTIKs map[string]struct{}, trimDir string, trimpath bool, scan *Scan,
) {
	usesTIKs := make(map[*packages.Package]bool)
	var visit func(pkg *packages.Package) bool
	visit = func(pkg *packages.Package) bool {
		if uses, ok := usesTIKs[pkg]; ok {
			return uses
		}
		uses := slices.ContainsFunc(pkg.CompiledGoFiles, func(file string) bool {
			_, ok := filesWithTIKs[file]
			return ok
		})
		for _, imported := range pkg.Imports {
			if uses {
				break
			}
			uses = visit(imported)
		}
		usesTIKs[pkg] = uses
		return uses
	}
	for _, pkg := range pkgs {
		if pkg.Name != "main" || isPkgTest(pkg) || len(pkg.Syntax) == 0 {
			continue
		}
		if _, ok := pkg.Imports[bundlePath]; ok || !visit(pkg) {
			continue
		}
		pos := fset.Position(mainFile(pkg).Package)
		if trimpath {
			pos.Filename = mustTrimPath(trimDir, pos.Filename)
		}
		scan.SourceErrors.Append(SourceError{
			Position: pos,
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
			tik.TokenTypeOrdinalPlural:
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
		return tv.Type.String(), false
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
		return tv.Type.String(), false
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
		return tv.Type.String(), false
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
		return tv.Type.String(), false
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
		return tv.Type.String(), false
	}

	named, ok := tv.Type.(*types.Named)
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

// mustTrimPath trims the absolute path of dir from s.
func mustTrimPath(dir, s string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		panic(fmt.Errorf("getting absolute path: %w", err))
	}
	return strings.TrimPrefix(s, abs)
}

func findLeadingComments(fset *token.FileSet, file *ast.File, call ast.Expr) []string {
	pos := call.Pos()
	var lines []string
	isImmediatelyAbove := func(commentEnd token.Pos) bool {
		end := fset.Position(commentEnd)
		start := fset.Position(pos)
		return start.Line == end.Line+1
	}
	for _, cg := range file.Comments {
		if cg.End() >= pos {
			continue // Only care about comments strictly before.
		}
		if isImmediatelyAbove(cg.End()) {
			for _, c := range cg.List {
				s := strings.TrimPrefix(c.Text, "//")
				s = strings.TrimSpace(s)
				lines = append(lines, s)
			}
		}
	}
	return lines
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
