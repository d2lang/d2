package d2talalayout

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// A frameSpan limits how much of [lo, hi] can be removed. Only gutters
// grant permission to contract a strip. Every other span can only veto it.
type frameSpan struct {
	lo, hi, room float64
	gutter       bool
}

// frameOffsets finds a single monotone coordinate transform for the entire
// axis. The offset at a track is the total number of pixels removed before it.
// Each span imposes offset[hi] <= offset[lo] + room. If the upper bound
// tightens, clamp the preceding suffix too: this preserves order and can
// only reduce offset differences in spans we have already checked.
func frameOffsets(spans []frameSpan) map[float64]float64 {
	var tracks []float64
	for _, s := range spans {
		tracks = append(tracks, s.lo, s.hi)
	}
	xsort.Ordered(tracks)
	tracks = slices.Compact(tracks)
	start := make(map[float64]int, len(tracks))
	ends := make(map[float64][]frameSpan)
	for _, s := range spans {
		if s.gutter {
			start[s.lo]++
			start[s.hi]--
		}
		if s.lo != s.hi {
			ends[s.hi] = append(ends[s.hi], s)
		}
	}
	offsets := make(map[float64]float64, len(tracks))
	open := 0
	var removed float64
	for i, t := range tracks {
		if open > 0 {
			removed += max(0, math.Floor(t-tracks[i-1]-24))
		}
		for _, s := range ends[t] {
			removed = min(removed, offsets[s.lo]+s.room)
		}
		for j := i - 1; j >= 0 && offsets[tracks[j]] > removed; j-- {
			offsets[tracks[j]] = removed
		}
		offsets[t] = removed
		open += start[t]
	}
	if removed < 10 {
		return nil
	}
	return offsets
}

// Leave authored, nonrectangular and directly connected frames rigid.
// A title needs a header of its own even if its text is very short.
func frameGutters(g *layoutgraph.Graph, n *layoutgraph.Node, axis int, pad float64) (a, b, header, title float64, ok bool) {
	children := g.Containers[n]
	if len(children) == 0 || len(n.Edges) > 0 || n.DesiredWidth != nil || n.DesiredHeight != nil || n.IsInvisible || n.Is3D || n.IsMultiple || n.Icon != nil {
		return
	}
	if s := n.ShapeType(); s != "" && s != shape.SQUARE_TYPE {
		return
	}
	header = pad
	if l := n.Label; l != nil {
		switch l.Position {
		case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight:
		default:
			return
		}
		title = l.Width + 34
		if axis == 1 {
			header = max(pad, l.Height+27)
			title = l.Height + 34
		}
	}
	a, b = math.Inf(1), math.Inf(-1)
	for _, c := range children {
		// The compound layout reserves both axes for protruding decorations.
		// Measuring the child body alone would reclaim part of that space.
		if l := c.Label; l != nil && (l.Position.IsBorder() || l.Position.IsOutside()) {
			return
		}
		if i := c.Icon; i != nil && !c.IsImage() && (i.Position.IsBorder() || i.Position.IsOutside()) {
			return
		}
		box := finishBox(c.TopLeft, c.Width, c.Height)
		a, b = min(a, box[axis]), max(b, box[axis+2])
	}
	box := finishBox(n.TopLeft, n.Width, n.Height)
	left, right := a-box[axis], box[axis+2]-b
	ok = min(left, right) >= 48 && max(left, right) <= 120 && left >= header-5
	if axis == 0 {
		ok = ok && math.Abs(left-right) <= 3
	}
	return
}

func frameAxis(g *layoutgraph.Graph, axis int, pad float64) map[float64]float64 {
	var spans []frameSpan
	add := func(lo, hi, room float64, gutter bool) {
		spans = append(spans, frameSpan{lo, hi, max(0, math.Floor(room)), gutter})
	}
	anyGutter := false
	for _, n := range g.Nodes {
		box := finishBox(n.TopLeft, n.Width, n.Height)
		lo, hi := box[axis], box[axis+2]
		a, b, header, title, ok := frameGutters(g, n, axis, pad)
		if !ok {
			add(lo, hi, 0, false)
			continue
		}
		anyGutter = true
		add(lo, a, a-lo-header, true)
		add(b, hi, hi-b-pad, true)
		add(lo, hi, hi-lo-title, false)
	}
	if !anyGutter {
		return nil
	}
	for _, e := range g.Edges {
		rigid := e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.IsCurve
		for i, p := range e.Points[1:] {
			q := e.Points[i]
			a, b := p.X, q.X
			if axis == 1 {
				a, b = p.Y, q.Y
			}
			room := 0.
			if !rigid && (p.X == q.X || p.Y == q.Y) {
				room = math.Abs(a-b) - max(34, finishMinSegment(e, i+1))
			}
			add(min(a, b), max(a, b), room, false)
		}
	}
	off := frameOffsets(spans)
	if off == nil {
		return nil
	}
	for _, n := range g.Nodes {
		box := finishBox(n.TopLeft, n.Width, n.Height)
		lo, hi := box[axis], box[axis+2]
		if off[lo] == off[hi] {
			continue
		}
		a, b, _, _, ok := frameGutters(g, n, axis, pad)
		if !ok {
			return nil
		}
		// Contract matching gutters together. Vertical symmetry is measured
		// below the header, since the title occupies part of the top inset.
		difference := a - lo - (hi - b)
		tolerance := 7.
		if axis == 1 {
			tolerance = 19
			if n.Label != nil {
				difference -= n.Label.Height
			}
		}
		if math.Abs(difference-(off[a]-off[lo])+(off[hi]-off[b])) > max(tolerance, math.Abs(difference)) {
			return nil
		}
	}
	for _, e := range g.Edges {
		at := func(p *geo.Point) float64 {
			if axis == 1 {
				return p.Y
			}
			return p.X
		}
		if off[at(e.SourcePort())] != off[at(e.From.TopLeft)] || off[at(e.TargetPort())] != off[at(e.To.TopLeft)] {
			return nil
		}
		// Keep a centered fork centered, even if only one side has movable space.
		for i := 1; i+2 < len(e.Points); i++ {
			a, b, c, d := at(e.Points[i-1]), at(e.Points[i]), at(e.Points[i+1]), at(e.Points[i+2])
			if b == c && math.Abs(a+d-2*b) <= 1 && math.Abs(off[a]+off[d]-2*off[b]) > 1 {
				return nil
			}
		}
	}
	return off
}

