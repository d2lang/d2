package channels

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
)

// Continue a long chain in parallel columns rather than asking the
// general solver to lay out a diagram taller than the canvas. Every
// column retains the board's direction. Across a break we use one
// track per wire in the gutter between the columns.
func (p *plan) fold() bool {
	f := p.root
	rows := f.rows
	if f.node != nil || len(f.loose) != 0 || len(rows) < 2 || len(rows) != len(f.children) {
		return false
	}
	maxCut := 1
	// On a single, unobstructed shaft only the two arrowheads and
	// their requested clearance need room between the boxes.
	trim := 0.
	for i := range rows {
		r := &rows[i]
		if r.reserve || r.stair || r.perimeter || r.height > spanLimit/2 || len(r.links) > 16 {
			return false
		}
		maxCut = max(maxCut, len(r.links))
		r.y -= trim
		for _, v := range r.cells {
			v.y -= trim
		}
		for _, l := range r.links {
			l.turn -= trim
		}
		if len(r.links) == 1 {
			l := r.links[0]
			w := l.wire
			if l.x1() == l.x2() && w.pitch == 0 && l.sideA == 0 && l.sideB == 0 {
				a, b, _ := w.edge.GridLinkSize()
				gap := max(float64(w.edge.JunctionSpan), a+b+layoutgraph.MinArrowheadClearance)
				if tag := w.edge.Label; tag != nil {
					_, along := p.axes(tag.Width+2*float64(tag.PadX), tag.Height+2*float64(tag.PadY))
					gap = max(gap, along+2*max(a, b)+layoutgraph.MinArrowheadClearance)
				}
				trim += max(0, r.gap-gap)
				r.gap = min(gap, r.gap)
			}
		}
	}
	f.h -= trim
	if f.h <= spanLimit {
		return true
	}
	margin := 24 + 14*float64(maxCut-1)
	height := spanLimit - 2*margin
	columns := math.Ceil(f.h / height)
	if f.w*columns > spanLimit {
		return false
	}
	start, dx, bottom := 0, 0., 0.
	cut := columnBreak(rows, f.h, height)
	for i := range rows {
		r := &rows[i]
		dy := margin - rows[start].y
		y := r.y + r.height
		bottom = max(bottom, y+dy)
		for _, v := range r.cells {
			v.x += dx
			v.y += dy
		}
		if i == cut && i+1 < len(rows) {
			for _, l := range r.links {
				if l.outerTrack != 0 || l.band {
					return false
				}
				l.sideA, l.sideB = 0, 0
			}
			// The rightmost departure is the innermost turn. At
			// the next column the leftmost arrival turns last.
			xsort.StableFunc(r.links, func(a, b *link) int { return cmp.Compare(b.x1(), a.x1()) })
			for j, l := range r.links {
				l.band = true
				l.turn = y + dy + 24 + 14*float64(j)
				l.via = dx + f.w + layoutgraph.NodeGap/2 + 14*float64(j)
			}
			xsort.StableFunc(r.links, func(a, b *link) int { return cmp.Compare(a.x2(), b.x2()) })
			for j, l := range r.links {
				l.turn2 = margin - 24 - 14*float64(j)
			}
			dx += f.w + layoutgraph.NodeGap + 14*float64(max(0, len(r.links)-1))
			start = i + 1
			cut = start + columnBreak(rows[start:], f.h-rows[start].y, height)
		} else {
			for _, l := range r.links {
				l.turn += dy
			}
		}
	}
	f.w += dx
	f.h = bottom + margin
	return true
}

// Prefer a gap with a single, unlabeled link. Keeping a bypass in
// one column saves a full return path, even when the columns end up
// a few rows apart in length.
func columnBreak(rows []row, length, height float64) int {
	if length <= height {
		return len(rows)
	}
	target := length / math.Ceil(length/height)
	cut, best := 0, math.Inf(1)
	for i := 0; i+1 < len(rows); i++ {
		r := &rows[i]
		used := r.y + r.height - rows[0].y
		if used > height {
			break
		}
		cost := math.Abs(used - target)
		if len(r.links) > 1 || len(r.links) == 1 && r.links[0].wire.edge.Label != nil {
			cost += target / 12
		}
		if cost < best {
			cut, best = i, cost
		}
	}
	return cut
}
