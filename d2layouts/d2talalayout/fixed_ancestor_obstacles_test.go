package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

func TestFixedAncestorSubgraphAvoidsFixedSibling(t *testing.T) {
	const src = `A: {
  top: 0
  left: 0

  B: {
    top: 50
    left: 0
    aaa <-> bbbbbbbb
    bbbbbbbb
    dddd <-> aaa

    n1 -> n2 -> n3 -> n4
  }

  C: {
    style.fill: "#fff"
    shape: queue
    top: 300
    left: 0
    width: 500
    eeeeeeeeeee: {top: 0; left: 0; shape: queue}
  }
}`
	d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
	var b, c *d2target.Shape
	for i := range d.Shapes {
		switch d.Shapes[i].ID {
		case "A.B":
			b = &d.Shapes[i]
		case "A.C":
			c = &d.Shapes[i]
		}
	}
	if b == nil || c == nil {
		t.Fatalf("missing A.B or A.C in compiled diagram")
	}
	if b.Pos.Y+b.Height > c.Pos.Y {
		t.Fatalf("A.B (%d,%d %dx%d) overlaps fixed sibling A.C (%d,%d %dx%d)",
			b.Pos.X, b.Pos.Y, b.Width, b.Height, c.Pos.X, c.Pos.Y, c.Width, c.Height)
	}
}

func TestFixedGrandchildPropagatesAncestorObstacle(t *testing.T) {
	// outer@(0,0) contains fixed inner@(0,0) which holds two disconnected horizontal
	// chains (a1->a2->a3->a4 and b1->b2->b3->b4). Fixed blocker sits at (0, 350)
	// outside outer:
	//   - Stacked vertically inside inner: outer reaches y=392 > 350 (overlaps blocker).
	//   - Placed side-by-side inside inner: outer reaches y=306 <= 350 (zero overlap).
	// Without propagating blocker down through outer into inner with both levels'
	// container padding, inner stacks the chains vertically and slams outer into blocker.
	const src = `outer: {
  top: 0
  left: 0
  inner: {
    top: 0
    left: 0
    direction: right
    a1 -> a2 -> a3 -> a4
    b1 -> b2 -> b3 -> b4
  }
}
blocker: {
  top: 350
  left: 0
  width: 600
  height: 100
}`
	d := compileRoutingDiagram(t, t.Context(), src, 1, nil)
	var outer, blocker *d2target.Shape
	for i := range d.Shapes {
		switch d.Shapes[i].ID {
		case "outer":
			outer = &d.Shapes[i]
		case "blocker":
			blocker = &d.Shapes[i]
		}
	}
	if outer == nil || blocker == nil {
		t.Fatalf("missing outer or blocker in compiled diagram")
	}
	if outer.Pos.Y+outer.Height > blocker.Pos.Y {
		t.Fatalf("outer (%d,%d %dx%d) overlapped fixed sibling blocker (%d,%d %dx%d)",
			outer.Pos.X, outer.Pos.Y, outer.Width, outer.Height, blocker.Pos.X, blocker.Pos.Y, blocker.Width, blocker.Height)
	}
}
