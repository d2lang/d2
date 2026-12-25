package d2scenebuild_test

import (
	"math"
	"regexp"
	"strconv"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/lib/geo"
)

var (
	svgJunctionPattern = regexp.MustCompile(`<circle [^>]*connection-junction[^>]*>`)
	svgJunctionAttrs   = regexp.MustCompile(` (cx|cy|r|stroke-width)="([^"]*)"`)
)

// A connection that ends on another connection gets a dot or a circle centered
// on that line. The native exports must paint the same one as the SVG.
func TestJunctionsMatchSVG(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		src, dst d2target.Arrowhead
		mutate   func(*d2target.Connection)
		sketch   bool
		want     int
	}{
		{name: "dot", src: d2target.NoArrowhead, dst: d2target.TriangleArrowhead, want: 1},
		{name: "circle and filled circle", src: d2target.CircleArrowhead, dst: d2target.FilledCircleArrowhead, want: 2},
		{name: "sketch", src: d2target.CircleArrowhead, dst: d2target.NoArrowhead, sketch: true, want: 2},
		{name: "gradient", src: d2target.NoArrowhead, dst: d2target.CircleArrowhead, want: 2, mutate: func(c *d2target.Connection) {
			c.Stroke = "linear-gradient(to right, red, blue)"
		}},
		{name: "animated", src: d2target.NoArrowhead, dst: d2target.CircleArrowhead, want: 2, mutate: func(c *d2target.Connection) {
			c.Animated = true
		}},
		{name: "no stroke", src: d2target.CircleArrowhead, dst: d2target.NoArrowhead, mutate: func(c *d2target.Connection) {
			c.StrokeWidth = 0
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			branch := *d2target.BaseConnection()
			branch.ID, branch.Src, branch.Dst = "branch", "top", "bottom"
			branch.SrcIsConnection, branch.DstIsConnection = true, true
			branch.Route = []*geo.Point{{X: 50, Y: 10}, {X: 50, Y: 90}}
			branch.Stroke, branch.StrokeWidth = "red", 3
			branch.SrcArrow, branch.DstArrow = tc.src, tc.dst
			if tc.mutate != nil {
				tc.mutate(&branch)
			}
			diagram := d2target.NewDiagram()
			for i, id := range []string{"top", "bottom"} {
				y := float64(10 + 80*i)
				host := *d2target.BaseConnection()
				host.ID, host.Stroke = id, "blue"
				host.Route = []*geo.Point{{X: 0, Y: y}, {X: 100, Y: y}}
				diagram.Connections = append(diagram.Connections, host)
			}
			// A label hides the lines behind it. It must not hide a junction.
			caption := &diagram.Connections[0]
			caption.Label, caption.LabelPosition, caption.FontSize = "in", "INSIDE_MIDDLE_CENTER", 16
			caption.LabelWidth, caption.LabelHeight = 13, 21
			diagram.Connections = append(diagram.Connections, branch)

			svg, err := d2svg.Render(diagram, &d2svg.RenderOpts{Sketch: &tc.sketch})
			if err != nil {
				t.Fatal(err)
			}
			doc, err := d2scenebuild.Build(t.Context(), diagram, d2scenebuild.Options{
				Sketch: tc.sketch,
				SketchBudget: d2scenebuild.SketchBudget{
					MaxOperationSets: 1_000, MaxOperations: 100_000, MaxPathCommands: 100_000,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var dots []d2scene.Ellipse
			var visit func(*d2scene.Node, bool)
			visit = func(node *d2scene.Node, masked bool) {
				masked = masked || node.Mask != nil
				switch {
				case node.ID == "branch:junctions":
					if masked {
						t.Errorf("%s is behind a mask", node.ID)
					}
					for _, child := range node.Children {
						dots = append(dots, child.Primitive.(d2scene.Ellipse))
					}
				case node.ID == "branch:src-arrowhead" && tc.src != d2target.TriangleArrowhead,
					node.ID == "branch:dst-arrowhead" && tc.dst != d2target.TriangleArrowhead:
					t.Errorf("%s is drawn beside the line", node.ID)
				case node.ID == "branch:path:reverse":
					t.Error("a branch with one arrowhead flows both ways")
				}
				for _, child := range node.Children {
					visit(child, masked)
				}
			}
			visit(doc.Root, false)

			circles := svgJunctionPattern.FindAllString(string(svg), -1)
			if len(circles) != tc.want || len(dots) != tc.want {
				t.Fatalf("%d SVG junctions and %d scene junctions, want %d", len(circles), len(dots), tc.want)
			}
			for i, circle := range circles {
				want := make(map[string]float64)
				for _, attr := range svgJunctionAttrs.FindAllStringSubmatch(circle, -1) {
					want[attr[1]], err = strconv.ParseFloat(attr[2], 64)
					if err != nil {
						t.Fatal(err)
					}
				}
				dot, width := dots[i], 0.
				paint := dot.Fill
				if dot.Stroke != nil {
					width, paint = dot.Stroke.Width, dot.Stroke.Paint
				}
				if dot.Center != (d2scene.Point{X: want["cx"], Y: want["cy"]}) || dot.RadiusX != dot.RadiusY ||
					math.Abs(dot.RadiusX-want["r"]) > 1e-3 || width != want["stroke-width"] {
					t.Errorf("junction %+v with stroke width %g, SVG has %s", dot, width, circle)
				}
				if g, ok := paint.(d2scene.LinearGradient); ok != (tc.name == "gradient") || ok && g.Units != d2scene.UserSpaceOnUse {
					t.Errorf("junction paint %#v does not continue the line's", paint)
				}
			}
		})
	}
}
