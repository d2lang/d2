package d2lsp_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2lsp"
)

func TestConnectionEndpointRanges(t *testing.T) {
	fs := map[string]string{"index.d2": `rack.a -> rack.b
rack.a -> rack.b
monitor -> rack.(a -> b)[0]
monitor -> rack.(a -> b)[1]
(monitor -> rack.(a -> b)[1])[0].style.stroke: blue
`}
	ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, "(monitor -> (rack.b <- rack.a)[1])[0]")
	require.NoError(t, err)
	require.Len(t, ranges, 2)
	require.Equal(t, 3, ranges[0].Start.Line)
	require.Equal(t, 4, ranges[1].Start.Line)
}

func TestHostReferenceRanges(t *testing.T) {
	fs := map[string]string{"index.d2": `rack: @unit
other: {a -> b}
monitor -> rack.(b <- a)[1]
scenarios.test: {rack.(a -> b)[1] -> extra}`,
		"unit.d2": `a -> b
a -> b
ops: {x -> _.(a -> b)[1]}`}
	for _, tc := range []struct {
		key   string
		board []string
		want  int
	}{
		{"rack.a", nil, 4}, {"rack.b", nil, 4},
		{"rack.(a -> b)[0]", nil, 1}, {"rack.(a -> b)[1]", nil, 3},
		{"rack.(a -> b)[1]", []string{"test"}, 4},
		{"other.a", nil, 1}, {"rack", nil, 2},
		{"monitor.((a -> b)[0] -> x)[0]", nil, 0},
	} {
		got, _, err := d2lsp.GetRefRanges("index.d2", fs, tc.board, tc.key)
		require.NoError(t, err)
		require.Len(t, got, tc.want, "%s on %v", tc.key, tc.board)
	}
}
