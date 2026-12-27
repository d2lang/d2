package d2oracle_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2lsp"
	"github.com/d2lang/d2/d2oracle"
)

func TestEdgeSourceID(t *testing.T) {
	t.Parallel()
	const transfers = "a -> b: debit; a -> b: credit"
	const sparse = transfers + "; (a -> b)[0]: null; a -> b: bonus"
	for _, tc := range []struct {
		name, src, boardPrefix string
		path                   []string
		want                   []string
	}{
		{"null", sparse, "", nil, []string{"(a -> b)[1]", "(a -> b)[2]"}},
		{"array", "a -> [b; c; b]; (a -> b)[0]: null", "", nil, []string{"(a -> c)[0]", "(a -> b)[1]"}},
		{"array in frame", "layout: sequence; f: {shape: edge-group; a -> [b; c]}", "", nil, []string{"f.(a -> b)[0]", "f.(a -> c)[0]"}},
		{"suspend", strings.Replace(sparse, "null", "suspend", 1), "", nil, []string{"(a -> b)[1]", "(a -> b)[2]"}},
		{"host", sparse + "; (b <- a)[1] -> receipt", "", nil, []string{"(a -> b)[1]", "(a -> b)[2]", "((a -> b)[1] -> receipt)[0]"}},
		{"dotted scope", `"x.y": {a -> b; b <- a; (a -> b)[0]: suspend}`, "", nil, []string{`"x.y".(b <- a)[1]`}},
		{"quoted host", `"shape": {"link" -> "_"; ("link" -> "_")[0] -> c}`, "", nil, []string{`"shape".("link" -> "_")[0]`, `"shape".(("link" -> "_")[0] -> c)[0]`}},
		{"symmetric", "a <-> b; b <-> a; (a <-> b)[0]: null; a <-> b", "", nil, []string{"(b <-> a)[1]", "(a <-> b)[2]"}},
		{"chain", "a -> b; a -> b -> c; (a -> b)[0]: null", "", nil, []string{"(a -> b)[1]", "(b -> c)[0]"}},
		{"chain with glob", `(** -> **)[*].style: {stroke-width: 1}
rack: {a -> b -> c: {style: {opacity: 0.5}}}`, "", nil, []string{"rack.(a -> b)[0]", "rack.(b -> c)[0]"}},
		{"qualified chain", "start -> rack.a -> rack.b -> end", "", nil, []string{"(start -> rack.a)[0]", "rack.(a -> b)[0]", "(rack.b -> end)[0]"}},
		{"port", "a.out.shape: port; a.out -> b; a.out -> b; (a.out -> b)[0]: null", "", nil, []string{"(a.out -> b)[1]"}},
		{"members", `a: {shape: sql-table; x: int}; b: {shape: sql-table; y: int}
a.x -> b.y; a -> b; b.y <- a.x; (a.x -> b.y)[0]: null`, "", nil, []string{"(a -> b)[0]", "(b.y <- a.x)[1]"}},
		{"import", "...@base; (a -> b)[0]: null; a -> b: bonus", "", nil, []string{"(a -> b)[1]", "(a -> b)[2]"}},
		{"nested step", `layers: {"v.2": {` + transfers + `; steps: {pay: {(a -> b)[0]: suspend; a -> b: bonus}}}}`, `layers."v.2".steps.pay.`, []string{"v.2", "pay"}, []string{"(a -> b)[1]", "(a -> b)[2]"}},
		{"scenario", transfers + "; scenarios: {later: {(a -> b)[0]: null; a -> b: bonus}}", "scenarios.later.", []string{"later"}, []string{"(a -> b)[1]", "(a -> b)[2]"}},
		{"dotted board", transfers + "; steps.pay: {(a -> b)[0]: null}", "steps.pay.", []string{"pay"}, []string{"(a -> b)[1]"}},
		{"dotted path", `layers."v.2".steps.pay: {` + sparse + "}", `layers."v.2".steps.pay.`, []string{"v.2", "pay"}, []string{"(a -> b)[1]", "(a -> b)[2]"}},
		{"implicit board", "steps.pay.a -> steps.pay.b", "steps.pay.", []string{"pay"}, []string{"(a -> b)[0]"}},
		{"inherited chain", "x: {y: {a -> b -> c}}; steps: {show: {x: {y.a.style.fill: blue}}}", "steps.show.", []string{"show"}, []string{"x.y.(a -> b)[0]", "x.y.(b -> c)[0]"}},
		{"separate frames", "layout: sequence; a; b; a -> b; f: {shape: edge-group; a -> b}; h: {shape: edge-group; a -> b}", "", nil, []string{"(a -> b)[0]", "f.(a -> b)[0]", "h.(a -> b)[0]"}},
		{"spans inside a frame", "layout: sequence; a: {x; y}; f: {shape: edge-group; a.x -> a.y}", "", nil, []string{"f.a.(x -> y)[0]"}},
		{"quoted sequence", `"filled": {layout: sequence; a -> b}`, "", nil, []string{`"filled".(a -> b)[0]`}},
		{"frames", "layout: sequence; f: {shape: edge-group; " + sparse + "}; h: {shape: edge-group; a -> b}", "", nil, []string{"f.(a -> b)[1]", "f.(a -> b)[2]", "h.(a -> b)[0]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			compile := func(text string) *d2graph.Graph {
				t.Helper()
				fs := fstest.MapFS{"base.d2": {Data: []byte(transfers)}}
				g, _, err := d2compiler.Compile("main.d2", strings.NewReader(text), &d2compiler.CompileOptions{FS: fs})
				require.NoError(t, err)
				g.FS = fs
				return g
			}
			g := compile(tc.src)
			board := d2oracle.GetBoardGraph(g, tc.path)
			require.Equal(t, append([]string{}, tc.path...), board.BoardPath())
			require.Len(t, board.Edges, len(tc.want))
			data, err := d2graph.SerializeGraph(board)
			require.NoError(t, err)
			restored := d2graph.NewGraph()
			require.NoError(t, d2graph.DeserializeGraph(data, restored))
			for i, edge := range board.Edges {
				key := edge.SourceID()
				require.Equal(t, tc.want[i], key)
				require.Equal(t, key, restored.Edges[i].SourceID())
				require.Same(t, edge, d2oracle.GetEdge(g, board.BoardPath(), key))
				ranges, _, err := d2lsp.GetRefRanges("main.d2", map[string]string{"main.d2": tc.src, "base.d2": transfers}, tc.path, key)
				require.NoError(t, err)
				require.NotEmpty(t, ranges)

				// Check the compiler and the editor independently. Compiling
				// successfully is not enough if a different sibling changed.
				check := func(output *d2graph.Graph) {
					t.Helper()
					edges := d2oracle.GetBoardGraph(output, tc.path).Edges
					require.Len(t, edges, len(tc.want))
					for j, got := range edges {
						if i == j {
							require.NotNil(t, got.Style.Stroke, key)
							require.Equal(t, "red", got.Style.Stroke.Value)
						} else {
							require.Nil(t, got.Style.Stroke, key)
						}
					}
				}
				check(compile(tc.src + "\n" + tc.boardPrefix + key + ".style.stroke: red"))
				edited, err := d2oracle.Set(compile(tc.src), tc.path, key+".style.stroke", nil, new("red"))
				require.NoError(t, err)
				check(edited)
			}
		})
	}
}

