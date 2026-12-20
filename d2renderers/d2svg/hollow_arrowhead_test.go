package d2svg_test

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func hollowArrowheadConnection(id string, arrow d2target.Arrowhead) d2target.Connection {
	c := *d2target.BaseConnection()
	c.ID = id
	c.Classes = []string{"test-" + id}
	c.Stroke = "#346789"
	c.SrcArrow, c.DstArrow = arrow, arrow
	c.Route = []*geo.Point{{X: 0, Y: 50}, {X: 100, Y: 50}}
	return c
}

func hollowArrowheadDiagram(arrow d2target.Arrowhead) *d2target.Diagram {
	diagram := d2target.NewDiagram()
	diagram.Connections = []d2target.Connection{hollowArrowheadConnection("c", arrow)}
	return diagram
}

// hollowArrowheadMask is the mask that cuts a connection's stroke out of its
// own hollow arrowheads, or an empty selection.
func hollowArrowheadMask(doc *goquery.Document, path *goquery.Selection) *goquery.Selection {
	id := strings.TrimSuffix(strings.TrimPrefix(path.Parent().AttrOr("mask", ""), "url(#"), ")")
	if id == "" {
		return doc.Find("no-mask")
	}
	return doc.Find("mask#" + id).Has("g")
}

// A hollow arrowhead shows what is behind it. The connection's own mask keeps
// its stroke out of the outline at both ends of the path.
func TestRenderHollowArrowheadTransparent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		arrow d2target.Arrowhead
		hole  string
	}{
		{"circle", d2target.CircleArrowhead, "circle"},
		{"diamond", d2target.DiamondArrowhead, "polygon"},
		{"box", d2target.BoxArrowhead, "polygon"},
		{"unfilled triangle", d2target.UnfilledTriangleArrowhead, "polygon"},
		{"cf-one", d2target.CfOne, "circle"},
		{"cf-many", d2target.CfMany, "circle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := renderCrossingSVG(t, hollowArrowheadDiagram(tc.arrow), nil)

			outlines := doc.Find("marker").Find(tc.hole)
			if outlines.Length() != 2 {
				t.Fatalf("expected one outline in each marker, got %d", outlines.Length())
			}
			outlines.Each(func(_ int, outline *goquery.Selection) {
				if fill := outline.AttrOr("fill", ""); fill != "none" {
					t.Errorf("outline fill = %q, want none", fill)
				}
			})

			path := doc.Find("path.connection")
			mask := hollowArrowheadMask(doc, path)
			if mask.Length() != 1 {
				t.Fatal("expected the connection's stroke to be under its own arrowhead mask")
			}
			holes := mask.ChildrenFiltered("g")
			if holes.Length() != 2 {
				t.Fatalf("expected a hole for each arrowhead, got %d", holes.Length())
			}
			// Each hole sits where the path places its marker.
			points := strings.Fields(path.AttrOr("d", ""))
			start, end := points[1]+" "+points[2], points[len(points)-2]+" "+points[len(points)-1]
			for i, at := range []string{start, end} {
				hole := holes.Eq(i)
				if transform := hole.AttrOr("transform", ""); !strings.HasPrefix(transform, "translate("+at+") rotate(0) ") {
					t.Errorf("hole %d transform = %q, want it at %s", i, transform, at)
				}
				shape := hole.ChildrenFiltered(tc.hole)
				if shape.Length() != 1 || shape.AttrOr("fill", "") != "black" || shape.AttrOr("stroke", "") != "white" {
					t.Errorf("hole %d does not cut the inside of the outline only", i)
				}
			}
		})
	}
}

// Solid arrowheads cover the stroke themselves, and sketch arrowheads are
// separate paths over the background color.
func TestRenderHollowArrowheadMaskOnlyWhenTransparent(t *testing.T) {
	sketch := true
	for _, tc := range []struct {
		name  string
		arrow d2target.Arrowhead
		opts  *d2svg.RenderOpts
	}{
		{"triangle", d2target.TriangleArrowhead, nil},
		{"filled circle", d2target.FilledCircleArrowhead, nil},
		{"cross", d2target.CrossArrowhead, nil},
		{"cf-one-required", d2target.CfOneRequired, nil},
		{"sketch", d2target.CircleArrowhead, &d2svg.RenderOpts{Sketch: &sketch}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := renderCrossingSVG(t, hollowArrowheadDiagram(tc.arrow), tc.opts)
			if holes := doc.Find("mask g"); holes.Length() != 0 {
				t.Fatalf("expected no arrowhead holes, got %d", holes.Length())
			}
			if doc.Find(`marker [fill="none"]`).Length() != 0 {
				t.Fatal("expected the arrowhead to keep its fill")
			}
		})
	}
}

// A hollow arrowhead cuts only its own connection. Another connection drawn
// through it stays whole.
func TestRenderHollowArrowheadLeavesOtherConnectionsWhole(t *testing.T) {
	hollow := hollowArrowheadConnection("hollow", d2target.BoxArrowhead)
	hollow.Stroke, hollow.StrokeWidth = "transparent", 9
	over := hollowArrowheadConnection("over", d2target.TriangleArrowhead)
	over.Stroke, over.StrokeWidth, over.ZIndex = "red", 3, 1
	diagram := d2target.NewDiagram()
	diagram.Connections = []d2target.Connection{hollow, over}
	boardID, err := diagram.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := renderCrossingSVG(t, diagram, nil)

	if hollowArrowheadMask(doc, doc.Find(".test-hollow path.connection")).Length() != 1 {
		t.Fatal("expected the hollow connection to be under its own arrowhead mask")
	}
	if hollowArrowheadMask(doc, doc.Find(".test-over path.connection")).Length() != 0 {
		t.Fatal("the other connection is cut by an arrowhead it does not own")
	}
	if doc.Find("mask#"+boardID+" g").Length() != 0 {
		t.Fatal("the shared label mask has arrowhead holes")
	}
}

// The label mask is shared with containers that have a border label. Arrowhead
// holes must not reach them.
func TestRenderHollowArrowheadLeavesBorderLabelMaskAlone(t *testing.T) {
	group := *d2target.BaseShape()
	group.ID, group.Type = "group", d2target.ShapeRectangle
	group.Pos, group.Width, group.Height = d2target.Point{X: -20, Y: 0}, 140, 100
	group.Fill, group.Stroke = "#58D6AB", "#0D32B2"
	group.Label, group.LabelPosition, group.FontSize, group.LabelWidth, group.LabelHeight = "Group", "BORDER_TOP_CENTER", 16, 40, 16
	hollow := hollowArrowheadConnection("hollow", d2target.DiamondArrowhead)
	hollow.StrokeWidth, hollow.ZIndex = 5, 1
	diagram := d2target.NewDiagram()
	diagram.Shapes = []d2target.Shape{group}
	diagram.Connections = []d2target.Connection{hollow}
	boardID, err := diagram.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := renderCrossingSVG(t, diagram, nil)

	labelMask := doc.Find("mask#" + boardID)
	if labelMask.Length() != 1 || labelMask.Find("g, polygon, circle").Length() != 0 {
		t.Fatal("the shared label mask has arrowhead holes")
	}
	if hollowArrowheadMask(doc, doc.Find(".test-hollow path.connection")).Length() != 1 {
		t.Fatal("expected the hollow connection to be under its own arrowhead mask")
	}
}
