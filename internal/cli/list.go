package cli

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"go/token"
	"io"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cespare/xxhash/v2"
	"github.com/fatih/color"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/cldr/plural"
	"github.com/romshark/icumsg"
	"github.com/romshark/tik/tik-go"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/internal/log"
)

// List implements the command `toki list`.
type List struct{}

// The statuses of the messages that toki list lists.
const (
	statusBlank      = "blank"      // The message has no text.
	statusIncomplete = "incomplete" // The message lacks plural or select options.
	statusComplete   = "complete"   // The message has all its options.
)

// listStatuses holds the statuses in the order of the key status of -sort.
var listStatuses = []string{statusBlank, statusIncomplete, statusComplete}

// sortKey is a key of -sort.
type sortKey struct {
	name    string
	compare func(a, b listMessage) int
}

// sortKeys holds the keys of -sort.
var sortKeys = []sortKey{
	{"locale", func(a, b listMessage) int { return strings.Compare(a.Locale, b.Locale) }},
	{"position", func(a, b listMessage) int {
		return comparePositions(a.first, b.first)
	}},
	{"id", func(a, b listMessage) int { return strings.Compare(a.ID, b.ID) }},
	{"domain", func(a, b listMessage) int { return strings.Compare(a.Domain, b.Domain) }},
	{"status", func(a, b listMessage) int {
		return cmp.Compare(slices.Index(listStatuses, a.Status),
			slices.Index(listStatuses, b.Status))
	}},
}

// listField is a field of -format.
type listField struct {
	name  string
	value func(m listMessage) string
}

// listFields holds the fields of -format.
var listFields = []listField{
	{"status", func(m listMessage) string { return m.Status }},
	{"locale", func(m listMessage) string { return m.Locale }},
	{"id", func(m listMessage) string { return m.ID }},
	{"position", func(m listMessage) string { return m.Positions[0] }},
	{"file", func(m listMessage) string { return m.first.Filename }},
	{"line", func(m listMessage) string { return strconv.Itoa(m.first.Line) }},
	{"column", func(m listMessage) string { return strconv.Itoa(m.first.Column) }},
	{"text", func(m listMessage) string { return cmp.Or(m.Message, m.Source) }},
	{"message", func(m listMessage) string { return m.Message }},
	{"missing", func(m listMessage) string { return strings.Join(m.Missing, ", ") }},
	{"source", func(m listMessage) string { return m.Source }},
	{"description", func(m listMessage) string { return m.Description }},
	{"context", func(m listMessage) string { return m.Context }},
	{"domain", func(m listMessage) string { return m.Domain }},
	{"positions", func(m listMessage) string { return strings.Join(m.Positions, ", ") }},
	{"plural-options", func(m listMessage) string {
		return strings.Join(m.PluralOptions, ", ")
	}},
	{"selectordinal-options", func(m listMessage) string {
		return strings.Join(m.SelectOrdinalOptions, ", ")
	}},
}

// listFieldNames returns the fields of -format as they are written in it,
// as {status}.
func listFieldNames() []string {
	names := make([]string, len(listFields))
	for i, f := range listFields {
		names[i] = "{" + f.name + "}"
	}
	return names
}

// formatPart is a part of a parsed -format: literal text or a field.
type formatPart struct {
	literal string
	field   *listField // The field, nil for text.
	quote   bool       // Whether to quote the value, as Go does.
}

// The colors of the parts of the messages of toki list in a terminal.
const (
	colorPosition = color.Bold
	colorLocale   = color.FgCyan
	colorID       = color.Faint
	colorOption   = color.FgMagenta // The plural and select options that are missing.
)

// statusColor returns the color of status in a terminal.
func statusColor(status string) color.Attribute {
	switch status {
	case statusBlank:
		return color.FgRed
	case statusIncomplete:
		return color.FgYellow
	}
	return color.FgGreen
}

// listFlagConflicts holds the pairs of flags of toki list that exclude each other.
var listFlagConflicts = [][2]string{
	{"format", "json"},
	{"summary", "format"},
	{"summary", "status"},
	{"summary", "sort"},
	{"summary", "offset"},
	{"summary", "limit"},
}

// messageList is the list of toki list, as -json prints it.
type messageList struct {
	// Total counts the messages to list, of which Messages may hold fewer.
	Total int `json:"total"`
	// Domains maps the full names of the domains of Messages to their descriptions.
	// It leaves out the domains without one.
	Domains  map[string]string `json:"domains,omitempty"`
	Messages []listMessage     `json:"messages"`
}

