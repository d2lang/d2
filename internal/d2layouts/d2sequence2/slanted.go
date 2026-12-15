package sequencediagram

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

type captionDock struct {
	offset float64
	side   string
}

// A crossing compares one wire against its peers. A mixed run of turns
// and pipelines compares each message with the same set, excluding the
// marks on its own wire. Query the actual height of each trial caption.
type flightField struct {
	marks      []captionObstacle
	index      verticalIndex
	own        rowRange
	layout     *diagram
	labelsOnly bool
}

func (f *flightField) window(box bounds) (int, int) {
	if f.index == nil {
		return 0, len(f.marks)
	}
	// Include exact contact for the outside-caption check below.
	return f.index.window(box.minY-1, box.maxY+1)
}

func (f *flightField) conflict(box bounds, touching bool) int {
	lo, hi := f.window(box)
	for j := lo; j < hi; j++ {
		m := f.marks[j]
		if f.labelsOnly && m.stroke || j >= f.own.start && j < f.own.end || box.minX >= m.maxX || m.minX >= box.maxX {
			continue
		}
		b := m.at(box)
		if box.minY < b.maxY && b.minY < box.maxY || touching && (box.minY == b.maxY || b.minY == box.maxY) {
			return j
		}
	}
	return -1
}

func (f *flightField) blocked(box bounds, touching bool) bool {
	if f.conflict(box, touching) >= 0 {
		return true
	}
	if f.layout == nil {
		return false
	}
	for _, s := range f.layout.spansIn(box.minY, box.maxY) {
		if box.overlaps(objectBounds(s)) {
			return true
		}
	}
	return false
}

// The exporter's side is relative to the direction of the written wire.
// The sequence layout stores a page direction, even for reversed arrows.
func endpointSide(c *d2target.Connection, flip bool) string {
	bottom, _ := c.EndpointLabelLane()
	if (bottom == (c.Route[1].X > c.Route[0].X)) != flip {
		return "bottom"
	}
	return "top"
}

func (f *flightField) tagsClear(c *d2target.Connection, textOnly bool) bool {
	var tags, parts [2]captionObstacle
	main := messageCaptionObstacles(parts[:0], c, 0)
	for k, t := range endpointObstacles(tags[:0], c, 0) {
		if t.blockedBy(main) {
			return false
		}
		if textOnly {
			text := c.SrcLabel
			if k > 0 || text == nil {
				text = c.DstLabel
			}
			x, y := text.EndpointLabelPadding()
			// Only a wire or arrowhead may touch the padding. Keep
			// the entire pill clear of other labels and objects.
			lo, hi := f.window(t.bounds)
			for j := lo; j < hi; j++ {
				m := f.marks[j]
				if !m.stroke && (j < f.own.start || j >= f.own.end) && t.overlaps(m.bounds) {
					return false
				}
			}
			// Ignore subpixel contact at the edge of rounded text.
			if x > 0 && y > 0 {
				t.minX += float64(x) + .5
				t.minY += float64(y) + .5
				t.maxX -= float64(x) + .5
				t.maxY -= float64(y) + .5
			}
		}
		if f.blocked(t.bounds, false) {
			return false
		}
	}
	return true
}

func (it *item) reserveTags(c *d2target.Connection) bool {
	var tags [2]captionObstacle
	adjusted := false
	for _, t := range endpointObstacles(tags[:0], c, 0) {
		adjusted = it.reserveFlightCaption(t.bounds) || adjusted
	}
	return adjusted
}

