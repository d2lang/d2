package d2grid

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// A cell's side can sit at half a pixel, with the port rounded to the next
// whole one. A gap that opens between the two has to move both.
func TestGridCaptionGapKeepsPorts(t *testing.T) {
	for _, tc := range []struct {
		name       string
		x, y       captionGaps
		port, bend geo.Point
	}{
		{"left", captionGaps{{100.25, 12}}, nil, geo.Point{X: 100, Y: 130}, geo.Point{X: 60, Y: 130}},
		{"right", captionGaps{{180.75, 12}}, nil, geo.Point{X: 181, Y: 130}, geo.Point{X: 220, Y: 130}},
		{"top", nil, captionGaps{{100.25, 12}}, geo.Point{X: 140, Y: 100}, geo.Point{X: 140, Y: 60}},
		{"bottom", nil, captionGaps{{160.75, 12}}, geo.Point{X: 140, Y: 161}, geo.Point{X: 140, Y: 200}},
	} {
		for _, incoming := range []bool{false, true} {
			a := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(100.5, 100.5), 80, 60)}
			b := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(400, 400), 80, 60)}
			e := &d2graph.Edge{Src: a, Dst: b, Route: geo.Route{&tc.port, &tc.bend, geo.NewPoint(400, 430)}}
			if incoming {
				e.Src, e.Dst = b, a
				slices.Reverse(e.Route)
			}
			p := &Placement{gd: &gridDiagram{objects: []*d2graph.Object{a, b}}, direct: []*d2graph.Edge{e}}
			p.applyCaptionGaps(tc.x, tc.y)
			port, bend := e.Route[0], e.Route[1]
			if incoming {
				port = e.Route[2]
			}
			c := a.Box.Center()
			if off := max(math.Abs(port.X-c.X)-a.Width/2, math.Abs(port.Y-c.Y)-a.Height/2); math.Abs(off) > .5 {
				t.Errorf("%s, incoming %v: port %v is %g pixels off the cell", tc.name, incoming, *port, off)
			}
			if port.X != bend.X && port.Y != bend.Y {
				t.Errorf("%s, incoming %v: leg from %v to %v is no longer straight", tc.name, incoming, *port, *bend)
			}
		}
	}
}
