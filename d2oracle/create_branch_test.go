package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2oracle"
)

func TestDeleteSparseBranch(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(`a -> b
(a -> b)[0] -> x: drop
(a -> b)[0] -> x: remove
((a -> b)[0] -> x)[0]: null
(a -> b)[0] -> x: keep
((a -> b)[0] -> x)[2].style.stroke: red`), nil)
	require.NoError(t, err)
	const id = "((a -> b)[0] -> x)[1]"
	deltas, err := d2oracle.DeleteIDDeltas(g, nil, id)
	require.NoError(t, err)
	require.Empty(t, deltas)
	g, err = d2oracle.Delete(g, nil, id)
	require.NoError(t, err)
	require.Len(t, g.Edges, 2)
	require.Equal(t, "((a -> b)[0] -> x)[2]", g.Edges[1].AbsID())
	require.Equal(t, "red", g.Edges[1].Style.Stroke.Value)
}

func TestCreateBranchID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, key, want string
		board                   []string
	}{
		{
			name: "sparse",
			source: `a -> b
(a -> b)[0] -> x: drop
(a -> b)[0] -> x: keep
((a -> b)[0] -> x)[0]: null`,
			key:  "(a -> b)[0] -> x",
			want: "((a -> b)[0] -> x)[2]",
		},
		{
			name:   "shared scope",
			source: "net: {a -> b}",
			key:    "net.(a -> b)[0] -> net.x",
			want:   "net.((a -> b)[0] -> x)[0]",
		},
		{
			name:   "reversed host on layer",
			source: "layers: {foo: {a -> b; (a -> b)[0] -> x: keep}}",
			board:  []string{"foo"},
			key:    "x <- (b <- a)[0]",
			want:   "(x <- (a -> b)[0])[1]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.source), nil)
			require.NoError(t, err)
			g, id, err := d2oracle.Create(g, tc.board, tc.key)
			require.NoError(t, err)
			require.Equal(t, tc.want, id)
			created := d2oracle.GetEdge(g, tc.board, id)
			require.NotNil(t, created)
			require.True(t, created.IsBranch())
			require.Empty(t, created.Label.Value)
		})
	}
}
