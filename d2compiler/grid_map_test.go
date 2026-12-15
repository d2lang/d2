package d2compiler_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestGridMapPlacement(t *testing.T) {
	g, _, err := d2compiler.Compile("grid.d2", strings.NewReader(`
classes: {service: {style.fill: blue}}
app.API: Gateway
app.grid-map: |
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
		{"classes: {rack: {grid-map: | a b |}}", "cannot appear in a class"},
		{"grid-map: a b", "expects a block"},
		{"grid-map: |md a b |", "untagged block"},
		{"grid-map: | _ _ |", "at least one named cell"},
		{"grid-map: | a . b |", "_ for an empty cell"},
		{"grid-map: |\n a b\n c\n|", "row 2"},
		{"grid-map: |\n a b\n a a\n|", "single rectangle"},
		{"grid-map: | a _ a |", "single rectangle"},
		{"grid-map: | a b |\ngrid-columns: 2", "cannot be combined"},
		{"grid-rows: 1\ngrid-map: | a b |", "cannot be combined"},
		{"grid-map: | a b |\na -> c", "no position for c"},
		{"grid-map: | a b |\nb: null", "missing cell"},
		{"grid-map: | a b |\nb.near: top-left", "cannot position b"},
		{"g: {shape: sql-table; grid-map: | a b |}", "cannot be used with shape"},
		{"a -> b: {grid-map: | a b |}", "can only be used on a diagram or container"},
	} {
		_, _, err := d2compiler.Compile("grid.d2", strings.NewReader(tc.src), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("compiling %q: got %v, want error containing %q", tc.src, err, tc.want)
		}
	}
}
