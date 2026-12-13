package cli

import (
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
const applyExample = `{"messages": [{"locale": "de", "id": "msgbe2fefc496f64dfb", ` +
	`"message": "Hallo"}]}`

// applyReport is the result of toki apply, as -json prints it.
type applyReport struct {
	Applied  int               `json:"applied"`
	Rejected []rejectedMessage `json:"rejected"`
}

// rejectedMessage is a message of the input that toki apply rejected.
type rejectedMessage struct {
	Locale  string    `json:"locale"`
	ID      string    `json:"id"`
	Message string    `json:"message"`
	Errors  errorList `json:"errors"`
}

// errorList marshals to JSON as the English texts of its errors.
type errorList []error

func (l errorList) MarshalJSON() ([]byte, error) {
	texts := make([]string, len(l))
	for i, err := range l {
		texts[i] = err.Error()
	}
	return json.Marshal(texts)
}

// Run runs toki apply. It prints in the language of tr, or with -json as English JSON.
func (*Apply) Run(
	osArgs, env []string, tr toki.Reader, stdin io.Reader, stderr, stdout io.Writer,
) Result {
	fs := newFlagSet("apply")
	// The usage of a flag.
	jsonOut := fs.Bool("json", false, tr.String("enables JSON output"))
	// The usage of a flag.
	bundlePkg := fs.String("b", config.DefaultBundlePkgPath, tr.String(
		"path to generated Go bundle package"))
	if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:])); err != nil {
		return Result{Err: err}
	}
	if fs.NArg() > 1 {
		return Result{Err: fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
			&UnexpectedArgError{Arg: fs.Arg(1)})}
	}

	result := Result{JSON: *jsonOut}
	log.SetWriter(stderr, env, *jsonOut)
	tr = logReader(tr, *jsonOut)

	messages, err := readMessages(stdin, fs.Arg(0))
	if err != nil {
		result.Err = fmt.Errorf("%w: %w", ErrReadingMessages, err)
		return result
	}
	modDir, err := filepath.Abs(".")
	if err != nil {
		result.Err = fmt.Errorf("resolving working directory: %w", err)
		return result
	}
	scan, native, err := scanBundle(tr, env, modDir, *bundlePkg)
	if err != nil {
		result.Err = err
		return result
	}

	report, changed := applyMessages(scan, native, messages)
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

// readMessages decodes the [messageList] in the file name, or in stdin if name is "".
func readMessages(stdin io.Reader, name string) ([]listMessage, error) {
	r := stdin
	if name != "" {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	var in messageList
	err := json.NewDecoder(r).Decode(&in)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(in.Messages) == 0 {
		return nil, ErrNoMessages
	}
	return in.Messages, nil
}

// applyMessages puts the messages that pass [checkMessage] into the catalogs of scan
// and returns the catalogs it changed, which it leaves to the caller to write.
func applyMessages(
	scan *codeparse.Scan, native *codeparse.Catalog, messages []listMessage,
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
	for i, m := range messages {
		c := keys[i].catalog
		tokens, errs := checkMessage(scan, native, c, &tokenizer, m, given[keys[i]] > 1)
		if errs != nil {
			report.Rejected = append(report.Rejected, rejectedMessage{
				Locale: m.Locale, ID: m.ID, Message: m.Message, Errors: errs,
			})
			continue
		}
		report.Applied++
		msg := c.ARB.Messages[m.ID]
		if msg.ICUMessage == m.Message {
			continue
		}
		msg.ICUMessage, msg.ICUMessageTokens = m.Message, tokens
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
// c is the catalog of its locale, nil for none, and native that of the default locale.
func checkMessage(
	scan *codeparse.Scan, native, c *codeparse.Catalog, tokenizer *icumsg.Tokenizer,
	m listMessage, duplicate bool,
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
	tokens, err := tokenizer.Tokenize(loc, nil, m.Message)
	if err != nil {
		return nil, []error{&ICUSyntaxError{Index: tokenizer.Pos(), Err: err}}
	}
	source := native.ARB.Messages[m.ID]
	errs := argErrors(icu.Args(m.Message, tokens),
		icu.Args(source.ICUMessage, source.ICUMessageTokens), genderArgs(text.TIK))
	for _, p := range icu.Analyze(loc, m.Message, tokens, codeparse.ICUSelectOptions) {
		errs = append(errs, &OptionError{Problem: p})
	}
	return tokens, errs
}

// genderArgs returns a {varN_gender, select, ...} for each {name} placeholder of t.
func genderArgs(t tik.TIK) (args []icu.Arg) {
	for i, p := range t.Placeholders() {
		if p.Type == tik.TokenTypeTextWithGender {
			args = append(args,
				icu.Arg{Name: fmt.Sprintf("var%d_gender", i), Type: "select"})
		}
	}
	return args
}

// argErrors checks args, the arguments of a translation, against source, those of
// its source message, and gender, the selects that [genderArgs] lets it add.
func argErrors(args, source, gender []icu.Arg) (errs []error) {
	var allowed []string
	for _, a := range args {
		if slices.Contains(source, a) || slices.Contains(gender, a) {
			continue
		}
		if allowed == nil {
			allowed = make([]string, 0, len(source)+len(gender))
			for _, s := range slices.Concat(source, gender) {
				allowed = append(allowed, s.String())
			}
		}
		errs = append(errs, &UnknownArgError{Arg: a.String(), Args: allowed})
	}
	// An argument with another type or style is already unknown.
	for _, s := range source {
		if !slices.ContainsFunc(args, func(a icu.Arg) bool { return a.Name == s.Name }) {
			errs = append(errs, &MissingArgError{Arg: s.String()})
		}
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
