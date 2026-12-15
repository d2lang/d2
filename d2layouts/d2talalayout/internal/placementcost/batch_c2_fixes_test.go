package placementcost

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestNodeSymmetryResolvesIncomingContainerAbductionFromRemoteChild(t *testing.T) {
	ctx := context.Background()

	run := func(incoming bool) float64 {
		g := layoutgraph.NewGraph()
		g.CellSize = 40

		c := layoutgraph.NewNode(1, 100, 100)
		c.TopLeft = geo.NewPoint(200, 150)
		g.AddNewNodeToContainer(nil, c)
		cInner := layoutgraph.NewNode(2, 40, 40)
		cInner.TopLeft = geo.NewPoint(230, 180)
		g.AddNewNodeToContainer(c, cInner)

		b := layoutgraph.NewNode(3, 100, 400)
		b.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, b)

		b1 := layoutgraph.NewNode(4, 40, 40)
		b1.TopLeft = geo.NewPoint(30, 60)
		g.AddNewNodeToContainer(b, b1)

		b2 := layoutgraph.NewNode(5, 40, 40)
		b2.TopLeft = geo.NewPoint(30, 300)
		g.AddNewNodeToContainer(b, b2)

		var abductions []*layoutgraph.EdgeAbduction
		for idx, child := range []*layoutgraph.Node{b1, b2} {
			if incoming {
				e := g.Connect(b, c)
				e.ID = layoutgraph.EntityID(10 + idx)
				abductions = append(abductions, &layoutgraph.EdgeAbduction{
					Edge: e, CurrentFrom: b, CurrentTo: c, OriginallyFrom: child,
				})
			} else {
				e := g.Connect(c, b)
				e.ID = layoutgraph.EntityID(10 + idx)
				abductions = append(abductions, &layoutgraph.EdgeAbduction{
					Edge: e, CurrentFrom: c, CurrentTo: b, OriginallyTo: child,
				})
			}
		}

		sym, err := NodeSymmetry(ctx, c, abductions)
		if err != nil {
			t.Fatal(err)
		}
		return sym
	}

	symOutgoing := run(false)
	symIncoming := run(true)
	if symIncoming <= 0 || math.Abs(symIncoming-symOutgoing) > 1e-9 {
		t.Fatalf("incoming container abduction symmetry = %.4f, outgoing = %.4f (expected equal and > 0)",
			symIncoming, symOutgoing)
	}
}
