package packing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestNewPackingFrameTracksFixedOutsideIconsWithoutOutsideLabels(t *testing.T) {
	guard, err := limits.NewWorkGuard(context.Background(), "TestNewPackingFrameIcons", 10000)
	if err != nil {
		t.Fatal(err)
	}

	g := layoutgraph.NewGraph()
	g.CellSize = 40

	a := layoutgraph.NewNode(1, 100, 80)
	a.SetShape(shape.SQUARE_TYPE)
	a.TopLeft = geo.NewPoint(0, 100)
	a.Icon = &layoutgraph.Icon{Position: label.OutsideTopCenter}
	a.Icon.FixPosition()
	g.AddNewNodeToContainer(nil, a)

	// Place b directly on top of a's outside-top icon band.
	b := layoutgraph.NewNode(2, 100, 80)
	b.SetShape(shape.SQUARE_TYPE)
	b.TopLeft = geo.NewPoint(0, 10)
	g.AddNewNodeToContainer(nil, b)

	frame, err := newPackingFrame(nil, layoutgraph.Nodes{a, b}, true, guard)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.decorations.first.decorations) != 1 {
		t.Fatalf("expected 1 tracked outside-icon decoration, got %d", len(frame.decorations.first.decorations))
	}
	score, err := frame.score(layoutgraph.Nodes{a, b}, guard)
	if err != nil {
		t.Fatal(err)
	}
	if score.decorationBodyOverlaps == 0 {
		t.Fatalf("expected fixed outside icon overlapping sibling body to be scored, got decorationBodyOverlaps=0")
	}
}
