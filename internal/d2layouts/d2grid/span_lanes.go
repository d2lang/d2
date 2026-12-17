package d2grid

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
)

// A cell spanning a gutter closes the part of the gutter inside the cell.
// Each list is already ordered and disjoint because clearanceTracks walks
// the cells along the direction of travel. The total number of entries is
// bounded by the number of slots in the map.
type blockedRun struct{ first, last int }

func (t *axisTracks) blocked(line, start, end int) bool {
	if t.spans == nil {
		return false
	}
	runs := t.spans[line]
	i, _ := slices.BinarySearchFunc(runs, start, func(run blockedRun, start int) int {
		return cmp.Compare(run.last, start)
	})
	return i < len(runs) && runs[i].first < end
}

// Find a lane through or beside the overlap of the two faces. An aligned
// pair can use the gutter on either side. A bar can also meet the wire
// midway along its face. Probe a fixed number of candidates even when
// a single cell covers thousands of tracks.
func (along *axisTracks) skipLane(start, end int, a, b cellSlot) int {
	lo, hi := max(a.track, b.track), min(a.last, b.last)
	mid := (lo + hi + 1) / 2
	best, score := -1, math.MaxInt
	for _, i := range [...]int{mid, mid + 1, lo, hi + 1} {
		if i > hi+1 || along.blocked(i, start, end) {
			continue
		}
		// Count in half tracks to keep ties deterministic.
		distance := func(s cellSlot) int {
			d := s.track + s.last + 1 - 2*i
			return max(d, -d)
		}
		cost := distance(a) + distance(b)
		if i == lo || i == hi+1 {
			cost++
		}
		if cost < score {
			best, score = i, cost
		}
	}
	return best
}

// Share the bounds check and gutter update across the different turn cases.
//
//go:noinline
func (t *axisTracks) makeRoom(i, gap int, need float64) {
	if i > 0 && i < len(t.extra) {
		t.extra[i] = max(t.extra[i], need-float64(gap))
	}
}

func sameTrack(left, right cellSlot) bool {
	return left.track == left.last && left.track == right.track && left.last == right.last
}

func (t *axisTracks) flanked(track int) bool {
	return t.spans != nil && (len(t.spans[track]) >= 2 || len(t.spans[track+1]) >= 2)
}

// When an endpoint is wider than the skipped cell, a usable lane may
// end halfway along the endpoint's face. Give the router room for the
// last turn. If every local lane is blocked, it needs turns at both ends.
func (gd *gridDiagram) spaceSkippedCells(a, b *d2graph.Object, e *d2graph.Edge, along, across *axisTracks, horizontal bool) {
	gap, crossGap := gd.horizontalGap, gd.verticalGap
	extent, thickness := e.LabelDimensions.Width, e.LabelDimensions.Height
	if !horizontal {
		gap, crossGap = crossGap, gap
		extent, thickness = thickness, extent
	}
	left, right := across.slots[a], across.slots[b]
	l, r := along.slots[a], along.slots[b]
	start, end := l.last+1, r.track
	if sameTrack(left, right) && !along.blocked(left.track, start, end) && !along.blocked(left.track+1, start, end) {
		if group := gd.links[linkPair(a, b)]; group.count >= 2 && group.count <= 4 {
			group.spaceBypass(a, b, along, across, horizontal, crossGap)
			return
		}
	}
	lane := along.skipLane(start, end, left, right)
	if horizontal && e.Label.Value != "" && gd.mapped != nil &&
		(left.track != left.last || right.track != right.last || lane > 0 && lane < len(across.extra) && along.spans != nil && len(along.spans[lane]) > 1) {
		// A turn can land halfway along a spanning service. Allow a
		// caption between the facing side and the other cell's center.
		i, cols := start, gd.mapped.x
		lo, hi := cols[l.last].end, cols[r.track].start
		if left.track == left.last {
			lo, i = (lo+cols[l.track].start)/2, end
		}
		if right.track == right.last {
			hi = (hi + cols[r.last].end) / 2
		}
		missing := captionSpace(e.LabelDimensions.Width) + 24 - (hi - lo)
		along.extra[i] = max(along.extra[i], math.Ceil(missing))
	}
	need := minimumTurnGap(e)
	if lane < 0 {
		along.reserveTurn(start, gap, extent, e)
		along.reserveTurn(end, gap, extent, e)
		along.makeRoom(start, gap, need)
		along.makeRoom(end, gap, need)
		across.makeRoom(max(left.track, right.track), crossGap, need)
		return
	}
	if lane > 0 && lane < len(across.extra) {
		across.reserveTurn(lane, crossGap, thickness, e)
		// A bar can seal one side of a stack. When every link must
		// turn on the same side, each lane needs half a caption plus
		// room to turn. Allow an extra pitch for the two outer margins.
		if !horizontal && sameTrack(left, right) {
			group := gd.links[linkPair(a, b)]
			if group.count >= 2 && group.count <= 4 && group.labels > 0 {
				pitch := group.labelWidth/2 + 12
				need = max(need, float64(group.count+1)*pitch)
			}
		}
		across.makeRoom(lane, crossGap, need)
	}
	// The short leg ending at a spanning row can put a vertical
	// caption right against its marker.
	if !horizontal && e.Label.Value != "" {
		need = max(need, minimumLinkGap(e, extent, false))
	}
	if left.track < lane && lane <= left.last {
		along.makeRoom(start, gap, need)
	}
	if right.track < lane && lane <= right.last {
		along.makeRoom(end, gap, need)
	}
}

