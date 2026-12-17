package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

func bandConnections(g *layoutgraph.Graph) (straight, bends int) {
	for _, e := range g.Edges {
		if len(e.Points) == 2 {
			straight++
		}
		bends += max(0, len(e.Points)-2)
	}
	return straight, bends
}

// Charge each resized leaf to an incident connection that is newly straight
// with that face size. A benefit elsewhere cannot justify growing its box.
func bandGrowthEarned(fixed, expanded *layoutgraph.Graph) bool {
	gained := map[*layoutgraph.Node]bool{}
	for i, e := range expanded.Edges {
		if len(e.Points) == 2 && len(fixed.Edges[i].Points) > 2 {
			gained[e.From] = true
			gained[e.To] = true
		}
	}
	for i, n := range expanded.Nodes {
		baseline := fixed.Nodes[i]
		if !n.IsContainer() && (n.Width > baseline.Width || n.Height > baseline.Height) && !gained[n] {
			return false
		}
	}
	return true
}

func considerParallelBands(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	if !supportsRefinementStyles(source) {
		return best, nil
	}
	if !hierarchy.HasParallelBands(best.graph) {
		return considerPipeline(ctx, source, input, best)
	}
	if source.Root.IsOrthogonal() || source.Root.IsGridDiagram() || source.Root.WidthAttr != nil || source.Root.HeightAttr != nil {
		return best, nil
	}
	for _, n := range source.Objects {
		if n.IsOrthogonal() || n.Direction.Value != "" || n.IsGridDiagram() || n.NearKey != nil || n.LabelPosition != nil || n.Attributes.LabelPosition != nil {
			return best, nil
		}
	}
	_, turns := bandConnections(best.graph)
	if turns == 0 {
		return best, nil
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		original := best.graph
		prior, err := quality.Inspect(ctx, original)
		if err != nil {
			return best, err
		}
		shared, err := routing.UnrelatedSharedPairs(ctx, original)
		if err != nil {
			return best, err
		}
		fixedStraight := 0
		var fixed *layoutgraph.Graph
		for _, grow := range []bool{false, true} {
			// The second trial grows shapes, which they may not
			// (placement.KeepShapeSizes).
			if grow && placement.KeepsShapeSizes(ctx) && !gateOpen(ctx, "bands") {
				break
			}
			trial, err := engine.ParallelBandCandidate(ctx, original, grow)
			if err != nil || trial == original {
				return best, err
			}
			straight, bends := bandConnections(trial)
			if grow && (straight <= fixedStraight || !bandGrowthEarned(fixed, trial)) {
				continue
			}
			if !grow {
				fixedStraight = straight
				fixed = trial
			}
			if routing.NestedWireCost(trial) >= routing.NestedWireCost(best.graph) {
				continue
			}
			cur, err := quality.Inspect(ctx, trial)
			if err != nil {
				return best, err
			}
			if cur.HiddenTerminals > prior.HiddenTerminals || cur.NodeOverlaps > prior.NodeOverlaps || cur.TextOcclusions > prior.TextOcclusions || cur.RouteObstructions > prior.RouteObstructions || cur.InteriorCrossings > prior.InteriorCrossings || cur.Crossings > prior.Crossings {
				continue
			}
			qualityImproved := cur.HiddenTerminals < prior.HiddenTerminals || cur.NodeOverlaps < prior.NodeOverlaps || cur.TextOcclusions < prior.TextOcclusions || cur.RouteObstructions < prior.RouteObstructions || cur.InteriorCrossings < prior.InteriorCrossings
			if !qualityImproved && bends >= turns {
				continue
			}
			overlap, err := routing.UnrelatedSharedPairs(ctx, trial)
			if err != nil {
				return best, err
			}
			if overlap > shared {
				continue
			}
			cand, err := evaluateSeedResult(ctx, input, trial)
			if err != nil {
				return best, err
			}
			if cand.score.area > best.score.area {
				continue
			}
			cand.seed = best.seed
			best, prior, shared, turns = cand, cur, overlap, bends
		}
		return best, nil
	})
}

// Independent leaf banks and matched chains are disjoint. Try at most one
// placement, independently of the earlier budget for general ranking trials.
func considerPipeline(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	matched := hierarchy.HasMatchedBranches(best.graph)
	if !matched && !hierarchy.HasLeafBankPipeline(best.graph) {
		return best, nil
	}
	if source.Root.IsOrthogonal() || source.Root.IsGridDiagram() || source.Root.WidthAttr != nil || source.Root.HeightAttr != nil {
		return best, nil
	}
	for _, n := range source.Objects {
		if n.IsOrthogonal() || n.Direction.Value != "" || n.IsGridDiagram() || n.NearKey != nil || n.LabelPosition != nil || n.Attributes.LabelPosition != nil {
			return best, nil
		}
	}
	if matched {
		for _, e := range source.Edges {
			if e.LabelPosition != nil || e.Attributes.LabelPosition != nil || e.LabelPercentage != nil {
				return best, nil
			}
		}
	}
	_, turns := bandConnections(best.graph)
	if !matched && turns == 0 {
		return best, nil
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		original := best.graph
		prior, err := quality.Inspect(ctx, original)
		if err != nil {
			return best, err
		}
		place := engine.LeafBankPipelineCandidate
		if matched {
			if prior.Crossings == 0 && prior.InteriorCrossings == 0 {
				return best, nil
			}
			place = engine.MatchedBranchesCandidate
		}
		shared, err := routing.UnrelatedSharedPairs(ctx, original)
		if err != nil {
			return best, err
		}
		trial, err := place(ctx, original)
		if err != nil || trial == original {
			return best, err
		}
		cur, err := quality.Inspect(ctx, trial)
		if err != nil {
			return best, err
		}
		if cur.HiddenTerminals > prior.HiddenTerminals ||
			cur.NodeOverlaps > prior.NodeOverlaps ||
			cur.TextOcclusions > prior.TextOcclusions ||
			cur.RouteObstructions > prior.RouteObstructions ||
			cur.InteriorCrossings > prior.InteriorCrossings ||
			cur.Crossings > prior.Crossings {
			return best, nil
		}
		overlap, err := routing.UnrelatedSharedPairs(ctx, trial)
		if err != nil {
			return best, err
		}
		if overlap > shared || (matched && overlap != 0) {
			return best, nil
		}
		improvedCross := cur.Crossings < prior.Crossings || cur.InteriorCrossings < prior.InteriorCrossings
		if matched && (!improvedCross || cur.RouteLength > prior.RouteLength*1.15 ||
			cur.HiddenTerminals != 0 || cur.NodeOverlaps != 0 || cur.TextOcclusions != 0 || cur.RouteObstructions != 0) {
			return best, nil
		}
		cand, err := evaluateSeedResult(ctx, input, trial)
		if err != nil {
			return best, err
		}
		_, bends := bandConnections(trial)
		if improvedCross {
			// A wide split can be compact only because its branches wrap
			// around the hubs. Spend more space when the shared lanes
			// completely untangle a bundle. Keep the route length cap.
			areaLimit := 1.15
			if matched && prior.InteriorCrossings >= 4 && cur.InteriorCrossings == 0 && cur.Crossings == 0 {
				areaLimit = 1.45
			}
			if cand.score.area > best.score.area*areaLimit {
				return best, nil
			}
		} else {
			if bends >= turns || routing.NestedWireCost(trial) >= routing.NestedWireCost(best.graph) || cand.score.area > best.score.area {
				return best, nil
			}
		}
		cand.seed = best.seed
		return cand, nil
	})
}
