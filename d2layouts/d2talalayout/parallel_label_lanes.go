package d2talalayout

import (
	"cmp"
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

type parallelVerticalBundle struct {
	upper, lower *layoutgraph.Node
	edges        []*layoutgraph.Edge // sorted left-to-right by X
	yTopMax      float64
	yBotMin      float64
}

// considerParallelLabelLanes detects straight vertical parallel edge bundles
// whose labels collide with adjacent wires, labels, or container borders, and
// refines them using minimum-bend lane fanning:
//   - Tier 1 (0 bends): spread straight lanes within the shared face with
//     centered interior labels.
//   - Tier 2 (minimum nested brackets): keep as many interior wires straight as
//     fit inside the face and step only outer wires into symmetric orthogonal
//     brackets with staggered centered labels.
func considerParallelLabelLanes(ctx context.Context, _ *d2graph.Graph, input seedInput, incumbent seedResult) (seedResult, error) {
	if incumbent.graph == nil || len(incumbent.graph.Nodes) > 120 || len(incumbent.graph.Edges) > 180 || incumbent.has(seedCenteredBranches) {
		return incumbent, nil
	}
	bundles := findCollidingVerticalBundles(incumbent.graph)
	if len(bundles) == 0 {
		return incumbent, nil
	}

	before, err := quality.Inspect(ctx, incumbent.graph)
	if err != nil {
		return incumbent, err
	}
	if before.TextOcclusions == 0 {
		return incumbent, nil
	}
	beforeDiags := countRouteDiagonals(incumbent.graph)
	beforeCollinear := countCollinearRoutePairs(incumbent.graph)

	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		g, err := layoutgraph.Clone(ctx, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
		clonedBundles := findCollidingVerticalBundles(g)
		if len(clonedBundles) == 0 {
			return incumbent, nil
		}
		modified := false
		for _, b := range clonedBundles {
			if err := ctx.Err(); err != nil {
				return incumbent, err
			}
			// Re-measure bounds in case an earlier bundle shifted ranks down.
			refreshBundleBounds(&b)
			if refineVerticalParallelBundle(g, b) {
				modified = true
			}
		}
		if !modified {
			return incumbent, nil
		}
		if !hasFixedTopLeftNode(g) {
			placement.Normalize(g)
		}
		after, err := quality.Inspect(ctx, g)
		if err != nil {
			return incumbent, err
		}
		afterDiags := countRouteDiagonals(g)
		afterCollinear := countCollinearRoutePairs(g)
		if after.TextOcclusions >= before.TextOcclusions ||
			after.NodeOverlaps > before.NodeOverlaps ||
			after.RouteObstructions > before.RouteObstructions ||
			after.HiddenTerminals > before.HiddenTerminals ||
			after.InteriorCrossings > before.InteriorCrossings ||
			after.Crossings > before.Crossings ||
			afterDiags > beforeDiags ||
			afterCollinear > beforeCollinear {
			return incumbent, nil
		}
		cand, err := evaluateSeedResult(ctx, input, g)
		if err != nil {
			return incumbent, err
		}
		cand.seed = incumbent.seed
		return cand, nil
	})
}

func hasFixedTopLeftNode(g *layoutgraph.Graph) bool {
	for _, n := range g.Nodes {
		if n != nil && n.FixedTopLeft != nil {
			return true
		}
	}
	return false
}

func findCollidingVerticalBundles(g *layoutgraph.Graph) []parallelVerticalBundle {
	type pairKey struct {
		upper, lower *layoutgraph.Node
	}
	groups := make(map[pairKey][]*layoutgraph.Edge)
	var keys []pairKey
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || e.IsCurve || e.HasTableColumn() ||
			e.From == nil || e.To == nil || e.From.IsContainer() || e.To.IsContainer() ||
			e.From.TopLeft == nil || e.To.TopLeft == nil ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			len(e.Points) != 2 {
			continue
		}
		p0, p1 := e.Points[0], e.Points[1]
		if math.Abs(p0.X-p1.X) > 0.5 || math.Abs(p0.Y-p1.Y) < 20 {
			continue
		}
		upper, lower := e.From, e.To
		if upper.TopLeft.Y > lower.TopLeft.Y {
			upper, lower = lower, upper
		}
		if upper.TopLeft.Y+upper.Height > lower.TopLeft.Y+2 {
			continue
		}
		k := pairKey{upper: upper, lower: lower}
		if _, ok := groups[k]; !ok {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], e)
	}
	var out []parallelVerticalBundle
	for _, k := range keys {
		edges := groups[k]
		if len(edges) < 2 && !labelSpillsOutOfFrame(edges[0]) {
			continue
		}
		hasMovableLabel := false
		for _, e := range edges {
			if e.Label != nil && !e.Label.PositionFixed() {
				hasMovableLabel = true
				break
			}
		}
		if !hasMovableLabel {
			continue
		}
		xsort.Func(edges, func(a, b *layoutgraph.Edge) int {
			if c := cmp.Compare(a.Points[0].X, b.Points[0].X); c != 0 {
				return c
			}
			return cmp.Compare(a.IDValue(), b.IDValue())
		})
		b := parallelVerticalBundle{upper: k.upper, lower: k.lower, edges: edges}
		refreshBundleBounds(&b)
		if bundleHasLabelOverlap(g, b) {
			out = append(out, b)
		}
	}
	if len(out) > 1 {
		sort.Slice(out, func(i, j int) bool {
			a, b := out[i].upper.TopLeft, out[j].upper.TopLeft
			if c := cmp.Compare(a.Y, b.Y); c != 0 {
				return c < 0
			}
			return cmp.Less(a.X, b.X)
		})
	}
	return out
}

// labelSpillsOutOfFrame reports whether the label of e sticks out of the sides
// of the innermost container that holds both of its ends, and so out of every
// container around that one. Frames are fitted to their shapes, so a label
// beside a single connection can need room no placement reserved.
func labelSpillsOutOfFrame(e *layoutgraph.Edge) bool {
	box, ok := edgePaintedLabelBox(e)
	frame := e.From.NearestSharedAncestor(e.To)
	if !ok || frame == nil || frame.TopLeft == nil {
		return false
	}
	return box.TopLeft.X < frame.TopLeft.X || box.TopLeft.X+box.Width > frame.TopLeft.X+frame.Width
}

