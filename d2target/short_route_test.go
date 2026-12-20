package d2target

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestArrowheadInsetsKeepStraightRouteForward(t *testing.T) {
	for _, end := range []geo.Point{{X: 4}, {X: -6}, {Y: 2}, {X: -1, Y: 2}, {X: 40}} {
		c := BaseConnection()
		c.StrokeWidth, c.DstArrow = 2, TriangleArrowhead
		c.Route = []*geo.Point{{}, &end}
		src, dst := c.ArrowheadAdjustmentsForWidths(2, 2)
		x, y := end.X+dst.X-src.X, end.Y+dst.Y-src.Y
		if x*end.X+y*end.Y <= 0 {
			t.Errorf("insets %v and %v reversed a segment to %v", src, dst, end)
		}
		if end.X == 40 && (src.X != 2 || dst.X != -4) {
			t.Errorf("insets changed on a long wire: %v and %v", src, dst)
		}
	}
}
