package d2talalayout

import (
	"math"
	"net/url"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestStaticConnectorIconClearsItsEndpoints(t *testing.T) {
	for _, direction := range []string{"right", "left", "down", "up"} {
		for _, arrow := range []string{"->", "<-"} {
			t.Run(direction+arrow, func(t *testing.T) {
				d := compileDiagramWithDefaultTALA(t, "direction: "+direction+"\na "+arrow+" b: hello {icon: https://example.com/alarm.svg}")
				e := d.Connections[0]
				size := float64(e.IconSize())
				icon := geo.NewBox(e.GetIconPosition(), size, size)
				text := geo.NewBox(e.GetLabelTopLeft(), float64(e.LabelWidth), float64(e.LabelHeight))
				for _, n := range d.Shapes {
					box := n.Geometry().GetBox()
					if icon.Overlaps(*box) || text.Overlaps(*box) {
						t.Errorf("icon %v or text %v overlaps %s", *icon.TopLeft, *text.TopLeft, n.ID)
					}
				}
				if direction == "right" || direction == "left" {
					// Even a caption just clear of both boxes can mask the arrowhead.
					a, b := e.Route[0].X, e.Route[len(e.Route)-1].X
					left, right := icon.TopLeft.X-min(a, b), max(a, b)-text.TopLeft.X-text.Width
					if min(left, right) < layoutgraph.MinArrowheadClearance || math.Abs(left-right) > 1 {
						t.Errorf("unbalanced or obscured shaft, left and right gaps %.1f, %.1f", left, right)
					}
				}
			})
		}
	}
}

func TestStaticConnectorObstacleMatchesRenderer(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		for _, height := range []int{0, 17, 48} {
			g, e := newD2TransactionGraph(false)
			e.SrcArrow, e.DstArrow = reverse, !reverse
			e.Route = geo.Route{{X: 33, Y: 20}, {X: 33, Y: 200}, {X: 300, Y: 200}}
			e.Icon = &url.URL{Path: "alarm.svg"}
			e.IconStyle.Animated = &d2graph.Scalar{Value: "false"}
			if height == 0 {
				e.IconPosition = &d2graph.Scalar{Value: "outside-top-left"}
			} else {
				e.Label.Value = "hello"
				e.LabelDimensions = d2target.TextDimensions{Width: 27, Height: height}
				e.LabelPosition = new(label.UnlockedBottom.String())
				e.LabelPercentage = new(.23)
			}
			want := d2exporter.ToConnection(e, g.Theme)
			input := layoutgraph.NewGraph()
			if _, err := translateGraph(t.Context(), g, input, true); err != nil {
				t.Fatal(err)
			}
			a := input.Edges[0]
			top := want.GetIconPosition()
			w, h := float64(want.IconSize()), float64(want.IconSize())
			if height > 0 {
				text := want.GetLabelTopLeft()
				top.Y = min(top.Y, text.Y)
				w = text.X + float64(want.LabelWidth) - top.X
				h = max(h, float64(want.LabelHeight))
			}
			if p := a.RenderedLabelTopLeft(); !p.Equals(top) || a.Label.Width != w || a.Label.Height != h {
				t.Errorf("reverse %t, height %d: obstacle %v %.1fx%.1f, want %v %.1fx%.1f", reverse, height, p, a.Label.Width, a.Label.Height, top, w, h)
			}
			patch, err := buildEdgePatch(t.Context(), e, a, true)
			if err != nil {
				t.Fatal(err)
			}
			if height == 0 {
				if patch.label != nil || !a.Label.PositionFixed() {
					t.Error("standalone icon must remain fixed without exporting a caption")
				}
			} else if *patch.label.dimensions != e.LabelDimensions {
				t.Error("icon changed the exported text dimensions")
			}
		}
	}
}

func TestStaticIconCaptionPreservesArrowheads(t *testing.T) {
	for _, src := range []string{
		`direction: left
a <-> b: A longer edge label { icon: https://example.com/alarm.svg }
a -> c
b -> d
c -> d`,
		`direction: right
a -> b: hello { icon: https://example.com/alarm.svg; target-arrowhead.shape: diamond; style.stroke-width: 12 }`,
	} {
		d := compileDiagramWithDefaultTALA(t, src)
		e := d.Connections[0]
		i, text := e.GetIconPosition(), e.GetLabelTopLeft()
		box := geo.NewBox(i, text.X+float64(e.LabelWidth)-i.X, float64(e.IconSize()))
		for j, port := range []*geo.Point{e.Route[0], e.Route[len(e.Route)-1]} {
			arrow := [2]d2target.Arrowhead{e.SrcArrow, e.DstArrow}[j]
			w, h := arrow.Dimensions(e.StrokeWidth)
			r := max(w, h)
			if r > 0 && box.Overlaps(*geo.NewBox(geo.NewPoint(port.X-r, port.Y-r), 2*r, 2*r)) {
				t.Errorf("caption at %v masks the %s arrowhead at %v", i, arrow, port)
			}
		}
	}
}

func TestStandaloneIconClearsMarkerAtAuthoredPosition(t *testing.T) {
	for _, tc := range []struct {
		name, direction, arrow, options string
		fraction                        float64
	}{
		{"large marker", "right", "->", "target-arrowhead.shape: diamond; style.stroke-width: 12", .5},
		{"near target", "down", "->", "icon.near: center-right", .75},
		{"near source", "right", "<-", "icon.near: center-left", .25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileDiagramWithDefaultTALA(t, "direction: "+tc.direction+"\na "+tc.arrow+" b: {icon: https://example.com/icon.svg; "+tc.options+"}")
			e := d.Connections[0]
			i, size := e.GetIconPosition(), float64(e.IconSize())
			if len(e.Route) != 2 || i == nil {
				t.Fatalf("expected a standalone icon on a straight edge, got %+v", e)
			}
			// Icon anchors follow the authored route, even when TALA reverses it.
			a, b := e.Route[0], e.Route[1]
			mid := geo.NewPoint(i.X+size/2, i.Y+size/2)
			if math.Abs(mid.X-a.X-(b.X-a.X)*tc.fraction) > 1 || math.Abs(mid.Y-a.Y-(b.Y-a.Y)*tc.fraction) > 1 {
				t.Fatalf("icon center %v moved away from fraction %v of %v -> %v", mid, tc.fraction, a, b)
			}
			port, marker := b, e.DstArrow
			if tc.arrow == "<-" {
				port, marker = a, e.SrcArrow
			}
			w, _ := marker.Dimensions(e.StrokeWidth)
			if gap := math.Hypot(port.X-mid.X, port.Y-mid.Y) - size/2; gap < w {
				t.Errorf("only %.1f px between icon and endpoint for a %.1f px marker", gap, w)
			}
		})
	}
}
