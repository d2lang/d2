package label

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestOutsideCorners(t *testing.T) {
	box := geo.NewBox(geo.NewPoint(100, 50), 10, 8)
	for _, tc := range []struct {
		position, mirrored, transposed Position
		x, y                           float64
	}{
		{OutsideCornerNW, OutsideCornerSE, OutsideCornerNW, 65, 33},
		{OutsideCornerNE, OutsideCornerSW, OutsideCornerSW, 115, 33},
		{OutsideCornerSE, OutsideCornerNW, OutsideCornerSE, 115, 63},
		{OutsideCornerSW, OutsideCornerNE, OutsideCornerNE, 65, 63},
	} {
		t.Run(tc.position.String(), func(t *testing.T) {
			p := FromString(tc.position.String())
			if p != tc.position || !p.IsOutside() || !p.IsShapePosition() || p.IsEdgePosition() {
				t.Fatalf("invalid outside shape position %v", p)
			}
			if p.Mirrored() != tc.mirrored || p.Transposed() != tc.transposed {
				t.Errorf("got mirror %v and transpose %v", p.Mirrored(), p.Transposed())
			}
			if pt := p.GetPointOnBox(box, 5, 30, 12); pt.X != tc.x || pt.Y != tc.y {
				t.Errorf("top left = %v, want (%v, %v)", pt, tc.x, tc.y)
			}
		})
	}
}
