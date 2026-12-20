package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Keep fixed ports, loops and cross-panel paths on their original tracks.
func gridLaneEdge(e *layoutgraph.Edge) bool {
	return e != nil && e.From != nil && e.To != nil && e.From.Container == e.To.Container && automaticGridLink(e) && canDetourGridEdge(e)
}

// Measure the segment along the run axis and check whether the next
// turn takes the path back toward its starting face.
func gridLaneReach(s *layoutgraph.EdgeSegment, x bool) (length float64, returns bool) {
	length = math.Abs(channelCoordinate(s.Start, !x) - channelCoordinate(s.End, !x))
	p := s.Owner().Points
	if len(p) < 4 {
		return length, false
	}
	i, d := 0, 1
	if s.Start != p[0] && s.End != p[0] {
		i, d = len(p)-1, -1
		if s.Start != p[i] && s.End != p[i] {
			return length, false
		}
	}
	bend := channelCoordinate(p[i+d], !x)
	start, end := channelCoordinate(p[i], !x), channelCoordinate(p[i+3*d], !x)
	return length, (start-bend)*(end-bend) > 0
}

// Use spare room on the face for arrowheads. In a shared vertical
// corridor a wide caption may only fit on the center line. Leave that
// lane for its owner and keep the other runs in the same order.
func fitGridLanes(batch []*layoutgraph.EdgeSegment, groups [][]int, slots []float64, split bool, lo, hi, left, right float64) {
	widest, pivot := 0.0, -1
	spread := slots[1]-slots[0] < fanMarkerPitch
	if !spread && !split {
		return
	}
	for i, group := range groups {
		for _, idx := range group {
			s := batch[idx]
			e := s.Owner()
			if !gridLaneEdge(e) || len(e.Points) < 2 {
				return
			}
			src, dst := e.Points[0], e.Points[len(e.Points)-1]
			start, end := s.Start == src || s.End == src, s.Start == dst || s.End == dst
			if !(start && e.HasArrowTo(e.From) || end && e.HasArrowTo(e.To)) {
				spread = false
			}
			if split && !start && !end && e.Label != nil {
				if width := e.Label.Width + 2*label.PADDING; width > widest && width <= hi-lo {
					widest, pivot = width, i
				}
			}
		}
	}
	last := len(slots) - 1
	if spread {
		a, b := max(left, lo+1), min(right, hi-1)
		step := min(fanMarkerPitch, (b-a)/float64(last))
		if step > slots[1]-slots[0] {
			// Round the span and offsets before adding them to a coordinate.
			// A fused multiply-add can put an exact pixel just below the
			// boundary used when truncating the exported path.
			first := (a + b - float64(step*float64(last))) / 2
			for i := range slots {
				slots[i] = first + float64(float64(i)*step)
			}
		}
	}
	mid := (lo + hi) / 2
	if pivot < 0 || math.Abs(slots[pivot]-mid) <= (hi-lo-widest)/2 {
		return
	}
	if mid-float64(pivot)*fanMarkerPitch <= left || mid+float64(last-pivot)*fanMarkerPitch >= right {
		return
	}
	slots[pivot] = mid
	for i := pivot - 1; i >= 0; i-- {
		slots[i] = min(slots[i], slots[i+1]-fanMarkerPitch)
	}
	for i := pivot + 1; i <= last; i++ {
		slots[i] = max(slots[i], slots[i-1]+fanMarkerPitch)
	}
}

// Splitting a shared path can leave two turns in the wrong order.
// Exchange their attachment positions, depth of their first turns,
// or both. Keep each path in its original corridor and never add bends.
func (p *panelPlan) untangleGridTurns(g *layoutgraph.Graph) {
	for _, n := range g.Nodes {
		if !n.GridCell || len(n.Edges) < 2 || !ordinaryRectangle(n) || g.NodeToTree[n] != nil {
			continue
		}
		for i, a := range n.Edges {
			if !p.check(len(n.Edges)) {
				return
			}
			if !gridBranch(n, a) {
				continue
			}
			for _, b := range n.Edges[:i] {
				if !gridBranch(n, b) || p.gridContacts(a.Points, b.Points) == 0 {
					continue
				}
				a0, a1 := fanEndpoint(a, n)
				b0, b1 := fanEndpoint(b, n)
				face := fanFace(n, a0, a1)
				if face == geo.NONE || face != fanFace(n, b0, b1) {
					continue
				}
				for _, swap := range [...]gridSwap{swapPort, swapBend, swapPort | swapBend} {
					x := swapGridBranch(a, n, b0, b1, face, swap)
					y := swapGridBranch(b, n, a0, a1, face, swap)
					if x == nil || y == nil || p.gridContacts(x, y) != 0 {
						continue
					}
					if p.clearBranch(g, a, b, x) && p.clearBranch(g, b, a, y) && p.remaining > 0 {
						a.Points, b.Points = x, y
						break
					}
				}
			}
		}
	}
}

