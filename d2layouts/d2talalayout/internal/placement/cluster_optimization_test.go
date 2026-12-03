package placement

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func abductClusterEdgesForOptimizationFixture(cluster *layoutgraph.Cluster) {
	var abductions []*layoutgraph.EdgeAbduction
	for _, edge := range cluster.Graph.Edges {
		if edge.From.Cluster == cluster {
			abductions = append(abductions, &layoutgraph.EdgeAbduction{
				Edge: edge, OriginallyFrom: edge.From,
				CurrentFrom: cluster.Vessel, CurrentTo: edge.To,
			})
			edge.Reconnect(cluster.Vessel, false)
		}
		if edge.To.Cluster == cluster {
			abductions = append(abductions, &layoutgraph.EdgeAbduction{
				Edge: edge, OriginallyTo: edge.To,
				CurrentTo: cluster.Vessel, CurrentFrom: edge.From,
			})
			edge.Reconnect(cluster.Vessel, true)
		}
	}
	cluster.EdgeAbductions = abductions
}

func TestFlipClustersGapReduce(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)

	a := layoutgraph.NewNode(1, 200, 100)
	a.TopLeft = geo.NewPoint(1000, 1000)
	c1 := layoutgraph.NewNode(3, 200, 100)
	c1.TopLeft = geo.NewPoint(1000, 1220)
	c2 := layoutgraph.NewNode(4, 200, 100)
	c2.TopLeft = geo.NewPoint(1000, 1440)
	b := layoutgraph.NewNode(2, 200, 100)
	b.TopLeft = geo.NewPoint(1000, 1660)

	graph := layoutgraph.NewGraph()
	for _, node := range []*layoutgraph.Node{a, b, c1, c2} {
		graph.AddNewNodeToContainer(nil, node)
	}
	graph.ComputeCellSize()
	graph.Connect(a, c1)
	graph.Connect(a, c2)
	graph.Connect(c1, b)
	graph.Connect(c2, b)

	vessel := layoutgraph.NewNode(5, 200, 320)
	vessel.TopLeft = geo.NewPoint(1000, 1220)
	cluster := &layoutgraph.Cluster{
		Nodes:              []*layoutgraph.Node{c1, c2},
		Graph:              graph,
		Arrangement:        layoutgraph.Column,
		DesiredArrangement: layoutgraph.Row,
		Vessel:             vessel,
	}
	vessel.SetClusterVessel(true)
	grouping.AddCluster(graph, cluster)
	abductClusterEdgesForOptimizationFixture(cluster)

	_, err := OptimizeClusters(ctx, graph)
	assert.NoError(t, err)
	assert.Equal(t, 1000.0, a.TopLeft.Y)
	assert.Equal(t, c1.TopLeft.Y, c2.TopLeft.Y)
	assert.Less(t, b.TopLeft.Y, 1750.0)
}

func TestOptimizeClustersAlignsAndCompactsMultiNodeSide(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transpose bool
		labeled   bool
	}{
		{name: "row_unlabeled", transpose: false, labeled: false},
		{name: "column_unlabeled", transpose: true, labeled: false},
		{name: "row_labeled_keeps_spacing", transpose: false, labeled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withTestLogger(context.Background(), t)
			g := layoutgraph.NewGraph()
			pt := func(x, y float64) *geo.Point {
				if tc.transpose {
					return geo.NewPoint(y, x)
				}
				return geo.NewPoint(x, y)
			}
			sz := func(w, h float64) (float64, float64) {
				if tc.transpose {
					return h, w
				}
				return w, h
			}
			newN := func(id layoutgraph.EntityID, x, y, w, h float64) *layoutgraph.Node {
				nw, nh := sz(w, h)
				n := layoutgraph.NewNode(id, nw, nh)
				n.TopLeft = pt(x, y)
				g.AddNewNodeToContainer(nil, n)
				return n
			}

			a := newN(1, 38, 0, 53, 66)
			b := newN(2, 0, 128, 54, 66)
			d := newN(3, 74, 128, 54, 66)
			cX, eX := 0.0, 128.0
			if tc.labeled {
				// Offset the labeled row off-center so centering strictly reduces edge
				// length while skipping sibling-gap compaction preserves label room.
				cX, eX = 74.0, 202.0
			}
			c := newN(4, cX, 256, 53, 66)
			e := newN(5, eX, 256, 53, 66)
			f := newN(6, eX+1, 384, 51, 66)
			g.ComputeCellSize()

			g.Connect(a, b)
			g.Connect(a, d)
			for _, src := range []*layoutgraph.Node{b, d} {
				for _, dst := range []*layoutgraph.Node{c, e} {
					edge := g.Connect(src, dst)
					if tc.labeled {
						edge.Label = &layoutgraph.Label{Text: "lbl", Width: 24, Height: 14}
					}
				}
			}
			g.Connect(e, f)

			vw, vh := sz(128, 66)
			vessel := layoutgraph.NewNode(7, vw, vh)
			vessel.TopLeft = pt(0, 128)
			arrangement := layoutgraph.Row
			if tc.transpose {
				arrangement = layoutgraph.Column
			}
			cluster := &layoutgraph.Cluster{
				Nodes:              []*layoutgraph.Node{b, d},
				Graph:              g,
				Arrangement:        arrangement,
				DesiredArrangement: arrangement,
				Padding:            layoutgraph.NodeGap,
				Vessel:             vessel,
			}
			vessel.SetClusterVessel(true)
			grouping.AddCluster(g, cluster)
			abductClusterEdgesForOptimizationFixture(cluster)

			_, err := OptimizeClusters(ctx, g)
			require.NoError(t, err)

			coord := func(n *layoutgraph.Node) float64 {
				if tc.transpose {
					return n.Center().Y
				}
				return n.Center().X
			}
			gap := func(first, second *layoutgraph.Node) float64 {
				if tc.transpose {
					return second.TopLeft.Y - (first.TopLeft.Y + first.Height)
				}
				return second.TopLeft.X - (first.TopLeft.X + first.Width)
			}

			vesselCenter := coord(vessel)
			sideCenter := (coord(c) + coord(e)) / 2
			require.LessOrEqual(t, math.Abs(coord(a)-vesselCenter), 1.0, "single-node side should stay centered with cluster")
			require.LessOrEqual(t, math.Abs(sideCenter-vesselCenter), 1.0, "multi-node side should center with cluster")
			require.LessOrEqual(t, math.Abs(coord(e)-coord(f)), 1.0, "descendant f should move rigidly with e")

			if tc.labeled {
				require.Greater(t, gap(c, e), float64(layoutgraph.NodeGap), "labeled cluster fan should retain breathing room")
			} else {
				require.InDelta(t, float64(layoutgraph.NodeGap), gap(c, e), 1.0, "unlabeled sibling fan should compact to cluster padding")
				require.LessOrEqual(t, math.Abs(coord(b)-coord(c)), 1.0)
				require.LessOrEqual(t, math.Abs(coord(d)-coord(e)), 1.0)
			}
		})
	}
}
