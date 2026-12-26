package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func TestLayoutModes(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("", strings.NewReader(`
layout: AUTO
"layout" -> stack
stack: {
  shape: package
  layout: HIERARCHICAL {orthogonal: false}
  a -> b
}
rack: {
  layout: grid {columns: 2; gap: 24; horizontal-gap: 6}
  layout.vertical-gap: 0
  layout.flow: column
  primary: {layout: orthogonal; a -> b}
  replica
}
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := d2graph.SerializeGraph(g)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip d2graph.Graph
	if err := d2graph.DeserializeGraph(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	for _, board := range []*d2graph.Graph{g, &roundTrip} {
		root := board.Root
		if root.Layout.Value != d2target.LayoutAuto || len(root.ChildrenArray) != 3 || board.Edges[0].Src.Label.Value != "layout" {
			t.Fatalf("expected an automatic root and a separate quoted node")
		}
		stack := root.ChildrenArray[1]
		if stack.Shape.Value != d2target.ShapePackage || !stack.IsHierarchical() || !stack.IsNonOrthogonalHierarchy() {
			t.Fatal("hierarchy must preserve the package outline and curved routing")
		}
		rack := root.ChildrenArray[2]
		if !rack.IsGridDiagram() || rack.GridColumns.Value != "2" || *rack.GridRowsFirst || rack.GridGap.Value != "24" ||
			rack.HorizontalGap.Value != "6" || rack.VerticalGap.Value != "0" || len(rack.ChildrenArray) != 2 {
			t.Fatal("grid lost options or made them into children")
		}
		if !rack.ChildrenArray[0].IsOrthogonal() || rack.ChildrenArray[1].Layout != nil {
			t.Fatal("placement leaked between adjacent cells")
		}
	}
}

// A quoted reserved word is an ordinary shape name at any depth.
func TestLayoutQuotedNameInConnections(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source  string
		objects int
	}{
		{`x.y."layout".w -> x.y."layout".v`, 5},
		{`x.y."grid-map".w -> x.y."grid-map".v`, 5},
		{`x.y."style".w -> x.y."style".v`, 5},
		{`"layout"."layout".w -> "layout"."layout".v`, 4},
		{`x.y."layout".z."layout".w -> x.y."layout".z."layout".v`, 7},
		{`x.x."layout".w -> x.x."layout".v`, 5},
		{`a: {_.x.y."layout".w -> _.x.y."layout".v}`, 6},
		{`x.y."layout".w; x.y."layout".v; x.y.*.w -> x.y.*.v`, 5},
		{"x.y.\"layout\".w -> x.y.\"layout\".v\n(x.y.\"layout\".w -> x.y.\"layout\".v)[0].style.stroke: red", 5},
	} {
		t.Run(tc.source, func(t *testing.T) {
			g, _, err := d2compiler.Compile("", strings.NewReader(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(g.Objects) != tc.objects || len(g.Edges) != 1 || g.Edges[0].Src.ID != "w" || g.Edges[0].Dst.ID != "v" {
				t.Fatalf("got %d shapes and %d connections", len(g.Objects), len(g.Edges))
			}
		})
	}
}

func TestLayoutClasses(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("", strings.NewReader(`
classes: {
  tiles.layout: grid {rows: 2; flow: column; gap: 15}
  tree.layout: hierarchical {orthogonal: false}
  regular.layout: orthogonal
}
a: {class: [tiles; tree; regular]; layout: grid {columns: 3}}
b: {class: tiles; layout.rows: null; layout.columns: 2; layout.flow: null}
c: {class: tree; layout.orthogonal: true}
d: {class: tiles; layout: auto}
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	a, b, c, d := g.Objects[0], g.Objects[1], g.Objects[2], g.Objects[3]
	if !a.IsGridDiagram() || a.GridRows != nil || a.GridGap != nil || a.GridColumns.Value != "3" ||
		!*a.GridRowsFirst || a.Hierarchy != nil {
		t.Fatal("mode changes should discard the previous mode's options")
	}
	if b.GridRows != nil || b.GridColumns.Value != "2" || b.GridGap.Value != "15" || !*b.GridRowsFirst {
		t.Fatal("local options should override or clear individual class options")
	}
	if !c.IsHierarchical() || c.IsNonOrthogonalHierarchy() {
		t.Fatal("explicit routing must take precedence over the class")
	}
	if d.Layout.Value != d2target.LayoutAuto || d.IsGridDiagram() || d.GridGap != nil {
		t.Fatal("explicit auto must clear class placement")
	}
}

func TestLayoutInapplicableDefaults(t *testing.T) {
	t.Parallel()
	g, _, err := d2compiler.Compile("", strings.NewReader(`
classes.roomy.layout.gap: 40
**.layout: {numbered: false; flow: column}
grid: {class: roomy; layout: grid; a; b}
ranks: {class: roomy; layout: hierarchical; a -> b}
calls: {layout: sequence; a -> b}
plain: {class: roomy; a}
boxed: {class: roomy; shape: rectangle; a -> b}
leaf
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	grid, calls := g.Root.Children["grid"], g.Root.Children["calls"]
	if grid.GridGap.Value != "40" || *grid.GridRowsFirst || calls.Sequence.Numbered {
		t.Fatal("options must apply to the containers with their mode")
	}
	for _, name := range []string{"plain", "boxed", "leaf"} {
		if obj := g.Root.Children[name]; obj.Layout != nil || obj.GridGap != nil {
			t.Fatalf("an option must not choose a layout for %s", name)
		}
	}
}

func TestLayoutOverridesFlatGrid(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"classes.row.layout: grid {rows: 1}; x: {class: row; layout: auto}",
		"*.layout: grid {columns: 2; flow: column}; x.layout: hierarchical",
		"*.layout: grid {rows: 1}; classes.calls.layout: sequence; x.class: calls",
		"classes: {row.layout: grid {rows: 1}; ranks.layout: hierarchical}; x: {class: row; layout: auto; a.class: ranks}",
	} {
		g, _, err := d2compiler.Compile("", strings.NewReader(src+"; x.a -> x.b"), nil)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if x := g.Root.Children["x"]; x.IsGridDiagram() || x.Layout == nil {
			t.Errorf("%s: kept the grid", src)
		}
	}
}

func TestLayoutDiagnostics(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ source, want string }{
		{"layout", `Quote "layout"`},
		{"layout: hierarchy", "unknown layout"},
		{"layout: [grid]", "layout expects"},
		{"layout.columns: 2", "specify a layout mode"},
		{"*.layout.gap: 5; x.layout.columns: 2; x.a", "specify a layout mode"},
		{"*.layout.gapp: 5; x.a", "specify a layout mode"},
		{"*.layout.map: | a b |; x", "specify a layout mode"},
		{"*.layout.gap: 5; x: {a; grid-columns: 2}", "specify a layout mode"},
		{"classes.c: {grid-rows: 2; layout.gap: 5}; x: {class: c; a}", "specify a layout mode"},
		{"**.layout.numbered: false; x: {shape: sequence-diagram; a -> b}", "specify a layout mode"},
		{"classes.c: {shape: hierarchy; layout.orthogonal: false}; x: {class: c; a}", "specify a layout mode"},
		{"vars.o.gap: 5; x.layout: ${o}; x.a", "specify a layout mode"},
		{"classes.c.layout: grid {orthogonal: false}; x: {class: c; a}", "unknown grid layout option"},
		{"classes.c.api.layout: grid; x.class: c", "api is an invalid class field"},
		{"classes.c.api.layout: [a; b]; x.class: c", "api is an invalid class field"},
		{"*.layout: auto; x.grid-rows: 1; x.a", "conflicts"},
		{"layout: auto {columns: 2}", "unknown auto layout option"},
		{"layout: grid {a -> b}", "layout options cannot contain connections"},
		{"layout: grid {rows: {a}}", "expects a single value"},
		{"layout: grid {columns: 0}", "positive integer"},
		{"layout: grid {rows: 10001}", "exceeds the maximum"},
		{"layout: grid {rows: 1000; columns: 1001}", "limit of 1000000 cells"},
		{"layout: grid {flow: down}", "row or column"},
		{"layout: grid {horizontal-gap: -1}", "non-negative integer"},
		{"layout: hierarchical {orthogonal: yes}", "true or false"},
		{"layout: sequence {numbered: maybe}", "layout.numbered must be"},
		{"layout: sequence {mirrored: yes}", "layout.mirrored must be"},
		{"layout: sequence {columns: 2}", "unknown sequence layout option"},
		{"layout: sequence; direction: right; A -> B", "direction must be down"},
		{"layout: sequence; A.layout: grid; A -> B", "layout cannot be set"},
		{"layout: sequence; A: {layout: grid {columns: 2; flow: column}; api -> db}; B -> A", "1:23: layout cannot be set"},
		{"layout: sequence; team: {shape: actor-group; layout: grid {rows: 1}; A -> B}", "layout cannot be set"},
		{"shape: sequence-diagram; layout: sequence", "cannot be set alongside"},
		{"layout: orthogonal {orthogonal: false}", "unknown orthogonal layout option"},
		{"layout: orthogonal; grid-rows: 1", "conflicts"},
		{"shape: hierarchy; layout: grid", "conflicts"},
		{"layout: grid; a.left: 1", "position keywords"},
		{"layout: hierarchical; a.top: 0", "position keywords"},
		{"x: {shape: sql-table; layout: grid}", "layout cannot be set"},
		{"shape: sequence_diagram; A.layout: grid; A -> B", "layout cannot be set"},
		{"a -> b: {layout: grid}", "cannot declare a layout"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			_, _, err := d2compiler.Compile("", strings.NewReader(tc.source), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wanted %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLayoutGridMap(t *testing.T) {
	for _, src := range []string{
		"app: {shape: package; layout: grid {gap: 8; map: |\n api api\n db _\n|}}",
		"app: {shape: package; layout: grid; layout.gap: 8; layout.map: |\n api api\n db _\n|}",
		"classes.tiles.layout: grid {gap: 8}; app: {shape: package; class: tiles; layout.map: |\n api api\n db _\n|}",
	} {
		t.Run(src, func(t *testing.T) {
			g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
			if err != nil {
				t.Fatal(err)
			}
			app := g.Root.Children["app"]
			if app.Shape.Value != d2target.ShapePackage || len(app.ChildrenArray) != 2 ||
				app.GridMap["api"].Columns != 2 || app.GridMap["db"].Row != 1 || app.GridGap.Value != "8" {
				t.Fatalf("unexpected package grid: %+v", app.GridMap)
			}
		})
	}
}

func TestLayoutGridMapDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"classes.tiles.layout: grid {map: | a b |}", "cannot appear in a class"},
		{"layout: grid {map: a}", "expects a block"},
		{"layout: grid {map: | a b |; columns: 2}", "cannot be combined"},
		{"layout: grid {rows: 1; map: | a b |}", "cannot be combined"},
		{"layout: grid {map: | a b |; flow: column}", "cannot be combined"},
		{"layout: grid {map: | a b |}; grid-map: | a b |", "cannot be combined"},
		{"grid-map: | a b |; layout: grid {rows: 1}", "cannot be combined"},
		{"layout: grid {map: | a b |}; c", "no position for c"},
	} {
		_, _, err := d2compiler.Compile("", strings.NewReader(tc.src), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("compiling %q: got %v, want error containing %q", tc.src, err, tc.want)
		}
	}
}
