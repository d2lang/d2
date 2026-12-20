package label

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestRouteLabelPositions(t *testing.T) {
	route := geo.Route{geo.NewPoint(0, 0), geo.NewPoint(100, 0), geo.NewPoint(100, 100)}
	for _, tc := range []struct {
		pos     Position
		at      float64
		segment int
		x, y    float64
	}{
		{OutsideTopLeft, .98, 0, 40, -16},
		{UnlockedMiddle, .25, 0, 40, -5},
		{UnlockedBottom, .5, 0, 90, 6},
		{UnlockedTop, .75, 1, 106, 45},
		{InsideMiddleRight, .13, 1, 90, 45},
		{OutsideBottomRight, .10, 1, 74, 45},
	} {
		point, i := tc.pos.GetPointOnRoute(route, 2, tc.at, 20, 10)
		if point == nil || i != tc.segment || point.X != tc.x || point.Y != tc.y {
			t.Errorf("%s gave %v on segment %d, want (%g, %g) on segment %d", tc.pos, point, i, tc.x, tc.y, tc.segment)
		}
	}
	if *route[0] != (geo.Point{}) || *route[1] != (geo.Point{X: 100}) || *route[2] != (geo.Point{X: 100, Y: 100}) {
		t.Errorf("label trials changed the route to %s", geo.Points(route).ToString())
	}
}

// Both offsets lie at a pixel boundary. The first is sensitive to
// rounding the offset and the second to rounding the segment length.
func TestRouteLabelPixel(t *testing.T) {
	for _, tc := range []struct {
		route                 geo.Route
		stroke, width, height float64
		want                  geo.Point
	}{
		{geo.Route{
			geo.NewPoint(54486.149401105926, 70160.78689656939),
			geo.NewPoint(54126.149401105926, 70442.78689656939),
		}, 3, 221, 83, geo.Point{X: 54304, Y: 70082}},
		{geo.Route{
			geo.NewPoint(65542.4147351914, 38167.9216777377),
			geo.NewPoint(65023.0677351914, 38717.3146777377),
		}, 1, 286, 47, geo.Point{X: 65291, Y: 38125}},
	} {
		p, _ := UnlockedBottom.GetPointOnRoute(tc.route, tc.stroke, 0, tc.width, tc.height)
		if p == nil || *p != tc.want {
			t.Errorf("label at %v, want %v", p, tc.want)
		}
	}
}

func TestOutsideCorners(t *testing.T) {
	box := geo.NewBox(geo.NewPoint(100, 50), 10, 8)
	for _, tc := range []struct {
		position, mirrored, transposed Position
		x, y                           float64
	}{
		{OutsideCornerNW, OutsideCornerSE, OutsideCornerNW, 65, 33},
		{OutsideCornerNE, OutsideCornerSW, OutsideCornerSW, 115, 33},
		{OutsideCornerSE, OutsideCornerNW, OutsideCornerSE, 115, 63},
		{OutsideCornerSW, OutsideCornerNE, OutsideCornerNE, 65, 63},
	} {
		t.Run(tc.position.String(), func(t *testing.T) {
			p := FromString(tc.position.String())
			if p != tc.position || !p.IsOutside() || !p.IsShapePosition() || p.IsEdgePosition() {
				t.Fatalf("invalid outside shape position %v", p)
			}
			if p.Mirrored() != tc.mirrored || p.Transposed() != tc.transposed {
				t.Errorf("got mirror %v and transpose %v", p.Mirrored(), p.Transposed())
			}
			if pt := p.GetPointOnBox(box, 5, 30, 12); pt.X != tc.x || pt.Y != tc.y {
				t.Errorf("top left = %v, want (%v, %v)", pt, tc.x, tc.y)
			}
		})
	}
}
