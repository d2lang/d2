package d2talalayout

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

// Names are hashed into the IDs that order unconstrained connections, so
// every case is drawn with several namings.
var undirectedOrderNamings = [][]string{
	{"a", "b", "c", "d", "e"},
	{"plan", "build", "test", "ship", "run"},
	{"zeta", "eta", "theta", "iota", "kappa"},
	{"n5", "n4", "n3", "n2", "n1"},
	{"queue", "worker", "store", "cache", "api"},
	{"lima", "kilo", "juliet", "india", "hotel"},
}

// placeUndirectedCase writes source with %[1]s and on replaced by naming and
// lays it out.
func placeUndirectedCase(t *testing.T, source string, naming []string) (*d2graph.Graph, string) {
	t.Helper()
	written := fmt.Sprintf(source, toArgs(naming)...)
	return compileWithDefaultTALA(t, written), written
}

// lineEnds returns the ends of a connection as written: a "--" b.
func lineEnds(e *d2graph.Edge) (string, string) {
	return e.Src.AbsID(), e.Dst.AbsID()
}

// after reports whether b starts where a ends or later along direction.
func after(a, b *d2graph.Object, direction string) bool {
	switch direction {
	case "right":
		return b.TopLeft.X >= a.TopLeft.X+a.Width-1
	case "left":
		return b.TopLeft.X+b.Width <= a.TopLeft.X+1
	case "up":
		return b.TopLeft.Y+b.Height <= a.TopLeft.Y+1
	default:
		return b.TopLeft.Y >= a.TopLeft.Y+a.Height-1
	}
}

// checkWrittenOrder asserts the rule on every connection of the drawing: an
// arrow runs forward, and an undirected connection runs from its first end
// to its second unless it is listed in turned, as "first -- second", and
// then it runs from its second end to its first.
func checkWrittenOrder(t *testing.T, g *d2graph.Graph, source, direction string, turned ...string) {
	t.Helper()
	isTurned := make(map[string]bool)
	for _, line := range turned {
		isTurned[line] = true
	}
	for _, e := range g.Edges {
		src, dst := e.Src, e.Dst
		switch {
		case e.SrcArrow && !e.DstArrow:
			src, dst = dst, src
		case !e.SrcArrow && !e.DstArrow:
			a, b := lineEnds(e)
			if isTurned[a+" -- "+b] {
				src, dst = dst, src
			}
		case e.SrcArrow && e.DstArrow:
			continue
		}
		if !after(src, dst, direction) {
			t.Errorf("%s must run from %s to %s along %s:\n%s\nfrom at %v (%vx%v), to at %v (%vx%v)",
				e.AbsID(), src.AbsID(), dst.AbsID(), direction, source,
				src.TopLeft, src.Width, src.Height, dst.TopLeft, dst.Width, dst.Height)
		}
	}
}

func TestKeywordKeepsUndirectedWrittenOrder(t *testing.T) {
	for _, tc := range []struct{ name, lines, swapped string }{
		{
			name:    "undirected",
			lines:   "%[1]s -- %[2]s\n%[1]s -- %[3]s\n%[2]s -- %[4]s\n%[3]s -- %[4]s\n%[4]s -- %[5]s\n",
			swapped: "%[2]s -- %[1]s\n%[3]s -- %[1]s\n%[4]s -- %[2]s\n%[4]s -- %[3]s\n%[5]s -- %[4]s\n",
		},
		{
			// With an arrow the scope is no longer undirected only.
			name:    "with an arrow",
			lines:   "%[1]s -- %[2]s\n%[1]s -- %[3]s\n%[2]s -- %[4]s\n%[3]s -- %[4]s\n%[4]s -> %[5]s\n",
			swapped: "%[2]s -- %[1]s\n%[3]s -- %[1]s\n%[4]s -- %[2]s\n%[4]s -- %[3]s\n%[4]s -> %[5]s\n",
		},
	} {
		for _, direction := range []string{"", "down", "right", "up", "left"} {
			for _, naming := range undirectedOrderNamings {
				t.Run(tc.name+"/"+direction+"/"+naming[0], func(t *testing.T) {
					head := "layout: hierarchical\n"
					if direction != "" {
						head += "direction: " + direction + "\n"
					}
					along := direction
					if along == "" {
						along = "down"
					}
					g, source := placeUndirectedCase(t, head+tc.lines, naming)
					checkWrittenOrder(t, g, source, along)
					// Swapping the ends flips every pair.
					g, source = placeUndirectedCase(t, head+tc.swapped, naming)
					checkWrittenOrder(t, g, source, along)
				})
			}
		}
	}
}

