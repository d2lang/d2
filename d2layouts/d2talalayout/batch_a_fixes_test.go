package d2talalayout

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestRefineSpacingAndClearPartLabelsRefreshCachedMetrics(t *testing.T) {
	// 1. refineSpacing must copy candidate.metrics/hasMetrics rather than
	// preserving stale cached metrics from the pre-pass graph.
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 60, 40)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 60, 40)
	b.TopLeft = geo.NewPoint(200, 0)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)
	e := g.Connect(a, b)
	e.ID = 10
	e.Points = []*geo.Point{geo.NewPoint(60, 20), geo.NewPoint(200, 20)}

	input := seedInput{graph: g}
	base, err := evaluateSeedResult(t.Context(), input, g)
	if err != nil {
		t.Fatal(err)
	}
	// Inject bogus stale cached metrics onto base.
	base.metrics = quality.Metrics{NodeOverlaps: 77}
	base.flags |= seedHasMetrics

	// Spacing pass tightens b closer to a, strictly reducing area and route length.
	tighten := func(_ context.Context, trial *layoutgraph.Graph) (bool, error) {
		trial.Nodes[1].TopLeft.X = 140
		trial.Edges[0].Points[1].X = 140
		return true, nil
	}
	got, err := refineSpacing(t.Context(), input, base, tighten)
	if err != nil {
		t.Fatal(err)
	}
	if got.graph == base.graph {
		t.Fatalf("expected refineSpacing to accept tightening pass")
	}
	if !got.has(seedHasMetrics) || got.metrics.NodeOverlaps != 0 {
		t.Fatalf("refineSpacing kept stale cached metrics: hasMetrics=%v metrics=%+v", got.has(seedHasMetrics), got.metrics)
	}

	// 2. clearPartLabels must copy evaluated.metrics/hasMetrics when separating
	// colliding root parts (connection label overlapping the neighboring part).
	pg := layoutgraph.NewGraph()
	pa := layoutgraph.NewNode(1, 50, 40)
	pa.TopLeft = geo.NewPoint(0, 0)
	pb := layoutgraph.NewNode(2, 50, 40)
	pb.TopLeft = geo.NewPoint(0, 140)
	pc := layoutgraph.NewNode(3, 50, 40)
	pc.TopLeft = geo.NewPoint(80, 0)
	pd := layoutgraph.NewNode(4, 50, 40)
	pd.TopLeft = geo.NewPoint(80, 140)
	pg.AddNewNodeToContainer(nil, pa)
	pg.AddNewNodeToContainer(nil, pb)
	pg.AddNewNodeToContainer(nil, pc)
	pg.AddNewNodeToContainer(nil, pd)
	pe1 := pg.Connect(pa, pb)
	pe1.ID = 10
	pe1.Points = []*geo.Point{geo.NewPoint(25, 40), geo.NewPoint(25, 140)}
	pe1.LabelPercentage = 0.5
	pe1.Label = &layoutgraph.Label{Text: "Long wide colliding connection label", Width: 180, Height: 20, Position: label.UnlockedMiddle}
	pe2 := pg.Connect(pc, pd)
	pe2.ID = 11
	pe2.Points = []*geo.Point{geo.NewPoint(105, 40), geo.NewPoint(105, 140)}

	pInput := seedInput{graph: pg}
	pBase, err := evaluateSeedResult(t.Context(), pInput, pg)
	if err != nil {
		t.Fatal(err)
	}
	pBase.metrics = quality.Metrics{TextOcclusions: 88}
	pBase.flags |= seedHasMetrics

	sep, err := clearPartLabels(t.Context(), pInput, pBase, maxPartLabelWork)
	if err != nil {
		t.Fatal(err)
	}
	if sep.graph == pBase.graph {
		t.Fatalf("expected clearPartLabels to separate colliding root part label")
	}
	if !sep.has(seedHasMetrics) || sep.metrics.TextOcclusions == 88 {
		t.Fatalf("clearPartLabels kept stale cached metrics: hasMetrics=%v metrics=%+v", sep.has(seedHasMetrics), sep.metrics)
	}
}
