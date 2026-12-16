package d2grid

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// PortLayout describes geometry that isn't visible on the shape-only
// projection. It lives for a single layout, never on the authored graph.
type PortLayout struct {
	// Frame is the root of a projected grid with ports. Its parent
	// can assign more space after the first measurement.
	Frame     *d2graph.Object
	Insets    geo.Spacing
	placement *Placement

	tabs  map[*d2graph.Object]geo.Spacing
	links map[*d2graph.Object][]CrossLabel
}

// Fill finishes the measured port host once the parent has assigned
// its slot. Keep the local origin even if the outer frame moved.
func (p *PortLayout) Fill(ctx context.Context, g *d2graph.Graph, owner *d2graph.Object) error {
	if p == nil || p.placement == nil {
		return nil
	}
	root := p.Frame
	before := root.LayoutInnerBox()
	root.Width, root.Height = owner.Width, owner.Height
	after := root.LayoutInnerBox()
	return p.placement.fillFrame(ctx, g, root, after.TopLeft.X-before.TopLeft.X, after.TopLeft.Y-before.TopLeft.Y)
}

type portKey struct{}

func (p *PortLayout) WithContext(ctx context.Context) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, portKey{}, p)
}

func portLayout(ctx context.Context) *PortLayout {
	p, _ := ctx.Value(portKey{}).(*PortLayout)
	return p
}

func (p *PortLayout) AddTabs(cell *d2graph.Object, tabs geo.Spacing) {
	if p.tabs == nil {
		p.tabs = make(map[*d2graph.Object]geo.Spacing)
	}
	p.tabs[cell] = tabs
}

// The outer layout collapses multiple wires to one edge. Keep their
// individual measurements so the first wire cannot hide a longer label.
func (p *PortLayout) AddWire(a, b *d2graph.Object, edge *d2graph.Edge) {
	if p.links == nil {
		p.links = make(map[*d2graph.Object][]CrossLabel)
	}
	p.links[a] = append(p.links[a], CrossLabel{a: a, b: b, edge: edge, port: true})
}

// Staggered grids lack common track boundaries. Use the largest
// protrusion on each face as the shared minimum before partitioning.
func (p *PortLayout) spaceStaggered(gd *gridDiagram) {
	if p == nil || len(p.tabs) == 0 {
		return
	}
	var m geo.Spacing
	for _, o := range gd.objects {
		s := p.tabs[o]
		m.Left, m.Right = max(m.Left, s.Left), max(m.Right, s.Right)
		m.Top, m.Bottom = max(m.Top, s.Top), max(m.Bottom, s.Bottom)
	}
	if n := m.Left + m.Right; n > 0 {
		gd.horizontalGap = max(gd.horizontalGap, int(math.Ceil(n))+48)
	}
	if n := m.Top + m.Bottom; n > 0 {
		gd.verticalGap = max(gd.verticalGap, int(math.Ceil(n))+48)
	}
}

// Collect protrusions at each track boundary. Spanning cells have ports
// only on their outer faces. A different column can keep its authored gap.
func (p *PortLayout) spaceTabs(gd *gridDiagram, x, y axisTracks) {
	if p == nil || len(p.tabs) == 0 {
		return
	}
	reserve := func(axis axisTracks, gap int, horizontal bool) {
		type faces struct{ before, after float64 }
		var boundary []faces
		for _, o := range gd.objects {
			s := p.tabs[o]
			start, end := s.Left, s.Right
			if !horizontal {
				start, end = s.Top, s.Bottom
			}
			if start+end == 0 {
				continue
			}
			if boundary == nil {
				boundary = make([]faces, len(axis.extra)+1)
			}
			slot := axis.slots[o]
			lead, trail := &boundary[slot.track], &boundary[slot.last+1]
			lead.after = max(lead.after, start)
			trail.before = max(trail.before, end)
		}
		if len(boundary) == 0 {
			return
		}
		if gd.frame != nil {
			first, last := math.Ceil(boundary[0].after), math.Ceil(boundary[len(boundary)-1].before)
			m := &gd.frame.insets
			if horizontal {
				m.Left = max(m.Left, first)
				m.Right = max(m.Right, last)
			} else {
				m.Top = max(m.Top, first)
				m.Bottom = max(m.Bottom, last)
			}
		}
		for i, face := range boundary {
			if i == 0 || i == len(axis.extra) || face.before+face.after == 0 {
				continue
			}
			// Leave a visible run between facing tab markers.
			axis.extra[i] = max(axis.extra[i], math.Ceil(face.before+face.after)+48-float64(gap))
		}
	}
	reserve(x, gd.horizontalGap, true)
	reserve(y, gd.verticalGap, false)
}
