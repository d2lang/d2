package d2grid

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/gridspacing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Measure a request and its response together, in either declaration order.
type parallelLinks struct {
	count, labels           int
	allBidirectional        bool
	markerHeight            float64
	labelWidth, labelHeight float64
}

func (p *parallelLinks) add(e *d2graph.Edge) {
	p.count++
	p.allBidirectional = (p.count == 1 || p.allBidirectional) && e.SrcArrow && e.DstArrow
	// The default triangle fits the usual 16px pitch. Only custom
	// paint can increase the distance between parallel centerlines.
	if e.Style.StrokeWidth != nil || e.SrcArrowhead != nil || e.DstArrowhead != nil {
		stroke := e.StrokeWidth()
		src, dst := e.Arrowheads()
		_, sh := src.Dimensions(stroke)
		_, dh := dst.Dimensions(stroke)
		p.markerHeight = max(p.markerHeight, sh, dh, stroke)
	}
	if e.Label.Value != "" {
		p.labels++
		p.labelWidth = max(p.labelWidth, float64(e.LabelDimensions.Width))
		p.labelHeight = max(p.labelHeight, float64(e.LabelDimensions.Height))
	}
}

// A group accepts either direction. Only map keys need the
// canonical ID order, so compare the endpoints directly in searches.
func (p cellPair) connects(e *d2graph.Edge) bool {
	return p.a == e.Src && p.b == e.Dst || p.a == e.Dst && p.b == e.Src
}

func linkPair(a, b *d2graph.Object) cellPair {
	if a.ID > b.ID {
		a, b = b, a
	}
	return cellPair{a, b}
}

// A cell may already be taller or wider than its labels require. Apply
// the minimum before solving proportional tracks, preserving natural fit
// dimensions and keeping unrelated rows and columns at their usual size.
func (gd *gridDiagram) measureLinks(g *d2graph.Graph) {
	if len(g.Edges) < 2 {
		return
	}
	type face struct {
		d2graph.GridArea
		neighbors           int
		minWidth, minHeight float64
	}
	var faces map[*d2graph.Object]*face
	for _, e := range g.Edges {
		a, b := e.Src, e.Dst
		if a == b || a.Parent != g.Root || b.Parent != g.Root {
			continue
		}
		if gd.links == nil {
			gd.links = make(map[cellPair]parallelLinks, len(g.Edges))
		}
		k := linkPair(a, b)
		group := gd.links[k]
		group.add(e)
		gd.links[k] = group
		if group.count == 2 && gd.rows > 0 && gd.columns > 0 {
			if faces == nil {
				faces = make(map[*d2graph.Object]*face)
			}
			faces[a], faces[b] = &face{}, &face{}
		}
	}
	if len(faces) == 0 {
		return
	}
	for i, o := range gd.objects {
		if f := faces[o]; f != nil {
			f.GridArea = gd.area(i)
			// Measure the proportions before any link can grow either axis.
			// Several neighbors can share a cell in any map iteration order.
			kind := strings.ToLower(o.Shape.Value)
			if limit := gridAspectLimit(kind); limit > 0 {
				f.minWidth, f.minHeight = 1/limit, 1/limit
			} else if kind == d2target.ShapeC4Person && o.Width > 0 && o.Height > 0 {
				f.minWidth, f.minHeight = o.Width/o.Height, o.Height/o.Width
			}
		}
	}
	for k := range gd.links {
		if f := faces[k.a]; f != nil {
			f.neighbors++
		}
		if f := faces[k.b]; f != nil {
			f.neighbors++
		}
	}
	for k, p := range gd.links {
		if p.count < 2 {
			continue
		}
		a, b := faces[k.a], faces[k.b]
		busy := a.neighbors > 1 || b.neighbors > 1
		// Bound the contribution to track minima on heavily linked boards.
		count := min(p.count, 6)
		pitch := max(16, p.markerHeight+4)
		var width, height float64
		switch {
		case (a.Column+a.Columns == b.Column || b.Column+b.Columns == a.Column) && a.Row < b.Row+b.Rows && b.Row < a.Row+a.Rows:
			height = gridspacing.Face(true, count, pitch, p.labelHeight)
			if busy {
				height += 2 * pitch
			}
		case (a.Row+a.Rows == b.Row || b.Row+b.Rows == a.Row) && a.Column < b.Column+b.Columns && b.Column < a.Column+a.Columns:
			width = gridspacing.Face(false, count, pitch, p.labelWidth)
			if count > 2 && p.labels > 0 && len(gd.names) > 0 &&
				(k.a.Shape.Value == d2target.ShapePerson || k.b.Shape.Value == d2target.ShapePerson) {
				if busy && gd.frame == nil {
					// A staggered caption can also face a call from a neighboring cell.
					width += 2 * label.PADDING
				} else if !busy && gd.frame != nil {
					// A pair of outside captions may both have to face inward.
					// Head ports occupy the middle five sevenths of the cell.
					width = max(width, 2*(p.labelWidth+3*label.PADDING)*7/5)
				}
			}
			if busy {
				width = max(width, p.labelWidth+24) + 2*pitch + p.labelWidth/2
			}
		// Diagonal cells use distinct ports on the sides bordering the gap.
		case count <= 4 && (a.Row+a.Rows == b.Row || b.Row+b.Rows == a.Row):
			width = float64(count-1)*pitch + 24
		case count <= 4 && (a.Column+a.Columns == b.Column || b.Column+b.Columns == a.Column):
			height = float64(count-1)*pitch + 24
		default:
			continue
		}
		// A taller lane alone cannot make a circle taller. Reserve the other
		// dimension too, or the fitting pass will shrink the usable face again.
		// Fitted cells keep their natural size and can use outside turns.
		if !fittedCell(k.a) && !fittedCell(k.b) {
			k.a.Width = max(k.a.Width, math.Ceil(height*a.minWidth))
			k.a.Height = max(k.a.Height, math.Ceil(width*a.minHeight))
			k.b.Width = max(k.b.Width, math.Ceil(height*b.minWidth))
			k.b.Height = max(k.b.Height, math.Ceil(width*b.minHeight))
		}
		k.a.Width, k.b.Width = max(k.a.Width, width), max(k.b.Width, width)
		k.a.Height, k.b.Height = max(k.a.Height, height), max(k.b.Height, height)
	}
}

