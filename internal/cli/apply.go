package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fatih/color"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	"github.com/romshark/tik/tik-go"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/internal/log"
	"github.com/romshark/toki/internal/termcolor"
	tikutil "github.com/romshark/toki/internal/tik"
)

// Apply implements the command `toki apply`.
type Apply struct{}

// applyExample is the input that the usage of toki apply shows.
const applyExample = `{"msgbe2fefc496f64dfb": {"de": "Hallo", "fr": "Bonjour"}}`

// applyReport is the result of toki apply, as -json prints it.
type applyReport struct {
	Applied  int               `json:"applied"`
	Rejected []rejectedMessage `json:"rejected"`
}

// translation is a message to apply.
type translation struct {
	Locale  string `json:"locale"`
	ID      string `json:"id"`
	Message string `json:"message"`
}

// rejectedMessage is a message of the input that toki apply rejected.
type rejectedMessage struct {
	translation
	Errors errorList `json:"errors"`
}

// errorList marshals to JSON as the English texts of its errors.
type errorList []error

func (l errorList) MarshalJSON() ([]byte, error) { return json.Marshal(l.texts()) }

func (l errorList) texts() []string {
	texts := make([]string, len(l))
	for i, err := range l {
		texts[i] = err.Error()
	}
	return texts
}

// Run runs toki apply. It prints in the language of tr, or with -json as English JSON.
func (*Apply) Run(
	osArgs, env []string, tr toki.Reader, stdin io.Reader, stderr, stdout io.Writer,
) Result {
	fs := newFlagSet("apply")
	// The usage of a flag.
	jsonOut := fs.Bool("json", false, tr.String("enables JSON output"))
	bundlePkg := config.BundlePkgFlag(tr, fs)
	if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:]), 1); err != nil {
		return Result{Err: err}
	}

	result := Result{JSON: *jsonOut}
	log.SetWriter(stderr, env, *jsonOut)
	tr = logReader(tr, *jsonOut)

	messages, err := readMessages(stdin, fs.Arg(0))
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrReadingMessages, err)
		return result
	}
	modDir, err := findModule(".")
	if err != nil {
		result.Err = err
		return result
	}
	scan, _, err := scanBundle(tr, env, modDir, *bundlePkg)
	if err != nil {
		result.Err = err
		return result
	}

	report, changed := applyMessages(scan, messages)
	if len(changed) > 0 {
		err := saveCatalogs(filepath.Join(modDir, *bundlePkg), scan, changed)
		if err != nil {
			result.Err = err
			return result
		}
	}
	if *jsonOut {
		result.Err = encodeJSON(stdout, report)
	} else {
		printApplyReport(tr, stdout, report, termcolor.Enabled(env, stdout))
	}
	if n := len(report.Rejected); n > 0 && result.Err == nil {
		result.Err = &RejectedError{Rejected: n}
	}
	return result
}

// readMessages decodes the translations in the file name, or in stdin if name is "",
// sorted by ID and locale. The input maps IDs to messages by locale, or is a [tikList].
func readMessages(stdin io.Reader, name string) ([]translation, error) {
	r := stdin
	if name != "" {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	dec := json.NewDecoder(r)
	in, err := readObject[json.RawMessage](dec)
	if errors.Is(err, io.EOF) {
		return nil, ErrNoMessages
	} else if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrTrailingInput
	}
	list := slices.ContainsFunc(in, func(m member[json.RawMessage]) bool {
		return m.name == "tiks"
	})
	var messages []translation
	for _, m := range in {
		if list {
			if m.name != "tiks" {
				continue
			}
			var tiks []listTIK
			if err := json.Unmarshal(m.value, &tiks); err != nil {
				return nil, err
			}
			for _, t := range tiks {
				for loc, tm := range t.Messages {
					messages = append(messages, translation{loc, t.ID, tm.Message})
				}
			}
			continue
		}
		byLocale, err := readObject[string](json.NewDecoder(bytes.NewReader(m.value)))
		if err != nil {
			return nil, fmt.Errorf("message %q: %w", m.name, err)
		}
		for _, l := range byLocale {
			messages = append(messages, translation{l.name, m.name, l.value})
		}
	}
	if len(messages) == 0 {
		return nil, ErrNoMessages
	}
	// Stable for a TIK listed twice.
	slices.SortStableFunc(messages, func(a, b translation) int {
		return cmp.Or(strings.Compare(a.ID, b.ID), strings.Compare(a.Locale, b.Locale))
	})
	return messages, nil
}

// member is a member of a JSON object.
type member[V any] struct {
	name  string
	value V
}

// readObject reads the members of a JSON object from dec. Unlike a map, it keeps
// a repeated name, which [applyMessages] rejects as a message given twice.
func readObject[V any](dec *json.Decoder) ([]member[V], error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var members []member[V]
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		m := member[V]{name: t.(string)}
		if err := dec.Decode(&m.value); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	_, err = dec.Token() // The closing brace.
	if errors.Is(err, io.EOF) {
		return nil, io.ErrUnexpectedEOF
	}
	return members, err
}

