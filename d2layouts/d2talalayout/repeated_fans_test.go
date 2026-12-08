package d2talalayout

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

// The linked groups have different declaration orders. Both spellings of a
// directed edge must identify the same role and keep their authored endpoints.
const repeatedChecks = `
west: {
  local: {css -> Style validation; Style validation <- html}
  release: {Bundle summary <- js; ts -> Bundle summary}
}
east: {
  publish: {mac -> Binary validation; linux -> Binary validation}
  review: {Code coverage <- rust; Code coverage <- go}
}
west.release.Bundle summary -> archive
archive <- east.publish.Binary validation
`

func TestRepeatedFansShareRanks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		opts    *Options
		outward bool
	}{
		{"single", &Options{Seeds: []int64{1}}, false},
		{"default", nil, false},
		{"outward", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := repeatedChecks
			if tc.outward {
				source = strings.NewReplacer("->", "<-", "<-", "->").Replace(source)
			}
			g, _ := directionTestInput(t, source)
			if err := Layout(t.Context(), g, tc.opts); err != nil {
				t.Fatal(err)
			}
			west, east := mustFindTestObject(t, g, "west"), mustFindTestObject(t, g, "east")
			if west.TopLeft.X+west.Width >= east.TopLeft.X || west.TopLeft.Y != east.TopLeft.Y || west.Width != east.Width || west.Height != east.Height {
				t.Fatalf("misaligned groups %s and %s", west.Box.ToString(), east.Box.ToString())
			}
			for _, pair := range [][2]string{{"west.release", "east.publish"}, {"west.local", "east.review"}} {
				a, b := mustFindTestObject(t, g, pair[0]), mustFindTestObject(t, g, pair[1])
				if a.TopLeft.Y != b.TopLeft.Y || a.Width != b.Width || a.Height != b.Height || math.Abs(a.Center().X-west.Center().X) > 1 || math.Abs(b.Center().X-east.Center().X) > 1 {
					t.Errorf("misaligned panels %s and %s", a.Box.ToString(), b.Box.ToString())
				}
			}
			if mustFindTestObject(t, g, "west.release").TopLeft.Y >= mustFindTestObject(t, g, "west.local").TopLeft.Y {
				t.Fatal("linked panel must be nearest the common parent")
			}
			bends := 0
			for _, e := range g.Edges {
				bends += len(e.Route) - 2
				start, end := e.Route[0], e.Route[len(e.Route)-1]
				if !onFanFace(e.Src.Box, start) || !onFanFace(e.Dst.Box, end) {
					t.Fatalf("route %s does not terminate on its authored endpoints: %v to %v", e.AbsID(), start, end)
				}
				from, to := e.Src, e.Dst
				if e.ArrowString() == "<-" {
					from, to = to, from
				}
				if (from.Center().Y < to.Center().Y) != tc.outward {
					t.Fatalf("arrow on %s has incorrect direction", e.AbsID())
				}
			}
			if bends != 2 {
				t.Fatalf("got %d bends, want just the two turns at the root", bends)
			}
		})
	}
}

func onFanFace(b *geo.Box, p *geo.Point) bool {
	dx, dy := math.Abs(p.X-b.Center().X), math.Abs(p.Y-b.Center().Y)
	return dx == b.Width/2 && dy <= b.Height/2-layoutgraph.FanCornerInset || dy == b.Height/2 && dx <= b.Width/2-layoutgraph.FanCornerInset
}

func TestRepeatedFansRecognizeIndependentForks(t *testing.T) {
	const source = `
blue: {source -> a; source -> b; source -> c}
gold: {x <- start; z <- start; start -> y}
`
	_, input := directionTestInput(t, source)
	trial, err := hierarchy.RepeatedFanCandidate(t.Context(), input.graph)
	if err != nil || trial == input.graph {
		t.Fatalf("no repeated fork layout: %v", err)
	}
	m, err := quality.Inspect(t.Context(), trial)
	if err != nil || m.Crossings != 0 || m.HiddenTerminals != 0 || m.RouteObstructions != 0 || m.TextOcclusions != 0 || m.NodeOverlaps != 0 {
		t.Fatalf("fork layout: %+v, %v", m, err)
	}
	for _, e := range trial.Edges {
		if e.From.Center().Y >= e.To.Center().Y || len(e.Points) > 3 {
			t.Fatalf("unexpected routing of %s to %s", e.From.DebugID(), e.To.DebugID())
		}
	}
}

