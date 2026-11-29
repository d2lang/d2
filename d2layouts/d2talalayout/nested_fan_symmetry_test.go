package d2talalayout_test

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

// Reflect the complete route including both bends, not just the terminal
// boxes. Changing hub degree, flow axis or edge direction must preserve it.
func TestNestedFanMirrorGeometry(t *testing.T) {
	for _, dir := range []string{"right", "down", "left", "up"} {
		for _, count := range []int{3, 4, 5} {
			for _, incoming := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/incoming=%t", dir, count, incoming), func(t *testing.T) {
					var src strings.Builder
					fmt.Fprintf(&src, "shape: hierarchy\ndirection: %s\n", dir)
					for i := range count {
						fmt.Fprintf(&src, "panel%d: {first -> next -> final}\n", i)
						if incoming {
							fmt.Fprintf(&src, "panel%d.final -> hub\n", i)
						} else {
							fmt.Fprintf(&src, "hub -> panel%d.first\n", i)
						}
					}
					d := compileRoutingDiagram(t, t.Context(), src.String(), 1, nil)
					axes := func(p *geo.Point) (flow, cross float64) {
						if dir == "left" || dir == "right" {
							return p.X, p.Y
						}
						return p.Y, p.X
					}
					var center float64
					for _, s := range d.Shapes {
						if s.ID == "hub" {
							_, center = axes(geo.NewPoint(float64(s.Pos.X)+float64(s.Width)/2, float64(s.Pos.Y)+float64(s.Height)/2))
							break
						}
					}
					var routes [][]*geo.Point
					for _, e := range d.Connections {
						if e.Src == "hub" || e.Dst == "hub" {
							routes = append(routes, e.Route)
						}
					}
					if len(routes) != count {
						t.Fatalf("got %d fan routes, want %d", len(routes), count)
					}
					far := func(p []*geo.Point) float64 {
						i := len(p) - 1
						if incoming {
							i = 0
						}
						_, c := axes(p[i])
						return c
					}
					sort.Slice(routes, func(i, j int) bool { return far(routes[i]) < far(routes[j]) })
					for i := 0; i < (count+1)/2; i++ {
						a, b := routes[i], routes[count-1-i]
						if len(a) != len(b) {
							t.Fatalf("pair %d has different route lengths (%d and %d points)", i, len(a), len(b))
						}
						for j := range a {
							f, c := axes(a[j])
							g, k := axes(b[j])
							if math.Abs(f-g) > 1 || math.Abs(c+k-2*center) > 1.001 {
								t.Fatalf("pair %d at vertex %d does not mirror across %.2f: (%g,%g), (%g,%g)", i, j, center, f, c, g, k)
							}
						}
					}
					if crossings := fanRouteCrossings(d.Connections); crossings != 0 {
						t.Errorf("unexpected %d interior crossings", crossings)
					}
				})
			}
		}
	}
}
