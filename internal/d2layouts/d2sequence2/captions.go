package sequencediagram

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Keep the row index alongside the painted bounds. If an activation has
// no free side, we must know which captions move when we open a gap.
type captionObstacle struct {
	bounds
	row    int
	slope  float64
	stroke bool // wire or arrowhead
}

// A diagonal wire only occupies the part of its rise within the caption's
// horizontal range. Keep the space above and below that segment available.
func (b captionObstacle) at(box bounds) bounds {
	if b.slope != 0 {
		left, right := max(0, box.minX-b.minX), max(0, b.maxX-box.maxX)
		if b.slope < 0 {
			left, right = right, left
		}
		b.minY += left * math.Abs(b.slope)
		b.maxY -= right * math.Abs(b.slope)
	}
	return b.bounds
}

func captionBounds(o *d2graph.Object, position label.Position) bounds {
	w, h := float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)
	if o.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup || o.Shape.Value == d2target.ShapeSequenceDiagramActorGroup {
		w, _ = groupTitleSize(o)
	}
	p := position.GetPointOnBox(o.Box, label.PADDING, w, h)
	return bounds{p.X, p.Y, p.X + w, p.Y + h}
}

// Bars and events rule out automatic caption positions. Keep each event's
// row as well, so a pinned caption can open space before or after it.
func (d *diagram) captionObstacles(includeTips bool) (obstacles []captionObstacle, fixed []bounds) {
	// A nested bar can widen over its parent's caption without moving
	// to a separate track.
	for _, s := range d.spans {
		fixed = append(fixed, bounds{s.TopLeft.X, s.TopLeft.Y, s.TopLeft.X + s.Width, s.TopLeft.Y + s.Height})
	}
	obstacles = make([]captionObstacle, 0, 2*len(d.timeline)+len(d.groups))
	for i, it := range d.timeline {
		e := it.edge
		if e == nil {
			if d.owner[it.object] != nil && it.object.Shape.Value != "" {
				b := objectBounds(it.object)
				fixed = append(fixed, b)
				obstacles = append(obstacles, captionObstacle{bounds: b, row: i})
			}
			// Delay creating checkpoint copies until layout settles. Reserve each
			// live actor's actual header, leaving the space between them free.
			for _, a := range it.repeats {
				b, above, below := headerBounds(a)
				b.minY, b.maxY = it.y-above, it.y+below
				fixed = append(fixed, b)
				obstacles = append(obstacles, captionObstacle{bounds: b, row: i})
			}
			continue
		}
		var c d2target.Connection
		d.exportMessage(&c, e)
		obstacles = messageObstacles(obstacles, &c, i)
		if includeTips {
			obstacles = arrowheadObstacles(obstacles, &c, i)
		}
	}
	// Frame tabs may cross an activation bar but must not cover its text.
	for _, g := range d.groups {
		if !g.HasLabel() && !g.HasIcon() {
			continue
		}
		i := sort.Search(len(d.timeline), func(i int) bool { return d.timeline[i].y >= d.frameTop[g] })
		if g.IsSequenceDiagramBranch() {
			// Moving a caption to the left of the first actor can move
			// the frame edge and take the guard with it. Keep the space
			// between the frame inset and the guard clear in either layout.
			b := objectBounds(g)
			b.maxX += badgeWidth(g)
			b.minX = math.Min(b.minX, g.Parent.TopLeft.X)
			obstacles = append(obstacles, captionObstacle{bounds: b, row: i})
			continue
		}
		text := captionBounds(g, label.FromString(*g.LabelPosition))
		shape := d2target.Shape{SequenceRole: "group", LabelPosition: *g.LabelPosition}
		shape.LabelWidth, shape.LabelHeight = int(math.Round(text.maxX-text.minX)), g.LabelDimensions.Height
		box := shape.LabelFillBox(geo.NewPoint(text.minX, text.minY))
		b := bounds{box.TopLeft.X, box.TopLeft.Y, box.TopLeft.X + box.Width, box.TopLeft.Y + box.Height}
		obstacles = append(obstacles, captionObstacle{bounds: b, row: i})
	}
	return obstacles, fixed
}

func arrowheadObstacles(obstacles []captionObstacle, c *d2target.Connection, i int) []captionObstacle {
	if c.Opacity > 0 {
		n := len(c.Route) - 1
		if b, ok := arrowheadBounds(c.Route[1], c.Route[0], c.SrcArrow, c.StrokeWidth); ok {
			obstacles = append(obstacles, captionObstacle{bounds: b, row: i, stroke: true})
		}
		if b, ok := arrowheadBounds(c.Route[n-1], c.Route[n], c.DstArrow, c.StrokeWidth); ok {
			obstacles = append(obstacles, captionObstacle{bounds: b, row: i, stroke: true})
		}
	}
	return obstacles
}

func arrowheadBounds(a, b *geo.Point, head d2target.Arrowhead, stroke float64) (bounds, bool) {
	lo, hi, ok := head.ProjectedBounds(a, b, stroke)
	return bounds{lo.X, lo.Y, hi.X, hi.Y}, ok
}