// A straight link moves at both ends. Leave it in its assigned lane
// whenever another edge uses the far cell.
func gridBranch(n *layoutgraph.Node, e *layoutgraph.Edge) bool {
	if len(e.Points) < 2 || len(e.Points) > 6 || !gridLaneEdge(e) {
		return false
	}
	return (len(e.Points) > 2 || len(n.Adjacent(e).Edges) == 1) && shortcutOrthogonal(e.Points)
}

func (p *panelPlan) clearBranch(g *layoutgraph.Graph, e, partner *layoutgraph.Edge, path []*geo.Point) bool {
	// These paths already have space for their markers. Check the new
	// segments against cells and labels, including narrow open gutters.
	if !p.clearLanes(e, path, 1) || !p.check(len(g.Edges)) {
		return false
	}
	for _, o := range g.Edges {
		if o == e || o == partner || o.IsInvisible {
			continue
		}
		old, next := e.Points, path
		// Until the tips are separated, a straight link can cover
		// the other end of a branch. If the swap keeps or shortens
		// that shared run, compare the rest, including both bends.
		if partner != nil && len(o.Points) == 2 && len(next) >= 4 && len(old) == len(next) {
			last := len(next) - 1
			switch {
			case keepsGridEnd(e.From, old[0], old[1], next[0], next[1], o):
				old, next = old[1:], next[1:]
			case keepsGridEnd(e.To, old[last], old[last-1], next[last], next[last-1], o):
				old, next = old[:last], next[:last]
			}
		}
		if after := p.gridContacts(next, o.Points); after == math.MaxInt || after > 0 && after > p.gridContacts(old, o.Points) {
			return false
		}
	}
	return true
}

func keepsGridEnd(n *layoutgraph.Node, tip, bend, port, turn *geo.Point, line *layoutgraph.Edge) bool {
	a, b := line.Points[0], line.Points[1]
	return *tip == *port && (n == line.From && *tip == *a || n == line.To && *tip == *b) &&
		shortcutPointOnSegment(bend, a, b) && shortcutPointOnSegment(turn, tip, bend) && gridLaneEdge(line)
}

// Keep unrelated paths clear. Never turn a crossing into a shared run.
func (p *panelPlan) gridContacts(a, b []*geo.Point) int {
	if !p.check(len(a) * len(b)) {
		return math.MaxInt
	}
	hits := 0
	for i := 1; i < len(a); i++ {
		for j := 1; j < len(b); j++ {
			if shortcutSegmentsMeet(a[i-1], a[i], b[j-1], b[j]) {
				if (a[i-1].X == a[i].X) == (b[j-1].X == b[j].X) {
					return math.MaxInt
				}
				hits++
			}
		}
	}
	return hits
}

type gridSwap uint8

const (
	swapPort gridSwap = 1 << iota
	swapBend
)

func swapGridBranch(e *layoutgraph.Edge, n *layoutgraph.Node, port, bend *geo.Point, face geo.Orientation, how gridSwap) []*geo.Point {
	route := append([]*geo.Point(nil), e.Points...)
	i, step := 0, 1
	if n == e.To {
		i, step = len(route)-1, -1
	}
	x := face.IsVertical()
	if how&swapPort != 0 {
		if len(route) == 2 {
			t := n.Adjacent(e)
			lo, hi := fanFaceSpan(t, face)
			z := channelCoordinate(port, x)
			if !ordinaryRectangle(t) || z < lo+parallelInset || z > hi-parallelInset {
				return nil
			}
		}
		route[i] = port
		route[i+step] = atCorridorCoordinate(route[i+step], x, channelCoordinate(port, x))
	}
	if how&swapBend != 0 {
		if len(route) < 4 {
			return nil
		}
		for _, j := range [2]int{i + step, i + 2*step} {
			route[j] = atCorridorCoordinate(route[j], !x, channelCoordinate(bend, !x))
		}
	}
	if !gridEndsFit(e, route) {
		return nil
	}
	for j := 1; j < len(route); j++ {
		if !sameRouteDirection(e.Points[j-1], e.Points[j], route[j-1], route[j]) {
			return nil
		}
	}
	return route
}

