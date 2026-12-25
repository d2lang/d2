package log

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
)

// WebAssembly builds have an empty Debug. That makes no difference only while
// the default logger leaves such messages out.
func TestDefaultLeavesOutDebug(t *testing.T) {
	t.Parallel()

	assert.True(t, _default.Enabled(t.Context(), slog.LevelInfo))
	assert.False(t, _default.Enabled(t.Context(), slog.LevelDebug))
}
