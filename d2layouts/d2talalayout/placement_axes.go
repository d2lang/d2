package d2talalayout

import (
	"cmp"
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// At most one trial of the selected seed, regardless of the number of ports
// and containers. Its independent workspace leaves the winner intact.
func considerPlacementAxes(ctx context.Context, input seedInput, incumbent seedResult) (seedResult, error) {
	var lengths, gaps map[layoutgraph.EntityID]float64
	var affected map[layoutgraph.EntityID]*layoutgraph.Node
	nodes := incumbent.graph.Nodes
	if placement.KeepsShapeSizes(ctx) {
		// The port lengths would lengthen shapes to space out their ports.
		nodes = nil
	}
	for _, n := range nodes {
		if err := ctx.Err(); err != nil {
			return incumbent, err
		}
		if (n.DesiredHeight == nil) == (n.DesiredWidth == nil) || len(n.Edges) < 2 ||
			n.FixedTopLeft != nil || !n.Shape.IsRectangular() || n.Shape.AspectRatio1() || n.IsContainer() ||
			n.IsTable() || n.IsClass() || n.IsImage() || n.IsInvisible {
			continue
		}
		length := float64(len(n.Edges)+1) * placementcost.SideEdgeSpacing
		free := n.Height
		if n.DesiredHeight != nil {
			free = n.Width
		}
		if length <= free || length > limits.MaxGraphSize {
			continue
		}
		gap, ok := parallelPortGap(n, true)
		if !ok || gap >= placementcost.SideEdgeSpacing {
			continue
		}
		if lengths == nil {
			lengths = make(map[layoutgraph.EntityID]float64)
			gaps = make(map[layoutgraph.EntityID]float64)
			affected = make(map[layoutgraph.EntityID]*layoutgraph.Node)
		}
		lengths[n.ID] = length
		gaps[n.ID] = gap
		peer := n.Adjacent(n.Edges[0])
		affected[n.ID], affected[peer.ID] = n, peer
	}
	var beforeFlow directionAgreement
	distinct := incumbent.has(seedDirectionEligible) && !incumbent.has(seedHorizontalSource) && len(lengths) == 0
	if !incumbent.has(seedHorizontalSource) && len(lengths) == 0 && !distinct {
		return incumbent, nil
	}
	if distinct {
		var err error
		beforeFlow, err = measureDirectionAgreement(ctx, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
	}
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		trial := placement.OrientationTrial{TurnSources: incumbent.has(seedHorizontalSource), DistinctDirections: distinct}
		graph, err := engine.Layout(placement.WithOrientationTrial(ctx, &trial), input.graph, engine.LayoutOptions{Seed: incumbent.seed, PortLengths: lengths})
		if err != nil {
			return incumbent, err
		}
		candidate, err := evaluateSeedResult(ctx, input, graph)
		if err != nil {
			return incumbent, err
		}
		// Turning a source is optional. Preserve the entire drawing's area, even
		// when it contains several individually compact source containers.
		if incumbent.has(seedHorizontalSource) && (!trial.SourceEligible || candidate.score.area > incumbent.score.area) {
			return incumbent, nil
		}
		if distinct {
			afterFlow, err := measureDirectionAgreement(ctx, graph)
			if err != nil {
				return incumbent, err
			}
			if afterFlow.distinct <= beforeFlow.distinct || afterFlow.all < beforeFlow.all || candidate.score.area > incumbent.score.area {
				return incumbent, nil
			}
		}
		if len(affected) > 0 {
			guard, err := limits.NewWorkGuard(ctx, "PortClearance", limits.MaxEngineEdges)
			if err != nil {
				return incumbent, err
			}
			for _, n := range graph.Nodes {
				if err := ctx.Err(); err != nil {
					return incumbent, err
				}
				prior := affected[n.ID]
				if prior == nil {
					continue
				}
				preserved, err := preservesPortClearance(guard, prior, n)
				if err != nil || !preserved {
					return incumbent, err
				}
				if gap, ok := gaps[n.ID]; ok {
					after, supported := parallelPortGap(n, false)
					if !supported || after <= gap {
						return incumbent, nil
					}
				}
			}
		}
		before, err := incumbent.inspectQuality(ctx)
		if err != nil {
			return incumbent, err
		}
		after, err := candidate.inspectQuality(ctx)
		if err != nil {
			return incumbent, err
		}
		if after.NodeOverlaps > before.NodeOverlaps || after.TextOcclusions > before.TextOcclusions ||
			after.RouteObstructions > before.RouteObstructions || after.InteriorCrossings > before.InteriorCrossings || after.Crossings > before.Crossings {
			return incumbent, nil
		}
		candidate.seed = incumbent.seed
		return candidate, nil
	})
}

// A free dimension can spread ports only on its two corresponding faces.
// For a parallel bundle to one peer, a crowded face can also receive ports
// that routing had to send around a corner.
func parallelPortGap(n *layoutgraph.Node, freeFacesOnly bool) (float64, bool) {
	if len(n.Edges) < 2 {
		return 0, false
	}
	var faces [4][]float64
	peer := n.Adjacent(n.Edges[0])
	for _, e := range n.Edges {
		if e.IsInvisible || e.IsLoop() || n.Adjacent(e) != peer || len(e.Points) < 2 {
			return 0, false
		}
		p := e.SourcePort()
		if e.To == n {
			p = e.TargetPort()
		}
		if !freeFacesOnly || n.DesiredWidth != nil {
			if math.Abs(p.X-n.TopLeft.X) < 1e-6 {
				faces[0] = append(faces[0], p.Y)
			} else if math.Abs(p.X-(n.TopLeft.X+n.Width)) < 1e-6 {
				faces[1] = append(faces[1], p.Y)
			}
		}
		if !freeFacesOnly || n.DesiredHeight != nil {
			if math.Abs(p.Y-n.TopLeft.Y) < 1e-6 {
				faces[2] = append(faces[2], p.X)
			} else if math.Abs(p.Y-(n.TopLeft.Y+n.Height)) < 1e-6 {
				faces[3] = append(faces[3], p.X)
			}
		}
	}
	gap := placementcost.SideEdgeSpacing
	for _, coords := range faces {
		xsort.Ordered(coords)
		for i := 1; i < len(coords); i++ {
			gap = math.Min(gap, coords[i]-coords[i-1])
		}
	}
	return gap, true
}

