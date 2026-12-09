package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestAlternativeCorridor(t *testing.T) {
	build := func(gap float64, blocked bool) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		from := clearanceNode(g, -120, 0, 80, 60)
		to := clearanceNode(g, 90, 200, 60, 60)
		clearanceNode(g, 10-gap-80, 80, 80, 100)
		clearanceNode(g, 10+gap, 80, 80, 100)
		x := 200.
		if blocked {
			x = 0
		}
		clearanceNode(g, x, 400, 60, 60)
		e := g.Connect(from, to)
		e.Points = []*geo.Point{geo.NewPoint(-40, 30), geo.NewPoint(10, 30), geo.NewPoint(10, 230), geo.NewPoint(90, 230)}
		return g
	}
	for _, tc := range []struct {
		name                string
		oldGap              float64
		block, keepOriginal bool
	}{
		{"widen clear strip", 30, false, false},
		{"preserve distant box", 30, true, true},
		{"keep existing clearance", 10, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ordinary := seedResult{graph: build(tc.oldGap, tc.block)}
			candidate := seedResult{graph: build(10, tc.block), seed: 17}
			input := seedInput{graph: ordinary.graph}
			got, err := protectAlternativeCorridors(t.Context(), input, ordinary, ordinary, candidate)
			if err != nil {
				t.Fatal(err)
			}
			if (got.graph == ordinary.graph) != tc.keepOriginal {
				t.Fatalf("unexpected choice of original: %t", got.graph == ordinary.graph)
			}
			if tc.keepOriginal || tc.oldGap == 10 {
				return
			}
			n := got.graph.Nodes
			e := got.graph.Edges[0]
			gapL, gapR := e.Points[1].X-(n[2].TopLeft.X+n[2].Width), n[3].TopLeft.X-e.Points[1].X
			if gapL != 20 || gapR != 20 || e.Points[3].X != n[1].TopLeft.X || n[2].Width != 80 || n[3].Width != 80 || e.Points[1].X != e.Points[2].X || got.seed != 17 {
				t.Fatalf("corridor expansion displaced geometry: gaps=(%g,%g), route=%v", gapL, gapR, e.Points)
			}
		})
	}
}
