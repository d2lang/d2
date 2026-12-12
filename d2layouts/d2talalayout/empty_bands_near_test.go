package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestCompactEmptyBandsRespectsLinkedPairs(t *testing.T) {
	for _, sameBlock := range []bool{true, false} {
		name := "split"
		if sameBlock {
			name = "move together"
		}
		t.Run(name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			add := func(x, y float64) *layoutgraph.Node {
				n := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 100, 60))
				n.TopLeft = geo.NewPoint(x, y)
				return n
			}
			a, b, c := add(0, 0), add(600, 0), add(600, 90)
			e := g.Connect(a, b)
			e.Points = geo.Route{geo.NewPoint(100, 30), geo.NewPoint(600, 30)}
			if sameBlock {
				b.AddNear(c)
			} else {
				b.AddNear(a)
			}
			changed, err := compactEmptyBands(t.Context(), g)
			if err != nil || changed != sameBlock {
				t.Fatalf("compaction changed=%v err=%v", changed, err)
			}
			if b.TopLeft.X != c.TopLeft.X || c.TopLeft.Y-b.TopLeft.Y != 90 || e.TargetPort().X != b.TopLeft.X {
				t.Fatal("relative position or attachment changed")
			}
			if sameBlock && b.TopLeft.X >= 600 || !sameBlock && b.TopLeft.X != 600 {
				t.Fatalf("unexpected linked node position %v", b.TopLeft)
			}
			if len(b.Nears) != 1 {
				t.Fatal("lost proximity link")
			}
		})
	}
}
