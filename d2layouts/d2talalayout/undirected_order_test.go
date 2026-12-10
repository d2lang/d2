package d2talalayout

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/d2graph"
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

// placeUndirectedCase writes source with %[1]s to %[5]s replaced by naming
// and lays it out.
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
					head := "shape: hierarchy\n"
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
					head := "shape: hierarchy\n"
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
				g, source := placeUndirectedCase(t, "shape: hierarchy\n"+tc.source, naming)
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
  shape: hierarchy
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

func toArgs(naming []string) []any {
	args := make([]any, len(naming))
	for i, name := range naming {
		args[i] = name
	}
	return args
}
