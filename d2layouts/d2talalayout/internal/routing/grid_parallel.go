package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// Leave margin at the two corners for the marker and rounded border.
const parallelInset = 12
const maxParallelGridLinks = 6

// Use the same lane order on either side of the visibility-graph cutoff.
func gridLane(first, last float64, horizontal bool, i, count int, pitch float64) float64 {
	if count == 1 {
		return (first + last) / 2
	}
	span := last - first
	inset := span / (2 * float64(count))
	if !horizontal && count >= 3 {
		inset = min(max(parallelInset, pitch/2), inset)
	}
	return first + inset + float64(i)*(span-2*inset)/float64(count-1)
}

// Route requests and responses as a set. Independently balancing them
// can put both arrows on the same port or leave both captions trapped
// between the same pair of wires. Only move complete, automatic sets.
func separateGridLinks(g *layoutgraph.Graph, edges, fixed []*layoutgraph.Edge, labels []geo.Box, guard *routeWorkGuard) error {
	if len(g.Edges) < 2 || len(edges)+len(fixed) != len(g.Edges) || guard.used >= guard.limit/2 {
		return nil
	}
	p := panelPlan{guard: guard, remaining: min(guard.limit/16, maxRouteStageWorkUnits/16)}
	// The grid places loops first so it can measure their overhang.
	// In that second pass only slide tips of the selected links. Other
	// partial routing requests must keep all their original reservations.
	if len(fixed) > 0 && shortcutInputTooLarge(g) {
		return nil
	}
	for _, e := range fixed {
		if !e.IsLoop() || len(e.Points) < 2 || !p.check(len(e.Points)) {
			return p.err
		}
	}
	type pair struct{ a, b *layoutgraph.Node }
	sets := make(map[pair]layoutgraph.Edges)
	var order []pair
	hasBranches := false
	for _, e := range edges {
		if !p.check(1) {
			return p.err
		}
		a, b := e.From, e.To
		if (len(a.Edges) > 1 || len(b.Edges) > 1) && gridLaneEdge(e) {
			hasBranches = true
		}
		if a == b || !a.GridCell || !b.GridCell || a.Container != b.Container || len(a.Edges) < 2 || len(b.Edges) < 2 {
			continue
		}
		if g.NodeToTree[a] != nil || g.NodeToTree[b] != nil {
			continue
		}
		if b.ID < a.ID {
			a, b = b, a
		}
		k := pair{a, b}
		if len(sets[k]) == 1 {
			order = append(order, k)
		}
		sets[k] = append(sets[k], e)
	}
	// Pairwise exchanges are local to small, complete route sets.
	hasBranches = hasBranches && !shortcutInputTooLarge(g)
	if len(order) == 0 && !hasBranches {
		return nil
	}
	bounds := layoutgraph.NewRouteBounds()
	for _, n := range g.Nodes {
		if !p.check(1) {
			return p.err
		}
		if n.IsInvisible {
			continue
		}
		p.add(n.Box, n)
		if n.GridCell && !n.IsContainer() {
			bounds.IncludeBox(n.Box)
		}
		if n.IsContainer() || !interiorGridLabel(n) {
			if box, ok := nodeLabelObstacleBox(n); ok {
				p.add(box, nil)
			}
		}
	}
	if len(fixed) > 0 {
		if !hasBranches {
			return nil
		}
		if !p.check(len(labels)) {
			return p.err
		}
		for _, box := range labels {
			p.add(box, nil)
		}
		for _, e := range fixed {
			for i := 1; i < len(e.Points); i++ {
				p.add(gridStrip(e.Points[i-1], e.Points[i], fanMarkerPitch/2), nil)
			}
		}
		p.separateGridTips(g)
		return p.err
	}
	// The parallel pass appends temporary strips to keep its own sets
	// apart. For final spacing, check against the current routes.
	bodies, blocks := len(p.obstacles), len(p.blocks)
	for _, k := range order {
		if !p.check(len(sets[k])) {
			return p.err
		}
		if !p.turnGridLinks(k.a, k.b, sets[k], bounds) {
			p.separate(k.a, k.b, sets[k])
		}
	}
	if hasBranches {
		p.untangleGridTurns(g)
		p.obstacles, p.blocks = p.obstacles[:bodies], p.blocks[:blocks]
		p.separateGridTips(g)
	}
	return p.err
}