func messageObstacles(obstacles []captionObstacle, c *d2target.Connection, i int) []captionObstacle {
	if c.Opacity <= 0 {
		return obstacles
	}
	// Check individual message legs, including both sides of a
	// self-call. The space between its two legs remains usable.
	radius := c.StrokeWidth / 2
	for j := 1; j < len(c.Route); j++ {
		a, b := c.Route[j-1], c.Route[j]
		if a.X == b.X {
			// A long caption can fit between the legs of a self-call
			// and still cross the vertical segment at its bend.
			leg := bounds{a.X - radius, min(a.Y, b.Y), a.X + radius, max(a.Y, b.Y)}
			obstacles = append(obstacles, captionObstacle{bounds: leg, row: i, stroke: true})
		} else {
			slope := (b.Y - a.Y) / (b.X - a.X)
			r := radius * math.Hypot(1, slope)
			leg := bounds{min(a.X, b.X), min(a.Y, b.Y) - r, max(a.X, b.X), max(a.Y, b.Y) + r}
			obstacles = append(obstacles, captionObstacle{bounds: leg, row: i, slope: slope, stroke: true})
		}
	}
	obstacles = messageCaptionObstacles(obstacles, c, i)
	return endpointObstacles(obstacles, c, i)
}

func endpointObstacles(obstacles []captionObstacle, c *d2target.Connection, i int) []captionObstacle {
	for k, t := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
		if t == nil {
			continue
		}
		p := c.GetArrowheadLabelPosition(k == 1)
		obstacles = append(obstacles, captionObstacle{bounds: bounds{p.X, p.Y, p.X + float64(t.LabelWidth), p.Y + float64(t.LabelHeight)}, row: i})
	}
	return obstacles
}

func messageCaptionObstacles(obstacles []captionObstacle, c *d2target.Connection, i int) []captionObstacle {
	if c.HasLabel() {
		p := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		obstacles = append(obstacles, captionObstacle{bounds: bounds{x, y, x + w, y + h}, row: i})
	}
	if icon := c.GetIconPosition(); icon != nil {
		size := float64(c.IconSize())
		obstacles = append(obstacles, captionObstacle{bounds: bounds{icon.X, icon.Y, icon.X + size, icon.Y + size}, row: i})
	}
	return obstacles
}

func (b bounds) blockedBy(obstacles []captionObstacle) bool {
	for _, o := range obstacles {
		if b.overlaps(o.at(b)) {
			return true
		}
	}
	return false
}

func (b bounds) overlaps(other bounds) bool {
	return b.minX < other.maxX && b.maxX > other.minX && b.minY < other.maxY && b.maxY > other.minY
}

// A link and an unpositioned tooltip each occupy a full circular badge.
// Keep the same metadata checks out of a dozen layout call sites.
//
//go:noinline
func badgeWidth(s *d2graph.Object) float64 {
	link := s.Link != nil && s.Link.Value != ""
	tip := s.Tooltip != nil && s.Tooltip.Value != "" && (s.TooltipPosition == nil || s.TooltipPosition.Value == "")
	switch {
	case link && tip:
		return 4*d2target.AppendixIconRadius + label.PADDING
	case link || tip:
		return 2*d2target.AppendixIconRadius + label.PADDING
	default:
		return 0
	}
}

func spanAppendixBounds(s *d2graph.Object, width float64, left bool) bounds {
	x, y := s.TopLeft.X, s.TopLeft.Y
	if s.LabelPosition != nil {
		y += float64(d2target.SequenceAppendixOffset(label.FromString(*s.LabelPosition), s.LabelDimensions.Height))
	}
	l, r := x+s.Width+label.PADDING, x+s.Width+width
	if left {
		l, r = x-width, x-label.PADDING
	}
	return bounds{l, y - d2target.AppendixIconRadius, r, y + d2target.AppendixIconRadius}
}

func (d *diagram) extendSpanTop(s *d2graph.Object, extra float64, top float64) {
	if d.captionTop == nil {
		d.captionTop = make(map[*d2graph.Object]float64)
	}
	d.captionTop[s] += extra
	start := d.timeline[d.spanStart[s]]
	// A slanted incoming message may already provide some of this room.
	start.above = max(start.above, start.y-top+extra)
}

// With simultaneous arrivals both sides can be occupied. Lift the top
// of the bar only enough to clear the less crowded side, keeping the
// dispatch and receipt on their original rows.
func (d *diagram) clearSpanAppendix(s *d2graph.Object, width float64, obstacles []captionObstacle, pinned []bounds) bool {
	first, ok := d.spanStart[s]
	if !ok {
		return false
	}
	need := func(left bool) float64 {
		box := spanAppendixBounds(s, width, left)
		if slices.ContainsFunc(pinned, box.overlaps) {
			return math.Inf(1)
		}
		var extra float64
		for _, o := range obstacles {
			if o.row < first && d.timeline[o.row].y != d.timeline[first].y {
				continue
			}
			if b := o.at(box); box.overlaps(b) {
				extra = max(extra, box.maxY-b.minY+label.PADDING)
			}
		}
		return math.Ceil(extra)
	}
	extra := need(s.SequenceAppendixLeft)
	if extra == 0 {
		return false
	}
	if other := need(!s.SequenceAppendixLeft); other < extra {
		s.SequenceAppendixLeft = !s.SequenceAppendixLeft
		extra = other
	}
	if math.IsInf(extra, 1) {
		return false
	}
	if extra > 0 {
		d.extendSpanTop(s, extra, spanAppendixBounds(s, width, s.SequenceAppendixLeft).minY)
	}
	return true
}