func refreshBundleBounds(b *parallelVerticalBundle) {
	yTopMax := math.Inf(-1)
	yBotMin := math.Inf(1)
	for _, e := range b.edges {
		p0, p1 := e.Points[0], e.Points[len(e.Points)-1]
		topY := min(p0.Y, p1.Y)
		botY := max(p0.Y, p1.Y)
		yTopMax = max(yTopMax, topY)
		yBotMin = min(yBotMin, botY)
	}
	b.yTopMax = yTopMax
	b.yBotMin = yBotMin
}

func edgePaintedLabelBox(e *layoutgraph.Edge) (geo.Box, bool) {
	if e == nil || e.Label == nil || e.Label.Position == label.Unset || len(e.Points) < 2 {
		return geo.Box{}, false
	}
	tl := e.LabelTopLeft(e.Label.Position, e.Label.Width, e.Label.Height)
	if tl == nil {
		return geo.Box{}, false
	}
	return geo.Box{TopLeft: tl, Width: e.Label.Width, Height: e.Label.Height}, true
}

func bundleHasLabelOverlap(g *layoutgraph.Graph, b parallelVerticalBundle) bool {
	boxes := make([]geo.Box, len(b.edges))
	hasBox := make([]bool, len(b.edges))
	for i, e := range b.edges {
		boxes[i], hasBox[i] = edgePaintedLabelBox(e)
	}
	for i, e := range b.edges {
		if !hasBox[i] {
			continue
		}
		bi := boxes[i]
		// Check against other labels in the bundle
		for j := i + 1; j < len(b.edges); j++ {
			if hasBox[j] && bi.Overlaps(boxes[j]) {
				return true
			}
		}
		// Check against all other visible edges in the graph
		for _, other := range g.Edges {
			if other == nil || other == e || other.IsInvisible || other.IsCurve || len(other.Points) < 2 {
				continue
			}
			for s := 1; s < len(other.Points); s++ {
				if segmentIntersectsBox(bi, other.Points[s-1], other.Points[s]) {
					return true
				}
			}
		}
		// Check against non-ancestor nodes and container borders
		for _, n := range g.Nodes {
			if n == nil || n.IsInvisible || n.TopLeft == nil {
				continue
			}
			if !bi.Overlaps(n.Box) {
				continue
			}
			if isAncestorOf(n, b.upper) && isAncestorOf(n, b.lower) {
				// Inside ancestor container: flag if label spills across border
				if bi.TopLeft.X < n.TopLeft.X || bi.TopLeft.X+bi.Width > n.TopLeft.X+n.Width ||
					bi.TopLeft.Y < n.TopLeft.Y || bi.TopLeft.Y+bi.Height > n.TopLeft.Y+n.Height {
					return true
				}
				continue
			}
			return true
		}
	}
	return false
}

func segmentIntersectsBox(b geo.Box, p0, p1 *geo.Point) bool {
	if b.Width <= 0 || b.Height <= 0 {
		return false
	}
	minX, maxX := min(p0.X, p1.X), max(p0.X, p1.X)
	minY, maxY := min(p0.Y, p1.Y), max(p0.Y, p1.Y)
	bx0, bx1 := b.TopLeft.X, b.TopLeft.X+b.Width
	by0, by1 := b.TopLeft.Y, b.TopLeft.Y+b.Height
	return maxX > bx0 && minX < bx1 && maxY > by0 && minY < by1
}

func isAncestorOf(anc, n *layoutgraph.Node) bool {
	for cur := n.Container; cur != nil; cur = cur.Container {
		if cur == anc {
			return true
		}
	}
	return false
}

// sharedVerticalPortSpan computes the horizontal interval [lo, hi] where
// straight vertical ports can cleanly attach to both U's bottom and D's top.
func sharedVerticalPortSpan(b parallelVerticalBundle) (float64, float64) {
	origMinX, origMaxX := b.edges[0].Points[0].X, b.edges[len(b.edges)-1].Points[0].X
	nodeSpan := func(n *layoutgraph.Node) (float64, float64) {
		switch {
		case n.Shape.IsRectangular():
			m := min(12.0, n.Width*0.12)
			return n.TopLeft.X + m, n.TopLeft.X + n.Width - m
		case n.ShapeType() == shape.CYLINDER_TYPE:
			m := max(12.0, n.Width*0.08)
			return n.TopLeft.X + m, n.TopLeft.X + n.Width - m
		default:
			m := max(12.0, n.Width*0.15)
			lo := max(n.TopLeft.X+m, origMinX-4)
			hi := min(n.TopLeft.X+n.Width-m, origMaxX+4)
			return lo, hi
		}
	}
	uLo, uHi := nodeSpan(b.upper)
	dLo, dHi := nodeSpan(b.lower)
	lo, hi := max(uLo, dLo), min(uHi, dHi)

	// Avoid colliding with any non-bundle edge ports attached to U's bottom or D's top.
	inBundle := make(map[*layoutgraph.Edge]bool, len(b.edges))
	for _, e := range b.edges {
		inBundle[e] = true
	}
	midX := (origMinX + origMaxX) / 2
	trimForNode := func(n *layoutgraph.Node, wantBottom bool) {
		for _, e := range n.Edges {
			if e == nil || inBundle[e] || e.IsInvisible || len(e.Points) < 2 {
				continue
			}
			var p, next *geo.Point
			if e.From == n {
				p, next = e.Points[0], e.Points[1]
			} else if e.To == n {
				p, next = e.Points[len(e.Points)-1], e.Points[len(e.Points)-2]
			} else {
				continue
			}
			side, coord := classifyEndpointFace(n, p, next)
			if (wantBottom && side != 1) || (!wantBottom && side != 0) {
				continue
			}
			if coord < midX {
				lo = max(lo, coord+20)
			} else if coord > midX {
				hi = min(hi, coord-20)
			}
		}
	}
	trimForNode(b.upper, true)
	trimForNode(b.lower, false)
	return lo, hi
}

