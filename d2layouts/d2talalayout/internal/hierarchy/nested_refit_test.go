package hierarchy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestPlaceNestedRefitsShrunkContainerAndRealignsExternalSibling(t *testing.T) {
	t.Parallel()

	g, order, add := nestedTestGraph()
	pc := add(nil, 60, 60)
	pc.TopLeft = geo.NewPoint(0, 560)

	// Bloated pre-nested container aws (700x720) with a nested hierarchy whose
	// true fitted width is much smaller (~320) and whose entry node sits near top.
	aws := add(nil, 700, 720)
	aws.SetContainer(true)
	aws.ForceHierarchy = true
	aws.TopLeft = geo.NewPoint(120, 0)

	sub := add(aws, 200, 140)
	sub.SetContainer(true)
	sub.TopLeft = geo.NewPoint(180, 60)

	entry := add(sub, 80, 60)
	entry.TopLeft = geo.NewPoint(220, 100)

	sink := add(aws, 80, 60)
	sink.TopLeft = geo.NewPoint(220, 320)

	connectFixedHierarchyTestEdge(g, entry, sink)
	connectFixedHierarchyTestEdge(g, pc, entry)

	changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
	require.NoError(t, err)
	require.True(t, changed)

	assert.Less(t, aws.Width, 650.0, "shrunk nested container should not freeze bloated 700px dead margin")
	assert.Less(t, pc.TopLeft.Y, 300.0, "external sibling pc should re-align toward rebuilt top entry instead of staying stranded at y=560")
	assert.LessOrEqual(t, pc.TopLeft.X+pc.Width+layoutgraph.NodeGap, aws.TopLeft.X, "re-aligned sibling must keep clearance from aws")
}

func newTestNestedPlacement(t *testing.T, g *layoutgraph.Graph) *nestedPlacement {
	t.Helper()
	guard, err := limits.NewWorkGuard(t.Context(), "TestRealignExternalSiblings", limits.MaxEngineWorkUnits)
	require.NoError(t, err)
	return &nestedPlacement{g: g, guard: guard}
}

