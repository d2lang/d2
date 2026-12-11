package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

func totalVisibleRouteLength(g *layoutgraph.Graph) float64 {
	if g == nil {
		return 0
	}
	total := 0.0
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			total += math.Hypot(e.Points[i].X-e.Points[i-1].X, e.Points[i].Y-e.Points[i-1].Y)
		}
	}
	return total
}

func geometryPolishImproves(inc, cand elasticQualitySnapshot, incWire, candWire float64, allowNeutralArea bool) bool {
	if math.IsNaN(cand.area) || math.IsInf(cand.area, 0) ||
		math.IsNaN(cand.penalty) || math.IsInf(cand.penalty, 0) ||
		math.IsNaN(cand.detour) || math.IsInf(cand.detour, 0) {
		return false
	}
	// Strict non-regression on every hard, topological, label, and routing metric.
	if cand.nodeOv > inc.nodeOv ||
		cand.routeObs > inc.routeObs ||
		cand.textOcc > inc.textOcc ||
		cand.hidden > inc.hidden ||
		cand.escapes > inc.escapes ||
		cand.boxOv > inc.boxOv ||
		cand.loops > inc.loops ||
		cand.diags > inc.diags ||
		cand.intCross > inc.intCross ||
		cand.crossings > inc.crossings ||
		cand.penalty > inc.penalty+0.01 ||
		cand.detour > inc.detour+0.05 {
		return false
	}
	if cand.area > inc.area*1.01 {
		return false
	}
	if cand.hardDefects < inc.hardDefects || cand.crossings < inc.crossings || cand.penalty < inc.penalty-0.1 {
		return true
	}
	if inc.area > 0 && cand.area < inc.area*0.99 {
		return true
	}
	if candWire < incWire-16.0 {
		return true
	}
	return allowNeutralArea && cand.area <= inc.area+1.0 && candWire <= incWire+1.0
}

// considerGeometryPolish runs strictly quality-gated post-routing geometric
// refinements:
//  1. Rerouted structural compaction (concave L-notch tucking and protruding
//     external-only perimeter leaf tucking on compact graphs).
//  2. Zero-reroute outer peripheral straight-edge gap compaction and
//     straight-edge baseline micro-alignment.
func considerGeometryPolish(
	ctx context.Context,
	input seedInput,
	incumbent seedResult,
) (seedResult, error) {
	if incumbent.graph == nil || incumbent.graph.IsTweenSample ||
		len(incumbent.graph.Nodes) > 120 || len(incumbent.graph.Edges) > 180 {
		return incumbent, nil
	}

	best := incumbent
	var bestSnap elasticQualitySnapshot
	var bestWire float64
	snapReady := false
	ensureBestSnap := func() error {
		if snapReady {
			return nil
		}
		var err error
		bestSnap, err = snapshotElasticQuality(ctx, best)
		if err != nil {
			return err
		}
		bestWire = totalVisibleRouteLength(best.graph)
		snapReady = true
		return nil
	}

	tryCandidate := func(candG *layoutgraph.Graph) error {
		if candG == nil || candG == best.graph || breaksRanks(ctx, best.graph, candG) {
			return nil
		}
		if err := ensureBestSnap(); err != nil {
			if isContextCancelErr(ctx, err) {
				return err
			}
			return nil
		}
		cand, evalErr := evaluateSeedResult(ctx, input, candG)
		if evalErr != nil {
			if isContextCancelErr(ctx, evalErr) {
				return evalErr
			}
			return nil
		}
		cand.seed = best.seed
		cand.horizontalSource = best.horizontalSource
		cand.directionEligible = best.directionEligible
		cand.staggeredHerd = best.staggeredHerd
		cand.centeredBranches = best.centeredBranches
		cand.elasticAllowRelayout = best.elasticAllowRelayout
		cand.elasticDirected = best.elasticDirected
		cand.elasticRefineRoutes = best.elasticRefineRoutes
		cand.elasticTightGaps = best.elasticTightGaps
		cand.elasticHerdRows = best.elasticHerdRows
		cand.hierarchyOptions = best.hierarchyOptions

		candSnap, snapErr := snapshotElasticQuality(ctx, cand)
		if snapErr != nil {
			if isContextCancelErr(ctx, snapErr) {
				return snapErr
			}
			return nil
		}
		candWire := totalVisibleRouteLength(cand.graph)
		if geometryPolishImproves(bestSnap, candSnap, bestWire, candWire, true) {
			best = cand
			bestSnap = candSnap
			bestWire = candWire
		}
		return nil
	}

	// Tier 1: Rerouted structural compaction (bounded to compact graphs).
	if len(best.graph.Nodes) <= 45 && len(best.graph.Edges) <= 65 {
		polG, polErr := engine.GeometryPolishCandidate(routing.WithElasticMultiPorts(ctx), best.graph, input.graph, best.elasticDirected)
		if polErr != nil {
			if isContextCancelErr(ctx, polErr) {
				return seedResult{}, polErr
			}
		} else if err := tryCandidate(polG); err != nil {
			return seedResult{}, err
		}
	}

	// Tier 2: Zero-reroute outer peripheral straight-edge gap compaction and
	// straight-edge baseline micro-alignment.
	compG, compErr := engine.CompactOuterPeripheralGaps(ctx, best.graph)
	if compErr != nil {
		if isContextCancelErr(ctx, compErr) {
			return seedResult{}, compErr
		}
	} else if err := tryCandidate(compG); err != nil {
		return seedResult{}, err
	}

	return best, nil
}
