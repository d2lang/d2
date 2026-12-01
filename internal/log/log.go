// Package log is a context wrapper around slog.Logger
package log

import (
	"context"
	"log/slog"
	"os"

	"github.com/d2lang/d2/internal/testlog"
)

var (
	_default = slog.New(NewPrettyHandler(NewLevelHandler(slog.LevelInfo, slog.NewTextHandler(os.Stderr, nil)))).With(slog.String("logger", "default"))
	_discard = slog.New(slog.DiscardHandler)
)

func Init() {
	slog.SetDefault(_default)
}

type loggerKey struct{}

func from(ctx context.Context) *slog.Logger {
	if ctx != nil {
		if l, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok && l != nil {
			return l
		}
	}
	return _discard
}

func With(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, l)
}

func WithDefault(ctx context.Context) context.Context {
	return context.WithValue(ctx, loggerKey{}, _default)
}

func Leveled(ctx context.Context, level slog.Level) context.Context {
	logger := from(ctx)
	handler := logger.Handler()
	leveledHandler := NewLevelHandler(level, handler)
	prettyHandler := NewPrettyHandler(leveledHandler)
	return With(ctx, slog.New(prettyHandler))
}

// WithTB returns a context whose logger writes to tb.
//
// Deprecated: WithTB is a test-only convenience helper and will be removed
// after one compatibility release. Downstream tests should create an slog
// logger backed by their test logger and pass it to With.
func WithTB(ctx context.Context, tb interface {
	Helper()
	Log(args ...any)
}) context.Context {
	return With(ctx, testlog.New(tb))
}

func Debug(ctx context.Context, msg string, attrs ...slog.Attr) {
	from(ctx).LogAttrs(ctx, slog.LevelDebug, msg, attrs...)
}

func Info(ctx context.Context, msg string, attrs ...slog.Attr) {
	from(ctx).LogAttrs(ctx, slog.LevelInfo, msg, attrs...)
}

func Warn(ctx context.Context, msg string, attrs ...slog.Attr) {
	from(ctx).LogAttrs(ctx, slog.LevelWarn, msg, attrs...)
}

func Error(ctx context.Context, msg string, attrs ...slog.Attr) {
	from(ctx).LogAttrs(ctx, slog.LevelError, msg, attrs...)
}