func TestRealignExternalSiblingsClosesDeadMarginsAndRespectsGuards(t *testing.T) {
	t.Parallel()

	t.Run("rightOf and belowOf close shrunk dead margins while keeping margin clearance", func(t *testing.T) {
		t.Parallel()

		g, _, add := nestedTestGraph()
		parent := add(nil, 200, 200)
		parent.SetContainer(true)
		parent.TopLeft = geo.NewPoint(0, 0)
		parent.LoopOffsets = map[geo.Orientation]float64{
			geo.Right:  25,
			geo.Bottom: 30,
		}
		target := add(parent, 60, 40)
		target.TopLeft = geo.NewPoint(40, 40)

		// Originally right of a 420-wide parent (oldW = 420 -> shrunkW = 220),
		// placed at X=460 so naive sLeft-shrunkW=240 would intrude into margins (260).
		rightSib := add(nil, 60, 40)
		rightSib.TopLeft = geo.NewPoint(460, 140)
		rightSib.LoopOffsets = map[geo.Orientation]float64{geo.Left: 15}
		connectFixedHierarchyTestEdge(g, rightSib, target)

		// Originally below a 420-tall parent (oldH = 420 -> shrunkH = 220),
		// placed at Y=460 so naive sTop-shrunkH=240 would intrude into margins (260).
		belowSib := add(nil, 60, 40)
		belowSib.TopLeft = geo.NewPoint(140, 460)
		belowSib.LoopOffsets = map[geo.Orientation]float64{geo.Top: 10}
		connectFixedHierarchyTestEdge(g, belowSib, target)

		p := newTestNestedPlacement(t, g)
		require.NoError(t, p.realignExternalSiblings(parent, 420, 420))

		// rightSib closes gap horizontally and aligns vertically, respecting parent.LoopOffsets[Right] + rightSib.LoopOffsets[Left] + NodeGap.
		wantRightX := parent.TopLeft.X + parent.Width + 25 + 15 + layoutgraph.NodeGap
		assert.Equal(t, wantRightX, rightSib.TopLeft.X)
		assert.Equal(t, target.TopLeft.Y, rightSib.TopLeft.Y)

		// belowSib closes gap vertically and aligns horizontally, respecting parent.LoopOffsets[Bottom] + belowSib.LoopOffsets[Top] + NodeGap.
		wantBelowY := parent.TopLeft.Y + parent.Height + 30 + 10 + layoutgraph.NodeGap
		assert.Equal(t, target.TopLeft.X, belowSib.TopLeft.X)
		assert.Equal(t, wantBelowY, belowSib.TopLeft.Y)
	})

	t.Run("rejects move colliding with sibling decoration margin", func(t *testing.T) {
		t.Parallel()

		g, _, add := nestedTestGraph()
		parent := add(nil, 200, 400)
		parent.SetContainer(true)
		parent.TopLeft = geo.NewPoint(200, 0)
		target := add(parent, 60, 40)
		target.TopLeft = geo.NewPoint(240, 40)

		sib := add(nil, 60, 40)
		sib.TopLeft = geo.NewPoint(60, 300)
		connectFixedHierarchyTestEdge(g, sib, target)

		// Blocker sits far enough by bare box, but its bottom loop margin reaches into sib's target Y=40.
		blocker := add(nil, 60, 40)
		blocker.TopLeft = geo.NewPoint(60, -80)
		blocker.LoopOffsets = map[geo.Orientation]float64{geo.Bottom: 90}

		p := newTestNestedPlacement(t, g)
		require.NoError(t, p.realignExternalSiblings(parent, 200, 400))
		assert.Equal(t, 300.0, sib.TopLeft.Y, "sibling must not move into another sibling's decoration margin")
	})

	t.Run("skips cluster member, fixed descendant, other external edge, and outer container overflow", func(t *testing.T) {
		t.Parallel()

		g, _, add := nestedTestGraph()
		outer := add(nil, 600, 500)
		outer.SetContainer(true)
		outer.TopLeft = geo.NewPoint(0, 0)

		parent := add(outer, 200, 360)
		parent.SetContainer(true)
		parent.TopLeft = geo.NewPoint(260, 60)
		target := add(parent, 60, 40)
		target.TopLeft = geo.NewPoint(300, 80)

		// 1. Cluster member sibling: must not move.
		clustered := add(outer, 60, 40)
		clustered.TopLeft = geo.NewPoint(80, 320)
		clustered.Cluster = &layoutgraph.Cluster{Nodes: []*layoutgraph.Node{clustered}}
		connectFixedHierarchyTestEdge(g, clustered, target)

		// 2. Container sibling with a fixed descendant: must not move.
		withFixed := add(outer, 80, 60)
		withFixed.SetContainer(true)
		withFixed.TopLeft = geo.NewPoint(80, 220)
		fixedChild := add(withFixed, 40, 30)
		fixedChild.TopLeft = geo.NewPoint(90, 230)
		fixedChild.FixedTopLeft = geo.NewPoint(90, 230)
		connectFixedHierarchyTestEdge(g, fixedChild, target)

		// 3. Sibling with an edge to another external node: must not move.
		multiConn := add(outer, 60, 40)
		multiConn.TopLeft = geo.NewPoint(170, 320)
		otherExt := add(outer, 40, 40)
		otherExt.TopLeft = geo.NewPoint(170, 400)
		connectFixedHierarchyTestEdge(g, multiConn, target)
		connectFixedHierarchyTestEdge(g, multiConn, otherExt)

		// 4. Sibling whose top loop margin would overflow outer container padding if aligned to target.
		marginOverflow := add(outer, 60, 40)
		marginOverflow.TopLeft = geo.NewPoint(170, 220)
		marginOverflow.LoopOffsets = map[geo.Orientation]float64{geo.Top: 40}
		connectFixedHierarchyTestEdge(g, marginOverflow, target)

		p := newTestNestedPlacement(t, g)
		require.NoError(t, p.realignExternalSiblings(parent, 200, 360))

		assert.Equal(t, 320.0, clustered.TopLeft.Y, "cluster member must not be moved")
		assert.Equal(t, 220.0, withFixed.TopLeft.Y, "container with fixed descendant must not be moved")
		assert.Equal(t, 320.0, multiConn.TopLeft.Y, "sibling connected to another external node must not be moved")
		assert.Equal(t, 220.0, marginOverflow.TopLeft.Y, "sibling whose decoration margin would exceed outer padding must not be moved")
	})

	t.Run("container sibling aligns actual off-center incident child with target", func(t *testing.T) {
		t.Parallel()

		g, _, add := nestedTestGraph()
		parent := add(nil, 200, 420)
		parent.SetContainer(true)
		parent.TopLeft = geo.NewPoint(300, 0)
		target := add(parent, 60, 40)
		target.TopLeft = geo.NewPoint(340, 200)

		sibBox := add(nil, 120, 200)
		sibBox.SetContainer(true)
		sibBox.TopLeft = geo.NewPoint(40, 220)
		// Child sits near the bottom of sibBox (center Y = 390, while sibBox center Y = 320).
		child := add(sibBox, 60, 40)
		child.TopLeft = geo.NewPoint(70, 370)
		connectFixedHierarchyTestEdge(g, child, target)

		p := newTestNestedPlacement(t, g)
		require.NoError(t, p.realignExternalSiblings(parent, 200, 420))

		// child's center Y should now match target's center Y (220), moving sibBox by -170.
		assert.InDelta(t, target.TopLeft.Y+target.Height/2, child.TopLeft.Y+child.Height/2, 1e-6)
		assert.InDelta(t, 50.0, sibBox.TopLeft.Y, 1e-6)
	})
}
