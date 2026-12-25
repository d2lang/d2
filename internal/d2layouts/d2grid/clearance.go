package d2grid

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A track can grow the gutter before it to fit a caption. The previous
// occupied cell on the same line distinguishes an empty run from an obstacle.
type cellSlot struct {
	track, last int
	prev        *d2graph.Object
}

type gutter struct {
	crossing int     // direct connections across the gap
	used     float64 // space already reserved for detours
	parallel float64 // widest horizontal caption sharing a face
	touching float64 // marker clearance only if this gap opens

	// Straight captions can share a lane. A turning link can use
	// either side of the gap, so keep the two largest contenders.
	straight, turn, second float64
	busy                   bool // more than two turns
}

func (g *gutter) facing(extent int) {
	if extent > 0 {
		g.straight = max(g.straight, captionSpace(extent))
	}
}

func captionSpace(extent int) float64 {
	return float64(extent) + 4*label.PADDING
}

type axisTracks struct {
	spans       [][]blockedRun
	throughHole map[cellPair]bool
	slots       map[*d2graph.Object]cellSlot
	extra       []float64
	gutters     []gutter
}

// Each axis needs both occupied ranges. Keep a single copy of
// the two lookups across the grid clearance checks.
//
//go:noinline
func (t *axisTracks) pair(a, b *d2graph.Object) (cellSlot, cellSlot) {
	return t.slots[a], t.slots[b]
}

func (s cellSlot) overlaps(t cellSlot) bool {
	return s.track <= t.last && t.track <= s.last
}

// Use slot indices rather than inferring tracks from shape bounds. A
// spanning cell can cover several gutters, and a fitted shape can occupy
// just part of a track. Only legacy dynamic grids lack fixed slots.
func (gd *gridDiagram) clearanceTracks(slots map[*d2graph.Object]*slotBounds) (x, y axisTracks) {
	if gd.rows == 0 || gd.columns == 0 {
		cells := slices.Clone(gd.objects)
		return indexTracks(cells, true, slots), indexTracks(cells, false, slots)
	}
	rows, cols := gd.rows, gd.columns
	var order []int
	if gd.mapped == nil {
		rows, cols = gd.occupiedDimensions()
	} else {
		order = make([]int, len(gd.objects))
		for i := range order {
			order[i] = i
		}
	}
	axis := func(n, lines int, horizontal bool) axisTracks {
		// A span may start above a cell but to its right. Traverse each
		// axis independently, so the previous cell is always on that side.
		if order != nil {
			xsort.SharedFunc(order, func(i, j int) int {
				a, b := gd.mapped.areas[i], gd.mapped.areas[j]
				if horizontal {
					return cmp.Compare(a.Column, b.Column)
				}
				return cmp.Compare(a.Row, b.Row)
			})
		}
		tracks := axisTracks{
			slots:   make(map[*d2graph.Object]cellSlot, len(gd.objects)),
			extra:   make([]float64, n),
			gutters: make([]gutter, n+1),
		}
		prev := make([]*d2graph.Object, lines)
		for i := range gd.objects {
			if order != nil {
				i = order[i]
			}
			o, a := gd.objects[i], gd.area(i)
			start, span, line, count := a.Column, a.Columns, a.Row, a.Rows
			if !horizontal {
				start, span, line, count = line, count, start, span
			}
			previous := prev[line]
			tracks.slots[o] = cellSlot{start, start + span - 1, previous}
			if count > 1 && tracks.spans == nil {
				tracks.spans = make([][]blockedRun, lines+1)
			}
			for j := line; j < line+count; j++ {
				if j > line {
					// A bar can face another cell across a hole on a later
					// line, even when its first line has a different neighbor.
					if p := prev[j]; p != nil && p != previous && tracks.slots[p].last+1 < start {
						if tracks.throughHole == nil {
							tracks.throughHole = make(map[cellPair]bool)
						}
						tracks.throughHole[cellPair{p, o}] = true
					}
					tracks.spans[j] = append(tracks.spans[j], blockedRun{start, start + span - 1})
				}
				prev[j] = o
			}
		}
		return tracks
	}
	return axis(cols, rows, true), axis(rows, cols, false)
}

// Dynamic grids can be staggered. Only index them when their cells align.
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
		tracks.slots[o] = cellSlot{len(tracks.extra) - 1, len(tracks.extra) - 1, last[line]}
		last[line] = o
	}
	tracks.gutters = make([]gutter, len(tracks.extra)+1)
	return tracks
}

