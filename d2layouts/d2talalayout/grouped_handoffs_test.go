package d2talalayout

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Two independent reader groups both have an edge to each worker. Whichever
// group and worker are first, one pair must invert. The grouped column
// drawing attains that lower bound on the final geometric paths.
func TestGroupedHandoffsAcrossNestedInterfaces(t *testing.T) {
	const nodes = `inputs.east.a
inputs.east.b
inputs.west.x
inputs.west.y
outputs.live.receive
outputs.deferred.flush
`
	const edges = `inputs.east.a -> outputs.live.receive
outputs.deferred.flush <- inputs.east.a
inputs.east.b -> outputs.deferred.flush
inputs.west.x -> outputs.live.receive
outputs.deferred.flush <- inputs.west.y`
	for _, cfg := range []struct {
		name, prefix string
		left         bool
	}{
		{"automatic", "", false},
		{"right", "direction: right\n", false},
		{"hierarchy-right", "layout: hierarchical\ndirection: right\n", false},
		{"left", "direction: left\n", true},
		{"hierarchy-left", "layout: hierarchical\ndirection: left\n", true},
	} {
		t.Run(cfg.name, func(t *testing.T) {
			g := handoffGraph(t, cfg.prefix+nodes+edges)
			if err := Layout(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			segments := make([]geo.Segment, 0, len(g.Edges))
			ports := map[geo.Point]bool{}
			for _, e := range g.Edges {
				if len(e.Route) != 2 {
					t.Fatalf("%s: expected a straight handoff, got %v", e.AbsID(), e.Route)
				}
				a, b, src, dst := e.Route[0], e.Route[1], e.Src, e.Dst
				if e.SrcArrow {
					a, b, src, dst = b, a, dst, src
				}
				outgoing, incoming := src.TopLeft.X+src.Width, dst.TopLeft.X
				if cfg.left {
					outgoing, incoming = src.TopLeft.X, dst.TopLeft.X+dst.Width
				}
				if a.X != outgoing || b.X != incoming || ports[*a] || ports[*b] {
					t.Fatalf("invalid or shared face port on %s: %v -> %v", e.AbsID(), a, b)
				}
				ports[*a], ports[*b] = true, true
				segment := geo.NewSegment(a, b)
				for _, obj := range g.Objects {
					if obj != src && obj != dst && !src.IsDescendantOf(obj) && !dst.IsDescendantOf(obj) && obj.Box.Intersects(*segment, 1) {
						t.Fatalf("%s crosses %s", e.AbsID(), obj.AbsID())
					}
					if obj.LabelPosition == nil {
						continue
					}
					w, h := float64(obj.LabelDimensions.Width), float64(obj.LabelDimensions.Height)
					tl := label.FromString(*obj.LabelPosition).GetPointOnBox(obj.Box, label.PADDING, w, h)
					if geo.NewBox(tl, w, h).Intersects(*segment, 1) {
						t.Fatalf("%s crosses %s caption", e.AbsID(), obj.AbsID())
					}
				}
				segments = append(segments, *segment)
			}
			crossings := 0
			for i, s := range segments {
				for _, o := range segments[:i] {
					if p := geo.IntersectionPoint(s.Start, s.End, o.Start, o.End); p != nil {
						for _, tip := range []*geo.Point{s.Start, s.End, o.Start, o.End} {
							if math.Hypot(tip.X-p.X, tip.Y-p.Y) < 5 {
								t.Fatal("ambiguous contact near endpoint", p)
							}
						}
						crossings++
					}
				}
			}
			if crossings != 1 {
				t.Fatalf("got %d crossings, minimum is 1", crossings)
			}
		})
	}
}

func TestGroupedHandoffsRequireBipartiteLeafEdges(t *testing.T) {
	const src = "direction: right\na.group.x -> b.z\na.group.y -> b.z\n"
	for _, extra := range []string{"a.group.x -> a.group.y", "a.group -> b.z", "a.group.x -> b.z", "b.z -> a.group.x", "a.empty"} {
		g := handoffGraph(t, src+extra)
		input, err := newSeedInput(t.Context(), g)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := hierarchy.PlaceGroupedHandoffs(t.Context(), input.graph, nil)
		if err != nil || ok {
			t.Fatalf("accepted %q: %t, %v", extra, ok, err)
		}
	}
	for _, attr := range []string{"a.group.label.near: bottom-center", "a.group.width: 200", "a.group.style.border-radius: 20", "a.group.direction: down"} {
		if supportsGroupedHandoffs(handoffGraph(t, src+attr)) {
			t.Fatalf("accepted constrained layout %q", attr)
		}
	}
}

func TestGroupedHandoffsRespectUnequalNestingDepth(t *testing.T) {
	const src = `direction: right
archive.group.inner.a -> pool.first
archive.group.inner.b -> pool.zones.warm.b
archive.c -> pool.zones.cool.c
`
	g := handoffGraph(t, src)
	input, err := newSeedInput(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	order := map[layoutgraph.EntityID]int{}
	for i, n := range g.Objects {
		order[input.bindings.objectIDs[n]] = i
	}
	trial, err := layoutgraph.Clone(t.Context(), input.graph)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := hierarchy.PlaceGroupedHandoffs(t.Context(), trial, order)
	if err != nil || !changed {
		t.Fatalf("grouped placement changed=%v: %v", changed, err)
	}
	var baseline float64
	for i, e := range trial.Edges {
		if len(e.Points) != 2 {
			t.Fatal(e.Points)
		}
		if i == 0 {
			baseline = e.Points[0].X
		}
		if e.Points[0].X != baseline || e.Points[1].X != trial.Edges[0].Points[1].X {
			t.Fatal("unequal group depths staggered the facing ports")
		}
		for _, other := range trial.Edges[:i] {
			if geo.IntersectionPoint(e.Points[0], e.Points[1], other.Points[0], other.Points[1]) != nil {
				t.Fatal("crossing between strictly matching rows")
			}
		}
	}
}

func TestHandoffAndHierarchyEffectiveStyles(t *testing.T) {
	for _, scenario := range []struct {
		key, source, node, edge  string
		shapeStroke, shapeRadius string
	}{
		{"grouped", "a.first.one -> b.fast.x\na.first.two -> b.slow.y\na.last.one -> b.fast.x\na.last.two -> b.slow.y\n", "a", "(a.first.one -> b.fast.x)[0]", "1", "10"},
		{"fork", "h -> a -> z\nh -> b -> z\nh -> c -> z\nh -> d -> z\n*.width: 96\n*.height: 52\n", "b", "(h -> a)[0]", "1.5", "6"},
	} {
		for _, root := range []string{"", "layout: hierarchical\n"} {
			t.Run(scenario.key+"/"+root, func(t *testing.T) {
				draw := func(style string) []float64 {
					g := handoffGraph(t, root+"direction: right\n"+scenario.source+style)
					return handoffGeometry(t, g)
				}
				want := draw("")
				for _, css := range []string{"stroke-width: " + scenario.shapeStroke, "border-radius: " + scenario.shapeRadius, "shadow: false", "multiple: false", "3d: false", "double-border: false", "opacity: 1.0"} {
					if got := draw(scenario.node + ".style." + css); !reflect.DeepEqual(got, want) {
						t.Errorf("shape %s changed geometry", css)
					}
				}
				for _, css := range []string{"stroke-width: 1.5", "border-radius: 8", "opacity: 1.0"} {
					if got := draw(scenario.edge + ".style." + css); !reflect.DeepEqual(got, want) {
						t.Errorf("edge %s changed geometry", css)
					}
				}
			})
		}
	}
}

func TestGroupedHandoffCaptionsAndLargerPanels(t *testing.T) {
	for _, count := range []int{7, 14} {
		for _, dir := range []string{"left", "right"} {
			t.Run(fmt.Sprintf("%d/%s", count, dir), func(t *testing.T) {
				var text strings.Builder
				fmt.Fprintf(&text, "direction: %s\n", dir)
				for i := 0; i < count; i++ {
					caption := ""
					if i == 0 {
						caption = ": live"
					}
					// Groups on both sides continue across the six-leaf threshold.
					worker := fmt.Sprintf("workers.batch.n%d", i%2)
					if count > 7 {
						worker = fmt.Sprintf("workers.g%d.n%d", i/4, i)
					}
					fmt.Fprintf(&text, "readers.g%d.n%d -> %s%s\n", i/4, i, worker, caption)
				}
				text.WriteString("readers.g0.n0.width: 145\n")
				g := handoffGraph(t, text.String())
				if err := Layout(t.Context(), g, nil); err != nil {
					t.Fatal(err)
				}
				labeled := g.Edges[0]
				if labeled.LabelPosition == nil || labeled.LabelDimensions.Width == 0 || labeled.LabelDimensions.Height == 0 {
					t.Fatal("missing positioned label")
				}
				where := 0.
				if labeled.LabelPercentage != nil {
					where = *labeled.LabelPercentage
				}
				tl, _ := label.FromString(*labeled.LabelPosition).GetPointOnRoute(labeled.Route, 2, where, float64(labeled.LabelDimensions.Width), float64(labeled.LabelDimensions.Height))
				box := geo.NewBox(tl, float64(labeled.LabelDimensions.Width), float64(labeled.LabelDimensions.Height))
				for _, edge := range g.Edges {
					if len(edge.Route) != 2 {
						t.Fatalf("%s has %d route points", edge.AbsID(), len(edge.Route))
					}
					if edge != labeled && box.Intersects(*geo.NewSegment(edge.Route[0], edge.Route[1]), 0) {
						t.Fatalf("label covers %s", edge.AbsID())
					}
				}
				if labeled.Src.Width != 145 {
					t.Fatal("lost authored size", labeled.Src.Width)
				}
				// A label in the gap stays clear of both frame outlines and their contents.
				for _, panel := range g.Root.ChildrenArray {
					if box.TopLeft.X < panel.TopLeft.X+panel.Width+label.PADDING && box.TopLeft.X+box.Width > panel.TopLeft.X-label.PADDING {
						t.Fatalf("label overlaps panel %s: %v", panel.AbsID(), box)
					}
				}
			})
		}
	}
}

func handoffGeometry(t *testing.T, g *d2graph.Graph) []float64 {
	t.Helper()
	if err := Layout(t.Context(), g, nil); err != nil {
		t.Fatal(err)
	}
	var result []float64
	for _, n := range g.Objects {
		result = append(result, n.TopLeft.X, n.TopLeft.Y, n.Width, n.Height)
	}
	for _, e := range g.Edges {
		result = append(result, float64(len(e.Route)))
		for _, p := range e.Route {
			result = append(result, p.X, p.Y)
		}
		if e.LabelPosition != nil {
			result = append(result, float64(label.FromString(*e.LabelPosition)))
		}
		if e.LabelPercentage != nil {
			result = append(result, *e.LabelPercentage)
		}
	}
	return result
}

func TestHierarchyThemePaintDefaults(t *testing.T) {
	for _, themeID := range []int64{0, 301, 302} {
		theme := d2themescatalog.Find(themeID)
		radius := 8
		if theme.SpecialRules.NoCornerRadius {
			radius = 0
		}
		for _, test := range []struct{ name, source, firstEdge string }{
			{"fan", "direction: right\nh -> a -> z\nh -> b -> z\nh -> c -> z\nh -> d -> z\n*.width: 96\n*.height: 52", "(h -> a)[0]"},
			{"terminal labels", "Gateway -> Worker: {source-arrowhead.label: request}\nWorker -> Gateway: {target-arrowhead.label: reply}", "(Gateway -> Worker)[0]"},
		} {
			t.Run(fmt.Sprintf("%d/%s", themeID, test.name), func(t *testing.T) {
				draw := func(style string) []float64 {
					g := handoffGraph(t, "layout: hierarchical\n"+test.source+"\n"+style)
					g.Theme = &theme
					return handoffGeometry(t, g)
				}
				want := draw("")
				for _, style := range []string{"stroke-width: 01.5", fmt.Sprintf("border-radius: 0%d", radius)} {
					if got := draw(test.firstEdge + ".style." + style); !reflect.DeepEqual(want, got) {
						t.Fatalf("%s changed geometry", style)
					}
				}
				changed := handoffGraph(t, test.source+"\n"+test.firstEdge+fmt.Sprintf(".style.border-radius: %d", radius+1))
				changed.Theme = &theme
				if supportsRefinementStyles(changed) {
					t.Fatal("accepted nondefault corner geometry")
				}
			})
		}
	}
}