// Two adjacent tags can be facing each other. Neither can reach its
// free side while the other stays in place. Try both moves together,
// keeping them only when both clear the entire run.
func (d *diagram) flipTagPair(i int, c *d2target.Connection, field *flightField, nextRow rowRange) (ok, adjusted bool) {
	it, next := d.timeline[i], d.timeline[i+1]
	if !straightFlight(next.edge, nextRow) || !hasEndpointLabels(next.edge) || next.edge.SequenceEndpointSide == "split" {
		return false, false
	}
	// Revisit a previous dock only to prevent an actual label collision.
	if !field.labelsOnly && !movableEndpoints(next.edge) {
		return false, false
	}
	start, nextSide := it.edge.SequenceEndpointSide, next.edge.SequenceEndpointSide
	var other d2target.Connection
	d.exportMessage(&other, next.edge)
	other.SequenceEndpointSide = endpointSide(&other, true)
	next.edge.SequenceEndpointSide = other.SequenceEndpointSide
	d.refreshFlight(field, i+1, nextRow)
	if field.tagsClear(c, false) {
		it.edge.SequenceEndpointSide = c.SequenceEndpointSide
		d.refreshFlight(field, i, field.own)
		row := field.own
		field.own = nextRow
		ok = field.tagsClear(&other, false)
		field.own = row
		if ok {
			if next.beforeSlide == nil {
				next.beforeSlide = &captionDock{offset: next.edge.SequenceLabelOffsetY, side: nextSide}
			}
			return true, next.reserveTags(&other)
		}
		it.edge.SequenceEndpointSide = start
		d.refreshFlight(field, i, row)
	}
	next.edge.SequenceEndpointSide = nextSide
	d.refreshFlight(field, i+1, nextRow)
	return false, false
}

// A reply can also belong to a second pipeline. Clearing each pair
// separately can leave its caption or an endpoint tag on a third wire.
// Check only runs joined by explicit gaps, once the main layout settles.
func (d *diagram) clearSlantedCaptions(widen bool) bool {
	d.crowdedWrap, d.labelConflict = nil, nil
	var field flightField
	var rows []rowRange
	adjusted := false
	for first, end := 0, 0; first < len(d.timeline); first = end {
		end = first + 1
		slanted := d.timeline[first].drop > 0
		for end < len(d.timeline) && d.timeline[end].fixedGap && d.timeline[end].frame == d.timeline[first].frame {
			slanted = slanted || d.timeline[end].drop > 0
			end++
		}
		if !slanted || end == first+1 {
			continue
		}
		// Most rows have a wire, one arrowhead and one label. Reuse
		// the largest run's storage for subsequent runs.
		field = flightField{marks: slices.Grow(field.marks[:0], 3*(end-first)), layout: d}
		rows = slices.Grow(rows[:0], end-first)
		for i := first; i < end; i++ {
			start := len(field.marks)
			field.marks = d.shortRowObstacles(field.marks, i, false)
			rows = append(rows, rowRange{start, len(field.marks)})
		}
		if len(field.marks) > 64 {
			field.index = indexIntervals(len(field.marks), func(i int) (float64, float64) {
				return field.marks[i].minY, field.marks[i].maxY
			})
		}
		for i, row := range rows {
			field.own = row
			adjusted = d.slideFlight(first+i, &field, rows[i+1:]) || adjusted
		}
		// Check only after both sides have had a chance to move.
		for i, row := range rows {
			field.own = row
			adjusted = d.fitFlight(first, i, rows, &field, widen) || adjusted
		}
		// Resolve label conflicts only after all lanes have had a
		// chance to open. An inline mask may interrupt another wire,
		// but it must not obscure another caption.
		if !adjusted || !widen {
			adjusted = d.separateFlightLabels(first, rows, &field, widen) || adjusted
		}
	}
	if adjusted {
		d.reserveRunTop()
	}
	return adjusted
}

// Once strokes can be masked, only labels, icons and bars constrain
// the choice of a dock. A tag may now have room to trade sides with
// its neighbor, even if both were moved in an earlier pass.
func (d *diagram) separateFlightLabels(first int, rows []rowRange, field *flightField, widen bool) bool {
	field.labelsOnly = true
	adjusted := false
	for i, row := range rows {
		it := d.timeline[first+i]
		field.own = row
		if !straightFlight(it.edge, row) || field.labelConflict(0) < 0 {
			continue
		}
		adjusted = d.slideFlight(first+i, field, rows[i+1:]) || adjusted
		if widen {
			if it.edge.Attributes.LabelPosition == nil {
				adjusted = d.fitFlight(first, i, rows, field, true) || adjusted
			}
			if hasEndpointLabels(it.edge) {
				adjusted = d.makeEndpointRoom(first, i, rows, field) || adjusted
			}
		}
		// Later rows can still move. Check against settled predecessors
		// and ignore minor contact at the edges of the rounded masks.
		if d.labelConflict == nil {
			if j := field.labelConflict(2); j >= 0 && j < row.start {
				d.labelConflict = it.key
			}
		}
	}
	return adjusted
}

