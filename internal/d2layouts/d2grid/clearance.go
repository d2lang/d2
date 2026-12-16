package d2grid

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A track can grow the gutter before it to fit a caption. The previous
// occupied cell on the same line distinguishes an empty run from an obstacle.
type cellSlot struct {
	track int
	prev  *d2graph.Object
}

type gutter struct {
	crossing int     // direct connections across the gap
	used     float64 // space already reserved for detours
}

type axisTracks struct {
	slots   map[*d2graph.Object]cellSlot
	extra   []float64
	gutters []gutter
}

// Index the actual rectangles, including sparse maps and grids with only one
// dimension specified. Staggered or spanning cells need their own routing.
func indexTracks(cells []*d2graph.Object, horizontal bool, slots map[*d2graph.Object]*slotBounds) axisTracks {
	bounds := func(o *d2graph.Object) (float64, float64, float64) {
		if slots != nil {
			s := slots[o]
			x, y := o.TopLeft.X-s.insetX, o.TopLeft.Y-s.insetY
			if horizontal {
				return x, s.width, y
			}
			return y, s.height, x
		}
		if horizontal {
			return o.TopLeft.X, o.Width, o.TopLeft.Y
		}
		return o.TopLeft.Y, o.Height, o.TopLeft.X
	}
	xsort.SharedFunc(cells, func(a, b *d2graph.Object) int {
		x, _, _ := bounds(a)
		y, _, _ := bounds(b)
		return cmp.Compare(x, y)
	})
	var tracks axisTracks
	tracks.slots = make(map[*d2graph.Object]cellSlot, len(cells))
	last := make(map[float64]*d2graph.Object)
	var start, size float64
	for i, o := range cells {
		x, width, line := bounds(o)
		if i == 0 || x >= start+size {
			start, size = x, width
			tracks.extra = append(tracks.extra, 0)
		} else if x != start || width != size {
			return axisTracks{}
		}
		tracks.slots[o] = cellSlot{len(tracks.extra) - 1, last[line]}
		last[line] = o
	}
	tracks.gutters = make([]gutter, len(tracks.extra)+1)
	return tracks
}

// Prefer the perimeter. Inside a grid, take the less busy side so a bypass
// avoids the labels of links coming in from the adjoining row or column.
func (t axisTracks) bypass(line int, thickness, gap float64) float64 {
	before, after := t.gutters[line], t.gutters[line+1]
	last := len(t.extra) - 1
	side := -1.
	if line == last && line > 0 || (line > 0 || last == 0) && (before.crossing > after.crossing ||
		before.crossing == after.crossing && before.used > after.used) {
		side = 1
		line++
	}
	const bend = 32
	g := &t.gutters[line]
	offset := g.used + bend
	g.used = offset + thickness + 2*label.PADDING
	if line > 0 && line < len(t.extra) {
		t.extra[line] = max(t.extra[line], g.used+label.PADDING-gap)
	}
	return side * offset
}

type clearanceKey struct{}

// Keep a reference to the source slot. A later resize can change the
// distance from a fitted shape to the edge of its row or column.
type clearanceLane struct {
	offset float64
	slot   *slotBounds
}

// Most grids have only short, unlabeled links. Skip indexing them entirely.
func (gd *gridDiagram) needsClearance(edges []*d2graph.Edge) bool {
	for _, e := range edges {
		a, b := e.Src, e.Dst
		if a == b {
			continue
		}
		if e.Label.Value != "" {
			return true
		}
		if a.TopLeft.Y+a.Height/2 == b.TopLeft.Y+b.Height/2 {
			if a.TopLeft.X > b.TopLeft.X {
				a, b = b, a
			}
			if b.TopLeft.X-a.TopLeft.X-a.Width > float64(gd.horizontalGap) {
				return true
			}
		} else if a.TopLeft.X+a.Width/2 == b.TopLeft.X+b.Width/2 {
			if a.TopLeft.Y > b.TopLeft.Y {
				a, b = b, a
			}
			if b.TopLeft.Y-a.TopLeft.Y-a.Height > float64(gd.verticalGap) {
				return true
			}
		}
	}
	return false
}

