package quality

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A connection between a container and one of its own shapes runs inside the
// container, so a label on it that stays inside the container covers nothing.
// The inspection must not count it as hiding text, and the layout score must
// not charge for it: otherwise passes judged by them would trade the label's
// place inside for one across the border. That holds whichever end the
// container is, for the connection's own label and for an arrowhead label at
// the shape inside.
func TestLabelInsideItsContainerEndpointCoversNothing(t *testing.T) {
	for _, toChild := range []bool{true, false} {
		for _, arrowhead := range []bool{false, true} {
			name := "label"
			if arrowhead {
				name = "arrowhead label"
			}
			if toChild {
				name += " to child"
			} else {
				name += " from child"
			}
			t.Run(name, func(t *testing.T) {
				g := layoutgraph.NewGraph()
				frame := g.AddNode(layoutgraph.NewNode(1, 400, 400))
				frame.TopLeft = geo.NewPoint(0, 0)
				frame.SetContainer(true)
				child := layoutgraph.NewNode(2, 60, 40)
				child.TopLeft = geo.NewPoint(170, 300)
				g.AddNewNodeToContainer(frame, child)
				border, inside := geo.NewPoint(200, 0), geo.NewPoint(200, 300)
				var e *layoutgraph.Edge
				if toChild {
					e = g.Connect(frame, child)
					e.Points = []*geo.Point{border, inside}
				} else {
					e = g.Connect(child, frame)
					e.Points = []*geo.Point{inside, border}
				}
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				caption := &layoutgraph.Label{Text: "caption", Position: label.UnlockedMiddle, Width: 60, Height: 16}
				drop := func() { e.Label = nil }
				switch {
				case !arrowhead:
					e.Label = caption
					e.LabelPercentage = 0.5
				case toChild:
					e.TargetArrowheadLabel = caption
					drop = func() { e.TargetArrowheadLabel = nil }
				default:
					e.SourceArrowheadLabel = caption
					drop = func() { e.SourceArrowheadLabel = nil }
				}

				metrics, err := Inspect(t.Context(), g)
				if err != nil {
					t.Fatal(err)
				}
				if metrics.TextOcclusions != 0 {
					t.Errorf("inspection counts %d text occlusions", metrics.TextOcclusions)
				}
				with, err := Evaluate(t.Context(), g)
				if err != nil {
					t.Fatal(err)
				}
				drop()
				without, err := Evaluate(t.Context(), g)
				if err != nil {
					t.Fatal(err)
				}
				if with.Penalty != without.Penalty {
					t.Errorf("score charges %g for the label", with.Penalty-without.Penalty)
				}
			})
		}
	}
}