func (f *flightField) labelConflict(inset float64) int {
	for _, m := range f.marks[f.own.start+1 : f.own.end] {
		if m.stroke {
			continue
		}
		b := bounds{m.minX + inset, m.minY + inset, m.maxX - inset, m.maxY - inset}
		if b.minX < b.maxX && b.minY < b.maxY {
			if j := f.conflict(b, false); j >= 0 {
				return j
			}
		}
	}
	return -1
}

// A visible straight message contributes one wire, then its label mask
// (if any), icon, endpoint labels and arrowheads, in that order.
func straightFlight(e *d2graph.Edge, row rowRange) bool {
	return e != nil && len(e.Route) == 2 && row.end > row.start+1 && !e.IsSequenceSeparator() && !e.IsLostSequenceMessage()
}

func (d *diagram) slideFlight(i int, field *flightField, rest []rowRange) bool {
	it := d.timeline[i]
	e, row := it.edge, field.own
	if !straightFlight(e, row) {
		return false
	}
	caption := e.Label.Value != "" || e.SequenceNumber != 0
	tags := hasEndpointLabels(e)
	if !tags {
		if !caption || !e.HasIcon() && field.conflict(field.marks[row.start+1].bounds, false) < 0 {
			return false
		}
	}
	var c d2target.Connection
	d.exportMessage(&c, e)
	start := captionDock{e.SequenceLabelOffsetY, e.SequenceEndpointSide}
	adjusted, moved := false, false
	// A turn normally docks both labels on the open side. Another
	// wire can already occupy it, especially after wrapping. Only
	// change the dock if both tags will clear the whole run.
	if tags && start.side != "split" && !field.tagsClear(&c, false) {
		c.SequenceEndpointSide = endpointSide(&c, true)
		moved = field.tagsClear(&c, false)
		if !moved && (start.side == "" || field.labelsOnly) && len(rest) != 0 {
			moved, adjusted = d.flipTagPair(i, &c, field, rest[0])
		}
		// With fixed times both sides can be blocked. A tag whose
		// background just touches another stroke is preferable to
		// running a wire through its text.
		if !moved && start.side == "" && field.tagsClear(&c, true) {
			other := c.SequenceEndpointSide
			c.SequenceEndpointSide = start.side
			moved = !field.tagsClear(&c, true)
			c.SequenceEndpointSide = other
		}
		if moved {
			e.SequenceEndpointSide = c.SequenceEndpointSide
			adjusted = it.reserveTags(&c) || adjusted
		} else {
			c.SequenceEndpointSide = start.side
		}
	}
	if caption && (e.Attributes.LabelPosition == nil || e.SequenceLabelOffsetY != 0) {
		// Changing the main label can otherwise flip the endpoint labels
		// onto the wire they just cleared.
		side := e.SequenceEndpointSide
		if tags && side == "" {
			c.SequenceEndpointSide = endpointSide(&c, false)
			// messageLabelRun must also reserve the width of the tags.
			e.SequenceEndpointSide = c.SequenceEndpointSide
		}
		if placeFlightCaption(it, &c, field) {
			adjusted = it.setFlightCaption(&c) || adjusted
			moved = true
		} else {
			e.SequenceEndpointSide = side
		}
	}
	if !moved {
		return false
	}
	if it.beforeSlide == nil && (start.offset != e.SequenceLabelOffsetY || start.side != e.SequenceEndpointSide) {
		it.beforeSlide = &captionDock{start.offset, start.side}
	}
	d.refreshFlight(field, i, row)
	return adjusted
}