func TestCreateEdgeSourceID(t *testing.T) {
	t.Parallel()
	const transfers = "a -> b: debit; a -> b: credit"
	for _, tc := range []struct{ src, key, want string }{
		{transfers + "; (a -> b)[0]: null", "a -> b", "(a -> b)[2]"},
		{transfers + "; (a -> b)[0]: suspend; (a -> b)[1] -> receipt", "a -> b", "(a -> b)[2]"},
		{transfers + "; (a -> b)[1]: suspend", "b <- a", "(b <- a)[2]"},
		{transfers + "; (a -> b)[1]: null", "a -> b", "(a -> b)[1]"},
		{"a -> b; (a -> b)[0]: null", "a -> b", "(a -> b)[0]"},
		{"rack: {" + transfers + "; (a -> b)[0]: null}", "rack.a -> rack.b", "rack.(a -> b)[2]"},
		{"a: {shape: class; id: int}; a.id -> b; a -> b", "a.id -> b", "(a.id -> b)[1]"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.src), nil)
			require.NoError(t, err)
			g, key, err := d2oracle.Create(g, nil, tc.key)
			require.NoError(t, err)
			require.Equal(t, tc.want, key)
			created := d2oracle.GetEdge(g, nil, key)
			require.NotNil(t, created)
			require.Empty(t, created.Label.Value)
			g, err = d2oracle.Set(g, nil, key, nil, new("bonus"))
			require.NoError(t, err)
			require.Equal(t, "bonus", d2oracle.GetEdge(g, nil, key).Label.Value)
		})
	}
}

