package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
)

func connectionIDs(g *d2graph.Graph) []string {
	var ids []string
	for _, e := range g.Edges {
		ids = append(ids, e.AbsID())
	}
	return ids
}

func TestConnectionArrays(t *testing.T) {
	for _, tc := range []struct {
		src string
		ids []string
	}{
		{`Origin -> ["0,1", "1,0"]`, []string{"(Origin -> 0,1)[0]", "(Origin -> 1,0)[0]"}},
		{`0,1 -> 1,0: A, B`, []string{"(0,1 -> 1,0)[0]"}},
		{"Fruit -> [Apple, Pear]", []string{"(Fruit -> Apple)[0]", "(Fruit -> Pear)[0]"}},
		{"Object -> Fruit -> [Apple, Pear]", []string{"(Object -> Fruit)[0]", "(Fruit -> Apple)[0]", "(Fruit -> Pear)[0]"}},
		{"[Local, Cloud] -> Processor -> [CPU, GPU] -> [0, 1, 2]", []string{
			"(Local -> Processor)[0]", "(Cloud -> Processor)[0]",
			"(Processor -> CPU)[0]", "(Processor -> GPU)[0]",
			"(CPU -> 0)[0]", "(CPU -> 1)[0]", "(CPU -> 2)[0]",
			"(GPU -> 0)[0]", "(GPU -> 1)[0]", "(GPU -> 2)[0]",
		}},
		{"[a, b] <- [c, d]", []string{"(a <- c)[0]", "(a <- d)[0]", "(b <- c)[0]", "(b <- d)[0]"}},
		{"[x, x] -- x", []string{"(x -- x)[0]", "(x -- x)[1]"}},
		{"net.(a <-> [b, c])", []string{"net.(a <-> b)[0]", "net.(a <-> c)[0]"}},
		{"[api.a, api.b] -> [d, api.c]", []string{"(api.a -> d)[0]", "api.(a -> c)[0]", "(api.b -> d)[0]", "api.(b -> c)[0]"}},
		{`a -> ["x;y", 'x.y', x.y]`, []string{`(a -> "x;y")[0]`, `(a -> "x.y")[0]`, "(a -> x.y)[0]"}},
		{"src.a\n[src.*, c] -> z\nsrc.b", []string{"(src.a -> z)[0]", "(src.b -> z)[0]", "(c -> z)[0]"}},
		{"a -> b\nc -> [(a -> b)[0], d]", []string{"(a -> b)[0]", "(c -> (a -> b)[0])[0]", "(c -> d)[0]"}},
	} {
		t.Run(tc.src, func(t *testing.T) {
			g, _, err := d2compiler.Compile("array.d2", strings.NewReader(tc.src), nil)
			require.NoError(t, err)
			require.Equal(t, tc.ids, connectionIDs(g))
			require.Equal(t, tc.src+"\n", d2format.Format(g.AST))
		})
	}
}

func TestArrayConnectionProperties(t *testing.T) {
	const src = `classes.highlight.style.stroke: red
[A, B] -> [C, D]: sends {
  class: highlight
  target-arrowhead.shape: diamond
}
(A -> [C, D])[0].style.stroke: blue
(C <- A)[0]: custom
(B -> D)[0]: null`
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	// The first written occurrence orders shapes. Expanding pairs must
	// not move the first destination ahead of the second source.
	require.Len(t, g.Objects, 4)
	for i, id := range []string{"A", "B", "C", "D"} {
		require.Equal(t, id, g.Objects[i].AbsID())
	}
	require.Equal(t, []string{"(A -> C)[0]", "(A -> D)[0]", "(B -> C)[0]"}, connectionIDs(g))
	for i, e := range g.Edges {
		require.Equal(t, "diamond", e.DstArrowhead.Shape.Value)
		require.Equal(t, []string{"custom", "sends", "sends"}[i], e.Label.Value)
		require.Equal(t, []string{"blue", "blue", "red"}[i], e.Style.Stroke.Value)
	}
}

func TestArrayConnectionDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, message string }{
		{"([a, b] -> [x, y])[0].style.stroke: red", "indexed edge does not exist"},
		{"a -> [b, c]: [x, y]", "edges cannot be assigned arrays"},
		{"a -> [b, c]: ${missing}", "could not resolve variable"},
	} {
		_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src+"\n"+tc.src), nil)
		require.Error(t, err)
		// Keep the diagnostic on each line without repeating it per pair.
		require.Equal(t, 2, strings.Count(err.Error(), tc.message), err.Error())
	}
}

func TestArrayConnectionImport(t *testing.T) {
	fs := fstest.MapFS{"part.d2": {Data: []byte("a -> [b, c] -> d")}}
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader("east: @part\nwest: @part"), &d2compiler.CompileOptions{FS: fs})
	require.NoError(t, err)
	require.Len(t, g.Edges, 8)
	for _, e := range g.Edges {
		require.Same(t, e.Src.Parent, e.Dst.Parent)
	}
}

func TestArrayConnectionLimits(t *testing.T) {
	const src = "start -> end\n[a, b] -> [c, d]"
	compile := func(src string, pairs, work int64) error {
		_, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), &d2compiler.CompileOptions{
			MaxEdgeExpansion: pairs, MaxEdgeExpansionWork: work,
		})
		return err
	}
	require.NoError(t, compile(src, 4, 4))
	require.NoError(t, compile("a -> b -> [c, d]", 2, 2))
	require.ErrorContains(t, compile(src, 3, 4), "test.d2:2:1: connection array expansion exceeds limit of 3")
	require.ErrorContains(t, compile(src, 4, 3), "work limit of 3")
	require.ErrorContains(t, compile("a -> [b, b]\na -> [d, e]", 3, 0), "limit of 3")
	_, _, err := d2compiler.Compile("test.d2", strings.NewReader("a -> [b, c]: "+strings.Repeat("x", 100)), &d2compiler.CompileOptions{MaxVariableExpansion: 100})
	require.ErrorContains(t, err, "connection array expansion exceeds the shared copy limit")
	// A small limit must stop iteration without allocating the full product.
	list := "[" + strings.Repeat("x,", 10000) + "]"
	require.ErrorContains(t, compile(list+" -> "+list, 1, 0), "limit of 1")
}

func TestArrayConnectionMessageOrder(t *testing.T) {
	const src = `shape: sequence-diagram
vars: {verb: notify}
Client -> [API, Cache] -> Store: ${verb}
(Client -> Cache)[0].style.stroke: blue`
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"(Client -> API)[0]", "(Client -> Cache)[0]", "(API -> Store)[0]", "(Cache -> Store)[0]"}, connectionIDs(g))
	for _, edge := range g.Edges {
		require.Equal(t, "notify", edge.Label.Value)
	}
	require.Nil(t, g.Edges[0].Style.Stroke)
	require.Equal(t, "blue", g.Edges[1].Style.Stroke.Value)
}

func TestCommaInClassName(t *testing.T) {
	const src = `classes: {
  red.style.stroke: red
  wide.style.stroke-width: 6
  "red, wide".style.stroke: blue
}
a.class: [red, wide]
b.class: ["red, wide"]
a -> b: {class: [red, wide]}
b -> a: {class: ["red, wide"]}`
	g, _, err := d2compiler.Compile("classes.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	require.Equal(t, "red", g.Objects[0].Style.Stroke.Value)
	require.Equal(t, "6", g.Objects[0].Style.StrokeWidth.Value)
	require.Equal(t, "blue", g.Objects[1].Style.Stroke.Value)
	require.Equal(t, "red", g.Edges[0].Style.Stroke.Value)
	require.Equal(t, "6", g.Edges[0].Style.StrokeWidth.Value)
	require.Equal(t, "blue", g.Edges[1].Style.Stroke.Value)
}
