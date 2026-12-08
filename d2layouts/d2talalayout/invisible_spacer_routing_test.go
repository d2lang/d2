package d2talalayout

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestTranslateGraphInvisibleLabelAndCamouflagedSpacerGuards(t *testing.T) {
	t.Parallel()

	dsl := `
style.fill: "#E8F0FE"
root_spacer: {
  style.fill: "#E8F0FE"
  style.stroke: "#E8F0FE"
  style.font-color: transparent
}
translucent_bg: {
  style.fill: "#F9F5FC"
  style.opacity: 0.5
  spacer: {
    style.fill: "#F9F5FC"
    style.stroke: "#F9F5FC"
    style.font-color: transparent
  }
}
outer: {
  style.fill: "#F9F5FC"
  wrapper: {
    style.fill: transparent
    style.stroke: transparent
    style.font-color: transparent
    spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
    }
    visible_label: "keep me" {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
    }
    edged_spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
    }
    shadowed_spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
      style.shadow: true
    }
    high_z_spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
    }
    patterned_spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
      style.fill-pattern: dots
    }
    linked_spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
      link: https://d2lang.com
    }
    tooltip_spacer: {
      style.fill: "#F9F5FC"
      style.stroke: "#F9F5FC"
      style.font-color: transparent
      tooltip: "hover text"
    }
    annotated_spacer: {
      style.fill: transparent
      style.stroke: transparent
      style.font-color: transparent
    }
    label_fill_spacer: {
      style.fill: transparent
      style.stroke: transparent
      style.font-color: transparent
    }
    code_node: |go
      fmt.Println("hi")
    | {
      style.fill: transparent
      style.stroke: transparent
      style.font-color: transparent
    }
    table_node: {
      shape: sql_table
      id: int {constraint: primary_key}
      style.fill: transparent
      style.stroke: transparent
      style.font-color: transparent
    }
    class_node: {
      shape: class
      field: string
      style.fill: transparent
      style.stroke: transparent
      style.font-color: transparent
    }
    target: "Target"
    edged_spacer -> target
  }
}
default_parent: {
  not_camouflaged: {
    style.fill: "#FFFFFF"
    style.stroke: "#FFFFFF"
    style.font-color: transparent
  }
}
`
	g, _, err := d2compiler.Compile("", strings.NewReader(dsl), nil)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatalf("ruler failed: %v", err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatalf("set dimensions failed: %v", err)
	}
	for _, obj := range g.Objects {
		switch obj.AbsID() {
		case "outer.wrapper.high_z_spacer":
			obj.ZIndex = 2
		case "outer.wrapper.annotated_spacer":
			obj.Annotation = &d2graph.Annotation{Label: d2graph.Scalar{Value: "note"}}
		case "outer.wrapper.label_fill_spacer":
			obj.LabelFill = &d2graph.Scalar{Value: "#FFFFFF"}
		}
	}

	talaGraph := layoutgraph.NewGraph()
	bindings, err := translateGraph(context.Background(), g, talaGraph, false)
	if err != nil {
		t.Fatalf("translateGraph failed: %v", err)
	}
	nodeByAbsID := make(map[string]*layoutgraph.Node, len(g.Objects))
	for _, obj := range g.Objects {
		id := bindings.objectIDs[obj]
		for _, n := range talaGraph.Nodes {
			if n.ID == id {
				nodeByAbsID[obj.AbsID()] = n
				break
			}
		}
	}

	want := map[string]bool{
		"root_spacer":                     true,
		"translucent_bg.spacer":           false,
		"outer.wrapper":                   true,
		"outer.wrapper.spacer":            true,
		"outer.wrapper.visible_label":     false,
		"outer.wrapper.edged_spacer":      false,
		"outer.wrapper.shadowed_spacer":   false,
		"outer.wrapper.high_z_spacer":     false,
		"outer.wrapper.patterned_spacer":  false,
		"outer.wrapper.linked_spacer":     false,
		"outer.wrapper.tooltip_spacer":    false,
		"outer.wrapper.annotated_spacer":  false,
		"outer.wrapper.label_fill_spacer": false,
		"outer.wrapper.code_node":         false,
		"outer.wrapper.table_node":        false,
		"outer.wrapper.class_node":        false,
		"default_parent.not_camouflaged":  false,
	}
	for absID, expected := range want {
		n, ok := nodeByAbsID[absID]
		if !ok {
			t.Fatalf("missing translated node %q", absID)
		}
		if n.IsInvisible != expected {
			t.Errorf("node %q IsInvisible = %v, want %v", absID, n.IsInvisible, expected)
		}
	}
}

