package routing

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// The longer route goes through the gap between the siblings and returns
// to the back of its target. The pair can instead leave the hub together
// from two distinct points on the outline.
func TestSiblingFanFromOutline(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Bottom, geo.Left, geo.Top} {
		for _, kind := range []string{shape.QUEUE_TYPE, shape.OVAL_TYPE} {
			for _, mode := range []string{"clear", "blocked", "explicit", "join", "clean elbows"} {
				t.Run(dir.ToString()+"/"+kind+"/"+mode, func(t *testing.T) {
					g, add := corridorFixture()
					box := func(x, y, w, h float64) *layoutgraph.Node {
						p := fromFlowCoordinates([]geo.Point{{X: x, Y: y}, {X: x + w, Y: y + h}}, dir, false)
						return add(min(p[0].X, p[1].X), min(p[0].Y, p[1].Y), math.Abs(p[1].X-p[0].X), math.Abs(p[1].Y-p[0].Y))
					}
					hub := box(0, 80, 120, 80)
					hub.SetShape(kind)
					if mode == "blocked" {
						box(142, 94, 20, 12)
					}
					var originals [][]*geo.Point
					for i, y := range []float64{40, 200} {
						peer := box(240, y-24, 64, 48)
						a, b := hub, peer
						if i == 1 {
							a, b = b, a
						}
						e := g.Connect(a, b)
						if (i == 0) != (mode == "join") {
							e.TargetArrowhead = layoutgraph.TriangleArrowhead
						} else {
							e.SourceArrowhead = layoutgraph.TriangleArrowhead
						}
						e.KeepExplicit = mode == "explicit" && i == 0
						route := []geo.Point{{X: 120, Y: 120}, {X: 180, Y: 120}, {X: 180, Y: y}, {X: 240, Y: y}}
						if i == 1 {
							route = []geo.Point{{X: 120, Y: 120}, {X: 360, Y: 120}, {X: 360, Y: y}, {X: 304, Y: y}}
						}
						if mode == "clean elbows" {
							route = []geo.Point{{X: 60, Y: 80 + 80*float64(i)}, {X: 60, Y: y}, {X: 240, Y: y}}
						}
						e.Points = fromFlowCoordinates(route, dir, i == 1)
						traceToShapeBorder(e)
						originals = append(originals, slices.Clone(e.Points))
					}
					if err := RefineSiblingFans(t.Context(), g, nil); err != nil {
						t.Fatal(err)
					}
					for i, e := range g.Edges {
						if mode != "clear" {
							if !slices.Equal(originals[i], e.Points) {
								t.Fatalf("changed branch %d: %v", i, e.Points)
							}
							continue
						}
						peer := hub.Adjacent(e)
						if tip, next := fanEndpoint(e, peer); fanFace(peer, tip, next) != dir.GetOpposite() {
							t.Fatalf("did not use facing side of %d: %v", i, e.Points)
						}
						p, q := fanEndpoint(e, hub)
						hit, ok := shape.TraceBorderHit(hub.Shape.Shape, p, q)
						if !ok || *hit != *p || !shortcutOrthogonal(e.Points) {
							t.Fatalf("bad outline port %v, want %v", p, hit)
						}
						other, _ := fanEndpoint(g.Edges[1-i], hub)
						if *other == *p {
							t.Fatal("branches still share an exit")
						}
					}
				})
			}
		}
	}
}
