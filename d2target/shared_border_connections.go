package d2target

import (
	"slices"

	"github.com/d2lang/d2/lib/label"
)

// SharedBorderConnections returns static shafts that can own part of an underlying
// shape outline. A board-wide label mask can punch a hole in a shaft at any shape,
// in which case the border underneath still needs its own paint.
func SharedBorderConnections(connections []Connection, shapes []Shape, eligible func(int) bool) []Connection {
	if len(connections) == 0 || len(shapes) == 0 {
		return nil
	}
	for i := range shapes {
		s := &shapes[i]
		if s.Type != ShapeClass && s.Type != ShapeSQLTable && s.Label != "" && label.FromString(s.LabelPosition).IsBorder() {
			return nil
		}
	}
	for i := range connections {
		c := &connections[i]
		if c.Opacity != 0 && (c.Label != "" || c.HasStaticIcon()) {
			return nil
		}
	}
	// Only the first compatible run at a given z-index directly follows the
	// shapes. An intervening edge may intentionally cover their border.
	firstAtZ := make(map[int]int)
	var covering []Connection
	for i := range connections {
		c := &connections[i]
		first, seen := firstAtZ[c.ZIndex]
		if seen && first < 0 {
			continue
		}
		if !c.canShareShaft() || !eligible(i) || (seen && (c.Stroke != connections[first].Stroke ||
			c.RenderedStrokeWidth() != connections[first].RenderedStrokeWidth() || !slices.Equal(c.Classes, connections[first].Classes))) {
			firstAtZ[c.ZIndex] = -1
			continue
		}
		if !seen {
			firstAtZ[c.ZIndex] = i
		}
		covering = append(covering, *c)
	}
	return covering
}
