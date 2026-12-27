package d2compiler_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestGridSizing(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(`
classes: {
  tiles.layout: grid {widths: 2 2 4 8; heights: equal; padding: 16}
  badge: {width: fit; height: FIT}
}
wide: {
  class: tiles
  status: {class: badge}
  labelCell: {class: badge; width: 120}
  tagA
  tag*.width: fit
}
small: {
  class: tiles
  layout.widths: null
  layout.padding: null
  layout.heights: fit 3 6
  layout.flow: column
  a; b; c
}
named: {
  layout: grid {
    widths: FIT   4 2
    padding: 0
    map: |
      a  b  b
      c  _  d
    |
  }
  layout.heights: 1 1
}
counts: {layout: grid {widths: 1 2; columns: 2; heights: auto}; a; b; c}
plain: {class: tiles; layout: auto}
widths -> heights -> padding
`), nil)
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
		wide := root.Children["wide"]
		s := wide.GridSizing
		if wide.GridColumns.Value != "4" || wide.GridRows != nil || *s.Padding != 16 ||
			!slices.Equal(s.Widths, d2graph.GridTracks{1, 1, 2, 4}) || !slices.Equal(s.Heights, d2graph.GridTracks{1}) {
			t.Fatalf("wrong class sizing: %+v", s)
		}
		badge, label, tag := wide.Children["status"], wide.Children["labelcell"], wide.Children["taga"]
		if !badge.GridSizing.FitWidth || !badge.GridSizing.FitHeight || badge.WidthAttr != nil || badge.HeightAttr != nil ||
			label.WidthAttr.Value != "120" || label.GridSizing.FitWidth || !label.GridSizing.FitHeight || !tag.GridSizing.FitWidth {
			t.Fatal("class or glob did not retain fit separately from pixel dimensions")
		}
		small := root.Children["small"]
		if small.GridColumns != nil || small.GridRows.Value != "3" || *small.GridRowsFirst || small.GridSizing.Padding != nil ||
			!slices.Equal(small.GridSizing.Heights, d2graph.GridTracks{0, 1, 2}) {
			t.Fatalf("clearing or overriding inherited sizing failed: %+v", small.GridSizing)
		}
		named := root.Children["named"]
		if named.GridMap["b"].Columns != 2 || len(named.ChildrenArray) != 4 || *named.GridSizing.Padding != 0 ||
			!slices.Equal(named.GridSizing.Widths, d2graph.GridTracks{0, 2, 1}) {
			t.Fatalf("map and track options must compose: %+v", named.GridSizing)
		}
		if root.Children["counts"].GridRows != nil || root.Children["plain"].GridSizing != nil ||
			root.Children["widths"] == nil || root.Children["heights"] == nil || root.Children["padding"] == nil {
			t.Fatal("sizing leaked outside the grid layout")
		}
	}
}

func TestGridSizingDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, want string }{
		{"layout: grid {widths: 2}", "Use columns"},
		{"layout: grid {heights: 3}", "Use rows"},
		{"layout: grid {widths: 1 0}", "entry 2"},
		{"layout: grid {heights: -1 2}", "positive integer"},
		{"layout: grid {widths: 2.5 1}", "positive integer"},
		{"layout: grid {heights: fit auto}", "entry 2"},
		{"layout: grid {widths: 1 2147483648}", "entry 2"},
		{"layout: grid {widths: [1; 2]}", "single value"},
		{"layout: grid {widths: 1 2; columns: 3}", "2 entries for 3 columns"},
		{"layout: grid {heights: 1 2; map: | a b |}", "2 entries for 1 row"},
		{"layout: grid {widths: 1 2; heights: 1 2}; a;b;c;d;e", "more cells than layout.heights"},
		{"layout: grid {flow: column; widths: 1 2; rows: 2}; a;b;c;d;e", "more cells than layout.widths"},
		{"layout: grid {widths: " + strings.Repeat("1 ", d2graph.MaxGridDimension+1) + "}", "exceeds the maximum"},
		{"layout: grid {rows: 1000; widths: " + strings.Repeat("1 ", 1001) + "}", "limit of 1000000 cells"},
		{"panel: {layout: grid {padding: -1}}", "non-negative integer"},
		{"layout: grid {padding: 1}", "requires a named grid"},
		{"layout: sequence {widths: auto}", "unknown sequence layout option"},
		{"layout: grid {wrap: 400}", "unknown grid layout option"},
		{"layout: grid {last: center}", "unknown grid layout option"},
		{"a.width: fit", "only be used on a grid cell"},
		{"height: fit", "only be used on a grid cell"},
		{"layout: grid; a -> b: {width: fit}", "only be used on a grid cell"},
		{"layout: grid; a: {near: top-left; height: fit}", "only be used on a grid cell"},
	} {
		_, _, err := d2compiler.Compile("bad.d2", strings.NewReader(tc.source), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%.72s: wanted %q, got %v", tc.source, tc.want, err)
		}
	}
}

