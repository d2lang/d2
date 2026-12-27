package d2compiler_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
)

func TestGridMapPlacement(t *testing.T) {
	g, _, err := d2compiler.Compile("grid.d2", strings.NewReader(`
classes: {service: {style.fill: blue}}
app.API: Gateway
app.layout: grid
app.layout.map: |
  api  API  "audit log"
  api  API  _
  db   db   _
|
app.api.class: service
app.db -> outside
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	app := g.Root.Children["app"]
	want := map[string]d2graph.GridArea{
		"api":       {Row: 0, Column: 0, Rows: 2, Columns: 2},
		"audit log": {Row: 0, Column: 2, Rows: 1, Columns: 1},
		"db":        {Row: 2, Column: 0, Rows: 1, Columns: 2},
	}
	if !maps.Equal(app.GridMap, want) || app.GridRows.Value != "3" || app.GridColumns.Value != "3" {
		t.Fatalf("unexpected map or dimensions: %+v", app.GridMap)
	}
	if len(app.ChildrenArray) != 3 || len(g.Edges) != 1 || g.Edges[0].Src != app.Children["db"] {
		t.Fatal("map should declare exactly three direct children, usable as edge endpoints")
	}
	api := app.Children["api"]
	if api.Label.Value != "Gateway" || api.Style.Fill == nil || api.Style.Fill.Value != "blue" {
		t.Fatal("map should merge with existing labels and classes")
	}

	serialized, err := d2graph.SerializeGraph(g)
	if err != nil {
		t.Fatal(err)
	}
	var decoded d2graph.Graph
	if err := d2graph.DeserializeGraph(serialized, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.Root.Children["app"].GridMap; !maps.Equal(got, want) {
		t.Fatalf("map after graph round trip = %+v, want %+v", got, want)
	}
}

func TestGridMapErrors(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"classes: {rack: {layout: grid; layout.map: | a b |}}", "cannot appear in a class"},
		{"layout: grid; layout.map: a b", "expects a block"},
		{"layout: grid; layout.map: |md a b |", "untagged block"},
		{"layout: grid; layout.map: | _ _ |", "at least one named cell"},
		{"layout: grid; layout.map: | a . b |", "_ for an empty cell"},
		{"layout: grid; layout.map: |\n a b\n c\n|", "row 2"},
		{"layout: grid; layout.map: |\n a b\n a a\n|", "single rectangle"},
		{"layout: grid; layout.map: | a _ a |", "single rectangle"},
		{"grid-map: | a b |\ngrid-columns: 2", "cannot be combined"},
		{"layout: grid {rows: 1}\ngrid-map: | a b |", "cannot be combined"},
		{"layout: grid; layout.map: | a b |\na -> c", "no position for c"},
		{"layout: grid; layout.map: | a b |\nb: null", "missing cell"},
		{"layout: grid; layout.map: | a b |\nb.near: top-left", "cannot position b"},
		{"**.near: top-left\ng: {layout: grid; layout.map: | a b |; c}", "no position for c"},
		{"*.near: top-left\nlayout: grid; layout.map: | a b |", "cannot position a"},
		{"g: {shape: sql-table; layout: grid; layout.map: | a b |}", "cannot be set on shape"},
		{"a -> b: {layout: grid {map: | a b |}}", "connections and arrowheads cannot declare a layout"},
		{"a -> b: {grid-map: | a b |}", "can only be used on a diagram or container"},
	} {
		_, _, err := d2compiler.Compile("grid.d2", strings.NewReader(tc.src), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("compiling %q: got %v, want error containing %q", tc.src, err, tc.want)
		}
	}
}

func TestGridMapDefaultOverrides(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"*.layout: grid {map: | a b |}; p.layout: grid {map: | x y |}",
		"p.layout: grid {map: | x y |}; *.layout: grid {map: | a b |}",
		"*.layout: grid {map: | a b |}; p.layout: grid; p.layout.map: | x y |",
		"*.layout: grid; *.layout.map: | a b |; p.layout: grid {map: | x y |}",
		"vars.layout: {layout: grid {map: | x y |}}; p: ${layout}",
		"layers.layout: {layout: grid {map: | x y |}}",
	} {
		t.Run(src, func(t *testing.T) {
			g, _, err := d2compiler.Compile("grid.d2", strings.NewReader(src), nil)
			if err != nil {
				t.Fatal(err)
			}
			p := g.Root.Children["p"]
			if len(g.Layers) > 0 {
				p = g.Layers[0].Root
			}
			if p == nil || len(p.GridMap) != 2 || len(p.ChildrenArray) != 2 || p.Children["x"] == nil || p.Children["y"] == nil {
				t.Fatal("expected only x and y in the final grid")
			}
		})
	}
}

func TestGridMapBoardRoundTrip(t *testing.T) {
	t.Parallel()
	for _, placement := range []string{"layout: grid {map: | x y |}", "layout: grid; a.layout.map: | x y |"} {
		src := "layers: {sheet: {a." + placement + "}}"
		g, _, err := d2compiler.Compile("grid.d2", strings.NewReader(src), nil)
		if err != nil {
			t.Fatal(err)
		}
		board := d2format.Format(g.Layers[0].AST)
		restored, _, err := d2compiler.Compile("sheet.d2", strings.NewReader(board), nil)
		if err != nil {
			t.Fatalf("recompiling board %q: %v", board, err)
		}
		if !maps.Equal(restored.Root.Children["a"].GridMap, g.Layers[0].Root.Children["a"].GridMap) {
			t.Fatalf("flattening the board changed its grid map: %s", board)
		}
	}
}

func TestGridLocalMapOverridesPlacementDefaults(t *testing.T) {
	const local = "p.layout: grid {map: | API Queue Logs |}"
	for _, source := range []string{
		"*.layout: grid {columns: 2; flow: column; gap: 12}; " + local,
		local + "; *.layout: grid {columns: 2; flow: column; gap: 12}",
		"*.layout: grid {rows: 2}; *.layout.gap: 12; " + local,
		"classes.panel.layout: grid {rows: 2; flow: column; gap: 12}; p.class: panel; " + local,
		"classes.panel.layout: grid {rows: 2; flow: column; gap: 12}; p.class: panel; p.layout.map: | API Queue Logs |",
	} {
		g, _, err := d2compiler.Compile("grid.d2", strings.NewReader(source), nil)
		if err != nil {
			t.Errorf("%s: %v", source, err)
			continue
		}
		p := g.Root.Children["p"]
		if len(p.GridMap) != 3 || p.GridRows.Value != "1" || p.GridColumns.Value != "3" || p.GridGap == nil || p.GridGap.Value != "12" || !*p.GridRowsFirst {
			t.Errorf("%s: expected a one-row, three-column map with inherited gap", source)
		}
	}
	for _, conflict := range []string{"p.layout.rows: 1", "p.layout.columns: 3", "p.layout.flow: column", "p.layout: grid {rows: 1}", "p.layout: grid {columns: 3; flow: column}", "p.grid-map: | API Queue Logs |"} {
		for _, src := range []string{local + "; " + conflict, conflict + "; " + local} {
			if _, _, err := d2compiler.Compile("grid.d2", strings.NewReader("*.layout: grid {columns: 2; gap: 12}; "+src), nil); err == nil {
				t.Errorf("allowed conflicting local placement: %s", src)
			}
		}
	}
}
