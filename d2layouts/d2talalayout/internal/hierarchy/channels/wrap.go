package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

const spanLimit = limits.MaxGraphSize - 2*layoutgraph.ConnectedNodeGap

// Divide an over-wide fan across consecutive ranks. Thread its long
// edges through the new ranks just like any other skips. There is no
// edge within a rank, so this preserves every ordering constraint.
func (p *plan) wrap() (bool, error) {
	var parent *cell
	rank := 0
	widest := float64(spanLimit)
	for i := range p.cells {
		f := &p.cells[i]
		f.seen = i
		for j, r := range f.rows {
			if len(r.cells) < 2 {
				continue
			}
			span := 0.
			for _, v := range r.cells {
				span += v.w + v.left + v.right + layoutgraph.NodeGap
			}
			if span > widest {
				widest, parent, rank = span, f, j
			}
		}
	}
	if parent == nil {
		return false, nil
	}
	// Each additional row contains through lanes from its peers.
	// Budget a slot for each departure or arrival, whichever is larger.
	before, after := 0, 0
	for _, v := range parent.rows[rank].cells {
		before += len(v.before)
		after += len(v.after)
	}
	lanes := float64(max(before, after)) * layoutgraph.MinArrowheadClearance
	if lanes >= spanLimit {
		return false, nil
	}
	parts := int(math.Ceil((widest - lanes) / (spanLimit - lanes)))
	// Stacking every sibling alone turns one parallel rank into a
	// serial chain. Keep the normal extent error for oversized boxes.
	if parts > 8 || parts >= len(parent.rows[rank].cells) {
		return false, nil
	}
	ranks := make([]int, len(p.cells))
	for _, x := range parent.children {
		ranks[x.seen] = x.rank
		if x.rank > rank {
			ranks[x.seen] += parts - 1
		}
	}
	// Components occupy separate bands even when their widest rows
	// differ. Split each band in place so that all of them get narrower.
	cells := parent.rows[rank].cells
	for len(cells) > 0 {
		end := 1
		for end < len(cells) && cells[end].group == cells[0].group {
			end++
		}
		for i, x := range cells[:end] {
			if x.node != nil {
				ranks[x.seen] += i * parts / end
			}
		}
		cells = cells[end:]
	}
	q := p.stagger(nil, parent, len(parent.rows)+parts-1, ranks)
	q.space = p.space
	q.wrapped = true
	if ok, err := q.arrange(false); !ok || err != nil {
		return false, err
	}
	if err := q.untwist(); err != nil {
		return false, err
	}
	q.exposeSinks()
	q.reserveReturns()
	*p = *q
	return true, nil
}
