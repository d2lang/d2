package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
)

// considerNestedHierarchy tries the nested placement (hierarchy.PlaceNested) in
// place of the incumbent, its blocks lined up with the shapes they connect to.
// Lining up runs those connections into the middles of their shapes but can
// cost a bend, a crossing or covered text elsewhere. So when it moves a block,
// the ranked placement as it is takes the next trial. Each candidate must beat
// the incumbent, and when only one does, it is kept. When both do, the
// lined-up one is kept unless it costs more than the ranked one
// (linedUpHolds). With one trial left, only the ranked placement is tried.
func considerNestedHierarchy(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, budget *hierarchyTrialBudget) (seedResult, error) {
	var lined seedResult
	if *budget > 1 {
		var moved bool
		var err error
		lined, moved, err = buildNestedPlacement(ctx, source, input, incumbent, budget, true)
		if err != nil {
			return incumbent, err
		}
		if !moved {
			return judgeNestedPlacement(ctx, incumbent, lined)
		}
	}
	plain, _, err := buildNestedPlacement(ctx, source, input, incumbent, budget, false)
	if err != nil {
		return incumbent, err
	}
	best, err := judgeNestedPlacement(ctx, incumbent, plain)
	if err != nil || lined.graph == nil {
		return best, err
	}
	kept, err := judgeNestedPlacement(ctx, incumbent, lined)
	switch {
	case err != nil:
		return kept, err
	case kept.graph != lined.graph:
		return best, nil
	case best.graph != plain.graph:
		return kept, nil
	}
	holds, err := linedUpHolds(ctx, plain, lined, 0)
	if err != nil || !holds {
		return best, err
	}
	return kept, nil
}

// placeBoundScopes ranks the scopes that shape: hierarchy asks to rank and the
// incumbent left unranked (hierarchy.PlaceBound). The keyword is a rule, so
// this is the placement of those scopes and not a trial: there is no budget
// and no comparison with the incumbent. Only ranked placements are compared:
// blocks moved to the median of the places their connections ask for
// (hierarchy.WithMedianPlaces) are kept when they cross fewer connections than
// blocks kept in place (medianHolds), rows turned inside the blocks
// (hierarchy.WithRowTurns) are kept when they score better than the rows as
// their scopes ordered them, and blocks lined up with the shapes they connect
// to are kept unless they cost more than the plain ranks (linedUpHolds) and
// show no end that the plain ranks hide (plainHidesEnds). Lanes, stand-ins for
// the shapes outside a scope and row turns cost work that the ranks alone do
// not, so placing the scopes with them can run out of work, or fail otherwise,
// where the ranks alone would not. Then the scopes are ranked again without
// them, and without medians (hierarchy.WithLocalOrder, hierarchy.WithRowTurns,
// hierarchy.WithMedianPlaces).
func placeBoundScopes(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult) (seedResult, error) {
	placed, failed, err := placeBoundScopesWith(ctx, source, input, incumbent, true)
	if err != nil || !failed {
		return placed, err
	}
	placed, _, err = placeBoundScopesWith(ctx, source, input, incumbent, false)
	return placed, err
}

