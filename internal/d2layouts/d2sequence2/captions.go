package sequencediagram

import (
	"math"
	"slices"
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
	obstacles := make([]captionObstacle, 0, 2*len(d.timeline)+len(d.groups))
	for i, it := range d.timeline {
		e := it.edge
		if e == nil {
			continue
		}
		c := d2exporter.ToConnection(e, d.graph.Theme)
		if c.Opacity <= 0 {
			continue
		}
		// Check individual horizontal legs, including both sides of a
		// self-call. The space between its two legs remains usable.
		radius := c.StrokeWidth / 2
		for j := 1; j < len(e.Route); j++ {
			a, b := e.Route[j-1], e.Route[j]
			if a.Y == b.Y {
				leg := bounds{min(a.X, b.X), a.Y - radius, max(a.X, b.X), a.Y + radius}
				obstacles = append(obstacles, captionObstacle{leg, i})
			}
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
		if g.IsSequenceDiagramBranch() {
			// Moving a caption to the left of the first actor can move
			// the frame edge and take the guard with it. Keep the space
			// between the frame inset and the guard clear in either layout.
			b := objectBounds(g)
			b.minX = math.Min(b.minX, g.Parent.TopLeft.X)
			obstacles = append(obstacles, captionObstacle{b, i})
			continue
		}
		text := captionBounds(g, label.FromString(*g.LabelPosition))
		shape := d2target.Shape{SequenceRole: "group", LabelPosition: *g.LabelPosition}
		shape.LabelWidth, shape.LabelHeight = g.LabelDimensions.Width, g.LabelDimensions.Height
		box := shape.LabelFillBox(geo.NewPoint(text.minX, text.minY))
		b := bounds{box.TopLeft.X, box.TopLeft.Y, box.TopLeft.X + box.Width, box.TopLeft.Y + box.Height}
		obstacles = append(obstacles, captionObstacle{b, i})
	}
	return obstacles
}

func (b bounds) overlaps(other bounds) bool {
	return b.minX < other.maxX && b.maxX > other.minX && b.minY < other.maxY && b.maxY > other.minY
}

// Try the other side before adding space. Explicit captions get first
// choice. Nested spans on the same actor can have the very same midpoint,
// so reserve a side as soon as we place each label.
func (d *diagram) clearSpanCaptions() bool {
	var obstacles []captionObstacle
	reserved := make(map[*d2graph.Object][]bounds)
	for _, s := range d.spans {
		if s.HasLabel() && s.Attributes.LabelPosition != nil {
			owner := d.owner[s]
			reserved[owner] = append(reserved[owner], captionBounds(s, label.FromString(*s.LabelPosition)))
		}
	}
	type conflict struct {
		span *d2graph.Object
		box  bounds
	}
	var conflicts []conflict
	changed := false
	for _, s := range d.spans {
		if !s.HasLabel() || s.Attributes.LabelPosition != nil {
			continue
		}
		if obstacles == nil {
			obstacles = d.captionObstacles()
		}
		owner := d.owner[s]
		var chosen label.Position
		var box bounds
		clear := false
		for _, pos := range []label.Position{
			label.OutsideRightMiddle, label.OutsideLeftMiddle,
			label.OutsideRightTop, label.OutsideRightBottom,
			label.OutsideLeftTop, label.OutsideLeftBottom,
		} {
			// Only use an end of the bar when nested labels have taken
			// both middle positions. Prefer a local row gap otherwise.
			if pos == label.OutsideRightTop && chosen != label.Unset {
				break
			}
			candidate := captionBounds(s, pos)
			if slices.ContainsFunc(reserved[owner], candidate.overlaps) {
				continue
			}
			if chosen == label.Unset {
				chosen, box = pos, candidate
			}
			if !slices.ContainsFunc(obstacles, func(b captionObstacle) bool { return candidate.overlaps(b.bounds) }) {
				chosen, box, clear = pos, candidate, true
				break
			}
		}
		if chosen == label.Unset {
			continue
		}
		if chosen != label.OutsideRightMiddle {
			position := chosen.String()
			s.LabelPosition = &position
			changed = true
		}
		reserved[owner] = append(reserved[owner], box)
		if !clear && (chosen == label.OutsideRightMiddle || chosen == label.OutsideLeftMiddle) {
			conflicts = append(conflicts, conflict{s, box})
		}
	}
	for _, c := range conflicts {
		// Nested labels can move together when a gap grows. Reserve
		// clearance for both sides of the same activation interval.
		for _, b := range reserved[d.owner[c.span]] {
			if c.box.minY < b.maxY && c.box.maxY > b.minY {
				c.box.include(b)
			}
		}
		if d.openCaptionGap(c.span, c.box, obstacles) {
			changed = true
		}
	}
	return changed
}

// Open the automatic gap nearest the midpoint, retaining any shared
// row. The activation extends across that gap, so its label moves
// half as far as the messages below it.
func (d *diagram) openCaptionGap(s *d2graph.Object, box bounds, obstacles []captionObstacle) bool {
	mid := s.Center().Y
	i := sort.Search(len(d.timeline), func(i int) bool { return d.timeline[i].y >= mid })
	if i == 0 || i == len(d.timeline) || d.timeline[i].fixedGap || s.HeightAttr != nil {
		return false
	}
	// A lone event has no gap inside its activation.
	if d.timeline[i-1].y < s.TopLeft.Y+spanPadding || d.timeline[i].y > s.TopLeft.Y+s.Height-spanPadding {
		return false
	}
	var extra float64
	for _, b := range obstacles {
		if b.minX >= box.maxX || b.maxX <= box.minX {
			continue
		}
		if b.row < i {
			extra = math.Max(extra, b.maxY+label.PADDING-box.minY)
		} else {
			extra = math.Max(extra, box.maxY+label.PADDING-b.minY)
		}
	}
	it := d.timeline[i]
	it.captionGap = math.Max(it.captionGap, math.Ceil(2*extra))
	return extra > 0
}