const minimumBendOffset = 32

// Prefer the perimeter. Inside a grid, take the less busy side so a bypass
// avoids the labels of links coming in from the adjoining row or column.
func (t *axisTracks) bypass(line int, thickness, gap float64) float64 {
	before, after := t.gutters[line], t.gutters[line+1]
	last := len(t.extra) - 1
	side := -1.
	if line == last && line > 0 || (line > 0 || last == 0) && (before.crossing > after.crossing ||
		before.crossing == after.crossing && before.used > after.used) {
		side = 1
		line++
	}
	g := &t.gutters[line]
	offset := g.used + minimumBendOffset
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
	offset  float64
	slot    *slotBounds
	outside bool
}

func markerDimensions(head d2target.Arrowhead, stroke float64) (float64, float64) {
	width, height := head.Dimensions(stroke)
	if head == d2target.DiamondArrowhead {
		// Open diamonds are inset by almost another stroke.
		width += stroke
	}
	return width, height
}

func wireDimensions(e *d2graph.Edge) (left, right, shaft float64) {
	stroke := e.StrokeWidth()
	src, dst := e.Arrowheads()
	left, _ = markerDimensions(src, stroke)
	right, _ = markerDimensions(dst, stroke)
	return left, right, max(4, 2*stroke)
}

// Keep both markers and a visible shaft between the painted cell borders.
func minimumLinkGap(e *d2graph.Edge, caption int, centered bool) float64 {
	left, right, shaft := wireDimensions(e)
	a, b := e.EndpointStrokeWidths()
	need := left + right + (a+b)/2 + shaft
	if caption > 0 {
		space := captionSpace(caption)
		if centered {
			// A centered label also needs a visible shaft beyond the marker.
			space += 2 * max(left, right)
		}
		// Even an outside caption can cover a wing. Account for
		// the cell stroke on the same side as each marker.
		reach := math.Ceil(max(left+a/2, right+b/2))
		space = max(space, float64(caption)+2*(label.PADDING+reach+1))
		need = max(need, space)
	}
	return math.Ceil(need)
}

// The labels at both ends of a straight link follow each other in the gap.
func endLabelSpace(e *d2graph.Edge, horizontal bool) (space float64) {
	for _, tip := range [...]*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead} {
		if tip == nil || tip.Label.Value == "" {
			continue
		}
		extent := tip.LabelDimensions.Height
		if horizontal {
			extent = tip.LabelDimensions.Width
		}
		space += float64(extent) + 2*label.PADDING
	}
	return space
}

// A link that turns midway between cells has only half a gap for
// each end. Reserve enough straight wire for the larger marker.
func minimumTurnGap(e *d2graph.Edge) float64 {
	left, right, shaft := wireDimensions(e)
	a, b := e.EndpointStrokeWidths()
	return math.Ceil(2 * (max(left+a/2, right+b/2) + shaft))
}

// At a shared outer face, a lone wire can use a measured outside turn.
// Leave the router in charge when other content can compete for this lane.
func (gd *gridDiagram) canFixTurn(a, b *d2graph.Object, e *d2graph.Edge, horizontal bool) bool {
	if gd.fitted || e.HasIcon() || e.Label.Value != "" {
		return false
	}
	for _, tip := range []*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead} {
		if tip != nil && (tip.Label.Value != "" || tip.Icon != nil) {
			return false
		}
	}
	for _, o := range gd.objects {
		if o.IsContainer() || !plainCell(o) {
			return false
		}
	}
	if horizontal {
		return a.TopLeft.Y == b.TopLeft.Y && a.Height == b.Height
	}
	return a.TopLeft.X == b.TopLeft.X && a.Width == b.Width
}

