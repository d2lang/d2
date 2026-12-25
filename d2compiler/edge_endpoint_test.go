package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
)

func TestEdgeEndpoints(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("orders.d2", strings.NewReader(`
Hold -> (Packed -> Shipped)[0] -> Tracking
(Packed -> Shipped)[0] -> (Authorized -> Paid)[0]: triggers
Packed -> Shipped: dispatch
Authorized -> Paid: capture
((Paid <- Authorized)[0] <- (SHIPPED <- packed)[0])[0].style.stroke: blue
(Hold -> (Packed -> Shipped)[0])[0].target-arrowhead.shape: circle
`), nil)
	require.NoError(t, err)
	require.Len(t, g.Objects, 6)
	require.Len(t, g.Edges, 5)
	hold, tracking, trigger, dispatch, capture := g.Edges[0], g.Edges[1], g.Edges[2], g.Edges[3], g.Edges[4]
	require.Same(t, dispatch, hold.DstEdge)
	require.Equal(t, "Hold", hold.Src.AbsID())
	require.Equal(t, "circle", hold.DstArrowhead.Shape.Value)
	require.Same(t, dispatch, tracking.SrcEdge)
	require.Equal(t, "Tracking", tracking.Dst.AbsID())
	require.Same(t, dispatch, trigger.SrcEdge)
	require.Same(t, capture, trigger.DstEdge)
	require.Equal(t, "triggers", trigger.Label.Value)
	require.Equal(t, "blue", trigger.Style.Stroke.Value)
	require.Equal(t, "dispatch", dispatch.Label.Value)
	require.Equal(t, "capture", capture.Label.Value)
	require.Nil(t, dispatch.Style.Stroke)
	require.Nil(t, capture.Style.Stroke)
}

func TestEdgeEndpointPortsAndParallelSelectors(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("stream.d2", strings.NewReader(`
build.out.shape: port
deploy.in.shape: port
build.out -> deploy.in: one
build.out -> deploy.in: two
((deploy.in <- build.out)[1] -> log)[*].style.stroke: red
(build.out -> deploy.in)[0] -> log
(deploy.in <- build.out)[1] -> log
(build.out -> deploy.in)[1] -> log
((build.out -> deploy.in)[1] -> log)[1].style.stroke: blue
(** -> **)[*].style.stroke: green
`), nil)
	require.NoError(t, err)
	require.Len(t, g.Edges, 5)
	require.Same(t, g.Edges[0], g.Edges[2].SrcEdge)
	require.Same(t, g.Edges[1], g.Edges[3].SrcEdge)
	require.Same(t, g.Edges[1], g.Edges[4].SrcEdge)
	require.Equal(t, "green", g.Edges[0].Style.Stroke.Value)
	require.Nil(t, g.Edges[2].Style.Stroke)
	require.Equal(t, "red", g.Edges[3].Style.Stroke.Value)
	require.Equal(t, "blue", g.Edges[4].Style.Stroke.Value)
}

func TestEdgeEndpointScopes(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`
vars.net: @unit
east: ${net}
west: ${net}
east.("a.b" -> c)[0] -> (west."a.b" -> west.c)[0]: bridge
ops: { alarm -> _.west.("a.b" -> c)[0] }
scenarios.other: { (east.("a.b" -> c)[0] -> west.("a.b" -> c)[0])[0].style.stroke: blue }
`), &d2compiler.CompileOptions{FS: fstest.MapFS{
		"unit.d2": {Data: []byte(`"a.b" -> c; ("a.b" -> c)[0] -> log`)},
	}})
	require.NoError(t, err)
	require.Len(t, g.Scenarios, 1)
	for _, board := range []*d2graph.Graph{g, g.Scenarios[0]} {
		require.Len(t, board.Edges, 6)
		for _, e := range board.Edges {
			if !e.IsBranch() {
				continue
			}
			if e.Label.Value == "bridge" {
				require.Equal(t, `east."a.b"`, e.SrcEdge.Src.AbsID())
				require.Equal(t, `west."a.b"`, e.DstEdge.Src.AbsID())
				require.Same(t, board, e.SrcEdge.Src.Graph)
				require.Same(t, board, e.DstEdge.Src.Graph)
				if board == g {
					require.Nil(t, e.Style.Stroke)
				} else {
					require.Equal(t, "blue", e.Style.Stroke.Value)
				}
			} else if e.DstEdge != nil {
				require.Equal(t, "ops.alarm", e.Src.AbsID())
				require.Equal(t, "west.c", e.DstEdge.Dst.AbsID())
			} else {
				require.Same(t, e.SrcEdge.Dst.Parent, e.Dst.Parent)
			}
		}
	}
}

