package sequencediagram

import (
	"math"
	"sort"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Keep the row index alongside the painted bounds. If an activation has
// no free side, we must know which captions move when we open a gap.
type captionObstacle struct {
	bounds
	row int
}

func captionBounds(o *d2graph.Object, position label.Position) bounds {
	w, h := float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)
	p := position.GetPointOnBox(o.Box, label.PADDING, w, h)
	return bounds{p.X, p.Y, p.X + w, p.Y + h}
}

func (d *diagram) captionObstacles() []captionObstacle {
	obstacles := make([]captionObstacle, 0, len(d.timeline)+len(d.groups))
	for i, it := range d.timeline {
		e := it.edge
		if e == nil || (e.Label.Value == "" && e.SequenceNumber == 0 && !hasEndpointLabels(e)) {
			continue
		}
		c := d2exporter.ToConnection(e, d.graph.Theme)
		if c.Opacity <= 0 {
			continue
		}
		if c.HasLabel() {
			p := c.GetLabelTopLeft()
			x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
			obstacles = append(obstacles, captionObstacle{bounds{x, y, x + w, y + h}, i})
		}
		for k, t := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
			if t == nil {
				continue
			}
			p := c.GetArrowheadLabelPosition(k == 1)
			obstacles = append(obstacles, captionObstacle{bounds{p.X, p.Y, p.X + float64(t.LabelWidth), p.Y + float64(t.LabelHeight)}, i})
		}
	}
	// Frame tabs may cross an activation bar but must not cover its text.
	// Leave the divider edges for the final placement.
	d.placeMessageGroups(false)
	for _, g := range d.groups {
		if !g.HasLabel() {
			continue
		}
		i := sort.Search(len(d.timeline), func(i int) bool { return d.timeline[i].y >= d.frameTop[g] })
		text := captionBounds(g, label.FromString(*g.LabelPosition))
		shape := d2target.Shape{SequenceRole: "group", LabelPosition: *g.LabelPosition}
		if g.IsSequenceDiagramBranch() {
			shape.SequenceRole = "branch"
		}
		shape.LabelWidth, shape.LabelHeight = g.LabelDimensions.Width, g.LabelDimensions.Height
		box := shape.LabelFillBox(geo.NewPoint(text.minX, text.minY))
		b := bounds{box.TopLeft.X, box.TopLeft.Y, box.TopLeft.X + box.Width, box.TopLeft.Y + box.Height}
		obstacles = append(obstacles, captionObstacle{b, i})
	}
	return obstacles
}

// Try the other side before adding space. Do not move an author's explicit
// caption or change the time between explicitly spaced messages.
func (d *diagram) clearSpanCaptions() bool {
	var obstacles []captionObstacle
	changed := false
	for _, s := range d.spans {
		if !s.HasLabel() || s.Attributes.LabelPosition != nil || s.LabelPosition == nil || *s.LabelPosition != label.OutsideRightMiddle.String() {
			continue
		}
		if obstacles == nil {
			obstacles = d.captionObstacles()
		}
		right := captionBounds(s, label.OutsideRightMiddle)
		left := captionBounds(s, label.OutsideLeftMiddle)
		blockedLeft, blockedRight := false, false
		for _, b := range obstacles {
			if b.minY >= right.maxY || b.maxY <= right.minY {
				continue
			}
			blockedRight = blockedRight || b.minX < right.maxX && b.maxX > right.minX
			blockedLeft = blockedLeft || b.minX < left.maxX && b.maxX > left.minX
		}
		if !blockedRight {
			continue
		}
		if !blockedLeft {
			position := label.OutsideLeftMiddle.String()
			s.LabelPosition = &position
			changed = true
			continue
		}
		// Open the automatic gap nearest the midpoint, retaining any shared
		// row. The activation extends across that gap, so its label moves
		// half as far as the messages below it.
		mid := s.Center().Y
		i := sort.Search(len(d.timeline), func(i int) bool { return d.timeline[i].y >= mid })
		if i == 0 || i == len(d.timeline) || d.timeline[i].fixedGap || s.HeightAttr != nil {
			continue
		}
		// A lone event has no gap inside its activation.
		if d.timeline[i-1].y < s.TopLeft.Y+spanPadding || d.timeline[i].y > s.TopLeft.Y+s.Height-spanPadding {
			continue
		}
		var extra float64
		for _, b := range obstacles {
			if b.minX >= right.maxX || b.maxX <= right.minX {
				continue
			}
			if b.row < i {
				extra = math.Max(extra, b.maxY+label.PADDING-right.minY)
			} else {
				extra = math.Max(extra, right.maxY+label.PADDING-b.minY)
			}
		}
		if extra > 0 {
			it := d.timeline[i]
			it.captionGap = math.Max(it.captionGap, math.Ceil(2*extra))
			changed = true
		}
	}
	return changed
}
