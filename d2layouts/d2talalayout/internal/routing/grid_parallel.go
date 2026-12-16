package routing

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// Leave margin at the two corners for the marker and rounded border.
const parallelInset = 12

// Route requests and responses as a set. Independently balancing them
// can put both arrows on the same port or leave both captions trapped
// between the same pair of wires. Only move complete, automatic sets.
func separateGridLinks(g *layoutgraph.Graph, edges []*layoutgraph.Edge, guard *routeWorkGuard) error {
	if len(edges) < 2 || len(edges) != len(g.Edges) || guard.used >= guard.limit/2 {
		return nil
	}
	p := panelPlan{guard: guard, remaining: min(guard.limit/16, maxRouteStageWorkUnits/16)}
	type pair struct{ a, b *layoutgraph.Node }
	sets := make(map[pair]layoutgraph.Edges)
	var order []pair
	for _, e := range edges {
		if !p.check(1) {
			return p.err
		}
		a, b := e.From, e.To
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
	if len(order) == 0 {
		return nil
	}
	for _, n := range g.Nodes {
		if !p.check(1) {
			return p.err
		}
		if n.IsInvisible {
			continue
		}
		p.add(n.Box, n)
		if n.IsContainer() || n.Label != nil && (n.Label.Position.IsOutside() || n.Label.Position.IsBorder() || n.Label.Width > n.Width || n.Label.Height > n.Height) {
			if box, ok := nodeLabelObstacleBox(n); ok {
				p.add(box, nil)
			}
		}
	}
	for _, k := range order {
		if !p.check(len(sets[k])) {
			return p.err
		}
		p.separate(k.a, k.b, sets[k])
	}
	return p.err
}

func parallelFace(n *layoutgraph.Node) bool {
	return n.Icon == nil && !n.Is3D && !n.IsMultiple &&
		(ordinaryRectangle(n) || n.ShapeType() == shape.CYLINDER_TYPE || n.ShapeType() == shape.QUEUE_TYPE)
}

func (p *panelPlan) separate(a, b *layoutgraph.Node, edges layoutgraph.Edges) {
	n := len(edges)
	if n < 2 || n > 6 || !parallelFace(a) || !parallelFace(b) {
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
	if hi-lo < fanMarkerPitch*float64(n) {
		return
	}

	// A turn entering from an adjacent row can use the end of the
	// face. Defer moving it until every straight run has been checked.
	turns, first, last := p.gridApproaches(edges[0], h, u, v, lo, hi)
	span := last - first
	if span < fanMarkerPitch*float64(n) {
		return
	}
	var paths [6][]*geo.Point
	inset := span / (2 * float64(n))
	if !h && n >= 3 {
		inset = min(parallelInset, inset)
	}
	for j, e := range edges {
		if !automaticGridLink(e) || !canDetourGridEdge(e) {
			return
		}
		pos := first + inset + float64(j)*(span-2*inset)/float64(n-1)
		start, end := panelXY(u, pos, h), panelXY(v, pos, h)
		if e.From == b {
			start, end = end, start
		}
		paths[j] = []*geo.Point{start, end}
		if !gridEndsFit(e, paths[j]) || !p.clear(e, paths[j]) {
			return
		}
	}
	for _, t := range turns {
		if channelCoordinate(t.port, !h) != t.at {
			*t.port = *atCorridorCoordinate(t.port, !h, t.at)
			*t.bend = *atCorridorCoordinate(t.bend, !h, t.at)
		}
	}
	for j, e := range edges {
		e.Points = paths[j]
		p.add(panelStrip(paths[j][0], paths[j][1]), nil)
	}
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
			// Only shorten an existing perpendicular run. Sliding a
			// diagonal, a fixed terminal or the far end is unsafe.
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
