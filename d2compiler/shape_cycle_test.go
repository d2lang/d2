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
shape: cycle {center: "hub.v1"; start: right}
"hub.v1": Controller
center
start
cache: {shape: cycle; shape.start: left; a -> b}
other: {shape: cycle {start: bottom}; shape: rectangle}
scenarios: {
  peers: {shape.center: null; shape.start: top; cache.shape.start: null}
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

func TestCycleChildOrder(t *testing.T) {
	for _, tc := range []struct{ name, src, order string }{
		{"explicit", "client -> net.C; net.B -> client; net: {shape: cycle; A; B; C; D; A -> B -> C -> D -> A}", "ABCD"},
		{"local chain", "client -> net.C; net: {shape: cycle; A -> B -> C -> D -> A}", "ABCD"},
		{"declarations first", "client -> net.C; net: {shape: cycle; A -> B -> C -> D -> A; D; B; *.shape: circle}", "DBAC"},
		{"external only", "client -> net.E; net: {shape: cycle; A; B; C; D}", "ABCDE"},
		{"spread", "client -> net.C; net: {shape: cycle; A; ...@members; D}", "ABCD"},
		{"implicit hub", "net: {shape: cycle {center: H}; A; B; C; H -> *}", "ABCH"},
		{"class", "classes.ring: {shape: cycle {center: C; start: bottom}}; net: {class: ring; A; B; C; shape.center: null; shape.start: null}", "ABC"},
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
		{"shape: cycle {center: C}; A -> B", "must name a direct child"},
		{"shape: cycle {center: C}; A.C", "must name a direct child"},
		{"net: {shape: cycle {center: p}; p.shape: port; A}", "other than a port"},
		{"shape: cycle {center: [A; B]}; A; B", "must name a direct child"},
		{"shape: cycle {center: {A}}; A", "must name a direct child"},
		{`shape: cycle {center: ""}; A`, "must name a direct child"},
		{"shape: cycle {start: east}; A", "cycle shape.start"},
		{"shape: cycle {radius: 40}; A", "unknown cycle shape option"},
		{"shape: cycle {A -> B}", "cannot contain connections"},
		{"shape: cycle; grid-columns: 2; A; B", "cannot also be a grid"},
		{"shape: cycle; grid-map: | A B |", "cannot also be a grid"},
		{"shape: cycle; A: {top: 10; left: 5}", "position keywords"},
		{"shape: cycle; A.near: top-left", "near cannot be used"},
	} {
		_, _, err := d2compiler.Compile("", strings.NewReader(tc.src), nil)
		require.ErrorContains(t, err, tc.want, tc.src)
	}
}
