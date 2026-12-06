package d2talalayout

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestStructuralTrialImprovesGuardsReadabilityAndAreaBlowup(t *testing.T) {
	cleanGraph := func(w, h float64, withLabelOverlap, withRouteObstruction bool) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		a := g.AddNode(layoutgraph.NewNode(1, 80, 40))
		a.TopLeft = geo.NewPoint(0, 0)
		b := g.AddNode(layoutgraph.NewNode(2, 80, 40))
		b.TopLeft = geo.NewPoint(w-80, h-40)
		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(80, 20), geo.NewPoint(w-80, h-20)}
		if withLabelOverlap {
			// Put a wide label squarely over node b so TextOcclusions > 0.
			e.Label = &layoutgraph.Label{Text: "occluding label", Position: label.UnlockedMiddle, Width: 120, Height: 30}
			e.LabelPercentage = 0.99
		}
		if withRouteObstruction {
			obs := g.AddNode(layoutgraph.NewNode(3, 40, 40))
			obs.TopLeft = geo.NewPoint(w/2-20, h/2-20)
		}
		return g
	}

	incumbent := seedResult{
		graph: cleanGraph(400, 200, false, false),
		score: layoutScore{penalty: 10, area: 80_000},
	}

	// 1. Reasonable area growth (1.20x) with no readability regressions is accepted.
	okCand := seedResult{
		graph: cleanGraph(480, 200, false, false),
		score: layoutScore{penalty: 8, area: 96_000},
	}
	if ok, err := structuralTrialImproves(t.Context(), incumbent, okCand); err != nil || !ok {
		t.Fatalf("expected modest-area clean trial to be accepted; ok=%v err=%v", ok, err)
	}

	// 2. Large area blowup (> 1.35x) without resolving any hard defect is rejected.
	bloatedCand := seedResult{
		graph: cleanGraph(800, 200, false, false),
		score: layoutScore{penalty: 8, area: 160_000},
	}
	if ok, err := structuralTrialImproves(t.Context(), incumbent, bloatedCand); err != nil || ok {
		t.Fatalf("expected 2x area blowup trial to be rejected; ok=%v err=%v", ok, err)
	}

	// 3. New TextOcclusion regression is rejected even with smaller area.
	occludedCand := seedResult{
		graph: cleanGraph(220, 40, true, false),
		score: layoutScore{penalty: 5, area: 8_800},
	}
	if ok, err := structuralTrialImproves(t.Context(), incumbent, occludedCand); err != nil || ok {
		t.Fatalf("expected trial introducing TextOcclusion to be rejected; ok=%v err=%v", ok, err)
	}

	// 4. Resolving a hard defect permits > 1.35x area growth.
	occludedIncumbent := seedResult{
		graph: cleanGraph(220, 40, true, false),
		score: layoutScore{penalty: 10, area: 8_800},
	}
	resolvedCand := seedResult{
		graph: cleanGraph(480, 200, false, false),
		score: layoutScore{penalty: 8, area: 96_000},
	}
	if ok, err := structuralTrialImproves(t.Context(), occludedIncumbent, resolvedCand); err != nil || !ok {
		t.Fatalf("expected trial resolving TextOcclusion to be accepted despite >1.35x area; ok=%v err=%v", ok, err)
	}

	// 5. Trading one hard defect for another (-1 TextOcclusion, +1 RouteObstruction) is rejected.
	tradedCand := seedResult{
		graph: cleanGraph(400, 40, false, true),
		score: layoutScore{penalty: 5, area: 16_000},
	}
	if ok, err := structuralTrialImproves(t.Context(), occludedIncumbent, tradedCand); err != nil || ok {
		t.Fatalf("expected trial trading TextOcclusion for RouteObstruction to be rejected; ok=%v err=%v", ok, err)
	}

	// 6. Non-finite (NaN / +Inf) candidate area is always rejected.
	for _, badArea := range []float64{math.NaN(), math.Inf(1)} {
		badCand := seedResult{
			graph: cleanGraph(400, 200, false, false),
			score: layoutScore{penalty: 5, area: badArea},
		}
		if ok, err := structuralTrialImproves(t.Context(), occludedIncumbent, badCand); err != nil || ok {
			t.Fatalf("expected non-finite candidate area %v to be rejected; ok=%v err=%v", badArea, ok, err)
		}
	}

	// 7. Canceled context propagates context.Canceled.
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := structuralTrialImproves(canceledCtx, incumbent, okCand); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled propagation; ok=%v err=%v", ok, err)
	}
}

