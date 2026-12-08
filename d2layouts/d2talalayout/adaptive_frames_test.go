package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func paddingFrame(g *layoutgraph.Graph, parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
	n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
	n.TopLeft = geo.NewPoint(x, y)
	g.AddNewNodeToContainer(parent, n)
	return n
}

func TestCompactFramePaddingNested(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	outer := paddingFrame(g, nil, 0, 0, 320, 300)
	inner := paddingFrame(g, outer, 60, 60, 200, 180)
	leaf := paddingFrame(g, inner, 120, 120, 80, 60)
	for _, f := range []*layoutgraph.Node{inner, outer} {
		f.Label = &layoutgraph.Label{Text: "Title", Position: label.InsideTopCenter, Width: 55, Height: 36}
	}
	ok, err := compactFramePadding(t.Context(), g)
	if err != nil || !ok {
		t.Fatalf("compaction = %v, %v", ok, err)
	}
	for _, c := range []*layoutgraph.Node{inner, leaf} {
		p := c.Container
		x, y := c.TopLeft.X-p.TopLeft.X, c.TopLeft.Y-p.TopLeft.Y
		if x != 34 || p.Width-c.Width-x != 34 || y != 60 || p.Height-c.Height-y != 34 {
			t.Fatalf("unbalanced frame around %d: %+v / %+v", c.ID, p.Box, c.Box)
		}
	}
	if leaf.Width != 80 || leaf.Height != 60 {
		t.Fatal("changed leaf dimensions")
	}
	if ok, err := compactFramePadding(t.Context(), g); ok || err != nil {
		t.Fatalf("second pass = %v,%v", ok, err)
	}
}

func TestCompactFramePaddingProtected(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(*layoutgraph.Node)
	}{
		{"authored width", func(n *layoutgraph.Node) { n.DesiredWidth = new(n.Width) }},
		{"authored height", func(n *layoutgraph.Node) { n.DesiredHeight = new(n.Height) }},
		{"outside label", func(n *layoutgraph.Node) {
			n.Label = &layoutgraph.Label{Text: "fixed", Width: 78, Height: 18, Position: label.OutsideTopCenter}
		}},
		{"icon", func(n *layoutgraph.Node) { n.InitIcon() }},
		{"circle", func(n *layoutgraph.Node) { n.SetShape(shape.CIRCLE_TYPE) }},
		{"connected", func(n *layoutgraph.Node) {
			to := paddingFrame(n.Graph, nil, 300, 80, 60, 60)
			e := n.Graph.Connect(n, to)
			e.Points = geo.Route{geo.NewPoint(200, 110), geo.NewPoint(300, 110)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			frame := paddingFrame(g, nil, 0, 0, 200, 200)
			leaf := paddingFrame(g, frame, 60, 60, 80, 80)
			tc.setup(frame)
			if ok, err := compactFramePadding(t.Context(), g); ok || err != nil {
				t.Fatalf("changed protected frame = %v, %v", ok, err)
			}
			if frame.Width != 200 || frame.Height != 200 || leaf.TopLeft.X != 60 || leaf.TopLeft.Y != 60 {
				t.Fatal("rejected trial leaked geometry")
			}
		})
	}
}

func TestCompactFramePaddingKeepsRouteAndWideTitle(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	f := paddingFrame(g, nil, 0, 0, 200, 180)
	f.Label = &layoutgraph.Label{Text: "Title", Width: 170, Height: 36, Position: label.InsideTopCenter}
	leaf := paddingFrame(g, f, 60, 60, 80, 60)
	dest := paddingFrame(g, nil, 345, 60, 73.2, 60)
	e := g.Connect(leaf, dest)
	e.Points = geo.Route{geo.NewPoint(140, 90), geo.NewPoint(345, 90)}
	e.Label = &layoutgraph.Label{Text: "text", Width: 34, Height: 20, Position: label.OutsideTopCenter}
	if ok, err := compactFramePadding(t.Context(), g); !ok || err != nil {
		t.Fatalf("compaction = %v, %v", ok, err)
	}
	if f.Width != 200 || f.Height != 154 || dest.Width != 73.2 || e.SourcePort().X != 140 || e.TargetPort().X != 345 {
		t.Fatal("expected only the bottom margin to shrink")
	}
}

