package log

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"

	"github.com/fatih/color"

	"github.com/romshark/toki/internal/termcolor"
)

type colorHandler struct {
	w     io.Writer
	mu    sync.Mutex
	level slog.Leveler

	levelErr, levelWarn, levelInfo, levelDebug      *color.Color
	faint, fieldName, fieldVal, fieldNum, fieldBool *color.Color
}

func newColorHandler(w io.Writer, lvl slog.Leveler, colored bool) *colorHandler {
	c := func(attrs ...color.Attribute) *color.Color {
		return termcolor.New(colored, attrs...)
	}
	return &colorHandler{
		w:          w,
		level:      lvl,
		levelErr:   c(color.BgRed, color.FgHiRed, color.Bold),
		levelWarn:  c(color.FgYellow),
		levelInfo:  c(color.FgGreen),
		levelDebug: c(color.FgCyan),
		faint:      c(color.Faint),
		fieldName:  c(color.FgHiWhite),
		fieldVal:   c(color.FgHiBlue),
		fieldNum:   c(color.FgHiMagenta),
		fieldBool:  c(color.FgHiGreen),
	}
}

func (h *colorHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

func (h *colorHandler) Handle(_ context.Context, r slog.Record) error {
	levelColor := h.faint
	switch {
	case r.Level >= slog.LevelError:
		levelColor = h.levelErr
	case r.Level >= slog.LevelWarn:
		levelColor = h.levelWarn
	case r.Level >= slog.LevelInfo:
		levelColor = h.levelInfo
	case r.Level >= slog.LevelDebug:
		levelColor = h.levelDebug
	}

	var b strings.Builder
	_, _ = levelColor.Fprintf(&b, "[%s]", strings.ToUpper(r.Level.String()))
	b.WriteString(" ")
	b.WriteString(r.Message)

	attrs := map[string]string{}
	r.Attrs(func(a slog.Attr) bool {
		key, val := a.Key, h.formatAttrValue(a.Value)
		attrs[key] = val
		return true
	})

	// Sort keys for output consistency.
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if len(keys) > 0 {
		b.WriteString("\n")
	}
	for i, k := range keys {
		_, _ = h.fieldName.Fprint(&b, k)
		_, _ = h.faint.Fprint(&b, ": ")
		_, _ = h.fieldName.Fprint(&b, attrs[k])
		if i+1 < len(keys) {
			b.WriteString("\n")
		}
	}

	// Print.
	h.mu.Lock()
	defer h.mu.Unlock()

	_, _ = fmt.Fprintln(h.w, b.String())
	return nil
}

func (h *colorHandler) WithAttrs(attrs []slog.Attr) slog.Handler { return h }
func (h *colorHandler) WithGroup(name string) slog.Handler       { return h }

func (h *colorHandler) formatAttrValue(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		return h.fieldVal.Sprintf("%q", v.String())
	case slog.KindInt64:
		return h.fieldNum.Sprintf("%d", v.Int64())
	case slog.KindFloat64:
		return h.fieldNum.Sprintf("%f", v.Float64())
	case slog.KindBool:
		return h.fieldBool.Sprintf("%t", v.Bool())
	default:
		return fmt.Sprintf("%v", v.Any())
	}
}
