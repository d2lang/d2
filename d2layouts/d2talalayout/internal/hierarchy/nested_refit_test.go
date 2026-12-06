package hierarchy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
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
