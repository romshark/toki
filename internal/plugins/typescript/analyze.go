package typescript

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/buke/typescript-go-internal/pkg/ast"
	"github.com/buke/typescript-go-internal/pkg/bundled"
	"github.com/buke/typescript-go-internal/pkg/checker"
	"github.com/buke/typescript-go-internal/pkg/compiler"
	"github.com/buke/typescript-go-internal/pkg/core"
	"github.com/buke/typescript-go-internal/pkg/scanner"
	"github.com/buke/typescript-go-internal/pkg/tsoptions"
	"github.com/buke/typescript-go-internal/pkg/tspath"
	"github.com/buke/typescript-go-internal/pkg/vfs/osvfs"
	tik "github.com/romshark/tik/tik-go"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/romshark/toki/plugin/pluginpb"
)

// ConfigFiles lists the names of the configuration files that make a project,
// in the order of preference: TypeScript's, and the one of JavaScript projects,
// which allows JavaScript.
var ConfigFiles = []string{"tsconfig.json", "jsconfig.json"}

// configFile returns the path of the configuration file in dir, or "".
func configFile(dir string) string {
	for _, name := range ConfigFiles {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

var (
	ErrNoRuntime = errors.New("the bundle has no runtime")
	ErrNoConfig  = errors.New("no tsconfig.json or jsconfig.json")
)

// analyze returns the texts of the source code in sourceDir, which imports the
// bundle in bundleDir. It returns the code FailedPrecondition for source code
// that imports the bundle before it exists. It writes warnings to stderr.
func analyze(
	ctx context.Context, sourceDir, bundleDir string, stderr io.Writer,
) (*pluginpb.AnalyzeResponse, error) {
	program, err := loadProgram(sourceDir, stderr)
	if err != nil {
		return nil, err
	}
	res := new(pluginpb.AnalyzeResponse)
	runtime := tsPath(filepath.Join(bundleDir, FileRuntime))
	if _, err := os.Stat(filepath.FromSlash(runtime)); errors.Is(err, os.ErrNotExist) {
		if importsBundle(program, sourceDir, bundleDir) {
			return nil, status.Error(codes.FailedPrecondition, ErrNoRuntime.Error())
		}
		return res, nil // Source code that doesn't use Toki.
	}
	runtimeFile := program.GetSourceFile(runtime)
	if runtimeFile == nil {
		// No source file imports the bundle, which leaves no TIKs.
		return res, nil
	}
	c, done := program.GetTypeChecker(ctx)
	defer done()
	a := &analyzer{
		c:            c,
		runtime:      runtimeFile,
		placeholders: exportedType(c, runtimeFile, "Placeholders"),
		tikParser:    tik.NewParser(tik.DefaultConfig),
		res:          res,
	}
	if a.placeholders == nil {
		return nil, fmt.Errorf("%w: it exports no Placeholders", ErrNoRuntime)
	}
	for f := range sourceFiles(program, sourceDir, bundleDir) {
		res.FilesTraversed++
		a.file = f
		f.AsNode().ForEachChild(a.visit)
	}
	return res, nil
}

// sourceFiles yields the files of program in sourceDir that aren't in bundleDir,
// in node_modules or declaration files.
func sourceFiles(
	program *compiler.Program, sourceDir, bundleDir string,
) iter.Seq[*ast.SourceFile] {
	source := tsPath(sourceDir) + "/"
	bundle := tsPath(bundleDir) + "/"
	return func(yield func(*ast.SourceFile) bool) {
		for _, f := range program.SourceFiles() {
			name := f.FileName()
			if f.IsDeclarationFile || !strings.HasPrefix(name, source) ||
				strings.HasPrefix(name, bundle) ||
				strings.Contains(name, "/node_modules/") {
				continue
			}
			if !yield(f) {
				return
			}
		}
	}
}

// importsBundle reports whether a source file of program imports a module of the
// bundle in bundleDir by a relative path.
func importsBundle(program *compiler.Program, sourceDir, bundleDir string) bool {
	bundle := tsPath(bundleDir)
	for f := range sourceFiles(program, sourceDir, bundleDir) {
		dir := path.Dir(f.FileName())
		for _, spec := range f.Imports() {
			s := spec.Text()
			if strings.HasPrefix(s, ".") && path.Dir(path.Join(dir, s)) == bundle {
				return true
			}
		}
	}
	return false
}

// tsPath returns path the way TypeScript spells it.
func tsPath(path string) string {
	return tspath.NormalizePath(filepath.ToSlash(path))
}

func newHost(dir string) compiler.CompilerHost {
	return compiler.NewCompilerHost(
		tsPath(dir), bundled.WrapFS(osvfs.FS()), bundled.LibPath(), nil, nil)
}

// loadConfig reads the configuration file of the source code in dir.
// It writes the errors in the configuration, which leave it usable, to stderr.
// Such as an option that this version of TypeScript doesn't know.
func loadConfig(
	dir string, host compiler.CompilerHost, stderr io.Writer,
) (*tsoptions.ParsedCommandLine, error) {
	file := configFile(dir)
	if file == "" {
		return nil, fmt.Errorf("%w in %s", ErrNoConfig, dir)
	}
	path := tsPath(file)
	config, errs := tsoptions.GetParsedCommandLineOfConfigFile(
		path, new(core.CompilerOptions), nil, host, nil)
	if config == nil {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.String()
		}
		return nil, fmt.Errorf("reading %s: %s", path, strings.Join(msgs, "; "))
	}
	for _, e := range slices.Concat(errs, config.Errors) {
		_, _ = fmt.Fprintf(stderr, "%s: %s\n", path, e.String())
	}
	return config, nil
}

// loadProgram loads the program of the source code in dir.
func loadProgram(dir string, stderr io.Writer) (*compiler.Program, error) {
	host := newHost(dir)
	config, err := loadConfig(dir, host, stderr)
	if err != nil {
		return nil, err
	}
	return compiler.NewProgram(compiler.ProgramOptions{Host: host, Config: config}), nil
}

// exportedType returns the type that file exports as name, or nil.
func exportedType(c *checker.Checker, file *ast.SourceFile, name string) *checker.Type {
	module := file.AsNode().Symbol()
	if module == nil {
		return nil
	}
	for _, s := range c.GetExportsOfModule(module) {
		if s.Name == name {
			return c.GetDeclaredTypeOfSymbol(s)
		}
	}
	return nil
}

// analyzer finds the calls of Reader.t of the runtime in the source files.
type analyzer struct {
	c            *checker.Checker
	runtime      *ast.SourceFile
	placeholders *checker.Type // The interface Placeholders of the runtime.
	tikParser    *tik.Parser
	res          *pluginpb.AnalyzeResponse
	file         *ast.SourceFile // The file the analyzer visits.
}

func (a *analyzer) visit(n *ast.Node) bool {
	if n.Kind == ast.KindCallExpression {
		a.call(n)
	}
	n.ForEachChild(a.visit)
	return false
}

// call adds the text of call, if it calls Reader.t, or reports its errors.
func (a *analyzer) call(call *ast.Node) {
	callee := call.Expression()
	if callee.Kind != ast.KindPropertyAccessExpression || callee.Name().Text() != "t" {
		return // Not a call of a method t.
	}
	sig := a.c.GetResolvedSignature(call)
	if sig == nil || sig.Declaration() == nil ||
		ast.GetSourceFileOfNode(sig.Declaration()) != a.runtime {
		return // Not Reader.t.
	}
	args := call.Arguments()
	if len(args) == 0 {
		a.errorAt(call, "missing TIK")
		return
	}
	for _, arg := range args {
		if arg.Kind == ast.KindSpreadElement {
			a.errorAt(arg, "can't check spread arguments")
			return
		}
	}
	t := a.c.GetTypeAtLocation(args[0])
	if t.Flags()&checker.TypeFlagsStringLiteral == 0 {
		a.errorAt(args[0], "TIK: not a string constant: "+a.c.TypeToString(t))
		return
	}
	raw, _ := t.AsLiteralType().Value().(string)
	tk, err := a.tikParser.Parse(raw)
	if err != nil {
		a.errorAt(args[0], "TIK: "+err.Error())
		return
	}
	if !a.checkArgs(tk, args) {
		return
	}
	a.res.Texts = append(a.res.Texts, &pluginpb.Text{
		Tik:      raw,
		Position: a.position(call),
		Comments: a.comments(call),
	})
}

// checkArgs reports whether args, the arguments of Reader.t, match the
// placeholders of tk, and reports the errors.
func (a *analyzer) checkArgs(tk tik.TIK, args []*ast.Node) (ok bool) {
	var placeholders []tik.Token
	for _, p := range tk.Placeholders() {
		placeholders = append(placeholders, p)
	}
	ok = true
	for i, arg := range args[1:] {
		if i >= len(placeholders) {
			a.errorAt(arg, fmt.Sprintf("arg %s doesn't match any TIK placeholder",
				a.text(arg)))
			ok = false
			continue
		}
		expected := a.placeholderType(placeholders[i].Type)
		actual := a.c.GetTypeAtLocation(arg)
		if !a.c.IsTypeAssignableTo(actual, expected) {
			a.errorAt(arg, fmt.Sprintf("arg %d must be %s but received: %s",
				i, a.c.TypeToString(expected), a.c.TypeToString(actual)))
			ok = false
		}
	}
	for i := len(args) - 1; i < len(placeholders); i++ {
		a.errorAt(args[0], fmt.Sprintf("missing argument %d for placeholder (%s)",
			i, placeholders[i].Type))
		ok = false
	}
	return ok
}

// placeholderType returns the type of the argument of a placeholder of type t,
// which the interface Placeholders of the runtime defines.
func (a *analyzer) placeholderType(t tik.TokenType) *checker.Type {
	var key string
	switch t {
	case tik.TokenTypeText:
		key = "text"
	case tik.TokenTypeTextWithGender:
		key = "name"
	case tik.TokenTypeInteger:
		key = "integer"
	case tik.TokenTypeNumber:
		key = "number"
	case tik.TokenTypeCardinalPluralStart:
		key = "#"
	case tik.TokenTypeOrdinalPlural:
		key = "ordinal"
	case tik.TokenTypeDateFull:
		key = "date-full"
	case tik.TokenTypeDateLong:
		key = "date-long"
	case tik.TokenTypeDateMedium:
		key = "date-medium"
	case tik.TokenTypeDateShort:
		key = "date-short"
	case tik.TokenTypeTimeFull:
		key = "time-full"
	case tik.TokenTypeTimeLong:
		key = "time-long"
	case tik.TokenTypeTimeMedium:
		key = "time-medium"
	case tik.TokenTypeTimeShort:
		key = "time-short"
	case tik.TokenTypeCurrency:
		key = "currency"
	}
	p := a.c.GetPropertyOfType(a.placeholders, key)
	if p == nil {
		// Only an outdated runtime lacks a placeholder.
		return a.c.GetNeverType()
	}
	return a.c.GetTypeOfSymbol(p)
}

func (a *analyzer) errorAt(n *ast.Node, msg string) {
	a.res.Errors = append(a.res.Errors, &pluginpb.SourceError{
		Position: a.position(n), Message: msg,
	})
}

// start returns the position of the first token of n.
func (a *analyzer) start(n *ast.Node) int {
	return scanner.SkipTrivia(a.file.Text(), n.Pos())
}

func (a *analyzer) position(n *ast.Node) *pluginpb.Position {
	line, col := scanner.GetECMALineAndByteOffsetOfPosition(a.file, a.start(n))
	return &pluginpb.Position{
		File:   filepath.FromSlash(a.file.FileName()),
		Line:   int32(line + 1),
		Column: int32(col + 1),
	}
}

// text returns the source code of n.
func (a *analyzer) text(n *ast.Node) string {
	return a.file.Text()[a.start(n):n.End()]
}

func (a *analyzer) line(pos int) int {
	return scanner.GetECMALineOfPosition(a.file, pos)
}

// comments returns the lines of the comments that end on the lines right above
// the line of call, which describe its text for translators.
func (a *analyzer) comments(call *ast.Node) []string {
	line := a.line(a.start(call))
	// The comments lead the outermost node that starts on the line of the call.
	n := call
	for p := call.Parent; p != nil && p.Kind != ast.KindSourceFile; p = p.Parent {
		if a.line(a.start(p)) != line {
			break
		}
		n = p
	}
	var ranges []ast.CommentRange
	if n.Kind == ast.KindJsxExpression {
		ranges = a.jsxComments(n)
	} else {
		ranges = a.commentRanges(n.Pos())
	}
	// Collect the comments from the line above upward, while each ends on the
	// line right above the next one.
	first := len(ranges)
	for i := len(ranges) - 1; i >= 0 && a.line(ranges[i].End()) == line-1; i-- {
		first = i
		line = a.line(ranges[i].Pos())
	}
	var lines []string
	for _, r := range ranges[first:] {
		lines = append(lines, commentLines(a.file.Text()[r.Pos():r.End()], r.Kind)...)
	}
	return lines
}

// commentRanges returns the comments that the trivia at pos holds.
func (a *analyzer) commentRanges(pos int) []ast.CommentRange {
	return slices.Collect(scanner.GetLeadingCommentRanges(
		new(ast.NodeFactory), a.file.Text(), pos))
}

// jsxComments returns the comments that precede the JSX expression n, a child of
// a JSX element, as JSX writes them: in the children of the element that hold
// nothing but comments, as {/* A comment. */}, before n, separated only by
// white space.
func (a *analyzer) jsxComments(n *ast.Node) []ast.CommentRange {
	var children []*ast.Node
	switch p := n.Parent; p.Kind {
	case ast.KindJsxElement:
		children = p.AsJsxElement().Children.Nodes
	case ast.KindJsxFragment:
		children = p.AsJsxFragment().Children.Nodes
	default:
		return nil
	}
	var groups [][]ast.CommentRange
	for i := slices.Index(children, n) - 1; i >= 0; i-- {
		c := children[i]
		if c.Kind == ast.KindJsxText && c.AsJsxText().ContainsOnlyTriviaWhiteSpaces {
			continue
		}
		if c.Kind != ast.KindJsxExpression || c.Expression() != nil {
			break
		}
		// The comment of {/* A comment. */} trails the opening brace on its line.
		// The lines below hold leading comments.
		pos := a.start(c) + 1
		groups = append(groups, slices.Concat(slices.Collect(
			scanner.GetTrailingCommentRanges(new(ast.NodeFactory), a.file.Text(), pos),
		), a.commentRanges(pos)))
	}
	slices.Reverse(groups)
	return slices.Concat(groups...)
}

// commentLines returns the lines of the text of comment c of kind.
func commentLines(c string, kind ast.Kind) []string {
	if kind == ast.KindSingleLineCommentTrivia {
		return []string{strings.TrimSpace(strings.TrimPrefix(c, "//"))}
	}
	c = strings.TrimSuffix(strings.TrimPrefix(c, "/*"), "*/")
	var lines []string
	for l := range strings.Lines(c) {
		// The lines of a JSDoc comment start with *.
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "*"))
		if l != "" || len(lines) > 0 {
			lines = append(lines, l)
		}
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