func parallelFace(n *layoutgraph.Node) bool {
	return n.Icon == nil && !n.Is3D && !n.IsMultiple &&
		(ordinaryRectangle(n) || n.ShapeType() == shape.CYLINDER_TYPE || n.ShapeType() == shape.QUEUE_TYPE)
}

func (p *panelPlan) separate(a, b *layoutgraph.Node, edges layoutgraph.Edges) {
	n := len(edges)
	if n < 2 || n > maxParallelGridLinks || !parallelFace(a) || !parallelFace(b) {
		return
	}
	dx, dy := panelSeparation(a, b)
	h := dx > 0
	if h == (dy > 0) {
		return
	}
	u, v := panelFaces(a, b, h, channelCoordinate(a.TopLeft, h) < channelCoordinate(b.TopLeft, h))
	lo, hi := corridorSideRange(a, !h)
	l, r := corridorSideRange(b, !h)
	lo, hi = max(lo, l), min(hi, r)
	pitch := fanMarkerPitch
	for _, e := range edges {
		if !straightGridLink(e) {
			return
		}
		_, _, minPitch := e.GridLinkSize()
		pitch = max(pitch, minPitch)
	}
	if hi-lo < pitch*float64(n) {
		return
	}

	// A turn entering from an adjacent row can use the end of the
	// face. Defer moving it until every straight run has been checked.
	turns, first, last := p.gridApproaches(edges[0], h, u, v, lo, hi)
	first, last = gridLinkRange(edges, h, lo, hi, first, last)
	span := last - first
	if span < pitch*float64(n) {
		return
	}
	var paths [maxParallelGridLinks][]*geo.Point
	for j, e := range edges {
		pos := gridLane(first, last, h, j, n, pitch)
		// Give the outside text room to face an incoming turn.
		if !h && n == 2 && e.Label != nil && pitch == fanMarkerPitch {
			pad := e.Label.Width/2 + label.PADDING
			if span >= 3*pad {
				if j == 0 && first > lo {
					pos = max(pos, first+pad)
				}
				if j == 1 && last < hi {
					pos = min(pos, last-pad)
				}
			}
		}
		start, end := panelXY(u, pos, h), panelXY(v, pos, h)
		if e.From == b {
			start, end = end, start
		}
		paths[j] = []*geo.Point{start, end}
		if !gridEndsFit(e, paths[j]) || !p.clearLanes(e, paths[j], pitch) {
			return
		}
	}
	for _, t := range turns {
		if channelCoordinate(t.port, !h) != t.at {
			*t.port = *atCorridorCoordinate(t.port, !h, t.at)
			if len(t.edge.Points) > 2 {
				*t.bend = *atCorridorCoordinate(t.bend, !h, t.at)
			}
		}
	}
	for j, e := range edges {
		e.Points = paths[j]
		p.add(gridStrip(paths[j][0], paths[j][1], pitch), nil)
	}
}

