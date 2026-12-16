package d2svg_test

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/util-go/go2"
)

func TestAnimatedCrowsFootStartsAfterTheArrowhead(t *testing.T) {
	diagram := straightDiagram()
	conn := &diagram.Connections[0]
	conn.Animated = true
	conn.DstArrow = d2target.CfMany

	doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{})
	animated := doc.Find("path.animated-connection")
	if animated.Length() != 1 {
		t.Fatalf("animated shafts = %d, want 1", animated.Length())
	}
	if animated.AttrOr("marker-end", "") != "" || animated.AttrOr("marker-start", "") != "" {
		t.Fatal("animated crow's foot shaft still carries the arrowhead marker")
	}
	if !strings.Contains(animated.AttrOr("style", ""), "stroke-dasharray:") {
		t.Fatal("animated shaft lost its dash")
	}

	solid := doc.Find("path.connection").Not(".animated-connection")
	if solid.Length() != 1 {
		t.Fatalf("solid crow's foot shafts = %d, want 1", solid.Length())
	}
	if solid.AttrOr("marker-end", "") == "" {
		t.Fatal("solid shaft is missing the crow's foot marker")
	}
	if strings.Contains(solid.AttrOr("style", ""), "stroke-dasharray") || strings.Contains(solid.AttrOr("style", ""), "animation:") {
		t.Fatalf("arrowhead shaft is still animated: %s", solid.AttrOr("style", ""))
	}

	cover := conn.DstArrow.CrowsFootCover(conn.StrokeWidth)
	_, end := paintedEnds(t, conn)
	if got := pathPoint(t, animated, false); math.Abs(got.X-(end.X-cover)) > 0.05 || math.Abs(got.Y-end.Y) > 0.05 {
		t.Fatalf("animated shaft ends at %v, want x %v", got, end.X-cover)
	}
	if start, tip := pathPoint(t, solid, true), pathPoint(t, solid, false); math.Abs(start.X-(end.X-cover)) > 0.05 || math.Abs(tip.X-end.X) > 0.05 {
		t.Fatalf("solid shaft = %v -> %v, want %v -> %v", start, tip, end.X-cover, end.X)
	}

	// The marker is referenced by the solid shaft, so its strokes are not dashed.
	markerID := strings.TrimSuffix(strings.TrimPrefix(solid.AttrOr("marker-end", ""), "url(#"), ")")
	marker := doc.Find("#" + markerID)
	if marker.Length() != 1 {
		t.Fatalf("marker %q not found", markerID)
	}
	if strings.Contains(marker.Text(), "stroke-dasharray") || strings.Contains(selectionHTML(t, marker), "stroke-dasharray") {
		t.Fatal("crow's foot marker inherited the animated dash")
	}
}

func TestAnimatedCrowsFootAtBothEnds(t *testing.T) {
	diagram := straightDiagram()
	conn := &diagram.Connections[0]
	conn.Animated = true
	conn.SrcArrow = d2target.CfOne
	conn.DstArrow = d2target.CfManyRequired

	doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{})
	if doc.Find("path.animated-connection").Length() != 2 {
		t.Fatal("a crow's foot at both ends should still animate in both directions")
	}
	solids := doc.Find("path.connection").Not(".animated-connection").FilterFunction(func(_ int, sel *goquery.Selection) bool {
		return sel.ParentsFiltered("marker").Length() == 0
	})
	if solids.Length() != 2 {
		t.Fatalf("solid end shafts = %d, want 2", solids.Length())
	}
	if solids.Filter("[marker-start]").Length() != 1 || solids.Filter("[marker-end]").Length() != 1 {
		t.Fatal("each crow's foot should keep its own solid marker")
	}
	solids.Each(func(_ int, sel *goquery.Selection) {
		if strings.Contains(sel.AttrOr("style", ""), "stroke-dasharray") {
			t.Fatalf("end shaft is dashed: %s", sel.AttrOr("style", ""))
		}
	})
}

func TestStaticCrowsFootStaysOneShaft(t *testing.T) {
	diagram := straightDiagram()
	diagram.Connections[0].DstArrow = d2target.CfMany
	doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{})
	paths := doc.Find("path.connection")
	if paths.Length() != 1 || paths.AttrOr("marker-end", "") == "" {
		t.Fatalf("static crow's foot paths = %d marker-end=%q", paths.Length(), paths.AttrOr("marker-end", ""))
	}
	if strings.Contains(paths.AttrOr("style", ""), "animation:") {
		t.Fatal("static crow's foot was animated")
	}
}

