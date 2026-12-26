package hierarchy

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A straight line that would pass through a shape follows the route the
// layout gave its connection, with rounded corners and the same ends, even
// where it would cross no other connection. The line here also leaves tall
// almost along its side, which sends it along the route too;
// TestNonOrthogonalCurveThroughShapesFollowsItsRoute tests passing through
// shapes alone.
func TestNonOrthogonalCurveFollowsRouteAroundShape(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	tall := layoutgraph.NewNode(1, 60, 100)
	low := layoutgraph.NewNode(2, 60, 20)
	wall := layoutgraph.NewNode(3, 40, 40)
	for _, n := range []*layoutgraph.Node{tall, low, wall} {
		g.AddNewNodeToContainer(nil, n)
	}
	// low starts above the bottom of tall, so no curve runs down from one to
	// the other, and the straight line between them cuts through wall.
	tall.TopLeft = geo.NewPoint(0, 0)
	low.TopLeft = geo.NewPoint(200, 90)
	wall.TopLeft = geo.NewPoint(110, 70)
	e := g.Connect(tall, low)
	e.Points = []*geo.Point{geo.NewPoint(30, 100), geo.NewPoint(30, 140), geo.NewPoint(230, 140), geo.NewPoint(230, 110)}

	RouteNonOrthogonalSubgraphEdges(g, []*layoutgraph.Edge{e}, geo.Bottom)

	if !e.IsCurve {
		t.Fatalf("not curved: %v", e.Points)
	}
	if first, last := e.Points[0], e.Points[len(e.Points)-1]; *first != (geo.Point{X: 30, Y: 100}) || *last != (geo.Point{X: 230, Y: 110}) {
		t.Fatalf("runs from %v to %v, want the route's ends (30, 100) and (230, 110)", *first, *last)
	}
	for _, p := range sampleRoute(e.Points, true) {
		if p.X > 111 && p.X < 149 && p.Y > 71 && p.Y < 109 {
			t.Fatalf("passes through the wall at (%.1f, %.1f): %v", p.X, p.Y, e.Points)
		}
	}
}

// A curve that would meet a shape almost along its side follows the route the
// layout gave its connection, where the route crosses no more connections.
func TestNonOrthogonalCurveFollowsRouteRatherThanMeetShapeAlongItsSide(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	tall := layoutgraph.NewNode(1, 60, 100)
	low := layoutgraph.NewNode(2, 60, 20)
	for _, n := range []*layoutgraph.Node{tall, low} {
		g.AddNewNodeToContainer(nil, n)
	}
	// low starts above the bottom of tall, so no curve runs down from one to
	// the other: the straight line between them leaves the bottom of tall at
	// about 3 degrees, and nothing else is in its way.
	tall.TopLeft = geo.NewPoint(0, 0)
	low.TopLeft = geo.NewPoint(200, 90)
	e := g.Connect(tall, low)
	e.Points = []*geo.Point{geo.NewPoint(30, 100), geo.NewPoint(30, 140), geo.NewPoint(230, 140), geo.NewPoint(230, 110)}

	RouteNonOrthogonalSubgraphEdges(g, []*layoutgraph.Edge{e}, geo.Bottom)

	if !e.IsCurve || len(e.Points) <= 4 {
		t.Fatalf("not a rounded copy of its route: %v", e.Points)
	}
	if first, last := e.Points[0], e.Points[len(e.Points)-1]; *first != (geo.Point{X: 30, Y: 100}) || *last != (geo.Point{X: 230, Y: 110}) {
		t.Fatalf("runs from %v to %v, want the route's ends (30, 100) and (230, 110)", *first, *last)
	}
	below := false
	for _, p := range sampleRoute(e.Points, e.IsCurve) {
		below = below || p.Y > 130
	}
	if !below {
		t.Fatalf("does not follow its route down to y = 140: %v", e.Points)
	}
}

func inBox(p geo.Point, x0, y0, x1, y1 float64) bool {
	return p.X > x0 && p.X < x1 && p.Y > y0 && p.Y < y1
}

