package d2ports

import (
	"maps"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// balanceTerminals refines a whole row of free, rectangular leaves. The
// ordinary alignment has already checked each peer and packed each fan.
// Keep that arrangement available if the new column crowds another object.
func (h *host) balanceTerminals(moves map[*d2graph.Object]*geo.Box, others []*d2graph.Object) bool {
	if h.body != nil || h.node.Shape.Value == d2target.ShapeDiamond {
		return false
	}
	var proposal map[*d2graph.Object]*geo.Box
	for _, side := range sides {
		row := h.sides[side]
		if len(row) == 0 {
			continue
		}
		proposal = balanceSide(row, moves, proposal)
	}
	if proposal == nil {
		return false
	}
	if !clearOfNeighbors(proposal, nil, others) {
		for _, row := range h.sides {
			for _, a := range row {
				a.hasLane = false
			}
		}
		return false
	}
	for peer, box := range proposal {
		peer.Box = box
	}
	return true
}

func (a *pin) terminalSpan(moves map[*d2graph.Object]*geo.Box, along axis) (first, last *geo.Box, span float64) {
	first, last = moves[a.outside[0]], moves[a.outside[len(a.outside)-1]]
	return first, last, along.get(last.TopLeft) + along.size(last) - along.get(first.TopLeft)
}

// Only balance a side if every neighbor is a free rectangular terminal.
func terminalOffsets(row []*pin, moves map[*d2graph.Object]*geo.Box, along axis) ([]float64, bool) {
	// Remove the total extent of the preceding groups. Isotonic regression
	// then centers each congested run without moving well-spaced neighbors.
	offsets := make([]float64, len(row))
	var span float64
	for i, a := range row {
		if len(a.outside) == 0 {
			return nil, false
		}
		for _, peer := range a.outside {
			if moves[peer] == nil || !plainTerminal(peer) {
				return nil, false
			}
		}
		_, _, width := a.terminalSpan(moves, along)
		offsets[i] = along.center(a.node.Box) - width/2 - span
		span += width + terminalGap
	}
	packed := !slices.IsSorted(offsets)
	if packed {
		poolAdjacent(offsets)
	}
	return offsets, packed
}

func balanceSide(row []*pin, moves, proposal map[*d2graph.Object]*geo.Box) map[*d2graph.Object]*geo.Box {
	side := row[0].side
	normal, along := axes(side)
	sign := 1.0
	if side == "top" || side == "left" {
		sign = -1
	}

	offsets, packed := terminalOffsets(row, moves, along)
	if offsets == nil {
		return proposal
	}
	distance := float64(terminalVertical)
	if lateral(side) {
		distance = terminalHorizontal
	}
	// Where adjacent fans overlap along the face, the one going further
	// down or right turns later. Keep every arm of one fan on the same track.
	front := math.Inf(-1)
	var prevPin, prevLast, rank, lowest, highest, reach float64
	var span float64
	for i, a := range row {
		front = max(front, sign*normal.center(a.node.Box)+normal.size(a.node.Box)/2)
		center := along.center(a.node.Box)
		l, r, width := a.terminalSpan(moves, along)
		start := offsets[i] + span
		span += width + terminalGap
		first, last := start+along.size(l)/2, start+width-along.size(r)/2
		offsets[i] = start - along.get(l.TopLeft)
		switch {
		case i == 0:
			rank = 0
		case prevLast+wireGap > center:
			rank -= wireGap
		case prevPin+wireGap > first:
			rank += wireGap
		default:
			rank = 0
		}
		prevPin, prevLast = center, last
		a.lane = rank
		lowest, highest = min(lowest, rank), max(highest, rank)
		space := 20.0
		if lateral(side) {
			distance = max(distance, a.labelW+20)
			if first != center || last != center {
				space += a.labelW
			}
		} else if first != center || last != center {
			space += a.labelH
			// Two labels in a short, shared stem may both need to be
			// placed after the fork. Keep space for them on the far side.
			if len(a.outside) > 1 && a.labelW+20 > min(l.Width, r.Width) {
				space += a.labelH + 4
			}
		}
		reach = max(reach, rank+space)
	}
	if !packed && (normal == yAxis || distance == terminalHorizontal) {
		return proposal
	}
	// Reserve room for captions on the terminal side of the last turn.
	if packed {
		distance = max(distance, 20+reach-lowest)
		if !lateral(side) {
			distance = max(distance, 2*reach-lowest-highest)
		}
	}
	origin := min((distance-lowest-highest)/2, distance-reach)
	if proposal == nil {
		proposal = maps.Clone(moves)
	}
	for i, a := range row {
		if packed {
			a.lane = sign * (front + origin + a.lane)
			a.hasLane = true
		}
		for _, peer := range a.outside {
			box := moves[peer].Copy()
			along.set(box.TopLeft, along.get(box.TopLeft)+offsets[i])
			edge := sign * (front + distance)
			if sign < 0 {
				edge -= normal.size(box)
			}
			normal.set(box.TopLeft, edge)
			proposal[peer] = box
		}
	}
	return proposal
}

// planLanes reserves a centered staircase for ordered bundles on
// opposite faces. A wire runs further across the gap before turning
// if its next neighbor would otherwise cross that turn. Only the
// right or lower face needs to plan, even for reversed arrows.
func (p *plan) planLanes(row []*pin, objects []*d2graph.Object) {
	if len(row) == 0 {
		return
	}
	normal, along := axes(row[0].side)
	var peer *d2graph.Object
	prev := -1
	lo, hi := math.Inf(-1), math.Inf(1)
	var first, last, up, down float64
	crowded := false
	for i, a := range row {
		if len(a.outside) != 1 {
			return
		}
		b := p.pins[a.outside[0]]
		if b == nil || b.side != opposite(a.side) || len(b.outside) != 1 || a.node.Parent.Parent != b.node.Parent.Parent {
			return
		}
		if i == 0 {
			peer = b.node.Parent
		} else if b.node.Parent != peer {
			return
		}
		u, v := boundary(a.node.Box, a.side), boundary(b.node.Box, b.side)
		if b.index <= prev || normal.get(u) >= normal.get(v) {
			p.owners[a.node.Parent].crossedBank = true
			p.owners[b.node.Parent].crossedBank = true
			return
		}
		lo = max(lo, normal.get(u))
		hi = min(hi, normal.get(v))
		x, y := along.get(u), along.get(v)
		up, down = max(up, x-y), max(down, y-x)
		if i == 0 {
			first = min(x, y)
		} else if min(x, y) < last+wireGap {
			crowded = true
		}
		last = max(x, y)
		prev = b.index
	}
	if len(row) < 2 {
		return
	}
	step := min(20, (hi-lo-40)/float64(len(row)-1))
	if !crowded || step < wireGap || min(up, down) > 0 {
		return
	}
	// Another object in the channel could force a later wire across a
	// planned lane. Let the general router choose tracks in that case.
	gap := geo.Box{TopLeft: geo.NewPoint(lo, first), Width: hi - lo, Height: last - first}
	if normal == yAxis {
		gap.TopLeft.X, gap.TopLeft.Y = first, lo
		gap.Width, gap.Height = gap.Height, gap.Width
	}
	for _, o := range objects {
		if o != row[0].node.Parent && o != peer && o.Port == nil && gap.Overlaps(*o.Box) {
			return
		}
	}
	if down > 0 {
		step = -step
	}
	for i, pin := range row {
		pin.hasLane = true
		pin.lane = (lo+hi)/2 + step*(float64(i)-float64(len(row)-1)/2)
	}
}

// A planned lane is a proposal. An obstruction on any run sends this
// connection back to the ordinary visibility grid, with neither end moved.
func (p *plan) bentWire(e *d2graph.Edge, from string, start, end *geo.Point, boxes, sockets []*geo.Box, lines [][]*geo.Point) []*geo.Point {
	a := p.pins[e.Src]
	if a == nil || !a.hasLane || a.side != from {
		a = p.pins[e.Dst]
		if a == nil || !a.hasLane || a.side != opposite(from) {
			return nil
		}
	}
	normal, along := axes(from)
	s, t := normal.get(start), normal.get(end)
	x, y := along.get(start), along.get(end)
	lane := a.lane
	if x == y || lane <= min(s, t) || lane >= max(s, t) || (t < s) != (from == "top" || from == "left") {
		return nil
	}
	if !clearTrack(s, lane, x, normal == yAxis, boxes, sockets, lines) ||
		!clearTrack(x, y, lane, along == yAxis, boxes, sockets, lines) ||
		!clearTrack(lane, t, y, normal == yAxis, boxes, sockets, lines) {
		return nil
	}
	u, v := *start, *end
	normal.set(&u, lane)
	normal.set(&v, lane)
	return []*geo.Point{start, &u, &v, end}
}
