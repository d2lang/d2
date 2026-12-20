package d2talalayout

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// The return leg crosses the same wall it just left. Cutting off the
// exterior excursion must leave the child's off-center port unchanged.
func TestShortcutFrameDetour(t *testing.T) {
	for _, tc := range []struct {
		name string
		clip bool
	}{
		{"top", true}, {"right", true}, {"reversed", true},
		{"title", false}, {"occupied", false}, {"explicit", false}, {"anchor", false},
		{"table", false}, {"caption", false}, {"frame marker", false},
		{"animated", false}, {"fixed", false}, {"rounded corner", false}, {"short", false}, {"interior", false}, {"nonrectangular", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
				n.SetShape(shape.SQUARE_TYPE)
				n.TopLeft = geo.NewPoint(x, y)
				g.AddNewNodeToContainer(parent, n)
				return n
			}
			frame := add(nil, 0, 0, 300, 240)
			child := add(frame, 140, 60, 100, 80)
			e := g.Connect(frame, child)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			e.Points = geo.Route{{X: 60, Y: 0}, {X: 60, Y: -40}, {X: 165, Y: -40}, {X: 165, Y: 60}}
			paint := shortcutPaint{margin: 12}
			want := geo.Route{{X: 165, Y: 0}, {X: 165, Y: 60}}
			switch tc.name {
			case "right":
				e.Points = geo.Route{{X: 300, Y: 170}, {X: 340, Y: 170}, {X: 340, Y: 90}, {X: 240, Y: 90}}
				want = geo.Route{{X: 300, Y: 90}, {X: 240, Y: 90}}
			case "reversed":
				e.From, e.To = child, frame
				e.SourceArrowhead, e.TargetArrowhead = e.TargetArrowhead, layoutgraph.NoArrowhead
				slices.Reverse(e.Points)
				slices.Reverse(want)
			case "title":
				frame.Label = &layoutgraph.Label{Text: "Title", Position: label.InsideTopCenter, Width: 90, Height: 24}
			case "occupied":
				n := add(nil, 130, -160, 80, 80)
				g.Connect(frame, n).Points = geo.Route{{X: 170, Y: 0}, {X: 170, Y: -80}}
			case "explicit":
				e.KeepExplicit = true
			case "anchor":
				e.FromAnchor.Valid = true
			case "table":
				e.ToTableColumnIndex = new(int)
			case "caption":
				e.Label = &layoutgraph.Label{Text: "Caption", Width: 60, Height: 20}
			case "frame marker":
				e.SourceArrowhead = layoutgraph.TriangleArrowhead
			case "animated":
				e.Style.Animated = &layoutgraph.StyleScalar{Value: "true"}
			case "fixed":
				child.RigidSize = true
			case "rounded corner":
				child.TopLeft.X = 20
				e.Points[2].X, e.Points[3].X = 45, 45
				paint.insets = map[layoutgraph.EntityID]float64{frame.ID: 50}
			case "short":
				child.TopLeft.Y = 15
				e.Points[3].Y = 15
			case "interior":
				e.Points[1].Y, e.Points[2].Y = 30, 30
			case "nonrectangular":
				frame.SetShape(shape.CIRCLE_TYPE)
			}
			if !tc.clip {
				want = make(geo.Route, len(e.Points))
				for i, p := range e.Points {
					want[i] = p.Copy()
				}
			}
			changed, err := paint.shortenRoutes(t.Context(), g)
			if err != nil || changed != tc.clip || !slices.EqualFunc(e.Points, want, func(p, q *geo.Point) bool { return *p == *q }) {
				t.Fatalf("shortcut changed=%t err=%v got %v, want %v", changed, err, e.Points, want)
			}
		})
	}
}