func (d *diagram) refreshFlight(field *flightField, i int, row rowRange) {
	// A slide changes coordinates but never the number of marks. Refill
	// just this row so the next label sees the new placement.
	d.shortRowObstacles(field.marks[row.start:row.start:row.end], i, false)
	if field.index != nil {
		for j := row.start + 1; j < row.end; j++ {
			field.index.include(j, field.marks[j].minY, field.marks[j].maxY)
		}
	}
}

func (d *diagram) fitFlight(first, i int, rows []rowRange, field *flightField, widen bool) bool {
	it := d.timeline[first+i]
	e, row := it.edge, field.own
	if !straightFlight(e, row) || e.Label.Value == "" && e.SequenceNumber == 0 {
		return false
	}
	box := field.marks[row.start+1].bounds
	j := field.conflict(box, false)
	if j < 0 {
		return false
	}
	// A taller wrapped label can make a previously valid set of times
	// impossible. Let the width search try fewer lines.
	mark := field.marks[j]
	obstacle := d.timeline[mark.row].edge
	if e.WrappedLabel != "" || !mark.stroke && obstacle != nil && obstacle.WrappedLabel != "" {
		d.crowdedWrap = it
	}
	if !widen {
		return false
	}
	if len(d.duringFlight) > 0 {
		// Changing a crossing's slope can undo the crossing solver's
		// clearance. Only widen for a collision between actual labels.
		j = d.otherFlightLabel(first, rows, field, box)
		if j < 0 {
			return false
		}
	}
	other := field.marks[j].row
	next := d.timeline[other]
	if next.edge == nil {
		return false
	}
	// For overlapping flights only two pinned captions have anchors
	// that are independent of the next choice of lanes.
	pinned := e.Attributes.LabelPosition != nil && next.edge.Attributes.LabelPosition != nil
	if !pinned && it.y < next.y+next.drop && next.y < it.y+it.drop {
		return false
	}

	anchor := d.flightAnchor(e, box)
	if e.Attributes.LabelPosition != nil {
		r := rows[other-first]
		if !straightFlight(next.edge, r) {
			return false
		}
		// Widening a short leg can push its tip under a caption
		// pinned to a longer one. Open the gap beyond the tip.
		if j == r.start {
			wire := d.flightAnchor(next.edge, field.marks[j].bounds)
			if anchor.lo == wire.lo && anchor.hi > wire.hi && anchor.fraction >= .5 {
				extra := (wire.maxX - anchor.minX + label.PADDING) / anchor.fraction
				return d.openFlightGap(wire.hi, anchor.hi, extra)
			}
			if anchor.hi == wire.hi && anchor.lo < wire.lo && anchor.fraction <= .5 {
				extra := (anchor.maxX - wire.minX + label.PADDING) / (1 - anchor.fraction)
				return d.openFlightGap(anchor.lo, wire.lo, extra)
			}
		}
		// A centered neighbor also follows a known anchor until it
		// finds a free column. A caption already sliding is independent.
		if (next.edge.Attributes.LabelPosition != nil || next.edge.LabelPercentage == nil) && (next.edge.Label.Value != "" || next.edge.SequenceNumber != 0) {
			b := field.marks[r.start+1].bounds
			if box.overlaps(b) {
				return d.separateAnchors(anchor, d.flightAnchor(next.edge, b))
			}
		}
		if hasEndpointLabels(next.edge) {
			var c d2target.Connection
			d.exportMessage(&c, next.edge)
			var tags [2]captionObstacle
			for k, t := range endpointObstacles(tags[:0], &c, 0) {
				if !box.overlaps(t.bounds) {
					continue
				}
				return d.separateAnchors(anchor, d.tagAnchor(next.edge, t.bounds, k == 1 || c.SrcLabel == nil))
			}
		}
		return false
	}

	// Either caption can slide half the extra run. Allow for both
	// masks and the clearance on each side of their text.
	lo, hi := anchor.lo, anchor.hi
	room := float64(max(e.LabelDimensions.Width, next.edge.LabelDimensions.Width)) + 4*label.PADDING
	if field.labelsOnly {
		// A mask centered on its own wire needs room for the near
		// half of the sliding label beyond the occupied column.
		room += float64(e.LabelDimensions.Width) / 2
	}
	target := messageLabelRun(e, e.Route[0].X > e.Route[1].X, 0, 0) + 2*room
	if target <= d.lanes[hi].Center().X-d.lanes[lo].Center().X {
		return false
	}
	d.laneGaps = append(d.laneGaps, laneConstraint{lo, hi, target})
	return true
}

