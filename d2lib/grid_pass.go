package d2lib

import (
	"maps"
	"math"
	"math/bits"
	"sort"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A mixed reorder may run a cell through a stationary neighbor. During
// the exit, collect surviving cells into parallel lanes. Slide along those
// lanes and fan out to the new slots as the newcomers arrive.
type gridPass struct {
	lane, scale float64
	vertical    bool
}

func (m *gridMotion) planPasses(old, next map[string]*gridNode, from, to *d2target.Diagram) {
	if !m.moves || !m.hasEnter || !m.hasExit || len(to.TweenFrames) != 0 {
		return
	}
	before, after := gridBandGroups(old), gridBandGroups(next)
	// Connected cells must stay on the clock used for their edge routes.
	exclude := func(board *d2target.Diagram, nodes map[string]*gridNode) {
		for _, c := range board.Connections {
			for _, id := range []string{c.Src, c.Dst} {
				if n := nodes[id]; n != nil && n.gridCell {
					delete(before, gridParentID(n))
				}
			}
		}
	}
	exclude(from, old)
	exclude(to, next)
	for id, a := range before {
		b := after[id]
		// One bit per survivor bounds both the pairwise work and storage.
		if len(b) == 0 || max(len(a), len(b)) > 64 || m.items[id] != nil {
			continue
		}
		m.planPass(a, b, old, next)
	}
}

func (m *gridMotion) planPass(a, b []*gridNode, old, next map[string]*gridNode) {
	// Require the same grid footprint and uniform, self-contained cells.
	// Reflows, folds and bands already have their own motion.
	w, h := a[0].shape.Width, a[0].shape.Height
	var bounds [2]struct{ min, max geo.Point }
	var survivors, members []*gridMotionItem
	var anchors []*d2target.Shape
	var stroke float64
	for i, nodes := range [][]*gridNode{a, b} {
		other := next
		if i == 1 {
			other = old
		}
		p := nodes[0].shape.RenderedPosition()
		box := &bounds[i]
		box.min, box.max = p, p
		for _, n := range nodes {
			s := n.shape
			if s.Width != w || s.Height != h || len(n.children) != 0 || m.bands[s.ID] != gridBandNone ||
				s.Type != d2target.ShapeRectangle || s.Icon != nil || s.Language != "" || s.ThreeDee || s.Multiple || s.Shadow || s.Opacity == 0 ||
				(s.Label != "" && s.LabelPosition != label.InsideMiddleCenter.String()) {
				return
			}
			peer := other[s.ID]
			it := m.items[s.ID]
			switch {
			case peer == nil:
				if it == nil {
					return
				}
				members = append(members, it)
			case !peer.gridCell || gridParentID(peer) != gridParentID(n):
				return
			case i == 0:
				if it == nil {
					// The normal shuffle does not need an item for a fixed cell.
					it = &gridMotionItem{from: s, to: peer.shape}
					anchors = append(anchors, s)
				}
				survivors = append(survivors, it)
			}
			stroke = max(stroke, s.StrokeWidth)
			p = s.RenderedPosition()
			box.min.X, box.min.Y = min(box.min.X, p.X), min(box.min.Y, p.Y)
			box.max.X, box.max.Y = max(box.max.X, p.X), max(box.max.Y, p.Y)
		}
	}
	if bounds[0] != bounds[1] || w <= 0 || h <= 0 {
		return
	}
	if len(survivors) == len(a) || len(survivors) == len(b) || len(anchors) == 0 || !gridPassBlocked(survivors, anchors) {
		return
	}
	// Prefer the axis that keeps the text largest. Ties favor horizontal
	// travel, independent of declaration order and playback direction.
	lanes, scale := gridPassLanes(survivors, members, stroke, false)
	if other, s := gridPassLanes(survivors, members, stroke, true); s > scale {
		lanes = other
	}
	if lanes == nil {
		return
	}
	if m.passes == nil {
		m.passes = lanes
	} else {
		maps.Copy(m.passes, lanes)
	}
	for _, it := range survivors {
		m.items[it.to.ID] = it
	}
}

// Expand a stationary cell by the moving cell's half-extents and test
// its centerline. Merely brushing a neighboring row is fine.
func gridPassBlocked(cells []*gridMotionItem, anchors []*d2target.Shape) bool {
	for _, s := range cells {
		if sameSlot(s.from, s.to) {
			continue
		}
		a, b := gridEdgeCenter(s.from), gridEdgeCenter(s.to)
		for _, anchor := range anchors {
			c := gridEdgeCenter(anchor)
			w, h := float64(anchor.Width), float64(anchor.Height)
			box := geo.NewBox(geo.NewPoint(c.X-w, c.Y-h), w*2, h*2)
			if box.Intersects(geo.Segment{Start: &a, End: &b}, -1) {
				return true
			}
		}
	}
	return false
}

func gridPassLanes(items, members []*gridMotionItem, stroke float64, vertical bool) (map[string]gridPass, float64) {
	axis := func(s *d2target.Shape) geo.Point {
		p := gridEdgeCenter(s)
		if vertical {
			p.X, p.Y = p.Y, p.X
		}
		return p
	}
	w, h := float64(items[0].to.Width), float64(items[0].to.Height)
	if vertical {
		w, h = h, w
	}
	// Start near each cell's average row. Break ties symmetrically
	// so exchanging the boards retraces the same path.
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if v := (axis(a.from).Y + axis(a.to).Y) - (axis(b.from).Y + axis(b.to).Y); v != 0 {
			return v < 0
		}
		if v := (axis(a.from).X + axis(a.to).X) - (axis(b.from).X + axis(b.to).X); v != 0 {
			return v < 0
		}
		return a.from.ID < b.from.ID
	})
	lo, hi := math.Inf(1), math.Inf(-1)
	// If two starting or ending slots share a column, the lower one
	// must have the lower lane. A crossing during the slide only requires
	// different lanes. Keep the two constraints separate.
	type lane struct {
		above, conflicts uint64
		index            int
	}
	rows := make([]lane, len(items))
	for i, s := range items {
		a, b := axis(s.from), axis(s.to)
		lo = min(lo, a.Y, b.Y)
		hi = max(hi, a.Y, b.Y)
		for j, t := range items[:i] {
			c, d := axis(t.from), axis(t.to)
			start, end := a.X-c.X, b.X-d.X
			if math.Abs(start) < w && a.Y > c.Y || math.Abs(end) < w && b.Y > d.Y {
				rows[i].above |= 1 << j
			}
			if math.Abs(start) < w && a.Y < c.Y || math.Abs(end) < w && b.Y < d.Y {
				rows[j].above |= 1 << i
			}
			// The relative displacement during the slide interpolates
			// monotonically between these two signed distances.
			if min(start, end) < w && max(start, end) > -w {
				rows[i].conflicts |= 1 << j
				rows[j].conflicts |= 1 << i
			}
		}
	}
	// Pack one row at a time, in the deterministic order above.
	var done uint64
	count := 0
	for bits.OnesCount64(done) < len(rows) {
		var row uint64
		for i, r := range rows {
			if done&(1<<i) == 0 && r.above&^done == 0 && r.conflicts&row == 0 {
				rows[i].index = count
				row |= 1 << i
			}
		}
		if row == 0 { // The column constraints form a cycle on this axis.
			return nil, 0
		}
		done |= row
		count++
	}
	pitch := (hi - lo + h) / float64(count)
	// Leave room for the painted strokes and integer size rounding.
	scale := min(1, (pitch-2)/(h+stroke))
	// Keep the ordinary slide when the labels would shrink too far.
	if scale < .45 {
		return nil, 0
	}
	// Entering and leaving cells contract to their slot centers. Make
	// sure no traveler passes through one before it has disappeared.
	center := func(i int) float64 { return lo - h/2 + pitch*(float64(rows[i].index)+.5) }
	for _, s := range members {
		for i, it := range items {
			fixed, traveler := s.from, it.from
			if fixed == nil {
				fixed, traveler = s.to, it.to
			}
			a, b := axis(fixed), axis(traveler)
			if math.Abs(a.X-b.X) < w && (center(i)-a.Y)*math.Copysign(1, b.Y-a.Y) < scale*(h+stroke)/2+1 {
				return nil, 0
			}
		}
	}
	result := make(map[string]gridPass, len(items)+len(members))
	for _, it := range members {
		cell := it.from
		if cell == nil {
			cell = it.to
		}
		result[cell.ID] = gridPass{}
	}
	for i, s := range items {
		result[s.to.ID] = gridPass{center(i), scale, vertical}
	}
	return result, scale
}