// A turn must fit each marker before the bend and both wings side by
// side between the cell centers. A fixed turn can grow in either axis.
// Otherwise only offer the router a turn that fits the default gutter.
func outsideTurn(a, b *d2graph.Object, e *d2graph.Edge, horizontal, fixed bool) (offset, gap float64, ok bool) {
	src, dst := e.Arrowheads()
	stroke := e.StrokeWidth()
	left, sh := markerDimensions(src, stroke)
	right, dh := markerDimensions(dst, stroke)
	lw, rw := e.EndpointStrokeWidths()
	end := max(left+lw/2, right+rw/2)
	radius := d2target.BaseConnection().BorderRadius
	if e.Style.BorderRadius != nil {
		radius, _ = strconv.ParseFloat(e.Style.BorderRadius.Value, 64)
	}
	span := (a.Height + b.Height) / 2
	if horizontal {
		span = (a.Width + b.Width) / 2
	}
	if !fixed {
		fits := left == 0 && right == 0 || end+radius <= CONTAINER_PADDING &&
			(left == 0 || right == 0 || span >= (sh+dh)/2+4)
		return 0, 0, fits
	}
	gap = max(0, math.Ceil((max(stroke, sh)+max(stroke, dh))/2+4-span))
	// The renderer caps the radius at half the middle segment. Keep a
	// visible straight section between each marker and the bend.
	radius = min(radius, (span+gap)/2)
	return math.Ceil(max(minimumBendOffset, end+radius+max(4, stroke))), gap, true
}

// CrossLinks remembers which panels a connection joins before their
// contents are extracted. Children holds the resulting local measurements.
type CrossLinks struct {
	links      []crossLink
	Children   map[*d2graph.Graph]*Placement
	approaches map[*d2graph.Object]float64
}

// crossLink associates a nested connection with the two cells it crosses.
// The nested endpoints will be detached by the time we place these cells.
type crossLink struct {
	a, b *d2graph.Object
	edge *d2graph.Edge
	port bool
}

func CollectCrossLinks(ctx context.Context, g *d2graph.Graph) CrossLinks {
	cell := func(o *d2graph.Object) *d2graph.Object {
		for o != nil && o.Parent != g.Root {
			o = o.Parent
		}
		return o
	}
	var links []crossLink
	if ports := portLayout(ctx); ports != nil && len(ports.links) > 0 {
		for _, cell := range g.Root.ChildrenArray {
			links = append(links, ports.links[cell]...)
		}
	}
	for _, e := range g.Edges {
		if e.IsBranch() || e.Src.Parent == g.Root && e.Dst.Parent == g.Root {
			continue
		}
		a, b := cell(e.Src), cell(e.Dst)
		if a != nil && b != nil && a != b {
			links = append(links, crossLink{a: a, b: b, edge: e})
		}
	}
	// Only connections from the same panel converge on the same face.
	// A chain passing through a row has a neighbor on either side.
	var approaches map[*d2graph.Object]float64
	var first map[[2]*d2graph.Object]float64
	for _, link := range links {
		if link.port {
			continue
		}
		for _, pair := range [2][2]*d2graph.Object{{link.edge.Src, link.b}, {link.edge.Dst, link.a}} {
			n := pair[0]
			if n.Parent == g.Root || !n.Parent.IsGridDiagram() || !n.Parent.HasLabel() {
				continue
			}
			if first == nil {
				first = make(map[[2]*d2graph.Object]float64)
			}
			gap := minimumTurnGap(link.edge) + 2*label.PADDING
			if prev := first[pair]; prev > 0 {
				if approaches == nil {
					approaches = make(map[*d2graph.Object]float64)
				}
				approaches[n] = max(approaches[n], prev, gap)
			} else {
				first[pair] = gap
			}
		}
	}
	return CrossLinks{links: links, approaches: approaches}
}

// A group of links converging directly underneath a heading needs
// space to turn onto the top face. The panel can still grow and
// recenter its title, so check the row, not its initial x-coordinate.
func (p *Placement) ReserveTitleGap(parent CrossLinks) {
	if len(parent.approaches) == 0 {
		return
	}
	gd := p.gd
	for _, n := range gd.objects {
		if gap := parent.approaches[n]; gap > n.TopLeft.Y {
			gd.titleGap = max(gd.titleGap, gap-n.TopLeft.Y)
		}
	}
}