// Check each pair against its own previous distance. A preexisting overlap
// elsewhere on this node cannot hide a newly coincident pair. Euclidean
// distance includes neighboring faces, curved shapes and both ends of loops.
func preservesPortClearance(guard *limits.WorkGuard, before, after *layoutgraph.Node) (bool, error) {
	if err := guard.Add(int64(len(before.Edges) + len(after.Edges))); err != nil {
		return false, err
	}
	prior := make(map[layoutgraph.EntityID]*layoutgraph.Edge, len(before.Edges))
	for _, e := range before.Edges {
		prior[e.ID] = e
	}
	type endpoint struct{ old, current *geo.Point }
	ends := make([]endpoint, 0, len(after.Edges))
	for _, e := range after.Edges {
		if e.IsInvisible {
			continue
		}
		old := prior[e.ID]
		if old == nil || len(old.Points) < 2 || len(e.Points) < 2 {
			return false, nil
		}
		if e.From == after {
			ends = append(ends, endpoint{old.SourcePort(), e.SourcePort()})
		}
		if e.To == after {
			ends = append(ends, endpoint{old.TargetPort(), e.TargetPort()})
		}
	}
	// Pairs outside the desired spacing already have sufficient room. Sort by
	// the new x coordinate so that only a narrow strip needs comparisons.
	const spacing = placementcost.SideEdgeSpacing
	xsort.SharedFunc(ends, func(a, b endpoint) int { return cmp.Compare(a.current.X, b.current.X) })
	for i, a := range ends {
		for _, b := range ends[i+1:] {
			dx := b.current.X - a.current.X
			if dx >= spacing {
				break
			}
			if err := guard.Step(); err != nil {
				return false, err
			}
			dy := b.current.Y - a.current.Y
			next := dx*dx + dy*dy
			if next >= spacing*spacing {
				continue
			}
			dx, dy = b.old.X-a.old.X, b.old.Y-a.old.Y
			if next+1e-8 < dx*dx+dy*dy {
				return false, nil
			}
		}
	}
	return true, guard.Finish()
}

// countDistinctFacePorts counts distinct routed port coordinates on each of
// node n's four sides (top, bottom, left, right) in a completed routed graph.
func countDistinctFacePorts(n *layoutgraph.Node) (top, bottom, left, right int) {
	if n == nil || n.TopLeft == nil {
		return 0, 0, 0, 0
	}
	var faces [4][]float64 // 0=top, 1=bottom, 2=left, 3=right
	addEnd := func(p, next *geo.Point) {
		if p == nil || next == nil {
			return
		}
		side, coord := classifyEndpointFace(n, p, next)
		faces[side] = append(faces[side], coord)
	}
	for _, e := range n.Edges {
		if e.IsInvisible || e.IsLoop() || len(e.Points) < 2 {
			continue
		}
		if e.From == n {
			addEnd(e.Points[0], e.Points[1])
		}
		if e.To == n {
			addEnd(e.Points[len(e.Points)-1], e.Points[len(e.Points)-2])
		}
	}
	distinct := func(coords []float64) int {
		if len(coords) <= 1 {
			return len(coords)
		}
		xsort.Ordered(coords)
		cnt := 1
		prev := coords[0]
		for _, c := range coords[1:] {
			if c-prev > 1.0 {
				cnt++
				prev = c
			}
		}
		return cnt
	}
	return distinct(faces[0]), distinct(faces[1]), distinct(faces[2]), distinct(faces[3])
}

