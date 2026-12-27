package cli

import (
	"fmt"
	"io"
	"slices"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/log"
	"github.com/romshark/toki/internal/termcolor"
)

// Draft implements the command `toki draft`.
type Draft struct{}

// draftReport is the result of toki draft, as -json prints it.
type draftReport struct {
	Drafted  int               `json:"drafted"`
	Rejected []rejectedMessage `json:"rejected"`
}

// Run runs toki draft. It prints in the language of tr, or with -json as English JSON.
func (*Draft) Run(
	osArgs, env []string, tr toki.Reader, stdin io.Reader, stderr, stdout io.Writer,
) Result {
	fs := newFlagSet("draft")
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

	report, changed := draftMessages(scan, messages)
	// The bundle leaves drafts out and stays as it is.
	if err := writeCatalogs(changed); err != nil {
		result.Err = err
		return result
	}
	if *jsonOut {
		result.Err = encodeJSON(stdout, report)
	} else {
		// Last line of toki draft: the number of messages that passed its checks.
		total := tr.String("drafted {# messages}", report.Drafted)
		printReport(tr, stdout, report.Rejected, total, termcolor.Enabled(env, stdout))
	}
	if n := len(report.Rejected); n > 0 && result.Err == nil {
		result.Err = &RejectedError{Rejected: n}
	}
	return result
}

// draftMessages makes the messages that pass [checkMessage] the drafts of their
// messages in the catalogs of scan, unless one has a different draft, and returns
// the catalogs it changed, which it leaves to the caller to write.
func draftMessages(
	scan *codeparse.Scan, messages []translation,
) (report draftReport, changed []*codeparse.Catalog) {
	report.Rejected = []rejectedMessage{}
	for _, m := range checkMessages(scan, messages) {
		if m.errs != nil {
			report.Rejected = append(report.Rejected, m.rejected())
			continue
		}
		msg := m.catalog.ARB.Messages[m.ID]
		draft, hasDraft := codeparse.Draft(msg)
		if hasDraft && draft != m.Message {
			// Keep the work of a person or of an earlier run for review.
			m.errs = errorList{ErrOtherDraft}
			report.Rejected = append(report.Rejected, m.rejected())
			continue
		}
		report.Drafted++
		if hasDraft || msg.ICUMessage == m.Message {
			continue // Drafted already, or nothing to review.
		}
		codeparse.SetDraft(&msg, m.Message)
		m.catalog.ARB.Messages[m.ID] = msg
		if !slices.Contains(changed, m.catalog) {
			changed = append(changed, m.catalog)
		}
	}
	return report, changed
}
