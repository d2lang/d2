package routing

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// The total overlapping length can remain constant while a previously
// independent pair becomes indistinguishable. Compare by stable edge identity.
func TestSharedShaftComparisonUsesPairs(t *testing.T) {
	edge := func(id layoutgraph.EntityID, y float64) *layoutgraph.Edge {
		return &layoutgraph.Edge{ID: id, Points: []*geo.Point{geo.NewPoint(0, y), geo.NewPoint(100, y)}}
	}
	old := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{edge(1, 0), edge(2, 0), edge(3, 20)}}
	for _, tc := range []struct {
		name   string
		y2, y3 float64
		ok     bool
	}{
		{"same pair reordered", 0, 20, true},
		{"separate old pair", 10, 20, true},
		{"swap shared pair", 20, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{edge(3, tc.y3), edge(1, 0), edge(2, tc.y2)}}
			ok, err := PreservesSharedShafts(t.Context(), old, next)
			if err != nil || ok != tc.ok {
				t.Fatalf("PreservesSharedShafts = %v, %v; want %v", ok, err, tc.ok)
			}
		})
	}
}

func TestSharedShaftComparisonRejectsDiagonalRoutes(t *testing.T) {
	edge := func(id layoutgraph.EntityID, x1, y1, x2, y2 float64) *layoutgraph.Edge {
		return &layoutgraph.Edge{ID: id, Points: []*geo.Point{geo.NewPoint(x1, y1), geo.NewPoint(x2, y2)}}
	}
	orthogonal := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{edge(1, 0, 0, 100, 0), edge(2, 25, 20, 75, 20)}}
	diagonal := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{edge(1, 0, 0, 100, 100), edge(2, 25, 25, 75, 75)}}
	for _, tc := range []struct {
		name          string
		before, after *layoutgraph.Graph
	}{
		{"diagonal candidate", orthogonal, diagonal},
		{"diagonal incumbent", diagonal, orthogonal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := PreservesSharedShafts(t.Context(), tc.before, tc.after)
			if err != nil || ok {
				t.Fatalf("PreservesSharedShafts = %v, %v; want false, nil", ok, err)
			}
		})
	}
}
