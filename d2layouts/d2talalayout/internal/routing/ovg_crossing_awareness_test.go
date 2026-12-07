package routing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestOVGCrossingIndexCountsMultipleCrossings(t *testing.T) {
	t.Parallel()

	ovg := NewOVG(nil)
	a := ovg.AddNode(NewOVGNode(geo.NewPoint(0, 50)))
	b := ovg.AddNode(NewOVGNode(geo.NewPoint(200, 50)))
	horiz := ovg.Connect(a, b)

	guard, err := newRouteSearchWorkGuard(context.Background(), Default, maxRouteSearchWorkUnits)
	require.NoError(t, err)
	idx, err := newOVGCrossingIndex(ovg, guard)
	require.NoError(t, err)

	assert.Equal(t, 0, idx.crossingsFor(horiz))
	assert.False(t, idx.isCrossed(horiz))

	for i, x := range []float64{40, 100, 160} {
		seg := NewOVGEdge(NewOVGNode(geo.NewPoint(x, 0)), NewOVGNode(geo.NewPoint(x, 100)))
		require.NoError(t, idx.add(seg, guard))
		assert.Equal(t, i+1, idx.crossingsFor(horiz))
		assert.True(t, idx.isCrossed(horiz))
	}
}

func TestOVGEdgeSetCountIntersectionsUpToLimit(t *testing.T) {
	t.Parallel()

	set := newOvgEdgeSet()
	for _, x := range []float64{20, 40, 60, 80} {
		set.add(&OVGEdge{From: NewOVGNode(geo.NewPoint(x, 0)), To: NewOVGNode(geo.NewPoint(x, 100))})
	}
	query := NewOVGEdge(NewOVGNode(geo.NewPoint(0, 50)), NewOVGNode(geo.NewPoint(100, 50)))

	guard, err := newRouteSearchWorkGuard(context.Background(), Default, maxRouteSearchWorkUnits)
	require.NoError(t, err)

	all, err := set.countIntersectionsGuarded(query, guard)
	require.NoError(t, err)
	assert.Equal(t, 4, all)

	capped, err := set.countIntersectionsUpToGuarded(query, guard, 2)
	require.NoError(t, err)
	assert.Equal(t, 2, capped)

	hit, err := set.intersectsWithGuarded(query, guard)
	require.NoError(t, err)
	assert.True(t, hit)
}