// Measure from the unmodified positions. A wider gap benefits every row or
// column that crosses it. TALA and custom routers use the new positions but
// keep their own paths. The fallback router also uses the reserved lanes.
func (gd *gridDiagram) withClearance(ctx context.Context, edges []*d2graph.Edge) context.Context {
	if !gd.needsClearance(edges) {
		return ctx
	}
	for _, o := range gd.objects {
		if !plainCell(o) || o.Width <= 0 || o.Height <= 0 {
			return ctx
		}
	}
	// Index the allocated cells when a smaller fitted object is centered
	// inside one. Measure the available caption gap between the actual faces.
	var slots map[*d2graph.Object]*slotBounds
	if gd.fitted {
		slots = make(map[*d2graph.Object]*slotBounds, len(gd.objects))
		for i, o := range gd.objects {
			slots[o] = &gd.slots[i]
		}
	}
	cells := slices.Clone(gd.objects)
	x, y := indexTracks(cells, true, slots), indexTracks(cells, false, slots)
	if x.slots == nil || y.slots == nil {
		return ctx
	}
	count := make(map[cellPair]int, len(edges))
	for _, e := range edges {
		a, b := e.Src, e.Dst
		count[cellPair{a, b}]++
		if y.slots[a].track == y.slots[b].track {
			x.gutters[max(x.slots[a].track, x.slots[b].track)].crossing++
		} else if x.slots[a].track == x.slots[b].track {
			y.gutters[max(y.slots[a].track, y.slots[b].track)].crossing++
		}
	}
	lanes := make(map[*d2graph.Edge]clearanceLane)
	captions := make(map[*d2graph.Object]float64)
	for _, e := range edges {
		a, b := e.Src, e.Dst
		if a == b || count[cellPair{a, b}]+count[cellPair{b, a}] != 1 || e.HasIcon() ||
			e.SrcArrowhead != nil || e.DstArrowhead != nil || e.SrcEdge != nil || e.DstEdge != nil {
			continue
		}
		along, across, gutterSize := x, y, gd.verticalGap
		extent, thickness := e.LabelDimensions.Width, e.LabelDimensions.Height
		horizontal := y.slots[a].track == y.slots[b].track
		if !horizontal {
			if x.slots[a].track != x.slots[b].track {
				continue
			}
			along, across, gutterSize = y, x, gd.horizontalGap
			extent, thickness = thickness, extent
		}
		if along.slots[a].track > along.slots[b].track {
			a, b = b, a
		}
		if along.slots[b].prev == a {
			if e.Label.Value == "" {
				continue
			}
			// Horizontal labels sit above the shaft. A vertical shaft also
			// needs a visible segment on either side of its centered label.
			gap := b.TopLeft.X - a.TopLeft.X - a.Width
			need := float64(extent) + 4*label.PADDING
			if !horizontal {
				gap = b.TopLeft.Y - a.TopLeft.Y - a.Height
				need += 4 * label.PADDING
				captions[a] = float64(e.LabelDimensions.Width)/2 + 2*label.PADDING
			}
			if gap >= need {
				continue
			}
			i := along.slots[b].track
			along.extra[i] = max(along.extra[i], need-gap)
			lanes[e] = clearanceLane{}
			continue
		}
		offset := across.bypass(across.slots[a].track, float64(thickness), float64(gutterSize))
		lanes[e] = clearanceLane{offset, slots[e.Src]}
	}
	// Long captions centered on adjacent vertical links also need enough
	// horizontal space between their centers.
	for o, half := range captions {
		slot := x.slots[o]
		if other := captions[slot.prev]; other > 0 {
			gap := o.Center().X - slot.prev.Center().X
			x.extra[slot.track] = max(x.extra[slot.track], half+other-gap)
		}
	}
	if len(lanes) == 0 && len(captions) < 2 {
		return ctx
	}
	for _, shifts := range [][]float64{x.extra, y.extra} {
		for i := 1; i < len(shifts); i++ {
			shifts[i] += shifts[i-1]
		}
	}
	for _, o := range cells {
		dx, dy := x.extra[x.slots[o].track], y.extra[y.slots[o].track]
		if dx != 0 || dy != 0 {
			o.MoveWithDescendants(dx, dy)
		}
	}
	gd.width += x.extra[len(x.extra)-1]
	gd.height += y.extra[len(y.extra)-1]
	if gd.frame != nil {
		gd.frame.lanes = lanes
	}
	return context.WithValue(ctx, clearanceKey{}, lanes)
}

// A zero offset is a straight connection with a widened caption gap. Signed
// offsets place the bend and its caption on the same side of the cell.
func routeWithClearance(e *d2graph.Edge, lane clearanceLane) {
	offset := lane.offset
	a, b := e.Src.Center(), e.Dst.Center()
	path := []*geo.Point{a, b}
	pos := label.InsideMiddleCenter
	if a.Y == b.Y {
		pos = label.OutsideTopCenter
		if (a.X > b.X) != (offset > 0) {
			pos = label.OutsideBottomCenter
		}
		if offset != 0 {
			if lane.slot != nil {
				offset += math.Copysign(lane.slot.insetY, offset)
			}
			y := e.Src.TopLeft.Y + offset
			if offset > 0 {
				y += e.Src.Height
			}
			path = []*geo.Point{a, geo.NewPoint(a.X, y), geo.NewPoint(b.X, y), b}
		}
	} else if offset != 0 {
		if lane.slot != nil {
			offset += math.Copysign(lane.slot.insetX, offset)
		}
		x := e.Src.TopLeft.X + offset
		if offset > 0 {
			x += e.Src.Width
		}
		path = []*geo.Point{a, geo.NewPoint(x, a.Y), geo.NewPoint(x, b.Y), b}
		pos = label.OutsideTopCenter
		if (a.Y < b.Y) != (offset > 0) {
			pos = label.OutsideBottomCenter
		}
	}
	start, end := e.TraceToShape(path, 0, len(path)-1)
	e.Route, e.IsCurve = path[start:end+1], false
	if e.Label.Value != "" {
		e.LabelPosition = new(pos.String())
		e.LabelPercentage = nil
	}
}
