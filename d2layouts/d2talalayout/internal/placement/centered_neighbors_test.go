package placement

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

func TestBalanceSymmetryUsesExactPeerCenterline(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		add := func(id int64, x, y, w, h float64) *layoutgraph.Node {
			if transpose {
				x, y = y, x
				w, h = h, w
			}
			n := g.AddNode(layoutgraph.NewNode(id, w, h))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		hub := add(1, 300, 400, 80, 60)
		neighbors := layoutgraph.Nodes{add(2, 0, 220, 80, 60), add(3, 250, 200, 80, 100), add(4, 375, 220, 80, 60)}
		for _, n := range neighbors {
			g.Connect(hub, n)
		}
		if placementcost.AxisScore(neighbors) <= 1 {
			t.Fatal("fixture must retain the mixed-size placement bonus")
		}
		if err := BalanceSymmetry(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		center := hub.Center()
		if (!transpose && center.X != 227) || (transpose && center.Y != 227) {
			t.Fatalf("transpose %t: hub center %v", transpose, center)
		}
	}
}

func TestEquidistanceDoesNotReportAlreadyCenteredNodeAsMoved(t *testing.T) {
	g := layoutgraph.NewGraph()
	for i := range 3 {
		n := g.AddNode(layoutgraph.NewNode(int64(i+1), 40, 40))
		n.TopLeft = geo.NewPoint(float64(120*i), 0)
		if i > 0 {
			g.Connect(g.Nodes[i-1], n)
		}
	}
	moved, err := Equidistance(t.Context(), g)
	if err != nil || moved {
		t.Fatalf("already centered: moved=%t, err=%v", moved, err)
	}
}

func TestAlignAndBalanceSymmetryPreserveOppositeSideOpenFan(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		add := func(id int64, x, y, w, h float64) *layoutgraph.Node {
			if transpose {
				x, y = y, x
				w, h = h, w
			}
			n := g.AddNode(layoutgraph.NewNode(id, w, h))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		a := add(1, 50, 0, 54, 66)
		hub := add(2, 0, 140, 154, 66)
		c := add(3, 0, 280, 54, 66)
		e := add(4, 154, 280, 54, 66)
		f := add(5, 154, 420, 54, 66)
		g.Connect(a, hub)
		g.Connect(hub, c)
		g.Connect(hub, e)
		g.Connect(e, f)

		if err := Align(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		if err := BalanceSymmetry(t.Context(), g); err != nil {
			t.Fatal(err)
		}

		coord := func(n *layoutgraph.Node) float64 {
			if transpose {
				return n.Center().Y
			}
			return n.Center().X
		}
		fanMid := (coord(c) + coord(e)) / 2
		if math.Abs(coord(hub)-fanMid) > 1 || math.Abs(coord(a)-coord(hub)) > 1 {
			t.Fatalf("transpose %t: expected a, hub, and {c,e} to share centerline; got a=%.1f hub=%.1f fanMid=%.1f (c=%.1f e=%.1f)",
				transpose, coord(a), coord(hub), fanMid, coord(c), coord(e))
		}
		if math.Abs(coord(e)-coord(f)) > 1 {
			t.Fatalf("transpose %t: expected f to stay aligned with e; got e=%.1f f=%.1f", transpose, coord(e), coord(f))
		}
	}
}

func TestBalanceSymmetrySkipsConnectedTriangleLoop(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		add := func(id int64, x, y, w, h float64) *layoutgraph.Node {
			if transpose {
				x, y = y, x
				w, h = h, w
			}
			n := g.AddNode(layoutgraph.NewNode(id, w, h))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		// Retry loop: err500 above retry, connected pair exec -> ok -> audit below retry.
		err500 := add(1, 0, 0, 140, 66)
		retry := add(2, 0, 140, 140, 66)
		exec := add(3, 0, 280, 140, 66)
		ok := add(4, 220, 280, 140, 66)
		audit := add(5, 440, 280, 140, 66)
		g.Connect(retry, err500)
		g.Connect(retry, exec)
		g.Connect(exec, ok)
		g.Connect(ok, retry)
		g.Connect(ok, audit)

		origExec := *exec.TopLeft
		origOk := *ok.TopLeft
		origRetry := *retry.TopLeft
		if err := BalanceSymmetry(t.Context(), g); err != nil {
			t.Fatal(err)
		}
		if *exec.TopLeft != origExec || *ok.TopLeft != origOk || *retry.TopLeft != origRetry {
			t.Fatalf("transpose %t: connected triangle loop shifted: retry=%v (want %v) exec=%v (want %v) ok=%v (want %v)",
				transpose, *retry.TopLeft, origRetry, *exec.TopLeft, origExec, *ok.TopLeft, origOk)
		}
	}
}