// considerPrescaleTrim inspects the finished winning layout's actual routed
// port distribution per face. When Prescale inflated a node symmetrically on an
// axis carrying <=1 distinct port:
//   - If allowRelayout is true, it tries a clean axis-informed Pass 2 on the
//     same seed first (optimal CellSize & native spacing).
//   - Whenever Pass 2 flips orientation, perturbs crossings, or allowRelayout
//     is false (e.g. after DirectedScopes), it falls back to in-place trimming
//     via TrimPrescaledCandidate (preserving exact placement topology).
//
// A shape in a scope ranked by shape: hierarchy can keep both axes when its
// connections spread over every face, leaving it as tall as it is wide in the
// flow. If no trim is admitted, such shapes try the trim again with the size
// their ranked faces need (rankedScopeCaps). That trim must not add bends:
// connections that leave a hub's sides with one bend each would leave its
// forward face with two.
func considerPrescaleTrim(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, allowRelayout, directedMode, refineRoutes bool) (seedResult, error) {
	// Skip very large graphs where an extra reroute pass would burn budget,
	// and preserve exact fork-join symmetry on centered-branch layouts.
	if len(incumbent.graph.Nodes) > 120 || len(incumbent.graph.Edges) > 180 || incumbent.has(seedCenteredBranches) {
		return incumbent, nil
	}
	// Preserve undirected tree orientation by trimming in place instead of
	// re-running full undirected placement (which may transpose the tree 90°).
	if len(incumbent.graph.NodeToTree) > 0 && len(incumbent.graph.Directions) == 0 {
		allowRelayout = false
	}
	measuredByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(input.graph.Nodes))
	for _, m := range input.graph.Nodes {
		if m != nil {
			measuredByID[m.ID] = m
		}
	}
	var caps, rankedCaps map[layoutgraph.EntityID]placement.AxisPrescale
	var affected, rankedAffected map[layoutgraph.EntityID]*layoutgraph.Node
	// The ranked trim reroutes and finishes the layout a second time, after
	// the general trim was refused, so it is kept to smaller graphs.
	rankedRoom := len(incumbent.graph.Nodes)+len(incumbent.graph.Edges) <= 120
	for _, n := range incumbent.graph.Nodes {
		if err := ctx.Err(); err != nil {
			return incumbent, err
		}
		if n == nil || n.IsContainer() || n.FixedTopLeft != nil || n.DesiredWidth != nil || n.DesiredHeight != nil ||
			n.IsTable() || n.IsClass() || n.IsImage() || n.IsInvisible || n.Shape.AspectRatio1() ||
			n.ShapeType() == shape.STEP_TYPE || n.Sequence != nil || len(n.Edges) < 2 {
			continue
		}
		orig := measuredByID[n.ID]
		if orig == nil {
			continue
		}
		if n.Width <= orig.Width+1.0 && n.Height <= orig.Height+1.0 {
			continue
		}
		// Only where the source writes the keyword, not where a layout trial
		// ranks a scope on its own: diagrams without it lay out as before.
		if rankedRoom && incumbent.graph.HasHierarchyKeyword(n.Container) {
			if w, h, ok := rankedScopeCaps(incumbent.graph, n, orig); ok {
				if rankedCaps == nil {
					rankedCaps = make(map[layoutgraph.EntityID]placement.AxisPrescale)
					rankedAffected = make(map[layoutgraph.EntityID]*layoutgraph.Node)
				}
				rankedCaps[n.ID] = placement.AxisPrescale{Width: w, Height: h}
				rankedAffected[n.ID] = n
			}
		}
		top, bot, left, right := countDistinctFacePorts(n)
		tb := max(top, bot)
		lr := max(left, right)
		wantW := orig.Width
		if tb >= 2 {
			wantW = max(wantW, float64(tb+1)*placementcost.SideEdgeSpacing)
			// Never shrink a loaded face that was intentionally stretched wider
			// than the cross axis (e.g. HierarchyVisibility / directed fan stretch).
			if n.Width > n.Height+1.0 {
				wantW = n.Width
			}
		}
		wantH := orig.Height
		if lr >= 2 {
			wantH = max(wantH, float64(lr+1)*placementcost.SideEdgeSpacing)
			if n.Height > n.Width+1.0 {
				wantH = n.Height
			}
		}
		// Keep ovals wider than tall when they started horizontal so a multi-port
		// left/right face does not turn an oval into a tall skinny vertical pill.
		if n.ShapeType() == shape.OVAL_TYPE && orig.Width >= orig.Height {
			wantW = max(wantW, wantH)
		}
		wantW = min(wantW, n.Width)
		wantH = min(wantH, n.Height)
		if wantW >= n.Width-1.0 && wantH >= n.Height-1.0 {
			continue
		}
		if caps == nil {
			caps = make(map[layoutgraph.EntityID]placement.AxisPrescale)
			affected = make(map[layoutgraph.EntityID]*layoutgraph.Node)
		}
		caps[n.ID] = placement.AxisPrescale{Width: wantW, Height: wantH}
		affected[n.ID] = n
	}
	if len(caps) == 0 && len(rankedCaps) == 0 {
		return incumbent, nil
	}

	before, err := incumbent.inspectQuality(ctx)
	if err != nil {
		return incumbent, err
	}
	beforeDiags := countRouteDiagonals(incumbent.graph)
	beforeCollinear := countCollinearRoutePairs(incumbent.graph)
	beforeBends := countRouteBends(incumbent.graph)
	beforeEscapes := countContainerEscapes(incumbent.graph)
	beforeOverlaps := countBoxOverlaps(incumbent.graph)
	beforeLoops := countLoopCollisions(incumbent.graph)

	trimmed, rankedTrim := affected, false
	admit := func(label string, graph *layoutgraph.Graph) (seedResult, bool, error) {
		if graph == nil || graph == incumbent.graph {
			return incumbent, false, nil
		}
		candidate, err := evaluateSeedResult(ctx, input, graph)
		if err != nil {
			return incumbent, false, err
		}
		candidate.seed = incumbent.seed
		finished, err := finishSelectedLayout(ctx, source, input, candidate, refineRoutes)
		if err != nil {
			return incumbent, false, err
		}
		candidate, err = evaluateSeedResult(ctx, input, finished.graph)
		if err != nil {
			return incumbent, false, err
		}
		graph = candidate.graph
		after, err := candidate.inspectQuality(ctx)
		if err != nil {
			return incumbent, false, err
		}
		afterDiags := countRouteDiagonals(graph)
		afterCollinear := countCollinearRoutePairs(graph)
		afterBends := countRouteBends(graph)
		if after.NodeOverlaps > before.NodeOverlaps ||
			after.TextOcclusions > before.TextOcclusions ||
			after.RouteObstructions > before.RouteObstructions ||
			after.HiddenTerminals > before.HiddenTerminals ||
			after.InteriorCrossings > before.InteriorCrossings ||
			after.Crossings > before.Crossings ||
			afterDiags > beforeDiags ||
			afterCollinear > beforeCollinear ||
			countContainerEscapes(graph) > beforeEscapes ||
			countBoxOverlaps(graph) > beforeOverlaps ||
			countLoopCollisions(graph) > beforeLoops ||
			afterBends > beforeBends && (rankedTrim || label == "trim" && candidate.score.area >= incumbent.score.area*0.99) {
			return incumbent, false, nil
		}
		var failedIDs []layoutgraph.EntityID
		for _, n := range graph.Nodes {
			prior := trimmed[n.ID]
			if prior == nil {
				continue
			}
			if !preservesSameFacePortClearance(prior, n) {
				failedIDs = append(failedIDs, n.ID)
			}
		}
		if len(failedIDs) > 0 {
			return incumbent, false, &trimmedPortFailure{nodeIDs: failedIDs}
		}
		if candidate.score.area > incumbent.score.area+1.0 {
			return incumbent, false, nil
		}
		candidate.seed = incumbent.seed
		return candidate, true, nil
	}

	attempt := func() (seedResult, error) {
		if allowRelayout {
			graphA, err := engine.Layout(ctx, input.graph, engine.LayoutOptions{Seed: incumbent.seed, PrescaleCaps: caps})
			if err == nil {
				if cand, ok, admitErr := admit("2pass", graphA); ok {
					return cand, nil
				} else if admitErr != nil {
					if _, isPort := admitErr.(*trimmedPortFailure); !isPort {
						return incumbent, admitErr
					}
				}
			}
		}
		trimCaps := caps
		for attempt := 0; attempt < 2 && len(trimCaps) > 0; attempt++ {
			graphB, err := engine.TrimPrescaledCandidate(ctx, incumbent.graph, input.graph, trimCaps, directedMode)
			if err != nil {
				return incumbent, err
			}
			cand, ok, admitErr := admit("trim", graphB)
			if ok {
				return cand, nil
			}
			if pf, isPort := admitErr.(*trimmedPortFailure); isPort && attempt == 0 && len(pf.nodeIDs) < len(trimCaps) {
				nextCaps := make(map[layoutgraph.EntityID]placement.AxisPrescale, len(trimCaps)-len(pf.nodeIDs))
				drop := make(map[layoutgraph.EntityID]bool, len(pf.nodeIDs))
				for _, id := range pf.nodeIDs {
					drop[id] = true
				}
				for id, c := range trimCaps {
					if !drop[id] {
						nextCaps[id] = c
					}
				}
				trimCaps = nextCaps
				continue
			}
			if admitErr != nil {
				if _, isPort := admitErr.(*trimmedPortFailure); !isPort {
					return incumbent, admitErr
				}
			}
			break
		}
		return incumbent, nil
	}
	selected := incumbent
	if len(caps) > 0 {
		var err error
		preview, _ := ctx.Value(stretchPreviewKey{}).(*stretchPreview)
		parallel := allowRelayout && !directedMode && preview.prepare(ctx, input, incumbent) && runParallelTrials(ctx, 2, nil, func(i int) {
			if i == 0 {
				selected, err = refineSeedResult(ctx, incumbent, attempt)
			} else {
				preview.run(ctx, input)
			}
		})
		if !parallel {
			selected, err = refineSeedResult(ctx, incumbent, attempt)
		}
		if err != nil || selected.graph != incumbent.graph {
			return selected, err
		}
	}
	if len(rankedCaps) == 0 || mapsEqualPrescaleCaps(caps, rankedCaps) {
		return selected, nil
	}
	caps, trimmed, rankedTrim = rankedCaps, rankedAffected, true
	return refineSeedResult(ctx, incumbent, attempt)
}