// Vertical captions can spill into the space between neighboring
// columns. Find the nearest bars that actually span this row boundary,
// opening only the two gaps beside those bars.
func (gd *gridDiagram) fitBetweenBars(x, y *axisTracks, a, b *d2graph.Object, count int, width float64) {
	if x.spans == nil {
		return
	}
	blocked := x.spans[y.slots[b].track]
	if len(blocked) == 0 {
		return
	}
	u, v := x.pair(a, b)
	start, end := max(u.track, v.track), min(u.last, v.last)
	if start > end {
		return
	}
	cols := gd.mapped.x
	lo, hi := cols[start].start, cols[end].end
	mid := (lo + hi) / 2
	extent := width/2 + 2*label.PADDING
	// When bars enclose both sides or the text projects over half a
	// column on either side, a neighboring wire or loop can force the
	// full label onto one side of the connection.
	if count >= 2 || len(blocked) > 1 || width > 2*(hi-lo) {
		inset := (hi - lo) / 4
		if count > 2 {
			inset = min(12, inset)
		}
		extent = (hi-lo)/2 - inset + width + 4*label.PADDING
	}
	i, _ := slices.BinarySearchFunc(blocked, start, func(run blockedRun, col int) int { return cmp.Compare(run.last, col) })
	if i > 0 {
		col := blocked[i-1].last
		x.extra[col+1] = max(x.extra[col+1], math.Ceil(cols[col].end+extent-mid))
	}
	if i < len(blocked) {
		col := blocked[i].first
		x.extra[col] = max(x.extra[col], math.Ceil(mid+extent-cols[col].start))
	}
}