func TestOVGEdgeSetSplitVertexCrossingsAndShareableFanTrunks(t *testing.T) {
	t.Parallel()

	guard, err := newRouteSearchWorkGuard(context.Background(), Default, maxRouteSearchWorkUnits)
	require.NoError(t, err)

	// Real OVG routes are split at grid intersection vertices. A vertical wire along
	// x=50 split at (50, 50) into (50, 0)->(50, 50) and (50, 50)->(50, 100) must
	// count as exactly 1 intersection (not double-counted as 2).
	vSplit := newOvgEdgeSet()
	vSplit.add(&OVGEdge{From: NewOVGNode(geo.NewPoint(50, 0)), To: NewOVGNode(geo.NewPoint(50, 50))})
	vSplit.add(&OVGEdge{From: NewOVGNode(geo.NewPoint(50, 50)), To: NewOVGNode(geo.NewPoint(50, 100))})
	hQuery := NewOVGEdge(NewOVGNode(geo.NewPoint(0, 50)), NewOVGNode(geo.NewPoint(100, 50)))

	interV, err := vSplit.countIntersectionsGuarded(hQuery, guard)
	require.NoError(t, err)
	assert.Equal(t, 1, interV, "expected split vertical wire at grid vertex not to be double-counted")

	// Symmetric case: horizontal wire along y=50 split at (50, 50) crossed by vertical query.
	hSplit := newOvgEdgeSet()
	hSplit.add(&OVGEdge{From: NewOVGNode(geo.NewPoint(0, 50)), To: NewOVGNode(geo.NewPoint(50, 50))})
	hSplit.add(&OVGEdge{From: NewOVGNode(geo.NewPoint(50, 50)), To: NewOVGNode(geo.NewPoint(100, 50))})
	vQuery := NewOVGEdge(NewOVGNode(geo.NewPoint(50, 0)), NewOVGNode(geo.NewPoint(50, 100)))

	interH, err := hSplit.countIntersectionsGuarded(vQuery, guard)
	require.NoError(t, err)
	assert.Equal(t, 1, interH, "expected split horizontal wire at grid vertex not to be double-counted")

	// Control for countPathCrossings: a shareable same-source fan trunk splitting left
	// and right at an interior OVG grid vertex must count as 0 crossings, whereas an
	// unshareable wire split at that same grid vertex must count as exactly 1 crossing.
	g := layoutgraph.NewGraph()
	hub := layoutgraph.NewNode(1, 20, 20)
	hub.TopLeft = geo.NewPoint(40, 0)
	leftDst := layoutgraph.NewNode(2, 20, 20)
	leftDst.TopLeft = geo.NewPoint(0, 100)
	rightDst := layoutgraph.NewNode(3, 20, 20)
	rightDst.TopLeft = geo.NewPoint(80, 100)
	midDst := layoutgraph.NewNode(4, 20, 20)
	midDst.TopLeft = geo.NewPoint(40, 100)
	extL := layoutgraph.NewNode(5, 20, 20)
	extL.TopLeft = geo.NewPoint(-40, 50)
	extR := layoutgraph.NewNode(6, 20, 20)
	extR.TopLeft = geo.NewPoint(120, 50)
	for _, n := range []*layoutgraph.Node{hub, leftDst, rightDst, midDst, extL, extR} {
		g.AddNode(n)
	}
	fanLeft := g.Connect(hub, leftDst)
	fanRight := g.Connect(hub, rightDst)
	fanMid := g.Connect(hub, midDst)
	crossWire := g.Connect(extL, extR)

	ovg := NewOVG(g.Nodes)
	sCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 10)))
	sPort := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 20)))
	mid := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 60)))
	tPort := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 100)))
	tCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 110)))
	lPt := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 60)))
	rPt := ovg.AddNode(NewOVGNode(geo.NewPoint(90, 60)))
	ovg.Connect(sCenter, sPort)
	ovg.Connect(sPort, mid)
	ovg.Connect(mid, tPort)
	ovg.Connect(tPort, tCenter)
	ovg.Connect(lPt, mid)
	ovg.Connect(mid, rPt)
	for i, n := range ovg.Nodes {
		n.Index = i
	}
	candidatePath := []*OVGNode{sCenter, sPort, mid, tPort, tCenter}

	fanRoutes := []*Route{
		{GEdge: fanLeft, OVGNodes: []*OVGNode{sCenter, sPort, mid, lPt, NewOVGNode(geo.NewPoint(10, 110))}},
		{GEdge: fanRight, OVGNodes: []*OVGNode{sCenter, sPort, mid, rPt, NewOVGNode(geo.NewPoint(90, 110))}},
	}
	fanRouter, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, fanRoutes, []*layoutgraph.Edge{fanMid})
	require.NoError(t, err)
	fanCrossings, err := fanRouter.countPathCrossings(fanMid, candidatePath)
	require.NoError(t, err)
	assert.Equal(t, 0, fanCrossings, "expected shareable same-source fan trunk at mid vertex to count as 0 crossings")

	crossRoutes := []*Route{
		{GEdge: crossWire, OVGNodes: []*OVGNode{NewOVGNode(geo.NewPoint(-30, 60)), lPt, mid, rPt, NewOVGNode(geo.NewPoint(130, 60))}},
	}
	crossRouter, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, crossRoutes, []*layoutgraph.Edge{fanMid})
	require.NoError(t, err)
	wireCrossings, err := crossRouter.countPathCrossings(fanMid, candidatePath)
	require.NoError(t, err)
	assert.Equal(t, 1, wireCrossings, "expected unshareable wire split at mid vertex to count as exactly 1 crossing")
}

