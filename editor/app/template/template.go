package template

import (
	"encoding/json"
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"strings"

	"github.com/romshark/morpheus/neo"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/datapagesgen/action"
	"github.com/romshark/toki/editor/app/datapagesgen/href"
	"github.com/romshark/toki/internal/icu"
)

// ActionExcludeEditor excludes the "editor" signal tree (and default
// "_"-prefixed signals) from POST payloads.
const ActionExcludeEditor = `(^_|\._|^editor\.)`

// NoEditorSignals applies ActionExcludeEditor to an action.
var NoEditorSignals = action.WithFilterSignals("", ActionExcludeEditor)

// openNavSearch is the Datastar expression that opens the search of the
// navbar and focuses its field, which shows once $_navsearch is set.
const openNavSearch = `$_navsearch=true;
requestAnimationFrame(() => document.getElementById('navsearch-input')?.focus())`

// idNavSearchClose is the element id of the button that closes the search
// of the navbar, which Escape clicks.
const idNavSearchClose = "navsearch-close"

// LangSystem is the interface language preference that follows the
// languages the browser asks for.
const LangSystem = "system"

// codeMark stands in for a code span in a localized text, which [withCode]
// renders. Pass it as the argument of the TIK's placeholder for the code.
const codeMark = "￼"

// jsString quotes s as a JavaScript string for a Datastar expression.
func jsString(s string) string {
	b, _ := json.Marshal(s) // A string always marshals.
	return string(b)
}

// EditorID is the element id of the <toki-editor> editing the message of
// TIK tikID in locale.
func EditorID(tikID, locale string) string {
	return "editor-" + tikID + "-" + locale
}

// The keys of the collapsible sections. The TIKs page has the first 4 in
// its sidebar. The TIK page has the next in its sidebar and the last in its
// main area.
const (
	SectionDomains      = "domains"
	SectionLocales      = "locales"
	SectionStatuses     = "statuses"
	SectionPlaceholders = "placeholders"
	SectionMessages     = "messages"
	SectionOccurrences  = "occurrences"
)

// The statuses of TIKs that the sidebar filters by, as the URL names them.
const (
	StatusChanged      = "changed"
	StatusComplete     = "complete"
	StatusIncomplete   = "incomplete"
	StatusUntranslated = "untranslated"
	StatusOutdated     = "outdated"
	StatusInvalid      = "invalid"
)

// The kinds of TIKs that the sidebar filters by, as the URL names them:
// a TIK without placeholders and a TIK with a placeholder of a kind.
const (
	KindPlain    = "plain"
	KindText     = "text"     // {text}
	KindName     = "name"     // {name}
	KindPlural   = "plural"   // {# ...}
	KindOrdinal  = "ordinal"  // {ordinal}
	KindInteger  = "integer"  // {integer}
	KindNumber   = "number"   // {number}
	KindDate     = "date"     // {date-full} and the other dates
	KindTime     = "time"     // {time-full} and the other times
	KindCurrency = "currency" // {currency}
)

// The bounds of the width that the user drags the sidebar to. The minimum
// keeps every label of the sidebar on 1 line in every language.
const (
	SidebarMinWidth = "15rem"
	SidebarMaxWidth = "32rem"
)

// CollapsibleSections lists the keys of the collapsible sections.
var CollapsibleSections = []string{
	SectionDomains, SectionLocales, SectionStatuses, SectionPlaceholders,
	SectionMessages, SectionOccurrences,
}

// sectionOpen returns the open attribute of collapsible section key. A page load
// sets it from closed. A server re-render passes nil and leaves the attribute
// unset, which keeps the section as the user set it.
func sectionOpen(closed map[string]bool, key string) neo.Attr[bool] {
	if closed == nil {
		return neo.Attr[bool]{}
	}
	return neo.Set(!closed[key])
}

// sectionTogglePayload is the payload that collapsible section key sends
// when the user opens or closes it.
func sectionTogglePayload(key string) string {
	k, _ := json.Marshal(key) // A string always marshals.
	return fmt.Sprintf("{section: %s, open: evt.detail.open}", k)
}

