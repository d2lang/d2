package routing

import (
	"math"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// Allocate simple face intervals jointly across an inter-rank channel.
// Uncommitted ports may slide to either side as long as all arrowhead pitches
// still fit. An already-straight route keeps its position.
func alignNestedPorts(tracks []*nestedTrack, guard *routeWorkGuard) error {
	type slot struct {
		p      *float64
		lo, hi float64
		fixed  bool
	}
	type row struct {
		list   []*slot
		span   float64
		pitch  float64
		margin float64
		marked bool
	}
	type pair struct {
		from, to *slot
		rows     [2]*row
		distance float64
	}
	ordered := make([]pair, len(tracks))
	var rows []*row
	for side := 0; side < 2; side++ {
		owners := map[*layoutgraph.Node]*row{}
		for i, t := range tracks {
			n, port := t.from, &t.fromPort.Y
			if side == 1 {
				n, port = t.to, &t.toPort.Y
			}
			faceLo, faceHi := t.face(n, side == 0, 0).Y, t.face(n, side == 0, 1).Y
			s := &slot{p: port, lo: faceLo, hi: faceHi}
			if t.fromPort.Y == t.toPort.Y {
				s.fixed = true
				s.lo = *port
				s.hi = *port
			}
			rr := owners[n]
			if rr == nil {
				rr = &row{span: faceHi - faceLo, pitch: fanMarkerPitch, margin: nestedCornerInset}
				owners[n] = rr
				rows = append(rows, rr)
			}
			if t.edge.HasArrowTo(n) {
				rr.marked = true
			}
			rr.list = append(rr.list, s)
			ordered[i].rows[side] = rr
			if side == 0 {
				ordered[i].from = s
			} else {
				ordered[i].to = s
				ordered[i].distance = math.Abs(t.fromPort.Y - t.toPort.Y)
			}
		}
		for _, r := range owners {
			sort.SliceStable(r.list, func(i, j int) bool { return *r.list[i].p < *r.list[j].p })
			if room := r.span / float64(len(r.list)+1); room < fanMarkerPitch {
				// On a short or crowded face, half a pitch at the corners will do.
				// Source tails have no arrowheads, so half a pitch between them will
				// do too. With less room than that, they also come nearer the corners.
				r.margin = fanMarkerPitch / 2
				if !r.marked {
					r.pitch = fanMarkerPitch / 2
					if room < r.pitch {
						r.margin = layoutgraph.MinPortClearance / 4
					}
				}
			}
			for _, s := range r.list {
				if !s.fixed {
					margin := faceCornerMargin(s.hi-s.lo, r.margin)
					s.lo += margin
					s.hi -= margin
				}
			}
		}
	}
	tighten := func(r *row) bool {
		for i := 1; i < len(r.list); i++ {
			r.list[i].lo = max(r.list[i].lo, r.list[i-1].lo+r.pitch)
		}
		for i := len(r.list) - 2; i >= 0; i-- {
			r.list[i].hi = min(r.list[i].hi, r.list[i+1].hi-r.pitch)
		}
		for _, s := range r.list {
			if s.lo > s.hi {
				return false
			}
		}
		return true
	}
	for _, r := range rows {
		if !tighten(r) {
			return nil
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].distance < ordered[j].distance })
	changed := false
	for _, p := range ordered {
		if p.from.fixed {
			continue
		}
		if err := guard.add(uint64(len(p.rows[0].list) + len(p.rows[1].list))); err != nil {
			return err
		}
		lo, hi := max(p.from.lo, p.to.lo), min(p.from.hi, p.to.hi)
		if lo > hi {
			continue
		}
		val := max(lo, min(hi, (*p.from.p+*p.to.p)/2))
		p.from.lo, p.from.hi, p.to.lo, p.to.hi = val, val, val, val
		tighten(p.rows[0])
		tighten(p.rows[1])
		changed = true
	}
	if changed {
		for _, r := range rows {
			previous := math.Inf(-1)
			for _, s := range r.list {
				*s.p = max(s.lo, previous+r.pitch, min(*s.p, s.hi))
				previous = *s.p
			}
		}
	}
	return nil
}
