package routing

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestOVGTightCorridorEscapeBisects20pxGap(t *testing.T) {
	// Center node m sits in the middle of a 3x3 grid of non-overlapping nodes
	// spaced exactly 20px apart (= MinPortClearance). Previously,
	// createPortsConnectionsToBoundaries placed escape points at ±20px, landing
	// directly on the neighbors' walls and trapping m without a free corridor.
	g := layoutgraph.NewGraph()
	m := layoutgraph.NewNode(1, 80, 60)
	m.TopLeft = geo.NewPoint(120, 120) // x=[120,200], y=[120,180]
	top := layoutgraph.NewNode(2, 80, 60)
	top.TopLeft = geo.NewPoint(120, 40) // bottom y=100 (20px gap)
	bottom := layoutgraph.NewNode(3, 80, 60)
	bottom.TopLeft = geo.NewPoint(120, 200) // top y=200 (20px gap)
	left := layoutgraph.NewNode(4, 80, 60)
	left.TopLeft = geo.NewPoint(20, 120) // right x=100 (20px gap)
	right := layoutgraph.NewNode(5, 80, 60)
	right.TopLeft = geo.NewPoint(220, 120) // left x=220 (20px gap)
	tl := layoutgraph.NewNode(6, 80, 60)
	tl.TopLeft = geo.NewPoint(20, 40)
	tr := layoutgraph.NewNode(7, 80, 60)
	tr.TopLeft = geo.NewPoint(220, 40)
	bl := layoutgraph.NewNode(8, 80, 60)
	bl.TopLeft = geo.NewPoint(20, 200)
	br := layoutgraph.NewNode(9, 80, 60)
	br.TopLeft = geo.NewPoint(220, 200)
	ext := layoutgraph.NewNode(10, 80, 60)
	ext.TopLeft = geo.NewPoint(400, 120)
	blockers := []*layoutgraph.Node{top, bottom, left, right, tl, tr, bl, br}
	for _, n := range append([]*layoutgraph.Node{m, ext}, blockers...) {
		g.AddNewNodeToContainer(nil, n)
	}
	edge := g.Connect(m, ext)

	ovg, err := buildOVGFromGraphWithLimits(context.Background(), g, nil, defaultOVGBuildLimits())
	if err != nil {
		t.Fatalf("buildOVG failed: %v", err)
	}
	// Escape points should bisect the 20px corridor at 10px clearance:
	// top y=110, bottom y=190, left x=110, right x=210.
	wantEscape := []*geo.Point{
		geo.NewPoint(160, 110),
		geo.NewPoint(160, 190),
		geo.NewPoint(110, 150),
		geo.NewPoint(210, 150),
	}
	for _, pt := range wantEscape {
		if _, ok := ovg.OccupiedPoints[*pt]; !ok {
			t.Fatalf("expected bisected escape point %v in OVG OccupiedPoints", pt)
		}
	}

	router, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, nil, g.Edges)
	if err != nil {
		t.Fatalf("newOVGEdgeRouter failed: %v", err)
	}
	resp := router.generateRoutes(context.Background(), false)
	if resp.Err != nil {
		t.Fatalf("generateRoutes failed: %v", resp.Err)
	}
	if len(resp.Routes) != 1 || resp.Routes[0].GEdge != edge {
		t.Fatalf("expected 1 routed edge, got %d", len(resp.Routes))
	}
	pts := resp.Routes[0].createSegmentEndpoints()
	if len(pts) < 2 {
		t.Fatalf("expected routed polyline with >=2 points, got %v", pts)
	}
	for _, blocker := range blockers {
		for i := 1; i < len(pts); i++ {
			if blocker.PassesThrough(pts[i-1], pts[i]) {
				t.Fatalf("route %v passes through surrounding blocker %d at %v", pts, blocker.ID, blocker.Box)
			}
		}
	}
}