func TestKeywordArrowsOutrankUndirected(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		turned       []string
	}{
		{
			// An undirected line that contradicts the arrow is turned even
			// when it is written first.
			name:   "against an arrow",
			source: "%[2]s -- %[1]s\n%[1]s -> %[2]s\n%[2]s -- %[3]s\n%[3]s -- %[4]s\n",
			turned: []string{"%[2]s -- %[1]s"},
		},
		{
			// The cycle a -> b, b -- c, c -- a turns c -- a, the undirected
			// connection, and keeps both arrows forward. Ranking the
			// undirected connections as arrows would break the cycle at b,
			// which has the most connections leaving it, and turn a -> b.
			name:   "cycle through a node with more leaving",
			source: "%[1]s -> %[2]s\n%[2]s -- %[3]s\n%[2]s -- %[4]s\n%[3]s -- %[1]s\n%[4]s -- %[1]s\n",
			turned: []string{"%[3]s -- %[1]s", "%[4]s -- %[1]s"},
		},
		{
			name:   "cycle of two arrows and an undirected connection",
			source: "%[1]s -> %[2]s\n%[2]s -> %[3]s\n%[3]s -- %[1]s\n%[3]s -- %[4]s\n%[4]s -- %[5]s\n",
			turned: []string{"%[3]s -- %[1]s"},
		},
	} {
		for _, direction := range []string{"", "right", "up"} {
			for _, naming := range undirectedOrderNamings {
				t.Run(tc.name+"/"+direction+"/"+naming[0], func(t *testing.T) {
					head := "layout: hierarchical\n"
					along := "down"
					if direction != "" {
						head += "direction: " + direction + "\n"
						along = direction
					}
					g, source := placeUndirectedCase(t, head+tc.source, naming)
					var turned []string
					for _, line := range tc.turned {
						turned = append(turned, fmt.Sprintf(line, toArgs(naming)...))
					}
					checkWrittenOrder(t, g, source, along, turned...)
				})
			}
		}
	}
}

func TestKeywordUndirectedCycleTurnsTheLastLine(t *testing.T) {
	for _, tc := range []struct {
		name, source, turned string
	}{
		{"closing line last", "%[1]s -- %[2]s\n%[2]s -- %[3]s\n%[3]s -- %[1]s\n%[3]s -- %[4]s\n", "%[3]s -- %[1]s"},
		{"closing line first", "%[3]s -- %[1]s\n%[1]s -- %[2]s\n%[2]s -- %[3]s\n%[3]s -- %[4]s\n", "%[2]s -- %[3]s"},
	} {
		for _, naming := range undirectedOrderNamings {
			t.Run(tc.name+"/"+naming[0], func(t *testing.T) {
				g, source := placeUndirectedCase(t, "layout: hierarchical\n"+tc.source, naming)
				checkWrittenOrder(t, g, source, "down", fmt.Sprintf(tc.turned, toArgs(naming)...))
			})
		}
	}
}

// The keyword governs the scope it is written on: a container that has it
// ranks its undirected connections in written order when the diagram does not
// have it.
func TestKeywordUndirectedOrderInContainer(t *testing.T) {
	const source = `
outer: {
  layout: hierarchical
  %[1]s -- %[2]s
  %[2]s -- %[3]s
  %[1]s -- %[4]s
  %[4]s -- %[3]s
  %[3]s -- %[5]s
}
`
	for _, naming := range undirectedOrderNamings {
		t.Run(naming[0], func(t *testing.T) {
			g, written := placeUndirectedCase(t, source, naming)
			checkWrittenOrder(t, g, written, "down")
		})
	}
}

