package d2grid

import (
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// PlaceHeadings makes room for links that were absent when each cell
// was laid out. Only move automatic titles blocking an entry from above.
func (p *Placement) PlaceHeadings(g *d2graph.Graph, cross []*d2graph.Edge) {
	if !p.gd.canInspectRoutes(len(g.Edges)) {
		return
	}
	type span struct{ left, right float64 }
	targets := make(map[cellPair]span)
	var fixed []geo.Box
	for _, e := range cross {
		above, child := e.Src, e.Dst
		if above.Parent != g.Root {
			above, child = child, above
		}
		frame := child.Parent
		if above.Parent != g.Root || frame == nil || frame.Parent != g.Root || above.TopLeft.Y+above.Height > frame.TopLeft.Y ||
			frame.Attributes.LabelPosition != nil || frame.LabelPosition == nil || *frame.LabelPosition != label.InsideTopCenter.String() ||
			frame.Icon != nil || frame.Tooltip != nil || frame.Link != nil || !plainCell(frame) || frame.IsSequenceDiagram() {
			continue
		}
		key := cellPair{above, frame}
		x := child.Center().X
		s, ok := targets[key]
		if !ok {
			s = span{x, x}
		}
		targets[key] = span{min(s.left, x), max(s.right, x)}
		// A compact frame may have just enough space for a title.
		// Keep the new position clear of the children's arrowheads.
		src, dst := e.Arrowheads()
		if child == e.Src {
			dst = src
		}
		if dst != d2target.NoArrowhead {
			tip := geo.NewPoint(x, child.TopLeft.Y)
			fixed = append(fixed, markerBox(e, child, dst, tip, geo.NewPoint(x, tip.Y-1)))
		}
	}
	// One source above a row can use a single centered stem, even
	// when its children extend beyond its face. Independent sources
	// need separate openings, and can leave the middle clear.
	entries := make(map[*d2graph.Object][]float64)
	for pair, s := range targets {
		above, frame := pair.a, pair.b
		x := max(s.left, min(above.Center().X, s.right))
		if x >= above.TopLeft.X && x <= above.TopLeft.X+above.Width {
			entries[frame] = append(entries[frame], x)
		}
	}
	if len(entries) == 0 {
		return
	}
	// Include previously routed arrows, captions and icons in the
	// occupied area. The cross-cell links have no routes yet.
	for _, e := range g.Edges {
		if len(e.Route) >= 2 {
			l, t, r, b := routeBounds(e)
			fixed = append(fixed, geo.Box{TopLeft: geo.NewPoint(l, t), Width: r - l, Height: b - t})
		}
	}
	for frame, lanes := range entries {
		b := panelHeading(frame)
		blocksEntry := func(x float64) bool {
			return x >= b.TopLeft.X-label.PADDING && x <= b.TopLeft.X+b.Width+label.PADDING
		}
		if b.TopLeft == nil || !slices.ContainsFunc(lanes, blocksEntry) {
			continue
		}
		// Keep the title in the measured band, above every child
		// (including its outside decorations).
		bottom := b.TopLeft.Y + b.Height + label.PADDING
		if slices.ContainsFunc(frame.ChildrenArray, func(child *d2graph.Object) bool {
			return child.TopLeft.Y-child.GetMargin().Top < bottom
		}) {
			continue
		}
		for _, pos := range [...]label.Position{label.InsideTopLeft, label.InsideTopRight} {
			b.TopLeft = pos.GetPointOnBox(frame.Box, label.PADDING, b.Width, b.Height)
			if !slices.ContainsFunc(lanes, blocksEntry) && !slices.ContainsFunc(fixed, b.Overlaps) {
				frame.LabelPosition = new(pos.String())
				break
			}
		}
	}
}