// placeBoundScopesWith is placeBoundScopes with the lanes, stand-ins, medians
// and row turns when wide is set, else without them. It reports whether the
// first placement, the one the others are compared with, failed.
func placeBoundScopesWith(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, wide bool) (seedResult, bool, error) {
	var turned, pulled bool
	first := hierarchy.WithMedianPlaces(hierarchy.WithRowTurns(ctx, false, &turned), true, &pulled)
	if !wide {
		ctx = hierarchy.WithMedianPlaces(hierarchy.WithLocalOrder(hierarchy.WithRowTurns(ctx, true, nil)), false, nil)
		first = ctx
	}
	turns := wide
	lined, moved, failed, err := buildBoundPlacement(first, source, input, incumbent, true)
	if err != nil || lined.graph == nil {
		return keptSeed(incumbent, lined), failed, err
	}
	median := false
	if pulled {
		// A block whose connections ask for different places went to their
		// median. The drawings decide whether it stays there.
		var keptTurned bool
		kept, keptMoved, _, err := buildBoundPlacement(hierarchy.WithMedianPlaces(hierarchy.WithRowTurns(ctx, false, &keptTurned), false, nil), source, input, incumbent, true)
		if err != nil {
			return keptSeed(incumbent, lined), false, err
		}
		if median, err = medianHolds(ctx, kept, lined); err != nil {
			return keptSeed(incumbent, lined), false, err
		}
		if !median {
			lined, moved, turned = kept, keptMoved, keptTurned
		}
	}
	ctx = hierarchy.WithMedianPlaces(ctx, median, nil)
	if turned {
		// The rows inside the blocks turn by straight lines between their
		// shapes. The drawings decide whether the turns stand.
		kept, keptMoved, _, err := buildBoundPlacement(hierarchy.WithRowTurns(ctx, true, nil), source, input, incumbent, true)
		if err != nil {
			return keptSeed(incumbent, lined), false, err
		}
		holds, err := turnsHold(ctx, kept, lined)
		if err != nil {
			return keptSeed(incumbent, lined), false, err
		}
		if !holds {
			lined, moved, turns = kept, keptMoved, false
			if median {
				// The median was judged with the turns, which do not stand.
				// Without them, the drawings decide again whether it stays.
				unpulled, unpulledMoved, _, err := buildBoundPlacement(hierarchy.WithMedianPlaces(hierarchy.WithRowTurns(ctx, true, nil), false, nil), source, input, incumbent, true)
				if err != nil {
					return keptSeed(incumbent, lined), false, err
				}
				if median, err = medianHolds(ctx, unpulled, lined); err != nil {
					return keptSeed(incumbent, lined), false, err
				}
				if !median {
					lined, moved = unpulled, unpulledMoved
					ctx = hierarchy.WithMedianPlaces(ctx, false, nil)
				}
			}
		}
	}
	if !moved {
		return keptSeed(incumbent, lined), false, nil
	}
	var plainTurned bool
	plain, _, _, err := buildBoundPlacement(hierarchy.WithRowTurns(ctx, !turns, &plainTurned), source, input, incumbent, false)
	if err != nil || plain.graph == nil {
		return keptSeed(incumbent, lined), false, err
	}
	if plainTurned {
		// The rows turn in the plain ranks too, and there as well the drawings
		// decide whether the turns stand.
		kept, _, _, err := buildBoundPlacement(hierarchy.WithRowTurns(ctx, true, nil), source, input, incumbent, false)
		if err != nil {
			return keptSeed(incumbent, lined), false, err
		}
		holds, err := turnsHold(ctx, kept, plain)
		if err != nil {
			return keptSeed(incumbent, lined), false, err
		}
		if !holds {
			plain = kept
		}
	}
	var hidden int64
	if median {
		hidden = 1
	}
	holds, err := linedUpHolds(ctx, plain, lined, hidden)
	if err == nil && !holds {
		holds, err = plainHidesEnds(ctx, plain, lined)
	}
	if err != nil || !holds {
		return keptSeed(incumbent, plain), false, err
	}
	return keptSeed(incumbent, lined), false, nil
}

// plainHidesEnds reports whether the plain ranks hide ends under others that
// the lined-up candidate shows, and do not cross fewer connections inside by
// more than the ends it shows: a hidden end counts as a crossing. Then the
// lined-up candidate stands in for the plain ranks however else it scores, as
// long as it adds no other defect the inspection counts, runs no fewer
// connections forward and sends no more self-loops through other shapes.
func plainHidesEnds(ctx context.Context, plain, lined seedResult) (holds bool, err error) {
	defer func() {
		if recover() != nil {
			holds, err = false, nil
		}
	}()
	before, err := quality.Inspect(ctx, plain.graph)
	if err != nil || before.HiddenTerminals == 0 {
		return false, err
	}
	after, err := quality.Inspect(ctx, lined.graph)
	if err != nil {
		return false, err
	}
	if shown := before.HiddenTerminals - after.HiddenTerminals; shown <= 0 || before.InteriorCrossings+shown < after.InteriorCrossings {
		return false, nil
	}
	if after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions || after.TextOcclusions > before.TextOcclusions {
		return false, nil
	}
	if countLoopCollisions(lined.graph) > countLoopCollisions(plain.graph) {
		return false, nil
	}
	from, _ := nestedForwardEdges(plain.graph)
	to, _ := nestedForwardEdges(lined.graph)
	return to >= from, nil
}