// tiksSectionToggle is the action that collapsible section key of the TIKs
// page calls when the user opens or closes it.
func tiksSectionToggle(key string) string {
	return action.PageTIKs.SetSectionOpen.POST(
		action.WithPayload(sectionTogglePayload(key)))
}

// tikSectionToggle is the action that collapsible section key of the page
// of TIK id calls when the user opens or closes it.
func tikSectionToggle(id, key string) string {
	return action.PageTIK.SetSectionOpen.POST(id,
		action.WithPayload(sectionTogglePayload(key)))
}

// localeOrderItemIDPrefix starts the element id of each item of a sortable
// locale list. The list reports its order as these ids.
const localeOrderItemIDPrefix = "locale-order-"

// localeOrderItemID is the element id of locale's item in a sortable
// locale list.
func localeOrderItemID(locale string) string {
	return localeOrderItemIDPrefix + locale
}

// LocaleOfOrderItemID returns the locale of the sortable locale list item
// with element id, and false if id is no such item.
func LocaleOfOrderItemID(id string) (locale string, ok bool) {
	return strings.CutPrefix(id, localeOrderItemIDPrefix)
}

// EditorValueSignal returns the JS expression $editor[tikID][locale].
// Bracket notation is required for hyphenated locales (e.g. en-US).
func EditorValueSignal(tikID, locale string) string {
	return fmt.Sprintf("$editor['%s']['%s']", tikID, locale)
}

// editorChangeBefore copies a <toki-editor> change into $icumsg, which the
// set actions read, and into $editor, which the editor's data-attr:value
// binding follows.
func editorChangeBefore(tikID, locale string) action.Option {
	return action.WithBefore(
		"$icumsg=evt.detail.value;" +
			EditorValueSignal(tikID, locale) + "=evt.detail.value",
	)
}

// InitEditorSignals returns the JSON seed for data-signals:editor.
func InitEditorSignals(tiks []TIK) string {
	m := make(map[string]map[string]string, len(tiks))
	for i := range tiks {
		inner := make(map[string]string, len(tiks[i].ICU))
		for _, msg := range tiks[i].ICU {
			inner[msg.Catalog.Locale] = msg.Message
		}
		m[tiks[i].ID] = inner
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(fmt.Errorf("unexpected JSON marshaling err: %w", err))
	}
	return string(b)
}

// InitEditorSignalsOne is the single-TIK variant.
func InitEditorSignalsOne(tk *TIK) string {
	inner := make(map[string]string, len(tk.ICU))
	for _, msg := range tk.ICU {
		inner[msg.Catalog.Locale] = msg.Message
	}
	b, err := json.Marshal(map[string]map[string]string{tk.ID: inner})
	if err != nil {
		panic(fmt.Errorf("unexpected JSON marshaling err: %w", err))
	}
	return string(b)
}

// UIPrefs holds user interface appearance preferences read from cookies.
type UIPrefs struct {
	Theme          string // "light", "dark", "system"
	Motion         string // "animated", "reduced", "system"
	Contrast       string // "standard", "more", "system"
	UIFont         string
	EditorFont     string
	UIFontSize     string
	EditorFontSize string
	// Pre-resolved CSS values.
	UIFontCSS         string // CSS font-family
	EditorFontCSS     string // CSS font-family
	UIFontSizeCSS     string // CSS font-size
	EditorFontSizeCSS string // CSS font-size
	SidebarWidthCSS   string // CSS width of the sidebar, "" for the default
}

// DashboardStats holds statistics for the dashboard page.
type DashboardStats struct {
	IsHybrid        bool // True when running as a native Wails desktop app.
	Dir             string
	NumTIKs         int
	NumLocales      int
	NumDomains      int
	DefaultLocale   string
	Locales         []LocaleStats
	Domains         []DomainInfo
	SaveStatus      SaveStatus
	NumComplete     int
	NumIncomplete   int
	NumUntranslated int
	NumOutdated     int
	NumInvalid      int
	Completeness    float64 // 0.0–1.0
}

// StatusCounts counts TIKs or messages by status for a row of a table
// of the dashboard.
type StatusCounts struct {
	Complete     int
	Incomplete   int // Missing plural or select options, or with ones not allowed.
	Untranslated int
	Outdated     int
	Invalid      int
	Changed      int     // With drafts.
	Completeness float64 // 0.0–1.0
}