func TestEdgeSourceIDAfterSparseDelete(t *testing.T) {
	const src = "a -> b; a -> b: remove; (a -> b)[0]: null; a -> b: keep; (a -> b)[2].style.stroke: red"
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	require.Nil(t, d2oracle.GetEdge(g, nil, "(a -> b)[0]"))
	const key = "(a -> b)[1]"
	deltas, err := d2oracle.DeleteIDDeltas(g, nil, key)
	require.NoError(t, err)
	require.Empty(t, deltas)
	g, err = d2oracle.Delete(g, nil, key)
	require.NoError(t, err)
	require.Len(t, g.Edges, 1)
	require.Equal(t, "(a -> b)[2]", g.Edges[0].SourceID())
	require.Equal(t, "red", g.Edges[0].Style.Stroke.Value)
}

func TestEdgeSourceIDVariable(t *testing.T) {
	// A spread can merge with a local declaration at index 0. Its
	// second edge materializes too late for an indexed source edit.
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(`vars: {pair: {a -> b; a -> b}}
x: {...${pair}; a -> b: local}`), nil)
	require.NoError(t, err)
	const local, template = "x.(a -> b)[0]", "x.(a -> b)[1]"
	require.Equal(t, local, d2oracle.GetEdge(g, nil, local).SourceID())
	require.Empty(t, d2oracle.GetEdge(g, nil, template).SourceID())
	_, err = d2oracle.Set(g, nil, template+".style.stroke", nil, new("red"))
	require.ErrorAs(t, err, &d2oracle.OutsideScopeError{})
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	out := d2graph.NewGraph()
	require.NoError(t, d2graph.DeserializeGraph(data, out))
	require.Empty(t, d2oracle.GetEdge(out, nil, template).SourceID())
}

