package d2grid

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A diagonal can turn onto either face. It doesn't by itself require
// an extra lane next to a bottom label, even when all four sides are busy.
func TestGridNameLane(t *testing.T) {
	for _, tc := range []struct {
		name  string
		peers []int
		lane  bool
	}{
		{"four directions", []int{1, 3, 5, 7}, true},
		{"extra side call", []int{1, 3, 5, 7, 3}, true},
		{"diagonals and a return call", []int{0, 8, 3, 3}, false},
		{"diagonal fan out", []int{0, 2, 6, 8}, false},
		{"two bottom calls", []int{1, 3, 5, 7, 7}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, shape := range []string{d2target.ShapeImage, d2target.ShapePerson} {
				gd := gridDiagram{rows: 3, columns: 3, rowDirected: true}
				for range 9 {
					gd.objects = append(gd.objects, &d2graph.Object{Box: geo.NewBox(geo.NewPoint(0, 0), 80, 80)})
				}
				o := gd.objects[4]
				o.Shape.Value = shape
				o.Label.Value = "Incident commander"
				o.LabelDimensions = d2target.TextDimensions{Width: 150, Height: 20}
				var edges []*d2graph.Edge
				for i, j := range tc.peers {
					a, b := o, gd.objects[j]
					if i%2 == 0 {
						a, b = b, a
					}
					edges = append(edges, &d2graph.Edge{Src: a, Dst: b, DstArrow: true})
				}
				gd.planNames(edges)
				if got := o.Width > float64(o.LabelDimensions.Width); got != tc.lane {
					t.Errorf("%s width %v, want a lane beside the label: %v", shape, o.Width, tc.lane)
				}
			}
		})
	}
}
