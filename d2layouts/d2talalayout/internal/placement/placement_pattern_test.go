package placement

import (
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestPlacementPattern(t *testing.T) {
	r := rand.New(rand.NewSource(135))
	g := layoutgraph.NewGraph()
	node := g.AddNode(layoutgraph.NewNode(1, 1, 1))
	opt := &sizedOptimizer{g: g}
	defer opt.release()
	var got, want placementPointsScratch
	count := 0
	for i := range 1600 {
		c := float64(1 + r.Intn(87))
		if i%20 == 0 {
			c = 1 << 18
		}
		g.CellSize = c
		opt.cellSize = c
		node.Width = float64(r.Intn(12))*c + float64(r.Intn(int(c)))
		node.Height = float64(r.Intn(12))*c + float64(r.Intn(int(c)))
		median := geo.Point{X: float64(r.Intn(200) - 100), Y: float64(r.Intn(200) - 100)}
		d := float64(1 + r.Intn(9))
		if i%8 == 0 {
			median.X, median.Y = -1, 1
			node.Width, node.Height = c, 2*c
		}
		if i%60 == 0 {
			d = 31
			node.Width, node.Height = 0, 0
		}
		self := i%4 != 3
		want.points = want.points[:0]
		want.seenCount = 0
		opt.resetPlacementWindow(node, &median, d, &want)
		var charge placementCharge
		if err := opt.generatePlacementPoints(node, &median, d, self, &want, &charge); err != nil {
			t.Fatal(err)
		}
		units, ok := opt.patternPoints(node, &median, d, self, &got)
		if !ok {
			continue
		}
		count++
		if len(got.points) != len(want.points) || got.seenCount != want.seenCount || units != charge.units {
			t.Fatalf("trial %d got %d points, %d retained, %d units, want %d, %d, %d", i, len(got.points), got.seenCount, units, len(want.points), want.seenCount, charge.units)
		}
		for j, p := range got.points {
			q := want.points[j]
			if math.Float64bits(p.X) != math.Float64bits(q.X) || math.Float64bits(p.Y) != math.Float64bits(q.Y) {
				t.Fatalf("trial %d at %d got %v want %v", i, j, p, q)
			}
		}
	}
	if count < 1200 {
		t.Fatalf("only %d patterns exercised", count)
	}
}

func TestPlacementPatternFallback(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 4
	node := g.AddNode(layoutgraph.NewNode(1, 8, 4))
	opt := &sizedOptimizer{g: g, cellSize: g.CellSize}
	defer opt.release()
	var s placementPointsScratch
	test := func(x, y, d float64) {
		t.Helper()
		if _, ok := opt.patternPoints(node, &geo.Point{X: x, Y: y}, d, true, &s); ok {
			t.Fatalf("unexpected pattern for box %.2f by %.2f at %.2f,%.2f with radius %.2f", node.Width, node.Height, x, y, d)
		}
	}
	test(0, 0, 31)
	test(0, 0, 2.5)
	test(2, 0, 2)
	test(0, -2, 2)
	test(0.5, 0, 3)
	test(0, 1<<28, 3)
	node.Width = 6
	test(0, 0, 3)
	node.Width = 8
	opt.fixedOrigin = &geo.Point{}
	test(0, 0, 2)
	opt.fixedOrigin = nil
	node.LongDistanceNeighborRequirements = map[*layoutgraph.Node]layoutgraph.LongDistanceNeighborRequirements{node: {}}
	test(0, 0, 2)
}
