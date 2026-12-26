package d2grid

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridFlowAcrossDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, source, imported string
		rowsFirst              bool
	}{
		{"rows redefined", "layout: grid {rows: 1; columns: 2; rows: 2}", "", true},
		{"columns redefined", "layout: grid {columns: 1; rows: 2; columns: 2; flow: column}", "", false},
		{"removed and reintroduced", "layout: grid {rows: 2; columns: 2; flow: column}\nlayout.rows: null\nlayout.rows: 2", "", false},
		{"import before local", "...@axis\nlayout.columns: 2", "# Changing this comment cannot move the declaration.\nlayout: grid {rows: 2}", true},
		{"local before import", "layout: grid {columns: 2; flow: column}\n...@axis", "layout: grid {rows: 2}", false},
		{"spread before local", "vars: {axis: {layout: grid {rows: 1}}}\n...${axis}\nlayout.columns: 2\nlayout.rows: 2", "", true},
		{"local before spread", "vars: {axis: {layout: grid {rows: 2}}}\nlayout: grid {columns: 2; rows: 1; flow: column}\n...${axis}", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := &d2compiler.CompileOptions{FS: fstest.MapFS{"axis.d2": {Data: []byte(tc.imported)}}}
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), opts)
			if err != nil {
				t.Fatal(err)
			}
			data, err := d2graph.SerializeGraph(g)
			if err != nil {
				t.Fatal(err)
			}
			var restored d2graph.Graph
			if err := d2graph.DeserializeGraph(data, &restored); err != nil {
				t.Fatal(err)
			}
			for _, root := range []*d2graph.Object{g.Root, restored.Root} {
				gd, err := newGridDiagram(root)
				if err != nil {
					t.Fatal(err)
				}
				if gd.rowDirected != tc.rowsFirst || gd.rows != 2 || gd.columns != 2 {
					t.Fatalf("grid = %d×%d, rows first %t; want 2×2, rows first %t", gd.rows, gd.columns, gd.rowDirected, tc.rowsFirst)
				}
			}
		})
	}
}

func TestGridDeclarationOrderInOlderGraphs(t *testing.T) {
	root := dimensionedGridRoot("2", "2", 4)
	root.GridRows.MapKey, root.GridColumns.MapKey = root.GridColumns.MapKey, root.GridRows.MapKey
	gd, err := newGridDiagram(root)
	if err != nil {
		t.Fatal(err)
	}
	if gd.rowDirected {
		t.Fatal("lost column-first order from the older graph's source keys")
	}
	// Earlier serialized graphs omit both source keys and the resolved order.
	root.GridRows.MapKey, root.GridColumns.MapKey = nil, nil
	gd, err = newGridDiagram(root)
	if err != nil {
		t.Fatal(err)
	}
	if !gd.rowDirected {
		t.Fatal("legacy graph without ordering metadata should fill by row")
	}
}

func TestGridLayoutDimensions(t *testing.T) {
	for _, tc := range []struct {
		source        string
		rows, columns int
		rowDirected   bool
	}{
		{"layout: grid", 1, 1, true},
		{"layout: grid; a; b; c; d; e", 2, 3, true},
		{"layout: grid {flow: column}; a; b; c; d; e", 3, 2, false},
		{"layout: grid {columns: 2}; a; b; c; d; e", 3, 2, true},
		{"layout: grid {rows: 2; flow: column}; a; b; c; d; e", 2, 3, false},
		{"layout: grid {columns: 2; rows: 2}; a; b; c; d; e", 3, 2, true},
		{"layout: grid {rows: 2; columns: 2; flow: column}; a; b; c; d; e", 2, 3, false},
	} {
		t.Run(tc.source, func(t *testing.T) {
			g, _, err := d2compiler.Compile("", strings.NewReader(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range g.Objects {
				o.Box = &geo.Box{}
			}
			gd, err := newGridDiagram(g.Root)
			if err != nil {
				t.Fatal(err)
			}
			if gd.rows != tc.rows || gd.columns != tc.columns || gd.rowDirected != tc.rowDirected {
				t.Errorf("got %d x %d, row first %t", gd.rows, gd.columns, gd.rowDirected)
			}
		})
	}
}