// A newly routed pair can claim a third connection's port. After all
// lanes are assigned, move a crowded arrow only along its existing face.
// Leave the remaining bends and the order of unrelated wires alone.
func (p *panelPlan) separateGridTips(g *layoutgraph.Graph) {
	for _, n := range g.Nodes {
		if !n.GridCell || len(n.Edges) < 2 || !ordinaryRectangle(n) || g.NodeToTree[n] != nil {
			continue
		}
		for _, e := range n.Edges {
			if !p.check(1) {
				return
			}
			if !e.HasArrowTo(n) || len(e.Points) < 2 {
				continue
			}
			diagonal := len(e.Points) == 2 && !shortcutOrthogonal(e.Points) && gridLaneEdge(e) && ordinaryRectangle(n.Adjacent(e))
			if !diagonal && !gridBranch(n, e) {
				continue
			}
			tip, bend := fanEndpoint(e, n)
			side := fanFace(n, tip, bend)
			if diagonal {
				side = n.PortOrientation(tip)
			}
			if side == geo.NONE {
				continue
			}
			_, height := e.MarkerSize(e.ArrowheadTo(n))
			half := height / 2
			lo, hi := fanFaceSpan(n, side)
			lo += half
			hi -= half
			if hi <= lo {
				continue
			}
			other, need := p.gridTipConflict(n, e, tip, half)
			if other == nil {
				continue
			}
			x := side.IsVertical()
			at := channelCoordinate(other, x)
			// Prefer the current side of the neighboring wire. Try the
			// ends of the face if the adjacent lanes are both occupied.
			delta := need + 2
			if channelCoordinate(tip, x) < at {
				delta = -delta
			}
			for _, slot := range [...]float64{at + delta, at - delta, lo, hi} {
				port := atCorridorCoordinate(tip, x, max(lo, min(hi, slot)))
				if hit, _ := p.gridTipConflict(n, e, port, half); hit != nil {
					continue
				}
				var path []*geo.Point
				if diagonal {
					path = p.slideGridDiagonal(n, e, tip, bend, port, x)
				} else {
					path = swapGridBranch(e, n, port, nil, side, swapPort)
				}
				if path != nil && p.clearBranch(g, e, nil, path) && p.remaining > 0 {
					e.Points = path
					break
				}
			}
		}
	}
}

// Leave a pixel between marker wings and at least one pixel for a
// neighboring shaft. Fixed paths are obstacles even when we cannot move them.
func (p *panelPlan) gridTipConflict(n *layoutgraph.Node, e *layoutgraph.Edge, at *geo.Point, half float64) (*geo.Point, float64) {
	if !p.check(len(n.Edges)) {
		return nil, 0
	}
	for _, other := range n.Edges {
		if other == e || other.IsInvisible || len(other.Points) < 2 {
			continue
		}

		// A self-loop occupies two different ports on this cell.
		for _, source := range [...]bool{true, false} {
			if source && other.From != n || !source && other.To != n {
				continue
			}
			tip, _ := routeEndpoint(other.Points, source)
			head := other.TargetArrowhead
			if source {
				head = other.SourceArrowhead
			}
			_, h := other.MarkerSize(head)
			need := half + max(1, h/2) + 1
			if math.Abs(tip.X-at.X)+math.Abs(tip.Y-at.Y) < need {
				return tip, need
			}
		}
	}
	return nil, 0
}

// Slide one endpoint toward the far port along the same face. Keep
// both wings clear as the angle changes, even when the tip itself
// is on the boundary shared by two cells.
func (p *panelPlan) slideGridDiagonal(n *layoutgraph.Node, e *layoutgraph.Edge, tip, far, port *geo.Point, x bool) []*geo.Point {
	start, end, at := channelCoordinate(tip, x), channelCoordinate(far, x), channelCoordinate(port, x)
	if at < min(start, end) || at > max(start, end) {
		return nil
	}
	source, target, _ := e.GridLinkSize()
	if math.Hypot(port.X-far.X, port.Y-far.Y) < source+target || !p.gridEndClear(e, n, port, far) || !p.gridEndClear(e, n.Adjacent(e), far, port) {
		return nil
	}
	if e.From == n {
		return []*geo.Point{port, far}
	}
	return []*geo.Point{far, port}
}

func (p *panelPlan) gridEndClear(e *layoutgraph.Edge, n *layoutgraph.Node, tip, other *geo.Point) bool {
	if !e.HasArrowTo(n) {
		return true
	}
	head := e.ArrowheadTo(n)
	if shallowGridArrow(e, head, n, tip, other) || !p.check(len(p.obstacles)) {
		return false
	}
	b := e.MarkerBounds(n, head, tip, other)
	box := geo.NewBox(&geo.Point{X: b.Left, Y: b.Top}, b.Right-b.Left, b.Bottom-b.Top)
	for _, ob := range p.obstacles {
		if (ob.body == nil || ob.body != n && ob.body != n.Container) && box.Overlaps(ob.box) {
			return false
		}
	}
	return true
}
