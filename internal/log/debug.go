//go:build !tinygo

package log

import (
	"context"
	"log/slog"
)

func Debug(ctx context.Context, msg string, attrs ...slog.Attr) {
	from(ctx).LogAttrs(ctx, slog.LevelDebug, msg, attrs...)
}
