package placementcost

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestCorridorScratchAcrossFaces(t *testing.T) {
	g := layoutgraph.NewGraph()
	box := func(x, y, w, h float64) *layoutgraph.Node {
		return &layoutgraph.Node{Graph: g, Box: geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}}
	}
	center := box(0, 0, 200, 80)
	center.BoundaryWalls = layoutgraph.WallTop | layoutgraph.WallLeft | layoutgraph.WallBottom | layoutgraph.WallRight
	siblings := []*layoutgraph.Node{center}
	// The top face exceeds the fixed buffer. The left face only needs one
	// interval. Bottom and right must see no intervals at all.
	for i := 19; i >= 0; i-- {
		siblings = append(siblings, box(float64(i*10), -20, 10, 10))
	}
	siblings = append(siblings, box(-20, 0, 10, 80))
	var scratch corridorScratch
	for _, c := range []struct {
		count int
		want  float64
	}{{22, 50}, {1, 0}, {21, 25}, {2, 0}, {22, 50}} {
		if got := siblingCorridorPenalty(center, siblings[:c.count], 10, &scratch); got != c.want {
			t.Fatalf("%d nodes gave cost %g, want %g", c.count, got, c.want)
		}
	}
}
