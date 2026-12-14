package borderplan

import (
	"cmp"
	"iter"
	"math"
	"slices"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// Each side contributes two sweep events along one horizontal or vertical line.
// positive is the direction of the side when tracing a rectangle clockwise.
type tileEvent struct {
	at, pos, cell           int
	vertical, positive, end bool
}

type tileSegment struct {
	from, to d2target.Point
	cell     int
	divider  bool
}

// For disjoint plain rectangles every interval between side endpoints is either
// exposed once, or belongs to two adjoining cells. Trace those exposed intervals
// as continuous contours and paint each interior divider once at its full length.
func planRectRegions(out map[string]ShapeBorderPlan, shapes []d2target.Shape, run []int, wires iter.Seq2[geo.Point, d2target.ConnectionPathCommand]) bool {
	if len(run) < 2 {
		return false
	}
	wireExtents := rectWireExtents(wires)
	events := make([]tileEvent, 0, 8*len(run))
	bounds := make([]tileBounds, len(run))
	for j, i := range run {
		s := &shapes[i]
		if s.Level != shapes[run[0]].Level || !stripCell(s) {
			return false
		}
		x, y := s.Pos.X, s.Pos.Y
		right, bottom := x+s.Width, y+s.Height
		if right <= x || bottom <= y {
			return false
		}
		if wireExtents.overlaps('h', y, x, right) || wireExtents.overlaps('h', bottom, x, right) ||
			wireExtents.overlaps('v', x, y, bottom) || wireExtents.overlaps('v', right, y, bottom) {
			return false
		}
		side := func(vertical, positive bool, at, lo, hi int) {
			e := tileEvent{at: at, pos: lo, cell: j, vertical: vertical, positive: positive}
			events = append(events, e)
			e.pos, e.end = hi, true
			events = append(events, e)
		}
		side(false, true, y, x, right)
		side(false, false, bottom, x, right)
		side(true, false, x, y, bottom)
		side(true, true, right, y, bottom)
		bounds[j] = tileBounds{x, y, right, bottom}
	}
	xsort.SharedFunc(events, func(a, b tileEvent) int {
		if a.vertical != b.vertical {
			if a.vertical {
				return 1
			}
			return -1
		}
		if n := cmp.Compare(a.at, b.at); n != 0 {
			return n
		}
		if n := cmp.Compare(a.pos, b.pos); n != 0 {
			return n
		}
		if a.end != b.end {
			if a.end {
				return -1
			}
			return 1
		}
		return 0
	})
	parent := make([]int, len(run))
	for i := range parent {
		parent[i] = i
	}
	root := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	var segments []tileSegment
	joined := false
	for start := 0; start < len(events); {
		end := start + 1
		first := events[start]
		for end < len(events) && events[end].vertical == first.vertical && events[end].at == first.at {
			end++
		}
		line := events[start:end]
		active := [2]int{-1, -1}
		prev := first.pos
		point := func(p int) d2target.Point {
			if first.vertical {
				return d2target.Point{X: first.at, Y: p}
			}
			return d2target.Point{X: p, Y: first.at}
		}
		for _, e := range line {
			if e.pos != prev && (active[0] >= 0 || active[1] >= 0) {
				seg := tileSegment{from: point(prev), to: point(e.pos), cell: active[1]}
				if active[1] < 0 {
					seg.from, seg.to = seg.to, seg.from
					seg.cell = active[0]
				}
				if active[0] >= 0 && active[1] >= 0 {
					a, b := root(active[0]), root(active[1])
					parent[max(a, b)] = min(a, b)
					seg.divider = true
					joined = true
				}
				segments = append(segments, seg)
			}
			index := 0
			if e.positive {
				index = 1
			}
			if e.end {
				active[index] = -1
			} else {
				// Two same-facing edges overlap only when their interiors overlap.
				if active[index] >= 0 {
					return false
				}
				active[index] = e.cell
			}
			prev = e.pos
		}
		start = end
	}
	if !joined {
		return true // No border segments coincide, even if some fills overlap.
	}

	if tileInteriorsOverlap(bounds) {
		return false
	}
	type region struct {
		bounds          tileBounds
		cells           []int
		edges, dividers []tileSegment
	}
	regions := make(map[int]*region)
	for j := range run {
		key := root(j)
		if regions[key] == nil {
			regions[key] = &region{bounds: bounds[j]}
		}
		regions[key].bounds = regions[key].bounds.union(bounds[j])
		regions[key].cells = append(regions[key].cells, j)
	}
	for _, seg := range segments {
		r := regions[root(seg.cell)]
		if len(r.cells) < 2 {
			continue
		}
		if seg.divider {
			r.dividers = append(r.dividers, seg)
		} else {
			r.edges = append(r.edges, seg)
		}
	}
	// Contiguous paint groups can always retain their mutual order. For an
	// interleaved group, ensure displaced paints cannot reach another group's
	// fills or text even when the components come close at a corner.
	for _, r := range regions {
		if r.cells[len(r.cells)-1]-r.cells[0]+1 != len(r.cells) {
			paintBounds := make([]tileBounds, 0, len(regions))
			pad := int(math.Ceil(shapes[run[0]].StrokeWidth/2)) + 1
			for _, component := range regions {
				b := component.bounds
				expanded := tileBounds{b.left - pad, b.top - pad, b.right + pad, b.bottom + pad}
				if expanded.left > b.left || expanded.top > b.top || expanded.right < b.right || expanded.bottom < b.bottom {
					return false
				}
				paintBounds = append(paintBounds, expanded)
			}
			if tileInteriorsOverlap(paintBounds) {
				return false
			}
			break
		}
	}
	plans := make(map[int]*RectBorderRegion)
	for key, r := range regions {
		if len(r.cells) < 2 {
			continue
		}
		region := tileOutline(r.edges)
		if region == nil {
			return false
		}
		for i := 0; i < len(r.dividers); {
			s := r.dividers[i]
			i++
			vertical := s.from.X == s.to.X
			for i < len(r.dividers) && s.to == r.dividers[i].from && vertical == (r.dividers[i].from.X == r.dividers[i].to.X) {
				s.to = r.dividers[i].to
				i++
			}
			region.Dividers = append(region.Dividers, BorderCut{From: tilePoint(s.from), To: tilePoint(s.to)})
		}
		plans[key] = region
	}
	for key, region := range plans {
		cells := regions[key].cells
		for _, j := range cells {
			out[shapes[run[j]].ID] = ShapeBorderPlan{0: {Path: []svg.PathCommand{}}}
		}
		out[shapes[run[cells[len(cells)-1]]].ID][0] = ShapeBorder{Path: []svg.PathCommand{}, Region: region}
	}
	// All cells were disjoint, including those with no shared sides.
	return true
}

// Prefix counts of active endpoints. Coordinates are compressed; storage and
// sweep time depend on the number of sides, not the size of the drawing.
type tileCounts []int

func (counts tileCounts) add(i, change int) {
	for i++; i < len(counts); i += i & -i {
		counts[i] += change
	}
}
func (counts tileCounts) before(i int) int {
	n := 0
	for ; i > 0; i -= i & -i {
		n += counts[i]
	}
	return n
}

type tileBounds struct{ left, top, right, bottom int }

func (a tileBounds) union(b tileBounds) tileBounds {
	return tileBounds{min(a.left, b.left), min(a.top, b.top), max(a.right, b.right), max(a.bottom, b.bottom)}
}

// At a box's left side the number of active y intervals that begin before
// its bottom minus those that already end at its top counts all overlaps.
// Close before opening at a shared x to allow touching cell boundaries.
func tileInteriorsOverlap(bounds []tileBounds) bool {
	type event struct {
		x, i  int
		close bool
	}
	events := make([]event, 0, 2*len(bounds))
	ys := make([]int, 0, 2*len(bounds))
	for i, b := range bounds {
		events = append(events, event{b.left, i, false}, event{b.right, i, true})
		ys = append(ys, b.top, b.bottom)
	}
	xsort.SharedFunc(events, func(a, b event) int {
		if n := cmp.Compare(a.x, b.x); n != 0 {
			return n
		}
		if a.close == b.close {
			return 0
		}
		if a.close {
			return -1
		}
		return 1
	})
	xsort.Ordered(ys)
	ys = slices.Compact(ys)
	begins, ends := make(tileCounts, len(ys)+1), make(tileCounts, len(ys)+1)
	for _, e := range events {
		b := bounds[e.i]
		lo, _ := slices.BinarySearch(ys, b.top)
		hi, _ := slices.BinarySearch(ys, b.bottom)
		change := -1
		if !e.close {
			if begins.before(hi) > ends.before(lo+1) {
				return true
			}
			change = 1
		}
		begins.add(lo, change)
		ends.add(hi, change)
	}
	return false
}
func tilePoint(p d2target.Point) geo.Point { return geo.Point{X: float64(p.X), Y: float64(p.Y)} }

func tileOutline(edges []tileSegment) *RectBorderRegion {
	// Sort the start points so the serialized path (including hole order)
	// is independent of shape paint order and map iteration.
	xsort.SharedFunc(edges, func(a, b tileSegment) int {
		if n := cmp.Compare(a.from.Y, b.from.Y); n != 0 {
			return n
		}
		return cmp.Compare(a.from.X, b.from.X)
	})
	next := make(map[d2target.Point]d2target.Point, len(edges))
	minX, maxX, minY, maxY := edges[0].from.X, edges[0].from.X, edges[0].from.Y, edges[0].from.Y
	for _, s := range edges {
		if _, exists := next[s.from]; exists {
			return nil
		} // A point contact gives two possible turns.
		next[s.from] = s.to
		minX, maxX = min(minX, s.from.X), max(maxX, s.from.X)
		minY, maxY = min(minY, s.from.Y), max(maxY, s.from.Y)
	}
	region := &RectBorderRegion{X: minX, Y: minY, Width: maxX - minX, Height: maxY - minY}
	if region.Width <= 0 || region.Height <= 0 {
		return nil
	}
	for _, s := range edges {
		if _, ok := next[s.from]; !ok {
			continue
		}
		region.Outline = append(region.Outline, svg.PathCommand{Kind: svg.PathCommandMove, End: tilePoint(s.from)})
		for p := s.from; ; {
			q, ok := next[p]
			if !ok {
				return nil
			}
			delete(next, p)
			if q == s.from {
				break
			}
			r, ok := next[q]
			if !ok {
				return nil
			}
			if (p.X == q.X) != (q.X == r.X) {
				region.Outline = append(region.Outline, svg.PathCommand{Kind: svg.PathCommandLine, End: tilePoint(q)})
			}
			p = q
		}
		region.Outline = append(region.Outline, svg.PathCommand{Kind: svg.PathCommandClose})
	}
	if len(region.Outline) == 5 {
		region.Outline = nil
	} // Preserve native rect corner rasterization.
	return region
}