func TestConnectionEditSourceIDs(t *testing.T) {
	t.Parallel()
	const parallel = "a -> b: first; b <- a: second"
	const sparse = parallel + "; (a -> b)[0]: null; a -> b: third; (a -> b)[2].style.stroke: red"
	for _, tc := range []struct {
		name, src, key, target string
		want                   map[string]string
	}{
		{"array siblings", "a -> [b; x]: move; a -> [b; c]: other; (a -> c)[0].style.stroke: red", "(a -> b)[0]", "c", map[string]string{
			"(a -> b)[0]": "(a -> c)[0]", "(a -> b)[1]": "(a -> b)[0]", "(a -> c)[0]": "(a -> c)[1]",
		}},
		{"array selector", "a -> b: move; a -> [c; d]: stay; (a -> [c; d])[0].style.stroke: red", "(a -> b)[0]", "c", map[string]string{
			"(a -> b)[0]": "(a -> c)[0]", "(a -> c)[0]": "(a -> c)[1]",
		}},
		{"array deletion", "a -> b: move; a -> [c; d]: hidden; (a -> [c; d])[0]: null; a -> c: keep; (a -> c)[0].style.stroke: red", "(a -> b)[0]", "c", map[string]string{
			"(a -> b)[0]": "(a -> c)[0]", "(a -> c)[0]": "(a -> c)[1]",
		}},
		{"same line", parallel + "; a -> c: other; (a -> c)[0].style.stroke: red; (a -> b)[1].style.stroke: blue", "(a -> b)[0]", "c", map[string]string{
			"(a -> b)[0]": "(a -> c)[0]", "(b <- a)[1]": "(b <- a)[0]", "(a -> c)[0]": "(a -> c)[1]",
		}},
		{"members", "a: {shape: sql-table; x: int; y: int}; a.x -> b: one; a -> b: whole; a.y -> b: two; a.x -> b: three", "(a.x -> b)[0]", "c", map[string]string{
			"(a.x -> b)[0]": "(a.x -> c)[0]", "(a.x -> b)[1]": "(a.x -> b)[0]",
		}},
		{"reverse setter", parallel + "; (a -> b)[1].style.stroke: red", "(b <- a)[1]", "c", map[string]string{
			"(b <- a)[1]": "(b <- c)[0]",
		}},
		{"sparse", sparse, "(b <- a)[1]", "c", map[string]string{
			"(b <- a)[1]": "(b <- c)[0]", "(a -> b)[2]": "(a -> b)[0]",
		}},
		{"sequence", "layout: sequence; " + sparse, "(b <- a)[1]", "c", map[string]string{
			"(b <- a)[1]": "(b <- c)[0]", "(a -> b)[2]": "(a -> b)[0]",
		}},
		{"quoted scope", `"shape": {c; a -> b: first; a -> b: second; (a -> b)[0]: null}; "shape".(a -> b)[1].style.stroke: blue`, `"shape".(a -> b)[1]`, `"shape".c`, map[string]string{
			`"shape".(a -> b)[1]`: `"shape".(a -> c)[0]`,
		}},
		{"deleted destination", "a -> b: move; a -> c: hidden; (a -> c)[0]: null; a -> c: keep; (a -> c)[0].style.stroke: red", "(a -> b)[0]", "c", map[string]string{
			"(a -> b)[0]": "(a -> c)[0]", "(a -> c)[0]": "(a -> c)[1]",
		}},
		{"shape array", "k: {a -> e: first}; [k; d]: {a -> e: second}; k.(a -> e)[1].style.stroke: red; x -> y: move", "(x -> y)[0]", "c", map[string]string{
			"(x -> y)[0]": "(x -> c)[0]",
		}},
		{"shape array in other order", "k: {a -> e: first}; [d; k]: {a -> e: second}; d.(a -> e)[0].style.stroke: red; x -> y: move", "(x -> y)[0]", "(x <-> y)[0]", map[string]string{
			"(x -> y)[0]": "(x <-> y)[0]",
		}},
		{"nested shape arrays", "k.i.a -> k.i.e: first; [k; d]: {[i; j]: {a -> e: second}}; k.i.(a -> e)[1].style.stroke: red; x -> y: move", "(x -> y)[0]", "c", map[string]string{
			"(x -> y)[0]": "(x -> c)[0]",
		}},
		{"shape twice in array", "[k; k]: {a -> e: both}; k.(a -> e)[0].style.stroke: red; x -> y: move", "(x -> y)[0]", "c", map[string]string{
			"(x -> y)[0]": "(x -> c)[0]",
		}},
		{"column to array", "t: {shape: sql-table; x: int}; b -> t.x: move; b -> [c; d]: other; (b -> c)[0].style.stroke: red", "(b -> t.x)[0]", "c", map[string]string{
			"(b -> t.x)[0]": "(b -> c)[0]", "(b -> c)[0]": "(b -> c)[1]",
		}},
		{"host to array", "a -> b: host; x -> (a -> b)[0]: move; x -> [c; d]: other; (x -> c)[0].style.stroke: red", "(x -> (a -> b)[0])[0]", "c", map[string]string{
			"(x -> (a -> b)[0])[0]": "(x -> c)[0]", "(x -> c)[0]": "(x -> c)[1]",
		}},
		{"array to host in container", "net: {a -> b: host}; [p; q] -> net.(a -> b)[0]: move; (q -> net.(a -> b)[0])[0].style.stroke: red", "(p -> net.(a -> b)[0])[0]", "c", map[string]string{
			"(p -> net.(a -> b)[0])[0]": "(p -> c)[0]",
		}},
		{"reversed host", "a -> b: host; (b <- a)[0] -> x: move; (b <- a)[0] -> x: next; ((b <- a)[0] -> x)[1].style.stroke: red", "((a -> b)[0] -> x)[0]", "c", map[string]string{
			"((a -> b)[0] -> x)[0]": "((a -> b)[0] -> c)[0]", "((a -> b)[0] -> x)[1]": "((a -> b)[0] -> x)[0]",
		}},
		{"reversed hosts", "a -> b: host; x -> y: other; (y <- x)[0] -> (b <- a)[0]: move", "((x -> y)[0] -> (a -> b)[0])[0]", "(x <-> y)[0]", map[string]string{
			"((x -> y)[0] -> (a -> b)[0])[0]": "((x -> y)[0] <-> (a -> b)[0])[0]",
		}},
		{"host in container", "net: {b <- a: host}; x -> net.(a -> b)[0]: move", "(x -> net.(b <- a)[0])[0]", "(x -- y)[0]", map[string]string{
			"(x -> net.(b <- a)[0])[0]": "(x -- net.(b <- a)[0])[0]",
		}},
		{"needlessly quoted scope", `"My Net": {a -> b: move}`, "My Net.(a -> b)[0]", "(x <-> y)[0]", map[string]string{
			"My Net.(a -> b)[0]": "My Net.(a <-> b)[0]",
		}},
		{"arrow", parallel + "; (a -> b)[1].style.stroke: red; a <-> b: other", "(b <- a)[1]", "(b <-> a)[1]", map[string]string{
			"(b <- a)[1]": "(b <-> a)[0]", "(a <-> b)[0]": "(a <-> b)[1]",
		}},
		{"arrow in frame", "layout: sequence; shop: {shape: actor-group; a; b}; f: {shape: edge-group; shop.a -> shop.b: first; shop.a -> shop.b: second}", "f.shop.(a -> b)[0]", "(x <- y)[0]", map[string]string{
			"f.shop.(a -> b)[0]": "f.shop.(a <- b)[0]", "f.shop.(a -> b)[1]": "f.shop.(a -> b)[0]",
		}},
		{"arrow between spans in block", "layout: sequence; a.s; a.t; f: {shape: edge-group; a.s -> a.t: first; a.s -> a.t: second}", "f.a.(s -> t)[0]", "(x <- y)[0]", map[string]string{
			"f.a.(s -> t)[0]": "f.a.(s <- t)[0]", "f.a.(s -> t)[1]": "f.a.(s -> t)[0]",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader("c; "+tc.src), nil)
			require.NoError(t, err)
			before := d2format.Format(g.AST)
			var deltas map[string]string
			arrows := strings.HasPrefix(tc.target, "(")
			if arrows {
				deltas, err = d2oracle.RenameIDDeltas(g, nil, tc.key, tc.target)
			} else {
				deltas, err = d2oracle.ReconnectEdgeIDDeltas(g, nil, tc.key, nil, &tc.target)
			}
			require.NoError(t, err)
			require.Equal(t, before, d2format.Format(g.AST))
			require.Equal(t, tc.want, deltas)

			var out *d2graph.Graph
			if arrows {
				var renamed string
				out, renamed, err = d2oracle.Rename(g, nil, tc.key, tc.target)
				require.NoError(t, err)
				require.Equal(t, deltas[tc.key], renamed)
			} else {
				out, err = d2oracle.ReconnectEdge(g, nil, tc.key, nil, &tc.target)
			}
			require.NoError(t, err)
			require.Len(t, out.Edges, len(g.Edges))
			for _, e := range g.Edges {
				id := e.SourceID()
				if after, changed := deltas[id]; changed {
					id = after
				}
				got := d2oracle.GetEdge(out, nil, id)
				require.NotNil(t, got, id)
				require.Equal(t, id, got.SourceID())
				require.Equal(t, e.Label.Value, got.Label.Value, id)
				if e.Style.Stroke == nil {
					require.Nil(t, got.Style.Stroke, id)
				} else {
					require.NotNil(t, got.Style.Stroke, id)
					require.Equal(t, e.Style.Stroke.Value, got.Style.Stroke.Value, id)
				}
			}
		})
	}
}

