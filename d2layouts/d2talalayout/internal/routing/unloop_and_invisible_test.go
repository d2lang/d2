package routing

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestOVGIntersectionsIgnoreInvisibleBlocker(t *testing.T) {
	t.Parallel()

	build := func(blockerInvisible bool) *OVG {
		g := layoutgraph.NewGraph()
		// Node a has a right port at (40, 20); node b has a top port at (200, 100).
		// Their intersection candidate (200, 20) sits directly east of a's right port
		// and directly north of b's top port.
		a := layoutgraph.NewNode(1, 40, 40)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(2, 40, 40)
		b.TopLeft = geo.NewPoint(180, 100)
		// Place blocker across the horizontal ray from a (x=40..200, y=20)
		// while keeping it > MinRouteNodeClearance (20px) away from candidate (200, 20)
		// and offset in Y so blocker's own ports do not lie on y=20.
		blocker := layoutgraph.NewNode(3, 40, 50)
		blocker.TopLeft = geo.NewPoint(90, -10)
		blocker.IsInvisible = blockerInvisible

		g.AddNode(a)
		g.AddNode(b)
		g.AddNode(blocker)
		g.Connect(a, b)

		ovg, err := buildOVGFromGraph(context.Background(), g, nil)
		require.NoError(t, err)
		return ovg
	}

	candidate := geo.Point{X: 200, Y: 20}

	// Control: when blocker is visible, it blocks the ray from a to (200, 20),
	// so only 1 node (b) has an unobstructed line to (200, 20) and the grid
	// intersection is omitted.
	visibleOVG := build(false)
	_, hasWithVisibleBlocker := visibleOVG.OccupiedPoints[candidate]
	assert.False(t, hasWithVisibleBlocker, "expected visible blocker to suppress intersection %v", candidate)

	// Fix: when blocker is invisible, it must not block a visible node's line of sight,
	// and the added vertex must remain connected in ovg.Nodes.
	invisibleOVG := build(true)
	node, hasWithInvisibleBlocker := invisibleOVG.OccupiedPoints[candidate]
	require.True(t, hasWithInvisibleBlocker, "expected invisible blocker to allow intersection %v", candidate)
	assert.True(t, slices.Contains(invisibleOVG.Nodes, node), "expected %v to survive removeIsolatedNodes in ovg.Nodes", candidate)
	assert.NotEmpty(t, node.Edges, "expected %v to have connected OVG edges", candidate)
}

func TestSimplifyEdgeRoutesUnloopsSelfCrossingOrthogonal(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	src := layoutgraph.NewNode(1, 100, 60)
	src.TopLeft = geo.NewPoint(2487, 636)
	dst := layoutgraph.NewNode(2, 100, 60)
	dst.TopLeft = geo.NewPoint(2120, 924)
	g.AddNode(src)
	g.AddNode(dst)

	e := g.Connect(src, dst)
	// Exact 7-point self-crossing cloverleaf from cross_graph_routing where
	// horizontal segment (2537,789)->(1987,789) crosses vertical segment
	// (2050,684)->(2050,954) at (2050,789).
	e.Points = []*geo.Point{
		geo.NewPoint(2537, 696),
		geo.NewPoint(2537, 789),
		geo.NewPoint(1987, 789),
		geo.NewPoint(1987, 684),
		geo.NewPoint(2050, 684),
		geo.NewPoint(2050, 954),
		geo.NewPoint(2120, 954),
	}

	// Non-vacuous control: a true self-loop (src -> src) whose route genuinely
	// self-crosses at (2537, 730) (seg 0 crosses seg 3) must NOT be unlooped.
	loop := g.Connect(src, src)
	loopOrig := []*geo.Point{
		geo.NewPoint(2537, 696),
		geo.NewPoint(2537, 789),
		geo.NewPoint(2450, 789),
		geo.NewPoint(2450, 730),
		geo.NewPoint(2587, 730),
		geo.NewPoint(2587, 666),
	}
	loop.Points = append([]*geo.Point(nil), loopOrig...)

	// Non-vacuous control: curved (Bezier) routes must not have their control
	// polygon mutated even if orthogonal control segments cross.
	curved := g.Connect(src, dst)
	curved.IsCurve = true
	curvedOrig := []*geo.Point{
		geo.NewPoint(2537, 696),
		geo.NewPoint(2537, 789),
		geo.NewPoint(1987, 789),
		geo.NewPoint(1987, 684),
		geo.NewPoint(2050, 684),
		geo.NewPoint(2050, 954),
		geo.NewPoint(2120, 954),
	}
	curved.Points = append([]*geo.Point(nil), curvedOrig...)

	require.NoError(t, SimplifyEdgeRoutes(context.Background(), g))

	want := []*geo.Point{
		geo.NewPoint(2537, 696),
		geo.NewPoint(2537, 789),
		geo.NewPoint(2050, 789),
		geo.NewPoint(2050, 954),
		geo.NewPoint(2120, 954),
	}
	assert.Equal(t, want, e.Points)
	assert.Equal(t, loopOrig, loop.Points)
	assert.Equal(t, curvedOrig, curved.Points)
}