func TestOVGSearchChargesMultipleOccupiedRoutesAndNonPairwiseUndirected(t *testing.T) {
	t.Parallel()

	t.Run("two unshareable routes at one vertex", func(t *testing.T) {
		run := func(twoRoutes bool) bool {
			g := layoutgraph.NewGraph()
			src := layoutgraph.NewNode(1, 20, 20)
			src.TopLeft = geo.NewPoint(0, 10)
			dst := layoutgraph.NewNode(2, 20, 20)
			dst.TopLeft = geo.NewPoint(140, 10)
			r1a := layoutgraph.NewNode(3, 10, 10)
			r1a.TopLeft = geo.NewPoint(55, -60)
			r1b := layoutgraph.NewNode(4, 10, 10)
			r1b.TopLeft = geo.NewPoint(55, 40)
			r2a := layoutgraph.NewNode(5, 10, 10)
			r2a.TopLeft = geo.NewPoint(75, -60)
			r2b := layoutgraph.NewNode(6, 10, 10)
			r2b.TopLeft = geo.NewPoint(75, 40)
			farA := layoutgraph.NewNode(7, 20, 20)
			farA.TopLeft = geo.NewPoint(0, 500)
			farB := layoutgraph.NewNode(8, 20, 20)
			farB.TopLeft = geo.NewPoint(800, 500)
			for _, n := range []*layoutgraph.Node{src, dst, r1a, r1b, r2a, r2b, farA, farB} {
				g.AddNode(n)
			}
			mainEdge := g.Connect(src, dst)
			e1 := g.Connect(r1a, r1b)
			e2 := g.Connect(r2a, r2b)
			g.Connect(farA, farB)

			ovg := NewOVG(g.Nodes)
			sCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 20)))
			sCenter.IsNodeCenter = true
			ovg.Centers[src] = sCenter
			sRight := ovg.AddNode(NewOVGNode(geo.NewPoint(20, 20)))
			sRight.addPortOwner(src, geo.Right, true)
			sBot := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 30)))
			sBot.addPortOwner(src, geo.Bottom, true)
			ovg.Ports[src] = []*OVGNode{sRight, sBot}
			ovg.Connect(sCenter, sRight)
			ovg.Connect(sCenter, sBot)

			tCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 20)))
			tCenter.IsNodeCenter = true
			ovg.Centers[dst] = tCenter
			tLeft := ovg.AddNode(NewOVGNode(geo.NewPoint(140, 20)))
			tLeft.addPortOwner(dst, geo.Left, true)
			tBot := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 30)))
			tBot.addPortOwner(dst, geo.Bottom, true)
			ovg.Ports[dst] = []*OVGNode{tLeft, tBot}
			ovg.Connect(tCenter, tLeft)
			ovg.Connect(tCenter, tBot)

			u := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 20)))
			ovg.Connect(sRight, u)
			ovg.Connect(u, tLeft)

			lBotL := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 60)))
			lBotR := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 60)))
			ovg.Connect(sBot, lBotL)
			ovg.Connect(lBotL, lBotR)
			ovg.Connect(lBotR, tBot)

			vTop := ovg.AddNode(NewOVGNode(geo.NewPoint(60, -50)))
			vBot := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 40)))
			ovg.Connect(vTop, u)
			ovg.Connect(u, vBot)

			for i, n := range ovg.Nodes {
				n.Index = i
			}

			existing := []*Route{{GEdge: e1, OVGNodes: []*OVGNode{vTop, u, vBot}}}
			if twoRoutes {
				existing = append(existing, &Route{GEdge: e2, OVGNodes: []*OVGNode{vTop, u, vBot}})
			}
			router, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, existing, []*layoutgraph.Edge{mainEdge})
			require.NoError(t, err)
			path, _, err := router.search(context.Background(), mainEdge)
			require.NoError(t, err)
			for _, n := range path {
				if n == lBotL || n == lBotR {
					return true
				}
			}
			return false
		}
		assert.False(t, run(false), "1 occupied route (1.5*turnCost) should keep 0-bend upper track")
		assert.True(t, run(true), "2 unshareable routes at one vertex (3.0*turnCost) should take 2-bend lower track")
	})

	t.Run("non-pairwise undirected conflict still charges at least one crossing", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 20, 20)
		a.TopLeft = geo.NewPoint(0, 10)
		b := layoutgraph.NewNode(2, 20, 20)
		b.TopLeft = geo.NewPoint(140, 10)
		c := layoutgraph.NewNode(3, 10, 10)
		c.TopLeft = geo.NewPoint(55, -60)
		d := layoutgraph.NewNode(4, 10, 10)
		d.TopLeft = geo.NewPoint(55, 40)
		farA := layoutgraph.NewNode(5, 20, 20)
		farA.TopLeft = geo.NewPoint(0, 500)
		farB := layoutgraph.NewNode(6, 20, 20)
		farB.TopLeft = geo.NewPoint(800, 500)
		for _, n := range []*layoutgraph.Node{a, b, c, d, farA, farB} {
			g.AddNode(n)
		}
		ab := g.Connect(a, b)
		ac := g.Connect(a, c)
		bd := g.Connect(b, d)
		for _, e := range []*layoutgraph.Edge{ab, ac, bd} {
			e.SourceArrowhead = layoutgraph.NoArrowhead
			e.TargetArrowhead = layoutgraph.NoArrowhead
		}
		g.Connect(farA, farB)

		ovg := NewOVG(g.Nodes)
		sCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 20)))
		sCenter.IsNodeCenter = true
		ovg.Centers[a] = sCenter
		sRight := ovg.AddNode(NewOVGNode(geo.NewPoint(20, 20)))
		sRight.addPortOwner(a, geo.Right, true)
		sRightOff := ovg.AddNode(NewOVGNode(geo.NewPoint(20, 15)))
		sRightOff.addPortOwner(a, geo.Right, false)
		ovg.Ports[a] = []*OVGNode{sRight, sRightOff}
		ovg.Connect(sCenter, sRight)
		ovg.Connect(sCenter, sRightOff)

		tCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 20)))
		tCenter.IsNodeCenter = true
		ovg.Centers[b] = tCenter
		tLeft := ovg.AddNode(NewOVGNode(geo.NewPoint(140, 20)))
		tLeft.addPortOwner(b, geo.Left, true)
		tLeftOff := ovg.AddNode(NewOVGNode(geo.NewPoint(140, 15)))
		tLeftOff.addPortOwner(b, geo.Left, false)
		ovg.Ports[b] = []*OVGNode{tLeft, tLeftOff}
		ovg.Connect(tCenter, tLeft)
		ovg.Connect(tCenter, tLeftOff)

		u := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 20)))
		ovg.Connect(sRight, u)
		ovg.Connect(u, tLeft)
		clearMid := ovg.AddNode(NewOVGNode(geo.NewPoint(80, 15)))
		ovg.Connect(sRightOff, clearMid)
		ovg.Connect(clearMid, tLeftOff)

		vTop := ovg.AddNode(NewOVGNode(geo.NewPoint(60, -50)))
		vBot := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 40)))
		ovg.Connect(vTop, u)
		ovg.Connect(u, vBot)

		for i, n := range ovg.Nodes {
			n.Index = i
		}

		existing := []*Route{
			{GEdge: ac, OVGNodes: []*OVGNode{vTop, u, vBot}},
			{GEdge: bd, OVGNodes: []*OVGNode{vTop, u, vBot}},
		}
		router, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, existing, []*layoutgraph.Edge{ab})
		require.NoError(t, err)
		path, _, err := router.search(context.Background(), ab)
		require.NoError(t, err)
		tookClear := false
		for _, n := range path {
			if n == clearMid {
				tookClear = true
			}
		}
		assert.True(t, tookClear, "expected non-pairwise undirected conflict at u to charge crossingCost and prefer clear off-center track")
	})
}

