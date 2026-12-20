package d2target

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestNearestPaintedSegment(t *testing.T) {
	for _, tc := range []struct {
		name   string
		route  geo.Route
		curve  bool
		radius float64
	}{
		{"empty shaft", geo.Route{{X: 3}, {X: 3}}, false, 0},
		{"straight", geo.Route{{}, {X: 200}}, false, 0},
		{"tied corner", geo.Route{{}, {X: 80}, {X: 80, Y: 80}}, false, 0},
		{"repeated corner", geo.Route{{}, {X: 80}, {X: 80}, {Y: 80}}, false, 16},
		{"short segment", geo.Route{{}, {X: 80}, {X: 80, Y: 4}, {X: 120, Y: 4}}, false, 12},
		{"cubic", geo.Route{{}, {X: 32, Y: 90}, {X: 15, Y: -60}, {X: 100}}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := BaseConnection()
			c.Route, c.IsCurve, c.BorderRadius = tc.route, tc.curve, tc.radius
			path := c.EndpointMotionPath(0, 0)
			for _, center := range []geo.Point{{X: 80}, {X: 70, Y: 10}, {X: 30, Y: -12}, {X: 114, Y: 10}} {
				var a, b geo.Point
				distance := math.Inf(1)
				for i := 1; i < len(path.Points); i++ {
					p, q := path.Points[i-1], path.Points[i]
					if d := center.DistanceToLine(&p, &q); d < distance {
						a, b, distance = p, q, d
					}
				}
				x, y, d, ok := c.nearestPaintedSegment(center)
				if ok != (path.Length() != 0) || a != x || b != y || d != distance {
					t.Errorf("center %v: got %v -> %v at %g (%t), want %v -> %v at %g", center, x, y, d, ok, a, b, distance)
				}
			}
		})
	}
}

func BenchmarkEndpointLabelLane(b *testing.B) {
	c := BaseConnection()
	c.Route = geo.Route{{}, {X: 80}, {X: 80, Y: 4}, {X: 144, Y: 4}, {X: 144, Y: 128}}
	c.Label, c.LabelWidth, c.LabelHeight = "caption", 60, 20
	c.LabelPosition = "OUTSIDE_TOP_CENTER"
	c.SrcLabel = &Text{LabelWidth: 16, LabelHeight: 12}
	b.ReportAllocs()
	for b.Loop() {
		c.EndpointLabelLane()
	}
}