// Use spare space on busy faces to leave the turning connections
// clear of the outside captions. Preserve the pitch of the staggered
// interior labels, even when the two ends have different neighbors.
func gridLinkRange(edges layoutgraph.Edges, h bool, lo, hi, first, last float64) (float64, float64) {
	if len(edges) < 3 {
		return first, last
	}
	n := float64(len(edges))
	const extra = fanMarkerPitch/2 - label.PADDING
	if last-first >= fanMarkerPitch*n+2*extra && (last-first)/(2*n) < fanMarkerPitch-label.PADDING {
		if first > lo {
			first += extra
		}
		if last < hi {
			last -= extra
		}
	}
	link := edges[0]
	if h || len(link.From.Edges) <= len(edges) && len(link.To.Edges) <= len(edges) {
		return first, last
	}
	pitch := float64(fanMarkerPitch)
	for _, e := range edges {
		if e.Label != nil {
			pitch = max(pitch, e.Label.Width/2+label.PADDING)
		}
	}
	// gridLane already provides the corner inset at both ends.
	half := min(pitch, (last-first-pitch*(n-1))/2) - parallelInset
	if half <= 0 {
		return first, last
	}
	left := half
	if first > lo && last == hi {
		left = min(pitch-parallelInset, 2*half)
	}
	if first == lo && last < hi {
		left = max(0, 2*half-(pitch-parallelInset))
	}
	return first + left, last - (2*half - left)
}

type gridApproach struct {
	port, bend *geo.Point
	edge       *layoutgraph.Edge
	at         float64
	low, slide bool
}

// Find the interval available to straight paths after accounting for
// existing turns. Stick with the general routes on heavily shared faces.
func (p *panelPlan) gridApproaches(link *layoutgraph.Edge, h bool, u, v, lo, hi float64) ([]gridApproach, float64, float64) {
	var turns []gridApproach
	first, last := lo, hi
	for _, cell := range []*layoutgraph.Node{link.From, link.To} {
		if !p.check(len(cell.Edges)) {
			return nil, 0, 0
		}
		for _, e := range cell.Edges {
			if len(e.Points) < 2 || e.IsDuplicateOf(link) || e.IsInvisible {
				continue
			}
			i, d := 0, 1
			if e.To == cell {
				i, d = len(e.Points)-1, -1
			}
			port, bend := e.Points[i], e.Points[i+d]
			x, y := channelCoordinate(port, h), channelCoordinate(port, !h)
			if x == channelCoordinate(bend, h) || x < min(u, v)-fanMarkerPitch/2 || x > max(u, v)+fanMarkerPitch/2 || y < lo || y > hi {
				continue
			}
			if len(turns) == 4 {
				return nil, 0, 0
			}
			t := gridApproach{edge: e, port: port, bend: bend, at: y, low: y <= (lo+hi)/2}
			// Shorten an existing perpendicular run. A single direct
			// approach can also pivot around its fixed far end below.
			if len(e.Points) >= 4 && channelCoordinate(bend, !h) == y && canDetourGridEdge(e) && automaticGridLink(e) {
				next := e.Points[i+2*d]
				z := channelCoordinate(next, !h)
				if channelCoordinate(next, h) == channelCoordinate(bend, h) && (z <= lo || z >= hi) {
					t.low, t.slide = z <= lo, true
				}
			}
			turns = append(turns, t)
		}
	}
	if len(turns) == 1 && len(turns[0].edge.Points) == 2 {
		t := &turns[0]
		e := t.edge
		z := channelCoordinate(t.bend, !h)
		if (z <= lo || z >= hi) && canDetourGridEdge(e) && automaticGridLink(e) && ordinaryRectangle(e.From) && ordinaryRectangle(e.To) {
			at := min(t.at, lo+fanMarkerPitch)
			if z >= hi {
				at = max(t.at, hi-fanMarkerPitch)
			}
			a, b := atCorridorCoordinate(t.port, !h, at), t.bend
			if t.port != e.Points[0] {
				a, b = b, a
			}
			if at == t.at || p.clear(e, []*geo.Point{a, b}) &&
				!shallowGridArrow(e, e.SourceArrowhead, e.From, a, b) && !shallowGridArrow(e, e.TargetArrowhead, e.To, b, a) {
				t.at, t.low = at, z <= lo
			}
		}
	}

	// Preserve port order within each approach, starting at the outside.
	for i := range turns {
		for j := i + 1; j < len(turns); j++ {
			a, b := turns[i], turns[j]
			if a.low == b.low && (a.low && b.at < a.at || !a.low && b.at > a.at) {
				turns[i], turns[j] = b, a
			}
		}
		t := &turns[i]
		if t.slide {
			at := min(t.at, first+parallelInset)
			if !t.low {
				at = max(t.at, last-parallelInset)
			}
			if at != t.at {
				if !p.clear(t.edge, []*geo.Point{atCorridorCoordinate(t.port, !h, at), atCorridorCoordinate(t.bend, !h, at)}) {
					return nil, 0, 0
				}
				t.at = at
			}
		}
		if t.low {
			first = max(first, t.at+label.PADDING)
		} else {
			last = min(last, t.at-label.PADDING)
		}
	}

	return turns, first, last
}

