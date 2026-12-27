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
	"github.com/romshark/toki/internal/termcolor"
)

// List implements the command `toki list`.
type List struct{}

// The statuses of a message.
const (
	statusBlank      = "blank"      // No text.
	statusOutdated   = "outdated"   // No text, but the translation of a replaced TIK.
	statusInvalid    = "invalid"    // Wrong arguments or options.
	statusIncomplete = "incomplete" // Lacks plural or select options.
	statusComplete   = "complete"
)

// listStatuses holds the statuses in the order of the -sort key status.
var listStatuses = []string{
	statusBlank, statusOutdated, statusInvalid, statusIncomplete, statusComplete,
}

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
	{"draft", func(m listMessage) string {
		if m.Draft == nil {
			return ""
		}
		return *m.Draft
	}},
	{"errors", func(m listMessage) string {
		return strings.Join(m.Errors.texts(), "; ")
	}},
	{"missing", func(m listMessage) string { return strings.Join(m.Missing, ", ") }},
	{"source", func(m listMessage) string { return m.Source }},
	{"previous-source", func(m listMessage) string { return m.PreviousSource }},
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

// listFieldNames returns the fields of -format in braces, as {status}.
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
	quote   bool       // With :q, quoted by [strconv.Quote].
}

// The terminal colors of toki list.
const (
	colorPosition = color.Bold
	colorLocale   = color.FgCyan
	colorID       = color.Faint
	colorOption   = color.FgMagenta // Missing plural and select options.
)

// statusColor returns the terminal color of status.
func statusColor(status string) color.Attribute {
	switch status {
	case statusBlank, statusInvalid:
		return color.FgRed
	case statusOutdated, statusIncomplete:
		return color.FgYellow
	}
	return color.FgGreen
}

// listFlagConflicts holds the pairs of flags that exclude each other.
var listFlagConflicts = [][2]string{
	{"format", "json"},
	{"summary", "format"},
	{"summary", "status"},
	{"summary", "sort"},
	{"summary", "offset"},
	{"summary", "limit"},
}

// messageList is a page of the messages of toki list.
type messageList struct {
	Total    int // Before -offset and -limit.
	Messages []listMessage
}

// listMessage is a message of a catalog with the fields of its TIK.
type listMessage struct {
	Locale string
	tikFields
	messageFields

	first token.Position // Positions[0], for sorting.
}

// tikFields are the fields of a TIK, all omitempty for [tikList.keepJSONFields].
type tikFields struct {
	ID string `json:"id,omitempty"`
	// Source is the message of the default locale.
	Source      string `json:"source,omitempty"`
	Description string `json:"description,omitempty"`
	Context     string `json:"context,omitempty"`
	Domain      string `json:"domain,omitempty"`
	// Positions holds the calls with the TIK as "file:line:column",
	// relative to the module.
	Positions []string `json:"positions,omitempty"`
}

// messageFields are the fields of a message, all omitempty for [tikList.keepJSONFields].
type messageFields struct {
	Status string `json:"status,omitempty"`
	// Message is the translation, or the previous one when outdated.
	Message string `json:"message,omitempty"`
	// Draft is the draft that isn't applied yet, nil for none. An empty draft,
	// which toki edit saves for a cleared translation, blanks the message.
	Draft   *string   `json:"draft,omitempty"`
	Errors  errorList `json:"errors,omitempty"`  // Why Message is invalid.
	Missing []string  `json:"missing,omitempty"` // Plural and select options.
	// PreviousSource is the source message that Message translates when outdated.
	PreviousSource string `json:"previous-source,omitempty"`
	// For a blank or outdated message, the cardinal and ordinal plural options
	// of its locale that the plural and selectordinal arguments of the source need.
	PluralOptions        []string `json:"plural-options,omitempty"`
	SelectOrdinalOptions []string `json:"selectordinal-options,omitempty"`
}