// Treat each wall as a separate obstacle: measuring against the entire
// rectangle would count every wire inside a frame as an existing collision.
func frameGeometry(g *layoutgraph.Graph) ([]finishRect, int) {
	rs, k := bandGeometry(g)
	for i, n := range g.Nodes {
		if !n.IsContainer() {
			continue
		}
		x, y := n.TopLeft.X, n.TopLeft.Y
		r, b := x+n.Width, y+n.Height
		rs[k+i] = finishRect{x, y, r, y}
		rs = append(rs, finishRect{x, b, r, b}, finishRect{x, y, x, b}, finishRect{r, y, r, b})
	}
	return rs, k + len(g.Nodes)
}

func frameClear(g *layoutgraph.Graph, before []finishRect, k int) bool {
	after, _ := frameGeometry(g)
	end := k
	for _, e := range g.Edges {
		end += len(e.Points) - 1
	}
	// Top walls occupy the frame's original node slot. The other
	// three walls follow the routes in frameGeometry.
	wall := func(i int) bool {
		return i >= end || (i >= k-len(g.Nodes) && i < k && g.Nodes[i-(k-len(g.Nodes))].IsContainer())
	}
	for i := range before {
		// Route pairs already preserve track order and separation.
		start := i + 1
		if i >= k {
			start = max(start, end)
		}
		for j := start; j < len(before); j++ {
			old, next := before[i].gap(before[j]), after[i].gap(after[j])
			// At a perpendicular wire/wall crossing the magnitude of the
			// negative gap is clearance to the closest bend or corner.
			if old < 0 && ((i >= k && i < end && wall(j)) || (j >= k && j < end && wall(i))) {
				old, next = -old, -next
			}
			if next+.01 < min(18, old) {
				return false
			}
		}
	}
	return true
}

// compactFramePadding tries both dimensions, then either one independently.
// All points sharing a coordinate move together, including nested frame walls.
func compactFramePadding(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(g.Nodes) < 2 || !slices.ContainsFunc(g.Nodes, (*layoutgraph.Node).IsContainer) {
		return false, nil
	}
	type point struct {
		p   *geo.Point
		old geo.Point
	}
	var points []point
	save := func(p *geo.Point) { points = append(points, point{p, *p}) }
	// Save exact dimensions: deriving a width from two world coordinates
	// can lose low bits on fractional layouts, even on an unchanged leaf.
	type frameSize struct{ x, y, w, h float64 }
	var boxes []frameSize
	for _, n := range g.Nodes {
		boxes = append(boxes, frameSize{n.TopLeft.X, n.TopLeft.Y, n.Width, n.Height})
		save(n.TopLeft)
	}
	for _, e := range g.Edges {
		for _, p := range e.Points {
			save(p)
		}
	}
	apply := func(x, y map[float64]float64) {
		for i, n := range g.Nodes {
			b := boxes[i]
			n.Width = b.w - (x[b.x+b.w] - x[b.x])
			n.Height = b.h - (y[b.y+b.h] - y[b.y])
		}
		for _, m := range points {
			m.p.X = m.old.X - x[m.old.X]
			m.p.Y = m.old.Y - y[m.old.Y]
		}
	}
	area := g.Area()
	before, k := frameGeometry(g)
	for _, pad := range []float64{34, 42} {
		x, y := frameAxis(g, 0, pad), frameAxis(g, 1, pad)
		for _, pair := range [][2]map[float64]float64{{x, y}, {x, nil}, {nil, y}} {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			if pair[0] == nil && pair[1] == nil {
				continue
			}
			apply(pair[0], pair[1])
			if g.Area() <= .955*area && frameClear(g, before, k) {
				return true, nil
			}
			apply(nil, nil)
			if x == nil || y == nil {
				break
			}
		}
	}
	return false, nil
}
