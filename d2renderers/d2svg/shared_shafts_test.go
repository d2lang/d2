package d2svg_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func shaftFork() *d2target.Diagram {
	a := *d2target.BaseConnection()
	a.ID, a.Stroke, a.StrokeWidth = "upper", "B1", 1
	a.Classes = []string{"rail"}
	a.DstArrow = d2target.TriangleArrowhead
	a.Route = []*geo.Point{{X: 0, Y: 40}, {X: 60, Y: 40}, {X: 60, Y: 0}, {X: 120, Y: 0}}
	b := a
	b.ID = "lower"
	b.Route = []*geo.Point{{X: 0, Y: 40}, {X: 60, Y: 40}, {X: 60, Y: 80}, {X: 120, Y: 80}}
	diagram := d2target.NewDiagram()
	diagram.Connections = []d2target.Connection{a, b}
	return diagram
}

func TestRenderSharedShaft(t *testing.T) {
	diagram := shaftFork()
	dark := int64(200)
	opts := &d2svg.RenderOpts{DarkThemeID: &dark}
	doc := renderCrossingSVG(t, diagram, opts)
	paint := doc.Find(`g.shared-shaft`)
	if paint.Length() != 1 || paint.ChildrenFiltered("path").Length() != 2 || !paint.Parent().Is("g.rail") ||
		!paint.HasClass("connection") || !paint.HasClass("stroke-B1") ||
		!paint.Is(`[pointer-events="none"]`) ||
		paint.Is("[marker-end], [marker-start], [stroke-opacity]") || doc.Find("path.connection").Length() != 2 {
		t.Fatal("expected two non-interactive paint contours and both original connection paths")
	}
	var paths []string
	for _, c := range diagram.Connections {
		groupClass := base64.URLEncoding.EncodeToString([]byte(c.ID))
		edge := doc.Find(`g[class~="` + groupClass + `"]`)
		if edge.Length() != 1 || !edge.HasClass("rail") || paint.Closest(`[class~="`+groupClass+`"]`).Length() != 0 {
			t.Fatalf("lost separate interaction group for %s", c.ID)
		}
		path := edge.ChildrenFiltered(`path.connection[stroke-opacity="0"][marker-end]`)
		masked := paint.Closest("g[mask]")
		if path.Length() != 1 || path.Is("[pointer-events], [mask]") || masked.Length() != 1 ||
			path.Closest("g[mask]").Get(0) != masked.Get(0) {
			t.Fatalf("expected transparent hit target with marker and board mask for %s", c.ID)
		}
		single := d2target.NewDiagram()
		single.Connections = []d2target.Connection{c}
		original := renderCrossingSVG(t, single, opts).Find("path.connection[marker-end]")
		route := path.AttrOr("d", "")
		if route == "" || route != original.AttrOr("d", "") || path.AttrOr("style", "") != original.AttrOr("style", "") {
			t.Fatalf("shaft geometry or width changed for %s", c.ID)
		}
		paths = append(paths, route)
	}
	var contours []string
	for _, path := range paint.ChildrenFiltered("path").EachIter() {
		contours = append(contours, path.AttrOr("d", ""))
	}
	d := strings.Join(contours, " ")
	trunk, _, _ := strings.Cut(paths[0], " S")
	if !strings.HasPrefix(paths[1], trunk) || strings.Count(d, trunk) != 1 {
		t.Fatalf("expected one copy of shared trunk %q in %q", trunk, d)
	}
	for _, path := range paths {
		tip := path[strings.LastIndex(path, " L "):]
		if !strings.Contains(d, tip) {
			t.Fatalf("compound shaft lost branch ending %q", tip)
		}
	}
}

func TestSharedShaftPaintsEachBendOnce(t *testing.T) {
	diagram := shaftFork()
	curve := diagram.Connections[0]
	duplicate := curve
	duplicate.ID = "duplicate"
	diagram.Connections = []d2target.Connection{curve, duplicate}
	doc := renderCrossingSVG(t, diagram, nil)
	if paths := doc.Find("g.shared-shaft path").Length(); paths != 1 {
		t.Fatalf("coincident rounded routes emitted %d paint contours, want the single original contour", paths)
	}
}