// bundleHorizontalObstacles finds the nearest left/right obstacle bounds in the
// vertical band [yTopMax, yBotMin] (excluding U, D, and shared ancestors).
func bundleHorizontalObstacles(g *layoutgraph.Graph, b parallelVerticalBundle) (limitLo, limitHi float64) {
	limitLo = math.Inf(-1)
	limitHi = math.Inf(1)
	inBundle := make(map[*layoutgraph.Edge]bool, len(b.edges))
	for _, e := range b.edges {
		inBundle[e] = true
	}
	centerX := (b.edges[0].Points[0].X + b.edges[len(b.edges)-1].Points[0].X) / 2
	bandTop := b.yTopMax - 8
	bandBot := b.yBotMin + 8

	var topAnc *layoutgraph.Node
	for anc := b.upper.Container; anc != nil; anc = anc.Container {
		if !isAncestorOf(anc, b.lower) {
			break
		}
		topAnc = anc
	}
	canWidenTop := isSelfContainedTopContainer(g, topAnc)

	for _, n := range g.Nodes {
		if n == nil || n.IsInvisible || n.TopLeft == nil || n == b.upper || n == b.lower {
			continue
		}
		if isAncestorOf(n, b.upper) && isAncestorOf(n, b.lower) {
			continue
		}
		if canWidenTop && n != topAnc && !isAncestorOf(topAnc, n) {
			continue
		}
		if n.TopLeft.Y+n.Height <= bandTop || n.TopLeft.Y >= bandBot {
			continue
		}
		if n.TopLeft.X+n.Width <= centerX {
			limitLo = max(limitLo, n.TopLeft.X+n.Width+14)
		} else if n.TopLeft.X >= centerX {
			limitHi = min(limitHi, n.TopLeft.X-14)
		}
	}
	for _, e := range g.Edges {
		if e == nil || inBundle[e] || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		if canWidenTop && (e.From == nil || (e.From != topAnc && !isAncestorOf(topAnc, e.From))) {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			p0, p1 := e.Points[i-1], e.Points[i]
			minY, maxY := min(p0.Y, p1.Y), max(p0.Y, p1.Y)
			if maxY <= bandTop || minY >= bandBot {
				continue
			}
			minX, maxX := min(p0.X, p1.X), max(p0.X, p1.X)
			if maxX <= centerX {
				limitLo = max(limitLo, maxX+14)
			} else if minX >= centerX {
				limitHi = min(limitHi, minX-14)
			}
		}
	}
	// If inside an enclosing container, also respect siblings outside the container
	// unless the top-level enclosing container is self-contained and can widen by
	// shifting disconnected exterior siblings cleanly rightward. AspectRatio1
	// containers cannot be widened horizontally without distorting their shape.
	for anc := b.upper.Container; anc != nil; anc = anc.Container {
		if !isAncestorOf(anc, b.lower) {
			break
		}
		if anc.Shape.AspectRatio1() && anc.TopLeft != nil {
			limitLo = max(limitLo, anc.TopLeft.X+24)
			limitHi = min(limitHi, anc.TopLeft.X+anc.Width-24)
			continue
		}
		if canWidenTop && anc == topAnc {
			continue
		}
		for _, n := range g.Nodes {
			if n == nil || n.IsInvisible || n.TopLeft == nil || n == anc || isAncestorOf(anc, n) || isAncestorOf(n, anc) {
				continue
			}
			if canWidenTop && n != topAnc && !isAncestorOf(topAnc, n) {
				continue
			}
			if n.TopLeft.Y+n.Height <= anc.TopLeft.Y-8 || n.TopLeft.Y >= anc.TopLeft.Y+anc.Height+8 {
				continue
			}
			if n.TopLeft.X+n.Width <= anc.TopLeft.X+1 {
				limitLo = max(limitLo, n.TopLeft.X+n.Width+36)
			} else if n.TopLeft.X >= anc.TopLeft.X+anc.Width-1 {
				limitHi = min(limitHi, n.TopLeft.X-36)
			}
		}
	}
	return limitLo, limitHi
}

type laneLabelMode int

const (
	laneLabelNone laneLabelMode = iota
	laneLabelCentered
	laneLabelOutsideLeft
	laneLabelOutsideRight
)

type parallelLanePlan struct {
	shaftX     []float64
	portX      []float64
	modes      []laneLabelMode
	rows       []int // 0 = middle or high, 1 = low
	staggered  bool
	leftDepth  int
	rightDepth int
	maxDepth   int
}

