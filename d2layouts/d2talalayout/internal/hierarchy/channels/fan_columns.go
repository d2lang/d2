package channels

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/label"
)

// A large fan need not put all its leaves abreast. Stack the leaves
// in columns between the sending and receiving hubs. The closest leaf
// turns first. The others turn at increasing distances, reaching
// distinct ports with one bend each.
type fanColumns struct {
	peers        []*cell
	source, sink *cell
	head, tail   float64
}

// Save the hubs' measured depths before sizeFaces adds side ports for
// the ordinary layout. We only need the front face in this arrangement.
func (p *plan) fanColumns(f *cell) fanColumns {
	if f.node != nil || len(f.rows) < 2 || len(f.rows) > 3 || len(f.loose) > 0 || p.slots != 0 || p.space != nil || len(f.children) < 4 {
		return fanColumns{}
	}
	var c fanColumns
	for i, r := range f.rows {
		if len(r.cells) > 1 {
			if c.peers != nil {
				return fanColumns{}
			}
			c.peers = r.cells
			continue
		}
		if len(r.cells) != 1 || len(r.cells[0].children) != 0 || r.cells[0].node.IsTable() {
			return fanColumns{}
		}
		v := r.cells[0]
		h := p.axesHeight(v.node.Width, v.node.Height)
		switch i {
		case 0:
			c.source, c.head = v, h
		case len(f.rows) - 1:
			c.sink, c.tail = v, h
		default:
			return fanColumns{}
		}
	}
	return c
}

// With only one nontrivial row and exactly one arm to each hub,
// every permutation has the same span and no crossings. Do not
// compare all pairs just to recover the declaration order.
func (c fanColumns) parallel() bool {
	if len(c.peers) == 0 {
		return false
	}
	for _, v := range c.peers {
		if c.source != nil && (len(v.before) != 1 || v.before[0].from != c.source) ||
			c.sink != nil && (len(v.after) != 1 || v.after[0].to != c.sink) {
			return false
		}
	}
	return true
}

func (c fanColumns) pack(p *plan) bool {
	f := p.root
	span, width, height := 0., 0., 0.
	for _, v := range c.peers {
		span += v.w + layoutgraph.NodeGap
		width, height = max(width, v.w), max(height, v.h)
	}
	if span <= spanLimit || !c.parallel() {
		return false
	}
	for _, v := range f.children {
		n := v.node
		if !n.Shape.IsRectangular() || n.Shape.AspectRatio1() || n.IsTable() || n.IsClass() || n.IsImage() || n.HasIconDecoration() || len(n.LoopOffsets) != 0 || n.RigidSize || v.left+v.right+v.top+v.bottom != 0 {
			return false
		}
		if v == c.source || v == c.sink {
			if n.DesiredWidth != nil || n.DesiredHeight != nil {
				return false
			}
			continue
		}
		if n.IsContainer() && (!p.compactStrip(v) || len(v.rows) < 2) {
			return false
		}
		if p.horizontal && c.source != nil && n.IsContainer() && n.Label != nil {
			// The incoming shaft crosses the top edge of the frame.
			// Leave room opposite the first child for the title.
			a := v.before[0].b
			if n.Label.PositionFixed() || a.parent != v || a.y+a.h/2+14+n.Label.Width > v.h {
				return false
			}
		}
	}
	clearance := float64(layoutgraph.ConnectedNodeGap)
	gap := clearance
	for i := range p.wires {
		w := &p.wires[i]
		if w.pitch != 0 || w.edge.IsNestedProxy || w.edge.HasTableColumn() || w.minGap > clearance {
			return false
		}
		if a := w.edge.Label; a != nil {
			if a.PositionFixed() || w.from.parent != f {
				return false
			}
			x, y := p.axes(a.Width+2*float64(a.PadX), a.Height+2*float64(a.PadY))
			gap = max(gap, x+40)
			height = max(height, y+20)
		}
	}
	const pitch = layoutgraph.MinArrowheadClearance
	n := len(c.peers)
	cols := int(math.Ceil(math.Sqrt(float64(n))))
	depth := (n + cols - 1) / cols
	gutter := gap + pitch*float64(depth-1)
	stride := width + gutter*float64(len(f.rows)-1) + layoutgraph.NodeGap
	across := stride*float64(cols) + layoutgraph.NodeGap
	along := float64(depth)*(height+layoutgraph.NodeGap) - layoutgraph.NodeGap + c.head + c.tail + float64(len(f.rows)-1)*clearance
	if c.source != nil {
		across = max(across, c.source.w)
	}
	if c.sink != nil {
		across = max(across, c.sink.w)
	}
	if across > spanLimit || along > spanLimit {
		return false
	}
	f.w, f.h = across, along
	p.columnFan = true
	left, top := float64(layoutgraph.NodeGap), 0.
	hub := func(v *cell, h, y float64) {
		v.w, v.h, v.x, v.y = across, h, across/2, y
		v.node.Width, v.node.Height = p.axes(v.w, v.h)
	}
	if c.source != nil {
		hub(c.source, c.head, 0)
		left += gutter
		top += c.head + clearance
	}
	if c.sink != nil {
		hub(c.sink, c.tail, f.h-c.tail)
	}
	for i, v := range c.peers {
		col := i * cols / n
		row := i - (col*n+cols-1)/cols
		if p.reverse {
			row = depth - 1 - row
		}
		x := float64(col)*stride + left
		v.x = x + width/2
		v.y = top + float64(row)*(height+layoutgraph.NodeGap) + (height-v.h)/2
		if c.source != nil {
			if p.horizontal && v.node.IsContainer() && v.node.Label != nil {
				v.node.Label.Position = label.InsideTopRight
				if p.reverse {
					v.node.Label.Position = label.InsideTopLeft
				}
			}
			l := v.before[0]
			l.mid = x - gap/2
			l.sideB, l.dx = l.b.h/2, x-gap-float64(row)*pitch-c.source.x
		}
		if c.sink != nil {
			l := v.after[0]
			l.mid = x + width + gap/2
			l.sideA, l.ex = l.a.h/2, x+width+gap+float64(depth-1-row)*pitch-c.sink.x
		}
	}
	return true
}
