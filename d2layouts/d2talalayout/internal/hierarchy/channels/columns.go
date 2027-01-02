package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/label"
)

// Bar visibility gives each connection one coordinate for its entire
// length. A skipped row sees that coordinate as a zero-width spacer.
// Constraining both edges of the boxes, including frames, lets columns
// line up across a boundary without changing the size of their labels.
func (p *plan) columns(f *cell) (bool, error) {
	if f != p.root || f.node != nil || p.crossings > 0 || len(p.wires) < 2 || len(p.wires)+p.slots+len(p.cells) > 160 {
		return false, nil
	}
	need := p.slots > 0
	for i := 1; i < len(p.cells); i++ {
		v := &p.cells[i]
		n := v.node
		if !n.Shape.IsRectangular() || n.IsTable() || n.IsImage() || n.IsClass() || n.HasIconDecoration() || len(n.LoopOffsets) > 0 || v.left+v.right+v.top+v.bottom > 0 || n.IsContainer() && len(v.children) == 0 {
			return false, nil
		}
		need = need || len(v.before) > 1 || len(v.after) > 1 || n.IsContainer()
	}
	// Unconnected roots are packed beside the solved rows later.
	if !need {
		return false, nil
	}
	// Variables for ordinary boxes, then for wires, then the two
	// outside borders expected by hierarchy.VisibilityCoordinates.
	nvar := 2*len(p.cells) + len(p.wires)
	for i := range p.cells {
		v := &p.cells[i]
		v.seen = 2 * (v.first - 1)
	}
	f.seen = nvar - 2
	for i := range p.wires {
		w := &p.wires[i]
		if w.caption != nil || w.pitch > 0 || w.start.node.IsContainer() || w.end.node.IsContainer() {
			return false, nil
		}
		w.track = (len(p.cells)-1)*2 + i
		for _, l := range w.path[1:] {
			l.a.seen = w.track
		}
	}
	bounds := make([]hierarchy.VisibilityBound, 0, len(p.cells)*5+len(p.wires)*6)
	add := func(from, to int, gap float64) {
		bounds = append(bounds, hierarchy.VisibilityBound{From: from, To: to, Gap: math.Ceil(gap)})
	}
	for i := range p.cells {
		v := &p.cells[i]
		lo, hi := v.seen, v.seen+1
		if v != f {
			add(lo, hi, v.w)
			cap := v.w
			if v.growBand(p.horizontal) {
				cap += max(min(v.w, v.h), layoutgraph.MinFaceGrowthBudget)
				// A fan inside a frame cannot move its outer arrivals
				// past the frame margins. Allow one extra port width
				// to line up the middle arrivals with the previous row.
				if v.parent != f && max(len(v.before), len(v.after)) >= 3 {
					cap += layoutgraph.MinArrowheadClearance
				}
				for _, face := range [][]*link{v.before, v.after} {
					need := layoutgraph.MinArrowheadClearance
					for i := 1; i < len(face); i++ {
						need += p.captionPitch(face, i)
					}
					cap = max(cap, need)
				}
			}
			if v.group < 0 && v.parent != f {
				// Nested disconnected members have already been packed.
				add(hi, lo, -v.w)
			} else if len(v.children) == 0 || v.node.RigidSize || v.node.Shape.AspectRatio1() || v.node.DesiredWidth != nil || v.node.DesiredHeight != nil {
				add(hi, lo, -cap)
			}
		}
		if len(v.children) == 0 {
			for _, face := range [][]*link{v.before, v.after} {
				for j, l := range face {
					x := l.wire.track
					inset := min(math.Floor(v.w/2), layoutgraph.FanCornerInset)
					if len(p.root.children) == len(p.cells)-1 {
						inset = min(inset, layoutgraph.MinArrowheadClearance/2)
					}
					if len(face) == 1 && !v.growBand(p.horizontal) {
						add(lo, x, math.Floor(v.w/2))
						add(x, lo, -math.Floor(v.w/2))
					} else {
						add(lo, x, inset)
						add(x, hi, inset)
					}
					if j > 0 {
						add(face[j-1].wire.track, x, p.captionPitch(face, j))
					}
				}
			}
			continue
		}
		// Keep the margins already reserved for frame titles and
		// padding. The inner rows can still spread out independently.
		left, right := 0., 0.
		if v != f {
			left, right = v.w, v.w
			for _, r := range v.rows {
				for _, c := range r.cells {
					left = min(left, c.x-c.w/2)
					right = min(right, v.w-c.x-c.w/2)
				}
			}
		}
		for _, r := range v.rows {
			if r.reserve {
				return false, nil
			}
			prev := lo
			for j, u := range r.cells {
				gap := float64(layoutgraph.NodeGap)
				if j == 0 {
					gap = left
				}
				add(prev, u.seen, gap)
				prev = u.seen
				if u.node != nil {
					prev++
				}
			}
			if prev != lo {
				add(prev, hi, right)
			}
		}
	}
	pos, err := hierarchy.VisibilityCoordinates(p.guard, nvar, bounds)
	if err != nil || pos == nil {
		return false, err
	}
	for i := 1; i < len(p.cells); i++ {
		v := &p.cells[i]
		width := pos[v.seen+1] - pos[v.seen]
		// The margin reserved after the connected rows includes
		// every loose member. Keep this block against the far edge
		// as the frame expands to fit the through columns.
		for _, u := range v.loose {
			u.x += width - v.w
		}
		v.w = width
		if v.group >= 0 {
			v.x = pos[v.seen] + v.w/2 - pos[v.parent.seen]
		}
		v.node.Width, v.node.Height = p.axes(v.w, v.h)
	}
	for i := range p.wires {
		w := &p.wires[i]
		x := pos[w.track]
		for _, l := range w.path {
			l.sideA, l.sideB = 0, 0
			if l.a.node == nil {
				l.a.x = x - pos[l.a.parent.seen]
				l.dx = 0
			} else {
				l.dx = x - pos[l.a.seen] - l.a.w/2
			}
			if l.b.node == nil {
				l.ex = 0
			} else {
				l.ex = x - pos[l.b.seen] - l.b.w/2
			}
		}
	}
	return true, nil
}

func (p *plan) captionPitch(face []*link, i int) float64 {
	if a := face[i-1].wire.edge.Label; i > 1 && a != nil {
		w, _ := p.axes(a.Width, a.Height)
		return max(layoutgraph.MinArrowheadClearance, w+2*label.PADDING+2)
	}
	return layoutgraph.MinArrowheadClearance
}
