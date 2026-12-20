package layoutgraph

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

// MinIndexedGridNodes keeps small grids on the direct scans, without index allocations.
const MinIndexedGridNodes = 64

// RouteBounds filters obstacles for a set of candidate segments or label
// positions. Keep boundary contacts and preserve input order. Callers still
// run the exact shape and overlap tests on the remaining candidates.
type RouteBounds struct {
	Left, Top, Right, Bottom float64
}

func NewRouteBounds() RouteBounds {
	return RouteBounds{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
}

func (b *RouteBounds) Include(p *geo.Point) {
	b.Left, b.Top = min(b.Left, p.X), min(b.Top, p.Y)
	b.Right, b.Bottom = max(b.Right, p.X), max(b.Bottom, p.Y)
}

func (b *RouteBounds) IncludeBox(box geo.Box) {
	if box.TopLeft != nil {
		b.Include(box.TopLeft)
		b.Right = max(b.Right, box.TopLeft.X+box.Width)
		b.Bottom = max(b.Bottom, box.TopLeft.Y+box.Height)
	}
}

func (b RouteBounds) Intersects(box geo.Box) bool {
	return box.TopLeft != nil && box.TopLeft.X <= b.Right && box.TopLeft.X+box.Width >= b.Left &&
		box.TopLeft.Y <= b.Bottom && box.TopLeft.Y+box.Height >= b.Top
}

func (b RouteBounds) Contains(box geo.Box, padding float64) bool {
	return box.TopLeft.X-padding >= b.Left && box.TopLeft.Y-padding >= b.Top &&
		box.TopLeft.X+box.Width+padding <= b.Right && box.TopLeft.Y+box.Height+padding <= b.Bottom
}

func (b RouteBounds) Nodes(nodes Nodes, step func() error) (Nodes, error) {
	var near Nodes
	for _, n := range nodes {
		if err := step(); err != nil {
			return nil, err
		}
		if !b.Intersects(n.Box) {
			continue
		}
		near = append(near, n)
	}
	return near, nil
}

func (b RouteBounds) Edges(edges Edges, step func() error) (Edges, error) {
	var near Edges
	for _, e := range edges {
		if err := step(); err != nil {
			return nil, err
		}
		if e == nil {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			if err := step(); err != nil {
				return nil, err
			}
			p, q := e.Points[i-1], e.Points[i]
			if p.X < b.Left && q.X < b.Left || p.X > b.Right && q.X > b.Right ||
				p.Y < b.Top && q.Y < b.Top || p.Y > b.Bottom && q.Y > b.Bottom {
				continue
			}
			near = append(near, e)
			break
		}
	}
	return near, nil
}

// MarkerBounds covers the tip and both wings along the terminal segment.
// The marker starts at the outside of the cell stroke. Keep at least
// a pixel of clearance for the final rounding of the path.
func (e *Edge) MarkerBounds(node *Node, arrow Arrowhead, tip, next *geo.Point) RouteBounds {
	box := NewRouteBounds()
	length, height := e.MarkerSize(arrow)
	if length == 0 {
		return box
	}
	dx, dy := next.X-tip.X, next.Y-tip.Y
	span := math.Hypot(dx, dy)
	if span == 0 {
		return box
	}
	dx, dy = dx/span, dy/span
	length += max(1, node.GridBorder)
	x, y := tip.X+dx*length, tip.Y+dy*length
	box.Include(tip)
	box.Include(&geo.Point{X: x - dy*height/2, Y: y + dx*height/2})
	box.Include(&geo.Point{X: x + dy*height/2, Y: y - dx*height/2})
	return box
}