// considerKeywordFlowAxisBars tries laying out a diagram that has multi-edge
// rectangular hubs inside shape: hierarchy scopes using flow-axis-only prescale
// caps (wide bars instead of inflated squares) paired with evenly-spaced
// flow-face ports (routing.WithKeywordFacePorts). It keeps the candidate only
// when it strictly reduces visual crossings (or materially shrinks the canvas
// at equal crossings) without introducing overlaps, occlusions, obstructions,
// escapes, or loop collisions.
func considerKeywordFlowAxisBars(
	ctx context.Context,
	source *d2graph.Graph,
	input seedInput,
	seeds []int64,
	concurrency int,
	placementSeed int64,
	incumbent seedResult,
	refineRoutes bool,
	preview *barPreview,
) (seedResult, error) {
	if len(incumbent.graph.Nodes) > 120 || len(incumbent.graph.Edges) > 180 || incumbent.has(seedCenteredBranches) {
		return incumbent, nil
	}
	caps := placement.KeywordFlowAxisCaps(input.graph)
	if len(caps) == 0 {
		return incumbent, nil
	}
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		before, err := incumbent.inspectQuality(ctx)
		if err != nil {
			return incumbent, err
		}
		incHasBloatedHub := hasBloatedKeywordHub(input.graph, incumbent.graph, caps)
		if before.InteriorCrossings == 0 && !incHasBloatedHub {
			return incumbent, nil
		}
		beforeEscapes := countContainerEscapes(incumbent.graph)
		beforeOverlaps := countBoxOverlaps(incumbent.graph)
		beforeLoops := countLoopCollisions(incumbent.graph)
		beforeBends := countRouteBends(incumbent.graph)
		beforeForward, _ := nestedForwardEdges(incumbent.graph)

		trialCtx := placement.WithPrescaleCaps(routing.WithKeywordFacePorts(ctx), caps)
		plan := planBarTrials(seeds, placementSeed, before.InteriorCrossings, incHasBloatedHub, incumbent.has(seedKeywordOrderDiffers))

		var bestCand seedResult
		var bestICross int64
		var bestLen float64
		var bestBends int
		haveBest := false

		considerCandidate := func(runCtx context.Context, cand seedResult, seed int64, kwOrd bool) {
			if cand.graph == nil {
				return
			}
			cand, err := evaluateSeedResult(runCtx, input, cand.graph)
			if err != nil {
				return
			}
			cand.seed = seed
			cand.set(seedElasticKeywordOrder, kwOrd || incumbent.has(seedElasticKeywordOrder))
			after, err := cand.inspectQuality(runCtx)
			if err != nil {
				return
			}
			if after.NodeOverlaps > before.NodeOverlaps ||
				after.TextOcclusions > before.TextOcclusions ||
				after.RouteObstructions > before.RouteObstructions ||
				after.InteriorCrossings > before.InteriorCrossings ||
				countContainerEscapes(cand.graph) > beforeEscapes ||
				countBoxOverlaps(cand.graph) > beforeOverlaps ||
				countLoopCollisions(cand.graph) > beforeLoops {
				return
			}
			afterBends := countRouteBends(cand.graph)
			afterForward, _ := nestedForwardEdges(cand.graph)
			better := false
			if after.InteriorCrossings < before.InteriorCrossings {
				// Strictly fewer visual crossings: require reasonable area
				// and wire length, preserve forward direction unless
				// crossing savings are large, and avoid hidden-terminal
				// regressions on small savings.
				crossDrop := before.InteriorCrossings - after.InteriorCrossings
				maxAreaRatio := 1.05
				if crossDrop >= 4 && after.RouteLength < before.RouteLength {
					maxAreaRatio = 1.25
				} else if incHasBloatedHub && !hasBloatedKeywordHub(input.graph, cand.graph, caps) {
					maxAreaRatio = 1.15
				}
				if cand.score.area <= incumbent.score.area*maxAreaRatio &&
					after.RouteLength <= before.RouteLength*1.30 &&
					(afterForward >= beforeForward || crossDrop >= 4) &&
					(after.HiddenTerminals <= before.HiddenTerminals || crossDrop >= 4) {
					better = true
				}
			} else if after.HiddenTerminals <= before.HiddenTerminals &&
				afterForward >= beforeForward {
				noNewForks := after.Crossings <= before.Crossings
				if afterBends <= beforeBends &&
					cand.score.area < incumbent.score.area*0.85 &&
					after.RouteLength <= before.RouteLength &&
					(noNewForks || afterForward > beforeForward || after.HiddenTerminals < before.HiddenTerminals) {
					better = true
				} else if noNewForks &&
					incHasBloatedHub &&
					!hasBloatedKeywordHub(input.graph, cand.graph, caps) &&
					cand.score.area <= incumbent.score.area*1.15 &&
					after.RouteLength <= before.RouteLength*1.15 &&
					afterBends <= beforeBends+max(4, len(caps)*2) {
					better = true
				}
			}
			if !better {
				return
			}
			betterRank := !haveBest || after.InteriorCrossings < bestICross
			if !betterRank && after.InteriorCrossings == bestICross {
				if after.RouteLength < bestLen*0.85 {
					betterRank = true
				} else if bestLen < after.RouteLength*0.85 {
					betterRank = false
				} else if cand.score.area < bestCand.score.area || (cand.score.area == bestCand.score.area && afterBends < bestBends) {
					betterRank = true
				}
			}
			if betterRank {
				bestCand = cand
				bestICross = after.InteriorCrossings
				bestLen = after.RouteLength
				bestBends = afterBends
				haveBest = true
			}
		}

		if preview != nil && before.InteriorCrossings >= fullBarCrossings {
			preview.visit(trialCtx, considerCandidate)
		} else if err := plan.run(trialCtx, source, input, concurrency, refineRoutes, considerCandidate); err != nil {
			return incumbent, err
		}
		if haveBest {
			return bestCand, nil
		}
		return incumbent, nil
	})
}