func TestPortEscapeClearanceCases(t *testing.T) {
	t.Run("spacious gap >= 40px and corner-touching neighbor keep full 20px clearance", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		m := layoutgraph.NewNode(1, 80, 60)
		m.TopLeft = geo.NewPoint(120, 120)
		top := layoutgraph.NewNode(2, 80, 40)
		top.TopLeft = geo.NewPoint(120, 40) // bottom y=80 -> exact 40px gap
		corner := layoutgraph.NewNode(3, 80, 40)
		corner.TopLeft = geo.NewPoint(40, 75) // right x=120 == m.Left
		for _, n := range []*layoutgraph.Node{m, top, corner} {
			g.AddNewNodeToContainer(nil, n)
		}
		ovg := NewOVG([]*layoutgraph.Node{m, top, corner})
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		got, err := portEscapeClearance(ovg.NodesInsideBoundingBox, m, NewOVGNode(geo.NewPoint(160, 120)), geo.Top, guard)
		if err != nil {
			t.Fatal(err)
		}
		if got != layoutgraph.MinPortClearance {
			t.Fatalf("40px gap clearance = %v, want %v", got, layoutgraph.MinPortClearance)
		}
	})

	t.Run("tight 14px gap bisects to 7px", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		m := layoutgraph.NewNode(1, 80, 60)
		m.TopLeft = geo.NewPoint(120, 120)
		right := layoutgraph.NewNode(2, 80, 60)
		right.TopLeft = geo.NewPoint(214, 120) // 14px gap
		for _, n := range []*layoutgraph.Node{m, right} {
			g.AddNewNodeToContainer(nil, n)
		}
		ovg := NewOVG([]*layoutgraph.Node{m, right})
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		got, err := portEscapeClearance(ovg.NodesInsideBoundingBox, m, NewOVGNode(geo.NewPoint(200, 150)), geo.Right, guard)
		if err != nil {
			t.Fatal(err)
		}
		if got != 7.0 {
			t.Fatalf("14px gap clearance = %v, want 7", got)
		}
	})

	t.Run("flush-touching wall at d==0 returns 0 and skips inside-wall escape point", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		m := layoutgraph.NewNode(1, 80, 60)
		m.TopLeft = geo.NewPoint(120, 120)
		flush := layoutgraph.NewNode(2, 80, 60)
		flush.TopLeft = geo.NewPoint(200, 120) // flush against m's right wall (d == 0)
		for _, n := range []*layoutgraph.Node{m, flush} {
			g.AddNewNodeToContainer(nil, n)
		}
		ovg := NewOVG([]*layoutgraph.Node{m, flush})
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		port := ovg.AddNode(NewOVGNode(geo.NewPoint(200, 150)))
		port.addPortOwner(m, geo.Right, true)
		got, err := portEscapeClearance(ovg.NodesInsideBoundingBox, m, port, geo.Right, guard)
		if err != nil {
			t.Fatal(err)
		}
		if got != 0 {
			t.Fatalf("flush-touching clearance = %v, want 0", got)
		}
		if err := ovg.createPortsConnectionsToBoundaries(m, []*OVGNode{port}, geo.NewPoint(0, 0), geo.NewPoint(300, 300), guard); err != nil {
			t.Fatal(err)
		}
		if _, exists := ovg.OccupiedPoints[geo.Point{X: 220, Y: 150}]; exists {
			t.Fatalf("flush-touching wall must not inject inside-wall escape point (220, 150)")
		}
	})

	t.Run("ignores ancestor containers, descendant children, invisible spacers, and behind-port nodes", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		parent := layoutgraph.NewNode(1, 300, 300)
		parent.TopLeft = geo.NewPoint(0, 0)
		parent.SetContainer(true)
		g.AddNewNodeToContainer(nil, parent)
		m := layoutgraph.NewNode(2, 100, 100)
		m.TopLeft = geo.NewPoint(100, 100)
		m.SetContainer(true)
		g.AddNewNodeToContainer(parent, m)
		child := layoutgraph.NewNode(3, 40, 40)
		child.TopLeft = geo.NewPoint(130, 130)
		g.AddNewNodeToContainer(m, child)
		inv := layoutgraph.NewNode(4, 100, 40)
		inv.TopLeft = geo.NewPoint(100, 205) // 5px below m, but invisible
		inv.IsInvisible = true
		g.AddNewNodeToContainer(parent, inv)
		behind := layoutgraph.NewNode(5, 100, 40)
		behind.TopLeft = geo.NewPoint(100, 50) // behind bottom port (d < 0)
		g.AddNewNodeToContainer(parent, behind)

		ovg := NewOVG([]*layoutgraph.Node{parent, m, child, inv, behind})
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		got, err := portEscapeClearance(ovg.NodesInsideBoundingBox, m, NewOVGNode(geo.NewPoint(150, 200)), geo.Bottom, guard)
		if err != nil {
			t.Fatal(err)
		}
		if got != layoutgraph.MinPortClearance {
			t.Fatalf("clearance ignoring ancestor/descendant/invisible/behind = %v, want %v", got, layoutgraph.MinPortClearance)
		}
	})
}