func TestOVGSearchChargesAdjacentParallelTracks(t *testing.T) {
	t.Parallel()

	// Build a minimal OVG with two competing paths between src and dst:
	//   - Direct upper path (0 bends) passing through two adjacent occupied
	//     vertices u1=(60,20) and u2=(80,20) carrying vertical routes e1, e2.
	//   - Lower 2-bend zero-crossing path from src's bottom port (10,30) via
	//     (10,60)->(150,60) into dst's bottom port (150,30).
	// With crossingCost = 1.5*turnCost:
	//   - 1 crossing (1.5*turnCost) < 2 bends (2*turnCost) -> takes direct upper path (control).
	//   - 2 adjacent crossings (3.0*turnCost) > 2 bends (2*turnCost) -> takes lower detour.
	// Previously, adjacent occupied vertices suppressed Case 1 on u1->u2 so 2 adjacent
	// tracks were charged as only 1 crossing, causing Dijkstra to plow straight through both.
	run := func(twoTracks bool) (tookLower bool, router *ovgEdgeRouter) {
		g := layoutgraph.NewGraph()
		src := layoutgraph.NewNode(1, 20, 20)
		src.TopLeft = geo.NewPoint(0, 10)
		dst := layoutgraph.NewNode(2, 20, 20)
		dst.TopLeft = geo.NewPoint(140, 10)
		r1a := layoutgraph.NewNode(3, 10, 10)
		r1a.TopLeft = geo.NewPoint(55, -60)
		r1b := layoutgraph.NewNode(4, 10, 10)
		r1b.TopLeft = geo.NewPoint(55, 40)
		r2a := layoutgraph.NewNode(5, 10, 10)
		r2a.TopLeft = geo.NewPoint(75, -60)
		r2b := layoutgraph.NewNode(6, 10, 10)
		r2b.TopLeft = geo.NewPoint(75, 40)
		for _, n := range []*layoutgraph.Node{src, dst, r1a, r1b, r2a, r2b} {
			g.AddNode(n)
		}
		mainEdge := g.Connect(src, dst)
		e1 := g.Connect(r1a, r1b)
		e2 := g.Connect(r2a, r2b)
		// Add an extra long edge so turnCost is large relative to pixel detour length.
		farA := layoutgraph.NewNode(7, 20, 20)
		farA.TopLeft = geo.NewPoint(0, 500)
		farB := layoutgraph.NewNode(8, 20, 20)
		farB.TopLeft = geo.NewPoint(800, 500)
		g.AddNode(farA)
		g.AddNode(farB)
		g.Connect(farA, farB)

		ovg := NewOVG(g.Nodes)
		sCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 20)))
		sCenter.IsNodeCenter = true
		ovg.Centers[src] = sCenter
		sRight := ovg.AddNode(NewOVGNode(geo.NewPoint(20, 20)))
		sRight.addPortOwner(src, geo.Right, true)
		sBot := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 30)))
		sBot.addPortOwner(src, geo.Bottom, true)
		ovg.Ports[src] = []*OVGNode{sRight, sBot}
		ovg.Connect(sCenter, sRight)
		ovg.Connect(sCenter, sBot)

		tCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 20)))
		tCenter.IsNodeCenter = true
		ovg.Centers[dst] = tCenter
		tLeft := ovg.AddNode(NewOVGNode(geo.NewPoint(140, 20)))
		tLeft.addPortOwner(dst, geo.Left, true)
		tBot := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 30)))
		tBot.addPortOwner(dst, geo.Bottom, true)
		ovg.Ports[dst] = []*OVGNode{tLeft, tBot}
		ovg.Connect(tCenter, tLeft)
		ovg.Connect(tCenter, tBot)

		u1 := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 20)))
		u2 := ovg.AddNode(NewOVGNode(geo.NewPoint(80, 20)))
		ovg.Connect(sRight, u1)
		ovg.Connect(u1, u2)
		ovg.Connect(u2, tLeft)

		lBotL := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 60)))
		lBotR := ovg.AddNode(NewOVGNode(geo.NewPoint(150, 60)))
		ovg.Connect(sBot, lBotL)
		ovg.Connect(lBotL, lBotR)
		ovg.Connect(lBotR, tBot)

		v1Top := ovg.AddNode(NewOVGNode(geo.NewPoint(60, -50)))
		v1Bot := ovg.AddNode(NewOVGNode(geo.NewPoint(60, 40)))
		ovg.Connect(v1Top, u1)
		ovg.Connect(u1, v1Bot)
		v2Top := ovg.AddNode(NewOVGNode(geo.NewPoint(80, -50)))
		v2Bot := ovg.AddNode(NewOVGNode(geo.NewPoint(80, 40)))
		ovg.Connect(v2Top, u2)
		ovg.Connect(u2, v2Bot)

		for i, n := range ovg.Nodes {
			n.Index = i
		}

		existing := []*Route{{GEdge: e1, OVGNodes: []*OVGNode{v1Top, u1, v1Bot}}}
		if twoTracks {
			existing = append(existing, &Route{GEdge: e2, OVGNodes: []*OVGNode{v2Top, u2, v2Bot}})
		}
		var err error
		router, err = newOVGEdgeRouter(context.Background(), Default, ovg, g, existing, []*layoutgraph.Edge{mainEdge})
		require.NoError(t, err)

		path, _, err := router.search(context.Background(), mainEdge)
		require.NoError(t, err)
		for _, n := range path {
			if n == lBotL || n == lBotR {
				tookLower = true
			}
		}
		return tookLower, router
	}

	// Control: 1 crossing (1.5*turnCost) is cheaper than 2 bends (2*turnCost).
	tookLowerOne, r1 := run(false)
	assert.GreaterOrEqual(t, r1.crossingCost, r1.turnCost*1.5)
	assert.False(t, tookLowerOne, "expected 1 crossing to keep the 0-bend upper track")

	// Fix: 2 adjacent crossings (3.0*turnCost) exceed 2 bends (2*turnCost).
	tookLowerTwo, _ := run(true)
	assert.True(t, tookLowerTwo, "expected 2 adjacent crossings to switch to the 2-bend zero-crossing lower track")
}

