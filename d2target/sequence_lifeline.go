package d2target

import (
	"math"
	"sort"

	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// SequenceDeletePath draws both diagonals as one stroke so that opacity
// applies once at their intersection. Keep the round caps inside the marker.
func (s Shape) SequenceDeletePath() []geo.PathCommand {
	inset := s.StrokeWidth / 2
	left, top := float64(s.Pos.X)+inset, float64(s.Pos.Y)+inset
	right, bottom := float64(s.Pos.X+s.Width)-inset, float64(s.Pos.Y+s.Height)-inset
	return []geo.PathCommand{
		{Kind: geo.PathCommandMove, End: geo.Point{X: left, Y: top}},
		{Kind: geo.PathCommandLine, End: geo.Point{X: right, Y: bottom}},
		{Kind: geo.PathCommandMove, End: geo.Point{X: right, Y: top}},
		{Kind: geo.PathCommandLine, End: geo.Point{X: left, Y: bottom}},
	}
}

// SequenceLabelGap clears a stroke or activation beneath a caption in diagram coordinates.
type SequenceLabelGap struct {
	geo.Box
	Opacity float64
}

// LabelMasksStroke reports whether the main caption contributes a knockout.
// Rich content can supply its own ink. Legacy labels keep their existing masks.
func (c *Connection) LabelMasksStroke(paintVisible func(string) bool) bool {
	return c.HasLabel() && (c.SequenceRole != "message" || c.Language != "" ||
		paintVisible(c.GetFontColor()) || paintVisible(c.Fill))
}

// SequenceLifelineLabelGaps returns stroke masks keyed by connection index. Keeping
// the original route intact preserves the phase of its dashes and its animation.
func (d *Diagram) SequenceLifelineLabelGaps(sketch bool, paintVisible func(string) bool) map[int][]SequenceLabelGap {
	lifelines, _ := d.sequenceLabelGaps(sketch, paintVisible, false)
	return lifelines
}

// SequenceLabelGaps returns gaps in connection strokes and activation bars.
// Only outside captions on events, repeated headers and notes can cut a bar.
func (d *Diagram) SequenceLabelGaps(sketch bool, paintVisible func(string) bool) (map[int][]SequenceLabelGap, map[string][]SequenceLabelGap) {
	return d.sequenceLabelGaps(sketch, paintVisible, true)
}

func (d *Diagram) sequenceLabelGaps(sketch bool, paintVisible func(string) bool, messages bool) (map[int][]SequenceLabelGap, map[string][]SequenceLabelGap) {
	if paintVisible == nil {
		paintVisible = color.PaintVisibleThroughout
	}
	// A long lifeline can share a column with thousands of short bars.
	// Index their vertical intervals separately so the lifeline cannot
	// keep every preceding bar in the search for each message label.
	const (
		lifeline = iota
		activation
	)
	type segment struct {
		index                          int // connection or shape index
		top, bottom, maxBottom, radius float64
	}
	type column [2][]segment
	columns := make(map[float64]*column)
	var xs []float64
	var maxRadius float64
	index := func(x float64, kind int, s segment) {
		col := columns[x]
		if col == nil {
			xs = append(xs, x)
			col = &column{}
			columns[x] = col
		}
		maxRadius = math.Max(maxRadius, s.radius)
		col[kind] = append(col[kind], s)
	}
	for i := range d.Shapes {
		bar := &d.Shapes[i]
		if bar.SequenceRole != "span" || bar.Opacity <= 0 {
			continue
		}
		pos := bar.RenderedPosition()
		w, h := float64(bar.Width)/2, float64(bar.Height)
		margin := bar.StrokeWidth / 2
		if sketch {
			margin += sketchLineDeviation(h, bar.Animated)
		}
		index(pos.X+w, activation, segment{index: i, top: pos.Y - margin, bottom: pos.Y + h + margin, radius: w + margin})
	}
	hasTags := false
	for i := range d.Connections {
		c := &d.Connections[i]
		if messages && c.SequenceRole == "message" && (c.SrcLabel != nil || c.DstLabel != nil) {
			hasTags = true
		}
		if c.SequenceRole != "lifeline" || c.Opacity <= 0 || len(c.Route) != 2 || c.StrokeWidth <= 0 || !paintVisible(c.Stroke) {
			continue
		}
		a, b := c.Route[0], c.Route[1]
		if a == nil || b == nil || a.X != b.X {
			continue
		}
		radius := c.StrokeWidth / 2
		if sketch {
			radius += sketchLineDeviation(math.Abs(b.Y-a.Y), c.Animated)
		}
		index(a.X, lifeline, segment{index: i, top: math.Min(a.Y, b.Y), bottom: math.Max(a.Y, b.Y), radius: radius})
	}
	if len(xs) == 0 && !hasTags {
		return nil, nil
	}
	sort.Float64s(xs)
	// Notes can split a single actor's lifeline into many disjoint segments.
	// Search by both column and row, including coincident columns on nested boards.
	for _, col := range columns {
		for _, segments := range col {
			if len(segments) > 1 {
				sort.Slice(segments, func(i, j int) bool { return segments[i].top < segments[j].top })
			}
			bottom := math.Inf(-1)
			for i := range segments {
				bottom = math.Max(bottom, segments[i].bottom)
				segments[i].maxBottom = bottom
			}
		}
	}
	gaps := make(map[int][]SequenceLabelGap)
	var activations map[string][]SequenceLabelGap
	var endpoints []endpointGap
	add := func(tl *geo.Point, text *Text, opacity float64, clip *MotionClip, outside label.Position, endpoint int) {
		if tl == nil || text.LabelWidth <= 0 || text.LabelHeight <= 0 {
			return
		}
		const padding = 2
		left, top := tl.X-padding, tl.Y-padding
		right, bottom := tl.X+float64(text.LabelWidth)+padding, tl.Y+float64(text.LabelHeight)+padding
		// Include the short space between an event and its caption so a
		// sliver of the activation doesn't protrude from the event's outline.
		switch outside {
		case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
			top = tl.Y - label.PADDING
		case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
			bottom = tl.Y + float64(text.LabelHeight) + label.PADDING
		}
		if clip != nil {
			left, top = math.Max(left, float64(clip.X)), math.Max(top, float64(clip.Y))
			right, bottom = math.Min(right, float64(clip.X+clip.Width)), math.Min(bottom, float64(clip.Y+clip.Height))
			if left >= right || top >= bottom {
				return
			}
		}
		gap := SequenceLabelGap{Box: *geo.NewBox(geo.NewPoint(left, top), right-left, bottom-top), Opacity: opacity}
		if endpoint >= 0 && messages {
			// A clip may cut through the label itself. Test the visible
			// ink, but keep the same padded mask as the lifeline.
			x, y := max(tl.X, left), max(tl.Y, top)
			w := min(tl.X+float64(text.LabelWidth), right) - x
			h := min(tl.Y+float64(text.LabelHeight), bottom) - y
			if w > 0 && h > 0 {
				ink := geo.Box{TopLeft: geo.NewPoint(x, y), Width: w, Height: h}
				endpoints = append(endpoints, endpointGap{mask: gap, ink: ink, owner: endpoint})
			}
		}
		for _, x := range xs[sort.SearchFloat64s(xs, left-maxRadius):] {
			if x-maxRadius >= right {
				break
			}
			for kind, segments := range columns[x] {
				if len(segments) == 0 || kind == activation && outside == label.Unset {
					continue
				}
				start := sort.Search(len(segments), func(i int) bool { return segments[i].maxBottom > top })
				for _, s := range segments[start:] {
					if s.top >= bottom {
						break
					}
					if s.bottom <= top || x+s.radius <= left || x-s.radius >= right {
						continue
					}

					if kind == lifeline {
						gaps[s.index] = append(gaps[s.index], gap)
						continue
					}
					if activations == nil {
						activations = make(map[string][]SequenceLabelGap)
					}
					id := d.Shapes[s.index].ID
					activations[id] = append(activations[id], gap)
				}
			}
		}
	}
	for i := range d.Shapes {
		s := &d.Shapes[i]
		if s.SequenceRole == "" || s.Label == "" || s.Opacity <= 0 || !paintVisible(s.GetFontColor()) {
			continue
		}
		position := label.FromString(s.LabelPosition)
		if position == label.Unset && (s.Language == "markdown" || s.Language == "latex") {
			position = label.InsideMiddleCenter
		}
		box := s.LabelBox(position, s.Geometry())
		tl := s.LabelTopLeft(position, box)
		if p := s.MotionOffset; p != nil && tl != nil {
			tl.X += p.X
			tl.Y += p.Y
		}
		outside := label.Unset
		if position.IsOutside() && (s.SequenceRole == "event" || s.SequenceRole == "repeat" || s.SequenceRole == "note") {
			outside = position
		}
		add(tl, &s.Text, s.Opacity, s.MotionClip, outside, -1)
	}
	for i := range d.Connections {
		c := &d.Connections[i]
		if c.SequenceRole != "message" || c.Opacity <= 0 || len(c.Route) < 2 {
			continue
		}
		opacity := c.Opacity
		if c.MotionLabel != nil {
			opacity *= c.MotionLabel.Opacity
		}
		if opacity > 0 && c.LabelMasksStroke(paintVisible) {
			if tl := c.GetLabelTopLeft(); tl != nil {
				add(geo.NewPoint(math.Round(tl.X), math.Round(tl.Y)), &c.Text, opacity, c.MotionClip, label.Unset, -1)
			}
		}
		for end, t := range []*Text{c.SrcLabel, c.DstLabel} {
			if t == nil || t.Label == "" {
				continue
			}
			labelOpacity := c.Opacity
			if t.LabelOpacity != nil {
				labelOpacity *= *t.LabelOpacity
			}
			if labelOpacity <= 0 {
				continue
			}
			textVisible := t.Color == "" || paintVisible(t.Color)
			pillVisible := t.HasEndpointLabelPill() &&
				((t.LabelFill != "" && paintVisible(t.LabelFill)) ||
					(t.HasEndpointLabelStroke() && paintVisible(t.LabelStroke)))
			if textVisible || pillVisible {
				add(c.GetArrowheadLabelPosition(end == 1), t, labelOpacity, c.MotionClip, label.Unset, i)
			}
		}
	}
	if len(endpoints) > 0 {
		d.clearEndpointStrokes(endpoints, gaps, paintVisible)
	}
	return gaps, activations
}

// A later stroke can run through a label on an earlier arrowhead, even
// when the background of the label is opaque. Index just the visible
// labels, so diagrams with ordinary messages need no second scan.
type endpointGap struct {
	mask      SequenceLabelGap
	ink       geo.Box
	owner     int
	maxBottom float64
}

func (d *Diagram) clearEndpointStrokes(tags []endpointGap, gaps map[int][]SequenceLabelGap, paintVisible func(string) bool) {
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].ink.TopLeft.Y < tags[j].ink.TopLeft.Y })
	bottom := math.Inf(-1)
	for i := range tags {
		tag := &tags[i]
		bottom = max(bottom, tag.ink.TopLeft.Y+tag.ink.Height)
		tag.maxBottom = bottom
	}
	for i := range d.Connections {
		c := &d.Connections[i]
		if c.SequenceRole != "message" || c.Opacity <= 0 || c.StrokeWidth <= 0 || len(c.Route) < 2 || !paintVisible(c.Stroke) {
			continue
		}
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, p := range c.Route {
			if p != nil {
				lo = min(lo, p.Y)
				hi = max(hi, p.Y)
			}
		}
		first := sort.Search(len(tags), func(j int) bool { return tags[j].maxBottom > lo })
		for j := first; j < len(tags) && tags[j].ink.TopLeft.Y < hi; j++ {
			t := &tags[j]
			if t.owner == i || t.ink.TopLeft.Y+t.ink.Height <= lo {
				continue
			}
			// A self-call can cross the same fading label twice. Apply
			// its opacity only once to the path.
			for k := 1; k < len(c.Route); k++ {
				a, b := c.Route[k-1], c.Route[k]
				if a == nil || b == nil || t.ink.TopLeft.X >= max(a.X, b.X) || t.ink.TopLeft.X+t.ink.Width <= min(a.X, b.X) {
					continue
				}
				if t.ink.Contains(a) || t.ink.Intersects(geo.Segment{Start: a, End: b}, 0) {
					gaps[i] = append(gaps[i], t.mask)
					break
				}
			}
		}
	}
}
