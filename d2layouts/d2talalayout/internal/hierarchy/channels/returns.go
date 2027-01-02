package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// A two-way fan can share a rank with other traffic between the
// same frames. Sending the most distant arms around the back of the
// first rank avoids crossing every intervening departure. Reserve one
// opening in the rank and matching ports in the middle of the hub.
// Route candidates still have to clear all the usual obstacles.
type returnFan struct {
	hub, frame   *cell
	left, right  *cell
	split, lanes int
}

func (p *plan) reserveReturns() {
	if p.root.node != nil || p.dock || p.crossings < 2 || len(p.wires) > shortcutLimit {
		return
	}
nextHub:
	for i := 1; i < len(p.cells); i++ {
		v := &p.cells[i]
		n := len(v.before)
		if n < 4 || len(v.children) > 0 || !v.node.Shape.IsRectangular() || v.node.IsTable() || v.node.RigidSize || len(v.node.LoopOffsets) > 0 {
			continue
		}
		for _, l := range v.before {
			w := l.wire
			if w.end != v || w.start == w.from || w.from.rank != 0 || w.from.parent != p.root ||
				!w.edge.HasSourceArrow() || !w.edge.HasTargetArrow() || w.pitch > 0 {
				continue nextHub
			}
		}
		// Only move a frame that occupies its rank alone. For an odd
		// number of arms, keep the middle one with its other departures.
		frame := v.before[0].wire.to
		if len(frame.parent.rows[frame.rank].cells) != 1 {
			continue
		}
		sortPorts(v.before, true)
		k := n / 2
		if n%2 != 0 && v.before[k].endKey() > frame.key {
			k++
		}
		left, right := v.before[k-1].wire.from, v.before[k].wire.from
		if left.order+1 != right.order {
			continue
		}
		// Offer a pair of return tracks for each distance from the
		// center. Limit extra space on very wide ranks.
		lanes := min(8, n/2)
		p.returns = returnFan{v, frame, left, right, k, lanes}
		left.returnGap = 2 * float64(lanes) * layoutgraph.MinArrowheadClearance
		return
	}
}

func (r *returnFan) width() float64 {
	return float64(len(r.hub.before)-1+2*r.lanes)*layoutgraph.MinArrowheadClearance + 2*layoutgraph.FanCornerInset
}

// The center of the two banks of ports can differ from the center of
// the hub by half a pitch when the number of arms is odd.
func (r *returnFan) offset() float64 {
	return float64(2*r.split-len(r.hub.before)) * layoutgraph.MinArrowheadClearance / 2
}

func (r *returnFan) align() {
	a, b := r.left, r.right
	center := (a.x + a.w/2 + a.right + b.x - b.w/2 - b.left) / 2
	r.frame.x += center - r.hub.port(r.frame, 0) - r.offset()
}

// The endmost branches use the outermost tracks and innermost ports.
func (r *returnFan) track(w *wire) (x, y float64, ok bool) {
	v := w.end
	if r.hub != v || v.w < r.width() || !w.start.node.Shape.IsRectangular() {
		return 0, 0, false
	}
	index := w.path[len(w.path)-1].slotB
	lane := min(index, len(v.before)-1-index)
	if lane < 0 || lane >= r.lanes {
		return 0, 0, false
	}
	x = v.x + r.offset() + math.Copysign((float64(lane)+.5)*layoutgraph.MinArrowheadClearance, w.start.x-v.x)
	y = -24 - float64(r.lanes-lane-1)*layoutgraph.MinArrowheadClearance
	return x, y, true
}