// turnsHold reports whether the drawing whose rows turned beats the one that
// kept them: it adds no defect the inspection counts and crosses fewer
// connections without scoring worse, or crosses as many and scores better.
// A kept drawing without a graph loses.
func turnsHold(ctx context.Context, kept, turned seedResult) (holds bool, err error) {
	defer func() {
		if recover() != nil {
			holds, err = false, nil
		}
	}()
	if kept.graph == nil {
		return true, nil
	}
	before, err := quality.Inspect(ctx, kept.graph)
	if err != nil {
		return false, err
	}
	after, err := quality.Inspect(ctx, turned.graph)
	if err != nil {
		return false, err
	}
	if after.HiddenTerminals > before.HiddenTerminals || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions || after.TextOcclusions > before.TextOcclusions {
		return false, nil
	}
	if after.InteriorCrossings != before.InteriorCrossings {
		return after.InteriorCrossings < before.InteriorCrossings && turned.score.compareBeforeArea(kept.score) <= 0, nil
	}
	return turned.score.compare(kept.score) < 0, nil
}

// medianHolds reports whether the drawing whose blocks went to the median of
// the places their connections ask for beats the one that kept them in place:
// it crosses fewer connections inside without scoring worse before its area
// and adds no defect the inspection counts but one hidden end, which counts
// as a crossing. Moving a block under a shape can bring two connections that
// reach that shape from one side to one end of it. A kept drawing without a
// graph loses.
func medianHolds(ctx context.Context, kept, pulled seedResult) (holds bool, err error) {
	defer func() {
		if recover() != nil {
			holds, err = false, nil
		}
	}()
	if kept.graph == nil {
		return true, nil
	}
	before, err := quality.Inspect(ctx, kept.graph)
	if err != nil {
		return false, err
	}
	after, err := quality.Inspect(ctx, pulled.graph)
	if err != nil {
		return false, err
	}
	if after.HiddenTerminals > before.HiddenTerminals+1 || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions || after.TextOcclusions > before.TextOcclusions {
		return false, nil
	}
	return after.InteriorCrossings+after.HiddenTerminals < before.InteriorCrossings+before.HiddenTerminals && pulled.score.compareBeforeArea(kept.score) <= 0, nil
}

// keptSeed returns candidate under the incumbent's seed, or the incumbent when
// there is no candidate.
func keptSeed(incumbent, candidate seedResult) seedResult {
	if candidate.graph == nil {
		return incumbent
	}
	candidate.seed = incumbent.seed
	return candidate
}

// buildBoundPlacement ranks the incumbent's bound scopes, lined up or not, and
// scores the drawing. It reports whether lining up moved a block and whether
// the placement failed. The candidate has no graph when there is nothing to
// rank or the placement failed.
func buildBoundPlacement(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, align bool) (seedResult, bool, bool, error) {
	var moved, done bool
	candidate, err := refineSeedResult(ctx, seedResult{}, func() (seedResult, error) {
		order := make(map[layoutgraph.EntityID]int, len(source.Objects))
		authored := make(map[layoutgraph.EntityID]layoutgraph.EntityID)
		for i, n := range source.Objects {
			id := input.bindings.objectIDs[n]
			order[id] = i
			// A near to a shape is kept through the new placement. A constant
			// near has no shape to keep it to.
			if n.NearKey != nil {
				near, found, err := findD2Object(ctx, source.Root, d2graph.Key(n.NearKey))
				if err != nil {
					return seedResult{}, err
				}
				if found {
					authored[id] = input.bindings.objectIDs[near]
				}
			}
		}
		g, aligned, err := engine.BoundHierarchyCandidate(ctx, incumbent.graph, order, authored, align)
		if err != nil || g == incumbent.graph {
			done = err == nil
			return seedResult{}, err
		}
		candidate, err := evaluateSeedResult(ctx, input, g)
		if err != nil {
			return seedResult{}, err
		}
		moved, done = aligned, true
		return candidate, nil
	})
	return candidate, moved && candidate.graph != nil, !done, err
}