// At or above this threshold the bar search visits every seed in both orders.
// Only the final comparison depends on the incumbent.
const fullBarCrossings = 8

type barTrials struct {
	seeds              []int64
	maxFinish          int
	eligible, required bool
}

func planBarTrials(seeds []int64, winner, crossings int64, bloated, orderDiffers bool) barTrials {
	var plan barTrials
	plan.eligible = crossings >= 2 || bloated
	plan.required = plan.eligible && (orderDiffers || crossings >= fullBarCrossings)
	if crossings >= 3 || crossings > 0 && bloated {
		plan.seeds = seeds
		plan.maxFinish = 2
		if crossings >= fullBarCrossings {
			plan.maxFinish = max(1, len(plan.seeds))
		}
	} else if plan.eligible {
		plan.maxFinish = 1
	}
	if len(plan.seeds) <= 1 {
		plan.seeds = []int64{winner}
	}
	return plan
}

type acceptBar func(context.Context, seedResult, int64, bool)

// Keep generation independent of scoring against the selected layout. Emit
// every candidate in comparison order, including the second visits.
func (plan barTrials) run(trialCtx context.Context, source *d2graph.Graph, input seedInput, concurrency int, refineRoutes bool, considerCandidate acceptBar) error {
	// Run raw bar-prescaled seeds in parallel with probes enabled so
	// fixedGapTargets, staggeredHerd, and keywordOrderDiffers avoid
	// redundant finishing passes.
	place := func(runCtx context.Context, kwOrd bool) []localSeedAttempt {
		workers := concurrency
		if slots, ok := runCtx.Value(trialWorkersKey{}).(int); ok {
			workers = min(workers, slots)
		}
		rawCtx := runCtx
		if !kwOrd {
			rawCtx = probeKeywordOrders(runCtx)
		}
		attempts := make([]localSeedAttempt, len(plan.seeds))
		attemptSeeds(plan.seeds, min(workers, len(plan.seeds)), func(index int, seed int64) localSeedAttempt {
			return runLocalSeed(rawCtx, input, index, seed)
		}, func(attempt localSeedAttempt) {
			attempts[attempt.index] = attempt
		})
		return attempts
	}

	finish := func(runCtx context.Context, kwOrd bool, attempts []localSeedAttempt, accept acceptBar) (bool, error) {
		incomplete := false
		type rankedAttempt struct {
			attempt localSeedAttempt
			hard    int64
			cross   int64
		}
		var ranked []rankedAttempt
		for _, att := range attempts {
			if err := trialCtx.Err(); err != nil {
				return false, err
			}
			if att.err != nil || att.result.graph == nil {
				incomplete = true
				continue
			}

			if q, err := quality.Inspect(runCtx, att.result.graph); err == nil {
				ranked = append(ranked, rankedAttempt{
					attempt: att,
					hard:    q.NodeOverlaps + q.TextOcclusions + q.RouteObstructions,
					cross:   q.InteriorCrossings,
				})
			} else {
				incomplete = true
			}
			rawClone, err := layoutgraph.Clone(runCtx, att.result.graph)
			if err != nil {
				incomplete = true
				if trialCtx.Err() != nil {
					return false, trialCtx.Err()
				}
				continue
			}
			rawCand := att.result
			rawCand.graph = rawClone
			rawCand.seed = att.seed
			if finished, err := finishSelectedLayout(runCtx, source, input, rawCand, refineRoutes); err == nil {
				accept(runCtx, finished, att.seed, kwOrd)
			} else {
				incomplete = true
			}
		}
		for i := 1; i < len(ranked); i++ {
			cur := ranked[i]
			j := i - 1
			for j >= 0 {
				b := ranked[j]
				sc := cur.attempt.result.score.compare(b.attempt.result.score)
				if cur.hard > b.hard || (cur.hard == b.hard && (cur.cross > b.cross || (cur.cross == b.cross && (sc > 0 || (sc == 0 && cur.attempt.index > b.attempt.index))))) {
					break
				}
				ranked[j+1] = b
				j--
			}
			ranked[j+1] = cur
		}
		maxFinish := min(plan.maxFinish, len(ranked))

		// Each ranked candidate owns its seed graph. Compare finished results
		// in rank order, regardless of which worker completed first.
		type finishResult struct {
			candidate      seedResult
			err, workerErr error
		}
		results := make([]finishResult, maxFinish)
		complete := func(c context.Context, i int) {
			r := &results[i]
			defer recoverAsError("hierarchy trial", &r.workerErr)
			att := ranked[i].attempt
			r.candidate = att.result
			r.candidate.seed = att.seed
			r.err = finishPasses(c, source, input, &r.candidate)
		}
		parallel := runTrialGroups(runCtx, maxFinish, complete)
		for i := range results {
			if err := trialCtx.Err(); err != nil {
				return false, err
			}
			if !parallel {
				complete(runCtx, i)
			}
			r := results[i]
			if r.workerErr != nil {
				return false, r.workerErr
			}
			if r.err != nil {
				if trialCtx.Err() != nil {
					return false, r.err
				}
				incomplete = true
				continue
			}
			accept(runCtx, r.candidate, ranked[i].attempt.seed, kwOrd)
		}
		return !incomplete, nil
	}

	// Run the second mode if a seed found a better ordering or if
	// the incumbent needs another trial regardless of seed.
	// In the latter case, check the actual ranks in every affected placement,
	// including ones reached only while finishing. Only the order of keyword
	// scopes distinguishes the two modes.
	ordinary := trialCtx
	var unchanged func() bool
	buffered := len(plan.seeds) <= defaultMaxSeedConcurrency && trialCtx.Done() != nil && !layoutgraph.HasTransactionWorkGuard(trialCtx)
	if buffered && plan.required {
		ordinary, unchanged = hierarchy.WithKeywordOrderCheck(trialCtx)
	}
	attempts := place(ordinary, false)
	differs := false
	for _, a := range attempts {
		if a.err == nil && a.result.graph != nil && a.result.has(seedKeywordOrderDiffers) {
			differs = true
			break
		}
	}
	second := plan.required || plan.eligible && differs
	// Ranking uses a relative wire-length threshold, so preserve the whole
	// sequence of comparisons, including a second visit to identical candidates.
	var delayed []seedResult
	save := func(_ context.Context, r seedResult, seed int64, _ bool) {
		r.seed = seed
		delayed = append(delayed, r)
	}
	ordered := hierarchy.WithKeywordOrder(trialCtx)
	// Once any raw order differs there is no chance of reuse. Buffer
	// the ordered results while the ordinary workers finish. Otherwise
	// save the ordinary results only while they could still be reused.
	runBoth := second && buffered && (differs || unchanged != nil && !unchanged())
	var firstErr, secondErr error
	if runBoth && runTrialGroups(trialCtx, 2, func(c context.Context, i int) {
		if i == 0 {
			c = hierarchy.WithKeywordOrder(c)
			_, secondErr = finish(c, true, place(c, true), save)
		} else {
			defer recoverAsError("ordinary hierarchy trial", &firstErr)
			_, firstErr = finish(c, false, attempts, considerCandidate)
		}
	}) {
		if firstErr != nil {
			return firstErr
		}
		if secondErr != nil {
			return secondErr
		}
	} else {
		accept := considerCandidate
		replay := second && !differs && unchanged != nil && unchanged()
		if replay {
			accept = func(c context.Context, r seedResult, seed int64, kw bool) {
				considerCandidate(c, r, seed, kw)
				save(c, r, seed, kw)
			}
		} else {
			ordinary = trialCtx
		}
		complete, err := finish(ordinary, false, attempts, accept)
		if err != nil {
			return err
		}
		if second && !(replay && complete && unchanged()) {
			delayed = nil
			if _, err := finish(ordered, true, place(ordered, true), considerCandidate); err != nil {
				return err
			}
		}
	}
	for _, v := range delayed {
		considerCandidate(ordered, v, v.seed, true)
	}
	return nil
}