// Try the other side before adding space. Explicit captions get first
// choice. Nested spans on the same actor can have the very same midpoint,
// so reserve a side as soon as we place each label.
func (d *diagram) clearSpanCaptions() bool {
	var obstacles []captionObstacle
	var fixed []bounds
	changed := false
	reserved := make(map[*d2graph.Object][]bounds)
	for _, s := range d.spans {
		if s.Label.Value != "" && s.Attributes.LabelPosition != nil {
			owner := d.owner[s]
			box := captionBounds(s, label.FromString(*s.LabelPosition))
			reserved[owner] = append(reserved[owner], box)
			// A nested bar may grow past its initial row, taking any
			// caption pinned to the outer bar with it.
			if first, ok := d.spanStart[s]; ok {
				start, end := d.timeline[first], d.timeline[d.spanEnd[s]]
				if box.maxY > end.y+end.below {
					end.below = math.Ceil(box.maxY - end.y)
					changed = true
				}
				if box.minY < start.y-start.above {
					start.above = math.Ceil(start.y - box.minY)
					changed = true
				}
			}
		}
	}
	for _, s := range d.spans {
		width := badgeWidth(s)
		if width == 0 {
			continue
		}
		if obstacles == nil {
			obstacles, fixed = d.captionObstacles(true)
		}
		if d.clearSpanAppendix(s, width, obstacles, reserved[d.owner[s]]) {
			changed = true
		}
		// Subsequent captions and badges must clear the actual icon stack.
		box := spanAppendixBounds(s, width, s.SequenceAppendixLeft)
		obstacles = append(obstacles, captionObstacle{bounds: box, row: d.spanStart[s]})
	}
	type conflict struct {
		span *d2graph.Object
		box  bounds
	}
	var conflicts []conflict
	var fixedIndex, messageIndex verticalIndex
	// A pinned midpoint can only move by changing the row spacing. Try
	// the same fallback when a shared page blocks all automatic positions.
	checkMiddle := func(s *d2graph.Object) {
		pos := label.FromString(*s.LabelPosition)
		switch pos {
		case label.OutsideLeftMiddle, label.OutsideRightMiddle, label.BorderLeftMiddle, label.BorderRightMiddle,
			label.InsideMiddleLeft, label.InsideMiddleCenter, label.InsideMiddleRight:
			if s.Attributes.LabelPosition != nil && d.clearNestedCaption(s, pos) {
				changed = true
				return
			}
			box := captionBounds(s, pos)
			if box.blockedBy(obstacles) {
				conflicts = append(conflicts, conflict{s, box})
			}
		}
	}
	for _, s := range d.spans {
		if s.Label.Value == "" {
			continue
		}
		if obstacles == nil {
			obstacles, fixed = d.captionObstacles(false)
		}
		if s.Attributes.LabelPosition != nil {
			if d.clearEndCaption(s, obstacles) {
				changed = true
				continue
			}
			checkMiddle(s)
			continue
		}
		if fixedIndex == nil && len(d.spans) >= 32 {
			fixedIndex = indexIntervals(len(fixed), func(i int) (float64, float64) {
				return fixed[i].minY, fixed[i].maxY
			})
			messageIndex = indexIntervals(len(obstacles), func(i int) (float64, float64) {
				return obstacles[i].minY, obstacles[i].maxY
			})
		}
		owner := d.owner[s]
		var chosen label.Position
		var box bounds
		clear := false
		// Start on the side chosen by the preceding layout pass.
		preferred, opposite := label.OutsideRightMiddle, label.OutsideLeftMiddle
		switch label.FromString(*s.LabelPosition) {
		case label.OutsideLeftMiddle, label.OutsideLeftTop, label.OutsideLeftBottom:
			preferred, opposite = opposite, preferred
		}
		for _, pos := range []label.Position{
			preferred, opposite,
			label.OutsideRightTop, label.OutsideRightBottom,
			label.OutsideLeftTop, label.OutsideLeftBottom,
			label.OutsideBottomCenter,
		} {
			// Try the ends when other labels or events take both middle
			// positions. Prefer a local row gap for crossing messages.
			if pos == label.OutsideRightTop && chosen != label.Unset {
				// An automatic gap can move the midpoint clear. A shared
				// arrival, a self-call or a fixed bar can leave no gap.
				first, last := d.spanStart[s], d.spanEnd[s]
				if s.HeightAttr == nil && (first == last || d.middleGap(s) > 0) {
					break
				}
			}
			// A short fixed bar cannot grow around an inline wait.
			if pos == label.OutsideBottomCenter && s.HeightAttr == nil {
				break
			}
			// Moving a caption also changes the lane widths, which can
			// move a crossing message onto the newly chosen side. After
			// trying both sides, open a gap instead of switching back.
			if pos == label.OutsideRightMiddle && chosen == label.OutsideLeftMiddle {
				continue
			}
			candidate := captionBounds(s, pos)
			bodies, marks := fixed, obstacles
			if fixedIndex != nil {
				i, j := fixedIndex.window(candidate.minY, candidate.maxY)
				bodies = fixed[i:j]
				i, j = messageIndex.window(candidate.minY, candidate.maxY)
				marks = obstacles[i:j]
			}
			if slices.ContainsFunc(bodies, candidate.overlaps) || slices.ContainsFunc(reserved[owner], candidate.overlaps) {
				continue
			}
			// The parent is visited first. Leave a nested caption its
			// current position if the child cannot switch sides.
			if slices.ContainsFunc(s.ChildrenArray, func(child *d2graph.Object) bool {
				_, span := d.depth[child]
				return span && child.HasLabel() && child.LabelPosition != nil &&
					candidate.overlaps(captionBounds(child, label.FromString(*child.LabelPosition)))
			}) {
				continue
			}
			if chosen == label.Unset {
				chosen, box = pos, candidate
			}
			if !candidate.blockedBy(marks) {
				chosen, box, clear = pos, candidate, true
				break
			}
		}
		if chosen == label.Unset {
			if d.clearNestedCaption(s, label.OutsideRightBottom) {
				changed = true
			} else if len(d.sharedNotes) > 0 {
				checkMiddle(s)
			}
			continue
		}
		if chosen.String() != *s.LabelPosition {
			position := chosen.String()
			s.LabelPosition = &position
			changed = true
		}
		reserved[owner] = append(reserved[owner], box)
		if clear {
			if chosen == label.OutsideBottomCenter {
				end := d.timeline[d.spanEnd[s]]
				if box.maxY > end.y+end.below {
					end.below = math.Ceil(box.maxY - end.y)
					changed = true
				}
			}
			continue
		}
		if chosen == label.OutsideRightMiddle || chosen == label.OutsideLeftMiddle {
			conflicts = append(conflicts, conflict{s, box})
		} else if d.clearEndCaption(s, obstacles) {
			// An event or checkpoint can block both midpoints. The
			// remaining end must still clear its own message.
			changed = true
		}
	}
	if len(conflicts) == 0 {
		return changed
	}
	// Apply the largest requested increase for each gap just once per pass.
	increases := make(map[*item]float64)
	for _, c := range conflicts {
		// Nested labels can move together when a gap grows. Reserve
		// clearance for both sides of the same activation interval.
		for _, b := range reserved[d.owner[c.span]] {
			if c.box.minY < b.maxY && c.box.maxY > b.minY {
				c.box.include(b)
			}
		}
		if d.openCaptionGap(c.span, c.box, obstacles, increases) {
			changed = true
		}
	}
	for it, extra := range increases {
		it.captionGap += extra
	}
	return changed
}