func (d *diagram) otherFlightLabel(first int, rows []rowRange, field *flightField, box bounds) int {
	lo, hi := field.window(box)
	for k := lo; k < hi; k++ {
		m := field.marks[k]
		row := rows[m.row-first]
		if k != row.start+1 || row == field.own {
			continue
		}
		e := d.timeline[m.row].edge
		if straightFlight(e, row) && (e.Label.Value != "" || e.SequenceNumber != 0) && box.overlaps(m.bounds) {
			return k
		}
	}
	return -1
}

// An authored label stays a fixed fraction along its wire. An endpoint
// tag follows its actor. Opening a lane gap moves the labels by different
// amounts, even when the messages overlap only part of the way.
type flightAnchor struct {
	bounds
	lo, hi   int
	fraction float64
}

func (d *diagram) flightAnchor(e *d2graph.Edge, b bounds) flightAnchor {
	x, y := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
	return flightAnchor{b, min(x, y), max(x, y), messageLabelFraction(e)}
}

func (a flightAnchor) shift(gap int) float64 {
	switch {
	case gap < a.lo:
		return 1
	case gap >= a.hi:
		return 0
	default:
		return a.fraction
	}
}

func (d *diagram) separateAnchors(a, b flightAnchor) bool {
	// The relative movement changes only at one of the four endpoints.
	// Try the least extra space. Coincident pins cannot be separated.
	least, gap := math.Inf(1), -1
	for _, i := range [...]int{a.lo, a.hi, b.lo, b.hi} {
		delta := b.shift(i) - a.shift(i)
		if delta == 0 {
			continue
		}
		overlap := a.maxX - b.minX
		if delta < 0 {
			overlap = b.maxX - a.minX
		}
		extra := math.Ceil((overlap + label.PADDING) / math.Abs(delta))
		if extra < least {
			least, gap = extra, i
		}
	}
	if gap < 0 {
		return false
	}
	return d.openFlightGap(gap, gap+1, least)
}

func (d *diagram) openFlightGap(lo, hi int, extra float64) bool {
	width := d.lanes[hi].Center().X - d.lanes[lo].Center().X
	d.laneGaps = append(d.laneGaps, laneConstraint{lo, hi, width + math.Ceil(extra)})
	return true
}

// When a second tag blocks this one and a neighboring caption
// prevents a flip, clear the caption from the alternate dock.
func (d *diagram) makeEndpointRoom(first, i int, rows []rowRange, field *flightField) bool {
	e := d.timeline[first+i].edge
	var c d2target.Connection
	d.exportMessage(&c, e)
	if field.tagsClear(&c, false) || c.SequenceEndpointSide == "split" {
		return false
	}
	var tags [2]captionObstacle
	for range 2 {
		for k, t := range endpointObstacles(tags[:0], &c, 0) {
			j := d.otherFlightLabel(first, rows, field, t.bounds)
			if j < 0 {
				continue
			}
			m := field.marks[j]
			other := d.timeline[m.row].edge
			tag := d.tagAnchor(e, t.bounds, k == 1 || c.SrcLabel == nil)
			if d.separateAnchors(d.flightAnchor(other, m.bounds), tag) {
				return true
			}
		}
		c.SequenceEndpointSide = endpointSide(&c, true)
	}
	return false
}

func (d *diagram) tagAnchor(e *d2graph.Edge, box bounds, dst bool) flightAnchor {
	end := e.Src
	if dst {
		end = e.Dst
	}
	lane := d.rank[d.owner[end]]
	return flightAnchor{box, lane, lane, 0}
}