// tikList is what toki list -json prints: the TIKs of the selected messages
// in the order of their first message.
type tikList struct {
	Total int `json:"total"` // TIKs before -offset and -limit.
	// Descriptions by domain.
	Domains map[string]string `json:"domains,omitempty"`
	TIKs    []listTIK         `json:"tiks"`
}

// listTIK is a TIK of [tikList].
type listTIK struct {
	tikFields
	Messages map[string]messageFields `json:"messages,omitempty"` // By locale.
}

// listJSONFields returns the fields that -json=fields accepts:
// the JSON keys of [tikFields] and [messageFields].
func listJSONFields() []string {
	return append(jsonKeys(reflect.TypeFor[tikFields]()),
		jsonKeys(reflect.TypeFor[messageFields]())...)
}

// jsonKeys returns the JSON keys of the fields of the struct type t.
func jsonKeys(t reflect.Type) []string {
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		if key := jsonKey(t.Field(i)); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

// jsonKey returns the JSON key of f, "" for none.
func jsonKey(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	return name
}

// keepJSONFields clears the fields not in fields, for omitempty to drop.
// Domains goes without domain, and the messages without any of their fields.
func (list *tikList) keepJSONFields(fields []string) {
	if !slices.Contains(fields, "domain") {
		list.Domains = nil
	}
	messages := slices.ContainsFunc(jsonKeys(reflect.TypeFor[messageFields]()),
		func(key string) bool { return slices.Contains(fields, key) })
	for i := range list.TIKs {
		t := &list.TIKs[i]
		clearJSONFields(reflect.ValueOf(&t.tikFields).Elem(), fields)
		if !messages {
			t.Messages = nil
			continue
		}
		for loc, m := range t.Messages {
			clearJSONFields(reflect.ValueOf(&m).Elem(), fields)
			t.Messages[loc] = m
		}
	}
}

// clearJSONFields clears the fields of struct v whose JSON keys aren't in fields.
func clearJSONFields(v reflect.Value, fields []string) {
	t := v.Type()
	for i := range t.NumField() {
		if key := jsonKey(t.Field(i)); key != "" && !slices.Contains(fields, key) {
			v.Field(i).SetZero()
		}
	}
}

// optionalValue is a boolean flag that may also take a value, as -json=id,source.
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

// joinOptionalValues joins each [optionalValue] flag of fs in args without =
// with the argument after it, unless that's a flag:
//
//	-json id,source
//
// becomes:
//
//	-json=id,source
//
// It skips the values of other flags like [flag.FlagSet.Parse].
func joinOptionalValues(fs *flag.FlagSet, args []string) []string {
	joined := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		joined = append(joined, args[i])
		name, ok := strings.CutPrefix(args[i], "-")
		name = strings.TrimPrefix(name, "-")
		if !ok || name == "" { // The flags end at the first argument and at --.
			return append(joined, args[i+1:]...)
		}
		f := fs.Lookup(name) // nil with =, and for an unknown flag.
		if f == nil || i+1 == len(args) {
			continue
		}
		if _, ok := f.Value.(*optionalValue); ok {
			if !strings.HasPrefix(args[i+1], "-") {
				joined[len(joined)-1] += "=" + args[i+1]
				i++
			}
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
			joined = append(joined, args[i+1]) // The value of the flag.
			i++
		}
	}
	return joined
}

// statusCounts counts messages by status.
type statusCounts struct {
	Blank      int `json:"blank"`
	Outdated   int `json:"outdated"`
	Invalid    int `json:"invalid"`
	Incomplete int `json:"incomplete"`
	Complete   int `json:"complete"`
}

// add counts a message with status.
func (c *statusCounts) add(status string) {
	switch status {
	case statusBlank:
		c.Blank++
	case statusOutdated:
		c.Outdated++
	case statusInvalid:
		c.Invalid++
	case statusIncomplete:
		c.Incomplete++
	default:
		c.Complete++
	}
}