// The main run between two turns needs room for a caption. Split any
// deficit between the two facing gaps, including when both are the same.
func (t *axisTracks) widenRun(a, b *d2graph.Object, deficit float64) {
	if deficit <= 0 {
		return
	}
	i, j := t.facingGap(a, b), t.facingGap(b, a)
	if i != j {
		deficit /= 2
	}
	t.extra[i] = max(t.extra[i], math.Ceil(deficit))
	t.extra[j] = max(t.extra[j], math.Ceil(deficit))
}

// Separate two to four diagonal links in one unobstructed gutter. Prefer
// horizontal runs so long captions don't set the width of every lane.
func (gd *gridDiagram) spaceParallelDiagonal(a, b *d2graph.Object, e *d2graph.Edge, x, y *axisTracks, col, row int) bool {
	key := linkPair(a, b)
	group := gd.links[key]
	if group.count < 2 || group.count > 4 || !key.connects(e) {
		return false
	}
	n := float64(group.count)
	if row != 0 && x.openBetween(row, a, b) {
		y.makeRoom(row, gd.verticalGap, n*max(28, group.labelHeight+3*label.PADDING)+16)
		y.reserveTurn(row, gd.verticalGap, e.LabelDimensions.Height, e)
		// Curved cells and repeated two-way arrows can use both side
		// ports. Open a seam thinner than the wire and keep flush
		// columns joined.
		narrow := group.allBidirectional && float64(gd.horizontalGap) < e.StrokeWidth()
		if gd.horizontalGap > 0 && (!plainCell(a) || !plainCell(b) || narrow) {
			if col != 0 {
				x.makeRoom(col, gd.horizontalGap, minimumTurnGap(e))
			}
		}
		x.widenRun(a, b, group.labelWidth+24-math.Abs(a.Center().X-b.Center().X))
		return true
	}
	if col != 0 && y.openBetween(col, a, b) {
		x.makeRoom(col, gd.horizontalGap, (n+1)*max(24, group.labelWidth/2+12))
		y.widenRun(a, b, 2*group.labelHeight+28-math.Abs(a.Center().Y-b.Center().Y))
		return true
	}
	return false
}

// Go around the skipped cells on both sides. The outermost row or
// column can use the open perimeter for the larger half of an odd group.
func (group parallelLinks) spaceBypass(a, b *d2graph.Object, along, across *axisTracks, horizontal bool, gap int) {
	first := across.slots[a].track
	low, high := first, first+1
	if high == len(across.extra) {
		low, high = high, low
	}
	span := group.labelWidth
	if horizontal {
		span = group.labelHeight
		if group.labelWidth > 0 {
			// Even a single turn needs room for the whole caption on
			// its middle run. Nested turns use ports one marker apart.
			width := group.labelWidth + 4*label.PADDING
			if group.count > 2 {
				width += 16
			}
			along.widenRun(a, b, width-(b.Center().X-a.Center().X))
		}
	}
	for i, lane := range [...]int{low, high} {
		n := (group.count + 1 - i) / 2
		pitch := max(22, span/2+12)
		if horizontal && n > 1 {
			pitch = max(22, span+14)
		}
		across.makeRoom(lane, gap, float64(n+1)*pitch)
	}
}

// A second pass is only useful for small, flexible grids. Fixed labels,
// nested diagrams and authored tracks keep their original slots.
func (gd *gridDiagram) canSpaceArrows(edges []*d2graph.Edge) bool {
	if len(edges) < 2 || len(edges) > 256 || len(gd.objects) > 256 || gd.fitted ||
		len(gd.widths) > 0 || len(gd.heights) > 0 || gd.rows == 0 || gd.columns == 0 {
		return false
	}
	loop, link := false, false
	for _, e := range edges {
		if !automaticGridRoute(e) {
			return false
		}
		if e.Src == e.Dst {
			loop = true
		} else {
			link = true
		}
	}
	return link && (loop || len(edges) >= 3)
}

func automaticGridRoute(e *d2graph.Edge) bool {
	return e.SrcEdge == nil && e.DstEdge == nil && e.SrcArrowhead == nil && e.DstArrowhead == nil &&
		!e.HasIcon() && len(e.Route) == 0 && e.LabelPosition == nil && e.LabelPercentage == nil && !e.IsCurve && e.Style.StrokeWidth == nil
}