func TestSlingshotDefersCrossingLShapeToZeroCrossingAlternative(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 40, 40)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 40, 40)
	b.TopLeft = geo.NewPoint(140, 140)
	w1 := layoutgraph.NewNode(3, 20, 20)
	w1.TopLeft = geo.NewPoint(90, -40)
	w2 := layoutgraph.NewNode(4, 20, 20)
	w2.TopLeft = geo.NewPoint(90, 90)
	g.AddNode(a)
	g.AddNode(b)
	g.AddNode(w1)
	g.AddNode(w2)
	ab := g.Connect(a, b)
	wire := g.Connect(w1, w2)

	ovg, err := buildOVGFromGraph(context.Background(), g, nil)
	require.NoError(t, err)

	wireRoute := &Route{
		GEdge: wire,
		OVGNodes: []*OVGNode{
			NewOVGNode(geo.NewPoint(100, -30)),
			NewOVGNode(geo.NewPoint(100, -20)),
			NewOVGNode(geo.NewPoint(100, 90)),
			NewOVGNode(geo.NewPoint(100, 100)),
		},
	}
	router, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, []*Route{wireRoute}, []*layoutgraph.Edge{ab})
	require.NoError(t, err)

	path, dist, err := router.slingshot(context.Background(), ab)
	require.NoError(t, err)
	require.NotEmpty(t, path)
	assert.Greater(t, dist, 0.0)
	for i := 1; i+2 < len(path); i++ {
		seg := NewOVGEdge(path[i], path[i+1])
		hit, err := router.edgeSet.intersectsWithGuarded(seg, router.work)
		require.NoError(t, err)
		assert.False(t, hit, "expected slingshot to choose 0-crossing route instead of crossing wireRoute")
	}

	// Build a fresh graph + real OVG with 3 full-width horizontal barrier wires
	// routed via actual OVG grid paths (fillPathGuarded) so every intersection is a
	// genuine OVG grid vertex:
	//   - With 2 barrier wires (bestCrossings == 2 < 3), slingshot keeps its fast-path.
	//   - With 3 barrier wires (bestCrossings == 3 >= 3), slingshot defers to Dijkstra.
	//   - With work at limit/8, slingshot retains its fast-path even with 3 barriers.
	g2 := layoutgraph.NewGraph()
	a2 := layoutgraph.NewNode(1, 40, 40)
	a2.TopLeft = geo.NewPoint(0, 0)
	b2 := layoutgraph.NewNode(2, 40, 40)
	b2.TopLeft = geo.NewPoint(140, 160)
	g2.AddNode(a2)
	g2.AddNode(b2)
	ab2 := g2.Connect(a2, b2)

	type barrierSpec struct {
		left, right *layoutgraph.Node
		edge        *layoutgraph.Edge
	}
	var barriers []barrierSpec
	for i, y := range []float64{60, 90, 120} {
		ln := layoutgraph.NewNode(layoutgraph.EntityID(10+2*i), 20, 20)
		ln.TopLeft = geo.NewPoint(-60, y)
		rn := layoutgraph.NewNode(layoutgraph.EntityID(11+2*i), 20, 20)
		rn.TopLeft = geo.NewPoint(220, y)
		g2.AddNode(ln)
		g2.AddNode(rn)
		barriers = append(barriers, barrierSpec{left: ln, right: rn, edge: g2.Connect(ln, rn)})
	}
	ovg2, err := buildOVGFromGraph(context.Background(), g2, nil)
	require.NoError(t, err)
	seedRouter, err := newOVGEdgeRouter(context.Background(), Default, ovg2, g2, nil, nil)
	require.NoError(t, err)
	var barrierRoutes []*Route
	for _, spec := range barriers {
		var sPort, tPort *OVGNode
		for _, p := range ovg2.Ports[spec.left] {
			if p.isCenterPortOf(spec.left) && p.X == spec.left.TopLeft.X+spec.left.Width {
				sPort = p
				break
			}
		}
		for _, p := range ovg2.Ports[spec.right] {
			if p.isCenterPortOf(spec.right) && p.X == spec.right.TopLeft.X {
				tPort = p
				break
			}
		}
		require.NotNil(t, sPort)
		require.NotNil(t, tPort)
		midPath, ok, err := seedRouter.fillPathGuarded(sPort, tPort)
		require.NoError(t, err)
		require.True(t, ok, "expected straight OVG grid path across barrier")
		full := append([]*OVGNode{ovg2.Centers[spec.left]}, midPath...)
		full = append(full, tPort, ovg2.Centers[spec.right])
		barrierRoutes = append(barrierRoutes, &Route{GEdge: spec.edge, OVGNodes: full})
	}

	// Control: with 2 real OVG-split barrier wires (bestCrossings == 2 < 3),
	// slingshot retains its route instead of deferring to Dijkstra.
	routerTwo, err := newOVGEdgeRouter(context.Background(), Default, ovg2, g2, barrierRoutes[:2], []*layoutgraph.Edge{ab2})
	require.NoError(t, err)
	pathTwo, distTwo, err := routerTwo.slingshot(context.Background(), ab2)
	require.NoError(t, err)
	assert.NotEmpty(t, pathTwo, "expected 2-crossing slingshot route to remain fast-pathed")
	assert.Greater(t, distTwo, 0.0)

	// Fix: with >= 3 real OVG-split barrier wires, slingshot defers to Dijkstra.
	routerDefer, err := newOVGEdgeRouter(context.Background(), Default, ovg2, g2, barrierRoutes, []*layoutgraph.Edge{ab2})
	require.NoError(t, err)
	pathDefer, distDefer, err := routerDefer.slingshot(context.Background(), ab2)
	require.NoError(t, err)
	assert.Nil(t, pathDefer, "expected slingshot to defer to Dijkstra when all L/S routes cross >=3 OVG-split wires")
	assert.Equal(t, 0.0, distDefer)

	routerLowBudget, err := newOVGEdgeRouter(context.Background(), Default, ovg2, g2, barrierRoutes, []*layoutgraph.Edge{ab2})
	require.NoError(t, err)
	routerLowBudget.work.used = routerLowBudget.work.limit / 8
	pathFast, distFast, err := routerLowBudget.slingshot(context.Background(), ab2)
	require.NoError(t, err)
	assert.NotEmpty(t, pathFast, "expected slingshot fast-path to return L-shape once work reaches limit/8")
	assert.Greater(t, distFast, 0.0)
}