func refineVerticalParallelBundle(g *layoutgraph.Graph, b parallelVerticalBundle) bool {
	k := len(b.edges)
	faceLo, faceHi := sharedVerticalPortSpan(b)
	if faceHi-faceLo < 16 {
		return false
	}
	limitLo, limitHi := bundleHorizontalObstacles(g, b)

	widths := make([]float64, k)
	heights := make([]float64, k)
	hMax := 0.0
	for i, e := range b.edges {
		if e.Label != nil && !e.Label.PositionFixed() {
			widths[i] = e.Label.Width + 6 // include SVG text mask clearance
			heights[i] = e.Label.Height + 2
			hMax = max(hMax, heights[i])
		}
	}
	if hMax == 0 {
		return false
	}

	// Tier 1: try all-straight same-Y (outer labels outside if clear, interior centered).
	plan, ok := solveAllStraightSameY(b, faceLo, faceHi, limitLo, limitHi, widths)
	if !ok && k >= 2 {
		// Tier 2: minimum-bend staggered-Y centered lanes (interior straight, outer bracketed).
		// Only applies to bundles of 2+ parallel edges; a single edge cannot stagger.
		plan, ok = solveStaggeredCentered(b, faceLo, faceHi, limitLo, limitHi, widths)
	}
	if !ok {
		return false
	}

	// Compute vertical room required for labels and any nested brackets.
	const (
		stubLen    = 20.0
		trackPitch = 16.0
		cornerR    = 10.0
		rowGap     = 14.0
		cornerPad  = 6.0
	)
	gapAvail := b.yBotMin - b.yTopMax
	gapNeed := hMax + 32.0
	if plan.staggered {
		if plan.maxDepth == 0 {
			gapNeed = 2*hMax + rowGap + 36.0
		} else {
			inset := stubLen + float64(plan.maxDepth-1)*trackPitch + cornerR
			gapNeed = 2*(inset+cornerPad) + 2*hMax + rowGap
		}
	} else if plan.maxDepth > 0 {
		inset := stubLen + float64(plan.maxDepth-1)*trackPitch + cornerR
		gapNeed = 2*(inset+cornerPad) + hMax
	}

	if gapAvail < gapNeed-0.5 {
		deltaY := math.Ceil(gapNeed - gapAvail)
		if canExpandVerticalGap(g, b, deltaY) {
			expandVerticalGap(g, b, deltaY)
			refreshBundleBounds(&b)
		} else if plan.maxDepth > 0 && gapAvail < 2*(stubLen+float64(plan.maxDepth-1)*trackPitch)+hMax+8 {
			// Not enough vertical room for nested brackets and cannot shift ranks safely.
			return false
		}
	}

	// Build exact orthogonal routes (tracing ports cleanly onto curved shapes).
	leftIdx := 0
	rightCount := plan.rightDepth
	rightSeen := 0
	// Track each edge's vertical shaft Y range for exact label placement.
	shaftTopY := make([]float64, k)
	shaftBotY := make([]float64, k)

	for i, e := range b.edges {
		px := math.Round(plan.portX[i])
		sx := math.Round(plan.shaftX[i])
		topPt := traceVerticalPort(b.upper, px, true)
		botPt := traceVerticalPort(b.lower, px, false)
		downward := e.From == b.upper

		var pts []*geo.Point
		if math.Abs(sx-px) <= 0.5 {
			pts = []*geo.Point{topPt, botPt}
			shaftTopY[i] = topPt.Y
			shaftBotY[i] = botPt.Y
		} else {
			var depth int
			if sx < px {
				depth = leftIdx
				leftIdx++
			} else {
				// Outermost right bracket (i == k-1) has depth 0; inner brackets increase inward.
				depth = rightCount - 1 - rightSeen
				rightSeen++
			}
			yTurnTop := math.Round(b.yTopMax + stubLen + float64(depth)*trackPitch)
			yTurnBot := math.Round(b.yBotMin - stubLen - float64(depth)*trackPitch)
			if yTurnBot <= yTurnTop+hMax {
				return false
			}
			pts = []*geo.Point{
				topPt,
				geo.NewPoint(px, yTurnTop),
				geo.NewPoint(sx, yTurnTop),
				geo.NewPoint(sx, yTurnBot),
				geo.NewPoint(px, yTurnBot),
				botPt,
			}
			shaftTopY[i] = yTurnTop
			shaftBotY[i] = yTurnBot
		}
		if !downward {
			for l, r := 0, len(pts)-1; l < r; l, r = l+1, r-1 {
				pts[l], pts[r] = pts[r], pts[l]
			}
		}
		e.Points = pts
	}

	// Place labels symmetrically at their planned Y coordinates.
	yMid := (b.yTopMax + b.yBotMin) / 2
	halfRowSep := (hMax + rowGap) / 2
	bundleMinX, bundleMaxX := math.Inf(1), math.Inf(-1)
	for i, e := range b.edges {
		for _, pt := range e.Points {
			bundleMinX = min(bundleMinX, pt.X)
			bundleMaxX = max(bundleMaxX, pt.X)
		}
		if plan.modes[i] == laneLabelNone || e.Label == nil {
			continue
		}
		targetY := yMid
		if plan.staggered {
			if plan.rows[i] == 0 {
				targetY = yMid - halfRowSep
			} else {
				targetY = yMid + halfRowSep
			}
			// Clamp safely inside the vertical shaft clear of rounded corners.
			minSafeY := shaftTopY[i] + cornerR + heights[i]/2 + 2
			maxSafeY := shaftBotY[i] - cornerR - heights[i]/2 - 2
			if minSafeY <= maxSafeY {
				targetY = min(max(targetY, minSafeY), maxSafeY)
			}
		}
		pct := routePercentageAtShaftY(e, targetY)
		e.LabelPercentage = pct
		switch plan.modes[i] {
		case laneLabelCentered:
			e.Label.Position = label.UnlockedMiddle
		case laneLabelOutsideLeft:
			e.Label.Position = chooseHorizontalSidePosition(e, true)
		case laneLabelOutsideRight:
			e.Label.Position = chooseHorizontalSidePosition(e, false)
		}
		if box, ok := edgePaintedLabelBox(e); ok {
			bundleMinX = min(bundleMinX, box.TopLeft.X)
			bundleMaxX = max(bundleMaxX, box.TopLeft.X+box.Width)
		}
	}

	// Refit any enclosing ancestor containers if routes or labels now need more horizontal room.
	if !refitEnclosingContainersHorizontally(g, b.upper, b.lower, bundleMinX, bundleMaxX) {
		return false
	}
	return true
}

