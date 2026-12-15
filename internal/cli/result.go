package cli

import (
	"errors"
	"fmt"
	"go/token"
	"io"
	"log/slog"
	"time"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/gengo"
	"github.com/romshark/toki/internal/log"
)

type Result struct {
	Config   *config.ConfigGenerate
	JSON     bool // Whether the command ran with -json, which logs in English.
	Start    time.Time
	ModDir   string // The module of Scan, which the output gives positions relative to.
	Scan     *codeparse.Scan
	NewTexts []codeparse.Text
	Removed  []RemovedTIK // Sorted by ID.
	// ChangedTIKs counts the new TIKs that keep the translations of removed ones.
	ChangedTIKs int
	Err         error
}

// RemovedTIK is a TIK gone from the source code.
type RemovedTIK struct {
	ID     string `json:"id"`
	Source string `json:"source"` // The message of the default locale.
	// Locales that lose a translation, empty when a changed TIK keeps them.
	Locales []string `json:"locales,omitempty"`
}

type ResultJSONCatalog struct {
	Locale       string  `json:"locale"`
	Completeness float64 `json:"completeness"`
}
type ResultJSONSourceError struct {
	Error string `json:"error"`
	File  string `json:"file"`
	Line  int    `json:"line"`
	Col   int    `json:"col"`
}

type ResultJSON struct {
	Error          string                  `json:"error,omitempty"`
	StringCalls    int64                   `json:"string-calls"`
	WriteCalls     int64                   `json:"write-calls"`
	TIKs           int                     `json:"tiks"`
	TIKsUnique     int                     `json:"tiks-unique"`
	TIKsNew        int                     `json:"tiks-new"`
	TIKsChanged    int                     `json:"tiks-changed"`
	TIKsRemoved    int                     `json:"tiks-removed"`
	Removed        []RemovedTIK            `json:"removed,omitempty"`
	FilesTraversed int                     `json:"files-traversed"`
	SourceErrors   []ResultJSONSourceError `json:"source-errors,omitempty"`
	TimeMS         int64                   `json:"time-ms"`
	Catalogs       []ResultJSONCatalog     `json:"catalogs"`
}

func (r Result) mustPrintJSON(stdout io.Writer) {
	var errMsg string
	if r.Err != nil {
		errMsg = r.Err.Error()
	}
	data := ResultJSON{
		Error:       errMsg,
		TIKsNew:     len(r.NewTexts),
		TIKsChanged: r.ChangedTIKs,
		TIKsRemoved: len(r.Removed),
		Removed:     r.Removed,
		TimeMS:      time.Since(r.Start).Milliseconds(),
	}
	// Errors that stop the source scan leave no scan to report.
	if r.Scan != nil {
		data.StringCalls = r.Scan.StringCalls.Load()
		data.WriteCalls = r.Scan.WriteCalls.Load()
		data.TIKs = r.Scan.Texts.Len()
		data.TIKsUnique = r.Scan.TextIndexByID.Len()
		data.FilesTraversed = int(r.Scan.FilesTraversed.Load())
		_ = r.Scan.SourceErrors.Access(func(s []codeparse.SourceError) error {
			data.SourceErrors = make([]ResultJSONSourceError, len(s))
			for i, serr := range s {
				pos := codeparse.RelPosition(r.ModDir, serr.Position)
				data.SourceErrors[i] = ResultJSONSourceError{
					Error: serr.Err.Error(),
					File:  pos.Filename,
					Line:  pos.Line,
					Col:   pos.Column,
				}
			}
			return nil
		})
		_ = r.Scan.Catalogs.Access(func(s []*codeparse.Catalog) error {
			data.Catalogs = make([]ResultJSONCatalog, len(s))
			for i, c := range s {
				completeness := completeness(c)
				data.Catalogs[i] = ResultJSONCatalog{
					Locale:       c.ARB.Locale.String(),
					Completeness: completeness,
				}
			}
			return nil
		})
	}
	if err := encodeJSON(stdout, data); err != nil {
		panic(fmt.Errorf("encoding JSON to stdout: %w", err))
	}
}

// logReader returns the reader for logs: English in JSON mode, for programs, else tr.
func logReader(tr toki.Reader, json bool) toki.Reader {
	if json {
		return toki.Default()
	}
	return tr
}

// fmtPos formats pos as file:line:column with the file relative to modDir.
func fmtPos(modDir string, pos token.Position) string {
	return log.FmtPos(codeparse.RelPosition(modDir, pos))
}

// logSourceErrors logs the source errors of scan of the module in modDir
// in the language of tr.
func logSourceErrors(tr toki.Reader, modDir string, scan *codeparse.Scan) {
	_ = scan.SourceErrors.Access(func(s []codeparse.SourceError) error {
		if l := len(s); l > 0 {
			// Log message that heads the list of the errors in the source code.
			log.Error(tr.String("source errors"), nil, slog.Int("total", l))
			for _, e := range s {
				// Log message of an error in the source code,
				// which follows in English with its position.
				log.Error(tr.String("source"), e.Err,
					slog.String("pos", fmtPos(modDir, e.Position)))
			}
		}
		return nil
	})
}

// Print logs r in the language of tr and, in JSON mode, writes it to stdout as JSON.
func (r Result) Print(tr toki.Reader, stdout io.Writer) {
	tr = logReader(tr, r.JSON)
	if r.Err != nil {
		log.Error(errorText(tr, r.Err), nil)
	}
	if r.Config == nil {
		return
	}
	if r.JSON {
		r.mustPrintJSON(stdout)
		return
	}

	if r.Scan != nil {
		logSourceErrors(tr, r.ModDir, r.Scan)

		// The summary names the incomplete catalogs.
		if !r.Config.Stat && !errors.Is(r.Err, ErrBundleIncomplete) {
			return
		}

		fields := []any{
			slog.Int("tiks.total", r.Scan.Texts.Len()),
			slog.Int("tiks.unique", r.Scan.TextIndexByID.Len()),
			slog.Int("tiks.new", len(r.NewTexts)),
			slog.Int("tiks.changed", r.ChangedTIKs),
			slog.Int("tiks.removed", len(r.Removed)),
			slog.Int64("scan.files", r.Scan.FilesTraversed.Load()),
			slog.String("scan.duration", time.Since(r.Start).String()),
			slog.Int64("catalogs", int64(r.Scan.Catalogs.Len())),
		}
		_ = r.Scan.Catalogs.Access(func(s []*codeparse.Catalog) error {
			for _, c := range s {
				fieldName := gengo.FileNameWithLocale(c.ARB.Locale, "catalog", ".arb")
				completeness := completeness(c) * 100
				fields = append(fields, slog.Group(fieldName,
					slog.String("completeness", fmt.Sprintf("%.2f%%", completeness))))
			}
			return nil
		})
		// Log message of the report at the end of toki generate and toki lint.
		log.Info(tr.String("finished"), fields...)
	}
}
