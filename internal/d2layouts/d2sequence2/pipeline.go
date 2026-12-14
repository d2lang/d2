package sequencediagram

import (
	"math"
	"sort"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Check adjacent parts in dispatch order. Once the two ends of every
// pair are in order, only neighboring wires can touch a caption.
func (d *diagram) clearPipelines(pass int) (bool, error) {
	adjusted := false
	for _, it := range d.timeline {
		e := it.edge
		prev := it.previous
		if prev == nil {
			continue
		}
		upper := d2exporter.ToConnection(prev.edge, d.graph.Theme)
		lower := d2exporter.ToConnection(e, d.graph.Theme)
		if separated(&upper, &lower) {
			continue
		}
		if pass == maxReflows {
			return false, timelineError(it.key, "pipelined messages overlap. Leave more time between sends or shorten the captions")
		}
		// A final automatic caption can also go below the wire. In a
		// longer run let the preceding pairs set the lane width first.
		if (prev.previous == nil || pass > 0) && !it.captionBelow && e.Attributes.LabelPosition == nil && it.afterGap == nil && lower.HasLabel() {
			it.captionBelow = true
			d.positionMessageLabel(it)
			lower = d2exporter.ToConnection(e, d.graph.Theme)
			if separated(&upper, &lower) {
				it.below = max(it.below, it.drop+it.above)
				adjusted = true
				continue
			}
			it.captionBelow = false
			d.positionMessageLabel(it)
			lower = d2exporter.ToConnection(e, d.graph.Theme)
		}
		// A wider run reduces the slope across the text. The lane solver
		// shares this constraint across all parts of the pipeline.
		i, j := d.rank[d.owner[e.Src]], d.rank[d.owner[e.Dst]]
		if i > j {
			i, j = j, i
		}
		width := d.lanes[j].Center().X - d.lanes[i].Center().X
		extra := pipelineClearance(upper, lower)
		d.laneGaps = append(d.laneGaps, laneConstraint{i, j, width + float64(extra)})
		adjusted = true
	}
	return adjusted, nil
}

// Test wider lanes on copies so the search cannot move any actual
// endpoint. Pixel rounding is checked again after the lanes settle.
func pipelineClearance(upper, lower d2target.Connection) int {
	for _, c := range []*d2target.Connection{&upper, &lower} {
		a, b := *c.Route[0], *c.Route[1]
		c.Route = []*geo.Point{&a, &b}
	}
	a, b := upper.Route[0], upper.Route[1]
	left, right := min(a.X, b.X), max(a.X, b.X)
	return sort.Search(int(math.Ceil(2*(right-left))), func(n int) bool {
		for _, c := range []*d2target.Connection{&upper, &lower} {
			i := 0
			if c.Route[1].X > c.Route[0].X {
				i = 1
			}
			c.Route[i].X = right + float64(n)
		}
		return separated(&upper, &lower)
	})
}

// Ordered straight segments are closest at one end. Leave room for
// both tips and test each caption only against the segment under it.
func separated(upper, lower *d2target.Connection) bool {
	a, b := upper.Route[0], upper.Route[1]
	c, d := lower.Route[0], lower.Route[1]
	if a.Y > b.Y {
		a, b = b, a
	}
	if c.Y > d.Y {
		c, d = d, c
	}
	gap := (upper.StrokeWidth + lower.StrokeWidth) / 2
	tipHeight := func(wire *d2target.Connection) float64 {
		tip := wire.DstArrow
		if wire.Route[0].Y > wire.Route[1].Y {
			tip = wire.SrcArrow
		}
		_, h := tip.Dimensions(wire.StrokeWidth)
		return h
	}
	// The vertical section of a stroke grows with the slope. Both
	// heads need clearance, including a heavier first message.
	scale := math.Hypot(1, max(math.Abs((b.Y-a.Y)/(b.X-a.X)), math.Abs((d.Y-c.Y)/(d.X-c.X))))
	if c.Y-a.Y <= gap*scale || d.Y-b.Y <= ((tipHeight(upper)+tipHeight(lower))/2+gap)*scale {
		return false
	}
	var first, second [5]captionObstacle
	top := messageObstacles(first[:0], upper, 0)
	bottom := messageObstacles(second[:0], lower, 0)
	for _, x := range top {
		for _, y := range bottom {
			if x.slope != 0 && y.slope != 0 || x.minX >= y.maxX || y.minX >= x.maxX {
				continue
			}
			if x.at(y.bounds).maxY >= y.at(x.bounds).minY {
				return false
			}
		}
	}
	return true
}