func solveAllStraightSameY(b parallelVerticalBundle, faceLo, faceHi, limitLo, limitHi float64, widths []float64) (parallelLanePlan, bool) {
	k := len(b.edges)
	modes := make([]laneLabelMode, k)
	for i := range k {
		// A lone connection's label goes on its right, so a frame widened to
		// hold it keeps its left edge and the column it shares with shapes
		// above or below it.
		if widths[i] == 0 {
			modes[i] = laneLabelNone
		} else if i == k-1 {
			modes[i] = laneLabelOutsideRight
		} else if i == 0 {
			modes[i] = laneLabelOutsideLeft
		} else {
			modes[i] = laneLabelCentered
		}
	}
	const (
		minPitch = 20.0
		pad      = 10.0
		outPad   = 12.0
	)
	rightReach := func(i int) float64 {
		if modes[i] == laneLabelCentered {
			return widths[i]/2 + pad
		}
		return 0
	}
	leftReach := func(i int) float64 {
		if modes[i] == laneLabelCentered {
			return widths[i]/2 + pad
		}
		return 0
	}
	pos := make([]float64, k)
	for i := 1; i < k; i++ {
		gap := max(minPitch, rightReach(i-1)+leftReach(i))
		pos[i] = pos[i-1] + gap
	}
	totalSpan := pos[k-1]
	if totalSpan > faceHi-faceLo+0.5 {
		return parallelLanePlan{}, false
	}
	center := (faceLo + faceHi) / 2
	start := center - totalSpan/2
	if start < faceLo {
		start = faceLo
	}
	if start+totalSpan > faceHi {
		start = faceHi - totalSpan
	}
	shaftX := make([]float64, k)
	for i := range k {
		shaftX[i] = start + pos[i]
	}
	// Verify outer outside-labels clear external obstacles (if inside a container,
	// we only require container-external sibling bounds to be clear).
	if modes[k-1] == laneLabelOutsideRight && shaftX[k-1]+widths[k-1]+outPad > limitHi {
		if k > 1 {
			return parallelLanePlan{}, false
		}
		// A lone label with no room on the right keeps its line straight on
		// the left instead of bending it into a bracket.
		modes[0] = laneLabelOutsideLeft
	}
	if modes[0] == laneLabelOutsideLeft && shaftX[0]-widths[0]-outPad < limitLo {
		return parallelLanePlan{}, false
	}
	portX := append([]float64(nil), shaftX...)
	return parallelLanePlan{
		shaftX: shaftX,
		portX:  portX,
		modes:  modes,
		rows:   make([]int, k),
	}, true
}

func solveStaggeredCentered(b parallelVerticalBundle, faceLo, faceHi, limitLo, limitHi float64, widths []float64) (parallelLanePlan, bool) {
	k := len(b.edges)
	modes := make([]laneLabelMode, k)
	rows := make([]int, k)
	for i := range k {
		if widths[i] > 0 {
			modes[i] = laneLabelCentered
		}
		rows[i] = i % 2
	}
	const (
		minPitch = 20.0
		shaftPad = 12.0
		labelGap = 16.0
		minArm   = 22.0
	)
	halfW := func(i int) float64 { return widths[i] / 2 }

	// Longest-path DP for exact minimum horizontal span under staggered 2-row constraints.
	pos := make([]float64, k)
	for j := 1; j < k; j++ {
		// Adjacent wire clearance: label i must clear wire j and label j must clear wire i.
		best := pos[j-1] + max(minPitch, max(halfW(j-1)+shaftPad, halfW(j)+shaftPad))
		// Same-row label clearance: labels on the same row (j-2, j-4, ...) cannot overlap.
		for i := j - 2; i >= 0; i -= 2 {
			if widths[i] > 0 && widths[j] > 0 {
				best = max(best, pos[i]+halfW(i)+halfW(j)+labelGap)
			}
		}
		pos[j] = best
	}

	totalSpan := pos[k-1]
	center := (faceLo + faceHi) / 2
	start := center - totalSpan/2

	// Shift gently away from any nearby sibling obstacle if the opposite side is open.
	minAllowedStart := limitLo + halfW(0) + 10
	maxAllowedStart := limitHi - totalSpan - halfW(k-1) - 10
	if minAllowedStart > maxAllowedStart {
		return parallelLanePlan{}, false
	}
	if start < minAllowedStart {
		start = minAllowedStart
	}
	if start > maxAllowedStart {
		start = maxAllowedStart
	}

	shaftX := make([]float64, k)
	for i := range k {
		shaftX[i] = start + pos[i]
	}

	// Project target shafts onto valid straight port interval [faceLo, faceHi]
	// while preserving strict port ordering and minimum port spacing (18px >=
	// fanMarkerPitch=14px avoids forcing unnecessary extra bracket levels).
	portPitch := min(18.0, (faceHi-faceLo)/float64(max(1, k-1)))
	portX := make([]float64, k)
	portX[0] = max(faceLo, shaftX[0])
	for i := 1; i < k; i++ {
		portX[i] = max(shaftX[i], portX[i-1]+portPitch)
	}
	portX[k-1] = min(faceHi, portX[k-1])
	for i := k - 2; i >= 0; i-- {
		portX[i] = min(portX[i], portX[i+1]-portPitch)
	}

	// Round port and shaft X coordinates before minArm expansion and depth
	// counting so straight vs bracketed classification matches route emission
	// (preventing .5 rounding-boundary mismatches that create 1px micro-jogs
	// and negative bracket depth underflow).
	for i := range k {
		px := math.Round(portX[i])
		if math.Abs(shaftX[i]-portX[i]) <= 0.5 {
			portX[i] = px
			shaftX[i] = px
		} else {
			portX[i] = px
			shaftX[i] = math.Round(shaftX[i])
		}
	}

	// Avoid tiny jogs (< minArm) on bracketed lanes so every orthogonal bracket
	// has crisp room for both 10px rounded corners.
	for i := 0; i < k; i++ {
		if shaftX[i] < portX[i]-0.5 && portX[i]-shaftX[i] < minArm {
			shift := math.Ceil(minArm - (portX[i] - shaftX[i]))
			for j := 0; j <= i; j++ {
				shaftX[j] -= shift
			}
		}
	}
	for i := k - 1; i >= 0; i-- {
		if shaftX[i] > portX[i]+0.5 && shaftX[i]-portX[i] < minArm {
			shift := math.Ceil(minArm - (shaftX[i] - portX[i]))
			for j := i; j < k; j++ {
				shaftX[j] += shift
			}
		}
	}

	// Re-verify obstacle bounds after minArm adjustment.
	if shaftX[0]-halfW(0)-10 < limitLo || shaftX[k-1]+halfW(k-1)+10 > limitHi {
		return parallelLanePlan{}, false
	}

	leftDepth, rightDepth := 0, 0
	for i := range k {
		if shaftX[i] < portX[i]-0.5 {
			leftDepth++
		} else if shaftX[i] > portX[i]+0.5 {
			rightDepth++
		}
	}
	return parallelLanePlan{
		shaftX:     shaftX,
		portX:      portX,
		modes:      modes,
		rows:       rows,
		staggered:  true,
		leftDepth:  leftDepth,
		rightDepth: rightDepth,
		maxDepth:   max(leftDepth, rightDepth),
	}, true
}

