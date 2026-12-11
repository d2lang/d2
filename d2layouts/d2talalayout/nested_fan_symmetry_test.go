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
					// The keyword ranks only the scope it is written on, so the
					// panels have it too, with the diagram's direction.
					fmt.Fprintf(&src, "shape: hierarchy\ndirection: %s\n***: {&leaf: false; shape: hierarchy; direction: %s}\n", dir, dir)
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

// These scopes are too shallow to infer a hierarchy in isolation. In free
// placement one branch used to sit beside the hub, the other below it.
func TestMatchingBranchesShareLevels(t *testing.T) {
	const arm = `{
  entry.class: pic
  inner: { one.class: pic; two.class: pic }
  entry -> inner.one: first consumer
  entry -> inner.two: second consumer
}`
	d := compileDefaultMode(t, `
classes.pic: { shape: image; icon: https://example.com/icon.svg }
start.class: pic
start -> group.hub
group: {
  hub.class: pic
  east: `+arm+`
  west: `+arm+`
  hub -> east.entry: east cluster entry
  hub -> west.entry: west cluster entry
}`)
	hub, _ := shapeCenter(shapeByID(t, d, "group.hub"))
	for _, suffix := range []string{"", ".entry", ".inner", ".inner.one", ".inner.two"} {
		a := shapeByID(t, d, "group.east"+suffix)
		b := shapeByID(t, d, "group.west"+suffix)
		if a.Pos.Y != b.Pos.Y || a.Height != b.Height {
			t.Errorf("%s and %s have different vertical spans: %d + %d and %d + %d", a.ID, b.ID, a.Pos.Y, a.Height, b.Pos.Y, b.Height)
		}
		if suffix == ".entry" {
			x, _ := shapeCenter(a)
			y, _ := shapeCenter(b)
			if math.Abs((x+y)/2-hub) > 1 {
				t.Errorf("hub at %g is off center between %g and %g", hub, x, y)
			}
		}
	}
	if crossings := fanRouteCrossings(d.Connections); crossings != 0 {
		t.Errorf("got %d interior crossings", crossings)
	}
}

// A one-pixel change in an entry label can also resize its frame. The
// surrounding join is still symmetric even though the boxes are not.
func TestMatchingBranchesWithDifferentEntryWidths(t *testing.T) {
	for _, width := range []int{152, 153, 177} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			var s strings.Builder
			s.WriteString("hub {width: 152; height: 92}\n")
			for i, w := range []int{152, width, 152} {
				fmt.Fprintf(&s, `arm%d: region {
  entry {width: %d; height: 92}
  op0 {width: 152; height: 92}
  entry <- op0: process message
  op0 <- sink
  op1 {width: 152; height: 92}
  entry <- op1: process message
  op1 <- sink
}
hub <- arm%d.entry: route to region
`, i, w, i)
			}
			d := compileDefaultMode(t, s.String())
			_, y := shapeCenter(shapeByID(t, d, "arm0.entry"))
			for _, id := range []string{"arm1.entry", "arm2.entry"} {
				if _, other := shapeCenter(shapeByID(t, d, id)); math.Abs(y-other) > .5 {
					t.Errorf("%s center at %g, want same row as arm0 at %g", id, other, y)
				}
			}
			if bends := routeBends(d); bends > 2 {
				t.Errorf("got %d bends for a three-way join, want at most 2", bends)
			}
		})
	}
}

// Several same-shaped arms can already have straight routes. A more compact
// drawing alone does not justify turning those routes into long detours.
func TestMatchingBranchesKeepStraightRoutes(t *testing.T) {
	d := compileDefaultMode(t, `hub
arm0: region { entry {width: 145; height: 95}; entry -> a -> b }
arm1: region { entry {width: 750; height: 95}; entry -> a -> b }
arm2: region { entry {width: 145; height: 95}; entry -> a -> b }
hub -> arm0.entry: route to region
hub -> arm1.entry: route to region
hub -> arm2.entry: route to region`)
	if bends := routeBends(d); bends != 0 {
		t.Fatalf("added %d bends to a straight layout", bends)
	}
}