// hasBloatedKeywordHub reports whether g contains a rectangular leaf in a
// shape: hierarchy scope whose flow-axis dimension was inflated well past its
// measured size (turning a multi-edge hub into an oversized square).
func hasBloatedKeywordHub(orig, g *layoutgraph.Graph, caps map[layoutgraph.EntityID]placement.AxisPrescale) bool {
	measured := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(orig.Nodes))
	for _, n := range orig.Nodes {
		if n != nil {
			measured[n.ID] = n
		}
	}
	for _, n := range g.Nodes {
		if n == nil {
			continue
		}
		if _, ok := caps[n.ID]; !ok {
			continue
		}
		m := measured[n.ID]
		if m == nil {
			continue
		}
		if g.Direction(n.Container).IsHorizontal() {
			if n.Width > m.Width+16.0 {
				return true
			}
		} else if n.Height > m.Height+16.0 {
			return true
		}
	}
	return false
}

func mapsEqualPrescaleCaps(a, b map[layoutgraph.EntityID]placement.AxisPrescale) bool {
	if len(a) != len(b) {
		return false
	}
	for id, va := range a {
		vb, ok := b[id]
		if !ok || math.Abs(va.Width-vb.Width) > 0.5 || math.Abs(va.Height-vb.Height) > 0.5 || va.KeepFontSize != vb.KeepFontSize {
			return false
		}
	}
	return true
}