// linedUpHolds reports whether the lined-up candidate scores no worse than the
// ranked one on bends, crossings and label placement taken together, adds no
// defect, crossing or self-loop through another shape, has no longer wire and
// runs no fewer connections forward. Then it wins even when it is larger: the
// score does not count the connections it runs into the middles of their
// shapes. It may hide up to hidden more ends than the ranked one where it
// crosses fewer connections inside by more than the ends it hides.
func linedUpHolds(ctx context.Context, plain, lined seedResult, hidden int64) (holds bool, err error) {
	defer func() {
		if recover() != nil {
			holds, err = false, nil
		}
	}()
	if lined.score.compareBeforeArea(plain.score) > 0 {
		return false, nil
	}
	before, err := quality.Inspect(ctx, plain.graph)
	if err != nil {
		return false, err
	}
	after, err := quality.Inspect(ctx, lined.graph)
	if err != nil {
		return false, err
	}
	if extra := after.HiddenTerminals - before.HiddenTerminals; extra > 0 && (extra > hidden || after.InteriorCrossings+extra >= before.InteriorCrossings) {
		return false, nil
	}
	if after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions || after.TextOcclusions > before.TextOcclusions || after.Crossings > before.Crossings || after.InteriorCrossings > before.InteriorCrossings {
		return false, nil
	}
	// Lining up shortens the connections it straightens. Longer wire
	// overall means it sent another one around a shape.
	if after.RouteLength > before.RouteLength {
		return false, nil
	}
	if countLoopCollisions(lined.graph) > countLoopCollisions(plain.graph) {
		return false, nil
	}
	from, _ := nestedForwardEdges(plain.graph)
	to, _ := nestedForwardEdges(lined.graph)
	return to >= from, nil
}

// buildNestedPlacement lays the incumbent out again with the nested placement,
// lined up or not, and scores it. It reports whether lining up moved a block.
// The candidate has no graph when the route does not apply, when the trials
// are spent and when the placement changes nothing.
func buildNestedPlacement(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, budget *hierarchyTrialBudget, align bool) (seedResult, bool, error) {
	var moved bool
	candidate, err := refineSeedResult(ctx, seedResult{}, func() (seedResult, error) {
		// The channel solver places terminals on rectangular faces. Corners,
		// badges and paint outside those faces need their rendered geometry.
		// Shape icons and leaf 3D/multiple modifiers may stay: nested placement
		// reserves their margins and automaticFanFace excludes modifier faces.
		if !engine.HasNestedHierarchy(incumbent.graph) || !supportsNestedStyles(source) || !budget.take() {
			return seedResult{}, nil
		}
		order := make(map[layoutgraph.EntityID]int, len(source.Objects))
		for i, n := range source.Objects {
			// A near written in the source keeps the ordinary layout. A near
			// to a shape becomes a Nears entry, and the engine takes every
			// Nears entry for one the ordinary placement derived and drops it.
			// A constant near leaves no Nears entry; D2 usually lays such a
			// shape out on its own before TALA runs.
			if n.NearKey != nil {
				return seedResult{}, nil
			}
			order[input.bindings.objectIDs[n]] = i
		}
		g, aligned, err := engine.NestedHierarchyCandidate(ctx, incumbent.graph, order, align)
		if err != nil || g == incumbent.graph {
			return seedResult{}, err
		}
		candidate, err := evaluateSeedResult(ctx, input, g)
		if err != nil {
			return seedResult{}, err
		}
		moved = aligned
		return candidate, nil
	})
	return candidate, moved && candidate.graph != nil, err
}