// listMessage is a message of a catalog. JSON leaves out its empty fields,
// which lets -json=fields clear those it leaves out.
type listMessage struct {
	Locale string `json:"locale,omitempty"`
	ID     string `json:"id,omitempty"`
	Status string `json:"status,omitempty"`
	// Message is the message in the catalog of Locale, empty when it is blank.
	Message string `json:"message,omitempty"`
	// Missing lists the options that the plural and select arguments of Message lack.
	Missing []string `json:"missing,omitempty"`
	// Source is the message in the catalog of the default locale.
	Source      string `json:"source,omitempty"`
	Description string `json:"description,omitempty"`
	Context     string `json:"context,omitempty"`
	Domain      string `json:"domain,omitempty"`
	// Positions holds the calls with the TIK as "file:line:column",
	// with the file relative to the module.
	Positions []string `json:"positions,omitempty"`
	// PluralOptions lists the cardinal plural options of Locale when the message
	// is blank and Source has a plural argument.
	PluralOptions []string `json:"plural-options,omitempty"`
	// SelectOrdinalOptions lists the ordinal plural options of Locale when the
	// message is blank and Source has a selectordinal argument.
	SelectOrdinalOptions []string `json:"selectordinal-options,omitempty"`

	// The first of Positions, which the key position sorts by.
	first token.Position
}

