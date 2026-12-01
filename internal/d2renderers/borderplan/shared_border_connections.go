package borderplan

import (
	"iter"
	"slices"

	"github.com/d2lang/d2/d2target"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// SharedBorderConnections assigns matching paint between the last shapes and
// first connections at each z-index. A short shaft wholly inside a continuous
// rectangle border keeps its markers and hit target, but needs no visible stroke.
// Other compatible shafts can own part of the underlying outlines. The optional
// predicates exclude renderer-specific effects. Callers must validate the
// render target before passing routes and shapes to the planner.
func SharedBorderConnections(connections []d2target.Connection, shapes []d2target.Shape, eligibleEdge, eligibleShape func(int) bool) (covering []*d2target.Connection, borderOwned map[int]bool) {
	if len(connections) == 0 || len(shapes) == 0 {
		return nil, nil
	}
	for i := range shapes {
		s := &shapes[i]
		if s.Type != d2target.ShapeClass && s.Type != d2target.ShapeSQLTable && s.Label != "" && label.FromString(s.LabelPosition).IsBorder() {
			return nil, nil
		}
	}
	for i := range connections {
		c := &connections[i]
		if c.Opacity != 0 && (c.Label != "" || c.HasStaticIcon()) {
			return nil, nil
		}
	}
	// Only the last shape can retain a wire's paint: another shape could
	// cover the border with its fill, label or icon before the wire is drawn.
	lastAtZ := make(map[int]int)
	for i := range shapes {
		s := &shapes[i]
		if last, seen := lastAtZ[s.ZIndex]; !seen || shapes[last].Level <= s.Level {
			lastAtZ[s.ZIndex] = i
		}
	}
	// Most wires never meet a rectangle side. Resolve endpoint widths only
	// for exact candidates whose painted length depends on arrowhead insets.
	var widths map[string]float64
	shapeWidth := func(id string) float64 {
		if widths == nil {
			widths = make(map[string]float64, len(shapes))
			for i := range shapes {
				widths[shapes[i].ID] = shapes[i].RenderedStrokeWidth()
			}
		}
		return widths[id]
	}
	opaque := make(map[string]bool)
	for z, i := range lastAtZ {
		s := &shapes[i]
		if !canShareBorder(s, opaque) || !stripCell(s) || s.Tooltip != "" || s.Link != "" || (eligibleShape != nil && !eligibleShape(i)) {
			delete(lastAtZ, z)
		}
	}
	// Only the first compatible run at a given z-index directly follows the
	// shapes. An intervening edge may intentionally cover their border.
	firstAtZ := make(map[int]int)
	for i := range connections {
		c := &connections[i]
		first, seen := firstAtZ[c.ZIndex]
		if seen && first < 0 {
			continue
		}
		if !canShareShaft(c) || (eligibleEdge != nil && !eligibleEdge(i)) || (seen && (c.Stroke != connections[first].Stroke ||
			c.RenderedStrokeWidth() != connections[first].RenderedStrokeWidth() || !slices.Equal(c.Classes, connections[first].Classes))) {
			firstAtZ[c.ZIndex] = -1
			continue
		}
		if !seen {
			firstAtZ[c.ZIndex] = i
		}
		if j, ok := lastAtZ[c.ZIndex]; ok && rectContainsShaft(&shapes[j], c, shapeWidth) {
			if borderOwned == nil {
				borderOwned = make(map[int]bool)
			}
			borderOwned[i] = true
		} else {
			covering = append(covering, c)
		}
		// A later wire must still paint in front of a hollow marker's fill.
		if !solidMarker(c.SrcArrow) || !solidMarker(c.DstArrow) {
			delete(lastAtZ, c.ZIndex)
		}
	}
	return covering, borderOwned
}

func rectContainsShaft(s *d2target.Shape, c *d2target.Connection, shapeWidth func(string) float64) bool {
	if len(c.Route) != 2 || c.IsCurve || c.Stroke != s.Stroke || c.RenderedStrokeWidth() != s.RenderedStrokeWidth() || !slices.Equal(c.Classes, s.Classes) {
		return false
	}
	a, b := c.Route[0], c.Route[1]
	x, y := float64(s.Pos.X), float64(s.Pos.Y)
	right, bottom := x+float64(s.Width), y+float64(s.Height)
	horizontal := a.Y == b.Y && (a.Y == y || a.Y == bottom)
	vertical := a.X == b.X && (a.X == x || a.X == right)
	if !horizontal && !vertical {
		return false
	}
	src, dst := c.ArrowheadAdjustmentsForWidths(shapeWidth(c.Src), shapeWidth(c.Dst))
	if horizontal {
		start, end := a.X+src.X, b.X+dst.X
		return min(start, end) >= x && max(start, end) <= right
	}
	start, end := a.Y+src.Y, b.Y+dst.Y
	return min(start, end) >= y && max(start, end) <= bottom
}

// Use the same adjusted stroke geometry for both the rectangle and general
// outline planners, including arrowhead insets at the source and destination.
func borderWireCommands(s *d2target.Shape, wires []*d2target.Connection, shapes []d2target.Shape, byID map[string]int) iter.Seq2[geo.Point, d2target.ConnectionPathCommand] {
	return func(yield func(geo.Point, d2target.ConnectionPathCommand) bool) {
		width := func(id string) float64 {
			if i, ok := byID[id]; ok {
				return shapes[i].RenderedStrokeWidth()
			}
			return 0
		}
		for _, c := range wires {
			if c.Stroke != borderInk(s) || c.RenderedStrokeWidth() != s.RenderedStrokeWidth() || !slices.Equal(c.Classes, s.Classes) {
				continue
			}
			var from geo.Point
			for cmd := range c.PathCommands(c.ArrowheadAdjustmentsForWidths(width(c.Src), width(c.Dst))) {
				if cmd.Kind != 'M' && !yield(from, cmd) {
					return
				}
				from = cmd.End
			}
		}
	}
}

// One conservative extent per axis-aligned line makes checking all rectangle
// sides linear. A wire crossing the grid or touching only an endpoint has no
// common length with a divider. Disjoint wires on one line may span a gap.
type wireExtents map[shaftLine][2]float64

func rectWireExtents(wires iter.Seq2[geo.Point, d2target.ConnectionPathCommand]) wireExtents {
	var extents wireExtents
	if wires == nil {
		return nil
	}
	for from, cmd := range wires {
		a, b := from, cmd.End
		var line shaftLine
		var lo, hi float64
		curve := cmd.Kind != 'L'
		switch {
		case a.Y == b.Y && (!curve || (cmd.Control1.Y == a.Y && cmd.Control2.Y == a.Y)):
			line = shaftLine{axis: 'h', at: a.Y}
			lo, hi = min(a.X, b.X), max(a.X, b.X)
			if curve {
				lo, hi = min(lo, cmd.Control1.X, cmd.Control2.X), max(hi, cmd.Control1.X, cmd.Control2.X)
			}
		case a.X == b.X && (!curve || (cmd.Control1.X == a.X && cmd.Control2.X == a.X)):
			line = shaftLine{axis: 'v', at: a.X}
			lo, hi = min(a.Y, b.Y), max(a.Y, b.Y)
			if curve {
				lo, hi = min(lo, cmd.Control1.Y, cmd.Control2.Y), max(hi, cmd.Control1.Y, cmd.Control2.Y)
			}
		default:
			continue
		}
		if extents == nil {
			extents = make(wireExtents)
		}
		if previous, ok := extents[line]; ok {
			lo, hi = min(lo, previous[0]), max(hi, previous[1])
		}
		extents[line] = [2]float64{lo, hi}
	}
	return extents
}

func (e wireExtents) overlaps(axis byte, at, lo, hi int) bool {
	span, ok := e[shaftLine{axis: axis, at: float64(at)}]
	return ok && min(float64(hi), span[1]) > max(float64(lo), span[0])
}
