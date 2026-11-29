package routing

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestUnrelatedTracksCrossWithoutSharingAMiddleRun(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		h := layoutgraph.NewHierarchy()
		add := func(id int64, x, y, w, height float64) *layoutgraph.Node {
			n := g.AddNode(layoutgraph.NewNode(id, w, height))
			n.TopLeft = geo.NewPoint(x, y)
			n.Hierarchy = h
			return n
		}
		// Neither edge shares a terminal with the other. Their endpoint order
		// reverses across the gutter, so exactly one intersection is necessary.
		a := g.Connect(add(1, 0, 200, 48, 40), add(2, 220, 0, 48, 40))
		a.Points = shortcutTestPoints(24, 200, 24, 100, 244, 100, 244, 40)
		b := g.Connect(add(3, 60, 0, 48, 40), add(4, 290, 200, 48, 40))
		b.Points = shortcutTestPoints(84, 40, 84, 100, 314, 100, 314, 200)
		a.TargetArrowhead, b.TargetArrowhead = layoutgraph.TriangleArrowhead, layoutgraph.TriangleArrowhead
		if blocked {
			add(5, 150, 62, 26, 37)
			add(6, 150, 101, 26, 37)
		}
		if err := SeparateHierarchyTracks(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		shared := balanceCollinearOverlap(a.Points[1], a.Points[2], b.Points[1], b.Points[2])
		if blocked && shared != 160 || !blocked && shared != 0 {
			t.Errorf("obstacles %t: shared length = %v", blocked, shared)
		}
		if !blocked && !straightSegmentsCross(a.Points[1], a.Points[2], b.Points[0], b.Points[1]) && !straightSegmentsCross(a.Points[2], a.Points[3], b.Points[1], b.Points[2]) {
			t.Fatal("expected the separated routes to cross in the interior of both shafts")
		}
	}
}