// catalogSummary is the output of -summary: the counts of all messages and
// of each locale, or with -summary=domain of each domain and locale.
type catalogSummary struct {
	statusCounts
	Locales []localeCounts `json:"locales"`
}

// localeCounts counts the messages of Locale, with -summary=domain only those of Domain.
type localeCounts struct {
	Domain string `json:"domain,omitempty"`
	Locale string `json:"locale"`
	statusCounts
}

// listOptions selects and orders the messages of toki list.
type listOptions struct {
	locales []locale.Tag // nil for all.
	// Full domain names, nil for all. "x.*" selects x and its subdomains.
	domains []string
	// Files and directories with the calls, slash-separated and relative
	// to the module, nil for all.
	paths    []string
	ids      []string // nil for all.
	statuses []string
	drafts   bool           // Only the messages with a draft.
	match    *regexp.Regexp // Matches the source or the message, nil for all.
	// The keys of -sort, then locale and position, which break ties.
	order  []func(a, b listMessage) int
	offset int
	limit  int // 0 for all.
}

// Run runs toki list. It prints in the language of tr, or with -json as English JSON.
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
			"files and directories"))
	// The usage of a flag. IDs look like msgbe2fefc496f64dfb.
	idFlag := fs.String("id", "", tr.String(
		"lists only the messages with these comma-separated IDs"))
	toTranslate := strings.Join(listStatuses[:len(listStatuses)-1], ",")
	// The usage of a flag. Keep blank, outdated, invalid, incomplete and complete,
	// its values.
	statusFlag := fs.String("status", toTranslate, tr.String(
		"lists only the messages with these comma-separated statuses: "+
			"blank, outdated, invalid, incomplete, complete"))
	// The usage of a flag. Keep toki edit and toki draft, commands, and -status,
	// a flag.
	drafts := fs.Bool("drafts", false, tr.String(
		"lists only the messages with a draft of toki edit or toki draft, "+
			"of any status unless -status is set"))
	// The usage of a flag. Keep locale, position, id, domain and status, its values,
	// and -status.
	sortFlag := fs.String("sort", "locale,position", tr.String(
		"sorts the messages by these comma-separated keys: "+
			"locale, position, id, domain, status, each in reverse order "+
			"after -, as -status"))
	// The usage of a flag.
	matchFlag := fs.String("match", "", tr.String(
		"lists only the messages whose source, translation or draft matches "+
			"this regular expression"))
	// The usage of a flag. Keep -json, a flag.
	offset := fs.Uint("offset", 0, tr.String(
		"leaves out this many messages, with -json TIKs, at the start of the list"))
	// The usage of a flag. Keep -json, a flag.
	limit := fs.Uint("limit", 50, tr.String(
		"lists at most this many messages, with -json TIKs, 0 for all"))
	// The usage of a flag. The placeholders, as "{status}, {locale}" and
	// "{text:q}", stay as they are. Keep :q.
	formatFlag := fs.String("format", "", tr.String(
		"prints each message in this format instead, of text and the fields {text}, "+
			"each quoted with :q after its name, as {text}",
		strings.Join(listFieldNames(), ", "), "{text:q}"))
	var summary optionalValue
	// The usage of a flag, as -summary or -summary=domain. Keep =domain.
	fs.Var(&summary, "summary", tr.String(
		"prints the numbers of blank, outdated, invalid, incomplete and complete "+
			"messages of each locale instead of the messages, with =domain "+
			"of each domain and locale"))
	var jsonOut optionalValue
	// The usage of a flag, as -json or -json=id,source. The placeholder,
	// as "id, source", stays as it is. Keep =.
	fs.Var(&jsonOut, "json", tr.String(
		"enables JSON output, which groups the messages by TIK, with only these "+
			"comma-separated fields after =: {text}",
		strings.Join(listJSONFields(), ", ")))
	bundlePkg := config.BundlePkgFlag(tr, fs)
	err := fs.Parse(joinOptionalValues(fs, osArgs[2:]))
	if err := flagError(tr, fs, stdout, err, 0); err != nil {
		return Result{Err: err}
	}
	if err := flagConflict(fs, listFlagConflicts); err != nil {
		return Result{Err: err}
	}
	if summary.enabled && jsonOut.value != "" { // The summary has no fields of messages.
		return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
			&FlagConflictError{Flags: [2]string{"summary", "json=" + jsonOut.value}})}
	}

	result := Result{JSON: jsonOut.enabled}
	log.SetWriter(stderr, env, jsonOut.enabled)
	tr = logReader(tr, jsonOut.enabled)

	statuses := *statusFlag
	if *drafts && !setFlags(fs)["status"] {
		statuses = "" // All of them.
	}
	opts, err := parseListOptions(*localeFlag, *domainFlag, statuses, *sortFlag,
		*matchFlag)
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
		return result
	}
	opts.ids, opts.drafts = splitList(*idFlag), *drafts
	opts.offset, opts.limit = int(*offset), int(*limit)
	if summary.enabled {
		opts.statuses = listStatuses // The summary counts them all.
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

	modDir, err := findModule(".")
	if err != nil {
		result.Err = err
		return result
	}
	if opts.paths, err = parsePaths(modDir, *pathFlag); err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
		return result
	}

	scan, native, err := scanBundle(tr, env, modDir, *bundlePkg)
	if err != nil {
		result.Err = err
		return result
	}
	messages, domains, err := selectMessages(scan, native, opts, modDir)
	if err != nil {
		result.Err = err
		return result
	}
	switch {
	case summary.enabled && jsonOut.enabled:
		result.Err = encodeJSON(stdout, newCatalogSummary(scan, opts, messages, byDomain))
		return result
	case summary.enabled:
		printSummary(tr, stdout, newCatalogSummary(scan, opts, messages, byDomain),
			byDomain, termcolor.Enabled(env, stdout))
		return result
	case jsonOut.enabled:
		list := newTIKList(messages, domains, opts)
		if jsonFields != nil {
			list.keepJSONFields(jsonFields)
		}
		result.Err = encodeJSON(stdout, list)
		return result
	}
	list := messageList{
		Total: len(messages), Messages: page(messages, opts.offset, opts.limit),
	}
	if format != nil {
		// Programs read the messages from stdout, people the footer on stderr.
		printFormat(stdout, list, format, termcolor.Enabled(env, stdout))
		footer := listFooter(tr, list, opts, termcolor.Enabled(env, stderr))
		_, _ = io.WriteString(stderr, footer)
		return result
	}
	printList(tr, stdout, list, opts, termcolor.Enabled(env, stdout))
	return result
}

