package d2svg_test

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func hollowArrowheadDiagram(arrow d2target.Arrowhead) *d2target.Diagram {
	c := *d2target.BaseConnection()
	c.ID = "c"
	c.Stroke = "#346789"
	c.SrcArrow, c.DstArrow = arrow, arrow
	c.Route = []*geo.Point{{X: 0, Y: 50}, {X: 100, Y: 50}}
	diagram := d2target.NewDiagram()
	diagram.Connections = []d2target.Connection{c}
	return diagram
}

// A hollow arrowhead shows what is behind it, and the label mask keeps the
// connection's own stroke out of the outline at both ends of the path.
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
			diagram := hollowArrowheadDiagram(tc.arrow)
			boardID, err := diagram.HashID(nil)
			if err != nil {
				t.Fatal(err)
			}
			doc := renderCrossingSVG(t, diagram, nil)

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
			if mask := path.AttrOr("mask", ""); mask != "url(#"+boardID+")" {
				t.Fatalf("connection mask = %q, want the label mask", mask)
			}
			holes := doc.Find("mask#" + boardID + " > g")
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

// Solid arrowheads cover the stroke themselves, sketch arrowheads are separate
// paths over the background color, and an invisible connection erases nothing.
func TestRenderHollowArrowheadMaskOnlyWhenTransparent(t *testing.T) {
	sketch := true
	invisible := hollowArrowheadDiagram(d2target.CircleArrowhead)
	invisible.Connections[0].Opacity = 0
	for _, tc := range []struct {
		name    string
		diagram *d2target.Diagram
		opts    *d2svg.RenderOpts
	}{
		{"triangle", hollowArrowheadDiagram(d2target.TriangleArrowhead), nil},
		{"filled circle", hollowArrowheadDiagram(d2target.FilledCircleArrowhead), nil},
		{"cross", hollowArrowheadDiagram(d2target.CrossArrowhead), nil},
		{"cf-one-required", hollowArrowheadDiagram(d2target.CfOneRequired), nil},
		{"sketch", hollowArrowheadDiagram(d2target.CircleArrowhead), &d2svg.RenderOpts{Sketch: &sketch}},
		{"invisible", invisible, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := renderCrossingSVG(t, tc.diagram, tc.opts)
			if holes := doc.Find("mask > g"); holes.Length() != 0 {
				t.Fatalf("expected no arrowhead holes, got %d", holes.Length())
			}
			if doc.Find(`marker [fill="none"]`).Length() != 0 {
				t.Fatal("expected the arrowhead to keep its fill")
			}
		})
	}
}
