package labeling

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestContainerTitleIgnoresInvisibleWire(t *testing.T) {
	for _, hidden := range []bool{true, false} {
		g := layoutgraph.NewGraph()
		client := g.AddNode(layoutgraph.NewNode(1, 80, 60))
		client.TopLeft = geo.NewPoint(60, 0)
		group := g.AddNode(layoutgraph.NewNode(2, 200, 180))
		group.TopLeft = geo.NewPoint(0, 180)
		group.Label = &layoutgraph.Label{Text: "Services", Width: 100, Height: 30}
		api := layoutgraph.NewNode(3, 80, 60)
		api.TopLeft = geo.NewPoint(60, 240)
		g.AddNewNodeToContainer(group, api)
		wire := g.Connect(client, api)
		wire.Points = geo.Route{geo.NewPoint(100, 60), geo.NewPoint(100, 240)}
		wire.IsInvisible = hidden
		Initialize(g)
		if err := Place(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		if got := group.Label.Position; (got == label.InsideTopCenter) != hidden {
			t.Errorf("invisible=%t: container title at %v, should use top center only for the hidden wire", hidden, got)
		}
	}
}

func TestNewEdgeCaptionIgnoresInvisibleIcon(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := g.AddNode(layoutgraph.NewNode(1, 40, 40))
	b := g.AddNode(layoutgraph.NewNode(2, 40, 40))
	a.TopLeft, b.TopLeft = geo.NewPoint(0, 100), geo.NewPoint(340, 100)
	wire := g.Connect(a, b)
	wire.Points = geo.Route{geo.NewPoint(40, 120), geo.NewPoint(340, 120)}
	wire.Label = &layoutgraph.Label{Text: "submit", Width: 60, Height: 16}
	place := func() label.Position {
		t.Helper()
		wire.Label.Position, wire.LabelPercentage = label.Unset, 0
		if err := PlaceNewEdges(t.Context(), g, g.Edges); err != nil {
			t.Fatal(err)
		}
		return wire.Label.Position
	}
	initial := place()
	n := g.AddNode(layoutgraph.NewNode(3, 80, 60))
	n.TopLeft = geo.NewPoint(150, 30)
	n.Icon = &layoutgraph.Icon{Position: label.OutsideBottomCenter}
	n.IsInvisible = true
	if got := place(); got != initial {
		t.Errorf("invisible icon moved caption from %v to %v", initial, got)
	}
	n.IsInvisible = false
	if got := place(); got == initial {
		t.Errorf("visible icon should displace the caption at %v", got)
	}
}