func TestGridSizingOverflow(t *testing.T) {
	for _, source := range []string{
		"layout: grid {widths: 1 2; rows: 1}; a; b; c",
		"layout: grid {heights: fit 1; columns: 1; flow: column}; a; b; c",
		"layout: grid {widths: 1 1; heights: 1 1}; a; b; c; d; n.near: top-left",
		"p: {layout: grid {widths: 1 1; heights: 1 1}; a; b; c; d; pin.shape: port}",
	} {
		if _, _, err := d2compiler.Compile("ok.d2", strings.NewReader(source), nil); err != nil {
			t.Errorf("unexpected grid overflow: %v", err)
		}
	}
}

func TestGridOptionPrecedence(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"flat over glob":         "*.layout: grid {columns: 3; gap: 30}; g: {layout: grid {columns: 2; gap: 20; flow: column}}",
		"flat over later glob":   "g: {layout: grid {columns: 2; gap: 20; flow: column}}; *.layout: grid {columns: 3; gap: 30}",
		"flat over class":        "classes.rack.layout: grid {columns: 3; gap: 30}; g: {class: rack; layout: grid {columns: 2; gap: 20; flow: column}}",
		"flat class over glob":   "classes.rack: {layout: grid {columns: 2; gap: 20; flow: column}}; *.layout: grid {columns: 3; gap: 30}; g.class: rack",
		"scoped over glob":       "*.layout: grid {columns: 3; flow: column}; *.layout.gap: 30; g.layout: grid {columns: 2; gap: 20}",
		"scoped over class":      "classes.rack: {layout: grid {columns: 3; gap: 30; flow: column}}; g: {class: rack; layout: grid {columns: 2; gap: 20}}",
		"scoped class over glob": "classes.rack.layout: grid {columns: 2; gap: 20}; *.layout: grid {columns: 3; flow: column}; *.layout.gap: 30; g.class: rack",
		"glob clear":             "*.layout: grid {columns: null; gap: null}; g: {layout: grid {columns: 2; gap: 20; flow: column}}",
	} {
		t.Run(name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src+"; g.a; g.b; g.c; g.d"), nil)
			if err != nil {
				t.Fatal(err)
			}
			obj := g.Root.Children["g"]
			if obj.GridColumns == nil || obj.GridColumns.Value != "2" || obj.GridGap == nil || obj.GridGap.Value != "20" {
				t.Fatalf("unexpected columns %+v, gap %+v", obj.GridColumns, obj.GridGap)
			}
		})
	}
}

func TestGridNegativeCellDimensions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ src, dim string }{
		{"layout: grid; a.width: -5; b", "width"},
		{"layout: grid; a.height: -5; a -> b", "height"},
		{"a.width: -5; b; layout: grid {columns: 2; flow: column}", "width"},
		{"classes.tall.height: -5; g: {a.class: tall; layout: grid {map: | a b |}}", "height"},
	} {
		_, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src), nil)
		if err == nil || !strings.Contains(err.Error(), tc.dim+" must be a non-negative integer") {
			t.Fatalf("%s: expected a negative dimension diagnostic, got %v", tc.src, err)
		}
	}
}

func TestGridCellDimensionClears(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("grid.d2", strings.NewReader(`
layout: grid
classes.badge: {width: fit; height: fit}
vars.clear: {height: null}
a: {class: badge; width: null}
b: {height: null; class: badge}
c: {class: badge; width: null; ...${clear}}
d: {class: badge; width: null; width: 60}
e.class: badge
*.width: 100
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	cells := g.Root.Children
	for _, tc := range []struct {
		name          string
		width, height bool
		pixels        string
	}{
		{"a", false, true, ""},
		{"b", true, false, ""},
		{"c", false, false, ""},
		{"d", false, true, "60"},
		{"e", true, true, ""},
	} {
		cell := cells[tc.name]
		s := cell.GridSizing
		if (s != nil && s.FitWidth) != tc.width || (s != nil && s.FitHeight) != tc.height {
			t.Fatalf("cell %s has unexpected sizing %+v", tc.name, s)
		}
		if cell.HeightAttr != nil || (cell.WidthAttr != nil) != (tc.pixels != "") || cell.WidthAttr != nil && cell.WidthAttr.Value != tc.pixels {
			t.Fatalf("cell %s has unexpected dimensions %+v, %+v", tc.name, cell.WidthAttr, cell.HeightAttr)
		}
	}
}