// A caption at the top or bottom of a bar must clear its
// first or last message. Stretch that end of the activation and
// reserve the same amount of space outside the row.
func (d *diagram) clearEndCaption(s *d2graph.Object, obstacles []captionObstacle) bool {
	pos := label.FromString(*s.LabelPosition)
	var top bool
	switch pos {
	case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight,
		label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight,
		label.OutsideLeftTop, label.OutsideRightTop, label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight,
		label.BorderLeftTop, label.BorderRightTop:
		top = true
	case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight,
		label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight,
		label.OutsideLeftBottom, label.OutsideRightBottom, label.BorderBottomLeft, label.BorderBottomCenter, label.BorderBottomRight,
		label.BorderLeftBottom, label.BorderRightBottom:
	default:
		return false
	}
	first, ok := d.spanStart[s]
	if !ok {
		return false
	}
	last := d.spanEnd[s]
	box := captionBounds(s, pos)
	var extra float64
	clear := func(part bounds) {
		if !box.overlaps(part) {
			return
		}
		if top {
			extra = max(extra, box.maxY-part.minY+label.PADDING)
		} else {
			extra = max(extra, part.maxY-box.minY+label.PADDING)
		}
	}
	for _, o := range obstacles {
		if first <= o.row && o.row <= last {
			clear(o.at(box))
		}
	}
	// The first or last activation can have its own caption on the
	// same side, even when neither caption touches a wire.
	for _, child := range s.ChildrenArray {
		if _, span := d.depth[child]; span {
			clear(objectBounds(child))
		}
	}
	if extra <= 0 {
		return false
	}
	extra = math.Ceil(extra)
	if top {
		d.extendSpanTop(s, extra, box.minY-label.PADDING)
	} else {
		d.extendForCaption(s, d.timeline[last], extra)
	}
	return true
}

// Leave enough of the parent visible below the inner activation for a
// pinned midpoint or, when all automatic positions are taken, an end label.
func (d *diagram) clearNestedCaption(s *d2graph.Object, pos label.Position) bool {
	end, ok := d.spanEnd[s]
	if !ok || s.HeightAttr != nil || len(s.ChildrenArray) == 0 {
		return false
	}
	box := captionBounds(s, pos)
	var extra float64
	row := d.timeline[end]
	moveEnd := !row.fixedGap
	// Deeper activations step farther out from the lifeline. Their
	// bars and labels can reach a side that the first child never uses.
	for _, children := range [][]*d2graph.Object{d.spans, d.events} {
		for _, child := range children {
			if child == s || !child.IsDescendantOf(s) {
				continue
			}
			body := objectBounds(child)
			if box.overlaps(body) {
				extra = max(extra, body.maxY+label.PADDING-box.minY)
				// An event or repeated header can be the only item on
				// this activation. Moving the row moves the obstacle too.
				last, span := d.spanEnd[child]
				moveEnd = moveEnd && span && last < end
			}
		}
	}
	if extra <= 0 {
		return false
	}
	if pos != label.OutsideRightBottom {
		// A midpoint moves half as far as the end of the parent bar.
		extra *= 2
		if moveEnd {
			row.captionGap += math.Ceil(extra)
			return true
		}
	}
	d.extendForCaption(s, row, extra)
	return true
}

func (d *diagram) extendForCaption(s *d2graph.Object, row *item, extra float64) {
	if d.captionHeight == nil {
		d.captionHeight = make(map[*d2graph.Object]float64)
	}
	height := s.Height + math.Ceil(extra)
	d.captionHeight[s] = height
	margin, _ := s.Spacing()
	row.below = max(row.below, s.TopLeft.Y+height-row.y+margin.Bottom+float64(d.depth[s])*spanPadding)
}

func (d *diagram) middleGap(s *d2graph.Object) int {
	mid := s.Center().Y
	i := sort.Search(len(d.timeline), func(i int) bool { return d.timeline[i].y >= mid })
	if i == 0 || i == len(d.timeline) || d.timeline[i-1].y+d.spanOffset(d.timeline[i-1], s) < s.TopLeft.Y+spanPadding ||
		d.timeline[i].y > s.TopLeft.Y+s.Height-spanPadding || d.timeline[i].fixedGap && s.Attributes.LabelPosition == nil {
		return 0
	}
	return i
}