// Most grids have only short, unlabeled links. Skip indexing them entirely.
func (gd *gridDiagram) needsClearance(edges []*d2graph.Edge) bool {
	if gd.linkedNames {
		return true
	}
	for _, e := range edges {
		a, b := e.Src, e.Dst
		if a == b {
			continue
		}
		if e.Label.Value != "" || endLabelSpace(e, false) > 0 {
			return true
		}
		// A far-away endpoint can be surrounded on all four sides.
		if gd.rows > 0 && gd.columns > 0 && float64(min(gd.horizontalGap, gd.verticalGap)) < minimumTurnGap(e) {
			return true
		}
		// Facing cells may have different centers when one is a bar.
		dx := max(b.TopLeft.X-a.TopLeft.X-a.Width, a.TopLeft.X-b.TopLeft.X-b.Width)
		dy := max(b.TopLeft.Y-a.TopLeft.Y-a.Height, a.TopLeft.Y-b.TopLeft.Y-b.Height)
		if dx >= 0 && dy >= 0 && (dx > 0 || dy > 0) && min(dx, dy) < minimumTurnGap(e) {
			return true
		}
		if dy < 0 && dx > 0 && (dx > float64(gd.horizontalGap) || dx < minimumLinkGap(e, 0, false)) ||
			dx < 0 && dy > 0 && (dy > float64(gd.verticalGap) || dy < minimumLinkGap(e, 0, false)) {
			return true
		}
	}
	return false
}

// adjacentGap returns the interior boundary shared by two spans.
// Zero is the edge of the grid, so it also signifies no shared gap.
func (axis *axisTracks) adjacentGap(a, b *d2graph.Object) int {
	s, t := axis.pair(a, b)
	if s.track > t.track {
		s, t = t, s
	}
	if s.last+1 == t.track {
		return t.track
	}
	return 0
}

// A connector wrapping onto the next row or column uses that gutter.
// Between diagonal neighbors either gutter can carry a marker, but
// reserve the caption only along the flow. Prefer an open gap over
// splitting cells the author deliberately joined.
func (gd *gridDiagram) spaceDiagonal(a, b *d2graph.Object, e *d2graph.Edge, x, y *axisTracks) {
	if gd.rows == 0 || gd.columns == 0 {
		return // no fixed tracks in a staggered grid
	}
	// Reuse the same two boundaries for parallel links, spanning cells and captions.
	col, row := x.adjacentGap(a, b), y.adjacentGap(a, b)
	if gd.spaceParallelDiagonal(a, b, e, x, y, col, row) {
		return
	}
	// A bar crossing the lane can pin a label between the terminals.
	// Only open the gap on the inside of the rightmost cell.
	if row != 0 && e.Label.Value != "" && gd.mapped != nil && x.spans != nil && len(x.spans[row]) > 0 {
		left, right := x.pair(a, b)
		if left.track > right.track {
			left, right = right, left
		}
		tracks := gd.mapped.x
		available := (tracks[right.last].end - tracks[left.track].start) / 2
		x.extra[right.track] = max(x.extra[right.track], math.Ceil(captionSpace(e.LabelDimensions.Width)-available))
	}
	if gd.spaceEnclosedDiagonal(a, b, e, x, y, col, row) {
		return
	}

	w, h := e.LabelDimensions.Width, e.LabelDimensions.Height
	alongRow := gd.mapped != nil || gd.rowDirected
	// A long diagonal between flush panels can leave the destination
	// completely surrounded. Open just its facing gutter for the caption.
	if row == 0 && col == 0 && e.Label.Value != "" && gd.horizontalGap == 0 && gd.verticalGap == 0 {
		axis, extent := x, w
		if !alongRow {
			axis, extent = y, h
		}
		u, v := axis.pair(a, b)
		i := v.track
		if u.track > i {
			i = v.last + 1
		}
		if i > 0 && i < len(axis.extra) {
			axis.reserveTurn(i, 0, min(extent, h), e)
		}
		return
	}
	if row != 0 && col != 0 {
		across := alongRow
		if (gd.horizontalGap == 0) != (gd.verticalGap == 0) {
			across = gd.verticalGap > 0
		}
		if across {
			w = 0
		} else {
			h = 0
		}
	}
	if row != 0 {
		y.reserveTurn(row, gd.verticalGap, h, e)
	}
	if col != 0 {
		x.reserveTurn(col, gd.horizontalGap, w, e)
	}
}

func (t *axisTracks) reserveTurn(i, gap, extent int, e *d2graph.Edge) {
	if e.Label.Value != "" && extent > 0 {
		g := &t.gutters[i]
		size := captionSpace(extent)
		// A lone turn may use the whole gap. Multiple captions can
		// share the marker clearance at the two outside ends.
		t.makeRoom(i, gap, minimumLinkGap(e, extent, false))
		g.busy = g.second > 0
		g.second = max(g.second, min(size, g.turn))
		g.turn = max(g.turn, size)
	} else if gap == 0 {
		return // touching cells can route around the outside
	}
	t.extra[i] = max(t.extra[i], minimumTurnGap(e)-float64(gap))
}

