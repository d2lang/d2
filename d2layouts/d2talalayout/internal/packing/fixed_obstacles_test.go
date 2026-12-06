package packing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestCombineFixedContainerCohesiveBlockChecksBoundsObstacles(t *testing.T) {
	t.Parallel()

	// Fixed container with 1 fixed child at (0,0) (60x60) and 2 movable
	// subgraphs (180x60 each) plus a corner ancestor obstacle [200, 1e6) x [120, 1e6).
	// Placing movable nodes in one row or one column avoids the corner obstacle
	// completely, whereas placing them in an L whose combined bounding box
	// reaches BOTH x > 200 and y > 120 triggers a bounds overlap even if no
	// individual node sits in [200, inf) x [120, inf).
	// Both cohesive-block and step-by-step paths must count bounds overlaps on
	// the same final combined bounding box.
	master := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 400, 300)
	container.SetContainer(true)
	container.TopLeft = geo.NewPoint(0, 0)
	container.FixedTopLeft = geo.NewPoint(0, 0)
	master.AddNode(container)

	fixedSub := layoutgraph.NewGraph()
	fixedNode := layoutgraph.NewNode(2, 60, 60)
	fixedNode.TopLeft = geo.NewPoint(0, 0)
	fixedNode.FixedTopLeft = geo.NewPoint(0, 0)
	fixedNode.Container = container
	fixedSub.AddNode(fixedNode)

	m1 := layoutgraph.NewGraph()
	n1 := layoutgraph.NewNode(3, 180, 60)
	n1.TopLeft = geo.NewPoint(0, 0)
	n1.Container = container
	m1.AddNode(n1)

	m2 := layoutgraph.NewGraph()
	n2 := layoutgraph.NewNode(4, 180, 60)
	n2.TopLeft = geo.NewPoint(0, 0)
	n2.Container = container
	m2.AddNode(n2)

	// Corner obstacle at [200, 1e6) x [120, 1e6) plus defensive nil/zero-area entries.
	// Note: fixedNode sits at [0,60]x[0,60]. Putting n1 at right (x>=120, maxX>=300)
	// and n2 below fixedNode (y>=120, maxY>=180) has ZERO individual node overlaps
	// with [200, inf) x [120, inf), YET the combined bounding box [0,300]x[0,180]
	// overlaps the corner obstacle! Stacking all vertically (maxX=180 < 200) or all
	// horizontally (maxY=60 < 120) has 0 combined bounds overlaps.
	cornerObstacle := geo.Box{TopLeft: geo.NewPoint(200, 120), Width: 1e6, Height: 1e6}
	obstacles := []geo.Box{
		{TopLeft: nil, Width: 100, Height: 100},
		{TopLeft: geo.NewPoint(0, 0), Width: 0, Height: 100},
		cornerObstacle,
	}

	combined, err := CombineSubgraphsInContainer(
		context.Background(),
		master,
		container,
		[]*layoutgraph.Graph{fixedSub, m1, m2},
		obstacles,
	)
	require.NoError(t, err)
	tl, br := combined.BoundingBox()
	require.NotNil(t, tl)
	require.NotNil(t, br)
	combinedBox := geo.Box{TopLeft: tl, Width: br.X - tl.X, Height: br.Y - tl.Y}
	assert.False(t, combinedBox.Overlaps(cornerObstacle),
		"expected combined bounding box %v (%gx%g) to avoid corner obstacle %v",
		tl, combinedBox.Width, combinedBox.Height, cornerObstacle)
}
