package d2talalayout

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// Project the center of an attached node onto a straight host.
func junctionGuide(b d2ports.BranchGeometry) *geo.Point {
	if b.Edge.SrcEdge == nil {
		return b.Edge.Src.Center()
	}
	if b.Edge.DstEdge == nil {
		return b.Edge.Dst.Center()
	}
	return junctionBridge(b)
}

// A host can turn out of a port or around an obstacle. Pick its
// longest straight run, skipping the short chords of rounded corners.
// This keeps the search linear in path length instead of trying every
// pair of runs on the two hosts.
func junctionRun(points []geo.Point) []geo.Point {
	if len(points) <= 2 {
		return points
	}
	var run []geo.Point
	var longest float64
	for i, b := range points[1:] {
		a := points[i]
		if a.X != b.X && a.Y != b.Y {
			continue
		}
		if d := math.Abs(a.X-b.X) + math.Abs(a.Y-b.Y); d > longest {
			run, longest = points[i:i+2], d
		}
	}
	return run
}

// For parallel runs the two tap positions have one degree of freedom.
// Subtract the shadows of intervening obstacles along that axis, then
// choose a common coordinate with room for the branch and its caption.
func junctionBridge(b d2ports.BranchGeometry) *geo.Point {
	a, z := junctionRun(b.Source.Points), junctionRun(b.Target.Points)
	if len(a) != 2 || len(z) != 2 {
		return nil
	}
	horizontal := a[0].Y == a[1].Y
	axes := func(p geo.Point) (float64, float64) {
		if horizontal {
			return p.X, p.Y
		}
		return p.Y, p.X
	}
	x, y := axes(a[0])
	u, v := axes(a[1])
	j, k := axes(z[0])
	l, m := axes(z[1])
	if y != v || k != m || math.Abs(y-k) < 42 {
		return nil
	}
	edge := b.Edge
	limits := func(start, end float64, h *d2graph.Edge) (float64, float64) {
		a, b := h.Arrowheads()
		first, _ := a.Dimensions(h.StrokeWidth())
		last, _ := b.Dimensions(h.StrokeWidth())
		if start > end {
			start, end = end, start
			first, last = last, first
		}
		return start + first + 14, end - last - 14
	}
	lo, hi := limits(x, u, edge.SrcEdge)
	left, right := limits(j, l, edge.DstEdge)
	lo, hi = max(lo, left), min(hi, right)
	if lo > hi {
		return nil
	}
	near, far := min(y, k), max(y, k)
	caption, depth := edge.LabelDimensions.Width, edge.LabelDimensions.Height
	if !horizontal {
		caption, depth = depth, caption
	}
	if far-near < float64(depth)+24 {
		return nil
	}
	// Track the clearances needed for other junctions as well as wires.
	var blocks [][2]float64
	block := func(a, b, c, d, pad float64) {
		if min(b, d) > far+10 || max(b, d) < near-10 {
			return
		}
		low, high := min(a, c)-pad, max(a, c)+pad
		if low > hi+float64(caption) || high < lo-float64(caption) {
			return
		}
		blocks = append(blocks, [2]float64{low, high})
	}
	for _, o := range b.Obstacles {
		x, y := axes(*o.TopLeft)
		w, h := o.Width, o.Height
		if !horizontal {
			w, h = h, w
		}
		block(x, y, x+w, y+h, 14)
	}
	for _, line := range b.Lines {
		if len(line) < 2 {
			continue
		}
		for i, p := range line[1:] {
			// Keep the other runs of either host as obstacles.
			if line[i] == &a[0] || line[i] == &z[0] {
				continue
			}
			x, y := axes(*line[i])
			u, v := axes(*p)
			block(x, y, u, v, 28)
		}
	}
	xsort.SharedFunc(blocks, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	ax, _ := axes(b.From)
	zx, _ := axes(b.To)
	// The slot order follows the written source. Opposite spellings
	// otherwise put every slot pair at the midpoint of their overlap.
	if (x > u) != (j > l) {
		if x > u {
			ax = x + u - ax
		} else {
			zx = j + l - zx
		}
	}
	target := (ax + zx) / 2
	best, cost := 0., math.Inf(1)
	consider := func(start, end float64) {
		low, high := max(lo, start), min(hi, end)
		if low > high {
			return
		}
		// Prefer the nearest clear lane. Pull away from an obstacle edge
		// if the unobstructed interval is wide enough.
		want := float64(caption)
		for i, seg := range [][2]float64{
			{max(low, start+want), min(high, end-want)},
			{low, min(high, end-want)},
			{max(low, start+want), high},
			{low, high},
		} {
			if seg[0] > seg[1] {
				continue
			}
			inset := min(20., (seg[1]-seg[0])/3)
			mid := max(seg[0]+inset, min(seg[1]-inset, target))
			d := math.Abs(mid - target)
			if i == 3 {
				// The obstacle may be near the end of the branch, well
				// outside the caption. Verify this last choice after labeling.
				d += hi - lo + 72
			} else if i != 0 {
				d += 36
			}
			if d < cost {
				best, cost = mid, d
			}
		}
	}
	prev := math.Inf(-1)
	for _, obs := range blocks {
		consider(prev, obs[0])
		prev = max(prev, obs[1])
	}
	consider(prev, math.Inf(1))
	if math.IsInf(cost, 1) {
		return nil
	}
	x, y = axes(geo.Point{X: best, Y: (near + far) / 2})
	return geo.NewPoint(x, y)
}
