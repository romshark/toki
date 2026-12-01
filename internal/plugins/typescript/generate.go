package typescript

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/romshark/toki/plugin"
	"github.com/romshark/toki/plugin/pluginpb"
)

// The files of the bundle.
const (
	FileRuntime = "toki_gen.ts"
	FileBundle  = "bundle_gen.ts"
)

//go:embed toki.ts
var runtimeSource string

// generate returns the files of the bundle of req, whose modules import each other
// with the extension ext, as ".js".
func generate(req *pluginpb.GenerateRequest, ext string) []*pluginpb.File {
	var defaultCatalog string
	for _, c := range req.Catalogs {
		if c.Locale == req.DefaultLocale {
			defaultCatalog = catalogFile(c.Locale)
		}
	}
	files := []*pluginpb.File{
		{Path: FileRuntime, Content: []byte(header(req) + "\n" + runtimeSource)},
		{Path: FileBundle, Content: []byte(bundle(req, ext))},
	}
	for _, c := range req.Catalogs {
		fallback := defaultCatalog
		if c.Locale == req.DefaultLocale {
			fallback = ""
		}
		files = append(files, &pluginpb.File{
			Path:    catalogFile(c.Locale),
			Content: []byte(catalog(req, c, fallback, ext)),
		})
	}
	return files
}

// header returns the comment lines that start each file.
func header(req *pluginpb.GenerateRequest) string {
	var b strings.Builder
	b.WriteString("// " + plugin.GeneratedMarker + "\n")
	for _, l := range req.Header {
		b.WriteString("// " + l + "\n")
	}
	return b.String()
}

// catalogFile returns the name of the catalog file of locale, as catalog_en_us_gen.ts.
func catalogFile(locale string) string {
	return "catalog_" + strings.ToLower(strings.ReplaceAll(locale, "-", "_")) + "_gen.ts"
}

// importPath returns the specifier that imports file from the bundle, with ext.
func importPath(file, ext string) string {
	return "./" + strings.TrimSuffix(file, ".ts") + ext
}

// bundle returns the source of the bundle file, which loads the catalogs.
func bundle(req *pluginpb.GenerateRequest, ext string) string {
	var b strings.Builder
	b.WriteString(header(req))
	runtime := jsString(importPath(FileRuntime, ext))
	fmt.Fprintf(&b, `
import { Bundle, type Reader } from %[1]s;

export type { Currency, Gender, MissingTranslation, Reader, TString } from %[1]s;
export { setMissingTranslation } from %[1]s;

/** tokiVersion is the version of Toki that generated the bundle. */
export const tokiVersion = %[2]s;

/** defaultLocale is the locale of the TIKs. */
export const defaultLocale = %[3]s;

const bundle = new Bundle(defaultLocale, {
`, runtime, jsString(req.TokiVersion), jsString(req.DefaultLocale))
	for _, c := range req.Catalogs {
		fmt.Fprintf(&b, "\t%s: () => import(%s),\n",
			jsString(c.Locale), jsString(importPath(catalogFile(c.Locale), ext)))
	}
	b.WriteString(`});

/** locales lists the locales of the catalogs. */
export const locales: readonly string[] = bundle.locales;

/**
 * match returns the reader of the catalog that best matches locales,
 * which lists BCP 47 locales in the order of preference,
 * as navigator.languages does. Without a match, it returns the reader
 * of the default locale.
 */
export function match(...locales: readonly string[]): Promise<Reader> {
	return bundle.match(...locales);
}
`)
	return b.String()
}

// catalog returns the source of the file of catalog c. If c lacks a message,
// it falls back to the catalog file fallback, unless fallback is "".
func catalog(
	req *pluginpb.GenerateRequest, c *pluginpb.Catalog, fallback, ext string,
) string {
	missing := false
	for _, m := range c.Messages {
		missing = missing || len(m.Parts) == 0
	}
	var b strings.Builder
	b.WriteString(header(req))
	fmt.Fprintf(&b, "\nimport type { Catalog } from %s;\n",
		jsString(importPath(FileRuntime, ext)))
	if missing && fallback != "" {
		fmt.Fprintf(&b, "import fallback from %s;\n", jsString(importPath(fallback, ext)))
	}
	fmt.Fprintf(&b, "\nconst catalog: Catalog = {\n\tlocale: %s,\n", jsString(c.Locale))
	if missing && fallback != "" {
		b.WriteString("\tfallback,\n")
	}
	var messages strings.Builder
	for _, m := range c.Messages {
		if len(m.Parts) == 0 {
			continue // The reader falls back to the default locale.
		}
		fmt.Fprintf(&messages, "\t\t%s: %s,\n", jsString(m.Tik), message(m.Parts))
	}
	if messages.Len() == 0 {
		b.WriteString("\tmessages: {},\n")
	} else {
		b.WriteString("\tmessages: {\n" + messages.String() + "\t},\n")
	}
	b.WriteString("};\n\nexport default catalog;\n")
	return b.String()
}

