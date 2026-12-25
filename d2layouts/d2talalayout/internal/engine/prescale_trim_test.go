package engine

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Two ranks of a nested scope can start at the same place along the axis the
// trim compacts. The last of them closes up, whatever the map order.
func TestCompactTrimmedHierarchiesOrdersTiedRanks(t *testing.T) {
	compacted := func() (tops [4]float64) {
		g := layoutgraph.NewGraph()
		h := layoutgraph.NewHierarchy()
		for i, box := range [4]geo.Box{
			{TopLeft: geo.NewPoint(600, 130), Width: 100, Height: 40},
			{TopLeft: geo.NewPoint(400, 200), Width: 100, Height: 120},
			{TopLeft: geo.NewPoint(200, 38), Width: 100, Height: 44},
			{TopLeft: geo.NewPoint(0, 130), Width: 100, Height: 40},
		} {
			n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), box.Width, box.Height)
			n.TopLeft = box.TopLeft
			n.Hierarchy = h
			h.Levels()[n] = i
			g.AddNewNodeToContainer(nil, n)
		}
		trimmed := g.Nodes[2]
		compactTrimmedHierarchies(g, map[*layoutgraph.Node]trimmedNodeDelta{
			trimmed: {oldBox: geo.Box{TopLeft: geo.NewPoint(200, 0), Width: 100, Height: 120}, newBox: trimmed.Box},
		})
		for i, n := range g.Nodes {
			tops[i] = n.TopLeft.Y
		}
		return tops
	}
	want := [4]float64{130, 162, 38, 92}
	for range 100 {
		if got := compacted(); got != want {
			t.Fatalf("got tops %v, want %v", got, want)
		}
	}
}
