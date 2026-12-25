package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
)

func TestConnectionEndpointMemberAddress(t *testing.T) {
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(`A: {shape: sql_table; x: int}
A.x -> b: first
A -> b: second
(A.x -> b)[0] -> c: one
(A -> b)[0] -> c: two`), nil)
	require.NoError(t, err)
	for i, id := range []string{"(A.x -> b)[0]", "(A -> b)[0]", "((A.x -> b)[0] -> c)[0]", "((A -> b)[0] -> c)[0]"} {
		require.Equal(t, id, g.Edges[i].AbsID())
		require.Same(t, g.Edges[i], d2oracle.GetEdge(g, nil, id))
	}
	id := "((A.x -> b)[0] -> c)[0]"
	g, err = d2oracle.Set(g, nil, id+".style.stroke", nil, new("red"))
	require.NoError(t, err)
	require.Equal(t, "red", g.Edges[2].Style.Stroke.Value)
	require.Nil(t, g.Edges[3].Style.Stroke)
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	out := d2graph.NewGraph()
	require.NoError(t, d2graph.DeserializeGraph(data, out))
	require.Same(t, out.Edges[0], out.Edges[2].SrcEdge)
	require.Same(t, out.Edges[1], out.Edges[3].SrcEdge)
	require.Same(t, out.Edges[2], d2oracle.GetEdge(out, nil, id))
}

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
		{"net: {a -> b}; net.((a -> b)[0] -> x)", "net.a", "net.((new -> b)[0] -> x)"},
		{"net: {a -> b; (a -> b)[0] -> x}; net.((a -> b)[0] -> x)[0].style.stroke: red", "net.b", "net.((a -> new)[0] -> x)[0].style.stroke: red"},
		{"net.net: {a -> b}; net: {net.((a -> b)[0] -> x)}", "net.net", "new.((a -> b)[0] -> x)"},
		{"net.net: {a -> b}; net: {x -> _.net.net.(a -> b)[0]}", "net.net.a", "x -> _.net.net.(new -> b)[0]"},
	} {
		for _, name := range []string{"new", "api.v2"} {
			t.Run(tc.src+" "+name, func(t *testing.T) {
				g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src), nil)
				require.NoError(t, err)
				id := g.Edges[len(g.Edges)-1].SourceID()
				deltas, err := d2oracle.RenameIDDeltas(g, nil, tc.from, name)
				require.NoError(t, err)
				g, _, err = d2oracle.Rename(g, nil, tc.from, name)
				require.NoError(t, err)
				if name == "new" {
					require.Contains(t, d2format.Format(g.AST), tc.want)
				}
				require.Equal(t, g.Edges[len(g.Edges)-1].SourceID(), deltas[id])
			})
		}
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
