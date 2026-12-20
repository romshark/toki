// Package log is a thin wrapper around Go's standard log/slog.
package log

import (
	"fmt"
	"go/token"
	"io"
	"log/slog"
	"os"
	"sync/atomic"

	"github.com/romshark/toki/internal/termcolor"
)

type Mode int8

const (
	ModeQuiet   Mode = 0
	ModeRegular Mode = 1
	ModeVerbose Mode = 2
)

func init() { SetMode(ModeRegular) }

var mode atomic.Int32

func SetMode(m Mode) { mode.Store(int32(m)) }

// SetWriter has the log write to stderr, as JSON with jsonMode,
// in color as [termcolor.Enabled] decides in the environment env.
func SetWriter(stderr io.Writer, env []string, jsonMode bool) {
	var l *slog.Logger
	if jsonMode {
		l = slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}))
	} else {
		l = slog.New(newColorHandler(stderr, slog.LevelInfo,
			termcolor.Enabled(env, stderr)))
	}
	logger.Store(l)
}

var logger atomic.Value

// Save returns a function that restores the writer and the mode of the log.
func Save() (restore func()) {
	l, m := getLogger(), mode.Load()
	return func() {
		logger.Store(l)
		mode.Store(m)
	}
}

func getLogger() *slog.Logger {
	l, ok := logger.Load().(*slog.Logger)
	if ok {
		return l
	}
	SetWriter(os.Stderr, os.Environ(), false)
	return logger.Load().(*slog.Logger)
}

func Verbose(msg string, attrs ...any) {
	if Mode(mode.Load()) >= ModeVerbose {
		getLogger().Info(msg, attrs...)
	}
}

func Info(msg string, attrs ...any) {
	if Mode(mode.Load()) >= ModeRegular {
		getLogger().Info(msg, attrs...)
	}
}

func Warn(msg string, attrs ...any) {
	if Mode(mode.Load()) >= ModeRegular {
		getLogger().Warn(msg, attrs...)
	}
}

func Error(msg string, err error, attrs ...any) {
	l := getLogger()
	if err == nil {
		l.Error(msg, attrs...)
		return
	}
	attrs = append([]any{slog.Any("error", err.Error())}, attrs...)
	l.Error(msg, attrs...)
}

func FmtPos(pos token.Position) string {
	return fmt.Sprintf("%s:%d:%d", pos.Filename, pos.Line, pos.Column)
}