func TestGridCamouflagedSpacerRoutingDirectGutter(t *testing.T) {
	t.Parallel()

	dsl := `
classes: {
  group: {
    style: {
      font-color: "#000000"
      bold: true
      font-size: 20
      fill: "#F3EAFE"
      stroke: "#3A0CA3"
    }
  }
  outline: {
    style: {
      fill: "#F9F5FC"
      stroke: "#676C7E"
    }
  }
  sub-group: {
    style: {
      font-size: 13
      bold: true
      fill: "#EFEAF7"
      stroke: "#C5B9E3"
    }
  }
  transparent-box: {
    style: {
      font-color: transparent
      fill: transparent
      stroke: transparent
    }
  }
  blank_grid: {
    style: {
      font-color: transparent
      fill: "#F9F5FC"
      stroke: "#F9F5FC"
    }
  }
}

Domain 1: {
  label: ""
  grid-columns: 5
  grid-gap: 30
  "Application - Inbound": {
    grid-rows: 3
    grid-columns: 1
    grid-gap: 4
    "App Type 1": {
      label: "Budgeting System"
      grid-rows: 1
      grid-gap: 3
      "External Budget Application": { label: "External Budget\nApplication" }
    }
    "App Type 1".class: sub-group
    "App Type 2": {
      label: "External System"
      grid-rows: 3
      grid-columns: 1
      grid-gap: 1
      "External Application": { label: "External Application" }
    }
    "App Type 2".class: sub-group
    "App Type 3": {
      label: "Risk and Compliance"
      grid-rows: 3
      grid-columns: 1
      grid-gap: 4
      "ISNetWorld": { label: "ISNetWorld" }
    }
    "App Type 3".class: sub-group
  }
  "Application - Inbound".class: transparent-box
  blank_grid1.width: 10
  blank_grid1.class: blank_grid
  ERP: {
    grid-columns: 1
    grid-gap: 10
    "General Ledger": { label: "General Ledger" }
    "Purchasing": { label: "Purchasing" }
  }
  ERP.class: group
}
Domain 1.class: outline

Domain 2: {
  label: ""
  grid-columns: 5
  grid-gap: 30
  HCM: {
    grid-columns: 1
    grid-gap: 10
    "Benefits": { label: "Benefits" }
  }
  HCM.class: group
  blank_grid1.width: 10
  blank_grid1.class: blank_grid
  "Application - Outbound": {
    direction: down
    grid-rows: 3
    grid-columns: 1
    grid-gap: 4
    "App Type 4": {
      label: "Benefit Provider"
      grid-columns: 1
      grid-gap: 3
      "401K Provider": { label: "401K Provider" }
      "Benefit Provider": { label: "Benefit Provider" }
    }
    "App Type 4".class: sub-group
  }
  "Application - Outbound".class: transparent-box
}
Domain 2.class: outline

Domain 1."Application - Inbound"."App Type 1"."External Budget Application" -> Domain 1."ERP"."General Ledger": "GL Budgets"
Domain 1."Application - Inbound"."App Type 2"."External Application" -> Domain 1."ERP"."General Ledger": "GL Journals"
Domain 1."Application - Inbound"."App Type 3"."ISNetWorld" -> Domain 1."ERP"."Purchasing": "Supplier (Sites,\nAssignments, Contacts,\nAddresses)"
Domain 2."Application - Outbound"."App Type 4"."401K Provider" <- Domain 2."HCM"."Benefits": "General Deductions \nExtract"
Domain 2."Application - Outbound"."App Type 4"."Benefit Provider" <- Domain 2."HCM"."Benefits": "Person Enrollment"
`
	diagram := compileDiagramWithDefaultTALA(t, dsl)
	shapes := make(map[string]d2target.Shape, len(diagram.Shapes))
	for _, s := range diagram.Shapes {
		shapes[s.ID] = s
	}

	if len(diagram.Connections) != 5 {
		t.Fatalf("expected 5 connections, got %d", len(diagram.Connections))
	}

	// Verify all 5 edges take compact interior gutter routes instead of perimeter U-loops.
	for _, conn := range diagram.Connections {
		if len(conn.Route) < 2 {
			t.Fatalf("connection %s has empty route", conn.ID)
		}
		var routeLen float64
		for i := 0; i+1 < len(conn.Route); i++ {
			routeLen += math.Hypot(conn.Route[i+1].X-conn.Route[i].X, conn.Route[i+1].Y-conn.Route[i].Y)
		}
		first, last := conn.Route[0], conn.Route[len(conn.Route)-1]
		manhattan := math.Abs(last.X-first.X) + math.Abs(last.Y-first.Y)
		if manhattan < 20 {
			manhattan = 20
		}
		if detour := routeLen / manhattan; detour > 1.8 {
			t.Errorf("connection %s took perimeter detour: length=%.1f, manhattan=%.1f (ratio %.2f)", conn.ID, routeLen, manhattan, detour)
		}
	}

	// Verify no edge cuts through the visible container header titles.
	for _, headerID := range []string{
		"Domain 1.ERP",
		"Domain 2.HCM",
		"Domain 1.Application - Inbound.App Type 1",
		"Domain 2.Application - Outbound.App Type 4",
	} {
		s, ok := shapes[headerID]
		if !ok {
			t.Fatalf("missing expected header shape %q", headerID)
		}
		pos := label.FromString(s.LabelPosition)
		if pos == label.Unset {
			pos = label.InsideTopCenter
		}
		tl := s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry()))
		titleBox := geo.NewBox(geo.NewPoint(tl.X, tl.Y), float64(s.LabelWidth), float64(s.LabelHeight))
		for _, conn := range diagram.Connections {
			for i := 0; i+1 < len(conn.Route); i++ {
				if len(titleBox.Intersections(geo.Segment{Start: conn.Route[i], End: conn.Route[i+1]})) > 0 {
					t.Errorf("connection %s intersects container header %q (%+v)", conn.ID, headerID, titleBox)
				}
			}
		}
	}
}

