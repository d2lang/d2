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

func TestEquidistanceSkipsLongSpanLargeShift(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		// 1. Long asymmetric span: backGap=60, frontGap=944 -> halfGap=502 (>375), shift=442 (>150).
		// Equidistance must not rip mid away from back across an empty void.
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
		back := add(1, 0, 0, 120, 66)
		mid := add(2, 0, 126, 120, 120)
		front := add(3, 0, 1190, 120, 120)
		g.Connect(back, mid)
		g.Connect(mid, front)

		origMid := *mid.TopLeft
		moved, err := Equidistance(t.Context(), g)
		if err != nil {
			t.Fatalf("transpose %t: Equidistance failed: %v", transpose, err)
		}
		if moved || *mid.TopLeft != origMid {
			t.Fatalf("transpose %t: expected long-span large shift to be skipped; moved=%t mid=%v want=%v",
				transpose, moved, *mid.TopLeft, origMid)
		}

		// 2. Moderate span: backGap=80, frontGap=240 -> halfGap=160 (<=375), shift=80.
		// Equidistance must still center mid cleanly.
		gMod := layoutgraph.NewGraph()
		addMod := func(id int64, x, y, w, h float64) *layoutgraph.Node {
			if transpose {
				x, y = y, x
				w, h = h, w
			}
			n := gMod.AddNode(layoutgraph.NewNode(id, w, h))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		mBack := addMod(1, 0, 0, 120, 66)
		mMid := addMod(2, 0, 146, 120, 100)
		mFront := addMod(3, 0, 486, 120, 100)
		gMod.Connect(mBack, mMid)
		gMod.Connect(mMid, mFront)

		movedMod, err := Equidistance(t.Context(), gMod)
		if err != nil || !movedMod {
			t.Fatalf("transpose %t: expected moderate span to center; moved=%t err=%v", transpose, movedMod, err)
		}
		wantPos := 226.0
		gotPos := mMid.TopLeft.Y
		if transpose {
			gotPos = mMid.TopLeft.X
		}
		if gotPos != wantPos {
			t.Fatalf("transpose %t: moderate span centered pos = %.1f, want %.1f", transpose, gotPos, wantPos)
		}

		// 3. Long span with modest shift: backGap=400, frontGap=500 -> halfGap=450 (>375), shift=50 (<=150).
		// Gentle centering nudge between already-spaced neighbors must still apply.
		gNudge := layoutgraph.NewGraph()
		addNudge := func(id int64, x, y, w, h float64) *layoutgraph.Node {
			if transpose {
				x, y = y, x
				w, h = h, w
			}
			n := gNudge.AddNode(layoutgraph.NewNode(id, w, h))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		nBack := addNudge(1, 0, 0, 120, 66)
		nMid := addNudge(2, 0, 466, 120, 100)
		nFront := addNudge(3, 0, 1066, 120, 100)
		gNudge.Connect(nBack, nMid)
		gNudge.Connect(nMid, nFront)

		movedNudge, err := Equidistance(t.Context(), gNudge)
		if err != nil || !movedNudge {
			t.Fatalf("transpose %t: expected modest shift on wide span to center; moved=%t err=%v", transpose, movedNudge, err)
		}
		wantNudge := 516.0
		gotNudge := nMid.TopLeft.Y
		if transpose {
			gotNudge = nMid.TopLeft.X
		}
		if gotNudge != wantNudge {
			t.Fatalf("transpose %t: modest-shift wide span pos = %.1f, want %.1f", transpose, gotNudge, wantNudge)
		}

		// 4. Exact threshold boundaries:
		// (a) halfGap == maxEquidistanceGap (375), shift == 200 (> 150) -> still centers.
		// (b) halfGap == 376 (> 375), shift == maxEquidistanceShift (150) -> still centers.
		// (c) halfGap == 376 (> 375), shift == 151 (> 150) -> skipped.
		for _, tc := range []struct {
			name     string
			backGap  float64
			frontGap float64
			wantMove bool
		}{
			{"halfGap_at_limit", 175, 575, true},      // halfGap=375, shift=200
			{"shift_at_limit", 226, 526, true},        // halfGap=376, shift=150
			{"both_just_over_limit", 225, 527, false}, // halfGap=376, shift=151
		} {
			gB := layoutgraph.NewGraph()
			addB := func(id int64, x, y, w, h float64) *layoutgraph.Node {
				if transpose {
					x, y = y, x
					w, h = h, w
				}
				n := gB.AddNode(layoutgraph.NewNode(id, w, h))
				n.TopLeft = geo.NewPoint(x, y)
				return n
			}
			b0 := addB(1, 0, 0, 100, 60)
			b1 := addB(2, 0, 60+tc.backGap, 100, 100)
			b2 := addB(3, 0, 60+tc.backGap+100+tc.frontGap, 100, 60)
			gB.Connect(b0, b1)
			gB.Connect(b1, b2)

			origB1 := *b1.TopLeft
			mv, err := Equidistance(t.Context(), gB)
			if err != nil {
				t.Fatalf("transpose %t %s: Equidistance error: %v", transpose, tc.name, err)
			}
			if mv != tc.wantMove {
				t.Fatalf("transpose %t %s: moved=%t, want %t (pos %v -> %v)", transpose, tc.name, mv, tc.wantMove, origB1, *b1.TopLeft)
			}
		}

		// 5. Multi-pass 4-node chain A-B-C-D (A-B=60, B-C=60, C-D=1000):
		// Equidistance runs multiple passes and must not ratchet B or C into the 1000px void.
		gChain := layoutgraph.NewGraph()
		addC := func(id int64, x, y, w, h float64) *layoutgraph.Node {
			if transpose {
				x, y = y, x
				w, h = h, w
			}
			n := gChain.AddNode(layoutgraph.NewNode(id, w, h))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		ca := addC(1, 0, 0, 100, 60)
		cb := addC(2, 0, 120, 100, 60)
		cc := addC(3, 0, 240, 100, 60)
		cd := addC(4, 0, 1300, 100, 60)
		gChain.Connect(ca, cb)
		gChain.Connect(cb, cc)
		gChain.Connect(cc, cd)

		origB, origC := *cb.TopLeft, *cc.TopLeft
		movedChain, err := Equidistance(t.Context(), gChain)
		if err != nil {
			t.Fatalf("transpose %t chain: Equidistance error: %v", transpose, err)
		}
		if movedChain || *cb.TopLeft != origB || *cc.TopLeft != origC {
			t.Fatalf("transpose %t chain: expected 4-node chain not to ratchet into long void; moved=%t B=%v(want %v) C=%v(want %v)",
				transpose, movedChain, *cb.TopLeft, origB, *cc.TopLeft, origC)
		}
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