// rankedScopeCaps sizes a shape of a ranked scope for its flow axis: keep the
// prescaled cross-flow span so wide hubs keep room for flow-face ports, and
// restore the flow-axis span to its measured size so multi-edge nodes do not
// stay bloated into giant squares. Clamped to the node's current size so
// trimming never inflates.
func rankedScopeCaps(g *layoutgraph.Graph, n, orig *layoutgraph.Node) (float64, float64, bool) {
	room := float64(busierRankFace(g, n)+1) * placementcost.SideEdgeSpacing
	w, h := max(orig.Width, room), orig.Height
	if g.Direction(n.Container).IsHorizontal() {
		w, h = orig.Width, max(orig.Height, room)
	}
	if n.ShapeType() == shape.OVAL_TYPE && orig.Width >= orig.Height {
		w = max(w, h)
	}
	w = min(w, n.Width)
	h = min(h, n.Height)
	return w, h, w < n.Width-1.0 || h < n.Height-1.0
}

// busierRankFace counts, for each of n's two faces toward the neighboring
// ranks, the connections whose other end lies past that face along the flow,
// and returns the larger count.
func busierRankFace(g *layoutgraph.Graph, n *layoutgraph.Node) int {
	if n.TopLeft == nil {
		return 0
	}
	horizontal := g.Direction(n.Container).IsHorizontal()
	lo, hi := n.TopLeft.Y, n.TopLeft.Y+n.Height
	if horizontal {
		lo, hi = n.TopLeft.X, n.TopLeft.X+n.Width
	}
	var before, after int
	for _, e := range n.Edges {
		other := e.From
		if other == n {
			other = e.To
		}
		if other == nil || other.TopLeft == nil {
			continue
		}
		center := other.TopLeft.Y + other.Height/2
		if horizontal {
			center = other.TopLeft.X + other.Width/2
		}
		if center > hi {
			after++
		} else if center < lo {
			before++
		}
	}
	return max(before, after)
}

type trimmedPortFailure struct {
	nodeIDs []layoutgraph.EntityID
}

func (e *trimmedPortFailure) Error() string { return "trimmed port clearance failure" }

// countContainerEscapes counts the shapes that are not drawn wholly inside
// their container. Closing the gaps of a trimmed layout can move a container
// and some of its children by different amounts.
func countContainerEscapes(g *layoutgraph.Graph) int {
	count := 0
	for _, n := range g.Nodes {
		c := n.Container
		if c == nil || n.TopLeft == nil || c.TopLeft == nil {
			continue
		}
		if n.TopLeft.X < c.TopLeft.X-1 || n.TopLeft.Y < c.TopLeft.Y-1 ||
			n.TopLeft.X+n.Width > c.TopLeft.X+c.Width+1 || n.TopLeft.Y+n.Height > c.TopLeft.Y+c.Height+1 {
			count++
		}
	}
	return count
}

// countBoxOverlaps counts the pairs of shapes, neither inside the other, whose
// boxes overlap. Quality inspection counts overlaps only between rectangles.
// Fitting the containers of a trimmed layout again can grow one over a
// neighbor, whatever its shape: the nested placement fits a container around
// the boxes of its shapes, with no room for an outside label at its edge. The
// axis-informed Pass 2 is held to the same count as the trim.
func countBoxOverlaps(g *layoutgraph.Graph) int {
	count := 0
	for i, a := range g.Nodes {
		if a.TopLeft == nil || a.IsInvisible {
			continue
		}
		for _, b := range g.Nodes[i+1:] {
			if b.TopLeft == nil || b.IsInvisible || a.IsDescendantOf(b) || b.IsDescendantOf(a) {
				continue
			}
			if a.TopLeft.X+a.Width > b.TopLeft.X+1 && b.TopLeft.X+b.Width > a.TopLeft.X+1 &&
				a.TopLeft.Y+a.Height > b.TopLeft.Y+1 && b.TopLeft.Y+b.Height > a.TopLeft.Y+1 {
				count++
			}
		}
	}
	return count
}

// countLoopCollisions counts the pairs of a self-loop and another shape whose
// box the loop's route enters. Quality inspection does not see these when the
// shape is not a rectangle.
func countLoopCollisions(g *layoutgraph.Graph) int {
	count := 0
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || !e.IsLoop() || len(e.Points) < 2 {
			continue
		}
		for _, n := range g.Nodes {
			if n == e.From || n.TopLeft == nil || e.From.IsDescendantOf(n) {
				continue
			}
			for i := 1; i < len(e.Points); i++ {
				if n.OverlapsLine(e.Points[i-1], e.Points[i], -2) {
					count++
					break
				}
			}
		}
	}
	return count
}

func countRouteBends(g *layoutgraph.Graph) int {
	if g == nil {
		return 0
	}
	bends := 0
	for _, e := range g.Edges {
		if e != nil && !e.IsInvisible && len(e.Points) > 2 {
			bends += len(e.Points) - 2
		}
	}
	return bends
}