func traceVerticalPort(n *layoutgraph.Node, x float64, bottomFace bool) *geo.Point {
	edgeY := n.TopLeft.Y
	otherY := n.TopLeft.Y - 100
	if bottomFace {
		edgeY = n.TopLeft.Y + n.Height
		otherY = edgeY + 100
	}
	rectPt := geo.NewPoint(x, edgeY)
	if n.Shape.IsRectangular() {
		return rectPt
	}
	if traced := shape.TraceToShapeBorder(n.Shape, rectPt, geo.NewPoint(x, otherY)); traced != nil {
		return geo.NewPoint(math.Round(traced.X), math.Round(traced.Y))
	}
	return rectPt
}

func routePercentageAtShaftY(e *layoutgraph.Edge, targetY float64) float64 {
	total := geo.Route(e.Points).Length()
	if total <= 0 {
		return 0.5
	}
	// Find the longest vertical segment (the main vertical shaft).
	bestIdx := 0
	bestLen := -1.0
	for i := 1; i < len(e.Points); i++ {
		p0, p1 := e.Points[i-1], e.Points[i]
		if math.Abs(p0.X-p1.X) <= 0.5 {
			l := math.Abs(p1.Y - p0.Y)
			if l > bestLen {
				bestLen = l
				bestIdx = i - 1
			}
		}
	}
	distBefore := 0.0
	for i := 0; i < bestIdx; i++ {
		distBefore += math.Hypot(e.Points[i+1].X-e.Points[i].X, e.Points[i+1].Y-e.Points[i].Y)
	}
	p0, p1 := e.Points[bestIdx], e.Points[bestIdx+1]
	clampedY := min(max(targetY, min(p0.Y, p1.Y)), max(p0.Y, p1.Y))
	along := math.Abs(clampedY - p0.Y)
	pct := (distBefore + along) / total
	return min(max(pct, 0.05), 0.95)
}

func chooseHorizontalSidePosition(e *layoutgraph.Edge, wantLeft bool) label.Position {
	topPt := e.LabelTopLeft(label.UnlockedTop, e.Label.Width, e.Label.Height)
	botPt := e.LabelTopLeft(label.UnlockedBottom, e.Label.Width, e.Label.Height)
	if topPt == nil || botPt == nil {
		return label.UnlockedMiddle
	}
	if wantLeft {
		if topPt.X <= botPt.X {
			return label.UnlockedTop
		}
		return label.UnlockedBottom
	}
	if topPt.X >= botPt.X {
		return label.UnlockedTop
	}
	return label.UnlockedBottom
}

func canExpandVerticalGap(g *layoutgraph.Graph, b parallelVerticalBundle, deltaY float64) bool {
	if deltaY <= 0 || hasFixedTopLeftNode(g) {
		return false
	}
	yCut := (b.yTopMax + b.yBotMin) / 2
	for _, n := range g.Nodes {
		if n == nil || n.IsInvisible || n.TopLeft == nil {
			continue
		}
		if isAncestorOf(n, b.upper) && isAncestorOf(n, b.lower) {
			if n.Shape.AspectRatio1() {
				return false
			}
			continue
		}
		// Reject if any non-ancestor node straddles or ends on the cut line
		// vertically: expandVerticalGap leaves nodes with TopLeft.Y < yCut
		// stationary while shifting route points with pt.Y >= yCut, which would
		// detach bottom-face ports of a node whose bottom lies on yCut.
		if n.TopLeft.Y < yCut && n.TopLeft.Y+n.Height >= yCut {
			return false
		}
	}
	// Reject if any non-bundle edge has a horizontal segment straddling the cut or diagonal segments.
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			p0, p1 := e.Points[i-1], e.Points[i]
			if math.Abs(p0.X-p1.X) > 0.5 && math.Abs(p0.Y-p1.Y) > 0.5 {
				return false
			}
		}
	}
	return true
}

func expandVerticalGap(g *layoutgraph.Graph, b parallelVerticalBundle, deltaY float64) {
	yCut := (b.yTopMax + b.yBotMin) / 2
	for _, n := range g.Nodes {
		if n == nil || n.IsInvisible || n.TopLeft == nil {
			continue
		}
		if isAncestorOf(n, b.upper) && isAncestorOf(n, b.lower) {
			n.Height += deltaY
			continue
		}
		if n.TopLeft.Y >= yCut {
			n.TopLeft.Y += deltaY
		}
	}
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for _, pt := range e.Points {
			if pt.Y >= yCut {
				pt.Y += deltaY
			}
		}
	}
}

func isSelfContainedTopContainer(g *layoutgraph.Graph, anc *layoutgraph.Node) bool {
	if anc == nil || anc.Container != nil || anc.TopLeft == nil || anc.Shape.AspectRatio1() || hasFixedTopLeftNode(g) {
		return false
	}
	for _, e := range g.Edges {
		if e == nil || e.From == nil || e.To == nil {
			continue
		}
		if e.From == anc || e.To == anc {
			return false
		}
		if isAncestorOf(anc, e.From) != isAncestorOf(anc, e.To) {
			return false
		}
	}
	return true
}

type wallPortMove struct {
	pt   *geo.Point
	newX float64
}

