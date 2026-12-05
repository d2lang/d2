package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestStructuralTrialImprovesGuardsReadabilityAndAreaBlowup(t *testing.T) {
	cleanGraph := func(w, h float64, withLabelOverlap bool) *layoutgraph.Graph {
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
		return g
	}

	incumbent := seedResult{
		graph: cleanGraph(400, 200, false),
		score: layoutScore{penalty: 10, area: 80_000},
	}

	// 1. Reasonable area growth (1.20x) with no readability regressions is accepted.
	okCand := seedResult{
		graph: cleanGraph(480, 200, false),
		score: layoutScore{penalty: 8, area: 96_000},
	}
	if ok, err := structuralTrialImproves(t.Context(), incumbent, okCand); err != nil || !ok {
		t.Fatalf("expected modest-area clean trial to be accepted; ok=%v err=%v", ok, err)
	}

	// 2. Large area blowup (> 1.35x) without resolving any hard defect is rejected.
	bloatedCand := seedResult{
		graph: cleanGraph(800, 200, false),
		score: layoutScore{penalty: 8, area: 160_000},
	}
	if ok, err := structuralTrialImproves(t.Context(), incumbent, bloatedCand); err != nil || ok {
		t.Fatalf("expected 2x area blowup trial to be rejected; ok=%v err=%v", ok, err)
	}

	// 3. New TextOcclusion regression is rejected even with smaller area.
	occludedCand := seedResult{
		graph: cleanGraph(220, 40, true),
		score: layoutScore{penalty: 5, area: 8_800},
	}
	if ok, err := structuralTrialImproves(t.Context(), incumbent, occludedCand); err != nil || ok {
		t.Fatalf("expected trial introducing TextOcclusion to be rejected; ok=%v err=%v", ok, err)
	}
}