// LocaleStats holds the statistics of a locale for the dashboard.
// It counts messages, each by its first status in the order
// outdated, untranslated, invalid, incomplete and complete,
// and the messages with drafts as well.
type LocaleStats struct {
	Locale  string
	Default bool
	StatusCounts
}

// attentionItem is a row of the list of what needs attention on the dashboard.
type attentionItem struct {
	Status  string // As [StatusInvalid].
	Title   string
	Action  string
	Locales []string // The locales concerned.
}

// attentionItems lists what of stats needs attention, the worst first.
// [StatusChanged] stands for the drafts to apply.
func attentionItems(tr toki.Reader, stats DashboardStats) []attentionItem {
	var items []attentionItem
	add := func(
		status string, n int, title, action string, count func(StatusCounts) int,
	) {
		if n > 0 {
			items = append(items,
				attentionItem{status, title, action, localesWith(stats.Locales, count)})
		}
	}
	add(StatusInvalid, stats.NumInvalid,
		// Item of the list of what needs attention on the dashboard.
		tr.String("{# TIKs} with ICU errors", stats.NumInvalid),
		// Button that opens the TIKs with ICU errors or wrong plural options.
		tr.String("[action] Fix"),
		func(c StatusCounts) int { return c.Invalid })
	add(StatusIncomplete, stats.NumIncomplete,
		// Item of the list of what needs attention on the dashboard: messages that lack
		// plural or select options their language needs, or use one it doesn't allow.
		tr.String("{# TIKs} with wrong plural or select options", stats.NumIncomplete),
		// Button that opens the TIKs with ICU errors or wrong plural options.
		tr.String("[action] Fix"),
		func(c StatusCounts) int { return c.Incomplete })
	add(StatusUntranslated, stats.NumUntranslated,
		// Item of the list of what needs attention on the dashboard.
		tr.String("{# TIKs} with missing translations", stats.NumUntranslated),
		// Button that opens the TIKs with missing translations.
		tr.String("[action] Translate"),
		func(c StatusCounts) int { return c.Untranslated })
	add(StatusOutdated, stats.NumOutdated,
		// Item of the list of what needs attention on the dashboard: translations
		// of the old text of a changed TIK.
		tr.String("{# TIKs} with outdated translations", stats.NumOutdated),
		// Button that opens the TIKs whose translations no longer fit a changed TIK.
		tr.String("[action] Update"),
		func(c StatusCounts) int { return c.Outdated })
	add(StatusChanged, stats.SaveStatus.NumDrafts,
		// Item of the list of what needs attention on the dashboard: edits of
		// messages that aren't written into the catalogs yet.
		tr.String("{# drafts} to apply", stats.SaveStatus.NumDrafts),
		// Button that opens the list of drafts to apply.
		tr.String("[action] Review"),
		func(c StatusCounts) int { return c.Changed })
	return items
}

// localesWith returns the locales of stats whose count is above 0.
func localesWith(stats []LocaleStats, count func(StatusCounts) int) []string {
	var locales []string
	for _, ls := range stats {
		if count(ls.StatusCounts) > 0 {
			locales = append(locales, ls.Locale)
		}
	}
	return locales
}

// withFilter returns q with the status filter status, as [StatusInvalid].
func withFilter(q href.QueryPageTIKs, status string) href.QueryPageTIKs {
	q.Filter = status
	return q
}

// relDir returns dir relative to the project directory root, "" for root itself,
// or dir when it has no relative path.
func relDir(root, dir string) string {
	rel, err := filepath.Rel(root, dir)
	switch {
	case err != nil:
		return dir
	case rel == ".":
		return ""
	}
	return rel
}

// DomainFilter is a domain in the domain tree of the sidebar filter.
type DomainFilter struct {
	FullName   string // Dot-separated qualified name used as filter value.
	SignalKey  string // FullName encoded as a Datastar signal key, an identifier.
	Name       string // Display name.
	NumTIKs    int    // TIKs directly in the domain.
	SubDomains []DomainFilter
}