// message returns the function that writes the message of parts.
func message(parts []*pluginpb.Part) string {
	w := messageWriter{indent: 3}
	if !hasBranches(parts) {
		expr := w.concat(parts, nil)
		return w.params() + " => " + expr
	}
	w.b.WriteString("{\n")
	w.line(`let s = "";`)
	w.statements(parts, nil)
	w.line("return s;")
	w.indent--
	w.line("}")
	return w.params() + " => " + strings.TrimRight(w.b.String(), "\n")
}

// hasBranches reports whether parts has a plural or a select.
func hasBranches(parts []*pluginpb.Part) bool {
	for _, p := range parts {
		switch p.Kind.(type) {
		case *pluginpb.Part_Plural, *pluginpb.Part_Select:
			return true
		}
	}
	return false
}

// messageWriter writes the body of the function of a message, whose parameters
// are the arguments a and the formatter f.
type messageWriter struct {
	b            strings.Builder
	indent       int
	usesA, usesF bool
}

// params returns the parameters of the function, without the unused ones.
func (w *messageWriter) params() string {
	switch {
	case w.usesF:
		return "(a, f)"
	case w.usesA:
		return "(a)"
	}
	return "()"
}

func (w *messageWriter) line(s string) {
	w.b.WriteString(strings.Repeat("\t", w.indent))
	w.b.WriteString(s)
	w.b.WriteByte('\n')
}

// arg returns the expression of the argument at index.
func (w *messageWriter) arg(index int32) string {
	w.usesA = true
	return "a[" + strconv.Itoa(int(index)) + "]"
}

// call returns the expression that calls method of the formatter with args.
func (w *messageWriter) call(method string, args ...string) string {
	w.usesF = true
	return "f." + method + "(" + strings.Join(args, ", ") + ")"
}

// concat returns the expression that concatenates parts, which have no branches.
// plural is the innermost plural, which a '#' writes the number of.
func (w *messageWriter) concat(parts []*pluginpb.Part, plural *pluginpb.Plural) string {
	if len(parts) == 0 {
		return `""`
	}
	exprs := make([]string, len(parts))
	for i, p := range parts {
		exprs[i] = w.expr(p, plural)
	}
	return strings.Join(exprs, " + ")
}

// expr returns the expression of p, a string, which isn't a branch.
func (w *messageWriter) expr(p *pluginpb.Part, plural *pluginpb.Plural) string {
	switch k := p.Kind.(type) {
	case *pluginpb.Part_Text:
		return jsString(k.Text)
	case *pluginpb.Part_PluralNumber:
		if plural == nil {
			return `"#"`
		}
		return w.call("number", w.withOffset(w.arg(plural.Index), plural.Offset)...)
	case *pluginpb.Part_Argument:
		a := w.arg(k.Argument.Index)
		switch k.Argument.Format {
		case pluginpb.Format_FORMAT_NUMBER:
			return w.call("number", a)
		case pluginpb.Format_FORMAT_INTEGER:
			return w.call("integer", a)
		case pluginpb.Format_FORMAT_CURRENCY:
			return w.call("currency", a)
		case pluginpb.Format_FORMAT_DATE:
			return w.call("date", a, jsString(style(k.Argument.Style)))
		case pluginpb.Format_FORMAT_TIME:
			return w.call("time", a, jsString(style(k.Argument.Style)))
		}
		return w.call("text", a)
	}
	panic(fmt.Errorf("unexpected part %T", p.Kind))
}