func TestEdgeEndpointSparseIndex(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("input.d2", strings.NewReader(`
a -> b: removed
a -> b: remaining
(a -> b)[0]: null
(a -> b)[1] -> c
scenarios.hide: { ((a -> b)[1] -> c)[0]: suspend }
`), nil)
	require.NoError(t, err)
	require.Len(t, g.Edges, 2)
	require.Same(t, g.Edges[0], g.Edges[1].SrcEdge)
	require.Equal(t, "remaining", g.Edges[1].SrcEdge.Label.Value)
	require.Equal(t, "((a -> b)[1] -> c)[0]", g.Edges[1].AbsID())
	selector, err := d2parser.ParseMapKey("((b <- a)[1] -> c)[0]")
	require.NoError(t, err)
	branch, ok := g.Root.HasEdge(selector)
	require.True(t, ok)
	require.Same(t, g.Edges[1], branch)
	require.Len(t, g.Scenarios, 1)
	require.Len(t, g.Scenarios[0].Edges, 1)
}

func TestEdgeEndpointAfterDeleteAndAppend(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("input.d2", strings.NewReader(`
a -> b: removed
a -> b: kept
(a -> b)[0]: null
a -> b: added
(a -> b)[1] -> c
(b <- a)[2] -> d
`), nil)
	require.NoError(t, err)
	require.Len(t, g.Edges, 4)
	require.Same(t, g.Edges[0], g.Edges[2].SrcEdge)
	require.Same(t, g.Edges[1], g.Edges[3].SrcEdge)
	require.Equal(t, "kept", g.Edges[2].SrcEdge.Label.Value)
	require.Equal(t, "added", g.Edges[3].SrcEdge.Label.Value)
	require.Equal(t, 1, g.Edges[0].Index)
	require.Equal(t, 2, g.Edges[1].Index)
}

func TestInvalidEdgeEndpoints(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ code, want string }{
		{"a -> b\nc -> (a -> b)[1]", "input.d2:2:6: connection endpoint (a -> b)[1] does not exist"},
		{"net.(a -> b)[0] -> net.(c -> d)[0]", "connection endpoint net.(a -> b)[0] does not exist"},
		{"a -> b; a -> b; (a -> b)[0]: null; a -> b; (a -> b)[0] -> c", "connection endpoint (a -> b)[0] does not exist"},
		{"a -> b; (a -> b)[0] -> c; (a -> b)[0]: suspend", "does not exist on this board"},
		{"a -> b; (a -> b)[0] -> (b <- a)[0]", "two different connections"},
		{"a -> b; * -> (a -> b)[0]", "require explicit paths"},
		{"a -> b; (* -> (a -> b)[0])[*].style.stroke: red", "require explicit paths"},
		{"a -> b; layers.x:{(a -> b)[0] -> c}", "does not exist on this board"},
		{"shape: sequence-diagram; a -> b; c -> (a -> b)[0]", "not supported in sequence diagrams"},
		{"seq: {shape: sequence_diagram; a -> b}; seq.(a -> b)[0] -> c", "not supported in sequence diagrams"},
		{"seq: {layout: sequence; a -> b}; seq.(a -> b)[0] -> c", "not supported in sequence diagrams"},
		{"seq: {layout: sequence; a -> b}; c -> (seq.a -> seq.b)[0]", "not supported in sequence diagrams"},
		{"x -> y; seq: {layout: sequence; f: {shape: edge-group; a -> b}}; (x -> y)[0] -> seq.f.(a -> b)[0]", "not supported in sequence diagrams"},
		{"seq: {layout: sequence; a -> b}; c -> (seq -> d)[0]", "does not exist on this board"},
		{"vars.d2-legend: {a -> b; c -> (a -> b)[0]}", "not supported in legends"},
	} {
		_, _, err := d2compiler.Compile("input.d2", strings.NewReader(tc.code), nil)
		require.ErrorContains(t, err, tc.want, tc.code)
	}
}