// A link skipping a panel needs a lane beside the intervening row
// or column. At the perimeter the router can use the open side.
func (t *axisTracks) skipPanel(a, b *d2graph.Object, gap, extent int, e *d2graph.Edge, horizontal bool) {
	s, other := t.pair(a, b)
	i := s.track
	if s.last != i || other.track != i || other.last != i || extent == 0 {
		return
	}
	after := i+1 == len(t.extra) || i > 0 && t.gutters[i].turn > t.gutters[i+1].turn
	// When both ends are nested, favor the side closest to the local
	// endpoints. The router can then reach the caption without a U-turn.
	if e.Src != a && e.Src != b && e.Dst != a && e.Dst != b && e.Src.Box != nil && e.Dst.Box != nil && e.Src.TopLeft != nil && e.Dst.TopLeft != nil {
		p, q := e.Src.Center(), e.Dst.Center()
		if horizontal {
			if p.X+q.X != (a.Width+b.Width)/2 {
				after = p.X+q.X > (a.Width+b.Width)/2
			}
		} else {
			if p.Y+q.Y != (a.Height+b.Height)/2 {
				after = p.Y+q.Y > (a.Height+b.Height)/2
			}
		}
	}
	if after {
		i++
	}
	if i > 0 && i < len(t.extra) {
		t.reserveTurn(i, gap, extent, e)
	}
}

// A tightly packed child grid can leave no path from a service to
// the outside. Open only the nearest gutter. Prefer the facing side
// on ties. A free perimeter or existing padding may suffice already.
func (gd *gridDiagram) reserveExit(x, y *axisTracks, cell, peer, n *d2graph.Object, child *Placement, want float64) {
	if n == cell || !child.CanFill() || n.Box == nil || n.TopLeft == nil || n.Graph == nil || n.Parent == nil || n.Parent.Box == nil || n.Parent != n.Graph.Root {
		return
	}
	// The child still uses local coordinates. The parent may already
	// have enlarged its frame. Fill distributes any surplus across the
	// tracks, including space initially used to center a wide title.
	f := child.gd.frame
	l, t := n.TopLeft.X-f.extraWidth/2, n.TopLeft.Y-f.extraHeight/2
	r, b := n.Parent.Width-n.TopLeft.X-n.Width-f.extraWidth/2, n.Parent.Height-n.TopLeft.Y-n.Height-f.extraHeight/2
	right, top := n.GetModifierElementAdjustments()
	r, t = r-right, t-top
	c, q := x.pair(cell, peer)
	row, z := y.pair(cell, peer)
	type exit struct {
		axis      *axisTracks
		slot, gap int
		inset     float64
		facing    bool
	}
	var best exit
	for _, side := range [...]exit{
		{x, c.track, gd.horizontalGap, l, c.track > q.last},
		{x, c.last + 1, gd.horizontalGap, r, c.last < q.track},
		{y, row.track, gd.verticalGap, t, row.track > z.last},
		{y, row.last + 1, gd.verticalGap, b, row.last < z.track},
	} {
		if side.inset < -1 || side.inset >= want/2 {
			continue
		}
		if best.axis == nil || side.inset < best.inset || side.inset == best.inset && side.facing && !best.facing {
			best = side
		}
	}
	i := best.slot
	if i > 0 && i < len(best.axis.extra) && best.inset+float64(best.gap) < want/2 {
		best.axis.extra[i] = max(best.axis.extra[i], want-float64(best.gap)-best.inset)
	}
}

// Keep the number of lanes bounded even on heavily connected boards.
// A shared horizontal lane needs another level for a third caption. A
// vertical lane can stagger them, but may already contain bypass wires.
func (t *axisTracks) spaceTurns(gap int, horizontal bool) {
	for i := range t.extra {
		g := t.gutters[i]
		if g.turn > 0 {
			need := g.turn + max(g.second, g.straight)
			if horizontal && g.busy {
				need += g.second + 3*label.PADDING
			} else if !horizontal {
				need += g.used
			}
			// A turning wire may run down the middle of a group of
			// requests. Leave a clear half for each of their captions.
			if g.parallel > 0 {
				need = max(need, 2*g.parallel+4*label.PADDING)
			}
			if g.busy && g.straight > 0 {
				// A straight link must also pass between the two turning lanes.
				need += 4 * label.PADDING
			}
			t.extra[i] = max(t.extra[i], need-float64(gap))
		}
	}
}

