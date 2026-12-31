package layoutgraph

import (
	"context"
	"slices"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridRouteBounds(t *testing.T) {
	b := NewRouteBounds()
	b.Include(geo.NewPoint(40, 10))
	b.Include(geo.NewPoint(10, 30))
	merged := BoxRouteBounds(geo.Box{TopLeft: geo.NewPoint(10, 20), Width: 12, Height: 10})
	merged.IncludeBox(geo.Box{})
	merged.Extend(BoxRouteBounds(geo.Box{TopLeft: geo.NewPoint(20, 10), Width: 20, Height: 5}))
	if merged != b {
		t.Fatalf("combined obstacle bounds %v, want %v", merged, b)
	}
	touch, distant, inside := NewNode(1, 10, 10), NewNode(2, 10, 10), NewNode(3, 20, 10)
	touch.TopLeft, distant.TopLeft, inside.TopLeft = geo.NewPoint(0, 0), geo.NewPoint(41, 20), geo.NewPoint(15, 15)
	step := func() error { return nil }
	nodes, err := b.Nodes(Nodes{touch, distant, inside}, step)
	if err != nil || !slices.Equal(nodes, Nodes{touch, inside}) {
		t.Fatalf("contact or order lost: %v, %v", nodes, err)
	}
	if !b.Contains(inside.Box, 5) || b.Contains(inside.Box, 6) {
		t.Fatal("padded candidate at window boundary")
	}
	outside := &Edge{Points: []*geo.Point{geo.NewPoint(-1, 5), geo.NewPoint(100, 5)}}
	crossing := &Edge{Points: []*geo.Point{geo.NewPoint(1, 1), geo.NewPoint(1, 19), geo.NewPoint(80, 19)}}
	tangent := &Edge{Points: []*geo.Point{geo.NewPoint(40, -20), geo.NewPoint(40, 40)}}
	edges, err := b.Edges(Edges{nil, crossing, outside, tangent}, step)
	if err != nil || !slices.Equal(edges, Edges{crossing, tangent}) {
		t.Fatalf("crossing or order lost: %v, %v", edges, err)
	}
	cancel := func() error { return context.Canceled }
	if _, err := b.Nodes(nodes, cancel); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := b.Edges(edges, cancel); err != context.Canceled {
		t.Fatal(err)
	}
}