func TestConnectionEditHiddenTail(t *testing.T) {
	t.Parallel()
	const key = "(a -> b)[0]"
	for _, end := range []string{"null", "suspend"} {
		t.Run(end, func(t *testing.T) {
			compile := func() *d2graph.Graph {
				g, _, err := d2compiler.Compile("main.d2", strings.NewReader("c; a -> b: live; a -> b: hidden; (a -> b)[1]: "+end), nil)
				require.NoError(t, err)
				return g
			}
			g, err := d2oracle.Delete(compile(), nil, key)
			require.NoError(t, err)
			require.Empty(t, g.Edges)
			g, err = d2oracle.ReconnectEdge(compile(), nil, key, nil, new("c"))
			require.NoError(t, err)
			require.Len(t, g.Edges, 1)
			require.Equal(t, "live", g.Edges[0].Label.Value)
			require.Equal(t, "(a -> c)[0]", g.Edges[0].SourceID())
		})
	}
}

func TestImplicitConnectionBoard(t *testing.T) {
	t.Parallel()
	const src = "steps.pay.a -> steps.pay.b: debit"
	path := []string{"pay"}
	compile := func(text string) *d2graph.Graph {
		fs := fstest.MapFS{"shared.d2": {Data: []byte(src)}}
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(text), &d2compiler.CompileOptions{FS: fs})
		require.NoError(t, err)
		g.FS = fs
		return g
	}
	g, key, err := d2oracle.Create(compile(src), path, "a -> b")
	require.NoError(t, err)
	require.Equal(t, "(a -> b)[1]", key)
	require.Len(t, g.Steps[0].Edges, 2)
	require.Empty(t, g.Edges)
	const first = "(a -> b)[0]"
	g, err = d2oracle.Delete(compile(src), path, first)
	require.NoError(t, err)
	require.Empty(t, g.Steps[0].Edges)

	imported := compile("...@shared")
	require.NotNil(t, d2oracle.GetEdge(imported, path, first))
	before := d2format.Format(imported.AST)
	_, err = d2oracle.Set(imported, path, first, nil, new("credit"))
	require.ErrorContains(t, err, "cannot be modified through this file")
	require.Equal(t, before, d2format.Format(imported.AST))
}