func refitEnclosingContainersHorizontally(g *layoutgraph.Graph, upper, lower *layoutgraph.Node, minX, maxX float64) bool {
	const pad = 24.0
	type pendingRefit struct {
		anc                 *layoutgraph.Node
		origLeft, origRight float64
		wantLeft, wantRight float64
		selfContained       bool
		portMoves           []wallPortMove
	}
	var steps []pendingRefit
	curMinX, curMaxX := minX, maxX
	for anc := upper.Container; anc != nil; anc = anc.Container {
		if !isAncestorOf(anc, lower) || anc.TopLeft == nil {
			break
		}
		if anc.Shape.AspectRatio1() {
			curMinX = min(curMinX, anc.TopLeft.X)
			curMaxX = max(curMaxX, anc.TopLeft.X+anc.Width)
			continue
		}
		origLeft := anc.TopLeft.X
		origRight := anc.TopLeft.X + anc.Width
		wantLeft := min(origLeft, math.Floor(curMinX-pad))
		wantRight := max(origRight, math.Ceil(curMaxX+pad))
		selfContained := isSelfContainedTopContainer(g, anc)
		var moves []wallPortMove
		if !selfContained && (wantLeft < origLeft || wantRight > origRight) {
			var ok bool
			moves, ok = planDirectContainerWallPortMoves(g, anc, origLeft, origRight, wantLeft, wantRight)
			if !ok {
				return false
			}
		}
		steps = append(steps, pendingRefit{
			anc: anc, origLeft: origLeft, origRight: origRight,
			wantLeft: wantLeft, wantRight: wantRight,
			selfContained: selfContained, portMoves: moves,
		})
		curMinX = min(curMinX, wantLeft)
		curMaxX = max(curMaxX, wantRight)
	}
	for _, st := range steps {
		anc, origLeft, origRight, wantLeft, wantRight := st.anc, st.origLeft, st.origRight, st.wantLeft, st.wantRight
		if st.selfContained && (wantLeft < origLeft || wantRight > origRight) {
			// If widening leftward would encroach on a sibling or wire to the left,
			// shift anc's interior rightward so anc stays clear of left obstacles
			// and only expands rightward.
			if wantLeft < origLeft {
				minAllowedLeft := math.Inf(-1)
				yLo, yHi := anc.TopLeft.Y-8, anc.TopLeft.Y+anc.Height+8
				considerLeft := func(y0, x1, y1 float64) {
					if y1 <= yLo || y0 >= yHi {
						return
					}
					if x1 <= origLeft+1 {
						minAllowedLeft = max(minAllowedLeft, x1+float64(layoutgraph.NodeGap))
					}
				}
				for _, n := range g.Nodes {
					if n == nil || n.IsInvisible || n.TopLeft == nil || n == anc || isAncestorOf(anc, n) {
						continue
					}
					considerLeft(n.TopLeft.Y, n.TopLeft.X+n.Width, n.TopLeft.Y+n.Height)
					if n.Label != nil && n.Label.Position != label.Unset && n.Label.Width > 0 && n.Label.Height > 0 {
						if tl := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height); tl != nil {
							considerLeft(tl.Y, tl.X+n.Label.Width, tl.Y+n.Label.Height)
						}
					}
				}
				for _, e := range g.Edges {
					if e == nil || e.IsInvisible || e.From == nil || e.From == anc || isAncestorOf(anc, e.From) {
						continue
					}
					for i := 1; i < len(e.Points); i++ {
						p0, p1 := e.Points[i-1], e.Points[i]
						if p0 != nil && p1 != nil {
							considerLeft(min(p0.Y, p1.Y), max(p0.X, p1.X), max(p0.Y, p1.Y))
						}
					}
					if box, ok := edgePaintedLabelBox(e); ok {
						considerLeft(box.TopLeft.Y, box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height)
					}
				}
				if wantLeft < minAllowedLeft {
					shift := math.Ceil(minAllowedLeft - wantLeft)
					shiftContainerInteriorRight(g, anc, shift)
					wantLeft += shift
					wantRight += shift
				}
			}
			anc.TopLeft.X = wantLeft
			anc.Width = wantRight - wantLeft
			if wantRight > origRight {
				pushExteriorSiblingsRight(g, anc, origRight)
			}
		} else if wantLeft < origLeft || wantRight > origRight {
			for _, mv := range st.portMoves {
				mv.pt.X = mv.newX
			}
			anc.TopLeft.X = wantLeft
			anc.Width = wantRight - wantLeft
		}
	}
	return true
}

// planDirectContainerWallPortMoves validates that every direct edge attached to
// anc's left/right walls can slide cleanly along a horizontal exterior leg onto
// the widened border. If any attached port cannot be slid cleanly (e.g., curved
// or loop edge, non-rectangular container, inward port, or bend swallowed by
// the expansion), it returns ok=false without mutating any edge.
func planDirectContainerWallPortMoves(g *layoutgraph.Graph, anc *layoutgraph.Node, origLeft, origRight, wantLeft, wantRight float64) ([]wallPortMove, bool) {
	var moves []wallPortMove
	checkEnd := func(e *layoutgraph.Edge, pt, adj *geo.Point) bool {
		if pt == nil || adj == nil {
			return false
		}
		if wantLeft < origLeft && math.Abs(pt.X-origLeft) <= 1.0 {
			if !anc.Shape.IsRectangular() || e.IsCurve || e.IsLoop() ||
				math.Abs(adj.Y-pt.Y) > 0.5 || adj.X >= wantLeft-1.0 {
				return false
			}
			moves = append(moves, wallPortMove{pt: pt, newX: wantLeft})
		} else if wantRight > origRight && math.Abs(pt.X-origRight) <= 1.0 {
			if !anc.Shape.IsRectangular() || e.IsCurve || e.IsLoop() ||
				math.Abs(adj.Y-pt.Y) > 0.5 || adj.X <= wantRight+1.0 {
				return false
			}
			moves = append(moves, wallPortMove{pt: pt, newX: wantRight})
		}
		return true
	}
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		if e.From == anc {
			if !checkEnd(e, e.Points[0], e.Points[1]) {
				return nil, false
			}
		}
		if e.To == anc {
			if !checkEnd(e, e.Points[len(e.Points)-1], e.Points[len(e.Points)-2]) {
				return nil, false
			}
		}
	}
	return moves, true
}

func shiftContainerInteriorRight(g *layoutgraph.Graph, anc *layoutgraph.Node, dx float64) {
	if dx == 0 {
		return
	}
	for _, n := range g.Nodes {
		if n != nil && n.TopLeft != nil && isAncestorOf(anc, n) {
			n.TopLeft.X += dx
		}
	}
	for _, e := range g.Edges {
		if e == nil || e.From == nil || e.To == nil {
			continue
		}
		if (e.From == anc || isAncestorOf(anc, e.From)) && (e.To == anc || isAncestorOf(anc, e.To)) {
			for _, pt := range e.Points {
				if pt != nil {
					pt.X += dx
				}
			}
		}
	}
}

