//go:build !d2nomcp

package d2cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/util-go/cmdlog"
	"github.com/d2lang/util-go/xmain"
	"github.com/d2lang/util-go/xos"

	"github.com/d2lang/d2/internal/log"
)

func newTestMCPWithEnv(t *testing.T, envVars []string) *mcp.ClientSession {
	t.Helper()
	env := xos.NewEnv(envVars)
	ms := &xmain.State{Name: "d2", Env: env, Opts: xmain.NewOpts(env, nil), Log: cmdlog.NewTB(env, t), Stderr: mcpWriteCloser{io.Discard}}
	ctx, cancel := context.WithCancel(log.WithDefault(context.Background()))
	t.Cleanup(cancel)
	server, cleanup, err := newMCPServer(ctx, ms, mcpConfig{timeout: 2 * time.Minute})
	require.NoError(t, err)
	t.Cleanup(cleanup)
	st, ct := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, st) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			require.NoError(t, err)
		}
	})
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, session.Close()) })
	return session
}

func mcpResultText(r *mcp.CallToolResult) string {
	b, _ := json.Marshal(r)
	return string(b)
}

func TestMCPExpansionLimitEnvironment(t *testing.T) {
	source := boardGlobSource(40, 100)

	def := newTestMCPWithEnv(t, nil)
	for _, tool := range []string{"check", "render"} {
		r := callMCP(t, def, tool, map[string]any{"source": source})
		require.True(t, r.IsError, "%s should fail at the default glob limit", tool)
		require.Contains(t, mcpResultText(r), "glob expansion exceeds limit of 65536 work units")
	}

	raised := newTestMCPWithEnv(t, []string{"D2_MAX_GLOB_EXPANSION=1048576"})
	r := callMCP(t, raised, "check", map[string]any{"source": source})
	require.False(t, r.IsError, "check with raised glob limit: %s", mcpResultText(r))
	// The root board has no shapes, so render reports that instead. It must
	// get past compilation without a glob expansion error.
	r = callMCP(t, raised, "render", map[string]any{"source": source})
	require.NotContains(t, mcpResultText(r), "expansion exceeds")

	fields := newTestMCPWithEnv(t, []string{"D2_MAX_GLOB_EXPANSION=16777216", "D2_MAX_GLOB_FIELDS=5"})
	r = callMCP(t, fields, "check", map[string]any{"source": source})
	require.True(t, r.IsError)
	require.Contains(t, mcpResultText(r), "glob expansion exceeds limit of 5 created fields")

	env := xos.NewEnv([]string{"D2_MAX_GLOB_EXPANSION=-1"})
	ms := &xmain.State{Name: "d2", Env: env, Opts: xmain.NewOpts(env, nil), Stderr: mcpWriteCloser{io.Discard}}
	_, _, err := newMCPServer(context.Background(), ms, mcpConfig{timeout: time.Minute})
	require.ErrorContains(t, err, "D2_MAX_GLOB_EXPANSION must be non-negative")
}
