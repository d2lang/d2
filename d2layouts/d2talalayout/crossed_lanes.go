package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

// A straight or L-shaped link has no free interior track. Consider only
// multi-bend links that cross at least two other segments. Limit both the
// pairwise scan (300 segments) and the single routing trial (12 edges).
func crossedLanes(g *layoutgraph.Graph) []int {
	segments := 0
	for _, e := range g.Edges {
		segments += len(e.Points) - 1
		if e.MovingIcon.Footprint != 0 || e.IsCurve || e.IsInvisible || e.IsNestedProxy || len(e.Points) < 2 || segments > 300 {
			return nil
		}
		for i, p := range e.Points[1:] {
			if p.X != e.Points[i].X && p.Y != e.Points[i].Y {
				return nil
			}
		}
	}
	var chosen []int
	for i, e := range g.Edges {
		if len(e.Points) < 4 || e.From.IsContainer() || e.To.IsContainer() ||
			e.IsLoop() || e.HasTableColumn() || e.HasNestedAnchor() {
			continue
		}
		if crossesTwice(g, e) {
			chosen = append(chosen, i)
			if len(chosen) > 12 {
				return nil
			}
		}
	}
	if len(chosen) < 2 {
		return nil
	}
	return chosen
}

func crossesTwice(g *layoutgraph.Graph, e *layoutgraph.Edge) bool {
	seen := false
	for _, f := range g.Edges {
		if e == f {
			continue
		}
		for a := 0; a+1 < len(e.Points); a++ {
			r := laneSegment(e, a)
			for b := 0; b+1 < len(f.Points); b++ {
				if r.gap(laneSegment(f, b)) < 0 {
					if seen {
						return true
					}
					seen = true
				}
			}
		}
	}
	return false
}

// Route the most contested links together against the wiring that already
// works. Leave container ports alone, since moving the anchor of an entire
// frame can turn independent branches into one long shared shaft.
func repairCrossedLanes(ctx context.Context, input seedInput, best seedResult) (seedResult, error) {
	g := best.graph
	if len(g.Containers) < 3 || g.HasFixedNode() {
		return best, nil
	}
	for _, n := range input.graph.Nodes {
		if len(n.Nears) > 0 {
			return best, nil
		}
	}
	chosen := crossedLanes(g)
	if len(chosen) == 0 {
		return best, nil
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		prior, err := quality.Inspect(ctx, g)
		if err != nil {
			return best, err
		}
		c, err := engine.CloneForPlacement(ctx, g)
		if err != nil {
			return best, err
		}
		var targets []*layoutgraph.Edge
		for _, i := range chosen {
			targets = append(targets, c.Edges[i])
		}
		if err = routing.RouteEdges(routing.WithAvoidNodeLabels(ctx), c, targets); err != nil {
			return best, err
		}
		trial, err := evaluateSeedResult(ctx, input, c)
		if err != nil {
			return best, err
		}
		trial, err = containFrameConnections(ctx, input, trial)
		if err != nil {
			return best, err
		}
		m := trial.metrics
		if m.InteriorCrossings+2 > prior.InteriorCrossings || m.Crossings >= prior.Crossings ||
			m.HiddenTerminals > prior.HiddenTerminals || m.TextOcclusions > prior.TextOcclusions ||
			m.RouteObstructions > prior.RouteObstructions || m.NodeOverlaps > prior.NodeOverlaps ||
			m.RouteLength > prior.RouteLength*1.08 || trial.score.area > best.score.area*1.10 ||
			countRouteBends(trial.graph)-countRouteBends(g) > 2*int(prior.InteriorCrossings-m.InteriorCrossings) {
			return best, nil
		}
		for _, i := range chosen {
			e := trial.graph.Edges[i]
			if f := e.From.NearestSharedAncestor(e.To); f != nil {
				box := finishBox(f.TopLeft, f.Width, f.Height)
				if box.union(frameConnectionBounds(e)) != box {
					return best, nil
				}
			}
			for _, n := range []*layoutgraph.Node{e.From, e.To} {
				if sharesShortcutPort(e, n) {
					return best, nil
				}
			}
		}
		if ok, err := preservesRouteClearance(ctx, g, trial.graph); err != nil || !ok {
			return best, err
		}
		trial.seed = best.seed
		return trial, nil
	})
}

// Allow crossing changes, but preserve clearance to unrelated objects and
// bound the number of unrelated paths sharing a segment.
func preservesRouteClearance(ctx context.Context, before, after *layoutgraph.Graph) (bool, error) {
	a, err := routing.UnrelatedSharedPairs(ctx, after)
	if err != nil {
		return false, err
	}
	b, err := routing.UnrelatedSharedPairs(ctx, before)
	if err != nil || a > b {
		return false, err
	}
	first, err := quality.InspectLoopClearance(ctx, before)
	if err != nil {
		return false, err
	}
	second, err := quality.InspectLoopClearance(ctx, after)
	if err != nil {
		return false, err
	}
	return second.PreservesExceptCrossings(first), nil
}