// Next to a container, no curve runs down from a small shape near its top, and
// halfway between the centers of a wide one and its neighbor is inside it.
func TestNonOrthogonalCurveBesideContainerJoinsFacingSides(t *testing.T) {
	for _, tc := range []struct {
		width, y float64
		edges    int
	}{{100, 15, 1}, {300, 140, 2}} {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Bottom
		box := layoutgraph.NewNode(1, tc.width, 300)
		small := layoutgraph.NewNode(2, 60, 20)
		g.AddNewNodeToContainer(nil, box)
		g.AddNewNodeToContainer(nil, small)
		box.TopLeft = geo.NewPoint(0, 0)
		small.TopLeft = geo.NewPoint(tc.width+30, tc.y)
		for i := range tc.edges {
			y := tc.y + 5 + 10*float64(i)
			g.Connect(small, box).Points = []*geo.Point{geo.NewPoint(tc.width+30, y), geo.NewPoint(tc.width, y)}
		}

		RouteNonOrthogonalSubgraphEdges(g, g.Edges, geo.Bottom)

		for _, e := range g.Edges {
			for _, p := range sampleRoute(e.Points, e.IsCurve) {
				if p.X < tc.width || p.X > tc.width+30 {
					t.Fatalf("runs through its own shapes at (%.1f, %.1f): %v", p.X, p.Y, e.Points)
				}
			}
		}
	}
}

// A curve that crosses another connection follows its route instead only if
// the route passes through no more shapes than the curve.
func TestNonOrthogonalCurveKeepsClearOfShapesOnItsRoute(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	a := layoutgraph.NewNode(1, 60, 40)
	b := layoutgraph.NewNode(2, 60, 40)
	c := layoutgraph.NewNode(3, 20, 20)
	d := layoutgraph.NewNode(4, 20, 20)
	block := layoutgraph.NewNode(5, 30, 14)
	for _, n := range []*layoutgraph.Node{a, b, c, d, block} {
		g.AddNewNodeToContainer(nil, n)
	}
	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(200, 200)
	c.TopLeft = geo.NewPoint(600, 0)
	d.TopLeft = geo.NewPoint(600, 400)
	// block sits on the middle run of the route, right of where the curve
	// crosses that run.
	block.TopLeft = geo.NewPoint(180, 113)
	e := g.Connect(a, b)
	e.Points = []*geo.Point{geo.NewPoint(30, 40), geo.NewPoint(30, 120), geo.NewPoint(230, 120), geo.NewPoint(230, 200)}
	// The other connection crosses the curve below that run, not the route.
	other := g.Connect(c, d)
	other.Points = []*geo.Point{geo.NewPoint(110, 132), geo.NewPoint(150, 132)}

	RouteNonOrthogonalSubgraphEdges(g, []*layoutgraph.Edge{e}, geo.Bottom)

	for _, p := range sampleRoute(e.Points, e.IsCurve) {
		if inBox(p, 181, 114, 209, 126) {
			t.Fatalf("passes through block at (%.1f, %.1f): %v", p.X, p.Y, e.Points)
		}
	}
}

// archFixture returns a connection between two shapes side by side with a
// third between them, so that its curve arches below them, through the shapes
// in under, while its route runs above them. A pin, if given, sits inside the
// route's first corner, at (20, -60), clear of the route itself.
func archFixture(pin bool, under ...[4]float64) (*layoutgraph.Graph, *layoutgraph.Edge) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	a := layoutgraph.NewNode(1, 40, 40)
	b := layoutgraph.NewNode(2, 40, 40)
	mid := layoutgraph.NewNode(3, 40, 40)
	nodes := []*layoutgraph.Node{a, b, mid}
	a.TopLeft, b.TopLeft, mid.TopLeft = geo.NewPoint(0, 0), geo.NewPoint(200, 0), geo.NewPoint(100, 0)
	for i, u := range under {
		n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), u[2], u[3])
		n.TopLeft = geo.NewPoint(u[0], u[1])
		nodes = append(nodes, n)
	}
	if pin {
		n := layoutgraph.NewNode(9, 6, 6)
		n.TopLeft = geo.NewPoint(21.5, -58.5)
		nodes = append(nodes, n)
	}
	for _, n := range nodes {
		g.AddNewNodeToContainer(nil, n)
	}
	e := g.Connect(a, b)
	e.Points = []*geo.Point{geo.NewPoint(20, 0), geo.NewPoint(20, -60), geo.NewPoint(220, -60), geo.NewPoint(220, 0)}
	return g, e
}