// judgeNestedPlacement keeps a nested candidate in place of the incumbent when
// it adds no defect the inspection counts and does better in one of the ways
// below. A candidate without a graph keeps the incumbent.
func judgeNestedPlacement(ctx context.Context, incumbent, candidate seedResult) (seedResult, error) {
	if candidate.graph == nil {
		return incumbent, nil
	}
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		g := candidate.graph
		before, err := quality.Inspect(ctx, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
		after, err := quality.Inspect(ctx, g)
		if err != nil {
			return incumbent, err
		}
		if after.HiddenTerminals > before.HiddenTerminals || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions || after.TextOcclusions > before.TextOcclusions || after.Crossings > before.Crossings {
			return incumbent, nil
		}
		// The placement keeps room for the loops on the sides they took
		// before. Rerouted, a loop can take another side, where a neighbor
		// may stand.
		if countLoopCollisions(g) > countLoopCollisions(incumbent.graph) {
			return incumbent, nil
		}
		if more := after.InteriorCrossings - before.InteriorCrossings; more > 0 {
			// One unambiguous crossing may replace a false shared shaft. Allow
			// this exchange only when both the drawing and its wires get smaller.
			if candidate.score.area >= incumbent.score.area || after.RouteLength >= before.RouteLength {
				return incumbent, nil
			}
			old, err := routing.UnrelatedSharedPairs(ctx, incumbent.graph)
			if err != nil {
				return incumbent, err
			}
			updated, err := routing.UnrelatedSharedPairs(ctx, g)
			if err != nil {
				return incumbent, err
			}
			if int64(old-updated) < more {
				return incumbent, nil
			}
		}
		from, separatedBefore := nestedForwardEdges(incumbent.graph)
		to, separatedAfter := nestedForwardEdges(g)
		if to < from {
			return incumbent, nil
		}
		// Two centers can be ordered while their faces still overlap along
		// the flow axis. Prefer a smaller drawing that gives more edges a
		// genuine forward rank boundary at the same number of forward pairs.
		clearerRanks := separatedAfter > separatedBefore && candidate.score.area < incumbent.score.area
		moreForward := to > from
		staggeredWin := false
		if !declaresDirection(g) {
			// A symmetry trial needs to earn its alignment without adding
			// bends or large detours. Count turns directly because the
			// incumbent may still have clusters excluded from its penalty.
			longer := before.RouteLength > 0 && after.RouteLength > before.RouteLength*1.35
			staggered := hierarchy.HasStaggeredFan(incumbent.graph)
			if staggered {
				afterBends, beforeBends := countRouteBends(g), countRouteBends(incumbent.graph)
				if longer || afterBends > beforeBends {
					return incumbent, nil
				}
				if afterBends < beforeBends && candidate.score.area < incumbent.score.area {
					staggeredWin = true
				}
			}
			// Downward reading order is only a guess here. Do not reward it
			// at the cost of readability or a large increase in wire length.
			if candidate.score.penalty > incumbent.score.penalty || longer {
				moreForward, clearerRanks = false, false
			}
		}
		if moreForward || clearerRanks || staggeredWin || candidate.score.compare(incumbent.score) < 0 || (candidate.score.area < incumbent.score.area && routing.NestedWireCost(g) <= routing.NestedWireCost(incumbent.graph)) {
			candidate.seed = incumbent.seed
			return candidate, nil
		}
		return incumbent, nil
	})
}

// declaresDirection reports whether the source asks for a flow anywhere: a
// direction or shape: hierarchy written on the diagram or on a container. The
// keyword asks for layers that run one way, down unless a direction says
// otherwise, so a drawing that runs more connections that way gives it what it
// asks for. On a shape with nothing inside, neither orders any connection:
// nestedForwardEdges reads the direction of the scopes that hold both ends. A
// hierarchy that TALA picks on its own declares nothing. The tight-gap trial's
// check of the same name counts a direction written on any shape and ignores
// the keyword.
func declaresDirection(g *layoutgraph.Graph) bool {
	if g.IsRootHierarchy {
		return true
	}
	for n, direction := range g.Directions {
		if direction != geo.NONE && (n == nil || n.IsContainer()) {
			return true
		}
	}
	for _, n := range g.Nodes {
		if n.ForceHierarchy && n.IsContainer() {
			return true
		}
	}
	return false
}

