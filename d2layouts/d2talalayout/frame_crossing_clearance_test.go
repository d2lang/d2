package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestFrameClearWallCrossing(t *testing.T) {
	t.Parallel()
	// The top wall precedes the route in frameGeometry. The left wall
	// follows it. Check both orders of the pair.
	for _, top := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		f := paddingFrame(g, nil, 0, 0, 200, 200)
		point := func(a, b float64) *geo.Point {
			if top {
				return geo.NewPoint(b, a)
			}
			return geo.NewPoint(a, b)
		}
		from, to := point(-160, 30), point(100, 30)
		a := paddingFrame(g, nil, from.X, from.Y, 40, 40)
		b := paddingFrame(g, f, to.X, to.Y, 40, 40)
		e := g.Connect(a, b)
		route := func(bend float64) geo.Route {
			return geo.Route{point(-120, 50), point(bend, 50), point(bend, 90), point(60, 90), point(60, 50), point(100, 50)}
		}
		e.Points = route(-30)
		before, k := frameGeometry(g)
		e.Points = route(-60)
		if !frameClear(g, before, k) {
			t.Fatalf("top=%v: rejected increased bend clearance", top)
		}
		e.Points = route(-5)
		if frameClear(g, before, k) {
			t.Fatalf("top=%v: allowed bend against wall", top)
		}
		e.Points = route(40)
		if frameClear(g, before, k) {
			t.Fatalf("top=%v: allowed crossing to move to another segment", top)
		}
	}
}