// Open the automatic gap nearest the midpoint, retaining any shared
// row. The activation extends across that gap, so its label moves
// half as far as the messages below it.
func (d *diagram) openCaptionGap(s *d2graph.Object, box bounds, obstacles []captionObstacle, increases map[*item]float64) bool {
	// A single-row activation has no internal gap. Grow the bar
	// below the wire, including a self-call's return or a nested
	// activation's only message. Its midpoint moves half as far.
	// A bar already grown past its nested activations can likewise
	// have its midpoint below its last row, beside that row's labels.
	end, ok := d.spanEnd[s]
	single := ok && d.spanStart[s] == end
	i := d.middleGap(s)
	if s.HeightAttr == nil && (single || ok && i == 0 && s.Center().Y > d.timeline[end].y) {
		// Several messages may share this instant. An adjacent diagonal
		// can pass through the label even though it uses a different bar.
		first, last := end, end
		for first > 0 && d.timeline[first-1].y == d.timeline[end].y {
			first--
		}
		for last+1 < len(d.timeline) && d.timeline[last+1].y == d.timeline[end].y {
			last++
		}
		var extra, above float64
		for _, o := range obstacles {
			if clip := o.at(box); box.overlaps(clip) {
				if first <= o.row && o.row <= last {
					extra = max(extra, clip.maxY+label.PADDING-box.minY)
				} else if single && o.row == last+1 && o.row < len(d.timeline) && d.timeline[o.row].fixedGap && !d.timeline[first].fixedGap {
					above = max(above, box.maxY-clip.minY+label.PADDING)
				}
			}
		}
		if above > 0 && extra == 0 {
			d.extendSpanTop(s, math.Ceil(2*above), s.TopLeft.Y)
			return true
		}
		if extra > 0 {
			d.extendForCaption(s, d.timeline[end], 2*extra)
			return true
		}
		return false
	}
	if i == 0 || s.HeightAttr != nil {
		return false
	}
	// Staggered activations can end up on opposite sides of the same
	// wire. Reuse a gap already opened next to that wire so clearing one
	// label does not move the other back onto the line.
	requested := func(index int) float64 {
		it := d.timeline[index]
		return it.captionGap + increases[it]
	}
	if i > 1 && d.timeline[i-2].y >= s.TopLeft.Y+spanPadding && requested(i-1) > requested(i) {
		i--
	} else if i+1 < len(d.timeline) && d.timeline[i+1].y <= s.TopLeft.Y+s.Height-spanPadding && requested(i+1) > requested(i) {
		i++
	}
	need := func(i int) float64 {
		if d.timeline[i].fixedGap {
			return math.Inf(1)
		}
		var extra float64
		for _, b := range obstacles {
			if b.minX >= box.maxX || b.maxX <= box.minX {
				continue
			}
			clip := b.at(box)
			if b.row < i {
				extra = math.Max(extra, clip.maxY+label.PADDING-box.minY)
			} else {
				extra = math.Max(extra, box.maxY+label.PADDING-clip.minY)
			}
		}
		return extra
	}
	extra := need(i)
	// A pinned caption cannot switch sides. Compare the nearest
	// automatic gaps on either side, skipping entire shared rows.
	if s.Attributes.LabelPosition != nil {
		first := i
		for _, step := range []int{-1, 1} {
			j := first + step
			for j > 0 && j < len(d.timeline) && d.timeline[j].fixedGap {
				j += step
			}
			if j <= 0 || j >= len(d.timeline) || d.timeline[j-1].y < s.TopLeft.Y+spanPadding || d.timeline[j].y > s.TopLeft.Y+s.Height-spanPadding {
				continue
			}
			if cost := need(j); cost < extra {
				i, extra = j, cost
			}
		}
	}
	if math.IsInf(extra, 1) {
		return false
	}
	it := d.timeline[i]
	increases[it] = math.Max(increases[it], math.Ceil(2*extra))
	return extra > 0
}

// For a title pinned halfway down a group, find the smallest automatic
// gap increase that leaves a clear row. A gap grows the group, moving its
// midpoint half as far as the messages that follow it. Never split a row
// whose members share the same time.
func (d *diagram) clearMiddleTitles() bool {
	var increases map[*item]float64
	changed := false
	clearTitle := func(g *d2graph.Object, space frameSpace, actorGroup bool) {
		mid := g.Center().Y
		top, bottom := mid-space.middle/2, mid+space.middle/2
		above := g.TopLeft.Y + space.top
		var extent bounds
		firstBar, lastBar := len(d.timeline), -1
		if actorGroup {
			above = d.headerBottom
			extent = objectBounds(g)
			// Opening a gap inside an activation stretches it over
			// the title. Reserve that bar from its starting row.
			title := captionBounds(g, label.FromString(*g.LabelPosition))
			if g.IconPosition != nil && g.HasIcon() {
				size := float64(d2target.GetIconSize(g.Box, *g.IconPosition))
				pos := label.FromString(*g.IconPosition).GetPointOnBox(g.Box, label.PADDING, size, size)
				if pos.Y < bottom && pos.Y+size > top {
					title = bounds{pos.X, pos.Y, pos.X + size, pos.Y + size}
				}
			}
			for _, bar := range d.spans {
				body := objectBounds(bar)
				if title.overlaps(body) {
					firstBar = min(firstBar, d.spanStart[bar])
					lastBar = max(lastBar, d.spanEnd[bar])
				}
			}
		}
		best := math.Inf(1)
		var row *item
		first := true
		rows := d.frameRows[g]
		if actorGroup {
			rows = rowRange{0, len(d.timeline)}
		}
		for i := rows.start; i < rows.end; i++ {
			it := d.timeline[i]
			// Even an independent first row can open space when
			// the middle title would cover a participant header.
			if actorGroup && top >= d.headerBottom && it.edge != nil {
				wire := edgeBounds(it.edge)
				if wire.maxX < extent.minX || wire.minX > extent.maxX {
					continue
				}
			}
			if (!it.fixedGap || first && !actorGroup) && (i <= firstBar || i > lastBar) {
				rowTop := it.y - it.above
				// A branch opens with a divider and guard. Its first
				// message moves those rows along with the wire.
				for f := it.frame; f != g && f != nil && f != d.graph.Root; f = f.Parent {
					if y := d.frameTop[f]; y >= above {
						rowTop = min(rowTop, y)
					}
				}
				need := max(above-top, bottom-rowTop)
				if need <= 0 {
					return
				}
				if need < best {
					best, row = need, it
					if first && !actorGroup {
						row = nil // Inside the opening border, after the preceding gap.
					}
				}
			}
			first = false
			above = max(above, it.y+it.below)
		}
		if math.IsInf(best, 1) || above <= top && bottom <= g.TopLeft.Y+g.Height-space.bottom {
			return
		}
		extra := math.Ceil(2 * best)
		if row == nil {
			if d.frameTitleGap == nil {
				d.frameTitleGap = make(map[*d2graph.Object]float64)
			}
			d.frameTitleGap[g] += extra
		} else {
			if increases == nil {
				increases = make(map[*item]float64)
			}
			increases[row] = max(increases[row], extra)
		}
		changed = true
	}
	for _, g := range d.groups {
		if space := frameInsets(g); space.middle > 0 && !g.IsSequenceDiagramBranch() {
			clearTitle(g, space, false)
		}
	}
	projected := false
	for _, group := range d.actorGroups {
		if space := frameInsets(group.node); space.middle > 0 && len(group.node.ChildrenArray) > 0 {
			if !projected {
				d.placeActorGroups(true)
				projected = true
			}
			clearTitle(group.node, space, true)
		}
	}
	for it, extra := range increases {
		it.captionGap += extra
	}
	return changed
}