func TestAnimatedTriangleIsUnchangedByCrowsFootTrim(t *testing.T) {
	diagram := straightDiagram()
	conn := &diagram.Connections[0]
	conn.Animated = true
	conn.DstArrow = d2target.TriangleArrowhead
	doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{})
	paths := doc.Find("path.connection")
	if paths.Length() != 1 {
		t.Fatalf("triangle paths = %d, want the original single shaft", paths.Length())
	}
	if paths.AttrOr("marker-end", "") == "" || !strings.Contains(paths.AttrOr("class", ""), "animated-connection") {
		t.Fatal("triangle animation no longer owns its marker")
	}
}

func TestSketchAnimatedCrowsFootStopsBeforeArrowhead(t *testing.T) {
	diagram := straightDiagram()
	conn := &diagram.Connections[0]
	conn.Animated = true
	conn.DstArrow = d2target.CfMany
	doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{Sketch: go2.Pointer(true)})
	animated := doc.Find("path.animated-connection")
	if animated.Length() != 1 {
		t.Fatalf("sketch animated shafts = %d, want 1", animated.Length())
	}
	cover := conn.DstArrow.CrowsFootCover(conn.StrokeWidth)
	_, end := paintedEnds(t, conn)
	if got := pathPoint(t, animated, false); math.Abs(got.X-(end.X-cover)) > 0.05 {
		t.Fatalf("sketch dashes end at x=%v, want %v", got.X, end.X-cover)
	}
	solid := doc.Find("path.connection").Not(".animated-connection")
	if solid.Length() < 1 {
		t.Fatal("sketch crow's foot is missing the solid shaft under the arrowhead")
	}
}

func straightDiagram() *d2target.Diagram {
	diagram := d2target.NewDiagram()
	diagram.Shapes = []d2target.Shape{
		{ID: "a", Type: d2target.ShapeRectangle, Width: 20, Height: 20, Fill: "#fff", Stroke: "#000", StrokeWidth: 2, Opacity: 1},
		{ID: "b", Type: d2target.ShapeRectangle, Pos: d2target.Point{X: 200}, Width: 20, Height: 20, Fill: "#fff", Stroke: "#000", StrokeWidth: 2, Opacity: 1},
	}
	diagram.Connections = []d2target.Connection{{
		ID: "a-b", Src: "a", Dst: "b",
		Route:       []*geo.Point{{X: 20, Y: 10}, {X: 200, Y: 10}},
		SrcArrow:    d2target.NoArrowhead,
		DstArrow:    d2target.NoArrowhead,
		Stroke:      "#000",
		StrokeWidth: 2,
		Opacity:     1,
	}}
	return diagram
}

func paintedEnds(t *testing.T, conn *d2target.Connection) (geo.Point, geo.Point) {
	t.Helper()
	shapes := map[string]d2target.Shape{"a": {StrokeWidth: 2}, "b": {StrokeWidth: 2}}
	src, dst := conn.ArrowheadAdjustments(shapes)
	start := geo.Point{X: conn.Route[0].X + src.X, Y: conn.Route[0].Y + src.Y}
	last := conn.Route[len(conn.Route)-1]
	end := geo.Point{X: last.X + dst.X, Y: last.Y + dst.Y}
	return start, end
}

func pathPoint(t *testing.T, sel *goquery.Selection, first bool) geo.Point {
	t.Helper()
	fields := strings.Fields(sel.AttrOr("d", ""))
	if len(fields) < 3 {
		t.Fatalf("path d = %q", sel.AttrOr("d", ""))
	}
	if !first {
		fields = fields[len(fields)-2:]
	} else {
		// Skip the command letter.
		fields = fields[1:3]
	}
	x, errX := strconv.ParseFloat(fields[0], 64)
	y, errY := strconv.ParseFloat(fields[1], 64)
	if errX != nil || errY != nil {
		t.Fatalf("path point %v: %v %v", fields, errX, errY)
	}
	return geo.Point{X: x, Y: y}
}

func selectionHTML(t *testing.T, sel *goquery.Selection) string {
	t.Helper()
	html, err := goquery.OuterHtml(sel)
	if err != nil {
		t.Fatal(err)
	}
	return html
}
