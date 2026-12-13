package sequencediagram

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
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
func (it *item) reserveBoundary(o *d2graph.Object) {
	var above, below float64
	switch o.SequenceLifetimeEvent() {
	case "create":
		margin, _ := o.Parent.Spacing()
		above, below = o.Height/2+margin.Top, o.Height/2+margin.Bottom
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

func (d *diagram) attachBoundary(o *d2graph.Object, point, neighbor *geo.Point) {
	if neighbor.X < o.Center().X {
		point.X = o.TopLeft.X
	} else {
		point.X = o.TopLeft.X + o.Width
	}
	if o.SequenceLifetimeEvent() == "create" {
		point.X = shape.TraceToShapeBorder(d.owner[o].ToShape(), point, geo.NewPoint(neighbor.X, point.Y)).X
	}
}
