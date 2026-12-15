package d2compiler_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestCycleOptions(t *testing.T) {
	g, _, err := d2compiler.Compile("", strings.NewReader(`
layout: cycle {center: "hub.v1"; start: right}
"hub.v1": Controller
center
start
cache: {layout: cycle; layout.start: left; a -> b}
other: {layout: cycle {start: bottom}; layout: auto}
scenarios: {
  peers: {layout.center: null; layout.start: top; cache.layout.start: null}
}
`), nil)
	require.NoError(t, err)
	require.True(t, g.HasCycles())
	require.Equal(t, &d2graph.CycleOptions{Center: "hub.v1", Start: "right"}, g.Root.Cycle)
	require.Equal(t, "left", g.Root.Children["cache"].Cycle.Start)
	require.Nil(t, g.Root.Children["other"].Cycle)
	require.Contains(t, g.Root.Children, "center")
	require.Contains(t, g.Root.Children, "start")
	require.Equal(t, &d2graph.CycleOptions{Start: "top"}, g.Scenarios[0].Root.Cycle)
	require.Empty(t, g.Scenarios[0].Root.Children["cache"].Cycle.Start)

	raw, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var roundTrip d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(raw, &roundTrip))
	require.Equal(t, g.Root.Cycle, roundTrip.Root.Cycle)
	require.Equal(t, g.Root.Children["cache"].Cycle, roundTrip.Root.Children["cache"].Cycle)
}

func TestCycleLayoutScope(t *testing.T) {
	g, _, err := d2compiler.Compile("", strings.NewReader(`
classes.ring: {layout: cycle {center: H; start: right}}
a: {class: ring; shape: package; A; B; H; layout.start: left}
b: {class: ring; layout: grid {columns: 2}; A; B}
c: {shape: cycle {center: X}; X -> Y}
d: {layout: grid {columns: 2}; layout: cycle; A -> B}
scenarios: {
  peers: {a.layout.center: null; a.layout.start: null}
  auto: {a.layout: auto}
  grid: {a.layout: grid {rows: 2}}
}
`), nil)
	require.NoError(t, err)
	a := g.Root.Children["a"]
	require.Equal(t, "package", a.Shape.Value)
	require.Equal(t, "cycle", a.Layout.Value)
	require.Equal(t, &d2graph.CycleOptions{Center: "H", Start: "left"}, a.Cycle)
	require.True(t, g.Root.Children["b"].IsGridDiagram())
	require.Nil(t, g.Root.Children["b"].Cycle)
	require.True(t, g.Root.Children["c"].IsCycle())
	require.Equal(t, "X", g.Root.Children["c"].Cycle.Center)
	require.True(t, g.Root.Children["d"].IsCycle())
	require.False(t, g.Root.Children["d"].IsGridDiagram())
	require.Equal(t, &d2graph.CycleOptions{}, g.Scenarios[0].Root.Children["a"].Cycle)
	for _, sc := range g.Scenarios[1:] {
		require.False(t, sc.Root.Children["a"].IsCycle())
		require.Nil(t, sc.Root.Children["a"].Cycle)
	}
}

func TestCycleChildOrder(t *testing.T) {
	for _, tc := range []struct{ name, src, order string }{
		{"explicit", "client -> net.C; net.B -> client; net: {layout: cycle; A; B; C; D; A -> B -> C -> D -> A}", "ABCD"},
		{"local chain", "client -> net.C; net: {layout: cycle; A -> B -> C -> D -> A}", "ABCD"},
		{"declarations first", "client -> net.C; net: {layout: cycle; A -> B -> C -> D -> A; D; B; *.shape: circle}", "DBAC"},
		{"external only", "client -> net.E; net: {layout: cycle; A; B; C; D}", "ABCDE"},
		{"spread", "client -> net.C; net: {layout: cycle; A; ...@members; D}", "ABCD"},
		{"implicit hub", "net: {layout: cycle {center: H}; A; B; C; H -> *}", "ABCH"},
		{"class", "classes.ring: {layout: cycle {center: C; start: bottom}}; net: {class: ring; A; B; C; layout.center: null; layout.start: null}", "ABC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("index.d2", strings.NewReader(tc.src), &d2compiler.CompileOptions{FS: fstest.MapFS{"members.d2": {Data: []byte("B; C")}}})
			require.NoError(t, err)
			net := g.Root.Children["net"]
			var got string
			for _, o := range net.ChildrenArray {
				got += o.ID
			}
			require.Equal(t, tc.order, got)
			if tc.name == "class" {
				require.Equal(t, &d2graph.CycleOptions{}, net.Cycle)
			}
		})
	}
}

func TestCycleErrors(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"shape: cycle; layout: grid", "cannot be set alongside"},
		{"layout: cycle; shape: cycle", "cannot be set alongside"},
		{"board: {layout: sequence; A: {layout: cycle}; A -> B}", "inside a sequence diagram"},
		{"layout: cycle {center: C}; A -> B", "must name a direct child"},
		{"layout: cycle {center: C}; A.C", "must name a direct child"},
		{"net: {layout: cycle {center: p}; p.shape: port; A}", "other than a port"},
		{"layout: cycle {center: [A; B]}; A; B", "must name a direct child"},
		{"layout: cycle {center: {A}}; A", "must name a direct child"},
		{`layout: cycle {center: ""}; A`, "must name a direct child"},
		{"layout: cycle {start: east}; A", "layout.start"},
		{"layout: cycle {radius: 40}; A", "unknown cycle layout option"},
		{"layout: cycle {A -> B}", "cannot contain connections"},
		{"layout: cycle; grid-columns: 2; A; B", "conflicts with an existing grid"},
		{"layout: cycle; grid-map: | A B |", "conflicts with an existing grid"},
		{"layout: cycle; A: {top: 10; left: 5}", "position keywords"},
		{"layout: cycle; A.near: top-left", "near cannot be used"},
	} {
		_, _, err := d2compiler.Compile("", strings.NewReader(tc.src), nil)
		require.ErrorContains(t, err, tc.want, tc.src)
	}
}