// countCollinearRoutePairs counts pairs of distinct edges whose orthogonal
// segments overlap collinearly by more than 2px (guards against turning crisp
// separate wires into merged trunks during axis trimming).
func countCollinearRoutePairs(g *layoutgraph.Graph) int {
	if g == nil || len(g.Edges) < 2 {
		return 0
	}
	type orthoSeg struct {
		edge       int
		horizontal bool
		coord      float64
		lo, hi     float64
	}
	var segs []orthoSeg
	for ei, e := range g.Edges {
		if e == nil || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			a, b := e.Points[i-1], e.Points[i]
			if math.Abs(a.Y-b.Y) <= 0.5 && math.Abs(a.X-b.X) > 2.0 {
				segs = append(segs, orthoSeg{edge: ei, horizontal: true, coord: a.Y, lo: min(a.X, b.X), hi: max(a.X, b.X)})
			} else if math.Abs(a.X-b.X) <= 0.5 && math.Abs(a.Y-b.Y) > 2.0 {
				segs = append(segs, orthoSeg{edge: ei, horizontal: false, coord: a.X, lo: min(a.Y, b.Y), hi: max(a.Y, b.Y)})
			}
		}
	}
	seen := make(map[[2]int]struct{})
	for i := 0; i < len(segs); i++ {
		a := segs[i]
		for j := i + 1; j < len(segs); j++ {
			b := segs[j]
			if a.edge == b.edge || a.horizontal != b.horizontal {
				continue
			}
			if math.Abs(a.coord-b.coord) > 0.5 {
				continue
			}
			if min(a.hi, b.hi)-max(a.lo, b.lo) > 2.0 {
				k := [2]int{a.edge, b.edge}
				if k[0] > k[1] {
					k[0], k[1] = k[1], k[0]
				}
				seen[k] = struct{}{}
			}
		}
	}
	return len(seen)
}

func classifyEndpointFace(n *layoutgraph.Node, p, next *geo.Point) (side int, coord float64) {
	adx := math.Abs(p.X - next.X)
	ady := math.Abs(p.Y - next.Y)
	cx := n.TopLeft.X + n.Width/2
	cy := n.TopLeft.Y + n.Height/2
	if adx < ady {
		if p.Y <= cy {
			return 0, p.X
		}
		return 1, p.X
	}
	if ady < adx {
		if p.X <= cx {
			return 2, p.Y
		}
		return 3, p.Y
	}
	dt := math.Abs(p.Y-n.TopLeft.Y) / max(1, n.Height)
	db := math.Abs(p.Y-(n.TopLeft.Y+n.Height)) / max(1, n.Height)
	dl := math.Abs(p.X-n.TopLeft.X) / max(1, n.Width)
	dr := math.Abs(p.X-(n.TopLeft.X+n.Width)) / max(1, n.Width)
	mn := min(min(dt, db), min(dl, dr))
	switch mn {
	case dt:
		return 0, p.X
	case db:
		return 1, p.X
	case dl:
		return 2, p.Y
	default:
		return 3, p.Y
	}
}

// preservesSameFacePortClearance checks that trimming a node's unloaded axis
// did not squeeze or fuse ports sharing the same face below SideEdgeSpacing.
func preservesSameFacePortClearance(before, after *layoutgraph.Node) bool {
	if before == nil || after == nil || before.TopLeft == nil || after.TopLeft == nil {
		return false
	}
	priorEdge := make(map[layoutgraph.EntityID]*layoutgraph.Edge, len(before.Edges))
	for _, e := range before.Edges {
		priorEdge[e.ID] = e
	}
	type facePort struct {
		coord float64
		old   *geo.Point
		edge  *layoutgraph.Edge
	}
	var faces [4][]facePort
	add := func(e *layoutgraph.Edge, isSource bool) bool {
		old := priorEdge[e.ID]
		if old == nil || len(old.Points) < 2 || len(e.Points) < 2 {
			return false
		}
		var p, next, oldP *geo.Point
		if isSource {
			p, next, oldP = e.Points[0], e.Points[1], old.Points[0]
		} else {
			p, next, oldP = e.Points[len(e.Points)-1], e.Points[len(e.Points)-2], old.Points[len(old.Points)-1]
		}
		side, coord := classifyEndpointFace(after, p, next)
		faces[side] = append(faces[side], facePort{coord: coord, old: oldP, edge: e})
		return true
	}
	for _, e := range after.Edges {
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		if e.From == after && !add(e, true) {
			return false
		}
		if e.To == after && !add(e, false) {
			return false
		}
	}
	const parallelSpacing = 36.0
	const distinctSpacing = 15.0
	for side, list := range faces {
		if len(list) < 2 {
			continue
		}
		// Top/Bottom (sides 0, 1) depend on Width; Left/Right (sides 2, 3) depend on Height.
		faceShrank := (side <= 1 && after.Width < before.Width-0.5) ||
			(side >= 2 && after.Height < before.Height-0.5)
		sort.Slice(list, func(i, j int) bool { return cmp.Less(list[i].coord, list[j].coord) })
		for i, a := range list {
			for _, b := range list[i+1:] {
				d := b.coord - a.coord
				if d >= parallelSpacing-1e-6 {
					break
				}
				oldD := math.Hypot(b.old.X-a.old.X, b.old.Y-a.old.Y)
				// Never fuse two previously distinct ports into the same point.
				if oldD >= 1.0 && d < 1.0 {
					return false
				}
				minSpacing := distinctSpacing
				if a.edge.IsDuplicateOf(b.edge) && faceShrank {
					minSpacing = parallelSpacing
				} else if a.edge.IsDuplicateOf(b.edge) {
					minSpacing = 24.0
				}
				if d < minSpacing-1e-6 && d+1.0 < oldD {
					return false
				}
			}
		}
	}
	return true
}