// A diagonal pair can use one shared gutter. An aligned pair blocked
// by a sibling can use both sides of the skipped row or column. Keep
// the general routes unless every member can be placed together.
func (p *panelPlan) turnGridLinks(a, b *layoutgraph.Node, edges layoutgraph.Edges, bounds layoutgraph.RouteBounds) bool {
	n := len(edges)
	if n < 2 || n > 4 || !parallelFace(a) || !parallelFace(b) {
		return false
	}
	dx, dy := panelSeparation(a, b)
	if dx <= 0 && dy <= 0 {
		return false
	}
	var width, height float64
	for _, e := range edges {
		if !automaticGridLink(e) || !canDetourGridEdge(e) {
			return false
		}
		if e.Label != nil {
			width = max(width, e.Label.Width)
			height = max(height, e.Label.Height)
		}
	}
	if dx >= 0 && dy >= 0 {
		// Diagonal paths claim both facing sides. Preserve existing
		// attachments on either face when other links share the cell.
		if len(a.Edges) != n || len(b.Edges) != n {
			return false
		}
		return p.diagonalLinks(a, b, edges, true, height) || p.diagonalLinks(a, b, edges, false, width)
	}
	h := dx > 0
	if channelCoordinate(a.TopLeft, h) > channelCoordinate(b.TopLeft, h) {
		a, b = b, a
	}
	lo, hi := corridorSideRange(a, !h)
	if l, r := corridorSideRange(b, !h); l != lo || r != hi {
		return false
	}
	u, v := panelFaces(a, b, h, true)
	mid := (lo + hi) / 2
	// Leave straight pairs to the facing-port pass. Only wrap when
	// the original path turns and the center line is obstructed.
	if len(edges[0].Points) <= 2 || v-u < fanMarkerPitch ||
		p.clear(edges[0], []*geo.Point{panelXY(u, mid, h), panelXY(v, mid, h)}) {
		return false
	}
	extent, outer := height, bounds.Bottom
	if !h {
		extent, outer = width, bounds.Right
	}
	start, end := channelCoordinate(a.Center(), h), channelCoordinate(b.Center(), h)
	var paths [4][]*geo.Point
	for i, e := range edges {
		dir, edge := -1., lo
		if (i%2 == 1) != (hi == outer) {
			dir, edge = 1, hi
		}
		pitch, offset := max(22, extent/2+parallelInset), 0.
		// Even and odd links leave on opposite sides.
		if n == 4 || n == 3 && i%2 == 0 {
			// The outer pair must also use the outer ports to avoid
			// crossing the inner pair on its way out of the cell.
			offset = fanMarkerPitch / 2
			if u-start < fanMarkerPitch || end-v < fanMarkerPitch {
				return false
			}
			if i >= 2 {
				offset = -offset
			}
			if h {
				pitch = max(22, extent+14)
			}
		}
		at := edge + dir*float64(1+i/2)*pitch
		paths[i] = gridTurn(a, e, h, start+offset, edge, end-offset, edge, at)
	}
	return p.applyGridTurns(edges, paths[:len(edges)])
}

