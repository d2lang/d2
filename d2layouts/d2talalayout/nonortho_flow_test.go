package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// placedFlow reads the way a container that writes no direction runs from
// where its shapes were placed.
func TestPlacedFlow(t *testing.T) {
	type link struct {
		from, to int
		arrows   string
	}
	// Four services 200 wide in a row under a hub, 60 below it, as the layout
	// ranks them down. The middle two overlap the hub in x.
	services := [][4]float64{{-58, 0, 116, 44}, {-430, 104, 200, 44}, {-210, 104, 200, 44}, {10, 104, 200, 44}, {230, 104, 200, 44}}
	both := func(arrows string) []link {
		var l []link
		for i := 1; i <= 4; i++ {
			l = append(l, link{0, i, arrows})
		}
		if arrows == "->" {
			for i := 1; i <= 4; i++ {
				l = append(l, link{i, 0, arrows})
			}
		}
		return l
	}
	for _, tc := range []struct {
		name  string
		boxes [][4]float64 // x, y, width, height
		links []link
		want  geo.Orientation
	}{{
		// No boxes overlap, and the fan is wider than it is deep, so only the
		// signs tell its ranks.
		name:  "a wide fan down",
		boxes: [][4]float64{{200, 0, 40, 20}, {50, 60, 40, 20}, {150, 60, 40, 20}, {250, 60, 40, 20}, {350, 60, 40, 20}},
		links: []link{{0, 1, "->"}, {0, 2, "->"}, {0, 3, "->"}, {0, 4, "->"}},
		want:  geo.Bottom,
	}, {
		name:  "a wide fan left",
		boxes: [][4]float64{{200, 200, 40, 20}, {140, 50, 40, 20}, {140, 150, 40, 20}, {140, 250, 40, 20}, {140, 350, 40, 20}},
		links: []link{{0, 1, "->"}, {0, 2, "->"}, {0, 3, "->"}, {0, 4, "->"}},
		want:  geo.Left,
	}, {
		name:  "a chain up",
		boxes: [][4]float64{{0, 200, 40, 20}, {0, 100, 40, 20}, {0, 0, 40, 20}},
		links: []link{{0, 1, "->"}, {1, 2, "->"}},
		want:  geo.Top,
	}, {
		name:  "b <- a, ranked from a",
		boxes: [][4]float64{{0, 100, 40, 20}, {0, 0, 40, 20}},
		links: []link{{0, 1, "<-"}},
		want:  geo.Bottom,
	}, {
		name:  "a -- b, ranked in written order",
		boxes: [][4]float64{{100, 0, 40, 20}, {0, 0, 40, 20}},
		links: []link{{0, 1, "--"}},
		want:  geo.Left,
	}, {
		name:  "a <-> b is not ranked",
		boxes: [][4]float64{{0, 100, 40, 20}, {0, 0, 40, 20}},
		links: []link{{0, 1, "<->"}},
		want:  geo.Bottom,
	}, {
		// The arrows cancel and no boxes overlap, so the axis along which the
		// steps are longer decides.
		name:  "a two-way pair apart both ways",
		boxes: [][4]float64{{0, 0, 40, 20}, {100, 30, 40, 20}},
		links: []link{{0, 1, "->"}, {1, 0, "->"}},
		want:  geo.Right,
	}, {
		// The services are farther apart in x than below the hub, but they
		// overlap it in x.
		name:  "a hub calling four services that answer",
		boxes: services,
		links: both("->"),
		want:  geo.Bottom,
	}, {
		name:  "a hub joined both ways to four services",
		boxes: services,
		links: both("<->"),
		want:  geo.Bottom,
	}, {
		// The calls and answers cancel to rounding.
		name:  "a small hub calling four children that answer",
		boxes: [][4]float64{{-30, 0, 60, 44}, {-150, 104, 60, 44}, {-70, 104, 60, 44}, {10, 104, 60, 44}, {90, 104, 60, 44}},
		links: both("->"),
		want:  geo.Bottom,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			box := layoutgraph.NewNode(1, 1000, 500)
			g.AddNewNodeToContainer(nil, box)
			box.TopLeft = geo.NewPoint(-500, -100)
			var kids []*layoutgraph.Node
			for i, b := range tc.boxes {
				n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), b[2], b[3])
				g.AddNewNodeToContainer(box, n)
				n.TopLeft = geo.NewPoint(b[0], b[1])
				kids = append(kids, n)
			}
			var owned []*layoutgraph.Edge
			for _, l := range tc.links {
				e := g.Connect(kids[l.from], kids[l.to])
				if l.arrows == "<-" || l.arrows == "<->" {
					e.SourceArrowhead = layoutgraph.TriangleArrowhead
				}
				if l.arrows == "->" || l.arrows == "<->" {
					e.TargetArrowhead = layoutgraph.TriangleArrowhead
				}
				owned = append(owned, e)
			}
			if got := placedFlow(box, owned); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
