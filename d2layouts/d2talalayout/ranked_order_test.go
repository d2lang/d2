package d2talalayout

import (
	"fmt"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

var rankedOrderDirections = []geo.Orientation{geo.NONE, geo.Bottom, geo.Top, geo.Right, geo.Left}

// rankedOrderName names a flow direction the way a source writes it.
func rankedOrderName(direction geo.Orientation) string {
	switch direction {
	case geo.Bottom:
		return "down"
	case geo.Top:
		return "up"
	case geo.Right:
		return "right"
	case geo.Left:
		return "left"
	}
	return "unset"
}

// orientRankedFixture turns a fixture drawn for a downward flow so that it
// reads in direction instead.
func orientRankedFixture(g *layoutgraph.Graph, direction geo.Orientation) {
	for _, n := range g.Nodes {
		if direction.IsHorizontal() {
			n.TopLeft.Transpose()
			n.Width, n.Height = n.Height, n.Width
		}
		switch direction {
		case geo.Top:
			n.TopLeft.Y = -n.TopLeft.Y - n.Height
		case geo.Left:
			n.TopLeft.X = -n.TopLeft.X - n.Width
		}
	}
	for _, e := range g.Edges {
		for _, p := range e.Points {
			if direction.IsHorizontal() {
				p.Transpose()
			}
			switch direction {
			case geo.Top:
				p.Y = -p.Y
			case geo.Left:
				p.X = -p.X
			}
		}
	}
}

// rankedOrderGap is how far b starts past the end of a in direction.
func rankedOrderGap(a, b *layoutgraph.Node, direction geo.Orientation) float64 {
	switch direction {
	case geo.Top:
		return a.TopLeft.Y - b.TopLeft.Y - b.Height
	case geo.Right:
		return b.TopLeft.X - a.TopLeft.X - a.Width
	case geo.Left:
		return a.TopLeft.X - b.TopLeft.X - b.Width
	}
	return b.TopLeft.Y - a.TopLeft.Y - a.Height
}

// writeRankedKeyword marks scope, the diagram when nil, as one whose source
// writes shape: hierarchy (Graph.HasHierarchyKeyword).
func writeRankedKeyword(g *layoutgraph.Graph, scope *layoutgraph.Node) {
	if scope == nil {
		g.RootHierarchyKeyword = true
		return
	}
	scope.HierarchyKeyword = true
}

// connectRanked joins a to b along points as a one-way connection, written
// either as a -> b or as b <- a.
func connectRanked(g *layoutgraph.Graph, a, b *layoutgraph.Node, backwards bool, points ...*geo.Point) *layoutgraph.Edge {
	if !backwards {
		e := g.Connect(a, b)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Points = points
		return e
	}
	e := g.Connect(b, a)
	e.SourceArrowhead = layoutgraph.TriangleArrowhead
	for i := len(points) - 1; i >= 0; i-- {
		e.Points = append(e.Points, points[i])
	}
	return e
}

// Lane compaction may move shapes that are far apart across the flow past
// each other: here only the last leg of the route separates a tall source
// from its target. In a ranked scope the target must stay past the source.
// When the two sit in frames, only they are held: the frames may still slide
// beside each other. A scope that is not ranked, even beside one that is,
// keeps the freedom to compact.
func TestCompactLocalLanesKeepsRankedArrowsForward(t *testing.T) {
	t.Parallel()
	for _, direction := range rankedOrderDirections {
		for _, backwards := range []bool{false, true} {
			for _, framed := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/backwards=%v/framed=%v", rankedOrderName(direction), backwards, framed), func(t *testing.T) {
					for _, rank := range []string{"none", "other", "root"} {
						g := layoutgraph.NewGraph()
						var a, b, from, to *layoutgraph.Node
						if framed {
							a, b = paddingFrame(g, nil, 0, 0, 100, 200), paddingFrame(g, nil, 300, 300, 100, 80)
							from, to = paddingFrame(g, a, 20, 130, 60, 60), paddingFrame(g, b, 320, 310, 60, 60)
							connectRanked(g, from, to, backwards, geo.NewPoint(80, 140), geo.NewPoint(350, 140), geo.NewPoint(350, 310))
						} else {
							a, b = clearanceNode(g, 0, 0, 100, 200), clearanceNode(g, 300, 300, 100, 60)
							from, to = a, b
							connectRanked(g, a, b, backwards, geo.NewPoint(100, 100), geo.NewPoint(350, 100), geo.NewPoint(350, 300))
						}
						orientRankedFixture(g, direction)
						if direction != geo.NONE {
							g.Directions[nil] = direction
						}
						switch rank {
						case "other":
							writeRankedKeyword(g, a)
						case "root":
							writeRankedKeyword(g, nil)
						}
						axis := 1
						if direction.IsHorizontal() {
							axis = 0
						}
						if err := compactLaneAxis(t.Context(), g, axis); err != nil {
							t.Fatal(err)
						}
						ranked := rank == "root"
						gap := rankedOrderGap(from, to, direction)
						if !ranked && gap >= 0 {
							t.Fatalf("rank %s: fixture no longer lets compaction pass the target by its source (gap %g)", rank, gap)
						}
						if ranked && gap < 0 {
							t.Fatalf("target moved %g behind its source in a ranked scope", -gap)
						}
						if frames := rankedOrderGap(a, b, direction); framed && ranked && frames >= 0 {
							t.Fatalf("frames held %g apart, though only the shapes they hold must stay in order", frames)
						}
					}
				})
			}
		}
	}
}