func TestGoThroughInvisibleGridAvoidsContainerTitle(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		dsl  string
	}{
		{
			name: "opacity_zero",
			dsl: `
grid: {
  *.style.opacity: 0
  grid-columns: 2
  a; b; c; d; e; f; g; h
  d.style.opacity: 1
}
out -> grid.d
`,
		},
		{
			name: "opacity_zero_3_columns",
			dsl: `
grid: {
  *.style.opacity: 0
  grid-columns: 3
  a; b; c; d; e; f; g; h
  d.style.opacity: 1
}
out -> grid.d
`,
		},
		{
			name: "opacity_zero_3_columns_direction_down",
			dsl: `
direction: down
grid: {
  *.style.opacity: 0
  grid-columns: 3
  a; b; c; d; e; f; g; h
  d.style.opacity: 1
}
out -> grid.d
`,
		},
		{
			name: "transparent_fill_and_stroke",
			dsl: `
grid: {
  *.style.fill: transparent
  *.style.stroke-width: 0
  *.label: ""
  grid-columns: 2
  a; b; c; d; e; f; g; h
  d: "d" {
    style.fill: "#FFFFFF"
    style.stroke: "#000000"
    style.stroke-width: 2
  }
}
out -> grid.d
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diagram := compileDiagramWithDefaultTALA(t, tc.dsl)
			var gridShape *d2target.Shape
			for i := range diagram.Shapes {
				if diagram.Shapes[i].ID == "grid" {
					gridShape = &diagram.Shapes[i]
					break
				}
			}
			if gridShape == nil {
				t.Fatal("missing grid shape")
			}
			pos := label.FromString(gridShape.LabelPosition)
			if pos == label.Unset {
				pos = label.InsideTopCenter
			}
			tl := gridShape.LabelTopLeft(pos, gridShape.LabelBox(pos, gridShape.Geometry()))
			titleBox := geo.NewBox(geo.NewPoint(tl.X, tl.Y), float64(gridShape.LabelWidth), float64(gridShape.LabelHeight))
			if len(diagram.Connections) != 1 {
				t.Fatalf("expected 1 connection, got %d", len(diagram.Connections))
			}
			conn := diagram.Connections[0]
			for i := 0; i+1 < len(conn.Route); i++ {
				if len(titleBox.Intersections(geo.Segment{Start: conn.Route[i], End: conn.Route[i+1]})) > 0 {
					t.Fatalf("connection %s intersects grid container title box %+v (route=%+v)", conn.ID, titleBox, conn.Route)
				}
			}
		})
	}
}

func compileDiagramWithDefaultTALA(t *testing.T, dsl string) *d2target.Diagram {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatalf("ruler failed: %v", err)
	}
	engine := "tala"
	diagram, _, err := d2lib.Compile(context.Background(), dsl, &d2lib.CompileOptions{
		Ruler:  ruler,
		Layout: &engine,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return DefaultLayout, nil
		},
		RouterResolver: func(string) (d2graph.RouteEdges, error) {
			return RouteEdges, nil
		},
	})
	if err != nil {
		t.Fatalf("d2lib.Compile failed: %v", err)
	}
	return diagram
}

func TestRouteEdgesIgnoresInvisibleCrossings(t *testing.T) {
	t.Parallel()

	// The already routed vertical guides cross the direct A -> B path.
	// They must remain in the result but only divert A -> B when painted.
	const source = `A -> B
C -> D: {style.opacity: 0}
E -> F: {style.opacity: 0}`
	// Two bends exercise the balancing pass as well as the initial search.
	for _, y := range []float64{50, 30} {
		for _, hidden := range []bool{true, false} {
			g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
			if err != nil {
				t.Fatal(err)
			}
			main := g.Edges[0]
			main.Src.Box = geo.NewBox(geo.NewPoint(0, 0), 60, 40)
			main.Dst.Box = geo.NewBox(geo.NewPoint(380, y), 60, 40)
			for i, guide := range g.Edges[1:] {
				x := 110 + 60*float64(i)
				guide.Src.Box = geo.NewBox(geo.NewPoint(x-15, -60), 30, 30)
				guide.Dst.Box = geo.NewBox(geo.NewPoint(x-15, 140), 30, 30)
				guide.Route = geo.Route{geo.NewPoint(x, -30), geo.NewPoint(x, 140)}
				if !hidden {
					guide.Style.Opacity = nil
				}
			}

			if err := RouteEdges(t.Context(), g, g.Edges[:1]); err != nil {
				t.Fatal(err)
			}
			for _, guide := range g.Edges[1:] {
				segment := geo.NewSegment(guide.Route[0], guide.Route[1])
				crosses := false
				for i := 1; i < len(main.Route); i++ {
					if segment.Intersects(*geo.NewSegment(main.Route[i-1], main.Route[i])) {
						crosses = true
						break
					}
				}
				if crosses != hidden {
					t.Errorf("hidden=%t: A -> B length %g, crosses %s = %t", hidden, geo.Route(main.Route).Length(), guide.AbsID(), crosses)
				}
			}
			if hidden {
				withGuides := main.Route
				main.Route = nil
				g.Edges = g.Edges[:1]
				if err := RouteEdges(t.Context(), g, g.Edges); err != nil {
					t.Fatal(err)
				}
				if !slices.EqualFunc(withGuides, main.Route, (*geo.Point).Equals) {
					t.Errorf("hidden guides displaced A -> B with destination at y=%g", y)
				}
			}
		}
	}
}

func TestRouteEdgesIgnoresInvisibleContainerBoundary(t *testing.T) {
	t.Parallel()

	// C is below the clear corridor. Only a painted enclosing boundary
	// should force the route around the entire group.
	const source = `A -> B
group: "" {
  style.fill: transparent
  style.stroke: transparent
  C
}`
	for _, hidden := range []bool{true, false} {
		g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
		if err != nil {
			t.Fatal(err)
		}
		main := g.Edges[0]
		main.Src.Box = geo.NewBox(geo.NewPoint(0, 0), 60, 40)
		main.Dst.Box = geo.NewBox(geo.NewPoint(380, 30), 60, 40)
		group := g.Root.Children["group"]
		group.Box = geo.NewBox(geo.NewPoint(110, -70), 180, 260)
		child := group.ChildrenArray[0]
		child.Box = geo.NewBox(geo.NewPoint(145, 110), 70, 40)
		if !hidden {
			group.Style.Stroke = nil
		}
		if err := RouteEdges(t.Context(), g, g.Edges); err != nil {
			t.Fatal(err)
		}
		crosses := false
		for i := 1; i < len(main.Route); i++ {
			segment := geo.NewSegment(main.Route[i-1], main.Route[i])
			if child.Box.Intersects(*segment, 0) {
				t.Fatal("route crossed visible child C")
			}
			if group.Box.Intersects(*segment, 0) {
				crosses = true
			}
		}
		if crosses != hidden {
			t.Errorf("hidden=%t: A -> B length %g, crosses group = %t", hidden, geo.Route(main.Route).Length(), crosses)
		}
	}
}
