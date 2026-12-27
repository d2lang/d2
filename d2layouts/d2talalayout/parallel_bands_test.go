package d2talalayout_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

// Four stages exchange several branches across each boundary. The long
// bypass must retain its own port outside the neighboring-rank assignment.
func TestParallelBandsFitAnIndependentMerge(t *testing.T) {
	const workflow = `layout: hierarchical
direction: left
g2.p3 -> g3.p0
g1.p2 -> g2.p0
g0.p2 -> g1.p2
g1.p0 -> g2.p1
g1.p2 -> g2.p2
g1.p3 -> g2.p0
g0.p0 -> g1.p3
g0.p1 -> g1.p3
g0.p0 -> g1.p2
g1.p3 -> g2.p2
g2.p2 -> g3.p1
g0.p0 -> g3.p1
g0.p0 -> g1.p1
g1.p1 -> g2.p3
g0.p1 -> g1.p0
g1.p1 -> g2.p1
g2.p2 -> g3.p2
g0.p3 -> g1.p1
g2.p0 -> g3.p1
g2.p3 -> g3.p1
g2.p1 -> g3.p1
g1.p0 -> g2.p2
`
	for _, fixed := range []bool{false, true} {
		t.Run(fmt.Sprintf("fixed=%t", fixed), func(t *testing.T) {
			source := workflow
			if fixed {
				source += "g3.p1: {width: 120; height: 120}\n"
			}
			diagram := compileRoutingDiagram(t, t.Context(), source, 1, nil)
			frameY, height := -1, 0
			for _, s := range diagram.Shapes {
				if !strings.Contains(s.ID, ".") {
					if frameY == -1 {
						frameY, height = s.Pos.Y, s.Height
					}
					if s.Pos.Y != frameY || s.Height != height {
						t.Fatalf("frame %s occupies y=%d, height=%d; want shared band %d,%d", s.ID, s.Pos.Y, s.Height, frameY, height)
					}
				}
				if s.ID == "g3.p1" {
					if fixed && (s.Width != 120 || s.Height != 120) {
						t.Fatalf("authored receiver dimensions changed to %d x %d", s.Width, s.Height)
					}
					if !fixed && (s.Height <= s.Width || s.Width > 120) {
						t.Fatalf("receiver needs an expanded incoming face; got %d x %d", s.Width, s.Height)
					}
				}
			}
			straight := 0
			tips := map[geo.Point]bool{}
			for _, e := range diagram.Connections {
				if len(e.Route) == 2 {
					straight++
				}
				tip := *e.Route[len(e.Route)-1]
				if tips[tip] {
					t.Fatalf("coincident arrivals at %v", tip)
				}
				tips[tip] = true
			}
			minimum := 11
			if fixed {
				minimum = 10
			}
			if straight < minimum {
				t.Fatalf("got %d straight routes, want at least %d", straight, minimum)
			}
		})
	}
}