// encodeJSON writes v to w as JSON, indented if w is a terminal.
func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // Messages and descriptions hold <, > and &.
	if termcolor.IsTerminal(w) {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}

// page returns the items of s that offset and limit select, limit 0 for all.
func page[T any](s []T, offset, limit int) []T {
	s = s[min(offset, len(s)):]
	if limit > 0 && limit < len(s) {
		s = s[:limit]
	}
	return s
}

// parseFormat splits format, the value of -format, into text and fields,
// as {status} or quoted {status:q}. A { without a } is text.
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

// parseListOptions parses the flags that select and order the messages, except -path.
// No statuses select all of them. A key of sort after - sorts in reverse.
// Ties fall back to locale, then position.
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

// parsePaths resolves paths, the value of -path, to slash-separated paths
// relative to modDir. Each must exist inside the module.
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

// parseChoices splits value, the value of the flag name,
// into items that must each be one of choices.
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

// splitList splits s at commas, trimming spaces and dropping empty items.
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

// selectsDomain reports whether opts selects the full domain name domain.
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

// selectsPosition reports whether opts selects a call at pos, relative to the module.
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

// selects reports whether opts selects the status, draft and text of m.
func (opts listOptions) selects(m listMessage) bool {
	if !slices.Contains(opts.statuses, m.Status) || opts.drafts && m.Draft == nil {
		return false
	}
	return opts.match == nil ||
		opts.match.MatchString(m.Source) || opts.match.MatchString(m.Message) ||
		m.Draft != nil && opts.match.MatchString(*m.Draft)
}

