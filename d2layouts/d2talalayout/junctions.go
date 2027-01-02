package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy/channels"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
	"github.com/d2lang/d2/lib/geo"
)

// TALA sees the original board, including every indexed host, before the
// port pass creates its per-scope placement graphs. Each trial finishes
// routing and labeling the real connections before we compare drawings.
func layoutJunctions(ctx context.Context, g *d2graph.Graph, opts *Options) error {
	inner := func(ctx context.Context, part *d2graph.Graph) error {
		return Layout(ctx, part, opts)
	}
	routeProjected := func(ctx context.Context, part *d2graph.Graph, edges []*d2graph.Edge) error {
		if d2ports.PlacementOnly(ctx, part, edges) {
			return ctx.Err()
		}
		return RouteEdges(ctx, part, edges)
	}
	nested := func(ctx context.Context, part *d2graph.Graph) error {
		return d2layouts.LayoutNested(ctx, part, d2layouts.NestedGraphInfo(part.Root), inner, routeProjected)
	}
	search := canRefineJunctions(g)
	plain := g.Root.Shape.Value == "" && !g.Root.IsOrthogonal() && !g.Root.IsNonOrthogonalHierarchy()
	ports := false
	for _, o := range g.Objects {
		// The projection reserves port space on the owning box. A
		// socket adds no node or child scope to the directed graph.
		if o.Port != nil {
			ports = true
			continue
		}
		if o.Parent != g.Root || o.Top != nil || o.Left != nil || o.NearKey != nil || o.IsContainer() {
			plain = false
			break
		}
	}
	ranked := rankedJunctions(g)
	flat := plain && !ranked
	if ranked && search {
		space := rankedTapSpace(g)
		if len(space) > 0 {
			ctx = channels.WithTapSpace(ctx, space)
		}
	}
	run := func(spans [][2]string, rows []junctionRow, mode junctionMode) error {
		var route d2ports.BranchLayout
		if mode == junctionFold || mode == junctionDirect {
			route = func(branches []*d2graph.Edge, route d2ports.BranchRouter) error {
				return route(branches, junctionGuide)
			}
		} else if search {
			route = func(branches []*d2graph.Edge, route d2ports.BranchRouter) error {
				if err := clearJunctionElbows(ctx, g); err != nil {
					return err
				}
				if err := routeJunctions(ctx, g, branches, route); err != nil {
					return err
				}
				return d2ports.RepairHostLabels(ctx, g, branches)
			}
		}
		return d2ports.LayoutWithBranches(ctx, g, "tala", func(ctx context.Context, part *d2graph.Graph) error {
			// Port owners have their own local namespace. A reference to
			// a top-level node must never constrain a namesake inside one.
			if part.IsWholeLayout() {
				ctx = hierarchy.WithJunctionSpans(ctx, spans)
				if len(rows) > 0 {
					return placeJunctionLeaves(ctx, part, rows, mode)
				}
				if flat && len(spans) > 0 && part.Root.Direction.Value != "" {
					return directedJunctionLayout(ctx, part, nil)
				}
			}
			return nested(ctx, part)
		}, route)
	}
	// Explicit, opposing sockets already define the ranked stages.
	// The pipeline checks the authored axis and requires straight wires.
	if plain && search && ports {
		direct := tryDirectJunctions(ctx, g, func() error {
			return d2ports.LayoutTappedPipeline(ctx, g, nested, junctionGuide)
		})
		if direct || ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if search && (layoutJunctionTracks(ctx, g, plain) || ctx.Err() != nil) {
		return ctx.Err()
	}
	var leaves []junctionLeaf
	if flat || search {
		leaves = freeJunctionLeaves(g)
	}
	if search {
		if rows := junctionPathRows(g, leaves); len(rows) > 0 {
			if tryDirectJunctions(ctx, g, func() error { return run(nil, rows, junctionDirect) }) || ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	if len(leaves) > 0 {
		chain := isJunctionChain(g, leaves)
		paired := !chain && pairedJunctionHosts(g, leaves)
		eligible := search && (!flat || paired) && canPlaceJunctionRows(g, leaves)
		if eligible && (chain || paired) {
			rows := junctionRows(leaves, junctionDirect)
			if tryDirectJunctions(ctx, g, func() error { return run(nil, rows, junctionDirect) }) || ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if !flat {
			if !eligible || chain || paired {
				leaves = nil
			}
		} else if chain {
			// This topology has an exact solution, including through connections.
			// Avoid laying out one provisional dependency per tool in a large fan.
			if search && len(leaves) >= 4 {
				rows := junctionRows(leaves, junctionFold)
				if len(rows) > 0 && (tryDirectJunctions(ctx, g, func() error { return run(nil, rows, junctionFold) }) || ctx.Err() != nil) {
					return ctx.Err()
				}
			}
			if err := run(nil, junctionRows(leaves, junctionLinear), junctionLinear); err == nil || ctx.Err() != nil {
				return err
			}
			leaves = nil
		}
	}
	var spans [][2]string
	var turns *routing.GridTurnTrial
	if search {
		spans = junctionSpans(g)
		// An explicitly ranked board uses the channel ranker. It
		// has no span hints, so a second placement with only those
		// hints changed would produce the same routes and labels.
		if len(spans) == 0 || ranked && len(leaves) == 0 {
			return run(nil, nil, junctionTrial)
		}
	} else {
		// A branch is still a full wire during grid layout. Shortening
		// its host may send the real tap across the drawing. Only retry
		// boards with a clear shortcut and score both after attaching taps.
		turns = new(routing.GridTurnTrial)
		ctx = routing.WithGridTurnTrial(ctx, turns)
		if !canScoreJunctions(g) {
			return run(nil, nil, junctionTrial)
		}
	}
	saved := saveJunctionBoard(g)
	if err := run(nil, nil, junctionTrial); err != nil {
		saved.swap(g)
		return err
	}
	if search && !branchDetour(g.Edges) || turns != nil && !turns.Available.Load() {
		return nil
	}
	if turns != nil {
		ctx = routing.WithGridTurnTrial(d2ports.WithBranchTaps(ctx, g), &routing.GridTurnTrial{Apply: true})
	}
	base, err := scoreJunctions(ctx, g)
	if err != nil {
		return err
	}
	saved.swap(g)
	// The hosts inside an ordinary frame need not themselves be a path.
	// Try the open side of the actual routes before modifying any ranks.
	// Preserve the existing retry if the projection would introduce a clash.
	if !flat && len(leaves) > 0 {
		rows := junctionRows(leaves, junctionLinear)
		ok := tryJunctionPlacement(ctx, g, func() error { return run(nil, rows, junctionTrial) }, func(s junctionScore) bool { return s.clear() && s.betterThan(base) })
		if ok || ctx.Err() != nil {
			return ctx.Err()
		}
		if ranked {
			saved.swap(g)
			return nil
		}
		leaves = nil
	}
	// Keep the completed baseline if a placement is infeasible. A canceled
	// search, on the other hand, must always propagate cancellation.
	if err := run(spans, junctionRows(leaves, junctionTrial), junctionTrial); err != nil {
		saved.swap(g)
		return ctx.Err()
	}
	trial, err := scoreJunctions(ctx, g)
	// A grid shortcut should still save wire after attaching the taps.
	// Keep the original for new reversals, longer overlaps or near misses.
	worseTaps := turns != nil && (trial.wire > base.wire+.001 || !saved.keepsGridTaps() ||
		trial.shared > base.shared+.001 || trial.nearMisses > base.nearMisses)
	if err != nil || worseTaps || !trial.betterThan(base) {
		saved.swap(g)
	}
	return err
}

func rankedJunctions(g *d2graph.Graph) bool {
	return g.Root.IsHierarchical() && !g.Root.IsNonOrthogonalHierarchy()
}

// Projection removes branch edges before ranking. Reserve a gap
// at the free end for each tap, or room for its measured caption,
// so the final branch need not pass through the neighboring cell.
func rankedTapSpace(g *d2graph.Graph) map[string]geo.Point {
	space := map[string]geo.Point{}
	for _, e := range g.Edges {
		if !e.IsBranch() || e.SrcEdge != nil && e.DstEdge != nil {
			continue
		}
		o := e.Src
		if e.SrcEdge != nil {
			o = e.Dst
		}
		if o.Port != nil {
			o = o.Parent
		}
		id := o.AbsID()
		m := space[id]
		if e.Label.Value == "" {
			if horizontalJunctions(o.Parent) {
				m.X += layoutgraph.NodeGap
				m.Y = max(m.Y, layoutgraph.NodeGap)
			} else {
				m.X = max(m.X, layoutgraph.NodeGap)
				m.Y += layoutgraph.NodeGap
			}
		} else {
			m.X = max(m.X, junctionCaptionSpan(e, true)+12)
			m.Y = max(m.Y, junctionCaptionSpan(e, false)+12)
		}
		space[id] = m
	}
	return space
}

// Direct placements bypass the general solver only when the finished
// drawing has no bends, obstructed captions, crossings or crowded taps.
// Restore all projected geometry before falling back to the usual search.
func tryDirectJunctions(ctx context.Context, g *d2graph.Graph, run func() error) bool {
	return tryJunctionPlacement(ctx, g, run, func(s junctionScore) bool { return s.bends == 0 && s.clear() })
}

func tryJunctionPlacement(ctx context.Context, g *d2graph.Graph, run func() error, accept func(junctionScore) bool) bool {
	saved := saveJunctionBoard(g)
	if run() == nil {
		if s, err := scoreJunctions(ctx, g); err == nil && accept(s) {
			return true
		}
	}
	saved.swap(g)
	return false
}

// On a flat board all the nodes receive new coordinates from a single
// directed scope. Start at a common origin and run the ranker and router
// directly. Repeating the seed search or compacting the reserved gaps would
// defeat the purpose of the alternative.
func directedJunctionLayout(ctx context.Context, g *d2graph.Graph, room map[string]int64) error {
	if handled, err := layoutForcedHierarchy(ctx, g, 1, room); handled || err != nil {
		return err
	}
	input, err := newSeedInput(ctx, g)
	if err != nil {
		return err
	}
	base, err := layoutgraph.Clone(ctx, input.graph)
	if err != nil {
		return err
	}
	for _, n := range base.Nodes {
		n.TopLeft = &geo.Point{}
	}
	for _, e := range base.Edges {
		if e.D2ID != nil {
			span := room[*e.D2ID]
			if span > maxResultCoordinate {
				return errJunctionSpace
			}
			e.JunctionSpan = int(span)
		}
	}
	order, nears, fixed := directedScopeInputs(g, input)
	candidate, err := engine.DirectedScopeCandidate(ctx, base, input.graph, order, nears, engine.DirectedCandidateOptions{Compact: true, AlignEndpoints: true, FixedSize: fixed})
	if err != nil {
		return err
	}
	if candidate == base {
		return errJunctionSpace
	}
	result, err := evaluateSeedResult(ctx, input, candidate)
	if err != nil {
		return err
	}
	return applySeedResult(ctx, g, result)
}

// Bound bridge guidance and reordering by the same branch limit.
const maxBranchesForRefinement = 24

// A trial reroutes every branch. Limit the work even for a large bundle.
const maxJunctionLaneTrials = 4

func canGuideBridges(g *d2graph.Graph, branches []*d2graph.Edge) bool {
	if len(branches) > maxBranchesForRefinement {
		return false
	}
	for _, e := range branches {
		if e.SrcEdge == nil || e.DstEdge == nil {
			continue
		}
		// The port router adds container walls after choosing the taps.
		// The interval search needs the full set of obstacles up front.
		for _, o := range g.Objects {
			if o.IsContainer() {
				return false
			}
		}
		return true
	}
	return false
}

func routeJunctions(ctx context.Context, g *d2graph.Graph, branches []*d2graph.Edge, route d2ports.BranchRouter) error {
	// An open interval on one pair of hosts may be needed by a later
	// branch. Only keep guided routes if the entire drawing is clear and
	// every branch is straight. Otherwise start the usual search afresh.
	if canGuideBridges(g, branches) {
		err := route(branches, junctionGuide)
		if err != nil && err != d2ports.ErrBranchDetour {
			return err
		}
		if err == nil && !branchDetour(branches) {
			s, err := scoreJunctions(ctx, g)
			if err != nil {
				return err
			}
			if s.clear() {
				return nil
			}
		}
	}
	if err := route(branches, nil); err != nil {
		return err
	}
	if len(branches) > maxBranchesForRefinement {
		return nil
	}
	// Only score the drawing once a retry is possible. Keep the score
	// of each accepted drawing for the next comparison.
	var best junctionScore
	var saved []d2graph.Edge
	retry := func(order []*d2graph.Edge, host, peer *d2graph.Edge) error {
		if saved == nil {
			var err error
			best, err = scoreJunctions(ctx, g)
			if err != nil {
				return err
			}
			saved = make([]d2graph.Edge, len(branches)+2)
		}
		changed := order
		if host != nil {
			if best.crossings == 0 {
				return nil
			}
			changed = append(order[:len(order):len(order)], host, peer)
		}
		for i, e := range changed {
			saved[i] = *e
		}

		var err error
		if host != nil {
			// Keep indexes, text and styles on the original edges. Refit
			// both captions without reserving the obsolete branch routes.
			host.Route, peer.Route = peer.Route, host.Route
			for _, e := range order {
				e.Route = nil
			}
			err = d2ports.PlaceWireLabels(ctx, g, changed[len(order):])
		}
		if err == nil {
			err = route(order, nil)
		}
		if err == nil {
			trial, err := scoreJunctions(ctx, g)
			if err == nil && trial.betterThan(best) && (host == nil || trial.crossings < best.crossings) {
				best = trial
				return nil
			}
		}
		for i, e := range changed {
			*e = saved[i]
		}
		return ctx.Err()
	}

	// A single branch can cross another connection between the same
	// endpoints as its host. Try the crossed lane before changing branch
	// priority, including when the branch itself is straight.
	trials := 0
lanes:
	for _, branch := range branches {
		for _, host := range [2]*d2graph.Edge{branch.SrcEdge, branch.DstEdge} {
			if host == nil {
				continue
			}
			for _, peer := range g.Edges {
				if !crossedJunctionLane(branch, host, peer) {
					continue
				}
				if err := retry(branches, host, peer); err != nil {
					return err
				}
				trials++
				if best.crossings == 0 || trials == maxJunctionLaneTrials {
					break lanes
				}
			}
		}
	}

	// Give the most constrained branch first choice in a second pass.
	if len(branches) < 2 {
		return nil
	}
	first := 0
	for i, e := range branches {
		if len(e.Route) >= len(branches[first].Route) {
			first = i
		}
	}
	if first == 0 || len(branches[first].Route) <= 2 {
		return nil
	}
	// On ranked hosts a clear, single-elbow tap already uses the
	// nearest face. Changing priority would reroute every branch.
	if rankedJunctions(g) && len(branches[first].Route) == 3 {
		if saved == nil {
			var err error
			best, err = scoreJunctions(ctx, g)
			if err != nil {
				return err
			}
			saved = make([]d2graph.Edge, len(branches)+2)
		}
		if best.clear() {
			return nil
		}
	}
	order := make([]*d2graph.Edge, 0, len(branches))
	order = append(order, branches[first])
	order = append(order, branches[:first]...)
	order = append(order, branches[first+1:]...)
	return retry(order, nil, nil)
}

func crossedJunctionLane(branch, host, peer *d2graph.Edge) bool {
	if host == peer || host.Src != peer.Src || host.Dst != peer.Dst || peer.IsBranch() {
		return false
	}
	// A route to a particular member, or one sized for a different
	// arrowhead, isn't interchangeable. Respect explicit label placement.
	for _, e := range [2]*d2graph.Edge{host, peer} {
		if len(e.Route) < 2 || e.IsCurve || e.MemberAddress != nil || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil ||
			e.Attributes.LabelPosition != nil || e.Icon != nil || e.IconShape != nil {
			return false
		}
	}
	src, dst := host.Arrowheads()
	ps, pd := peer.Arrowheads()
	if src != ps || dst != pd || host.StrokeWidth() != peer.StrokeWidth() {
		return false
	}
	for i := 1; i < len(branch.Route); i++ {
		a, b := branch.Route[i-1], branch.Route[i]
		for j := 1; j < len(peer.Route); j++ {
			p, q := peer.Route[j-1], peer.Route[j]
			if junctionStraddles(a, b, p, q) && junctionStraddles(p, q, a, b) {
				return true
			}
		}
	}
	return false
}

// Extra placements and the pairwise quality comparison are for small and
// medium boards. Leave nested diagrams that can add actors or lifelines
// to a single pass so snapshots always have the same inventory.
func canScoreJunctions(g *d2graph.Graph) bool {
	return len(g.Objects) <= 80 && len(g.Edges) <= 128 && g.IsWholeLayout() && !g.Root.IsSequenceDiagram()
}

func canRefineJunctions(g *d2graph.Graph) bool {
	if !canScoreJunctions(g) || g.Root.IsGridDiagram() {
		return false
	}
	for _, o := range g.Objects {
		if o.IsSequenceDiagram() || o.IsGridDiagram() {
			return false
		}
	}
	return true
}

// A bridge between A->B and C->D has a direct route if both hosts
// cross the same gap between ranks: A precedes D and C precedes B.
// A tap C can instead occupy an intermediate rank between A and B.
// The ranker sees these preferences only during the alternative trial.
func junctionSpans(g *d2graph.Graph) [][2]string {
	var spans [][2]string
	owner := func(o *d2graph.Object) *d2graph.Object {
		if o.Port != nil {
			return o.Parent
		}
		return o
	}
	ends := func(e *d2graph.Edge, peer *d2graph.Object) (*d2graph.Object, *d2graph.Object) {
		if e == nil {
			return owner(peer), owner(peer)
		}
		a, b := owner(e.Src), owner(e.Dst)
		if e.SrcArrow && !e.DstArrow {
			return b, a
		}
		return a, b
	}
	for _, e := range g.Edges {
		if !e.IsBranch() {
			continue
		}
		a, b := ends(e.SrcEdge, e.Src)
		c, d := ends(e.DstEdge, e.Dst)
		if a == c || a == d || b == c || b == d {
			continue
		}
		if a.Left != nil && a.Top != nil && b.Left != nil && b.Top != nil && c.Left != nil && c.Top != nil && d.Left != nil && d.Top != nil {
			continue
		}
		spans = append(spans, [2]string{a.AbsID(), d.AbsID()}, [2]string{c.AbsID(), b.AbsID()})
	}
	return spans
}

func branchDetour(edges []*d2graph.Edge) bool {
	for _, e := range edges {
		if e.IsBranch() && len(e.Route) > 2 {
			return true
		}
	}
	return false
}

// Port projection replaces boxes, routes, label positions and measured
// attributes. Retain the corresponding original records by value. Swapping
// them never changes the identity of an object, a host or a reference.
// A row of steps absorbs its connections, so also keep the list of edges.
type junctionBoard struct {
	nodes      []d2graph.Object
	edges      []d2graph.Edge
	refs, list []*d2graph.Edge
}

func saveJunctionBoard(g *d2graph.Graph) junctionBoard {
	s := junctionBoard{nodes: make([]d2graph.Object, len(g.Objects)), edges: make([]d2graph.Edge, len(g.Edges)), refs: slices.Clone(g.Edges), list: slices.Clone(g.Edges)}
	for i, o := range g.Objects {
		s.nodes[i] = *o
	}
	for i, e := range g.Edges {
		s.edges[i] = *e
	}
	return s
}

func (s *junctionBoard) swap(g *d2graph.Graph) {
	for i, o := range g.Objects {
		*o, s.nodes[i] = s.nodes[i], *o
	}
	for i, e := range s.refs {
		*e, s.edges[i] = s.edges[i], *e
	}
	g.Edges, s.list = s.list, g.Edges
}

// The host can save a long detour while one of its branches picks
// up a new one. Compare each tap with its own completed route.
func (s *junctionBoard) keepsGridTaps() bool {
	excess := func(r geo.Route, length float64) float64 {
		a, b := r[0], r[len(r)-1]
		return length - math.Abs(a.X-b.X) - math.Abs(a.Y-b.Y)
	}
	for i, e := range s.refs {
		if !e.IsBranch() || len(s.edges[i].Route) < 2 {
			continue
		}
		before, after := geo.Route(s.edges[i].Route), geo.Route(e.Route)
		if len(after) < 2 {
			return false
		}
		old, next := before.Length(), after.Length()
		if excess(after, next) > excess(before, old)+.001 || len(after) > len(before) && next > old+.001 {
			return false
		}
	}
	return true
}