// Center the complete caption, then use free sections of the wire to
// preserve uninterrupted activation bars. Only waits can widen a lane.
func (d *diagram) automaticMessagePosition(it *item, preferred label.Position) label.Position {
	e := it.edge
	size := messageIconSize(e)
	// The icon is always to the left of the text, even when the route
	// runs right to left. Locate the pair first, then shift the text.
	width := float64(e.LabelDimensions.Width)
	iconOnly := e.Label.Value == "" && e.SequenceNumber == 0
	if iconOnly && (size == 0 || e.IconPosition != nil) {
		return preferred
	}
	shift := 0.
	if !iconOnly && size > 0 {
		shift = (size + d2target.CONNECTION_ICON_LABEL_GAP) / 2
	}
	a, b := e.Route[0], e.Route[1]
	left, right := min(a.X, b.X), max(a.X, b.X)
	mid := (left + right) / 2
	wait := e.IsSequenceSeparator()
	position := func(x float64, pos label.Position) label.Position {
		if shift == 0 && pos != label.Unset && !it.betweenTurns {
			return pos
		}
		fraction := (x + shift - a.X) / (b.X - a.X)
		e.LabelPercentage = &fraction
		if wait || iconOnly || it.betweenTurns {
			return label.UnlockedMiddle
		}
		if it.captionBelow {
			return label.UnlockedBottom
		}
		return label.UnlockedTop
	}
	if it.inlineShift != 0 {
		return position(mid+it.inlineShift, label.Unset)
	}
	lo, hi := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
	if lo > hi {
		lo, hi = hi, lo
	}
	// A moved endpoint label and its caption share a side. The lane
	// calculation reserved the center for the caption, so sliding it
	// away from an intervening bar can put it on top of the label.
	if it.centerLabel || it.drop != 0 || len(d.spans) == 0 || hi-lo < 2 && len(d.spanShift) == 0 {
		return position(mid, preferred)
	}
	// Preserve the label mask and its padding. Leave a visible stretch
	// of dots on both sides of a wait, even with an icon but no text.
	half := max(size, width+2*shift) / 2
	top, bottom := a.Y-it.above, a.Y
	if it.captionBelow {
		top, bottom = a.Y, a.Y+it.below
	}
	if wait || iconOnly {
		height := max(size, float64(e.LabelDimensions.Height))/2 + label.PADDING
		top, bottom = a.Y-height, a.Y+height
	}
	if wait {
		half += 16
	} else {
		half += label.PADDING + 2
	}
	type bar struct {
		left, right float64
		lane        int
	}
	var bars []bar
	for _, s := range d.spansIn(top, bottom) {
		lane := d.rank[d.owner[s]]
		// A sibling or enclosing bar on an endpoint's own lane can also
		// project onto the open part of the wire. Clip it to that run.
		if lane >= lo && lane <= hi && s.TopLeft.Y < bottom && s.TopLeft.Y+s.Height > top {
			x0, x1 := max(left, s.TopLeft.X), min(right, s.TopLeft.X+s.Width)
			if x0 < x1 {
				bars = append(bars, bar{x0, x1, lane})
			}
		}
	}
	if len(bars) == 0 {
		return position(mid, preferred)
	}
	nearLeft, nearRight := left+label.LEFT_LABEL_POSITION*(right-left), left+label.RIGHT_LABEL_POSITION*(right-left)
	if wait {
		// The caption shares its line with the labels at either end.
		for i, head := range []*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead} {
			if head == nil || head.Label.Value == "" {
				continue
			}
			if (i == 0) == (a.X < b.X) {
				left += float64(head.LabelDimensions.Width)
			} else {
				right -= float64(head.LabelDimensions.Width)
			}
		}
	}
	clear := func(x float64) bool {
		if x-half < left || x+half > right {
			return false
		}
		for _, b := range bars {
			if x+half > b.left && x-half < b.right {
				return false
			}
		}
		return true
	}
	if clear(mid) {
		return position(mid, preferred)
	}
	if wait {
		if clear(nearRight) {
			return position(nearRight, label.InsideMiddleRight)
		}
		if clear(nearLeft) {
			return position(nearLeft, label.InsideMiddleLeft)
		}
	}
	// Use the nearest opening wide enough for a message. For a wait,
	// maximize the visible dotted run and reserve any missing space.
	sort.Slice(bars, func(i, j int) bool { return bars[i].left < bars[j].left })
	start := bar{left, left, lo}
	before, after := start, start
	nearest := math.Inf(1)
	for _, next := range append(bars, bar{right, right, hi}) {
		// A bar can reach into the part taken by an endpoint label.
		next.left = max(left, min(next.left, right))
		room := next.left - start.right
		if wait && room >= after.left-before.right {
			before, after = start, next
		} else if !wait && room >= 2*half {
			x := (next.left + start.right) / 2
			if math.Abs(x-mid) <= math.Abs(nearest-mid) {
				nearest = x
			}
		}
		if next.right > start.right {
			start = next
		}
	}
	if !wait {
		if math.IsInf(nearest, 1) {
			return position(mid, preferred)
		}
		return position(nearest, label.Unset)
	}
	if missing := 2*half - (after.left - before.right); missing > 0 && before.lane < after.lane {
		distance := d.lanes[after.lane].Center().X - d.lanes[before.lane].Center().X
		d.laneGaps = append(d.laneGaps, laneConstraint{before.lane, after.lane, distance + missing})
	}
	return position((before.right+after.left)/2, label.Unset)
}