// Each leg uses the same easing, including the shrinking or growing
// cells in an occupied column. A clear start and finish therefore keep
// the entire leg clear.
const gridPassGather = 1.0 / 3

func (p gridPass) sample(s *gridMotionItem, shape *d2target.Shape, t float64) {
	a, b := gridEdgeCenter(s.from), gridEdgeCenter(s.to)
	travel := gridEase(gridPhase(t, gridPassGather, 1-gridPassGather))
	slide := geo.Point{X: a.X + (b.X-a.X)*travel, Y: p.lane}
	if p.vertical {
		slide = geo.Point{X: p.lane, Y: a.Y + (b.Y-a.Y)*travel}
	}
	hold := gridEase(min(1, min(t, 1-t)/gridPassGather))
	scale := 1 + (p.scale-1)*hold
	if t > .5 {
		a = b
	}
	center := geo.Point{X: a.X + (slide.X-a.X)*hold, Y: a.Y + (slide.Y-a.Y)*hold}
	scalePassCell(shape, center, scale, 1, t)
}

// Neighboring slots may touch. Round the body inward about its center
// so the integer dimensions never exceed the clearance we planned.
func scalePassCell(shape *d2target.Shape, center geo.Point, scale, opacity, t float64) {
	// Discard floating-point noise from reversing the clock
	// before rounding the body and label to whole pixels.
	scale = math.Round(scale*1e10) / 1e10
	w, h := max(1, int(float64(shape.Width)*scale)), max(1, int(float64(shape.Height)*scale))
	x, y := center.X-float64(w)/2, center.Y-float64(h)/2
	scaleMotionInPlace(shape, scale, opacity)
	shape.Width, shape.Height = w, h
	setMotionPosition(shape, x, y, t > 0 && t < 1)
}
