package engine

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestPolishProtrudingExternalLeavesRollbackPreservesContainerTopLeft(t *testing.T) {
	// Construct a container with a leaf protruding >40px on the left and a
	// peer below it, plus an external blocker positioned so shrinking the
	// container triggers containerCollidesExternal or fails the 30px width
	// threshold, forcing rollback of cont.Box.
	// On rollback, cont.TopLeft must be restored to its exact pre-trial point
	// (previously shallow-copied geo.Box aliased *geo.Point and left TopLeft shifted).
	g := layoutgraph.NewGraph()
	add := func(id layoutgraph.EntityID, parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(parent, n)
		return n
	}

	cont := add(1, nil, 0, 0, 0, 0)
	// Two main children forming otherMinX=200..otherMaxX=500.
	c1 := add(2, cont, 200, 60, 100, 60)
	c2 := add(3, cont, 400, 60, 100, 60)
	// Protruding leaf on the left (X=100, width=60 -> protrudesLeft since 100 < 200-40).
	// Moving it right to X=320 leaves a sibling/container shrink, but place a
	// 4th child at X=115 so cont only shrinks by 15px (< 30px threshold), forcing rollback!
	leaf := add(4, cont, 100, 60, 60, 60)
	_ = add(5, cont, 115, 160, 80, 60)
	cont.WrapChildren()

	extPeer := add(6, nil, 100, 340, 420, 60)
	e := g.Connect(leaf, extPeer)
	e.ID = 10
	e.Points = []*geo.Point{geo.NewPoint(130, 120), geo.NewPoint(130, 340)}
	_ = g.Connect(c1, c2)

	origTL := *cont.TopLeft
	origW, origH := cont.Width, cont.Height
	origLeafX := leaf.TopLeft.X

	guard, err := limits.NewWorkGuard(t.Context(), "test-polish-rollback", 100000)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := polishProtrudingExternalLeaves(g, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatalf("expected rollback when container shrinks by < 30px")
	}
	if cont.TopLeft.X != origTL.X || cont.TopLeft.Y != origTL.Y || cont.Width != origW || cont.Height != origH {
		t.Fatalf("rollback corrupted container box: got (%v,%v %vx%v), want (%v,%v %vx%v)",
			cont.TopLeft.X, cont.TopLeft.Y, cont.Width, cont.Height, origTL.X, origTL.Y, origW, origH)
	}
	if leaf.TopLeft.X != origLeafX {
		t.Fatalf("rollback did not restore leaf X: got %v, want %v", leaf.TopLeft.X, origLeafX)
	}
}