// selectMessages returns the messages of scan that opts selects, sorted,
// and the descriptions of the domains by full name. native is the catalog
// of the default locale.
func selectMessages(
	scan *codeparse.Scan, native *codeparse.Catalog, opts listOptions, modDir string,
) (messages []listMessage, domains map[string]string, err error) {
	catalogs := slices.Collect(scan.Catalogs.SeqRead())
	for _, loc := range opts.locales {
		if !slices.ContainsFunc(catalogs, func(c *codeparse.Catalog) bool {
			return c.ARB.Locale == loc
		}) {
			return nil, nil, &NoCatalogError{Locale: loc.String()}
		}
	}
	if opts.locales != nil {
		catalogs = slices.DeleteFunc(catalogs, func(c *codeparse.Catalog) bool {
			return !slices.Contains(opts.locales, c.ARB.Locale)
		})
	}

	domains = make(map[string]string)
	if scan.Domains != nil {
		for d := range scan.Domains.All() {
			domains[d.FullName()] = d.Description
		}
	}
	for _, d := range opts.domains {
		if _, ok := domains[strings.TrimSuffix(d, ".*")]; !ok {
			return nil, nil, &NoDomainError{Domain: d}
		}
	}
	for _, id := range opts.ids {
		if _, ok := scan.TextIndexByID.Get(id); !ok {
			return nil, nil, &NoMessageError{ID: id}
		}
	}

	type selectedTIK struct {
		tikFields
		first token.Position
		sig   icu.Signature
	}
	var tiks []selectedTIK
	translator := tik.NewICUTranslator(tik.DefaultConfig)
	for t := range scan.Texts.SeqRead() {
		var domain string
		if t.Domain != nil {
			domain = t.Domain.FullName()
		}
		if !opts.selectsDomain(domain) ||
			opts.ids != nil && !slices.Contains(opts.ids, t.IDHash) {
			continue
		}
		sorted := slices.SortedFunc(slices.Values(t.Positions), comparePositions)
		positions := make([]string, len(sorted))
		for i := range sorted {
			sorted[i] = codeparse.RelPosition(modDir, sorted[i])
			positions[i] = log.FmtPos(sorted[i])
		}
		if !slices.ContainsFunc(sorted, opts.selectsPosition) {
			continue
		}
		sig, err := icu.TIKSignature(translator, t.TIK)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrAnalyzingSource, err)
		}
		tiks = append(tiks, selectedTIK{
			tikFields: tikFields{
				ID:          t.IDHash,
				Source:      native.ARB.Messages[t.IDHash].ICUMessage,
				Description: t.Description(),
				Context:     t.Context(),
				Domain:      domain,
				Positions:   positions,
			},
			first: sorted[0],
			sig:   sig,
		})
	}

	for _, c := range catalogs {
		for _, t := range tiks {
			m := listMessage{
				Locale:    c.ARB.Locale.String(),
				tikFields: t.tikFields,
				messageFields: newMessageFields(c.ARB.Locale, c.ARB.Messages[t.ID],
					native.ARB.Messages[t.ID], t.sig),
				first: t.first,
			}
			if opts.selects(m) {
				messages = append(messages, m)
			}
		}
	}
	slices.SortFunc(messages, func(a, b listMessage) int {
		for _, compare := range opts.order {
			if c := compare(a, b); c != 0 {
				return c
			}
		}
		return 0
	})
	return messages, domains, nil
}