// throughShapes lists the shapes of g other than e's ends that e passes through.
func throughShapes(g *layoutgraph.Graph, e *layoutgraph.Edge) []string {
	var out []string
	for _, n := range g.Nodes {
		if n == e.From || n == e.To {
			continue
		}
		for _, p := range sampleRoute(e.Points, e.IsCurve) {
			if inBox(p, n.TopLeft.X+0.5, n.TopLeft.Y+0.5, n.TopLeft.X+n.Width-0.5, n.TopLeft.Y+n.Height-0.5) {
				out = append(out, fmt.Sprintf("%d at (%.1f, %.1f)", n.ID, p.X, p.Y))
				break
			}
		}
	}
	return out
}

// A curve that passes through more shapes than its connection's route follows
// the route, though it crosses nothing and meets its shapes square.
func TestNonOrthogonalCurveThroughShapesFollowsItsRoute(t *testing.T) {
	g, e := archFixture(false, [4]float64{60, 45, 30, 25}, [4]float64{150, 45, 30, 25})
	RouteNonOrthogonalSubgraphEdges(g, []*layoutgraph.Edge{e}, geo.Bottom)
	if hit := throughShapes(g, e); len(hit) > 0 {
		t.Fatalf("passes through %v: %v", hit, e.Points)
	}
}

// A followed route's corner is rounded only as far as the rounding meets no
// shape the corner itself misses.
func TestNonOrthogonalRouteCornersRoundClearOfShapes(t *testing.T) {
	g, e := archFixture(true, [4]float64{60, 45, 30, 25}, [4]float64{150, 45, 30, 25})
	RouteNonOrthogonalSubgraphEdges(g, []*layoutgraph.Edge{e}, geo.Bottom)
	if hit := throughShapes(g, e); len(hit) > 0 {
		t.Fatalf("passes through %v: %v", hit, e.Points)
	}
	if !e.IsCurve || len(e.Points) < 7 {
		t.Fatalf("does not follow its route with rounded corners: %v", e.Points)
	}
}

// portOnFace places the port of one connection from a shape centered over at
// on the 60-px top face of a shape below, where another connection ends at
// kept.
func portOnFace(at, kept float64) float64 {
	g := layoutgraph.NewGraph()
	dst := layoutgraph.NewNode(1, 60, 40)
	src := layoutgraph.NewNode(2, 40, 40)
	g.AddNewNodeToContainer(nil, dst)
	g.AddNewNodeToContainer(nil, src)
	dst.TopLeft = geo.NewPoint(0, 200)
	src.TopLeft = geo.NewPoint(at-20, 0)
	e := g.Connect(src, dst)
	specs := []denseCrossSpec{{edge: e, topN: src, botN: dst}}
	spreadCrossFacePorts(specs, false, map[denseNodeFaceKey][]float64{{dst, false}: {kept}})
	return specs[0].botCross
}

// A port goes in the gap between other connections' ends on the side its
// connection comes from, so that it crosses none of them.
func TestNonOrthogonalPortsTakeTheGapTowardTheirConnection(t *testing.T) {
	if p := portOnFace(-300, 25); p >= 25 {
		t.Errorf("coming from the left, the port is at %.1f, right of the other end at 25", p)
	}
	if p := portOnFace(300, 25); p <= 25 {
		t.Errorf("coming from the right, the port is at %.1f, left of the other end at 25", p)
	}
}

// A gap too narrow for a port takes none while another gap has room.
func TestNonOrthogonalPortsLeaveRoomAroundOtherEnds(t *testing.T) {
	if p := portOnFace(-300, 10); math.Abs(p-10) < minTakenPortGap {
		t.Errorf("the port is at %.1f, within %.0f px of the other end at 10", p, minTakenPortGap)
	}
}
