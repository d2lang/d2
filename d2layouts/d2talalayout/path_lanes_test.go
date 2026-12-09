package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// The paths have different lengths and sizes. There are no containers,
// queue shapes, or named roles from the motivating diagram.
func pathLaneGraph(arms int, feedback bool) *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	node := func(w, h float64) *layoutgraph.Node {
		n := clearanceNode(g, 0, 0, w, h)
		n.SetShape(shape.SQUARE_TYPE)
		return n
	}
	connect := func(src, dst *layoutgraph.Node) *layoutgraph.Edge {
		e := g.Connect(src, dst)
		e.ID = layoutgraph.EntityID(len(g.Edges))
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		return e
	}
	split, join := node(162, 152), node(180, 158)
	for i := range arms {
		prev := split
		for j := 0; j <= i%3; j++ {
			n := node(float64(80+6*i), float64(58+2*j))
			connect(prev, n)
			prev = n
		}
		connect(prev, join)
	}
	if feedback {
		connect(join, split)
	}
	return g
}

func TestPathLanes(t *testing.T) {
	t.Parallel()
	for _, feedback := range []bool{false, true} {
		for arms := 2; arms <= 5; arms++ {
			g := pathLaneGraph(arms, feedback)
			p := findPathLanes(g)
			if p == nil || len(p.paths) != arms || !p.place(g) {
				t.Fatalf("did not place %d paths with feedback %v", arms, feedback)
			}
			stats, err := quality.Inspect(t.Context(), g)
			if err != nil || stats.NodeOverlaps != 0 || stats.RouteObstructions != 0 || stats.HiddenTerminals != 0 || stats.Crossings != 0 || stats.InteriorCrossings != 0 {
				t.Fatalf("unsafe placement with %d paths and feedback %v: %+v, %v", arms, feedback, stats, err)
			}
			for i, path := range p.paths {
				y := path[0].TargetPort().Y
				for _, e := range path[1 : len(path)-1] {
					if len(e.Points) != 2 || e.SourcePort().Y != y || e.TargetPort().Y != y {
						t.Fatalf("path %d changes lanes", i)
					}
				}
				if !feedback || i == 0 {
					continue
				}
				prev := p.paths[i-1]
				a, b := prev[len(prev)-1], path[len(path)-1]
				if a.SourcePort().Y >= y || a.Points[1].X-b.Points[1].X < 20 || a.TargetPort().Y-b.TargetPort().Y < 20 {
					t.Fatalf("paths %d and %d have unseparated returns", i-1, i)
				}
			}
		}
	}
}

func TestPathLanesProtection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*layoutgraph.Graph)
	}{
		{"cross link", func(g *layoutgraph.Graph) {
			g.Connect(g.Nodes[2], g.Nodes[3]).TargetArrowhead = layoutgraph.TriangleArrowhead
		}},
		{"disconnected", func(g *layoutgraph.Graph) { clearanceNode(g, 0, 0, 120, 60) }},
		{"fixed caption", func(g *layoutgraph.Graph) {
			e := g.Edges[0]
			e.Label = &layoutgraph.Label{Width: 50, Height: 20, Position: label.OutsideTopCenter}
			e.Label.FixPosition()
		}},
		{"ambiguous branch", func(g *layoutgraph.Graph) { g.Edges[0].SourceArrowhead = layoutgraph.TriangleArrowhead }},
		{"tight return ports", func(g *layoutgraph.Graph) { g.Nodes[1].Height = 70 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := pathLaneGraph(4, true)
			tc.change(g)
			if p := findPathLanes(g); p != nil && p.place(g) {
				t.Fatal("unsafe path placement accepted")
			}
		})
	}
}

func TestPathLanesClearWidenedFrame(t *testing.T) {
	t.Parallel()
	g := pathLaneGraph(2, true)
	p := findPathLanes(g)
	exit := p.paths[1][2]
	frame := clearanceNode(g, 0, 0, 180, 160)
	frame.SetShape(shape.SQUARE_TYPE)
	g.AddNodeToContainer(frame, exit.From)
	// The innermost return turns 44 units after the last box. The frame
	// reserves 12 units on each side of its title, putting its wall on the turn.
	frame.Label = &layoutgraph.Label{Width: exit.From.Width + 64, Height: 24}
	if p.place(g) {
		t.Fatal("accepted a return segment on the wall of its source frame")
	}
}