func TestParallelLabelLanesWideningInvariants(t *testing.T) {
	t.Run("isSelfContainedTopContainer_rejects_border_edges", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		c := g.AddNode(layoutgraph.NewNode(1, 200, 200))
		c.TopLeft = geo.NewPoint(0, 0)
		c.SetContainer(true)
		a := layoutgraph.NewNode(2, 60, 40)
		a.TopLeft = geo.NewPoint(60, 60)
		g.AddNewNodeToContainer(c, a)

		if !isSelfContainedTopContainer(g, c) {
			t.Fatalf("expected empty-edge top container to be self-contained")
		}
		g.Connect(c, a)
		if isSelfContainedTopContainer(g, c) {
			t.Fatalf("expected edge attached directly to container border to disqualify self-contained widening")
		}
	})

	t.Run("bundleHorizontalObstacles_ignores_exterior_siblings_for_flanked_middle_container", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		left := g.AddNode(layoutgraph.NewNode(1, 120, 240))
		left.TopLeft = geo.NewPoint(0, 0)
		mid := g.AddNode(layoutgraph.NewNode(2, 180, 240))
		mid.TopLeft = geo.NewPoint(140, 0)
		mid.SetContainer(true)
		right := g.AddNode(layoutgraph.NewNode(3, 120, 240))
		right.TopLeft = geo.NewPoint(340, 0)

		u := layoutgraph.NewNode(4, 100, 40)
		u.TopLeft = geo.NewPoint(180, 20)
		d := layoutgraph.NewNode(5, 100, 40)
		d.TopLeft = geo.NewPoint(180, 180)
		g.AddNewNodeToContainer(mid, u)
		g.AddNewNodeToContainer(mid, d)
		e1 := g.Connect(u, d)
		e1.Points = []*geo.Point{geo.NewPoint(220, 60), geo.NewPoint(220, 180)}
		e2 := g.Connect(u, d)
		e2.Points = []*geo.Point{geo.NewPoint(240, 60), geo.NewPoint(240, 180)}

		b := parallelVerticalBundle{upper: u, lower: d, edges: []*layoutgraph.Edge{e1, e2}}
		refreshBundleBounds(&b)
		lo, hi := bundleHorizontalObstacles(g, b)
		if !math.IsInf(lo, -1) || !math.IsInf(hi, 1) {
			t.Fatalf("expected self-contained flanked middle container not to be clamped by exterior siblings, got [%g, %g]", lo, hi)
		}
	})

	t.Run("bundleHorizontalObstacles_and_refit_protect_aspect_ratio_1_container", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		sq := g.AddNode(layoutgraph.NewNode(1, 200, 200))
		sq.TopLeft = geo.NewPoint(100, 0)
		sq.SetShape(shape.REAL_SQUARE_TYPE)
		sq.SetContainer(true)

		u := layoutgraph.NewNode(2, 80, 40)
		u.TopLeft = geo.NewPoint(160, 20)
		d := layoutgraph.NewNode(3, 80, 40)
		d.TopLeft = geo.NewPoint(160, 140)
		g.AddNewNodeToContainer(sq, u)
		g.AddNewNodeToContainer(sq, d)
		e1 := g.Connect(u, d)
		e1.Points = []*geo.Point{geo.NewPoint(190, 60), geo.NewPoint(190, 140)}
		e2 := g.Connect(u, d)
		e2.Points = []*geo.Point{geo.NewPoint(210, 60), geo.NewPoint(210, 140)}

		b := parallelVerticalBundle{upper: u, lower: d, edges: []*layoutgraph.Edge{e1, e2}}
		refreshBundleBounds(&b)
		lo, hi := bundleHorizontalObstacles(g, b)
		if lo < 124 || hi > 276 {
			t.Fatalf("expected AspectRatio1 container bounds clamped to [124, 276], got [%g, %g]", lo, hi)
		}
		if canExpandVerticalGap(g, b, 40) {
			t.Fatalf("expected canExpandVerticalGap to reject growing height of AspectRatio1 ancestor")
		}
		refitEnclosingContainersHorizontally(g, u, d, 0, 500)
		if sq.Width != 200 || sq.Height != 200 {
			t.Fatalf("expected AspectRatio1 container to stay 200x200, got %gx%g", sq.Width, sq.Height)
		}
	})

	t.Run("pushExteriorSiblingsRight_handles_L_shaped_component_and_ignores_unrelated_pairs", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		widened := g.AddNode(layoutgraph.NewNode(1, 350, 200))
		widened.TopLeft = geo.NewPoint(0, 0) // originally [0, 200], widened to [0, 350]
		widened.SetContainer(true)

		// L-shaped exterior component: b1 sits below-left of widened (minX=50 < origAncRight=200),
		// b2 sits directly right of widened at the same Y ([230, 310] x [50, 110]).
		b1 := g.AddNode(layoutgraph.NewNode(2, 80, 60))
		b1.TopLeft = geo.NewPoint(50, 300)
		b2 := g.AddNode(layoutgraph.NewNode(3, 80, 60))
		b2.TopLeft = geo.NewPoint(230, 50)
		eb := g.Connect(b1, b2)
		eb.Points = []*geo.Point{geo.NewPoint(130, 330), geo.NewPoint(270, 330), geo.NewPoint(270, 110)}

		// Unrelated distant tight pair below everything (gap=10 < NodeGap=20) must NOT move.
		u1 := g.AddNode(layoutgraph.NewNode(4, 60, 40))
		u1.TopLeft = geo.NewPoint(0, 600)
		u2 := g.AddNode(layoutgraph.NewNode(5, 60, 40))
		u2.TopLeft = geo.NewPoint(70, 600)

		pushExteriorSiblingsRight(g, widened, 200)

		wantB2X := 350.0 + float64(layoutgraph.NodeGap)
		if b2.TopLeft.X < wantB2X {
			t.Fatalf("expected L-shaped component right arm b2 to shift to >= %g, got %g", wantB2X, b2.TopLeft.X)
		}
		if b1.TopLeft.X != 50+(b2.TopLeft.X-230) {
			t.Fatalf("expected L-shaped component bottom arm b1 to shift rigidly with b2; b1.X=%g b2.X=%g", b1.TopLeft.X, b2.TopLeft.X)
		}
		if u1.TopLeft.X != 0 || u2.TopLeft.X != 70 {
			t.Fatalf("expected unrelated components to remain untouched, got u1.X=%g u2.X=%g", u1.TopLeft.X, u2.TopLeft.X)
		}
	})
}