// Reserve the neighboring wires, arrowheads and fixed text. An automatic
// caption on the next row can still move when we reach that row.
func (d *diagram) shortRowObstacles(dst []captionObstacle, i int, next bool) []captionObstacle {
	it := d.timeline[i]
	if it.edge == nil {
		if o := it.object; d.owner[o] != nil {
			b := objectBounds(o)
			if _, span := d.depth[o]; span && o.Attributes.LabelPosition == nil {
				// Automatic activation titles are positioned after messages.
				b = bounds{o.TopLeft.X, o.TopLeft.Y, o.TopLeft.X + o.Width, o.TopLeft.Y + o.Height}
			}
			dst = append(dst, captionObstacle{bounds: b, row: i})
		}
		for _, a := range it.repeats {
			b, above, below := headerBounds(a)
			b.minY, b.maxY = it.y-above, it.y+below
			dst = append(dst, captionObstacle{bounds: b, row: i})
		}
		return dst
	}
	var c d2target.Connection
	d.exportMessage(&c, it.edge)
	// A pipelined message already in flight cannot give up its
	// caption slot to the previous row.
	if next && it.previous == nil && it.edge.Attributes.LabelPosition == nil && !it.edge.IsSequenceSeparator() && !it.captionBelow && !it.betweenTurns {
		c.Label, c.SequenceNumber = "", 0
	}
	return arrowheadObstacles(messageObstacles(dst, &c, i), &c, i)
}

func movableEndpoints(e *d2graph.Edge) bool {
	return e != nil && e.SequenceEndpointSide == "" && hasEndpointLabels(e) &&
		len(e.Route) == 2 && e.Attributes.LabelPosition == nil && !e.IsSequenceSeparator() && !e.IsLostSequenceMessage()
}

func (d *diagram) shortLabelClear(i int, endpoints bool, obstacles []captionObstacle) bool {
	var c d2target.Connection
	d.exportMessage(&c, d.timeline[i].edge)
	if c.Opacity == 0 {
		return true
	}
	var a [2]captionObstacle
	parts := a[:0]
	if endpoints {
		parts = endpointObstacles(parts, &c, i)
	} else {
		parts = messageCaptionObstacles(parts, &c, i)
		if d.timeline[i].betweenTurns && (c.SrcLabel != nil || c.DstLabel != nil) {
			// An inline shift can bring the mask down onto its own tag.
			var tags [2]captionObstacle
			for _, tag := range endpointObstacles(tags[:0], &c, i) {
				if tag.blockedBy(parts) {
					return false
				}
			}
		}
	}
	for _, part := range parts {
		if part.blockedBy(obstacles) {
			return false
		}
	}
	return true
}

// A wait normally sits on its dotted line. If a fixed neighbor covers
// it, try the open side of the pair without moving either row.
func (d *diagram) separateWait(first, second int) bool {
	var marks [8]captionObstacle
	for _, j := range []int{first, second} {
		it := d.timeline[j]
		e := it.edge
		if e == nil || !e.IsSequenceSeparator() || e.Attributes.LabelPosition != nil ||
			e.SequenceLabelOffsetY != 0 || (e.Label.Value == "" && !e.HasIcon()) {
			continue
		}
		if j == first && it.fixedGap || j == second && it.afterGap != nil {
			continue
		}
		neighbor := first
		if j == first {
			neighbor = second
		}
		if d.shortLabelClear(j, false, d.shortRowObstacles(marks[:0], neighbor, false)) {
			continue
		}
		h := max(float64(e.LabelDimensions.Height), messageIconSize(e)) / 2
		offset := math.Ceil(h + label.PADDING + e.StrokeWidth()/2)
		if j == first {
			e.SequenceLabelOffsetY = -offset
			it.above = max(it.above, h+offset)
		} else {
			e.SequenceLabelOffsetY = offset
			it.below = max(it.below, h+offset)
		}
		return true
	}
	return false
}