func TestSharedShaftRespectsCaptionMask(t *testing.T) {
	d := shaftFork()
	edge := *d2target.BaseConnection()
	edge.ID, edge.Stroke = "caption", "B1"
	edge.Route = []*geo.Point{{X: 0, Y: 40}, {X: 48, Y: 40}}
	edge.Label, edge.LabelPosition = "caption", "INSIDE_MIDDLE_CENTER"
	edge.FontSize, edge.LabelWidth, edge.LabelHeight = 16, 40, 20
	d.Connections = append(d.Connections, edge)
	doc := renderCrossingSVG(t, d, nil)
	group := doc.Find("g.shared-shaft").Closest("g[mask]")
	target := doc.Find(`mask rect[height="20"]`).Parent()
	if target.Length() != 1 || group.AttrOr("mask", "") != "url(#"+target.AttrOr("id", "")+")" ||
		group.Find("path.connection").Length() != 2 || group.Find("text").Length() != 0 {
		t.Fatal("expected the board caption mask around both shared edges, with the independent caption outside")
	}
}

func TestRenderIndependentShafts(t *testing.T) {
	dark := int64(200)
	clear := "transparent"
	on := true
	for _, tc := range []struct {
		name string
		opts *d2svg.RenderOpts
		edit func(*d2target.Diagram)
	}{
		{"dark theme has transparent ink", &d2svg.RenderOpts{DarkThemeID: &dark, DarkThemeOverrides: &d2target.ThemeOverrides{B1: &clear}}, nil},
		{"animation frame", &d2svg.RenderOpts{MasterID: "frames"}, nil},
		{"sketch", &d2svg.RenderOpts{Sketch: &on}, nil},
		{"nearby routes", nil, func(d *d2target.Diagram) {
			for _, p := range d.Connections[1].Route {
				p.Y += .25
			}
		}},
		{"different classes", nil, func(d *d2target.Diagram) { d.Connections[1].Classes = []string{"other"} }},
		{"link on caption", nil, func(d *d2target.Diagram) {
			c := &d.Connections[1]
			c.Label, c.Link = "details", "https://example.com/info"
			c.LabelPosition, c.FontSize, c.LabelWidth, c.LabelHeight = "OUTSIDE_TOP_CENTER", 16, 50, 20
		}},
		{"crossing mask", nil, func(d *d2target.Diagram) {
			cross := *d2target.BaseConnection()
			cross.ID, cross.Stroke = "cross", "red"
			cross.Route = []*geo.Point{{X: 90, Y: -20}, {X: 90, Y: 20}}
			d.Connections = append(d.Connections, cross)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := shaftFork()
			if tc.edit != nil {
				tc.edit(d)
			}
			doc := renderCrossingSVG(t, d, tc.opts)
			if doc.Find(`g.shared-shaft,path.connection[stroke-opacity="0"]`).Length() != 0 {
				t.Fatal("expected independent shaft paint")
			}
			if tc.name == "link on caption" && doc.Find("a").Text() != "details" {
				t.Fatal("linked caption lost its anchor")
			}
		})
	}
}

func TestCustomStylesheetKeepsIndependentShafts(t *testing.T) {
	base := d2svg.BaseStylesheet
	t.Cleanup(func() { d2svg.BaseStylesheet = base })
	d2svg.BaseStylesheet += ".rail:hover .connection { stroke: red }"
	doc := renderCrossingSVG(t, shaftFork(), &d2svg.RenderOpts{})
	if doc.Find(`g.shared-shaft,path.connection[stroke-opacity="0"]`).Length() != 0 {
		t.Fatal("custom stylesheets must retain both visible per-edge paths")
	}
}

func TestSVGAuthoredEffectClassesKeepIndependentConnectionPaint(t *testing.T) {
	for _, class := range []string{"edge blend", "animated-shape", "appendix-icon", "dark-code", "dots-overlay"} {
		t.Run(class, func(t *testing.T) {
			d := shaftFork()
			for i := range d.Connections {
				d.Connections[i].Classes = []string{class}
			}
			doc := renderCrossingSVG(t, d, nil)
			if doc.Find(`path.connection[marker-end]`).Length() != 2 ||
				doc.Find(`g.shared-shaft, path.connection[stroke-opacity]`).Length() != 0 {
				t.Fatal("both original hit paths must still paint their own shafts and markers with the authored effect")
			}
		})
	}
}