// Subtree iterates over d and its sub-domains, depth first.
func (d DomainFilter) Subtree() iter.Seq[DomainFilter] {
	return func(yield func(DomainFilter) bool) {
		d.walk(yield)
	}
}

// AllDomains iterates over the domains of the domain tree, depth first.
func (data DataIndex) AllDomains() iter.Seq[DomainFilter] {
	return func(yield func(DomainFilter) bool) {
		for _, d := range data.Domains {
			if !d.walk(yield) {
				return
			}
		}
	}
}

func (d DomainFilter) walk(yield func(DomainFilter) bool) bool {
	if !yield(d) {
		return false
	}
	for _, sub := range d.SubDomains {
		if !sub.walk(yield) {
			return false
		}
	}
	return true
}

type DataIndex struct {
	IsHybrid bool // True when running as a native Wails desktop app.
	Dir      string
	TIKs     []TIK // windowed slice of full TIKs to render
	Catalogs []*Catalog
	Domains  []DomainFilter // The roots of the domain tree.

	// ClosedSections holds the collapsible sections that the user closed,
	// read from the cookies on a page load. A server re-render leaves it nil,
	// which keeps each section as the user set it. See [sectionOpen].
	ClosedSections map[string]bool

	// UserAgent is the User-Agent of the request of a page load, for which
	// the server renders the keys of shortcut hints. A server re-render
	// leaves it empty, and <neo-kbd> renders them in the browser.
	UserAgent string

	// ShownLocales which locales are shown (nil = all)
	ShownLocales map[string]bool

	// ShownDomains which domains are shown (nil = all)
	ShownDomains map[string]bool

	// ShownStatuses holds the statuses of the TIKs that are shown (nil = all).
	ShownStatuses map[string]bool

	// ShownKinds holds the kinds of the TIKs that are shown (nil = all),
	// as [KindText].
	ShownKinds map[string]bool

	// Pagination.
	PageIdx       int // 0-based index of the current page
	PageSize      int // number of TIKs per page
	TotalFiltered int // total TIKs after filtering

	NumChanged      int
	NumUntranslated int
	NumOutdated     int
	NumComplete     int
	NumIncomplete   int
	NumInvalid      int
	// NumKinds holds the number of TIKs of each kind, as [KindText].
	NumKinds    map[string]int
	SaveStatus  SaveStatus
	SearchQuery string
}

// PageSizeOptions lists the page size choices offered by the
// per-page selector. The first entry is the default.
var PageSizeOptions = []int{10, 25, 50, 100}

// DefaultPageSize is the page size used when none is specified or
// when an invalid value is supplied.
const DefaultPageSize = 25

// NormalizePageSize clamps n to one of PageSizeOptions, returning
// DefaultPageSize when n is not one of the allowed values.
func NormalizePageSize(n int) int {
	if slices.Contains(PageSizeOptions, n) {
		return n
	}
	return DefaultPageSize
}

// TotalPages returns the total number of pages for the current filter.
func (d DataIndex) TotalPages() int {
	if d.PageSize <= 0 || d.TotalFiltered <= 0 {
		return 0
	}
	return (d.TotalFiltered + d.PageSize - 1) / d.PageSize
}

type ICUMessage struct {
	ID string
	// Problems lists the plural and select options the message lacks or
	// mustn't have.
	Problems []icu.Problem
	// ArgProblems lists the arguments the message uses but its TIK doesn't give,
	// and those it lacks.
	ArgProblems []icu.ArgProblem
	Message     string
	// Active is the message the bundle uses. Message differs when it's a draft.
	Active     string
	Error      *ICUError // nil when the message is valid.
	Catalog    *Catalog
	IsReadOnly bool
	// PreviousSource and PreviousMessage are the source message and translation
	// of the TIK that this message's TIK replaced.
	PreviousSource  string
	PreviousMessage string
}

// Invalid reports whether m isn't valid ICU, has argument problems or has an option
// that isn't allowed, which toki generate rejects.
func (m *ICUMessage) Invalid() bool {
	return m.Error != nil || len(m.ArgProblems) > 0 ||
		slices.ContainsFunc(m.Problems, func(p icu.Problem) bool {
			return p.Invalid != ""
		})
}