func TestOVGSearchForbidsNonTargetNodeCenterTraversal(t *testing.T) {
	// Construct an OVG directly where the only connection between source a and
	// target b goes through an unrelated node c's center. Verify that routing
	// succeeds when c's center is NOT marked IsNodeCenter (control: invisible
	// node), and strictly fails with "path not found" when IsNodeCenter is true.
	runCase := func(midIsNodeCenter bool) GenerateRouteResponse {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 60, 60)
		b := layoutgraph.NewNode(2, 60, 60)
		c := layoutgraph.NewNode(3, 60, 60)
		a.TopLeft = geo.NewPoint(0, 0)
		c.TopLeft = geo.NewPoint(100, 0)
		b.TopLeft = geo.NewPoint(200, 0)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(nil, n)
		}
		edge := g.Connect(a, b)

		ovg := NewOVG([]*layoutgraph.Node{a, b, c})
		srcCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(30, 30)))
		srcCenter.IsNodeCenter = true
		srcPort := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 30)))
		srcPort.addPortOwner(a, geo.Right, true)

		midPortL := ovg.AddNode(NewOVGNode(geo.NewPoint(100, 30)))
		midPortL.addPortOwner(c, geo.Left, true)
		midCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(130, 30)))
		midCenter.IsNodeCenter = midIsNodeCenter
		midPortR := ovg.AddNode(NewOVGNode(geo.NewPoint(160, 30)))
		midPortR.addPortOwner(c, geo.Right, true)

		dstPort := ovg.AddNode(NewOVGNode(geo.NewPoint(200, 30)))
		dstPort.addPortOwner(b, geo.Left, true)
		dstCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(230, 30)))
		dstCenter.IsNodeCenter = true

		ovg.Centers[a] = srcCenter
		ovg.Centers[b] = dstCenter
		ovg.Centers[c] = midCenter
		ovg.Ports[a] = []*OVGNode{srcPort}
		ovg.Ports[b] = []*OVGNode{dstPort}
		ovg.Ports[c] = []*OVGNode{midPortL, midPortR}

		ovg.Connect(srcCenter, srcPort)
		ovg.Connect(srcPort, midPortL)
		ovg.Connect(midPortL, midCenter)
		ovg.Connect(midCenter, midPortR)
		ovg.Connect(midPortR, dstPort)
		ovg.Connect(dstPort, dstCenter)
		for i, n := range ovg.Nodes {
			n.Index = i
		}

		router, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, nil, []*layoutgraph.Edge{edge})
		if err != nil {
			t.Fatalf("newOVGEdgeRouter failed: %v", err)
		}
		return router.generateRoutes(context.Background(), false)
	}

	// Control: when midCenter is not a visible node center (e.g. invisible node),
	// the hand-built OVG routes cleanly through it.
	ctrl := runCase(false)
	if ctrl.Err != nil || len(ctrl.Routes) != 1 {
		t.Fatalf("control with IsNodeCenter=false expected 1 route, got err=%v routes=%d", ctrl.Err, len(ctrl.Routes))
	}
	passedMid := false
	for _, n := range ctrl.Routes[0].OVGNodes {
		if n.Point.X == 130 && n.Point.Y == 30 {
			passedMid = true
			break
		}
	}
	if !passedMid {
		t.Fatalf("control route did not traverse midCenter (130,30): %v", ctrl.Routes[0].OVGNodes)
	}

	// With IsNodeCenter=true, Dijkstra must strictly refuse midCenter and report path not found.
	resp := runCase(true)
	if resp.Err == nil || !strings.Contains(resp.Err.Error(), "path not found") {
		t.Fatalf("expected 'path not found' error when only path crosses non-target IsNodeCenter, got err=%v routes=%d", resp.Err, len(resp.Routes))
	}
	if len(resp.Routes) != 0 {
		t.Fatalf("expected 0 routes when path crosses non-target IsNodeCenter, got %d", len(resp.Routes))
	}
}
