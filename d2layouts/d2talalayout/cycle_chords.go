package d2talalayout

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// Distance back from the tip at which a marker reaches full width.
// A box-shaped marker needs the full width at its front edge.
func cycleShoulder(head d2target.Arrowhead, w, stroke float64) float64 {
	switch head {
	case d2target.TriangleArrowhead, d2target.ArrowArrowhead:
		return w
	case d2target.UnfilledTriangleArrowhead, d2target.LineArrowhead:
		return max(0, w-stroke)
	case d2target.FilledDiamondArrowhead, d2target.DiamondArrowhead, d2target.CircleArrowhead, d2target.FilledCircleArrowhead:
		return max(0, (w-stroke)/2)
	}
	return 0
}

func (m *cycleMember) reserveMarker(head d2target.Arrowhead, sw float64) {
	w, h := head.Dimensions(sw)
	d := cycleShoulder(head, w, sw)
	if m.rimWidth == 0 || d < m.setback {
		m.setback = d
	}
	m.rimWidth = max(m.rimWidth, h, sw)
}

// Divide the inward-facing half of a peer between its chords. Spokes
// split the interval at zero. A diameter around a hub departs on
// opposite sides of zero at its two ends. Keep a straight chord's
// direction where possible and move only crowded contacts.
func (r *cycleRing) reserveChords(m *cycleMember) {
	n := len(r.rim)
	xsort.Ordered(m.chords)
	m.bearings = make([]float64, len(m.chords))
	const limit = math.Pi/2 - .15
	// A diameter bends around a center even if this peer has no
	// spoke. Keep the detour in its own sector alongside other chords.
	mid, found := slices.BinarySearch(m.chords, (n+1)/2)
	diameter := found && n%2 == 0 && r.hub != nil
	split := m.spokeWidth > 0 || diameter && len(m.chords) > 1
	capacity := 2 * limit / float64(len(m.chords)+1)
	if split {
		if diameter && diameterSide(m.index, n) < 0 {
			mid++
		}
		capacity = limit / float64(max(mid, len(m.chords)-mid)+1)
	}
	width := max(m.rimWidth, m.spokeTip) + 2
	m.chordTip = max(0, width/(2*math.Sin(capacity/2))-m.setback)
	m.grow(2 * m.chordTip)
	dist := max(m.chordTip, min(m.proxy.Width, m.proxy.Height)/2) + m.setback
	pitch := min(capacity, 2*math.Asin(min(1, width/(2*dist))))
	spread := func(lo, hi int, start, end float64) {
		last := start
		for i := lo; i < hi; i++ {
			ideal := float64(2*m.chords[i]-n) * r.step / 4
			last = min(end-float64(hi-i)*pitch, max(last+pitch, ideal))
			m.bearings[i] = last
		}
	}
	if !split {
		spread(0, len(m.chords), -limit, limit)
	} else {
		spread(0, mid, -limit, 0)
		spread(mid, len(m.chords), 0, limit)
	}
}

// Stagger the diameters so they avoid the hub on different sides.
// A chord seen from its other endpoint has the opposite local sign.
func diameterSide(index, n int) float64 {
	side := 1.
	if index >= n/2 {
		side, index = -side, index-n/2
	}
	if index%2 != 0 {
		side = -side
	}
	return side
}

func (r *cycleRing) chord(p cyclePath, a, b *cycleMember, offset, outer float64, count int) (cyclePath, bool) {
	n := len(r.rim)
	// A chord can cut across the disk, but must not cut across the hub
	// or an unrelated child. Bend around the hub on the nearer side.
	// The standard wire router handles remaining obstructed chords.
	p.room = math.Inf(1)
	if r.hub != nil {
		c := r.hub.node.Center()
		d := (c.X-p.origin.X)*p.axis.Y - (c.Y-p.origin.Y)*p.axis.X
		p.room = math.Abs(d) - r.hub.extent - 8
		// Parallel connections bend by the same amount, to stay apart: by
		// what the one nearest to the hub needs, or if they pass on both
		// sides of it, by the whole clearance.
		near := max(0, math.Abs(d-offset)-outer)
		if gap := r.hub.extent + 18 - near; gap > 0 {
			if math.Abs(d) < 1 {
				d = diameterSide(a.index, n)
			}
			p = p.bend(math.Copysign(gap, d))
		}
	}
	for _, m := range r.rim {
		if m == a || m == b {
			continue
		}
		room := p.distance(*m.node.Center()) - m.extent - 8
		if room < 0 {
			return cyclePath{}, false
		}
		p.room = min(p.room, room)
	}
	if count == 1 {
		for i, m := range [2]*cycleMember{a, b} {
			j := (b.index - a.index + n) % n
			if i == 1 {
				j = n - j
			}
			slot, found := slices.BinarySearch(m.chords, j)
			if !found {
				continue
			}
			ideal := float64(2*j-n) * r.step / 4
			if math.Abs(m.bearings[slot]-ideal) < 1e-6 && m.chordTip <= min(m.node.Width, m.node.Height)/2 {
				continue
			}
			if p.tips == nil {
				p.tips = new([2]cycleTip)
			}
			sn, cs := math.Sincos(m.angle + math.Pi + m.bearings[slot])
			p.tips[i] = cycleTip{axis: geo.Point{X: cs, Y: sn}, min: m.chordTip}
		}
	}
	return p, true
}
