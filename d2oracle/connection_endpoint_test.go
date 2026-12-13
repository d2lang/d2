package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2oracle"
)

func TestConnectionEndpointEdits(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader("a -> b\nx -> y\n"), nil)
	require.NoError(t, err)
	g, id, err := d2oracle.Create(g, nil, "(a -> b)[0] -> (x -> y)[0]")
	require.NoError(t, err)
	require.Equal(t, "((a -> b)[0] -> (x -> y)[0])[0]", id)
	require.Same(t, g.Edges[2], d2oracle.GetEdge(g, nil, id))
	value := "red"
	g, err = d2oracle.Set(g, nil, id+".style.stroke", nil, &value)
	require.NoError(t, err)
	require.Equal(t, value, g.Edges[2].Style.Stroke.Value)
	require.Nil(t, g.Edges[0].Style.Stroke)
	require.Nil(t, g.Edges[1].Style.Stroke)
	g, err = d2oracle.Delete(g, nil, id)
	require.NoError(t, err)
	require.Equal(t, "a -> b\nx -> y\n", d2format.Format(g.AST))
}

func TestRenameConnectionHostShape(t *testing.T) {
	for _, tc := range []struct{ src, from, want string }{
		{"a -> b; (a -> b)[0] -> x", "a", "(new -> b)[0] -> x"},
		{"a -> b; x -> (b <- a)[0]", "a", "x -> (b <- new)[0]"},
		{"rack: {a -> b; (a -> b)[0] -> x}", "rack.a", "(new -> b)[0] -> x"},
		{"rack.a -> rack.b; x -> rack.(a -> b)[0]", "rack", "x -> new.(a -> b)[0]"},
		{"rack.a -> rack.b; x -> (rack.a -> rack.b)[0]", "rack.a", "x -> (rack.new -> rack.b)[0]"},
		{"a -> b; x -> y; (a -> b)[0] -> (x -> y)[0]", "y", "(a -> b)[0] -> (x -> new)[0]"},
		{"a -> b; (a -> b)[0] -> x; ((a -> b)[0] -> x)[0].style.stroke: red", "b", "((a -> new)[0] -> x)[0].style.stroke: red"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src), nil)
			require.NoError(t, err)
			id := g.Edges[len(g.Edges)-1].AbsID()
			deltas, err := d2oracle.RenameIDDeltas(g, nil, tc.from, "new")
			require.NoError(t, err)
			g, _, err = d2oracle.Rename(g, nil, tc.from, "new")
			require.NoError(t, err)
			require.Contains(t, d2format.Format(g.AST), tc.want)
			require.Equal(t, g.Edges[len(g.Edges)-1].AbsID(), deltas[id])
		})
	}
}

func TestProtectConnectionEndpoint(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader("a -> b; a -> b; a -> b; x -> (a -> b)[1]"), nil)
	require.NoError(t, err)
	before := d2format.Format(g.AST)
	for _, id := range []string{"(a -> b)[0]", "(a -> b)[1]", "a", "b"} {
		_, err := d2oracle.Delete(g, nil, id)
		require.ErrorContains(t, err, "reference")
		require.Equal(t, before, d2format.Format(g.AST))
	}
	dst := "x"
	_, err = d2oracle.ReconnectEdge(g, nil, "(a -> b)[1]", nil, &dst)
	require.ErrorContains(t, err, "reference")
	require.Equal(t, before, d2format.Format(g.AST))
	g, err = d2oracle.Delete(g, nil, "(a -> b)[2]")
	require.NoError(t, err)
	require.Same(t, g.Edges[1], g.Edges[2].DstEdge)
}

func TestMissingConnectionEndpointRollsBack(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader("a -> b"), nil)
	require.NoError(t, err)
	before := d2format.Format(g.AST)
	_, _, err = d2oracle.Create(g, nil, "(a -> b)[1] -> x")
	require.ErrorContains(t, err, "does not exist")
	require.Equal(t, before, d2format.Format(g.AST))
}
