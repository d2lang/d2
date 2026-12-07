package placement

import (
	"context"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestProjectAncestorObstaclesSinglePaddingAndComposition(t *testing.T) {
	t.Parallel()

	// Single obstacle below root (previously skipped by len(ancestorObstacles) > 1).
	parent := layoutgraph.NewNode(1, 100, 100)
	parent.FixedTopLeft = geo.NewPoint(0, 50)
	padParent := layoutgraph.UniformSpacing(60)
	origPt := geo.NewPoint(0, 300)
	parentObs := []geo.Box{{TopLeft: origPt, Width: 500, Height: 100}}

	localA := projectAncestorObstacles(parent, padParent, parentObs)
	require.Len(t, localA, 1, "expected single obstacle to be projected, not dropped")
	// Caller's box must never be mutated in place.
	assert.Equal(t, geo.Point{X: 0, Y: 300}, *origPt)
	// Exact cutY = 300 - 50 - 60 - 60 = 130; X overlaps root's left edge so full X span is blocked.
	assert.Equal(t, 130.0, localA[0].TopLeft.Y)
	assert.Less(t, localA[0].TopLeft.X, -1e5)
	assert.Greater(t, localA[0].TopLeft.X+localA[0].Width, 1e5)

	// Unreachable obstacles strictly left or above root must be dropped.
	unreachable := []geo.Box{
		{TopLeft: geo.NewPoint(-200, 50), Width: 150, Height: 100}, // right=-50 <= rx=0
		{TopLeft: geo.NewPoint(0, -100), Width: 500, Height: 150},  // bottom=50 <= ry=50
	}
	assert.Empty(t, projectAncestorObstacles(parent, padParent, unreachable))

	// Movable root (FixedTopLeft == nil) must drop parent-frame obstacles.
	movable := layoutgraph.NewNode(2, 100, 100)
	assert.Nil(t, projectAncestorObstacles(movable, padParent, parentObs))

	// Two-level associative composition: grandparent sibling X@(500, 0) -> parent@(0,0,pad=60) -> child@(100,0,pad=60).
	// A grandchild ending at gx+gw = 160 makes child width = 60+160+60 = 280 -> child right in parent = 380
	// -> parent width = 60+380+60 = 500 (flush with X, no overlap). gx+gw = 161 overlaps X by 1px.
	outer := layoutgraph.NewNode(3, 100, 100)
	outer.FixedTopLeft = geo.NewPoint(0, 0)
	inner := layoutgraph.NewNode(4, 100, 100)
	inner.FixedTopLeft = geo.NewPoint(100, 0)
	xBlocker := []geo.Box{{TopLeft: geo.NewPoint(500, 0), Width: 100, Height: 400}}

	inOuter := projectAncestorObstacles(outer, padParent, xBlocker)
	require.Len(t, inOuter, 1)
	assert.Equal(t, 380.0, inOuter[0].TopLeft.X)

	inInner := projectAncestorObstacles(inner, padParent, inOuter)
	require.Len(t, inInner, 1)
	assert.Equal(t, 160.0, inInner[0].TopLeft.X)
	flushGrandchild := geo.Box{TopLeft: geo.NewPoint(0, 0), Width: 160, Height: 40}
	overlappingGrandchild := geo.Box{TopLeft: geo.NewPoint(0, 0), Width: 161, Height: 40}
	assert.False(t, flushGrandchild.Overlaps(inInner[0]))
	assert.True(t, overlappingGrandchild.Overlaps(inInner[0]))
}

func TestCollectChildObstaclesExcludesSelfUsesLiveSizeAndMergesAncestors(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	root := layoutgraph.NewNode(1, 200, 200)
	root.SetContainer(true)
	root.FixedTopLeft = geo.NewPoint(0, 0)
	g.AddNode(root)

	childA := layoutgraph.NewNode(2, 100, 100)
	childA.SetContainer(true)
	childA.FixedTopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(root, childA)

	childB := layoutgraph.NewNode(3, 100, 100)
	childB.SetContainer(true)
	childB.FixedTopLeft = geo.NewPoint(0, 250)
	g.AddNewNodeToContainer(root, childB)

	movableChild := layoutgraph.NewNode(4, 100, 100)
	movableChild.SetContainer(true)
	g.AddNewNodeToContainer(root, movableChild)

	// Simulate childB having already grown during its own recursive layout.
	childB.Width = 420
	childB.Height = 180

	ancObs := []geo.Box{{TopLeft: geo.NewPoint(600, -1e6), Width: 1e6, Height: 2e6}}

	// Movable child receives nil.
	assert.Nil(t, collectChildObstacles(g, root, movableChild, ancObs))

	// Fixed childA receives ancObs + childB's live 420x180 box, and excludes childA itself.
	obsForA := collectChildObstacles(g, root, childA, ancObs)
	require.Len(t, obsForA, 2)
	assert.Equal(t, ancObs[0], obsForA[0])
	assert.Equal(t, geo.Point{X: 0, Y: 250}, *obsForA[1].TopLeft)
	assert.Equal(t, 420.0, obsForA[1].Width)
	assert.Equal(t, 180.0, obsForA[1].Height)

	// Unlaid-out fixed sibling falls back to DesiredWidth/DesiredHeight/padding lower bounds.
	unlaidOut := layoutgraph.NewNode(5, 10, 10)
	unlaidOut.SetContainer(true)
	unlaidOut.FixedTopLeft = geo.NewPoint(500, 0)
	desiredW, desiredH := 260.0, 140.0
	unlaidOut.DesiredWidth = &desiredW
	unlaidOut.DesiredHeight = &desiredH
	g.AddNewNodeToContainer(root, unlaidOut)

	obsWithFallback := collectChildObstacles(g, root, childA, ancObs)
	require.Len(t, obsWithFallback, 3)
	assert.Equal(t, geo.Point{X: 500, Y: 0}, *obsWithFallback[2].TopLeft)
	assert.GreaterOrEqual(t, obsWithFallback[2].Width, 260.0)
	assert.GreaterOrEqual(t, obsWithFallback[2].Height, 140.0)

	// Zero-area or nil-TopLeft obstacles are ignored by projectAncestorObstacles.
	assert.Empty(t, projectAncestorObstacles(childA, layoutgraph.Spacing{}, []geo.Box{
		{TopLeft: nil, Width: 100, Height: 100},
		{TopLeft: geo.NewPoint(200, 200), Width: 0, Height: 100},
		{TopLeft: geo.NewPoint(200, 200), Width: 100, Height: 0},
	}))
}

func TestMustImproveMovesNodeOutOfObstacle(t *testing.T) {
	t.Parallel()

	build := func(obstacles []geo.Box) *geo.Point {
		g := layoutgraph.NewGraph()
		anchor := layoutgraph.NewNode(1, 40, 40)
		anchor.TopLeft = geo.NewPoint(0, 0)
		anchor.FixedTopLeft = geo.NewPoint(0, 0)
		mover := layoutgraph.NewNode(2, 40, 40)
		mover.TopLeft = geo.NewPoint(0, 100)
		g.AddNode(anchor)
		g.AddNode(mover)
		g.Connect(anchor, mover)
		g.ComputeCellSize()

		optim, err := newSizedOptimizer(context.Background(), g, nil, nil, rand.New(rand.NewSource(1)), obstacles)
		require.NoError(t, err)
		guard, err := limits.NewOptimizationWorkGuard(context.Background(), "test", uint64(limits.MaxEngineWorkUnits))
		require.NoError(t, err)

		// Candidate (120, 0) is further from anchor than (0, 100) (+20px, so without
		// an obstacle mustImprove keeps (0, 100)), while 3*TurnCost (~37.5) exceeds
		// the 20px detour so with the bottom obstacle y>=90 mustImprove moves out.
		candidates := []geo.Point{{X: 120, Y: 0}, {X: 0, Y: 100}}
		_, err = optim.moveNodeToBest(context.Background(), mover, candidates, true, false, guard)
		require.NoError(t, err)
		return mover.TopLeft.Copy()
	}

	// Control: without obstacles, closer point (0, 100) stays put under mustImprove.
	assert.Equal(t, geo.Point{X: 0, Y: 100}, *build(nil))

	// Fix: with obstacle covering y>=90, mustImprove accounts for the current
	// position's obstacle penalty and moves mover out to (120, 0).
	obs := []geo.Box{{TopLeft: geo.NewPoint(-1e6, 90), Width: 2e6, Height: 1e6}}
	assert.Equal(t, geo.Point{X: 120, Y: 0}, *build(obs))
}