// listJSONFields returns the fields of the messages that -json=fields selects:
// the JSON keys of [listMessage], in its order.
func listJSONFields() []string {
	t := reflect.TypeFor[listMessage]()
	names := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		if name := jsonKey(t.Field(i)); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// jsonKey returns the JSON key of f, or "" for a field that JSON leaves out.
func jsonKey(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	return name
}

// keepJSONFields clears the fields of the messages of list that fields,
// a list of [listJSONFields], leaves out, which JSON then leaves out too.
// It also clears the domains, which describe the field domain.
func (list *messageList) keepJSONFields(fields []string) {
	if !slices.Contains(fields, "domain") {
		list.Domains = nil
	}
	t := reflect.TypeFor[listMessage]()
	for i := range list.Messages {
		m := reflect.ValueOf(&list.Messages[i]).Elem()
		for j := range t.NumField() {
			name := jsonKey(t.Field(j))
			if name != "" && !slices.Contains(fields, name) {
				m.Field(j).SetZero()
			}
		}
	}
}

// optionalValue is the value of a flag that works as a boolean flag,
// and may take a value after =, as -json=id,source.
type optionalValue struct {
	enabled bool
	value   string // The value after =, "" for none.
}

func (f *optionalValue) IsBoolFlag() bool { return true }

func (f *optionalValue) String() string {
	switch {
	case !f.enabled:
		return "false"
	case f.value == "":
		return "true"
	}
	return f.value
}

func (f *optionalValue) Set(s string) error {
	if b, err := strconv.ParseBool(s); err == nil {
		f.enabled, f.value = b, ""
		return nil
	}
	f.enabled, f.value = true, s
	return nil
}

// statusCounts counts messages by status.
type statusCounts struct {
	Blank      int `json:"blank"`
	Incomplete int `json:"incomplete"`
	Complete   int `json:"complete"`
}

// add counts a message with status.
func (c *statusCounts) add(status string) {
	switch status {
	case statusBlank:
		c.Blank++
	case statusIncomplete:
		c.Incomplete++
	default:
		c.Complete++
	}
}

// catalogSummary is the summary of toki list -summary, as -json prints it:
// the counts of all the messages and of those of each locale,
// with -summary=domain of each domain and locale.
type catalogSummary struct {
	statusCounts
	Locales []localeCounts `json:"locales"`
}

// localeCounts counts the messages of the catalog of Locale,
// with -summary=domain only those of the TIKs of Domain.
type localeCounts struct {
	Domain string `json:"domain,omitempty"`
	Locale string `json:"locale"`
	statusCounts
}

// listOptions selects the messages that toki list lists and sets their order.
type listOptions struct {
	// The locales of the catalogs, nil for all.
	locales []locale.Tag
	// The full names of the domains of the TIKs, nil for all.
	// A name followed by .* selects the domain and its subdomains.
	domains []string
	// The slash-separated paths of the files and directories with the calls
	// with the TIKs, relative to the module, nil for all.
	paths []string
	// The statuses of the messages.
	statuses []string
	// Matches the source or the message, nil for all.
	match *regexp.Regexp
	// The orders of the keys of -sort, then of locale and position.
	order []func(a, b listMessage) int
	// The number of messages at the start of the list to leave out.
	offset int
	// The most messages to list after offset, 0 for all.
	limit int
}

// Run runs the command of osArgs. It prints the list in the language of tr,
// or with -json as JSON in English, to stdout.
func (*List) Run(osArgs, env []string, tr toki.Reader, stderr, stdout io.Writer) Result {
	fs := newFlagSet("list")
	// The usage of a flag. Keep BCP 47.
	localeFlag := fs.String("locale", "", tr.String(
		"lists only the messages of the catalogs of these comma-separated "+
			"BCP 47 locales"))
	// The usage of a flag. Keep toki.cli, the name of a domain, and toki.*.
	domainFlag := fs.String("domain", "", tr.String(
		"lists only the messages of the TIKs of these comma-separated domains, "+
			"as toki.cli, or toki.* for toki and its subdomains"))
	// The usage of a flag.
	pathFlag := fs.String("path", "", tr.String(
		"lists only the messages of the TIKs called in these comma-separated "+
			"files and directories, relative to the module"))
	// The usage of a flag. Keep blank, incomplete and complete, its values.
	statusFlag := fs.String("status", statusBlank+","+statusIncomplete, tr.String(
		"lists only the messages with these comma-separated statuses: "+
			"blank, incomplete, complete"))
	// The usage of a flag. Keep locale, position, id, domain and status, its values,
	// and -status.
	sortFlag := fs.String("sort", "locale,position", tr.String(
		"sorts the messages by these comma-separated keys: "+
			"locale, position, id, domain, status, each in reverse order "+
			"after -, as -status"))
	// The usage of a flag.
	matchFlag := fs.String("match", "", tr.String(
		"lists only the messages whose source or translation matches "+
			"this regular expression"))
	// The usage of a flag.
	offset := fs.Uint("offset", 0, tr.String(
		"leaves out this many messages at the start of the list"))
	// The usage of a flag.
	limit := fs.Uint("limit", 50, tr.String(
		"lists at most this many messages, 0 for all"))
	// The usage of a flag. The placeholders are the fields of the format,
	// as "{status}, {locale}", and a quoted field, "{text:q}", which stay as they
	// are. Keep :q.
	formatFlag := fs.String("format", "", tr.String(
		"prints each message in this format instead, of text and the fields {text}, "+
			"each quoted with :q after its name, as {text}",
		strings.Join(listFieldNames(), ", "), "{text:q}"))
	var summary optionalValue
	// The usage of a flag, as -summary or -summary=domain. Keep =domain.
	fs.Var(&summary, "summary", tr.String(
		"prints the numbers of blank, incomplete and complete messages "+
			"of each locale instead of the messages, with =domain "+
			"of each domain and locale"))
	var jsonOut optionalValue
	// The usage of a flag, as -json or -json=id,source. The placeholder lists
	// the fields, as "locale, id", which stay as they are. Keep =.
	fs.Var(&jsonOut, "json", tr.String(
		"enables JSON output, with only these comma-separated fields "+
			"of the messages after =: {text}", strings.Join(listJSONFields(), ", ")))
	// The usage of a flag.
	bundlePkg := fs.String("b", config.DefaultBundlePkgPath, tr.String(
		"path to generated Go bundle package"))
	if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:])); err != nil {
		return Result{Err: err}
	}
	// The flags of the arguments, without the booleans set to false.
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			set[f.Name] = f.Value.String() != "false"
			return
		}
		set[f.Name] = true
	})
	for _, flags := range listFlagConflicts {
		if set[flags[0]] && set[flags[1]] {
			return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
				&FlagConflictError{Flags: flags})}
		}
	}
	if summary.enabled && jsonOut.value != "" { // The summary has no fields of messages.
		return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
			&FlagConflictError{Flags: [2]string{"summary", "json=" + jsonOut.value}})}
	}

	result := Result{JSON: jsonOut.enabled}
	log.SetWriter(stderr, jsonOut.enabled)
	tr = logReader(tr, jsonOut.enabled)

	modDir, err := filepath.Abs(".")
	if err != nil {
		result.Err = fmt.Errorf("resolving working directory: %w", err)
		return result
	}
	opts, err := parseListOptions(*localeFlag, *domainFlag, *statusFlag, *sortFlag,
		*matchFlag)
	if err == nil {
		opts.paths, err = parsePaths(modDir, *pathFlag)
	}
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
		return result
	}
	opts.offset, opts.limit = int(*offset), int(*limit)
	if summary.enabled {
		opts.statuses, opts.limit = listStatuses, 0 // The summary counts them all.
	}
	format, err := parseFormat(*formatFlag)
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
		return result
	}
	jsonFields, err := parseChoices("json", jsonOut.value, listJSONFields())
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
		return result
	}
	summaryBy, err := parseChoices("summary", summary.value, []string{"domain"})
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
		return result
	}
	byDomain := summaryBy != nil

	parser := codeparse.NewParser(xxhash.New(),
		tik.NewParser(tik.DefaultConfig), tik.NewICUTranslator(tik.DefaultConfig))
	scan, err := parser.Parse(env, modDir, ".", *bundlePkg, false)
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrAnalyzingSource, err)
		return result
	}
	if scan.SourceErrors.Len() > 0 {
		logSourceErrors(tr, scan)
		result.Err = ErrSourceErrors
		return result
	}

	list, err := newMessageList(scan, opts, modDir)
	if err != nil {
		result.Err = err
		return result
	}
	switch {
	case summary.enabled && jsonOut.enabled:
		result.Err = encodeJSON(stdout, newCatalogSummary(scan, opts, list, byDomain))
		return result
	case summary.enabled:
		printSummary(tr, stdout, newCatalogSummary(scan, opts, list, byDomain),
			byDomain, colorful(env, stdout))
		return result
	case jsonOut.enabled:
		if jsonFields != nil {
			list.keepJSONFields(jsonFields)
		}
		result.Err = encodeJSON(stdout, list)
		return result
	case format != nil:
		// Programs read the messages from stdout, people the footer on stderr.
		printFormat(stdout, list, format, colorful(env, stdout))
		_, _ = io.WriteString(stderr, listFooter(tr, list, opts, colorful(env, stderr)))
		return result
	}
	printList(tr, stdout, list, opts, colorful(env, stdout))
	return result
}