// applyMessages puts the messages that pass [checkMessage] into the catalogs of scan
// and returns the catalogs it changed, which it leaves to the caller to write.
func applyMessages(
	scan *codeparse.Scan, messages []translation,
) (report applyReport, changed []*codeparse.Catalog) {
	report.Rejected = []rejectedMessage{}
	type key struct {
		catalog *codeparse.Catalog
		id      string
	}
	keys := make([]key, len(messages))
	given := make(map[key]int, len(messages))
	for i, m := range messages {
		keys[i] = key{catalogOf(scan, m.Locale), m.ID}
		given[keys[i]]++
	}
	var tokenizer icumsg.Tokenizer
	translator := tik.NewICUTranslator(tik.DefaultConfig)
	for i, m := range messages {
		c := keys[i].catalog
		duplicate := given[keys[i]] > 1
		tokens, errs := checkMessage(scan, c, translator, &tokenizer, m, duplicate)
		if errs != nil {
			report.Rejected = append(report.Rejected, rejectedMessage{m, errs})
			continue
		}
		report.Applied++
		msg := c.ARB.Messages[m.ID]
		// A draft of toki edit stays for its author to apply or discard
		// unless the translation equals it.
		draft, hasDraft := codeparse.Draft(msg)
		draftApplied := hasDraft && draft == m.Message
		if draftApplied {
			codeparse.ClearDraft(&msg)
		}
		if msg.ICUMessage == m.Message && !draftApplied {
			continue
		}
		msg.ICUMessage, msg.ICUMessageTokens, msg.ICUMessageError = m.Message, tokens, nil
		codeparse.ClearPrevious(&msg)
		c.ARB.Messages[m.ID] = msg
		if !slices.Contains(changed, c) {
			changed = append(changed, c)
		}
	}
	return report, changed
}

// catalogOf returns the catalog of scan for the BCP 47 locale s, nil for none.
func catalogOf(scan *codeparse.Scan, s string) *codeparse.Catalog {
	tag, err := locale.Parse(s)
	if err != nil {
		return nil
	}
	for c := range scan.Catalogs.SeqRead() {
		if c.ARB.Locale == tag {
			return c
		}
	}
	return nil
}

// checkMessage returns the tokens of the message of m, or the errors that reject it.
// c is the catalog of its locale, nil for none.
func checkMessage(
	scan *codeparse.Scan, c *codeparse.Catalog, translator *tik.ICUTranslator,
	tokenizer *icumsg.Tokenizer, m translation, duplicate bool,
) ([]icumsg.Token, []error) {
	if c == nil {
		return nil, []error{&NoCatalogError{Locale: m.Locale}}
	}
	i, ok := scan.TextIndexByID.Get(m.ID)
	switch {
	case !ok:
		return nil, []error{&NoMessageError{ID: m.ID}}
	case duplicate:
		return nil, []error{ErrDuplicateMessage}
	case m.Message == "":
		return nil, []error{ErrEmptyMessage}
	}
	text, loc := scan.Texts.At(i), c.ARB.Locale
	// Sending such a message unchanged does no harm.
	if loc == scan.DefaultLocale && m.Message != c.ARB.Messages[m.ID].ICUMessage &&
		tikutil.ProducesCompleteICU(loc, text.TIK) {
		return nil, []error{ErrDeterminedMessage}
	}
	tokens, err := icu.Tokenize(tokenizer, loc, nil, m.Message)
	if err != nil {
		return nil, []error{err}
	}
	sig, err := icu.TIKSignature(translator, text.TIK)
	if err != nil {
		return nil, []error{err}
	}
	msg := arb.Message{ICUMessage: m.Message, ICUMessageTokens: tokens}
	return tokens, messageErrors(loc, msg, sig)
}

// messageErrors returns the [*icu.SyntaxError], or the [ArgError]s and
// [OptionError]s, of msg in loc, whose TIK has signature sig.
func messageErrors(loc locale.Tag, msg arb.Message, sig icu.Signature) []error {
	if msg.ICUMessageError != nil {
		return []error{msg.ICUMessageError}
	}
	raw, tokens := msg.ICUMessage, msg.ICUMessageTokens
	var errs []error
	for _, p := range sig.Check(icu.Args(raw, tokens)) {
		errs = append(errs, &ArgError{p})
	}
	for _, p := range icu.Analyze(loc, raw, tokens, codeparse.ICUSelectOptions) {
		errs = append(errs, &OptionError{p})
	}
	return errs
}

// printApplyReport prints report in the language of tr, laid out as [printList] does.
func printApplyReport(tr toki.Reader, w io.Writer, report applyReport, colored bool) {
	var (
		loc   = termcolor.New(colored, colorLocale)
		id    = termcolor.New(colored, colorID)
		total = termcolor.New(colored, color.Bold)
	)
	// Status of a message that toki apply rejects, written in capitals.
	status := strings.ToUpper(tr.String("rejected"))
	status = termcolor.New(colored, color.FgRed).Sprint(status)
	var b strings.Builder
	for _, m := range report.Rejected {
		_, _ = fmt.Fprintf(&b, "%s %s %s\n  %q\n",
			status, loc.Sprint(m.Locale), id.Sprint(m.ID), m.Message)
		for _, err := range m.Errors {
			b.WriteString("  ")
			b.WriteString(errorText(tr, err))
			b.WriteByte('\n')
		}
	}
	if len(report.Rejected) == 0 {
		total.Add(color.FgGreen)
	}
	// Last line of toki apply: the number of messages that passed its checks.
	b.WriteString(total.Sprint(tr.String("applied {# messages}", report.Applied)))
	b.WriteByte('\n')
	_, _ = io.WriteString(w, b.String())
}