// An adjacent tip can just clip the corner of a multiline caption.
// Slide along a horizontal wire only within its available run, clearing
// the same bars as automaticMessagePosition.
func (d *diagram) slideInline(i int, obstacles []captionObstacle) bool {
	it := d.timeline[i]
	e := it.edge
	if e.HasIcon() || hasEndpointLabels(e) || it.captionShift != 0 {
		return false
	}
	a, b := e.Route[0].X, e.Route[1].X
	room := (math.Abs(b-a) - messageLabelRun(e, b < a, 0, 0)) / 2
	if room <= 0 {
		return false
	}
	var c d2target.Connection
	d.exportMessage(&c, e)
	var mark [1]captionObstacle
	parts := messageCaptionObstacles(mark[:0], &c, i)
	if len(parts) == 0 {
		return false
	}
	box := parts[0].bounds
	left, right := math.Inf(1), math.Inf(-1)
	for _, o := range obstacles {
		if clip := o.at(box); box.overlaps(clip) {
			left = min(left, clip.minX)
			right = max(right, clip.maxX)
		}
	}
	mid := (a + b) / 2
	half := (box.maxX-box.minX)/2 + label.PADDING
	for _, shift := range []float64{left - half - mid, right + half - mid} {
		if math.Abs(shift) > room {
			continue
		}
		trial := bounds{mid + shift - half, box.minY, mid + shift + half, box.maxY}
		if trial.blockedBy(obstacles) || slices.ContainsFunc(d.spansIn(trial.minY, trial.maxY), func(s *d2graph.Object) bool { return trial.overlaps(objectBounds(s)) }) {
			continue
		}
		it.inlineShift = shift
		d.positionMessageLabel(it)
		return true
	}
	return false
}

// Consecutive sends can share a stretch of wire without forming a
// request/reply pair. Try below the arrow, then inline between two
// close neighbors. Never change an explicit anchor or the message times.
func (d *diagram) clearShortCaptions() bool {
	moved := false
	start := 0
	for i, it := range d.timeline {
		if i > 0 && (it.y != d.timeline[i-1].y || it.frame != d.timeline[i-1].frame) {
			start = i
		}
		e := it.edge
		if start == 0 || !d.timeline[start].fixedGap || it.overtaking {
			continue
		}
		prev := d.timeline[start-1]
		if prev.frame != it.frame || prev.afterGap == nil || it.y <= prev.y ||
			(it.y <= prev.y+prev.drop && len(prev.edge.Route) != 4) ||
			it.y-it.above > prev.y+prev.below+label.PADDING {
			continue
		}
		var marks [20]captionObstacle
		// A wait or second send can cross the preceding endpoint labels
		// without forming a turn. Only switch sides for an isolated pair:
		// the next turn in a chain can already occupy the opposite side.
		isolated := start == i && !prev.fixedGap && it.afterGap == nil
		if isolated && movableEndpoints(prev.edge) && !d.shortLabelClear(start-1, true, d.shortRowObstacles(marks[:0], i, true)) {
			prev.edge.SequenceEndpointSide = "top"
			prev.centerLabel = true
			prev.above = max(prev.above, prev.below-prev.drop)
			moved = true
		}
		// A following reply already packed between two turns has no
		// free side. Move these labels together in clearSlantedCaptions.
		if it.tightReply {
			continue
		}
		if e == nil || it.captionBelow || it.betweenTurns || it.previous != nil ||
			e.Attributes.LabelPosition != nil || e.IsSequenceSeparator() ||
			(e.Label.Value == "" && e.SequenceNumber == 0) {
			moved = d.separateWait(start-1, i) || moved
			continue
		}
		// A self-call can share its send with a wait and its return
		// with this message. Include all marks at the send, even when
		// an unrelated lifeline supplied the preceding item.
		obstacles := d.shortRowObstacles(marks[:0], start-1, false)
		for j := start - 2; j >= 0 && d.timeline[j].frame == it.frame && d.timeline[j+1].fixedGap; j-- {
			other := d.timeline[j]
			if other.y != prev.y && other.y+other.below < it.y-it.above {
				break
			}
			obstacles = d.shortRowObstacles(obstacles, j, false)
		}
		if d.shortLabelClear(i, false, obstacles) {
			continue
		}
		if it.afterGap != nil && i+1 < len(d.timeline) && d.timeline[i+1].frame == it.frame {
			obstacles = d.shortRowObstacles(obstacles, i+1, true)
		}
		it.captionBelow = true
		d.positionMessageLabel(it)
		if !d.shortLabelClear(i, false, obstacles) {
			it.captionBelow = false
			it.betweenTurns = it.drop == 0
			d.positionMessageLabel(it)
			// Two label masks can miss fitting by a few pixels. Keep
			// the wire inside the inline label, as for a tight turn.
			clear := it.betweenTurns && d.shortLabelClear(i, false, obstacles)
			offset := e.SequenceLabelOffsetY
			for dy := 1.; it.betweenTurns && !clear && dy <= 2*label.PADDING && dy < float64(e.LabelDimensions.Height)/2; dy++ {
				for _, sign := range []float64{1, -1} {
					e.SequenceLabelOffsetY = sign * dy
					if clear = d.shortLabelClear(i, false, obstacles); clear {
						break
					}
				}
			}
			if !clear {
				e.SequenceLabelOffsetY = offset
				clear = it.betweenTurns && d.slideInline(i, obstacles)
			}
			if !clear {
				it.betweenTurns = false
				d.positionMessageLabel(it)
				moved = d.separateWait(start-1, i) || moved
				continue
			}
		}
		// Switching the caption below would otherwise dock the second
		// tag above its arrow, back inside the narrow gap.
		if it.captionBelow && isolated && movableEndpoints(e) {
			e.SequenceEndpointSide = "bottom"
			it.centerLabel = true
		}
		it.below = max(it.below, edgeBounds(e).maxY-it.y)
		moved = true
	}
	return moved
}