func TestRepeatedFansLeaveOtherDrawingsAlone(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"cross link", repeatedChecks + "west.local.css -> east.review.rust"},
		{"extra root link", repeatedChecks + "archive <- west.local.Style validation"},
		{"hub cross link", repeatedChecks + "west.local.Style validation -> east.review.Code coverage"},
		{"missing parent", strings.Replace(repeatedChecks, "archive <- east.publish.Binary validation", "", 1)},
		{"incomplete", repeatedChecks + "west.local.extra"},
		{"different arity", repeatedChecks + "west.local.extra -> west.local.Style validation"},
		{"mixed directions", strings.Replace(repeatedChecks, "js; ts ->", "js; ts <-", 1)},
		{"direction", repeatedChecks + "west.direction: right"},
		{"fixed width", repeatedChecks + "east.publish.mac.width: 123"},
		{"existing label position", repeatedChecks + "west.label.near: outside-top-center"},
		{"edge caption", strings.Replace(repeatedChecks, "css -> Style validation;", "css -> Style validation: check;", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, input := directionTestInput(t, tc.source)
			trial, err := hierarchy.RepeatedFanCandidate(t.Context(), input.graph)
			if err != nil || trial != input.graph {
				t.Fatalf("unexpected repeated layout: %v", err)
			}
		})
	}
}

func TestRepeatedFansKeepCompactPackingAndPartialLayouts(t *testing.T) {
	var many strings.Builder
	for i := range 10 {
		fmt.Fprintf(&many, "p%d: {x -> collector; z -> collector}\n", i)
	}
	for _, tc := range []struct {
		name, source string
		partial      bool
	}{
		{"wide strip", many.String(), false},
		{"partial graph", repeatedChecks, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, input := directionTestInput(t, tc.source)
			g.IsPartialLayout = tc.partial
			ordinary, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
			if err != nil {
				t.Fatal(err)
			}
			trial, err := hierarchy.RepeatedFanCandidate(t.Context(), input.graph)
			if err != nil || trial == input.graph {
				t.Fatalf("expected a structural match: %v", err)
			}
			if !tc.partial {
				oldTL, oldBR := ordinary.graph.BoundingBox()
				newTL, newBR := trial.BoundingBox()
				if newBR.X-newTL.X <= max(oldBR.X-oldTL.X, oldBR.Y-oldTL.Y) {
					t.Fatal("expected a wider candidate to exercise the long-side guard")
				}
			}
			got, err := considerRepeatedFans(t.Context(), g, input, ordinary)
			if err != nil || got.graph != ordinary.graph {
				t.Fatalf("did not keep ordinary packing: %v", err)
			}
		})
	}
}

func TestRepeatedFansRejectUnusablePorts(t *testing.T) {
	// With 60-wide leaves, a 90-wide hub gives only 25 pixels of
	// overlap. Neither a straight stem with two 16-pixel corner insets
	// nor a side turn with 20 pixels of clearance fits the second hub.
	_, input := directionTestInput(t, "one: {m -> a; b <- m}\ntwo: {x -> y; x -> z}")
	graph, err := layoutgraph.Clone(t.Context(), input.graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range graph.Nodes {
		if !n.IsContainer() {
			n.Width = 60
		}
		if n.DebugID() == "two.x" {
			n.Width = 90
		}
	}
	trial, err := hierarchy.RepeatedFanCandidate(t.Context(), graph)
	if err != nil || trial != graph {
		t.Fatalf("unsafe port candidate: %v", err)
	}
	for _, e := range graph.Edges {
		if len(e.Points) != 0 {
			t.Fatal("a failed port assignment leaked into the input")
		}
	}
}

func TestRepeatedFansLayoutTwice(t *testing.T) {
	g, _ := directionTestInput(t, repeatedChecks)
	opts := &Options{Seeds: []int64{1}}
	if err := Layout(t.Context(), g, opts); err != nil {
		t.Fatal(err)
	}
	first := snapshotD2Graph(t, g)
	if err := Layout(t.Context(), g, opts); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.json, snapshotD2Graph(t, g).json) {
		t.Fatal("layout changed when reusing the same measured graph")
	}
}

func TestRepeatedFansLeaveArrowRoom(t *testing.T) {
	g, _ := directionTestInput(t, "blue: {a -> b; b <- c}\ngold: {a -> b; b <- c}")
	if err := Layout(t.Context(), g, &Options{Seeds: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	for _, e := range g.Edges {
		if len(e.Route) != 3 {
			t.Fatalf("%s has %d route points, want one turn", e.AbsID(), len(e.Route))
		}
		arrow := e.Route[2]
		if e.ArrowString() == "<-" {
			arrow = e.Route[0]
		}
		if math.Abs(arrow.X-e.Route[1].X) < layoutgraph.MinArrowheadClearance+8 {
			t.Fatalf("bend too close to arrow on %s", e.AbsID())
		}
	}
}