// newMessageFields returns the fields of msg in loc. source is the message
// of the default locale, sig the signature of its TIK.
func newMessageFields(
	loc locale.Tag, msg, source arb.Message, sig icu.Signature,
) (f messageFields) {
	if draft, ok := codeparse.Draft(msg); ok {
		f.Draft = new(draft)
	}
	if msg.ICUMessage == "" {
		f.Status = statusBlank
		if previous, message, ok := codeparse.Previous(msg); ok {
			f.Status, f.Message, f.PreviousSource = statusOutdated, message, previous
		}
		f.PluralOptions, f.SelectOrdinalOptions = pluralOptions(
			loc, source.ICUMessageTokens)
		return f
	}
	f.Message = msg.ICUMessage
	for _, err := range messageErrors(loc, msg, sig) {
		o, ok := err.(*OptionError)
		if !ok || o.Invalid != "" {
			f.Errors = append(f.Errors, err)
			continue
		}
		for _, option := range o.Missing {
			if !slices.Contains(f.Missing, option) {
				f.Missing = append(f.Missing, option)
			}
		}
	}
	switch {
	case f.Errors != nil:
		f.Status = statusInvalid
	case f.Missing != nil:
		f.Status = statusIncomplete
	default:
		f.Status = statusComplete
	}
	return f
}

// newTIKList groups messages by TIK, pages the TIKs and keeps the descriptions
// of their domains.
func newTIKList(
	messages []listMessage, domains map[string]string, opts listOptions,
) tikList {
	list := tikList{TIKs: []listTIK{}}
	index := make(map[string]int) // By ID.
	for _, m := range messages {
		i, ok := index[m.ID]
		if !ok {
			i = len(list.TIKs)
			index[m.ID] = i
			list.TIKs = append(list.TIKs, listTIK{
				tikFields: m.tikFields, Messages: make(map[string]messageFields, 1),
			})
		}
		list.TIKs[i].Messages[m.Locale] = m.messageFields
	}
	list.Total = len(list.TIKs)
	list.TIKs = page(list.TIKs, opts.offset, opts.limit)
	for _, t := range list.TIKs {
		if d := domains[t.Domain]; d != "" {
			if list.Domains == nil {
				list.Domains = make(map[string]string)
			}
			list.Domains[t.Domain] = d
		}
	}
	return list
}