func TestOVGCrossingIndexBeginRouteDeduplicatesSplitWire(t *testing.T) {
	// An unsplit vertical OVG edge v=(50,0)-(50,100) meets two colinear
	// horizontal OVG steps of a SINGLE routed wire: (0,50)-(50,50) and
	// (50,50)-(100,50). Without per-route deduplication, both steps touch v
	// at x=50 without sharing endpoints with v and double-count it as 2.
	ovg := NewOVG(nil)
	vTop := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 0)))
	vBot := ovg.AddNode(NewOVGNode(geo.NewPoint(50, 100)))
	vEdge := ovg.Connect(vTop, vBot)

	guard, err := newRouteSearchWorkGuard(context.Background(), Default, maxRouteSearchWorkUnits)
	require.NoError(t, err)
	idx, err := newOVGCrossingIndex(ovg, guard)
	require.NoError(t, err)

	// Route 1: split into two colinear segments meeting on vEdge at (50,50).
	idx.beginRoute()
	pL := NewOVGNode(geo.NewPoint(0, 50))
	pM := NewOVGNode(geo.NewPoint(50, 50))
	pR := NewOVGNode(geo.NewPoint(100, 50))
	require.NoError(t, idx.add(NewOVGEdge(pL, pM), guard))
	require.NoError(t, idx.add(NewOVGEdge(pM, pR), guard))
	assert.Equal(t, 1, idx.crossingsFor(vEdge), "single wire split at (50,50) must count as 1 crossing on vEdge, not 2")

	// Route 2: distinct wire crossing vEdge at y=70 increments count to 2.
	idx.beginRoute()
	qL := NewOVGNode(geo.NewPoint(0, 70))
	qM := NewOVGNode(geo.NewPoint(50, 70))
	qR := NewOVGNode(geo.NewPoint(100, 70))
	require.NoError(t, idx.add(NewOVGEdge(qL, qM), guard))
	require.NoError(t, idx.add(NewOVGEdge(qM, qR), guard))
	assert.Equal(t, 2, idx.crossingsFor(vEdge), "two distinct split wires must count as 2 crossings")

	// Also verify ovgEdgeSet colinear overlap counting breaks after 1 hit so
	// an OVG-split colinear wire is not counted once per grid sub-segment.
	set := newOvgEdgeSet()
	require.NoError(t, set.addGuarded(NewOVGEdge(NewOVGNode(geo.NewPoint(0, 50)), NewOVGNode(geo.NewPoint(40, 50))), guard))
	require.NoError(t, set.addGuarded(NewOVGEdge(NewOVGNode(geo.NewPoint(40, 50)), NewOVGNode(geo.NewPoint(80, 50))), guard))
	require.NoError(t, set.addGuarded(NewOVGEdge(NewOVGNode(geo.NewPoint(80, 50)), NewOVGNode(geo.NewPoint(120, 50))), guard))
	overlapCount, err := set.countIntersectionsUpToGuarded(NewOVGEdge(NewOVGNode(geo.NewPoint(10, 50)), NewOVGNode(geo.NewPoint(110, 50))), guard, 8)
	require.NoError(t, err)
	assert.Equal(t, 1, overlapCount, "split colinear wire must count as 1 overlap, not once per OVG sub-segment")
}