func TestEdgeEndpointFlattenedOrdinals(t *testing.T) {
	t.Parallel()
	for _, omit := range []string{"suspend", "null"} {
		source := `
vars.t: {
  a -> b: drop
  b <- a: first
  a -> b: second
  (a -> b)[0]: ` + omit + `
}
east: {...${t}}
west: {...${t}}
(east.a -> east.b)[1] -> west.(a -> b)[2]: bridge
`
		ast, err := d2parser.Parse("input.d2", strings.NewReader(source), nil)
		require.NoError(t, err)
		ir, _, err := d2ir.Compile(ast, nil)
		require.NoError(t, err)
		flat := d2format.Format(ir.AST())
		require.Equal(t, 1, *ir.Edges[0].ID.SrcEdge.Index)
		require.Equal(t, 2, *ir.Edges[0].ID.DstEdge.Index)
		for i, src := range []string{source, flat} {
			g, _, err := d2compiler.Compile("input.d2", strings.NewReader(src), nil)
			require.NoError(t, err, src)
			require.Len(t, g.Edges, 5)
			bridge := g.Edges[4]
			require.Equal(t, "first", bridge.SrcEdge.Label.Value)
			require.Equal(t, "second", bridge.DstEdge.Label.Value)
			require.Equal(t, 1-i, bridge.SrcEdge.Index)
			require.Equal(t, 2-i, bridge.DstEdge.Index)
			selector, err := d2parser.ParseMapKey(bridge.AbsID())
			require.NoError(t, err)
			match, ok := g.Root.HasEdge(selector)
			require.True(t, ok, bridge.AbsID())
			require.Same(t, bridge, match)
		}
	}
}

func TestSparseBranchSelectors(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("input.d2", strings.NewReader(`
a -> b
(a -> b)[0] -> x: old
(a -> b)[0] -> x: retained
((a -> b)[0] -> x)[0]: null
(a -> b)[0] -> x: added
((a -> b)[0] -> x)[2].style.stroke: blue
`), nil)
	require.NoError(t, err)
	require.Len(t, g.Edges, 3)
	require.Equal(t, "((a -> b)[0] -> x)[1]", g.Edges[1].AbsID())
	require.Equal(t, "((a -> b)[0] -> x)[2]", g.Edges[2].AbsID())
	require.Nil(t, g.Edges[1].Style.Stroke)
	require.Equal(t, "blue", g.Edges[2].Style.Stroke.Value)
}

func TestEdgeEndpointUnrelatedMemberIDs(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"sql_table", "class"} {
		t.Run(kind, func(t *testing.T) {
			body := "A: {shape: " + kind + "; x: int; y: int}\n" + `A.x -> b: first
A -> b: whole
b <- A.y: second
A.y -> c: unrelated
b -> A.x: reverse
t -> u
`
			compile := func(extra string) *d2graph.Graph {
				t.Helper()
				g, _, err := d2compiler.Compile("test.d2", strings.NewReader(body+extra), nil)
				require.NoError(t, err)
				return g
			}
			baseline := compile("")
			unrelated := compile("(t -> u)[0] -> v")
			for i, e := range baseline.Edges {
				require.Equal(t, e.AbsID(), unrelated.Edges[i].AbsID())
				require.Equal(t, e.Index, unrelated.Edges[i].Index)
				require.Nil(t, unrelated.Edges[i].MemberAddress)
			}

			// A member and a whole-table connection share one graph index
			// family. Once one is referenced, distinguish every sibling,
			// including siblings spelled with the reverse arrow.
			g := compile("(A.y -> b)[0] -> v")
			require.Same(t, g.Edges[2], g.Edges[6].SrcEdge)
			for i, id := range []string{"(A.x -> b)[0]", "(A -> b)[0]", "(b <- A.y)[0]", "(A -> c)[0]", "(b -> A)[0]"} {
				require.Equal(t, id, g.Edges[i].AbsID())
				require.Equal(t, baseline.Edges[i].Index, g.Edges[i].Index)
			}
			for _, board := range []*d2graph.Graph{baseline, unrelated, g} {
				for i, id := range []string{"(A.x -> b)[0]", "(A -> b)[0]", "(b <- A.y)[0]", "(A.y -> c)[0]", "(b -> A.x)[0]"} {
					require.Equal(t, id, board.Edges[i].SourceID())
					key, err := d2parser.ParseMapKey(id)
					require.NoError(t, err)
					got, ok := board.Root.HasEdge(key)
					require.True(t, ok)
					require.Same(t, board.Edges[i], got)
				}
			}
		})
	}
}