// Draft reports whether m has an edit that isn't applied yet.
func (m *ICUMessage) Draft() bool { return m.Message != m.Active }

// CanApply reports whether the draft of m can be applied. Like toki apply -drafts,
// it rejects one that lacks plural or select options.
func (m *ICUMessage) CanApply() bool {
	return m.Draft() && !m.IsReadOnly && !m.Invalid() && len(m.Problems) == 0
}

// Untranslated reports whether m has no translation, not even a previous one.
func (m *ICUMessage) Untranslated() bool {
	return m.Message == "" && m.PreviousMessage == ""
}

// Outdated reports whether m has only a previous translation,
// which the bundle ignores.
func (m *ICUMessage) Outdated() bool {
	return m.Message == "" && m.PreviousMessage != ""
}

// SourceOccurrence is a location where a TIK appears in the source code.
type SourceOccurrence struct {
	File        string // Absolute path.
	DisplayFile string // Path relative to project dir (for display).
	Line        int
	Column      int
}

// Pos returns ":line:col" as a single string.
func (o SourceOccurrence) Pos() string {
	return fmt.Sprintf(":%d:%d", o.Line, o.Column)
}

type TIK struct {
	ID          string
	TIK         string
	Signature   icu.Signature // Of its messages.
	Description string
	Domain      string   // Fully qualified domain name (empty if no domain).
	Kinds       []string // Of its placeholders, as [KindText], or [KindPlain].
	ICU         []*ICUMessage
	Occurrences []SourceOccurrence
	// Status flags for client-side filtering.
	IsChanged      bool
	IsUntranslated bool
	IsOutdated     bool
	IsComplete     bool
	IsIncomplete   bool
	IsInvalid      bool
}

type Catalog struct {
	Locale  string
	Default bool
}

// SourceError is a source-code parse error surfaced on the project-dir
// page when the bundle cannot be loaded.
type SourceError struct {
	File string // Path to the offending file (typically absolute).
	Line int
	Col  int
	Err  string
}

// DataProjectDir holds what the project page shows.
type DataProjectDir struct {
	Dir          string // The folder of the open project, "" for none.
	ProjectErr   ProjectError
	RepairErr    string
	NumCorrupt   int
	NumMissing   int
	SourceErrors []SourceError
	IsHybrid     bool           // The desktop app, which can pick a folder in a dialog.
	Check        ProjectCheck   // What Dir holds.
	Recent       []ProjectCheck // The projects opened before, the last one first.
}

// SaveStatus counts the drafts and holds the last write and build errors.
type SaveStatus struct {
	NumDrafts        int // Drafts that can be applied.
	NumInvalidDrafts int // Drafts to fix or complete before they can be applied.
	WriteErr         string
	BuildErr         string
}

// DataDrafts holds what the drafts page shows.
type DataDrafts struct {
	SaveStatus SaveStatus
	Drafts     []TIKDrafts // The drafts that can be applied, by TIK.
}

// TIKDrafts holds the drafts of the messages of a TIK.
type TIKDrafts struct {
	ID     string
	TIK    string
	Drafts []MessageDraft
}

// MessageDraft is the draft of the message of a locale.
type MessageDraft struct {
	Locale string
	Active string // The message the bundle uses, "" if it has none.
	Draft  string
}

// DomainInfo holds display data for a single TIK domain.
type DomainInfo struct {
	Name        string
	Description string
	Dir         string // Absolute path.
	FullName    string // Dot-separated path (e.g. "myapp.storefront.checkout").
	NumTIKs     int    // TIKs in the domain and its sub-domains, as are the counts.
	// The counts are of TIKs with a message of the status in any locale.
	StatusCounts
	SubDomains []DomainInfo
}

// domainsParam returns the domain filter of the URL of the TIKs page
// that shows the TIKs of d and its sub-domains.
func domainsParam(d DomainInfo) string {
	var b strings.Builder
	var write func(DomainInfo)
	write = func(d DomainInfo) {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(d.FullName)
		for _, sub := range d.SubDomains {
			write(sub)
		}
	}
	write(d)
	return b.String()
}