// encodeJSON writes v to w as indented JSON.
func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // Messages and descriptions hold <, > and &.
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// parseFormat splits format, the value of -format, into its text and its fields,
// as {status}, or {status:q} to quote the field. A { without a } after it is text.
func parseFormat(format string) (parts []formatPart, err error) {
	for rest := format; rest != ""; {
		text, field, ok := strings.Cut(rest, "{")
		field, after, closed := strings.Cut(field, "}")
		if !ok || !closed {
			return append(parts, formatPart{literal: rest}), nil
		}
		name, verb, quote := strings.Cut(field, ":")
		if quote && verb != "q" {
			return nil, &ChoiceFlagError{
				Flag: "format", Value: format, Choice: verb, Choices: []string{"q"},
			}
		}
		i := slices.IndexFunc(listFields,
			func(f listField) bool { return f.name == name })
		if i < 0 {
			return nil, &ChoiceFlagError{
				Flag: "format", Value: format, Choice: "{" + name + "}",
				Choices: listFieldNames(),
			}
		}
		parts = append(parts, formatPart{literal: text},
			formatPart{field: &listFields[i], quote: quote})
		rest = after
	}
	return parts, nil
}

// parseListOptions parses the values of the flags of toki list that select
// and order the messages, except -path. An empty list of statuses selects
// all of them. A key of sort after - sorts in reverse order. Ties of the keys
// of sort keep the order of the locales, then that of the first calls with the TIKs.
func parseListOptions(
	locales, domains, statuses, sort, match string,
) (listOptions, error) {
	opts := listOptions{domains: splitList(domains)}
	for _, l := range splitList(locales) {
		tag, err := config.ParseLocaleFlag("locale", l)
		if err != nil {
			return opts, err
		}
		opts.locales = append(opts.locales, tag)
	}

	var err error
	if opts.statuses, err = parseChoices("status", statuses, listStatuses); err != nil {
		return opts, err
	}
	if opts.statuses == nil {
		opts.statuses = listStatuses
	}

	for _, item := range append(splitList(sort), "locale", "position") {
		name, reverse := strings.CutPrefix(item, "-")
		i := slices.IndexFunc(sortKeys, func(k sortKey) bool { return k.name == name })
		if i < 0 {
			names := make([]string, len(sortKeys))
			for i, k := range sortKeys {
				names[i] = k.name
			}
			return opts, &ChoiceFlagError{
				Flag: "sort", Value: sort, Choice: name, Choices: names,
			}
		}
		compare := sortKeys[i].compare
		if reverse {
			compare = func(a, b listMessage) int { return sortKeys[i].compare(b, a) }
		}
		opts.order = append(opts.order, compare)
	}

	if match != "" {
		if opts.match, err = regexp.Compile(match); err != nil {
			return opts, &FlagValueError{Flag: "match", Value: match, Err: err}
		}
	}
	return opts, nil
}

// parsePaths returns the files and directories of paths, the value of -path,
// as slash-separated paths relative to modDir, the directory of the module.
// They must exist in the module, and may be relative to it or absolute.
func parsePaths(modDir, paths string) (rel []string, err error) {
	items := splitList(paths)
	if items == nil {
		return nil, nil
	}
	// Symbolic links, as /var to /private/var on macOS, give a path several names.
	root, err := filepath.EvalSymlinks(modDir)
	if err != nil {
		return nil, fmt.Errorf("resolving module directory: %w", err)
	}
	for _, p := range items {
		abs, err := filepath.Abs(p)
		if err == nil {
			abs, err = filepath.EvalSymlinks(abs)
		}
		if err != nil {
			return nil, &FlagValueError{Flag: "path", Value: p, Err: err}
		}
		r, err := filepath.Rel(root, abs)
		if err != nil || !filepath.IsLocal(r) {
			return nil, &OutsideModuleError{Path: p}
		}
		rel = append(rel, filepath.ToSlash(r))
	}
	return rel, nil
}

// parseChoices returns the items of value, the value of the flag name,
// which must each be one of choices.
func parseChoices(name, value string, choices []string) ([]string, error) {
	items := splitList(value)
	for _, item := range items {
		if !slices.Contains(choices, item) {
			return nil, &ChoiceFlagError{
				Flag: name, Value: value, Choice: item, Choices: choices,
			}
		}
	}
	return items, nil
}

