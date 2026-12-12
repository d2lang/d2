package routing

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// Two doglegs approach a nested frame from opposite directions. Their
// middle runs meet but do not overlap. Preserve their junction when a
// matching straight link continues through it to the shared tip.
func TestSeparateSharedArrivals(t *testing.T) {
	for _, name := range []string{
		"joined horizontal", "joined vertical", "two arrows", "different stroke", "explicit", "short straight",
		"narrow face", "blocked", "short jog", "unmarked", "anchored", "curved", "ranked",
	} {
		t.Run(name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
				n.TopLeft = geo.NewPoint(x, y)
				n.SetShape(shape.SQUARE_TYPE)
				g.AddNewNodeToContainer(parent, n)
				return n
			}
			outer := add(nil, 420, 20, 280, 320)
			sink := add(outer, 480, 80, 160, 200)
			add(sink, 540, 160, 40, 40)
			connect := func(y float64, points ...float64) *layoutgraph.Edge {
				e := g.Connect(add(nil, 20, y-15, 80, 30), sink)
				e.ID = layoutgraph.EntityID(100 + len(g.Edges))
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				e.Points = shortcutTestPoints(points...)
				return e
			}
			top := connect(90, 100, 90, 240, 90, 240, 180, 480, 180)
			if name != "two arrows" {
				straight := connect(180, 100, 180, 480, 180)
				switch name {
				case "joined horizontal", "joined vertical":
					connect(270, 100, 270, 240, 270, 240, 180, 480, 180)
				case "short straight":
					straight.From.TopLeft.X = 230
					straight.Points[0].X = 310
				case "unmarked":
					straight.TargetArrowhead = layoutgraph.NoArrowhead
				case "explicit":
					straight.KeepExplicit = true
				default:
					// Exercise the remaining clearance checks without a matching trunk.
					straight.Style.Stroke = &layoutgraph.StyleScalar{Value: "red"}
				}
			}
			switch name {
			case "two arrows":
				connect(270, 100, 270, 240, 270, 240, 180, 480, 180)
			case "narrow face":
				sink.TopLeft.Y, sink.Height = 150, 60
			case "blocked":
				add(nil, 310, 142, 40, 28)
			case "short jog":
				top.From.TopLeft.Y = 135
				top.Points[0].Y, top.Points[1].Y = 150, 150
			case "anchored":
				top.ToAnchor.Valid = true
			case "curved":
				top.IsCurve = true
			case "ranked":
				sink.ForceHierarchy = true
			}
			if name == "joined vertical" {
				for _, n := range g.Nodes {
					n.TopLeft.Transpose()
					n.Width, n.Height = n.Height, n.Width
				}
				for _, e := range g.Edges {
					for _, p := range e.Points {
						p.Transpose()
					}
				}
			}
			var before [][]*geo.Point
			for _, e := range g.Edges {
				before = append(before, slices.Clone(e.Points))
			}
			if err := SeparateSharedArrivals(t.Context(), g); err != nil {
				t.Fatal(err)
			}
			var slots []float64
			split := name == "different stroke" || name == "explicit" || name == "two arrows" || name == "short straight"
			for i, e := range g.Edges {
				p := e.Points
				if !split || len(before[i]) == 2 {
					if !slices.Equal(p, before[i]) {
						t.Fatalf("moved protected route %d", i)
					}
				}
				if !split {
					continue
				}
				last := len(p) - 1
				if len(p) != len(before[i]) || p[0] != before[i][0] || p[1] != before[i][1] || !shortcutOrthogonal(p) {
					t.Fatalf("changed departure or lost orthogonality on route %d", i)
				}
				face := fanFace(sink, p[last], p[last-1])
				if face != fanFace(sink, before[i][last], before[i][last-1]) {
					t.Fatalf("route %d changed face", i)
				}
				slot := channelCoordinate(p[last], face.IsVertical())
				for _, prev := range slots {
					if math.Abs(slot-prev) < fanMarkerPitch {
						t.Fatalf("tips still coincide at %v and %v", slot, prev)
					}
				}
				slots = append(slots, slot)
			}
		})
	}
}
