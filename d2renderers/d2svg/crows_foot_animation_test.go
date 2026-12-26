package d2svg_test

import (
	"math"
	"regexp"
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

// The dashes run toward the arrowheads, also when a connection ends on another
// one and its circle is painted there as a junction.
func TestAnimatedJunctionKeepsItsDirection(t *testing.T) {
	for _, tc := range []struct {
		src, dst d2target.Arrowhead
		flow     string
	}{
		{d2target.NoArrowhead, d2target.CircleArrowhead, ">"},
		{d2target.NoArrowhead, d2target.FilledCircleArrowhead, ">"},
		{d2target.CircleArrowhead, d2target.NoArrowhead, "<"},
		{d2target.CircleArrowhead, d2target.CircleArrowhead, "<>"},
		{d2target.CircleArrowhead, d2target.TriangleArrowhead, "<>"},
		{d2target.NoArrowhead, d2target.NoArrowhead, "<>"},
	} {
		for _, joinSrc := range []bool{false, true} {
			for _, sketch := range []bool{false, true} {
				diagram := straightDiagram()
				conn := diagram.Connections[0]
				conn.ID, conn.Animated, conn.SrcArrow, conn.DstArrow = "branch", true, tc.src, tc.dst
				other := tc.src
				if joinSrc {
					conn.Src, conn.SrcIsConnection, other = "a-b", true, tc.dst
				} else {
					conn.Dst, conn.DstIsConnection = "a-b", true
				}
				if !conn.CenteredJunction(!joinSrc) {
					continue
				}
				diagram.Connections = append(diagram.Connections, conn)
				doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{Sketch: &sketch})
				flow := ""
				doc.Find("path.animated-connection").Each(func(_ int, sel *goquery.Selection) {
					style := sel.AttrOr("style", "")
					if strings.Contains(style, "direction: reverse") || !strings.Contains(style, "stroke-dashoffset:-") {
						flow += "<"
					} else {
						flow += ">"
					}
				})
				if flow != tc.flow {
					t.Errorf("%s to %s, joined at the source %t, sketch %t: dashes run %s, want %s", tc.src, tc.dst, joinSrc, sketch, flow, tc.flow)
				}
				if other == d2target.NoArrowhead && doc.Find(`marker, mask[id*="-ha"], path.connection[transform]`).Length() != 0 {
					t.Errorf("%s to %s, joined at the source %t, sketch %t: an arrowhead covers the junction", tc.src, tc.dst, joinSrc, sketch)
				}
			}
		}
	}
}

func TestSketchAnimatedCrowsFootStopsOutsideRearBar(t *testing.T) {
	for _, arrow := range []d2target.Arrowhead{
		d2target.CfOne, d2target.CfMany, d2target.CfOneRequired, d2target.CfManyRequired,
	} {
		t.Run(string(arrow), func(t *testing.T) {
			diagram := straightDiagram()
			conn := &diagram.Connections[0]
			conn.Animated = true
			conn.StrokeWidth = 2
			conn.DstArrow = arrow
			doc := renderCrossingSVG(t, diagram, &d2svg.RenderOpts{Sketch: go2.Pointer(true)})
			animated := doc.Find("path.animated-connection")
			if animated.Length() != 1 {
				t.Fatalf("sketch animated shafts = %d, want 1", animated.Length())
			}
			// Measure the rendered arrowhead. Its rearmost centerline point is
			// independent of the trim helper, which previously stopped 9.4px
			// short and let the dash cross both bars of cf-one-required.
			rear := math.Inf(1)
			doc.Find("path.connection[transform]").Each(func(_ int, sel *goquery.Selection) {
				d := sel.AttrOr("d", "")
				if d == "" {
					return
				}
				pts := transformPath(t, d, sel.AttrOr("transform", ""))
				for _, p := range pts {
					if p.X < rear {
						rear = p.X
					}
				}
			})
			if math.IsInf(rear, 0) {
				t.Fatal("sketch arrowhead has no geometry to measure")
			}
			// The dash cap is another half stroke past its endpoint. Stopping
			// a full stroke short of the rear centerline keeps that cap outside
			// the bar or circle.
			dashEnd := pathPoint(t, animated, false)
			outside := rear - conn.StrokeWidth
			if dashEnd.X > outside+0.05 {
				t.Fatalf("dash ends at x=%v, rear centerline x=%v; want the endpoint at or before %v", dashEnd.X, rear, outside)
			}
		})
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

var (
	svgNumberRE    = regexp.MustCompile(`[-+]?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?`)
	svgTranslateRE = regexp.MustCompile(`translate\(\s*([-+0-9.eE]+)\s+([-+0-9.eE]+)\s*\)`)
	svgRotateRE    = regexp.MustCompile(`rotate\(\s*([-+0-9.eE]+)`)
)

func transformPath(t *testing.T, d, transform string) []geo.Point {
	t.Helper()
	tx, ty, deg := 0.0, 0.0, 0.0
	if m := svgTranslateRE.FindStringSubmatch(transform); len(m) == 3 {
		tx, ty = mustFloat(t, m[1]), mustFloat(t, m[2])
	}
	if m := svgRotateRE.FindStringSubmatch(transform); len(m) == 2 {
		deg = mustFloat(t, m[1])
	}
	rad := deg * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	local := pathCoords(t, d)
	out := make([]geo.Point, len(local))
	for i, p := range local {
		out[i] = geo.Point{X: tx + p.X*cos - p.Y*sin, Y: ty + p.X*sin + p.Y*cos}
	}
	return out
}

func pathCoords(t *testing.T, d string) []geo.Point {
	t.Helper()
	var pts []geo.Point
	nums := svgNumberRE.FindAllString(d, -1)
	for i := 0; i+1 < len(nums); i += 2 {
		pts = append(pts, geo.Point{X: mustFloat(t, nums[i]), Y: mustFloat(t, nums[i+1])})
	}
	if len(pts) == 0 {
		t.Fatalf("path %q has no coordinates", d)
	}
	return pts
}

func mustFloat(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func selectionHTML(t *testing.T, sel *goquery.Selection) string {
	t.Helper()
	html, err := goquery.OuterHtml(sel)
	if err != nil {
		t.Fatal(err)
	}
	return html
}