func TestUnloopSelfCrossingOrthogonalEdgeCases(t *testing.T) {
	t.Parallel()

	guard, err := newRouteWorkGuard(context.Background(), "unloop test", maxRouteStageWorkUnits)
	require.NoError(t, err)

	src := layoutgraph.NewNode(1, 40, 40)
	src.TopLeft = geo.NewPoint(0, 0)
	dst := layoutgraph.NewNode(2, 40, 40)
	dst.TopLeft = geo.NewPoint(200, 100)
	edge := layoutgraph.NewEdge(src, dst)

	// 6-point interior X-crossing: seg 0 (40,20)->(120,20) crosses seg 3 (80,60)->(80,0) at (80,20).
	pts := []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(120, 20),
		geo.NewPoint(120, 60),
		geo.NewPoint(80, 60),
		geo.NewPoint(80, 0),
		geo.NewPoint(200, 0),
	}
	got, changed, err := unloopSelfCrossingOrthogonal(edge, pts, guard)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(80, 20),
		geo.NewPoint(80, 0),
		geo.NewPoint(200, 0),
	}, got)

	// Unrelated 180-degree fold far in the untouched tail must NOT block unlooping
	// an earlier self-crossing, and the untouched tail must remain intact.
	withTailFold := []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(120, 20),
		geo.NewPoint(120, 60),
		geo.NewPoint(80, 60),
		geo.NewPoint(80, 0),
		geo.NewPoint(200, 0),
		geo.NewPoint(150, 0), // unrelated tail reversal
	}
	gotTail, changedTail, err := unloopSelfCrossingOrthogonal(edge, withTailFold, guard)
	require.NoError(t, err)
	assert.True(t, changedTail)
	assert.Equal(t, []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(80, 20),
		geo.NewPoint(80, 0),
		geo.NewPoint(200, 0),
		geo.NewPoint(150, 0),
	}, gotTail)

	// Control: intersection landing directly on the departure port p1=(40,20)
	// must be skipped because it would drop the departure segment.
	onSourcePort := []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(120, 20),
		geo.NewPoint(120, 60),
		geo.NewPoint(40, 60),
		geo.NewPoint(40, 0),
	}
	gotSrcPort, changedSrcPort, err := unloopSelfCrossingOrthogonal(edge, onSourcePort, guard)
	require.NoError(t, err)
	assert.False(t, changedSrcPort)
	assert.Equal(t, onSourcePort, gotSrcPort)

	// Control: intersection landing directly on the arrival port p4=(200,120)
	// must be skipped because it would drop the arrival segment.
	onTargetPort := []*geo.Point{
		geo.NewPoint(200, 160),
		geo.NewPoint(200, 80),
		geo.NewPoint(160, 80),
		geo.NewPoint(160, 120),
		geo.NewPoint(200, 120),
	}
	gotDstPort, changedDstPort, err := unloopSelfCrossingOrthogonal(edge, onTargetPort, guard)
	require.NoError(t, err)
	assert.False(t, changedDstPort)
	assert.Equal(t, onTargetPort, gotDstPort)

	// Control: splice-boundary 180-degree reversal onto the preceding segment
	// (i > 0, *ix == *p1, points[i-1]->p1 opposite to p1->points[j+1]) must be rejected.
	hairpinPts := []*geo.Point{
		geo.NewPoint(0, 0),
		geo.NewPoint(100, 0),
		geo.NewPoint(100, 40),
		geo.NewPoint(140, 40),
		geo.NewPoint(140, 0),
		geo.NewPoint(60, 0),
	}
	gotHairpin, changedHairpin, err := unloopSelfCrossingOrthogonal(edge, hairpinPts, guard)
	require.NoError(t, err)
	assert.False(t, changedHairpin)
	assert.Equal(t, hairpinPts, gotHairpin)

	// Control: zero-length segments (*p1 == *p2 or *p3 == *p4) must not impersonate
	// orthogonal segments and trigger spurious cutting.
	zeroLenFirst := []*geo.Point{
		geo.NewPoint(50, 50),
		geo.NewPoint(50, 50), // zero-length
		geo.NewPoint(80, 90), // diagonal
		geo.NewPoint(10, 50),
		geo.NewPoint(90, 50), // horizontal through (50,50)
	}
	gotZ1, changedZ1, err := unloopSelfCrossingOrthogonal(edge, zeroLenFirst, guard)
	require.NoError(t, err)
	assert.False(t, changedZ1)
	assert.Equal(t, zeroLenFirst, gotZ1)

	zeroLenSecond := []*geo.Point{
		geo.NewPoint(10, 50),
		geo.NewPoint(90, 50), // horizontal through (50,50)
		geo.NewPoint(80, 90), // diagonal
		geo.NewPoint(50, 50),
		geo.NewPoint(50, 50), // zero-length
	}
	gotZ2, changedZ2, err := unloopSelfCrossingOrthogonal(edge, zeroLenSecond, guard)
	require.NoError(t, err)
	assert.False(t, changedZ2)
	assert.Equal(t, zeroLenSecond, gotZ2)

	// Multi-crossing fixpoint: running unloopSelfCrossingOrthogonal to fixpoint
	// removes two sequential self-crossing loops across two iterations.
	doubleLoopPts := []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(90, 20),
		geo.NewPoint(90, 50),
		geo.NewPoint(60, 50),
		geo.NewPoint(60, 0), // crosses (40,20)->(90,20) at (60,20)
		geo.NewPoint(160, 0),
		geo.NewPoint(160, 40),
		geo.NewPoint(130, 40),
		geo.NewPoint(130, -20), // crosses (60,0)->(160,0) at (130,0)
		geo.NewPoint(200, -20),
		geo.NewPoint(200, 100),
	}
	passes := 0
	for {
		next, ok, err := unloopSelfCrossingOrthogonal(edge, doubleLoopPts, guard)
		require.NoError(t, err)
		if !ok {
			break
		}
		passes++
		doubleLoopPts = next
	}
	assert.Equal(t, 2, passes)
	assert.Equal(t, []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(60, 20),
		geo.NewPoint(60, 0),
		geo.NewPoint(130, 0),
		geo.NewPoint(130, -20),
		geo.NewPoint(200, -20),
		geo.NewPoint(200, 100),
	}, doubleLoopPts)

	// Work-guard enforcement: even an all-diagonal route charges the outer loop.
	tinyGuard, err := newRouteWorkGuard(context.Background(), "tiny unloop", 2)
	require.NoError(t, err)
	diagPts := []*geo.Point{
		geo.NewPoint(0, 0),
		geo.NewPoint(10, 10),
		geo.NewPoint(20, 25),
		geo.NewPoint(30, 40),
		geo.NewPoint(40, 55),
		geo.NewPoint(50, 70),
		geo.NewPoint(60, 85),
	}
	_, _, err = unloopSelfCrossingOrthogonal(edge, diagPts, tinyGuard)
	assert.ErrorIs(t, err, errRouteStageWorkLimit)
}