func TestCompactFramePaddingCenteredFork(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	f := paddingFrame(g, nil, 0, 0, 200, 180)
	a := paddingFrame(g, f, 60, 60, 80, 60)
	b := paddingFrame(g, nil, 340, 0, 80, 60)
	c := paddingFrame(g, nil, 340, 120, 80, 60)
	stem := geo.NewPoint(240, 90)
	for _, to := range []*layoutgraph.Node{b, c} {
		e := g.Connect(a, to)
		y := to.TopLeft.Y + 30
		e.Points = geo.Route{geo.NewPoint(140, 90), stem, geo.NewPoint(240, y), geo.NewPoint(340, y)}
	}
	// Only the left approach can shrink. Both rows block the vertical axis.
	if ok, err := compactFramePadding(t.Context(), g); ok || err != nil {
		t.Fatalf("unbalanced shared fork = %v, %v", ok, err)
	}
	if stem.X != 240 || f.Width != 200 || a.TopLeft.X != 60 {
		t.Fatal("moved a centered fork")
	}
}

func TestCompactFramePaddingCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := compactFramePadding(ctx, layoutgraph.NewGraph()); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled pass = %v,%v", ok, err)
	}
}

func TestCompactFramePaddingRollsBackCrowdedLabel(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	frame := paddingFrame(g, nil, 0, 0, 200, 180)
	child := paddingFrame(g, frame, 60, 60, 80, 60)
	// The text fits the old frame, but touches a side wall or the bottom
	// when either axis contracts, even at the more generous trial padding.
	child.Label = &layoutgraph.Label{Text: "Outside", Width: 154, Height: 28, Position: label.OutsideBottomCenter}
	if ok, err := compactFramePadding(t.Context(), g); ok || err != nil {
		t.Fatalf("crowded label = %v, %v", ok, err)
	}
	if frame.Width != 200 || frame.Height != 180 || child.TopLeft.X != 60 || child.TopLeft.Y != 60 {
		t.Fatal("rejected trial leaked geometry")
	}
}

func TestCompactFramePaddingSpanningConstraint(t *testing.T) {
	t.Parallel()
	// A rigid path covers the latter half of two nested padding intervals.
	// Discovering the constraint at its far endpoint must also restore its
	// interior tracks while keeping the usable space on each side.
	off := frameOffsets([]frameSpan{{0, 180, 96, true}, {60, 120, 24, true}, {60, 180, 0, false}, {180, 240, 26, true}})
	if off[0] != 0 || off[60] != 36 || off[120] != 36 || off[180] != 36 || off[240] != 62 {
		t.Fatalf("unexpected offsets: %v", off)
	}
}

func TestCompactFramePaddingChildDecoration(t *testing.T) {
	t.Parallel()
	for _, position := range []label.Position{label.BorderTopLeft, label.OutsideRightMiddle} {
		for _, icon := range []bool{false, true} {
			g := layoutgraph.NewGraph()
			frame := paddingFrame(g, nil, 0, 0, 200, 200)
			child := paddingFrame(g, frame, 60, 60, 80, 80)
			if icon {
				child.InitIcon()
				child.Icon.Position = position
			} else {
				child.Label = &layoutgraph.Label{Text: "Name", Width: 24, Height: 16, Position: position}
			}
			if moved, err := compactFramePadding(t.Context(), g); err != nil || moved || frame.Width != 200 || frame.Height != 200 {
				t.Fatalf("changed a frame fitted around a child decoration (position %v, icon %v): %v", position, icon, err)
			}
		}
	}
}