// withOffset returns the arguments of a formatter method for a number minus offset.
func (w *messageWriter) withOffset(arg string, offset uint64) []string {
	if offset == 0 {
		return []string{arg}
	}
	return []string{arg, strconv.FormatUint(offset, 10)}
}

func style(s pluginpb.Style) string {
	switch s {
	case pluginpb.Style_STYLE_FULL:
		return "full"
	case pluginpb.Style_STYLE_LONG:
		return "long"
	case pluginpb.Style_STYLE_SHORT:
		return "short"
	}
	return "medium"
}

// statements writes the statements that append parts to s.
// plural is the innermost plural, which a '#' writes the number of.
func (w *messageWriter) statements(parts []*pluginpb.Part, plural *pluginpb.Plural) {
	for i := 0; i < len(parts); {
		switch k := parts[i].Kind.(type) {
		case *pluginpb.Part_Plural:
			w.plural(k.Plural)
			i++
		case *pluginpb.Part_Select:
			w.selectArg(k.Select, plural)
			i++
		default:
			// Append the parts up to the next branch at once.
			end := i + 1
			for end < len(parts) && !hasBranches(parts[end:end+1]) {
				end++
			}
			exprs := make([]string, 0, end-i)
			for _, p := range parts[i:end] {
				exprs = append(exprs, w.expr(p, plural))
			}
			w.line("s += " + strings.Join(exprs, " + ") + ";")
			i = end
		}
	}
}

func (w *messageWriter) plural(p *pluginpb.Plural) {
	arg := w.arg(p.Index)
	var exact, categories []*pluginpb.PluralOption
	for _, o := range p.Options {
		if _, ok := o.Selector.(*pluginpb.PluralOption_Exact); ok {
			exact = append(exact, o)
		} else {
			categories = append(categories, o)
		}
	}
	// Exact options match the argument before the offset is subtracted
	// and take precedence over the categories.
	for i, o := range exact {
		cond := arg + " === " + strconv.FormatFloat(o.GetExact(), 'g', -1, 64)
		if i == 0 {
			w.line("if (" + cond + ") {")
		} else {
			w.indent--
			w.line("} else if (" + cond + ") {")
		}
		w.indent++
		w.statements(o.Parts, p)
	}
	if len(exact) > 0 {
		w.indent--
		w.line("} else {")
		w.indent++
	}
	if len(categories) == 1 && categories[0].GetCategory() == "other" {
		// The category doesn't matter.
		w.statements(categories[0].Parts, p)
	} else {
		w.categories(p, arg, categories)
	}
	if len(exact) > 0 {
		w.indent--
		w.line("}")
	}
}

// categories writes the switch on the plural category of arg, the argument of p,
// with the options of categories.
func (w *messageWriter) categories(
	p *pluginpb.Plural, arg string, categories []*pluginpb.PluralOption,
) {
	method := "cardinal"
	if p.Ordinal {
		method = "ordinal"
	}
	w.line("switch (" + w.call(method, w.withOffset(arg, p.Offset)...) + ") {")
	for _, o := range categories {
		if c := o.GetCategory(); c != "other" {
			w.line("case " + jsString(c) + ":")
			w.indent++
			w.statements(o.Parts, p)
			w.line("break;")
			w.indent--
		}
	}
	for _, o := range categories {
		if o.GetCategory() == "other" {
			w.line("default:")
			w.indent++
			w.statements(o.Parts, p)
			w.indent--
		}
	}
	w.line("}")
}

// selectArg writes the switch of s. plural is the innermost plural.
func (w *messageWriter) selectArg(s *pluginpb.Select, plural *pluginpb.Plural) {
	method := "text"
	if s.Gender {
		method = "gender"
	}
	w.line("switch (" + w.call(method, w.arg(s.Index)) + ") {")
	for _, o := range s.Options {
		if o.Value != "other" {
			w.line("case " + jsString(o.Value) + ":")
			w.indent++
			w.statements(o.Parts, plural)
			w.line("break;")
			w.indent--
		}
	}
	for _, o := range s.Options {
		if o.Value == "other" {
			w.line("default:")
			w.indent++
			w.statements(o.Parts, plural)
			w.indent--
		}
	}
	w.line("}")
}

// jsString returns s as a JavaScript string literal.
func jsString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		panic(err) // A string always encodes.
	}
	return strings.TrimSuffix(b.String(), "\n")
}
