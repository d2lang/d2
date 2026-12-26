//go:build tinygo

package log

import (
	"context"
	"log/slog"
)

// Debug does nothing here. D2.js uses the default logger, which leaves debug
// messages out, and an empty function lets the compiler drop the attributes
// that every call gathers.
func Debug(context.Context, string, ...slog.Attr) {}