// Consecutive middle segments meet the facing ports in reverse order.
// This keeps all turns nested, including right-to-left responses.
func (p *panelPlan) diagonalLinks(a, b *layoutgraph.Node, edges layoutgraph.Edges, h bool, extent float64) bool {
	if channelCoordinate(a.TopLeft, !h) > channelCoordinate(b.TopLeft, !h) {
		a, b = b, a
	}
	u, v := panelFaces(a, b, !h, true)
	n := float64(len(edges))
	pitch := (v - u) / n
	if h {
		if pitch < max(2*fanMarkerPitch, extent+6) {
			return false
		}
	} else {
		pitch = (v - u) / (n + 1)
		if pitch < max(layoutgraph.MinPortClearance, extent/2+9) {
			return false
		}
	}
	x, y := channelCoordinate(a.Center(), h), channelCoordinate(b.Center(), h)
	inset := (n-1)*fanMarkerPitch/2 + parallelInset
	if x-channelCoordinate(a.TopLeft, h) < inset || y-channelCoordinate(b.TopLeft, h) < inset {
		return false
	}
	var paths [4][]*geo.Point
	for i, e := range edges {
		rank := float64(i) - (n-1)/2
		offset := -math.Copysign(fanMarkerPitch, y-x) * rank
		paths[i] = gridTurn(a, e, h, x+offset, u, y+offset, v, (u+v)/2+rank*pitch)
	}
	return p.applyGridTurns(edges, paths[:len(edges)])
}

func gridTurn(a *layoutgraph.Node, e *layoutgraph.Edge, h bool, x, u, y, v, at float64) []*geo.Point {
	if e.From != a {
		x, u, y, v = y, v, x, u
	}
	return []*geo.Point{panelXY(x, u, h), panelXY(x, at, h), panelXY(y, at, h), panelXY(y, v, h)}
}

func (p *panelPlan) applyGridTurns(edges layoutgraph.Edges, paths [][]*geo.Point) bool {
	// A pair taking the only lane between two other connections
	// can hide an arrow. Preserve a clear set of existing ports.
	// Larger sets still need coordinated spacing for all their captions.
	if len(edges) == 2 && p.retainGridTurns(edges, paths) {
		return false
	}
	for i, e := range edges {
		if !gridEndsFit(e, paths[i]) || !p.clear(e, paths[i]) {
			return false
		}
	}
	for i, e := range edges {
		e.Points = paths[i]
		for j := 1; j < len(e.Points); j++ {
			p.add(panelStrip(e.Points[j-1], e.Points[j]), nil)
		}
	}
	return true
}

func (p *panelPlan) retainGridTurns(edges layoutgraph.Edges, paths [][]*geo.Point) bool {
	if len(edges[0].From.Edges) <= 3 && len(edges[0].To.Edges) <= 3 {
		return false
	}
	claim := false
	for i, e := range edges {
		if len(e.Points) < 2 || !gridEndsFit(e, e.Points) {
			return false
		}
		for _, n := range [...]*layoutgraph.Node{e.From, e.To} {
			if !e.HasArrowTo(n) {
				continue
			}
			curr, _ := fanEndpoint(e, n)
			_, height := e.MarkerSize(e.ArrowheadTo(n))
			half := height / 2
			if hit, _ := p.gridTipConflict(n, e, curr, half); hit != nil {
				return false
			}
			if claim || len(n.Edges) <= len(edges)+1 {
				continue
			}
			tip, _ := routeEndpoint(paths[i], e.From == n)
			if !p.check(len(n.Edges)) {
				return false
			}
			for _, o := range n.Edges {
				if o == e || o.IsInvisible || len(o.Points) < 2 || n.Adjacent(e) == n.Adjacent(o) || !o.HasArrowTo(n) {
					continue
				}
				q, _ := fanEndpoint(o, n)
				if math.Abs(q.X-tip.X)+math.Abs(q.Y-tip.Y) < half {
					claim = true
					break
				}
			}
		}
	}
	return claim
}
