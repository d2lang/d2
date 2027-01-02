package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/label"
)

// Consecutive frames with independent leaves can share columns. Lay
// those leaves on a common set of bands before allocating tracks. A
// sparse frame spans multiple bands and a through lane stays outside.
func (p *plan) sharedBands(f *cell) bool {
	if len(f.children) < 2 || len(f.children) != len(f.rows) || len(f.loose) > 0 {
		return false
	}
	bands := 0
	leading, trailing := 0., 0.
	for _, fr := range f.children {
		n := fr.node
		if len(fr.rows) != 1 || len(fr.loose) > 0 || len(fr.rows[0].cells) == 0 || !n.Shape.IsRectangular() || n.Shape.AspectRatio1() || n.RigidSize || n.HasIconDecoration() || n.DesiredWidth != nil || n.DesiredHeight != nil {
			return false
		}
		for _, l := range fr.before {
			if l.b == fr {
				return false
			}
		}
		for _, l := range fr.after {
			if l.a == fr {
				return false
			}
		}
		vs := fr.rows[0].cells
		for _, v := range vs {
			if v.node == nil || v.node.IsContainer() || v.left+v.right > 0 {
				return false
			}
		}
		a, b := vs[0], vs[len(vs)-1]
		leading = max(leading, a.x-a.w/2)
		trailing = max(trailing, fr.w-b.x-b.w/2)
		// A wider common band may spread the outer ports all the way
		// to the corners. Keep the title clear of their new positions.
		if !p.horizontal && n.Label != nil {
			switch n.Label.Position {
			case label.InsideTopLeft:
				leading = max(leading, n.Label.Width+14-layoutgraph.FanCornerInset)
			case label.InsideTopRight:
				trailing = max(trailing, n.Label.Width+14-layoutgraph.FanCornerInset)
			}
		}
		bands = max(bands, len(vs))
	}
	for _, r := range f.rows {
		count := 0
		for _, v := range r.cells {
			if v.node != nil {
				count++
			}
		}
		if count != 1 {
			return false
		}
	}
	const gap = layoutgraph.NodeGap
	// Rounded boundaries apportion the denser frame's bands without
	// changing order or leaving holes at either end.
	boundary := func(i, n int) int { return (2*i*bands + n) / (2 * n) }
	widths := make([]float64, bands)
	for _, fr := range f.children {
		vs := fr.rows[0].cells
		for i, v := range vs {
			a, b := boundary(i, len(vs)), boundary(i+1, len(vs))
			target := v.w
			if v.growBand(p.horizontal) {
				degree := max(len(v.before), len(v.after))
				// An incoming terminal and an outgoing terminal may face
				// the opposite end of the next fan. Both need a slot on
				// either side of the center for that handoff to be straight.
				target = min(v.w+max(min(v.h, v.w), layoutgraph.MinFaceGrowthBudget), max(v.w, 2*layoutgraph.FanCornerInset+2*layoutgraph.MinPortClearance*float64(degree-1)))
			}
			w := math.Ceil((target + gap) / float64(b-a))
			for j := a; j < b; j++ {
				widths[j] = max(widths[j], w)
			}
		}
	}
	pos := make([]float64, bands+1)
	pos[0] = leading
	for i, w := range widths {
		pos[i+1] = pos[i] + w
	}
	full := pos[bands] - gap + trailing
	for _, fr := range f.children {
		vs := fr.rows[0].cells
		for i, v := range vs {
			a, b := pos[boundary(i, len(vs))], pos[boundary(i+1, len(vs))]-gap
			v.x = (a + b) / 2
			n := v.node
			if v.growBand(p.horizontal) {
				v.w = max(v.w, min(b-a, v.w+max(min(v.h, v.w), layoutgraph.MinFaceGrowthBudget)))
				n.Width, n.Height = p.axes(v.w, v.h)
				for side, ls := range [][]*link{v.before, v.after} {
					if len(ls) < 2 {
						continue
					}
					pitch := (v.w - 2*layoutgraph.FanCornerInset) / float64(len(ls)-1)
					for i, l := range ls {
						x := (float64(i) - float64(len(ls)-1)/2) * pitch
						if side == 0 {
							l.ex = x
							l.pitchB = pitch
						} else {
							l.dx = x
							l.pitchA = pitch
						}
					}
				}
			}
		}
		fr.w, fr.x = full, 0
		fr.node.Width, fr.node.Height = p.axes(full, fr.h)
		for _, v := range f.rows[fr.rank].cells {
			if v.order < fr.order {
				v.x = -full/2 + float64(v.order-fr.order)*(v.w+gap)
			} else if v.order > fr.order {
				v.x = full/2 + float64(v.order-fr.order)*(v.w+gap)
			}
		}
	}
	return true
}

func (v *cell) growBand(horizontal bool) bool {
	n := v.node
	return max(len(v.before), len(v.after)) > 1 && n.Shape.IsRectangular() && !n.RigidSize && !n.IsTable() && !n.IsClass() && !n.IsImage() && !n.Shape.AspectRatio1() && (horizontal && n.DesiredHeight == nil || !horizontal && n.DesiredWidth == nil)
}