// The rule holds the order along the flow only. Across it, compaction may
// still tuck a target under the end of its source.
func TestCompactLocalLanesStaysFreeAcrossRankedFlow(t *testing.T) {
	t.Parallel()
	for _, direction := range rankedOrderDirections {
		t.Run(rankedOrderName(direction), func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := clearanceNode(g, 0, 0, 100, 60)
			b := clearanceNode(g, 110, 300, 100, 60)
			connectRanked(g, a, b, false, geo.NewPoint(50, 60), geo.NewPoint(50, 200), geo.NewPoint(160, 200), geo.NewPoint(160, 300))
			orientRankedFixture(g, direction)
			if direction != geo.NONE {
				g.Directions[nil] = direction
			}
			writeRankedKeyword(g, nil)
			axis := 0
			if direction.IsHorizontal() {
				axis = 1
			}
			if err := compactLaneAxis(t.Context(), g, axis); err != nil {
				t.Fatal(err)
			}
			across := geo.Right
			if direction.IsHorizontal() {
				across = geo.Bottom
			}
			if gap := rankedOrderGap(a, b, across); gap >= 0 {
				t.Fatalf("compaction across the flow kept a gap of %g past the source", gap)
			}
			if gap := rankedOrderGap(a, b, direction); gap < 0 {
				t.Fatalf("target moved %g behind its source", -gap)
			}
		})
	}
}

// Straightening a jog by sliding one end along the flow can put the target
// beside its source. In a ranked scope, root or frame, keep the jog instead.
// Ranking a different scope does not protect this one.
func TestAlignLinkedGroupsKeepsRankedArrowsForward(t *testing.T) {
	t.Parallel()
	for _, direction := range rankedOrderDirections {
		for _, backwards := range []bool{false, true} {
			for _, framed := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/backwards=%v/framed=%v", rankedOrderName(direction), backwards, framed), func(t *testing.T) {
					for _, rank := range []string{"none", "other", "scope"} {
						g := layoutgraph.NewGraph()
						var frame *layoutgraph.Node
						if framed {
							frame = paddingFrame(g, nil, -100, -100, 600, 360)
						}
						a := paddingFrame(g, frame, 0, 0, 100, 60)
						b := paddingFrame(g, frame, 300, 100, 100, 60)
						e := connectRanked(g, a, b, backwards, geo.NewPoint(100, 30), geo.NewPoint(200, 30), geo.NewPoint(200, 130), geo.NewPoint(300, 130))
						orientRankedFixture(g, direction)
						if direction != geo.NONE {
							g.Directions[frame] = direction
						}
						switch rank {
						case "other":
							writeRankedKeyword(g, a)
							if framed {
								writeRankedKeyword(g, nil)
							}
						case "scope":
							writeRankedKeyword(g, frame)
						}
						changed, err := alignLinkedGroups(t.Context(), g)
						if err != nil {
							t.Fatal(err)
						}
						gap := rankedOrderGap(a, b, direction)
						if rank != "scope" && (!changed || gap >= 0) {
							t.Fatalf("rank %s: fixture no longer straightens the jog past the source (changed %v, gap %g)", rank, changed, gap)
						}
						if rank == "scope" && (gap < 0 || len(e.Points) != 4) {
							t.Fatalf("target moved %g behind its source in a ranked scope: %v", -gap, e.Points)
						}
					}
				})
			}
		}
	}
}

// Only connections that already run forward are held. Two shapes joined
// within one rank are not, so a slide that straightens the jog between them
// is still taken.
func TestAlignLinkedGroupsStraightensWithinRankedRow(t *testing.T) {
	t.Parallel()
	for _, direction := range rankedOrderDirections {
		t.Run(rankedOrderName(direction), func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := clearanceNode(g, 0, 0, 100, 60)
			b := clearanceNode(g, 300, 10, 100, 60)
			e := connectRanked(g, a, b, false, geo.NewPoint(100, 30), geo.NewPoint(200, 30), geo.NewPoint(200, 40), geo.NewPoint(300, 40))
			orientRankedFixture(g, direction)
			if direction != geo.NONE {
				g.Directions[nil] = direction
			}
			writeRankedKeyword(g, nil)
			changed, err := alignLinkedGroups(t.Context(), g)
			if err != nil || !changed || len(e.Points) != 2 {
				t.Fatalf("kept the jog within a rank: changed %v, err %v, route %v", changed, err, e.Points)
			}
		})
	}
}

// The bounds hold where the source writes shape: hierarchy, not where a layout
// trial ranks a scope of its copy for a while.
func TestRankedPairsFollowTheKeyword(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	written := paddingFrame(g, nil, 0, 0, 100, 300)
	written.ForceHierarchy, written.HierarchyKeyword = true, true
	trial := paddingFrame(g, nil, 200, 0, 100, 300)
	trial.ForceHierarchy = true
	g.IsRootHierarchy = true
	var want []rankedPair
	var tops, bottoms []*layoutgraph.Node
	for _, frame := range []*layoutgraph.Node{written, trial} {
		top := paddingFrame(g, frame, frame.TopLeft.X+20, 20, 60, 60)
		bottom := paddingFrame(g, frame, frame.TopLeft.X+20, 220, 60, 60)
		connectRanked(g, top, bottom, false)
		tops, bottoms = append(tops, top), append(bottoms, bottom)
	}
	connectRanked(g, tops[0], bottoms[1], false)
	want = append(want, rankedPair{tops[0], bottoms[0]})
	if got := forwardRankedPairs(g, 1); !slices.Equal(got, want) {
		t.Fatalf("held %v, want %v: the frame with the written keyword ranks its pair, the trial's frame does not", got, want)
	}
	g.RootHierarchyKeyword = true
	want = append(want, rankedPair{tops[0], bottoms[1]})
	if got := forwardRankedPairs(g, 1); !slices.Equal(got, want) {
		t.Fatalf("held %v, want %v: the keyword on the diagram also ranks the pair across the frames", got, want)
	}
}
