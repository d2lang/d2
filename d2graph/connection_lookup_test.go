package d2graph_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2parser"
)

func TestConnectionEndpointLookup(t *testing.T) {
	g := d2graph.NewGraph()
	ida := func(s string) []d2ast.String { return d2ast.MakeKeyPath(strings.Split(s, ".")).IDA() }
	_, err := g.Root.Connect(ida("rack.a"), ida("rack.b"), false, true, "")
	require.NoError(t, err)
	host, err := g.Root.Connect(ida("rack.a"), ida("rack.b"), false, true, "")
	require.NoError(t, err)
	branch, err := g.Root.ConnectEndpoints(nil, ida("rack.c"), host, nil, false, true, "")
	require.NoError(t, err)
	for _, tc := range []struct {
		src   string
		match bool
	}{
		{branch.AbsID(), true},
		{"(rack.(a -> b)[1] -> rack.c)[0]", true},
		{"(rack.c <- (rack.b <- rack.a)[1])[0]", true},
		{"rack.((a -> b)[1] -> c)[0]", true},
		{"rack.((a -> b)[0] -> c)[0]", false},
		{"rack.((a -> b)[2] -> c)[0]", false},
		{"rack.((a -> b)[1] -> c)[1]", false},
		{`rack.("(a -> b)[1]" -> c)[0]`, false},
	} {
		key, err := d2parser.ParseMapKey(tc.src)
		require.NoError(t, err)
		got, ok := g.Root.HasEdge(key)
		require.Equal(t, tc.match, ok, tc.src)
		if tc.match {
			require.Same(t, branch, got)
		}
	}
	k, err := d2parser.ParseMapKey("rack.(a -> b)[1] -> rack.c")
	require.NoError(t, err)
	require.Equal(t, []string{"rack", "(a -> b)[1]"}, d2graph.Key(k.Edges[0].Src))
}

func TestConstructionIndexTracksOnlyEquivalentEdges(t *testing.T) {
	g := d2graph.NewGraph()
	a, b := d2ast.MakeKeyPath([]string{"a"}).IDA(), d2ast.MakeKeyPath([]string{"b"}).IDA()
	connect := func(src, dst []d2ast.String, srcArrow, dstArrow bool, index int) {
		t.Helper()
		e, err := g.Root.Connect(src, dst, srcArrow, dstArrow, "")
		require.NoError(t, err)
		require.Equal(t, index, e.Index)
	}
	connect(a, b, false, true, 0)
	g.WithEdgeIndex(func() {
		connect(b, a, true, false, 1)
		connect(b, a, false, true, 0)
		connect(a, b, false, false, 0)
		connect(a, a, false, true, 0)
		connect(a, a, true, false, 1)
		connect(a, b, false, true, 2)
	})
	// Public callers can replace or edit the slice after compilation.
	g.Edges = g.Edges[:1]
	g.Edges[0].DstArrow = false
	connect(a, b, false, true, 0)
	connect(b, a, false, false, 1)
}