func hasNestedContainer(g *layoutgraph.Graph) bool {
	for _, n := range g.Nodes {
		if n.IsContainer() && n.Container != nil {
			return true
		}
	}
	return false
}

// prefersNestedDirection reports whether a nested-hierarchy lookahead candidate
// honors a declared direction strictly better than the incumbent without
// sacrificing a clean drawing: it must keep the canvas smaller, add no defects,
// and stay within a half-point of the incumbent's penalty (never trading a
// zero-penalty drawing for extra bends).
func prefersNestedDirection(ctx context.Context, incumbent, candidate seedResult) (bool, error) {
	if !declaresDirection(candidate.graph) {
		return false, nil
	}
	if incumbent.score.penalty == 0 || candidate.score.penalty > incumbent.score.penalty+1.0 || candidate.score.area >= incumbent.score.area {
		return false, nil
	}
	from, _ := nestedForwardEdges(incumbent.graph)
	to, _ := nestedForwardEdges(candidate.graph)
	if to <= from {
		return false, nil
	}
	before, err := quality.Inspect(ctx, incumbent.graph)
	if err != nil {
		return false, err
	}
	after, err := quality.Inspect(ctx, candidate.graph)
	if err != nil {
		return false, err
	}
	return after.HiddenTerminals <= before.HiddenTerminals &&
		after.NodeOverlaps <= before.NodeOverlaps &&
		after.RouteObstructions <= before.RouteObstructions &&
		after.TextOcclusions <= before.TextOcclusions &&
		after.Crossings <= before.Crossings, nil
}

// A cross-frame arrow follows the direction in its lowest enclosing scope,
// inheriting the direction of the nearest ancestor with an explicit setting.
func nestedForwardEdges(g *layoutgraph.Graph) (forward, separated int) {
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok || a == b || e.IsInvisible {
			continue
		}
		parent := a.NearestSharedAncestor(b)
		dir := g.Direction(parent)
		for dir == geo.NONE && parent != nil {
			parent = parent.Container
			dir = g.Direction(parent)
		}
		if dir == geo.NONE {
			dir = geo.Bottom
		}
		x, y := a.Center(), b.Center()
		distance, extent := y.Y-x.Y, (a.Height+b.Height)/2
		if dir.IsHorizontal() {
			distance, extent = y.X-x.X, (a.Width+b.Width)/2
		}
		if dir == geo.Left || dir == geo.Top {
			distance = -distance
		}
		if distance > 0 {
			forward++
			if distance >= extent {
				separated++
			}
		}
	}
	return forward, separated
}

// keywordsAsWritten reports whether g asks for shape: hierarchy on exactly the
// scopes where the source writes it (layoutgraph.Graph.HasHierarchyKeyword). A
// scope trial of the layout alternatives (rankedScopeTrial) sets it on more
// scopes while it runs, and ranking those stays an optional placement: the
// bound placement and its ranks are only for the scopes the author asked to
// rank.
func keywordsAsWritten(g *layoutgraph.Graph) bool {
	if g.IsRootHierarchy != g.RootHierarchyKeyword {
		return false
	}
	for _, n := range g.Nodes {
		if n.ForceHierarchy != n.HierarchyKeyword {
			return false
		}
	}
	return true
}

// boundRanks returns the connections that the bound placement ranks in g (see
// engine.BoundRanks), or nil when g asks for the keyword on scopes the source
// does not write it on (keywordsAsWritten).
func boundRanks(g *layoutgraph.Graph) *hierarchy.Ranks {
	if !keywordsAsWritten(g) {
		return nil
	}
	return engine.BoundRanks(g)
}