func (t *axisTracks) facingGap(a, b *d2graph.Object) int {
	s := t.slots[a]
	if s.track > t.slots[b].last {
		return s.track
	}
	return s.last + 1
}

func (t *axisTracks) openBetween(line int, a, b *d2graph.Object) bool {
	l, r := t.slots[a], t.slots[b]
	return !t.blocked(line, min(l.last, r.last)+1, max(l.track, r.track))
}

// Two adjacent tracks can share a single gutter unless a third cell
// spans it. For a longer diagonal, reserve an exit on one axis and
// an entrance on the other. Keep the opposite sides joined if the
// resulting path is clear.
func (gd *gridDiagram) spaceEnclosedDiagonal(a, b *d2graph.Object, e *d2graph.Edge, x, y *axisTracks, col, row int) bool {
	if e.Src != a && e.Dst != b {
		return false // both endpoints have separate panel exits
	}
	need := minimumTurnGap(e)
	gap := float64(min(gd.horizontalGap, gd.verticalGap))
	if gap >= need {
		return false
	}

	interior := func(n *d2graph.Object) bool {
		col, row := x.slots[n], y.slots[n]
		return col.track > 0 && row.track > 0 && col.last+1 < len(x.extra) && row.last+1 < len(y.extra)
	}
	flush := gd.horizontalGap == 0 && gd.verticalGap == 0
	sealed := gd.mapped != nil && gap < need/2
	if row == 0 && col == 0 || sealed && (row == 0 || col == 0) {
		if !interior(a) && !interior(b) && e.Label.Value == "" && !(gd.mapped != nil && flush) {
			return true
		}
		if row != 0 && x.openBetween(row, a, b) {
			y.makeRoom(row, gd.verticalGap, need)
			y.reserveTurn(row, gd.verticalGap, e.LabelDimensions.Height, e)
			return true
		}
		if col != 0 && y.openBetween(col, a, b) {
			x.makeRoom(col, gd.horizontalGap, need)
			x.reserveTurn(col, gd.horizontalGap, e.LabelDimensions.Width, e)
			return true
		}
		alongRow := gd.mapped != nil || gd.rowDirected
		if !alongRow {
			a, b = b, a
		}
		i, j := x.facingGap(a, b), y.facingGap(b, a)
		x.makeRoom(i, gd.horizontalGap, need)
		y.makeRoom(j, gd.verticalGap, need)
		if e.Label.Value != "" {
			if alongRow {
				y.reserveTurn(j, gd.verticalGap, e.LabelDimensions.Height, e)
			} else {
				x.reserveTurn(i, gd.horizontalGap, e.LabelDimensions.Width, e)
			}
		}
		if sealed && (!y.openBetween(i, a, b) || !x.openBetween(j, a, b)) {
			x.makeRoom(x.facingGap(b, a), gd.horizontalGap, need)
			y.makeRoom(y.facingGap(a, b), gd.verticalGap, need)
		}
		return true
	}
	// An interior endpoint cannot use the perimeter detour normally
	// available to the outermost touching cells.
	if flush && e.Label.Value == "" && (interior(a) || interior(b)) {
		if row != 0 {
			y.makeRoom(row, 0, need)
		}
		if col != 0 {
			x.makeRoom(col, 0, need)
		}
	}
	return false
}