// Measure from the unmodified positions. A wider gap benefits every row or
// column that crosses it. TALA and custom routers use the new positions but
// keep their own paths. The fallback router also uses the reserved lanes.
func (gd *gridDiagram) withClearance(ctx context.Context, edges []*d2graph.Edge, links CrossLinks) context.Context {
	ports := portLayout(ctx)
	if gd.sharedGaps == nil && len(links.links) == 0 && (ports == nil || len(ports.tabs) == 0) && !gd.needsClearance(edges) {
		return ctx
	}
	for _, o := range gd.objects {
		if o.Width <= 0 || o.Height <= 0 {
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
	cols, rows := gd.clearanceTracks(slots)
	x, y := &cols, &rows
	if x.slots == nil || y.slots == nil {
		return ctx
	}
	if gd.sharedGaps != nil {
		for _, o := range gd.objects {
			if minimum, ok := gd.sharedGaps[o]; ok {
				x.extra[x.slots[o].track] = minimum.dx
				y.extra[y.slots[o].track] = minimum.dy
			}
		}
	}
	gd.spaceNames(x)
	ports.spaceTabs(gd, x, y)
	for _, e := range edges {
		a, b := e.Src, e.Dst
		if a == b {
			continue
		}
		colA, colB := x.pair(a, b)
		rowA, rowB := y.pair(a, b)
		if rowA.overlaps(rowB) {
			x.gutters[max(colA.track, colB.track)].crossing++
		} else if colA.overlaps(colB) {
			y.gutters[max(rowA.track, rowB.track)].crossing++
		}
	}
	isolated := len(edges) == 1 && len(links.links) == 0 && (ports == nil || len(ports.tabs) == 0)
	lanes := make(map[*d2graph.Edge]clearanceLane)
	captions := make(map[*d2graph.Object]float64)
	for _, e := range edges {
		a, b := e.Src, e.Dst
		if a == b || e.SrcEdge != nil || e.DstEdge != nil {
			continue
		}
		along, across, gutterSize := x, y, gd.verticalGap
		extent, thickness := e.LabelDimensions.Width, e.LabelDimensions.Height
		from, to := x.pair(a, b)
		u, v := y.pair(a, b)
		horizontal := u.overlaps(v)
		if !horizontal {
			if !from.overlaps(to) {
				gd.spaceDiagonal(a, b, e, x, y)
				continue
			}
			along, across, gutterSize = y, x, gd.horizontalGap
			extent, thickness = thickness, extent
			from, to, u, v = u, v, from, to
		}
		if from.track > to.track {
			a, b = b, a
			from, to = to, from
			u, v = v, u
		}
		// Reserve room for all facing pairs. Only offer the fallback
		// router a simple path when the endpoints share a centerline.
		group := gd.links[linkPair(a, b)]
		simple := group.count < 2 && !e.HasIcon() &&
			e.SrcArrowhead == nil && e.DstArrowhead == nil && plainCell(a) && plainCell(b) &&
			u.track == v.track && u.last == v.last
		if to.prev == a || from.last+1 == to.track {
			gap := faceDistance(a, b, horizontal)
			// Leave touching cells joined when they have a common
			// outside edge. Interior cells need a gap for the marker.
			if e.Label.Value == "" {
				extent = 0
			}
			if gap <= 0 && extent == 0 && group.count < 2 {
				outside := u.track == v.track && u.last == v.last && (u.track == 0 || u.last+1 == len(across.extra))
				if outside || gd.rows == 0 || gd.columns == 0 {
					i := to.track
					fixed := isolated && gap == 0 && outside && gd.canFixTurn(a, b, e, horizontal)
					offset, space, fits := outsideTurn(a, b, e, horizontal, fixed)
					if fixed {
						// Keep both ports on the same side as the stroke changes.
						// A switch to a straight arrow would move the cells apart
						// by the full length of the markers in a single frame.
						if u.track == 0 {
							offset = -offset
						}
						lanes[e] = clearanceLane{offset: offset, outside: true}
						along.extra[i] = max(along.extra[i], space)
						continue
					}
					// Only a plain face is flush along its full length. A curved
					// or sloped face can offer a short direct path that collapses
					// when centered. Leave room for the shaft and markers instead.
					if fits && plainCell(a) && plainCell(b) {
						// A later connection or a tab can open this gap by less
						// than the space required for an arrowhead.
						g := &along.gutters[i]
						g.touching = max(g.touching, minimumLinkGap(e, 0, false)-gap)
						continue
					}
				}
			}
			along.gutters[to.track].facing(extent)
			need := max(minimumLinkGap(e, extent, !horizontal || !simple), endLabelSpace(e, horizontal))
			if gd.linkedNames {
				need = gd.nameClearance(a, b, horizontal, group.count > 1 && len(edges) > group.count, extent, need)
			}
			if group.count > 1 {
				// Preserve a visible shaft beside the centered text.
				need = max(need, 20)
				if extent > 0 && horizontal {
					need += label.PADDING
					g := &along.gutters[to.track]
					g.parallel = max(g.parallel, float64(extent))
				}
			}
			if extent > 0 && !horizontal {
				half := float64(thickness)/2 + 2*label.PADDING
				if group.count > 1 {
					// Two levels for staggered captions, even with more than two wires.
					need += group.labelHeight + 3*label.PADDING
					w := min(a.Width, b.Width)
					offset := w / 4
					if group.count > 2 {
						offset = w/2 - 12
					}
					half = 0.75*group.labelWidth + offset + 2*label.PADDING
				}
				gd.fitBetweenBars(x, y, a, b, group.count, float64(thickness))
				captions[a] = max(captions[a], half)
			}
			// Fitting a shape again after a perpendicular span grows
			// can consume space we counted on for the markers.
			if m := gd.mapped; m != nil && gd.hasInsetCells && (u.last != u.track || v.last != v.track) {
				tracks := m.x
				if !horizontal {
					tracks = m.y
				}
				opening := tracks[to.track].start - tracks[from.last].end
				if opening < gap && opening < need {
					// A caption may take a bypass. Both markers still need room.
					if minimum := minimumLinkGap(e, 0, false); opening < minimum {
						m.gaps = append(m.gaps, spanGap{
							a: a, b: b, horizontal: horizontal,
							before: from.last, after: to.track, minimum: minimum,
						})
					}
				}
			}
			if gap < need {
				i := to.track
				along.extra[i] = max(along.extra[i], need-gap)
				if simple && extent > 0 {
					lanes[e] = clearanceLane{}
				}
			}
			continue
		}
		// Reserve space for a possible straight caption through the
		// hole. The router can still choose either bypass below.
		if extent > 0 && along.throughHole[cellPair{a, b}] {
			gap := faceDistance(a, b, horizontal)
			i := to.track
			along.extra[i] = max(along.extra[i], minimumLinkGap(e, extent, true)-gap)
		}
		// A shared row does not guarantee both gutters are usable.
		// A spanning cell may close one or both of them.
		line := u.track
		if horizontal && extent > 0 && along.flanked(line) && sameTrack(u, v) {
			// Bars on both sides can trap even a single caption.
			along.widenRun(a, b, captionSpace(extent)-(b.Center().X-a.Center().X))
		}
		if !simple || line != u.last || !along.openBetween(line, a, b) || !along.openBetween(line+1, a, b) {
			if gd.rows > 0 && gd.columns > 0 {
				gd.spaceSkippedCells(a, b, e, along, across, horizontal)
			}
			continue
		}
		offset := across.bypass(line, float64(thickness), float64(gutterSize))
		lanes[e] = clearanceLane{offset: offset, slot: slots[e.Src]}
	}
	// Route cross-panel links only after restoring both nested graphs.
	// Reserve clearance now so spans and unrelated rows share the same
	// boundaries. Skip detached near shapes. Ports already have their own clearances.
	for _, link := range links.links {
		a, b, e := link.a, link.b, link.edge
		if _, ok := x.slots[a]; !ok {
			continue
		}
		if _, ok := x.slots[b]; !ok {
			continue
		}
		if !link.port && gd.rows > 0 && gd.columns > 0 {
			want := minimumTurnGap(e)
			gd.reserveExit(x, y, a, b, e.Src, links.Children[e.Src.Graph], want)
			gd.reserveExit(x, y, b, a, e.Dst, links.Children[e.Dst.Graph], want)
		}
		axis, extent := x, e.LabelDimensions.Width
		from, to := x.pair(a, b)
		u, v := y.pair(a, b)
		horizontal := u.overlaps(v)
		if !horizontal {
			if !from.overlaps(to) {
				if !link.port {
					gd.spaceDiagonal(a, b, e, x, y)
				}
				continue
			}
			axis, extent = y, e.LabelDimensions.Height
			from, to = u, v
		}
		if from.track > to.track {
			a, b = b, a
			from, to = to, from
		}
		i := to.track
		leaf := !link.port && gd.mapped != nil && (e.Src == a || e.Src == b || e.Dst == a || e.Dst == b)
		if from.last+1 != i && (to.prev != a || leaf) {
			if leaf {
				across := y
				if !horizontal {
					across = x
				}
				gd.spaceSkippedCells(a, b, e, axis, across, horizontal)
			} else if e.Label.Value != "" && !link.port {
				if horizontal {
					y.skipPanel(a, b, gd.verticalGap, e.LabelDimensions.Height, e, false)
				} else {
					x.skipPanel(a, b, gd.horizontalGap, e.LabelDimensions.Width, e, true)
				}
			}
			continue
		}
		gap := b.TopLeft.X - a.TopLeft.X - a.Width
		if !horizontal {
			gap = b.TopLeft.Y - a.TopLeft.Y - a.Height
			if e.Label.Value != "" {
				captions[a] = max(captions[a], float64(e.LabelDimensions.Width)/2+2*label.PADDING)
			}
		}
		// A nested endpoint can turn immediately outside its panel.
		// Preserve deliberately touching frames without a caption.
		need := minimumLinkGap(e, extent, !horizontal || link.port)
		if !link.port {
			if e.Label.Value == "" {
				if gap <= 0 {
					continue
				}
				need = minimumTurnGap(e)
			} else {
				axis.gutters[i].facing(extent)
			}
		}
		if link.port {
			left, right := ports.tabs[a], ports.tabs[b]
			if horizontal {
				need += math.Ceil(left.Right + right.Left)
			} else {
				need += math.Ceil(left.Bottom + right.Top)
			}
		}
		axis.extra[i] = max(axis.extra[i], need-gap)
	}
	x.spaceTurns(gd.horizontalGap, false)
	y.spaceTurns(gd.verticalGap, true)
	// Long captions centered on adjacent vertical links also need enough
	// horizontal space between their centers.
	for o, half := range captions {
		slot := x.slots[o]
		if other := captions[slot.prev]; other > 0 {
			gap := o.Center().X - slot.prev.Center().X
			x.extra[slot.track] = max(x.extra[slot.track], half+other-gap)
		}
	}
	for _, t := range [...]*axisTracks{x, y} {
		shifts := t.extra
		for i := 1; i < len(shifts); i++ {
			if shifts[i] > 0 {
				shifts[i] = max(shifts[i], t.gutters[i].touching)
			}
			shifts[i] += shifts[i-1]
		}
	}
	dw, dh := x.extra[len(x.extra)-1], y.extra[len(y.extra)-1]
	if dw > 0 || dh > 0 {
		if gd.mapped != nil {
			gd.shiftMap(x.extra, y.extra, false)
		} else {
			for _, o := range gd.objects {
				dx, dy := x.extra[x.slots[o].track], y.extra[y.slots[o].track]
				if dx != 0 || dy != 0 {
					o.MoveWithDescendants(dx, dy)
				}
			}
			gd.width += dw
			gd.height += dh
		}
	}
	if len(lanes) == 0 {
		return ctx
	}
	if gd.frame != nil {
		gd.frame.lanes = lanes
	}
	return context.WithValue(ctx, clearanceKey{}, lanes)
}

// A zero offset is a straight connection with a widened caption gap. Signed
// offsets place the bend and its caption on the same side of the cell.
func routeWithClearance(e *d2graph.Edge, lane clearanceLane) {
	path, pos := clearancePath(e, lane)
	e.Route, e.IsCurve = path, false
	if e.Label.Value != "" {
		e.LabelPosition = new(pos.String())
		e.LabelPercentage = nil
	}
}

func clearancePath(e *d2graph.Edge, lane clearanceLane) ([]*geo.Point, label.Position) {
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
	return path[start : end+1], pos
}
