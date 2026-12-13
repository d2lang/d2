package d2talalayout

import (
	"context"
	"maps"
	"sync/atomic"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

type stretchPreviewKey struct{}

// The expensive feedback trial starts from the immutable seed input.
// The finished layout supplies only its seed and per-node dimensions.
// While trimming that layout, try the dimensions from before the trim.
// The ordinary elastic plan still controls admission and scoring.
type stretchPreview struct {
	seed  int64
	caps  map[layoutgraph.EntityID]placement.AxisPrescale
	graph *layoutgraph.Graph
}

func (p *stretchPreview) prepare(ctx context.Context, input seedInput, current seedResult) (ok bool) {
	if p == nil {
		return false
	}
	workers, _ := ctx.Value(trialWorkersKey{}).(int)
	if workers < 2 {
		return false
	}
	// An optional preview must never prevent the normal trim attempt.
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	current.flags |= seedElasticAllowRelayout
	plan, err := planElasticStretch(ctx, input, current)
	if err != nil || plan == nil || plan.feedback == nil {
		return false
	}
	p.caps, p.seed = plan.feedback, current.seed
	return true
}

func (p *stretchPreview) run(ctx context.Context, input seedInput) {
	// Discovery here must not trigger an extra flow trial before the
	// ordinary feedback pass. Keep its signal private like the anchor preview.
	ctx = routing.WithElasticMultiPorts(hierarchy.WithTwoWayFlows(ctx, new(atomic.Bool)))
	var err error
	defer recoverAsError("stretch preview", &err)
	graph, err := engine.Layout(ctx, input.graph, engine.LayoutOptions{Seed: p.seed, PrescaleCaps: p.caps})
	if err == nil {
		p.graph = graph
	}
}

func (p *stretchPreview) result(seed int64, caps map[layoutgraph.EntityID]placement.AxisPrescale) *layoutgraph.Graph {
	if p == nil || p.graph == nil || p.seed != seed || !maps.Equal(p.caps, caps) {
		return nil
	}
	return p.graph
}