// Count every wire sharing a face, but request space only when two
// arrowheads overlap. A cap bounds both the work and the extra space
// taken by a single busy service.
func (gd *gridDiagram) spaceArrows(edges []*d2graph.Edge) bool {
	const maxLanes = 8
	type face struct {
		cell *d2graph.Object
		side geo.Orientation
	}
	type lanes struct {
		tips          [maxLanes]float64
		count, arrows int
		crowded, loop bool
	}
	_, height := d2target.DefaultArrowhead.Dimensions(edges[0].StrokeWidth())
	arrivals := make(map[face]*lanes)
	crowded := false
	add := func(e *d2graph.Edge, start bool) {
		last := len(e.Route) - 1
		o, tip, bend, arrow := e.Src, e.Route[0], e.Route[1], e.SrcArrow
		if !start {
			o, tip, bend, arrow = e.Dst, e.Route[last], e.Route[last-1], e.DstArrow
		}
		side := bend.GetOrientation(tip)
		if side == geo.NONE || side.IsDiagonal() {
			return
		}
		key := face{o, side}
		group := arrivals[key]
		if group == nil {
			group = &lanes{}
			arrivals[key] = group
		}
		group.count++
		group.loop = group.loop || e.Src == e.Dst
		if !arrow || group.arrows == maxLanes || group.crowded {
			return
		}
		pos := tip.X
		if side.IsHorizontal() {
			pos = tip.Y
		}
		for _, prev := range group.tips[:group.arrows] {
			if math.Abs(prev-pos) < height {
				group.crowded, crowded = true, true
				return
			}
		}
		group.tips[group.arrows] = pos
		group.arrows++
	}
	for _, e := range edges {
		if len(e.Route) < 2 || e.IsCurve {
			continue
		}
		add(e, true)
		add(e, false)
	}
	if !crowded {
		return false
	}

	// Record growth on the first track of each affected span. Prefix
	// sums keep all other spans aligned, including across empty cells.
	rows, cols := gd.occupiedDimensions()
	if gd.mapped != nil {
		rows, cols = gd.rows, gd.columns
	}
	x, y := make([]float64, cols+1), make([]float64, rows+1)
	for i, o := range gd.objects {
		if !plainCell(o) || o.IsContainer() || o.WidthAttr != nil || o.HeightAttr != nil {
			return false
		}
		a := gd.area(i)
		for _, side := range [...]geo.Orientation{geo.Top, geo.Bottom, geo.Left, geo.Right} {
			group := arrivals[face{o, side}]
			if group == nil || !group.crowded || group.count < 3 && !group.loop {
				continue
			}
			need := float64(min(group.count, maxLanes)) * (height + 4)
			if group.loop {
				// A loop uses the quarter point. Leave one marker and
				// a pixel of clearance between it and the center port.
				need = max(need, 4*(height+1))
			}
			if side.IsVertical() {
				x[a.Column+1] = max(x[a.Column+1], need-o.Width)
			} else {
				y[a.Row+1] = max(y[a.Row+1], need-o.Height)
			}
		}
	}
	return gd.adjustTracks(x, y, true)
}

// Add up shifts once for each axis. Growing a track moves its
// far edge too. Opening a gap leaves both adjacent sizes intact.
func (gd *gridDiagram) adjustTracks(x, y []float64, grow bool) bool {
	for _, d := range [][]float64{x, y} {
		for i := 1; i < len(d); i++ {
			d[i] += d[i-1]
		}
	}
	dx, dy := x[len(x)-1], y[len(y)-1]
	if dx == 0 && dy == 0 || gd.width+dx > maxGridExtent || gd.height+dy > maxGridExtent {
		return false
	}
	if gd.mapped != nil {
		gd.shiftMap(x, y, grow)
		return true
	}
	for i, o := range gd.objects {
		a := gd.area(i)
		o.TopLeft.X += x[a.Column]
		o.TopLeft.Y += y[a.Row]
		o.Width += x[a.Column+a.Columns] - x[a.Column]
		o.Height += y[a.Row+a.Rows] - y[a.Row]
	}
	gd.width += dx
	gd.height += dy
	return true
}
