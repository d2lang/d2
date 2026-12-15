package sequencediagram

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

const deleteSize = 16.

// Keep the actor's lane throughout the diagram. Only its header and the
// visible extent of its guide depend on the first and last messages.
type lifetime struct {
	create, delete *d2graph.Object
}

func (d *diagram) registerBoundary(o *d2graph.Object) {
	if d.lifetimes == nil {
		d.lifetimes = make(map[*d2graph.Object]lifetime)
	}
	life := d.lifetimes[o.Parent]
	if o.SequenceLifetimeEvent() == "create" {
		life.create = o
		o.Box = geo.NewBox(geo.NewPoint(0, 0), o.Parent.Width, o.Parent.Height)
	} else {
		life.delete = o
		o.Box = geo.NewBox(geo.NewPoint(0, 0), deleteSize, deleteSize)
	}
	d.lifetimes[o.Parent] = life
}

// Each boundary shares its message row. Reserve its painted height even
// when the arrow has no caption, or another call shares the row.
func (it *item) reserveBoundary(o *d2graph.Object, fromRight bool) {
	var above, below float64
	switch o.SequenceLifetimeEvent() {
	case "create":
		actor := o.Parent
		// Keep the incoming arrowhead clear of automatic corner
		// badges. Authored caption and icon positions take priority.
		if badgeWidth(actor) > 0 && actor.Attributes.LabelPosition == nil && actor.Attributes.IconPosition == nil {
			switch actor.Shape.Value {
			case "", d2target.ShapeRectangle, d2target.ShapeSquare:
				actor.SequenceAppendixLeft = fromRight
			}
		}
		b := objectBounds(actor)
		above, below = actor.Center().Y-b.minY, b.maxY-actor.Center().Y
	case "delete":
		above, below = deleteSize/2, deleteSize/2
	default:
		return
	}
	it.above = math.Max(it.above, above-it.drop)
	it.below = math.Max(it.below, below+it.drop)
}

// A displaced note can widen a lane and reset its header position. Move
// created headers only after that pass, before routing the message tips.
func (d *diagram) placeBoundaries() {
	if len(d.lifetimes) == 0 {
		return
	}
	for _, it := range d.timeline {
		if it.edge == nil {
			continue
		}
		for _, o := range []*d2graph.Object{it.edge.Src, it.edge.Dst} {
			if !o.SequenceBoundary {
				continue
			}
			a := d.owner[o]
			o.TopLeft = geo.NewPoint(a.Center().X-o.Width/2, it.y+it.drop-o.Height/2)
			o.ZIndex = 6
			if o.SequenceLifetimeEvent() == "create" {
				a.TopLeft.Y = o.TopLeft.Y
			}
		}
	}
}

// A label, icon or pinned tooltip on the arrival side is part of the new
// header. Use the same margin to space the lanes and clip the arrow.
func boundaryMargin(o *d2graph.Object, fromLeft bool) float64 {
	if o.SequenceLifetimeEvent() != "create" {
		return 0
	}
	a := o.Parent
	margin := objectMargin(a)
	if a.SequenceCallout != nil {
		b := emptyBounds().withCallout(a)
		if b.minY <= a.Center().Y && a.Center().Y <= b.maxY {
			margin.Left = max(margin.Left, a.TopLeft.X-b.minX)
			margin.Right = max(margin.Right, b.maxX-a.TopLeft.X-a.Width)
		}
	}
	if a.LabelPosition != nil {
		label.FromString(*a.LabelPosition).ReserveBorderHalf(&margin, float64(a.LabelDimensions.Width), float64(a.LabelDimensions.Height))
	}
	if fromLeft {
		return margin.Left
	}
	return margin.Right
}

// If a name or tooltip overhangs the top of a created header, keep the
// message before that overhang. A slanted wire must also pass below it.
func creationClearance(o *d2graph.Object, fromLeft bool, drop float64) (inset, run float64) {
	a := o.Parent
	if o.SequenceLifetimeEvent() != "create" {
		return 0, 0
	}
	box := emptyBounds().withCallout(a)
	if box.maxY > a.TopLeft.Y {
		box = emptyBounds()
	}
	if a.LabelPosition != nil && a.HasLabel() {
		if name := captionBounds(a, label.FromString(*a.LabelPosition)); name.maxY <= a.TopLeft.Y {
			box.include(name)
		}
	}
	extra := a.TopLeft.X - box.minX
	if !fromLeft {
		extra = box.maxX - (a.TopLeft.X + a.Width)
	}
	if extra <= 0 {
		return 0, 0
	}
	// The attachment point is rounded to a pixel when tracing the shape.
	return max(0, extra+label.PADDING-padding), drop * (extra + 1) / max(1, a.Height/2)
}

func (d *diagram) attachBoundary(o *d2graph.Object, point, neighbor *geo.Point) {
	fromLeft := neighbor.X < o.Center().X
	margin := boundaryMargin(o, fromLeft)
	if fromLeft {
		point.X = o.TopLeft.X - margin
	} else {
		point.X = o.TopLeft.X + o.Width + margin
	}
	if margin == 0 && o.SequenceLifetimeEvent() == "create" {
		point.X = shape.TraceToShapeBorder(d.owner[o].ToShape(), point, geo.NewPoint(neighbor.X, point.Y)).X
	}
}