// splitList returns the comma-separated items of s without the spaces
// around them, leaving out empty ones.
func splitList(s string) (items []string) {
	for item := range strings.SplitSeq(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// toTranslate reports whether opts lists only messages to translate.
func (opts listOptions) toTranslate() bool {
	return !slices.Contains(opts.statuses, statusComplete)
}

// selectsDomain reports whether opts lists the messages of the TIKs
// of the domain with the full name domain.
func (opts listOptions) selectsDomain(domain string) bool {
	if opts.domains == nil {
		return true
	}
	for _, d := range opts.domains {
		if parent, ok := strings.CutSuffix(d, ".*"); ok {
			if domain == parent || strings.HasPrefix(domain, parent+".") {
				return true
			}
		} else if domain == d {
			return true
		}
	}
	return false
}

// selectsPosition reports whether opts lists the messages of the TIKs called
// at pos, whose file is relative to the module.
func (opts listOptions) selectsPosition(pos token.Position) bool {
	if opts.paths == nil {
		return true
	}
	for _, p := range opts.paths {
		if p == "." || pos.Filename == p || strings.HasPrefix(pos.Filename, p+"/") {
			return true
		}
	}
	return false
}

// selects reports whether opts lists m.
func (opts listOptions) selects(m listMessage) bool {
	return slices.Contains(opts.statuses, m.Status) && (opts.match == nil ||
		opts.match.MatchString(m.Source) || opts.match.MatchString(m.Message))
}

// newMessageList lists the messages of the catalogs of scan that opts selects,
// in the order it sets. The positions are relative to modDir.
// It fails when the catalogs differ from what `toki generate` would write.
func newMessageList(
	scan *codeparse.Scan, opts listOptions, modDir string,
) (messageList, error) {
	native, err := checkListBundle(scan)
	if err != nil {
		return messageList{}, err
	}

	catalogs := slices.Collect(scan.Catalogs.SeqRead())
	for _, loc := range opts.locales {
		if !slices.ContainsFunc(catalogs, func(c *codeparse.Catalog) bool {
			return c.ARB.Locale == loc
		}) {
			return messageList{}, &NoCatalogError{Locale: loc.String()}
		}
	}
	if opts.locales != nil {
		catalogs = slices.DeleteFunc(catalogs, func(c *codeparse.Catalog) bool {
			return !slices.Contains(opts.locales, c.ARB.Locale)
		})
	}

	descriptions := make(map[string]string)
	if scan.Domains != nil {
		for d := range scan.Domains.All() {
			descriptions[d.FullName()] = d.Description
		}
	}
	for _, d := range opts.domains {
		if _, ok := descriptions[strings.TrimSuffix(d, ".*")]; !ok {
			return messageList{}, &NoDomainError{Domain: d}
		}
	}

	// The TIKs of the domains as each of their messages shows them.
	var tiks []listMessage
	for t := range scan.Texts.SeqRead() {
		var domain string
		if t.Domain != nil {
			domain = t.Domain.FullName()
		}
		if !opts.selectsDomain(domain) {
			continue
		}
		sorted := slices.SortedFunc(slices.Values(t.Positions), comparePositions)
		positions := make([]string, len(sorted))
		for i := range sorted {
			if rel, err := filepath.Rel(modDir, sorted[i].Filename); err == nil {
				sorted[i].Filename = filepath.ToSlash(rel)
			}
			positions[i] = log.FmtPos(sorted[i])
		}
		if !slices.ContainsFunc(sorted, opts.selectsPosition) {
			continue
		}
		tiks = append(tiks, listMessage{
			ID:          t.IDHash,
			Source:      native.ARB.Messages[t.IDHash].ICUMessage,
			Description: t.Description(),
			Context:     t.Context(),
			Domain:      domain,
			Positions:   positions,
			first:       sorted[0],
		})
	}

	list := messageList{Messages: []listMessage{}}
	for _, c := range catalogs {
		for _, m := range tiks {
			msg := c.ARB.Messages[m.ID]
			m.Locale = c.ARB.Locale.String()
			if msg.ICUMessage == "" {
				m.Status = statusBlank
				m.PluralOptions, m.SelectOrdinalOptions = pluralOptions(
					c.ARB.Locale, native.ARB.Messages[m.ID].ICUMessageTokens)
			} else {
				m.Status, m.Message = statusComplete, msg.ICUMessage
				if m.Missing = missingOptions(c.ARB.Locale, msg); m.Missing != nil {
					m.Status = statusIncomplete
				}
			}
			if opts.selects(m) {
				list.Messages = append(list.Messages, m)
			}
		}
	}
	slices.SortFunc(list.Messages, func(a, b listMessage) int {
		for _, compare := range opts.order {
			if c := compare(a, b); c != 0 {
				return c
			}
		}
		return 0
	})

	list.Total = len(list.Messages)
	list.Messages = list.Messages[min(opts.offset, list.Total):]
	if opts.limit > 0 && opts.limit < len(list.Messages) {
		list.Messages = list.Messages[:opts.limit]
	}
	for _, m := range list.Messages {
		if d := descriptions[m.Domain]; d != "" {
			if list.Domains == nil {
				list.Domains = make(map[string]string)
			}
			list.Domains[m.Domain] = d
		}
	}
	return list, nil
}

// comparePositions orders positions by file, line and column.
func comparePositions(a, b token.Position) int {
	return cmp.Or(strings.Compare(a.Filename, b.Filename),
		cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
}

// checkListBundle returns the catalog of the default locale of scan.
// It fails when there's no bundle, when it is corrupt, or when a TIK of the
// source lacks a message in a catalog, which `toki generate` adds.
func checkListBundle(scan *codeparse.Scan) (native *codeparse.Catalog, err error) {
	if scan.DefaultLocale == locale.Root {
		return nil, ErrGenerateBundleFirst
	}
	var corrupt int64
	for c := range scan.Catalogs.SeqRead() {
		corrupt += c.MessagesCorrupt.Load()
		if c.ARB.Locale == scan.DefaultLocale {
			native = c
		}
	}
	if corrupt > 0 {
		return nil, &BundleCorruptError{Corrupt: corrupt}
	}
	if native == nil || native.MessagesMissing.Load() > 0 {
		return nil, ErrBundleOutdated
	}
	for id := range scan.TextIndexByID.SeqRead() {
		for c := range scan.Catalogs.SeqRead() {
			if _, ok := c.ARB.Messages[id]; !ok {
				return nil, ErrBundleOutdated
			}
		}
	}
	return native, nil
}

// pluralOptions returns the cardinal plural options of loc when the ICU message
// with tokens has a plural argument, and its ordinal ones when it has
// a selectordinal argument.
func pluralOptions(loc locale.Tag, tokens []icumsg.Token) (cardinal, ordinal []string) {
	cardinalCategories, ordinalCategories := plural.LocaleCategories(loc)
	for _, t := range tokens {
		switch {
		case t.Type == icumsg.TokenTypePlural && cardinal == nil:
			cardinal = categoryNames(cardinalCategories)
		case t.Type == icumsg.TokenTypeSelectOrdinal && ordinal == nil:
			ordinal = categoryNames(ordinalCategories)
		}
	}
	return cardinal, ordinal
}

// categoryNames returns the names of the plural categories that c marks.
func categoryNames(c plural.Categories) []string {
	names := make([]string, 0, 6)
	for _, category := range []struct {
		marked bool
		name   string
	}{
		{c.Zero, plural.Zero},
		{c.One, plural.One},
		{c.Two, plural.Two},
		{c.Few, plural.Few},
		{c.Many, plural.Many},
		{c.Other, plural.Other},
	} {
		if category.marked {
			names = append(names, category.name)
		}
	}
	return names
}

// missingOptions returns the options that the plural and select arguments
// of msg in loc lack, each once, or nil for none.
func missingOptions(loc locale.Tag, msg arb.Message) (missing []string) {
	for _, p := range icu.Analyze(loc, msg.ICUMessage, msg.ICUMessageTokens,
		codeparse.ICUSelectOptions) {
		for _, o := range p.Missing {
			if !slices.Contains(missing, o) {
				missing = append(missing, o)
			}
		}
	}
	return missing
}

// printList prints list, which opts selected, to w in the language of tr:
// for each message a line with its status, locale, ID and position, then its text
// and the options it lacks on indented lines, and after them the lines
// of [listFooter]. It colors them when colored.
func printList(
	tr toki.Reader, w io.Writer, list messageList, opts listOptions, colored bool,
) {
	var (
		position   = newColor(colored, colorPosition)
		loc        = newColor(colored, colorLocale)
		id         = newColor(colored, colorID)
		blank      = newColor(colored, statusColor(statusBlank))
		incomplete = newColor(colored, statusColor(statusIncomplete))
		complete   = newColor(colored, statusColor(statusComplete))
		option     = newColor(colored, colorOption)
	)
	var b strings.Builder
	for _, m := range list.Messages {
		var status string
		switch m.Status {
		case statusBlank:
			// The status of a message without translation in toki list,
			// which writes it in capitals.
			status = blank.Sprint(strings.ToUpper(tr.String("blank")))
		case statusIncomplete:
			// The status of a message that lacks plural or select options
			// in toki list, which writes it in capitals.
			status = incomplete.Sprint(strings.ToUpper(tr.String("incomplete")))
		default:
			// The status of a message with all its plural and select options
			// in toki list, which writes it in capitals.
			status = complete.Sprint(strings.ToUpper(tr.String("complete")))
		}
		_, _ = fmt.Fprintf(&b, "%s %s %s %s\n  %q\n", status, loc.Sprint(m.Locale),
			id.Sprint(m.ID), position.Sprint(m.Positions[0], ":"),
			cmp.Or(m.Message, m.Source))
		if len(m.Missing) > 0 {
			b.WriteString("  ")
			writeMissing(tr, &b, m.Missing, incomplete, option)
			b.WriteByte('\n')
		}
	}
	b.WriteString(listFooter(tr, list, opts, colored))
	_, _ = io.WriteString(w, b.String())
}

// writeMissing writes the options that a message lacks to b in the language of tr,
// as `missing options "few", "many"`, with the text in c and the options in option.
func writeMissing(
	tr toki.Reader, b *strings.Builder, missing []string, c, option *color.Color,
) {
	// mark stands for the options in the translation, which splits it
	// into the text before and after them.
	const mark = "\x00"
	var line string
	if len(missing) == 1 {
		// The line of toki list under a message that lacks a plural or select
		// option. The placeholder is the option in quotes, as "one",
		// which stays as it is.
		line = tr.String("missing option {text}", mark)
	} else {
		// The line of toki list under a message that lacks plural or select
		// options. The placeholder lists the options in quotes, as "few", "many",
		// which stay as they are.
		line = tr.String("missing options {text}", mark)
	}
	// sprint writes s in c unless s is empty, which needs no color.
	sprint := func(c *color.Color, s string) {
		if s != "" {
			b.WriteString(c.Sprint(s))
		}
	}
	before, after, _ := strings.Cut(line, mark)
	sprint(c, before)
	for i, o := range missing {
		if i > 0 {
			sprint(c, ", ")
		}
		sprint(option, strconv.Quote(o))
	}
	sprint(c, after)
}

// printFormat prints the messages of list to w, each in format on a line.
// It colors the fields with the colors of [printList] when colored.
func printFormat(w io.Writer, list messageList, format []formatPart, colored bool) {
	colors := make(map[color.Attribute]*color.Color) // Each made once.
	var b strings.Builder
	for _, m := range list.Messages {
		for _, p := range format {
			if p.field == nil {
				b.WriteString(p.literal)
				continue
			}
			v := p.field.value(m)
			if p.quote {
				v = strconv.Quote(v)
			}
			if a, ok := formatColor(p.field.name, m); ok && colored && v != "" {
				c, made := colors[a]
				if !made {
					c = newColor(true, a)
					colors[a] = c
				}
				v = c.Sprint(v)
			}
			b.WriteString(v)
		}
		b.WriteByte('\n')
	}
	_, _ = io.WriteString(w, b.String())
}

// formatColor returns the color of the field name of -format for m in a terminal,
// or false for a field without one.
func formatColor(name string, m listMessage) (color.Attribute, bool) {
	switch name {
	case "status":
		return statusColor(m.Status), true
	case "locale":
		return colorLocale, true
	case "id":
		return colorID, true
	case "position", "file", "line", "column":
		return colorPosition, true
	case "missing":
		return colorOption, true
	}
	return 0, false
}

// listFooter returns the lines after the messages of list, which opts
// selected, in the language of tr: the total, and the flag -offset that lists
// the next messages if there are any. It colors them when colored.
func listFooter(
	tr toki.Reader, list messageList, opts listOptions, colored bool,
) string {
	total, next := newColor(colored, color.Bold), newColor(colored, color.Faint)
	if list.Total == 0 && opts.toTranslate() {
		total.Add(color.FgGreen)
	}
	summary := total.Sprint(listTotal(tr, list, opts)) + "\n"
	if n := opts.offset + len(list.Messages); len(list.Messages) > 0 && n < list.Total {
		// The line of toki list after the total when it leaves out messages after
		// those it lists. Keep -offset, a flag. The placeholder is its value,
		// as 50, which stays as it is.
		hint := tr.String("-offset {text} lists the next messages", strconv.Itoa(n))
		summary += next.Sprint(hint) + "\n"
	}
	return summary
}

// listTotal returns the total of [listFooter], which counts the messages to
// translate, unless opts lists complete messages, and those it lists of them.
func listTotal(tr toki.Reader, list messageList, opts listOptions) string {
	toTranslate := opts.toTranslate()
	switch {
	case len(list.Messages) == list.Total && toTranslate:
		// The last line of toki list, which counts the blank and incomplete
		// messages.
		return tr.String("{# messages} to translate", list.Total)
	case len(list.Messages) == list.Total:
		// The last line of toki list when it lists complete messages too, which
		// counts the messages.
		return tr.String("{# messages}", list.Total)
	case toTranslate:
		// The last line of toki list when -offset or -limit leave out messages,
		// as "50 of 312 messages to translate". The placeholders are the number
		// of messages it lists and the number of blank and incomplete messages.
		return tr.String("{integer} of {# messages} to translate",
			len(list.Messages), list.Total)
	default:
		// The last line of toki list when it lists complete messages too and
		// -offset or -limit leave out messages, as "50 of 312 messages".
		// The placeholders are the number of messages it lists and the number
		// of messages.
		return tr.String("{integer} of {# messages}", len(list.Messages), list.Total)
	}
}

// newCatalogSummary counts the messages of list, which opts selected from scan,
// by locale and status, and by domain when byDomain. It counts the locales
// of opts in the order of their names, or all of them for none,
// and the domains of the messages in the order of their names.
func newCatalogSummary(
	scan *codeparse.Scan, opts listOptions, list messageList, byDomain bool,
) catalogSummary {
	var locales []string
	for c := range scan.Catalogs.SeqRead() {
		if opts.locales == nil || slices.Contains(opts.locales, c.ARB.Locale) {
			locales = append(locales, c.ARB.Locale.String())
		}
	}
	slices.Sort(locales)
	domains := []string{""} // Without byDomain, one row for each locale.
	if byDomain {
		domains = domains[:0]
		for _, m := range list.Messages {
			if !slices.Contains(domains, m.Domain) {
				domains = append(domains, m.Domain)
			}
		}
		slices.Sort(domains)
	}

	s := catalogSummary{Locales: make([]localeCounts, 0, len(domains)*len(locales))}
	for _, d := range domains {
		for _, l := range locales {
			s.Locales = append(s.Locales, localeCounts{Domain: d, Locale: l})
		}
	}
	for _, m := range list.Messages {
		var domain string
		if byDomain {
			domain = m.Domain
		}
		i := slices.IndexFunc(s.Locales, func(l localeCounts) bool {
			return l.Domain == domain && l.Locale == m.Locale
		})
		s.Locales[i].add(m.Status)
		s.add(m.Status)
	}
	return s
}

// summaryCell is a cell of the table of [printSummary].
type summaryCell struct {
	text  string
	color *color.Color
}

// printSummary prints s to w in the language of tr: a table with a row for each
// locale, with byDomain for each domain and locale, and one for the total
// of several. It colors them when colored.
func printSummary(
	tr toki.Reader, w io.Writer, s catalogSummary, byDomain, colored bool,
) {
	var (
		plain      = newColor(false)
		heading    = newColor(colored, color.Bold)
		blank      = newColor(colored, statusColor(statusBlank))
		incomplete = newColor(colored, statusColor(statusIncomplete))
		complete   = newColor(colored, statusColor(statusComplete))
	)
	headings := []string{
		// The heading of the column of the locales of the catalogs
		// in the summary of toki list.
		tr.String("[summary column] Locale"),
		// The heading of the column of the numbers of messages without
		// translation in the summary of toki list.
		tr.String("[summary column] Blank"),
		// The heading of the column of the numbers of messages that lack plural
		// or select options in the summary of toki list.
		tr.String("[summary column] Incomplete"),
		// The heading of the column of the numbers of messages with all their
		// options in the summary of toki list.
		tr.String("[summary column] Complete"),
		// The heading of the column of the shares of complete messages
		// in the summary of toki list.
		tr.String("[summary column] Progress"),
	}
	labels := 1 // The columns of labels, left-aligned, before those of numbers.
	if byDomain {
		// The heading of the column of the domains of the TIKs
		// in the summary of toki list.
		headings = slices.Insert(headings, 0, tr.String("[summary column] Domain"))
		labels = 2
	}
	rows := [][]summaryCell{make([]summaryCell, len(headings))}
	for i, h := range headings {
		rows[0][i] = summaryCell{strings.ToUpper(h), heading}
	}
	// count returns the cell of n, in c unless it is 0.
	count := func(n int, c *color.Color) summaryCell {
		if n == 0 {
			c = plain
		}
		return summaryCell{strconv.Itoa(n), c}
	}
	addRow := func(c statusCounts, label ...summaryCell) {
		progress := summaryCell{"–", plain} // No messages.
		if all := c.Blank + c.Incomplete + c.Complete; all > 0 {
			// The share of the complete messages of a locale in the summary
			// of toki list, as 25%. It never rounds up to 100%.
			progress.text = tr.String("{integer}%", c.Complete*100/all)
			if c.Complete == all {
				progress.color = complete
			}
		}
		rows = append(rows, append(label,
			count(c.Blank, blank), count(c.Incomplete, incomplete),
			count(c.Complete, plain), progress,
		))
	}
	for _, l := range s.Locales {
		if byDomain {
			// A TIK without domain has the domain "–".
			addRow(l.statusCounts, summaryCell{cmp.Or(l.Domain, "–"), plain},
				summaryCell{l.Locale, plain})
			continue
		}
		addRow(l.statusCounts, summaryCell{l.Locale, plain})
	}
	if len(s.Locales) > 1 {
		// The label of the row of the summary of toki list that adds up those
		// of the locales.
		total := []summaryCell{{tr.String("[summary row] Total"), heading}}
		if byDomain {
			total = append(total, summaryCell{"", plain})
		}
		addRow(s.statusCounts, total...)
	}

	widths := make([]int, len(headings))
	for _, row := range rows {
		for i, c := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(c.text))
		}
	}
	var b strings.Builder
	for _, row := range rows {
		for i, c := range row {
			if i > 0 {
				b.WriteString("  ")
			}
			pad := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c.text))
			if i < labels {
				b.WriteString(c.color.Sprint(c.text))
				b.WriteString(pad)
				continue
			}
			b.WriteString(pad)
			b.WriteString(c.color.Sprint(c.text))
		}
		b.WriteByte('\n')
	}
	_, _ = io.WriteString(w, b.String())
}