// pushExteriorSiblingsRight shifts disconnected top-level sibling components
// that stood to the right of widenedAnc rightward so they preserve NodeGap
// clearance without colliding with widenedAnc or one another.
func pushExteriorSiblingsRight(g *layoutgraph.Graph, widenedAnc *layoutgraph.Node, origAncRight float64) {
	topRoot := func(n *layoutgraph.Node) *layoutgraph.Node {
		for n != nil && n.Container != nil {
			n = n.Container
		}
		return n
	}
	roots := make([]*layoutgraph.Node, 0)
	rootIdx := make(map[*layoutgraph.Node]int)
	for _, n := range g.Nodes {
		if n != nil && n.Container == nil && n.TopLeft != nil {
			rootIdx[n] = len(roots)
			roots = append(roots, n)
		}
	}
	if len(roots) < 2 {
		return
	}
	parent := make([]int, len(roots))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	for _, e := range g.Edges {
		if e == nil || e.From == nil || e.To == nil {
			continue
		}
		r1, ok1 := rootIdx[topRoot(e.From)]
		r2, ok2 := rootIdx[topRoot(e.To)]
		if ok1 && ok2 {
			p1, p2 := find(r1), find(r2)
			if p1 != p2 {
				parent[p2] = p1
			}
		}
	}

	type compBox struct {
		nodes      []*layoutgraph.Node
		edges      []*layoutgraph.Edge
		boxes      [][4]float64
		minX, minY float64
		maxX, maxY float64
		dx         float64
		isWidened  bool
		pushed     bool
	}
	addRect := func(cb *compBox, x0, y0, x1, y1 float64) {
		cb.boxes = append(cb.boxes, [4]float64{x0, y0, x1, y1})
		cb.minX = min(cb.minX, x0)
		cb.minY = min(cb.minY, y0)
		cb.maxX = max(cb.maxX, x1)
		cb.maxY = max(cb.maxY, y1)
	}
	compMap := make(map[int]*compBox)
	var comps []*compBox
	widenedRoot, ok := rootIdx[widenedAnc]
	if !ok {
		return
	}
	widenedCompID := find(widenedRoot)
	for i := range roots {
		cid := find(i)
		if _, exists := compMap[cid]; !exists {
			cb := &compBox{
				minX: math.Inf(1), minY: math.Inf(1),
				maxX: math.Inf(-1), maxY: math.Inf(-1),
				isWidened: cid == widenedCompID,
				pushed:    cid == widenedCompID,
			}
			compMap[cid] = cb
			comps = append(comps, cb)
		}
	}
	for _, n := range g.Nodes {
		if n == nil || n.TopLeft == nil {
			continue
		}
		ri, ok := rootIdx[topRoot(n)]
		if !ok {
			continue
		}
		cb := compMap[find(ri)]
		cb.nodes = append(cb.nodes, n)
		if !n.IsInvisible {
			addRect(cb, n.TopLeft.X, n.TopLeft.Y, n.TopLeft.X+n.Width, n.TopLeft.Y+n.Height)
			if n.Label != nil && n.Label.Position != label.Unset && n.Label.Width > 0 && n.Label.Height > 0 {
				if tl := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height); tl != nil {
					addRect(cb, tl.X, tl.Y, tl.X+n.Label.Width, tl.Y+n.Label.Height)
				}
			}
		}
	}
	for _, e := range g.Edges {
		if e == nil || e.From == nil {
			continue
		}
		ri, ok := rootIdx[topRoot(e.From)]
		if !ok {
			continue
		}
		cb := compMap[find(ri)]
		cb.edges = append(cb.edges, e)
		if !e.IsInvisible {
			for i := 1; i < len(e.Points); i++ {
				p0, p1 := e.Points[i-1], e.Points[i]
				if p0 != nil && p1 != nil {
					addRect(cb, min(p0.X, p1.X), min(p0.Y, p1.Y), max(p0.X, p1.X), max(p0.Y, p1.Y))
				}
			}
			if box, ok := edgePaintedLabelBox(e); ok {
				addRect(cb, box.TopLeft.X, box.TopLeft.Y, box.TopLeft.X+box.Width, box.TopLeft.Y+box.Height)
			}
		}
	}

	gap := float64(layoutgraph.NodeGap)
	for range len(comps) {
		movedAny := false
		for _, a := range comps {
			if !a.pushed || math.IsInf(a.minX, 1) {
				continue
			}
			for _, b := range comps {
				if a == b || b.isWidened || math.IsInf(b.minX, 1) {
					continue
				}
				if b.maxY <= a.minY-8 || b.minY >= a.maxY+8 || b.minX >= a.maxX+gap {
					continue
				}
				needDx := 0.0
				for _, ra := range a.boxes {
					origRightA := ra[2] - a.dx
					if a.isWidened {
						origRightA = origAncRight
					}
					for _, rb := range b.boxes {
						if rb[3] <= ra[1]-8 || rb[1] >= ra[3]+8 {
							continue
						}
						if rb[0]-b.dx < origRightA-1 {
							continue
						}
						if rb[0] < ra[2]+gap {
							needDx = max(needDx, math.Ceil(ra[2]+gap-rb[0]))
						}
					}
				}
				if needDx > 0 {
					for _, n := range b.nodes {
						n.TopLeft.X += needDx
					}
					for _, e := range b.edges {
						for _, pt := range e.Points {
							if pt != nil {
								pt.X += needDx
							}
						}
					}
					for i := range b.boxes {
						b.boxes[i][0] += needDx
						b.boxes[i][2] += needDx
					}
					b.minX += needDx
					b.maxX += needDx
					b.dx += needDx
					b.pushed = true
					movedAny = true
				}
			}
		}
		if !movedAny {
			break
		}
	}
}