// comparePositions orders positions by file, line and column.
func comparePositions(a, b token.Position) int {
	return cmp.Or(strings.Compare(a.Filename, b.Filename),
		cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
}

// pluralOptions returns the cardinal plural options of loc if tokens have
// a plural argument, and the ordinal ones if they have a selectordinal one.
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

// printList prints list in the language of tr: for each message a line with its status,
// locale, ID and position, then indented its text, its errors and the options it lacks,
// and at the end [listFooter].
func printList(
	tr toki.Reader, w io.Writer, list messageList, opts listOptions, colored bool,
) {
	var (
		position   = termcolor.New(colored, colorPosition)
		loc        = termcolor.New(colored, colorLocale)
		id         = termcolor.New(colored, colorID)
		blank      = termcolor.New(colored, statusColor(statusBlank))
		outdated   = termcolor.New(colored, statusColor(statusOutdated))
		invalid    = termcolor.New(colored, statusColor(statusInvalid))
		incomplete = termcolor.New(colored, statusColor(statusIncomplete))
		complete   = termcolor.New(colored, statusColor(statusComplete))
		option     = termcolor.New(colored, colorOption)
	)
	var b strings.Builder
	for _, m := range list.Messages {
		var status string
		switch m.Status {
		case statusBlank:
			// The status of a message without translation in toki list,
			// which writes it in capitals.
			status = blank.Sprint(strings.ToUpper(tr.String("blank")))
		case statusOutdated:
			// The status of a message whose TIK changed in toki list,
			// which writes it in capitals.
			status = outdated.Sprint(strings.ToUpper(tr.String("outdated")))
		case statusInvalid:
			// The status of a message with wrong arguments or options in toki list,
			// which writes it in capitals.
			status = invalid.Sprint(strings.ToUpper(tr.String("invalid")))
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
		if m.Status == statusOutdated {
			b.WriteString("  ")
			// Line of toki list under an outdated message: its source message
			// before and after the TIK changed, quoted as they are.
			b.WriteString(outdated.Sprint(tr.String("source changed: {text} → {text}",
				strconv.Quote(m.PreviousSource), strconv.Quote(m.Source))))
			b.WriteByte('\n')
		}
		for _, err := range m.Errors {
			b.WriteString("  ")
			b.WriteString(invalid.Sprint(errorText(tr, err)))
			b.WriteByte('\n')
		}
		if len(m.Missing) > 0 {
			b.WriteString("  ")
			writeMissing(tr, &b, m.Missing, incomplete, option)
			b.WriteByte('\n')
		}
		if m.Draft != nil {
			b.WriteString("  ")
			// Line of toki list under a message with a draft of toki edit
			// or toki draft that isn't applied yet: the draft, quoted as it is.
			b.WriteString(tr.String("draft: {text}", strconv.Quote(*m.Draft)))
			b.WriteByte('\n')
		}
	}
	b.WriteString(listFooter(tr, list, opts, colored))
	_, _ = io.WriteString(w, b.String())
}

// writeMissing writes the line of the options a message lacks,
// as `missing options "few", "many"`, in c with the options in option.
func writeMissing(
	tr toki.Reader, b *strings.Builder, missing []string, c, option *color.Color,
) {
	// mark stands in for the options to find where the translation puts them.
	const mark = "\x00"
	var line string
	if len(missing) == 1 {
		// The line of toki list under a message that lacks a plural or select option.
		// The placeholder is the option in quotes, as "one", which stays as it is.
		line = tr.String("missing option {text}", mark)
	} else {
		// The line of toki list under a message that lacks plural or select options.
		// The placeholder lists the options in quotes, as "few", "many",
		// which stay as they are.
		line = tr.String("missing options {text}", mark)
	}
	// sprint writes s in c. An empty s would get escape codes only.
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

// printFormat prints the messages of list in format, one per line,
// with the colors of [printList] when colored.
func printFormat(w io.Writer, list messageList, format []formatPart, colored bool) {
	colors := make(map[color.Attribute]*color.Color)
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
					c = termcolor.New(true, a)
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

// formatColor returns the terminal color of the field name for m, or false for none.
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
	case "errors":
		return statusColor(statusInvalid), true
	}
	return 0, false
}

// listFooter returns [listTotal] and, if more messages follow,
// the -offset that lists them.
func listFooter(
	tr toki.Reader, list messageList, opts listOptions, colored bool,
) string {
	total, next := termcolor.New(colored, color.Bold), termcolor.New(colored, color.Faint)
	if list.Total == 0 && opts.toTranslate() {
		total.Add(color.FgGreen)
	}
	summary := total.Sprint(listTotal(tr, list, opts)) + "\n"
	if n := opts.offset + len(list.Messages); len(list.Messages) > 0 && n < list.Total {
		// Follows the total of toki list when more messages follow.
		// Keep -offset, a flag. The placeholder is its value, as 50.
		hint := tr.String("-offset {text} lists the next messages", strconv.Itoa(n))
		summary += next.Sprint(hint) + "\n"
	}
	return summary
}

// listTotal returns the last line of the list, as "50 of 312 messages to translate".
// When opts selects complete messages, it counts messages.
func listTotal(tr toki.Reader, list messageList, opts listOptions) string {
	toTranslate := opts.toTranslate()
	switch {
	case len(list.Messages) == list.Total && toTranslate:
		// The last line of toki list.
		return tr.String("{# messages} to translate", list.Total)
	case len(list.Messages) == list.Total:
		// The last line of toki list when it lists complete messages too.
		return tr.String("{# messages}", list.Total)
	case toTranslate:
		// The last line of toki list when -offset or -limit leave out messages,
		// as "50 of 312 messages to translate".
		return tr.String("{integer} of {# messages} to translate",
			len(list.Messages), list.Total)
	default:
		// The last line of toki list when it lists complete messages too and
		// -offset or -limit leave out messages, as "50 of 312 messages".
		return tr.String("{integer} of {# messages}", len(list.Messages), list.Total)
	}
}

// newCatalogSummary counts messages by locale, and by domain when byDomain.
// Every selected locale gets a row.
func newCatalogSummary(
	scan *codeparse.Scan, opts listOptions, messages []listMessage, byDomain bool,
) catalogSummary {
	var locales []string
	for c := range scan.Catalogs.SeqRead() {
		if opts.locales == nil || slices.Contains(opts.locales, c.ARB.Locale) {
			locales = append(locales, c.ARB.Locale.String())
		}
	}
	slices.Sort(locales)
	domains := []string{""} // Without byDomain, all domains count as one.
	if byDomain {
		domains = domains[:0]
		for _, m := range messages {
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
	for _, m := range messages {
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

// printSummary prints s as a table in the language of tr, with a domain column
// when byDomain and a total row when there are several rows.
func printSummary(
	tr toki.Reader, w io.Writer, s catalogSummary, byDomain, colored bool,
) {
	var (
		plain      = termcolor.New(false)
		heading    = termcolor.New(colored, color.Bold)
		blank      = termcolor.New(colored, statusColor(statusBlank))
		outdated   = termcolor.New(colored, statusColor(statusOutdated))
		invalid    = termcolor.New(colored, statusColor(statusInvalid))
		incomplete = termcolor.New(colored, statusColor(statusIncomplete))
		complete   = termcolor.New(colored, statusColor(statusComplete))
	)
	headings := []string{
		// Column heading in the summary of toki list: the locale of a catalog.
		tr.String("[summary column] Locale"),
		// Column heading in the summary of toki list: messages without translation.
		tr.String("[summary column] Blank"),
		// Column heading in the summary of toki list: messages whose TIK changed.
		tr.String("[summary column] Outdated"),
		// Column heading in the summary of toki list:
		// messages with wrong arguments or options.
		tr.String("[summary column] Invalid"),
		// Column heading in the summary of toki list:
		// messages that lack plural or select options.
		tr.String("[summary column] Incomplete"),
		// Column heading in the summary of toki list: messages with all their options.
		tr.String("[summary column] Complete"),
		// Column heading in the summary of toki list: the share of complete messages.
		tr.String("[summary column] Progress"),
	}
	labels := 1 // Left-aligned columns before the numbers.
	if byDomain {
		// Column heading in the summary of toki list: the domain of the TIKs.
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
		progress := summaryCell{"-", plain} // No messages.
		if all := c.Blank + c.Outdated + c.Invalid + c.Incomplete + c.Complete; all > 0 {
			// The share of the complete messages of a locale in the summary
			// of toki list, as 25%. It never rounds up to 100%.
			progress.text = tr.String("{integer}%", c.Complete*100/all)
			if c.Complete == all {
				progress.color = complete
			}
		}
		rows = append(rows, append(label,
			count(c.Blank, blank), count(c.Outdated, outdated),
			count(c.Invalid, invalid), count(c.Incomplete, incomplete),
			count(c.Complete, plain), progress,
		))
	}
	for _, l := range s.Locales {
		if byDomain {
			// "-" for TIKs without a domain.
			addRow(l.statusCounts, summaryCell{cmp.Or(l.Domain, "-"), plain},
				summaryCell{l.Locale, plain})
			continue
		}
		addRow(l.statusCounts, summaryCell{l.Locale, plain})
	}
	if len(s.Locales) > 1 {
		// Row label in the summary of toki list: the sum of the rows above.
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
