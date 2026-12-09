package d2talalayout

import "testing"

// K3,3 always has a crossing. Sightlines can remove all of its bends
// unless the user specified a direction or labeled a connection.
func TestSightlinesIntegration(t *testing.T) {
	const mesh = "a -> b -> c -> d -> e -> f -> a; a -> d; b -> e; c -> f"
	for _, tc := range []struct {
		name, source string
		direct       bool
	}{
		{"free mesh", mesh, true},
		{"explicit direction", "direction: right\n" + mesh, false},
		{"edge label", mesh + ": reply", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := handoffGraph(t, tc.source)
			if err := Layout(t.Context(), g, &Options{Seeds: []int64{1}}); err != nil {
				t.Fatal(err)
			}
			diagonal := false
			for _, e := range g.Edges {
				if len(e.Route) < 2 || tc.direct && len(e.Route) != 2 {
					t.Fatalf("%s to %s has %d route points", e.Src.ID, e.Dst.ID, len(e.Route))
				}
				for i, p := range e.Route[1:] {
					q := e.Route[i]
					if p.X != q.X && p.Y != q.Y {
						diagonal = true
					}
				}
			}
			if diagonal != tc.direct {
				t.Fatalf("found diagonal links = %v, want %v", diagonal, tc.direct)
			}
		})
	}
}