// A hub joined by undirected lines to the children of a container is forward
// in written order under the flat ranking, which spreads the children down a
// tall column out of order. The directed placement keeps the same order and
// stacks the children in it beside the hub, so it is tried although the
// layout is already forward, and kept for being much tighter.
func TestKeywordUndirectedHubKeepsTheTighterPlacement(t *testing.T) {
	const source = `layout: hierarchical
direction: right
hub: Central hub {style.stroke-width: 2}
parts: Parts {
  %[1]s: Alpha store
  %[2]s: Beta
  %[3]s: Gamma index
  %[4]s: Delta queue
  %[5]s: Epsilon
  %[6]s: Zeta search service
  %[7]s: Eta
}
hub -- parts.%[1]s
hub -- parts.%[2]s
hub -- parts.%[3]s
hub -- parts.%[4]s
hub -- parts.%[5]s
hub -- parts.%[6]s
hub -- parts.%[7]s
users: Users {
  layout: grid {columns: 1; flow: column}
  u1: Web
  u2: Mobile
}
users -- hub
users -- side
side: Side system
far: Far system
side -- far
`
	for _, naming := range [][]string{
		{"p1", "p2", "p3", "p4", "p5", "p6", "p7"},
		{"p7", "p6", "p5", "p4", "p3", "p2", "p1"},
		{"store", "beta", "index", "queue", "eps", "search", "eta"},
		{"zz", "yy", "xx", "ww", "vv", "uu", "tt"},
	} {
		t.Run(naming[0], func(t *testing.T) {
			g, written := placeUndirectedCase(t, source, naming)
			checkWrittenOrder(t, g, written, "right")
			parts := make(map[string]*d2graph.Object)
			for _, obj := range g.Objects {
				if obj.Parent != nil && obj.Parent.AbsID() == "parts" {
					parts[obj.ID] = obj
				}
			}
			for i := 1; i < len(naming); i++ {
				above, below := parts[naming[i-1]], parts[naming[i]]
				gap := below.TopLeft.Y - (above.TopLeft.Y + above.Height)
				if gap < 0 || gap > above.Height {
					t.Errorf("%s must sit below %s, no further than its own height: gap %.0f, height %.0f\n%s",
						below.ID, above.ID, gap, above.Height, written)
				}
			}
		})
	}
}

func TestMuchTighter(t *testing.T) {
	before := layoutScore{penalty: 5, area: 1000}
	beforeInsp := quality.Metrics{Crossings: 1, RouteLength: 50}
	for _, tc := range []struct {
		name  string
		after layoutScore
		insp  quality.Metrics
		want  bool
	}{
		{"tighter with more bends", layoutScore{penalty: 8.5, area: 600}, quality.Metrics{Crossings: 1, RouteLength: 30}, true},
		{"one more crossing", layoutScore{penalty: 8.5, area: 600}, quality.Metrics{Crossings: 2, RouteLength: 30}, false},
		{"area cut by less than a fifth", layoutScore{penalty: 8.5, area: 850}, quality.Metrics{Crossings: 1, RouteLength: 30}, false},
		{"wire cut by less than a fifth", layoutScore{penalty: 8.5, area: 600}, quality.Metrics{Crossings: 1, RouteLength: 45}, false},
		{"over one bend more per connection", layoutScore{penalty: 11, area: 600}, quality.Metrics{Crossings: 1, RouteLength: 30}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Ten connections allow five more points of penalty: one bend each.
			if got := muchTighter(before, tc.after, beforeInsp, tc.insp, 10); got != tc.want {
				t.Errorf("muchTighter(%+v -> %+v, %+v -> %+v) = %v, want %v", before, tc.after, beforeInsp, tc.insp, got, tc.want)
			}
		})
	}
}

func toArgs(naming []string) []any {
	args := make([]any, len(naming))
	for i, name := range naming {
		args[i] = name
	}
	return args
}
