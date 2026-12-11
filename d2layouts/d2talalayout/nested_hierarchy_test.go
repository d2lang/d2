package d2talalayout_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Independently ranked interiors must retain their direction when the outer
// dependency graph is a fan. Use unequal labels, different fan cardinalities,
// all axes, and an incoming arrow written with reversed syntax.
func TestNestedHierarchyRanksItsPipelines(t *testing.T) {
	d2talalayout.SkipSlowUnderRace(t, 9)
	for _, direction := range []string{"right", "left", "down", "up"} {
		for _, count := range []int{3, 5} {
			t.Run(fmt.Sprintf("%s/%d", direction, count), func(t *testing.T) {
				var source strings.Builder
				fmt.Fprintf(&source, "shape: hierarchy\ndirection: %s\n", direction)
				for i := 0; i < count; i++ {
					fmt.Fprintf(&source, "region%d: {build -> audit -> publish}\nregion%d.build <- entry\n", i, i)
				}
				diagram := compileRoutingDiagram(t, t.Context(), source.String(), 1, &d2svg.RenderOpts{})
				for _, edge := range diagram.Connections {
					points := edge.Route
					if edge.SrcArrow != d2target.NoArrowhead && edge.SrcArrow != "" {
						points = slices.Clone(points)
						slices.Reverse(points)
					}
					assertNestedMonotone(t, direction, edge.ID, points)
				}
			})
		}
	}
}

func assertNestedMonotone(t *testing.T, dir, id string, points []*geo.Point) {
	t.Helper()
	axis := func(p *geo.Point) float64 {
		switch dir {
		case "right":
			return p.X
		case "left":
			return -p.X
		case "up":
			return -p.Y
		default:
			return p.Y
		}
	}
	n := len(points)
	if n < 2 || axis(points[n-1]) <= axis(points[0]) {
		t.Fatalf("%s does not advance %s: %s", id, dir, geo.Points(points).ToString())
	}
	for i := 1; i < n; i++ {
		if axis(points[i])+0.01 < axis(points[i-1]) {
			t.Fatalf("%s backtracks %s at %v -> %v", id, dir, points[i-1], points[i])
		}
	}
}

// nestedExtent returns the box of s, grown by its label when that is drawn
// outside the shape.
func nestedExtent(s d2target.Shape) (x0, y0, x1, y1 float64) {
	x0, y0 = float64(s.Pos.X), float64(s.Pos.Y)
	x1, y1 = x0+float64(s.Width), y0+float64(s.Height)
	if lx0, ly0, lx1, ly1, ok := nestedOutsideLabel(s); ok {
		x0, y0, x1, y1 = min(x0, lx0), min(y0, ly0), max(x1, lx1), max(y1, ly1)
	}
	return x0, y0, x1, y1
}

// nestedOutsideLabel returns the box of the label of s if it is drawn outside
// the shape or on its border.
func nestedOutsideLabel(s d2target.Shape) (x0, y0, x1, y1 float64, ok bool) {
	position := label.FromString(s.LabelPosition)
	if s.Label == "" || !(position.IsOutside() || position.IsBorder()) {
		return 0, 0, 0, 0, false
	}
	box := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
	tl := s.LabelTopLeft(position, s.OuterLabelBox(box))
	return tl.X, tl.Y, tl.X + float64(s.LabelWidth), tl.Y + float64(s.LabelHeight), true
}

// everyFrameRanked writes shape: hierarchy and dir on every rectangular
// container, as the keyword on a diagram once did for them all: the keyword
// ranks only the scope it is written on, and a scope runs its own direction,
// else down.
func everyFrameRanked(dir string) string {
	return "***: {&leaf: false; &shape: rectangle; shape: hierarchy}\n***: {&leaf: false; direction: " + dir + "}\n"
}

// nestedAcross is an outside label position that sticks out across a flow.
func nestedAcross(dir string) string {
	if dir == "down" || dir == "up" {
		return "outside-right-center"
	}
	return "outside-bottom-center"
}

// Separate workflows are ranked one after another. Each must keep its place
// when the next one is laid out, whatever their sizes and the flow direction.
func TestNestedHierarchySeparatesUnconnectedGroups(t *testing.T) {
	for _, test := range []struct {
		name, source string
		directions   []string
	}{
		{"frames", `shape: hierarchy
a: {x -> y -> z}
a.z -> b
c: {x -> y -> z}
c.z -> d
e -> f
`, []string{"right", "left", "down", "up"}},
		// Only rectangles count as overlaps when a candidate is compared with
		// the incumbent, so with other shapes a wrong placement would reach the
		// drawing. Not down: there the ordinary drawing is as good and smaller,
		// so the nested route is not under test.
		{"round", `shape: hierarchy
a -> b
a.shape: circle
b.shape: circle
c -> d
c.shape: queue
d.shape: cylinder
e: {x -> y -> z}
e.z -> f
`, []string{"right", "left", "up"}},
		// Each group must also clear the outside labels of the one before.
		// Not down, for the same reason as above.
		{"labels", `shape: hierarchy
a -> b
a.label: a long label beside a
a.label.near: ACROSS
c -> d
c.label: a long label beside c
c.label.near: ACROSS
e: {x -> y -> z}
e.z -> f
`, []string{"right", "left", "up"}},
	} {
		for _, d := range test.directions {
			t.Run(test.name+"/"+d, func(t *testing.T) {
				source := strings.ReplaceAll(test.source, "ACROSS", nestedAcross(d)) + "direction: " + d + "\n" + everyFrameRanked(d)
				diagram := compileRoutingDiagram(t, t.Context(), source, 1, &d2svg.RenderOpts{})
				for _, e := range diagram.Connections {
					assertNestedMonotone(t, d, e.ID, e.Route)
				}
				// No group overlaps another, with their outside labels. Ranked,
				// the groups lie next to each other across the flow, in source
				// order. The drawing before the ranking may win instead when it
				// keeps the keyword too (considerNestedTrialInstead), as it does
				// here for the round shapes and the labels; it can stand two
				// groups one after the other along the flow.
				var boxes [][4]float64
				for _, group := range [][]string{{"a", "b"}, {"c", "d"}, {"e", "f"}} {
					box := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
					for _, s := range diagram.Shapes {
						if slices.Contains(group, s.ID) {
							x0, y0, x1, y1 := nestedExtent(s)
							box = [4]float64{min(box[0], x0), min(box[1], y0), max(box[2], x1), max(box[3], y1)}
						}
					}
					for i, other := range boxes {
						if box[0] < other[2] && other[0] < box[2] && box[1] < other[3] && other[1] < box[3] {
							t.Fatalf("group %v at %v overlaps group %d at %v", group, box, i, other)
						}
					}
					boxes = append(boxes, box)
				}
			})
		}
	}
}

func TestNestedHierarchyPacksUnconnectedSiblings(t *testing.T) {
	const source = `shape: hierarchy
direction: right
input.api.public
input.api.private
input.web.public
input.web.private
worker.fast.task
worker.batch.task
input.api.public -> worker.fast.task
input.api.public -> worker.batch.task
input.api.private -> worker.batch.task
input.web.public -> worker.fast.task
input.web.private -> worker.batch.task
`
	for _, d := range []string{"right", "left", "down", "up"} {
		t.Run(d, func(t *testing.T) {
			input := strings.Replace(source, "direction: right", "direction: "+d, 1) + everyFrameRanked(d)
			diagram := compileRoutingDiagram(t, t.Context(), input, 1, &d2svg.RenderOpts{})
			if d == "right" {
				for _, s := range diagram.Shapes {
					if s.ID == "worker.fast" && s.LabelPosition != "INSIDE_TOP_CENTER" {
						t.Fatalf("automatic frame title below its child: %s", s.LabelPosition)
					}
				}
			}
			for _, group := range []string{"input.api", "input.web"} {
				ends := make([][2]int, 0, 2)
				for _, s := range diagram.Shapes {
					if s.ID == group+".public" || s.ID == group+".private" {
						start, length := s.Pos.Y, s.Height
						if d == "down" || d == "up" {
							start, length = s.Pos.X, s.Width
						}
						ends = append(ends, [2]int{start, start + length})
					}
				}
				if len(ends) != 2 {
					t.Fatalf("missing children of %s", group)
				}
				if ends[0][0] > ends[1][0] {
					ends[0], ends[1] = ends[1], ends[0]
				}
				if gap := ends[1][0] - ends[0][1]; math.Abs(float64(gap)-20) > 1 {
					t.Fatalf("%s has a %d-unit sibling gap", group, gap)
				}
			}
			for _, e := range diagram.Connections {
				assertNestedMonotone(t, d, e.ID, e.Route)
			}
		})
	}
	t.Run("authored title", func(t *testing.T) {
		diagram := compileRoutingDiagram(t, t.Context(), source+everyFrameRanked("right")+"worker.fast.label.near: outside-bottom-center\n", 1, &d2svg.RenderOpts{})
		for _, s := range diagram.Shapes {
			if s.ID == "worker.fast" && s.LabelPosition != "OUTSIDE_BOTTOM_CENTER" {
				t.Fatalf("authored frame title moved to %s", s.LabelPosition)
			}
		}
	})
}

// A shape without a connection to its siblings must not cost them their ranks.
// Fully unconnected shapes share one compact grid instead of a place each
// across the flow. Here it lies beside the ranked shapes, across the flow from
// them. A chain leaves room there. A fan is wider than tall, but connections
// enter its first rank and leave its last, and rows of loose shapes under it
// would stand in their way. Shapes connected outside their frame stay side by
// side, where each keeps a clear way out.
func TestNestedHierarchyKeepsRanksBesideLooseShapes(t *testing.T) {
	d2talalayout.SkipSlowUnderRace(t, 7)
	for _, frame := range []struct{ name, source string }{
		// A chain is longer along the flow than across it.
		{"chain", "a: {l; m; n; x -> y -> z}\n"},
		// A fan is wider across the flow than along it, and its connections
		// leave the frame on the far side.
		{"fan", "a: {l; m; n; x -> y; x -> z; x -> w}\na.y -> g\na.z -> g\na.w -> g\n"},
	} {
		source := "shape: hierarchy\nn\ne -> a.x\ne -> b.x\n" + frame.source + "b: {p; q; x -> y -> z}\nb.p -> c\nb.q -> d\n"
		for _, d := range []string{"right", "left", "down", "up"} {
			t.Run(frame.name+"/"+d, func(t *testing.T) {
				diagram := compileRoutingDiagram(t, t.Context(), source+"direction: "+d+"\n"+everyFrameRanked(d), 1, &d2svg.RenderOpts{})
				for _, e := range diagram.Connections {
					assertNestedMonotone(t, d, e.ID, e.Route)
				}
				along, across := map[string]int{}, map[string]int{}
				for _, s := range diagram.Shapes {
					along[s.ID], across[s.ID] = s.Pos.X, s.Pos.Y
					if d == "down" || d == "up" {
						along[s.ID], across[s.ID] = s.Pos.Y, s.Pos.X
					}
				}
				// Across the flow, the unconnected shapes of a start after its
				// ranked shapes end.
				loose, ranked := math.MaxInt, math.MinInt
				for _, s := range diagram.Shapes {
					if !strings.HasPrefix(s.ID, "a.") {
						continue
					}
					if s.ID == "a.l" || s.ID == "a.m" || s.ID == "a.n" {
						loose = min(loose, across[s.ID])
					} else if d == "down" || d == "up" {
						ranked = max(ranked, s.Pos.X+s.Width)
					} else {
						ranked = max(ranked, s.Pos.Y+s.Height)
					}
				}
				if loose <= ranked {
					t.Errorf("unconnected shapes start at %d across the flow, before the ranked shapes end at %d", loose, ranked)
				}
				if along["b.p"] != along["b.q"] {
					t.Errorf("shapes connected outside their frame start at %d and %d", along["b.p"], along["b.q"])
				}
			})
		}
	}
}

// A loose shape keeps clear of the outside labels of the ranked shapes. The
// comparison with the ordinary layout would not notice a round one on a label.
func TestNestedHierarchyKeepsLooseShapesOffLabels(t *testing.T) {
	const source = `shape: hierarchy
x: {
  a -> b
  a.label: a rather long label for a
  a.label.near: ACROSS
  c.shape: circle
  c.label: ""
}
x.b -> y
`
	for _, d := range []string{"right", "left", "down", "up"} {
		t.Run(d, func(t *testing.T) {
			input := strings.ReplaceAll(source, "ACROSS", nestedAcross(d)) + "direction: " + d + "\n"
			diagram := compileRoutingDiagram(t, t.Context(), input, 1, &d2svg.RenderOpts{})
			shapes := make(map[string]d2target.Shape)
			for _, s := range diagram.Shapes {
				shapes[s.ID] = s
			}
			lx0, ly0, lx1, ly1, ok := nestedOutsideLabel(shapes["x.a"])
			if !ok {
				t.Fatalf("x.a has no outside label: %q", shapes["x.a"].LabelPosition)
			}
			c := shapes["x.c"]
			if float64(c.Pos.X) < lx1 && lx0 < float64(c.Pos.X+c.Width) && float64(c.Pos.Y) < ly1 && ly0 < float64(c.Pos.Y+c.Height) {
				t.Errorf("x.c at %v covers the label of x.a, %v,%v to %v,%v", c.Pos, lx0, ly0, lx1, ly1)
			}
		})
	}
}

// Icons no longer keep a requested hierarchy from being laid out in ranks. The
// labels pass places them, and the nested placement keeps the room the
// ordinary one keeps for them. Each source is drawn in ranks, every connection
// advancing and each pair of shapes listed in order along the flow, and no
// icon or label covers a shape, another icon or label, or a connection, or
// leaves its frame. While icons were refused, the ordinary layout ran some of
// these connections against the flow in every direction.
func TestNestedHierarchyKeepsIconsClear(t *testing.T) {
	d2talalayout.SkipSlowUnderRace(t, 3)
	for _, tc := range []struct {
		name, source string
		order        [][2]string
		directions   []string
	}{
		// Icons on leaves, which the labels pass puts inside them.
		{"leaves", `shape: hierarchy
svc: Services {
  gw: Gateway {icon: status.svg}
  a: Accounts {icon: status.svg}
  b: Billing {icon: status.svg}
  c: Catalog {icon: status.svg}
  d: Delivery {icon: status.svg}
  gw -> a
  gw -> b
  gw -> c
  gw -> d
}
store: Storage {
  pg: Postgres {icon: status.svg}
  s3: Object store {icon: status.svg}
}
svc.a -> store.pg
svc.b -> store.pg
svc.c -> store.s3
svc.d -> store.s3
`, [][2]string{{"svc", "store"}, {"svc.gw", "svc.a"}, {"svc.gw", "svc.d"}}, nil},
		// Icons on frames, one inside the other, which the labels pass
		// puts in their padding.
		{"frames", `shape: hierarchy
cloud: Cloud {
  icon: status.svg
  vpc: VPC {
    icon: status.svg
    gw: Gateway
    a: Accounts
    b: Billing
    c: Catalog
    gw -> a
    gw -> b
    gw -> c
  }
  q: Queue
  vpc.a -> q
  vpc.c -> q
}
user: User
user -> cloud.vpc.gw
`, [][2]string{{"user", "cloud"}, {"cloud.vpc", "cloud.q"}, {"cloud.vpc.gw", "cloud.vpc.b"}}, nil},
		// Icons the source puts outside frames, one of them between two
		// ranks when the flow runs right. Not left or up: there the candidate
		// covers an icon, so the ordinary layout is kept.
		{"outside", `shape: hierarchy
web: Web tier {
  icon: status.svg
  icon.near: outside-top-left
  lb: Load balancer
  app: App server
  lb -> app
}
data: Data tier {
  icon: status.svg
  icon.near: outside-right-center
  db: Database
  cache: Cache
  db -> cache
}
ops: Ops {
  icon: status.svg
  icon.near: outside-bottom-right
  mon: Monitor
}
web.app -> data.db
web.app -> data.cache
data.db -> ops.mon
`, [][2]string{{"web", "data"}, {"data", "ops"}, {"web.lb", "web.app"}}, []string{"right", "down"}},
	} {
		directions := tc.directions
		if directions == nil {
			directions = []string{"right", "left", "down", "up"}
		}
		for _, d := range directions {
			t.Run(tc.name+"/"+d, func(t *testing.T) {
				diagram := compileRoutingDiagram(t, t.Context(), tc.source+"direction: "+d+"\n"+everyFrameRanked(d), 1, &d2svg.RenderOpts{})
				for _, e := range diagram.Connections {
					assertNestedMonotone(t, d, e.ID, e.Route)
				}
				// Where each shape starts and ends along the flow.
				starts, ends := map[string]float64{}, map[string]float64{}
				for _, s := range diagram.Shapes {
					start, length := float64(s.Pos.X), float64(s.Width)
					if d == "down" || d == "up" {
						start, length = float64(s.Pos.Y), float64(s.Height)
					}
					starts[s.ID], ends[s.ID] = start, start+length
					if d == "left" || d == "up" {
						starts[s.ID], ends[s.ID] = -start-length, -start
					}
				}
				for _, pair := range tc.order {
					if ends[pair[0]] > starts[pair[1]] {
						t.Errorf("%s ends at %v along the flow, after %s starts at %v", pair[0], ends[pair[0]], pair[1], starts[pair[1]])
					}
				}
				assertNestedDecorationsClear(t, diagram)
			})
		}
	}
}

// assertNestedDecorationsClear fails when the label or icon of a shape covers
// a shape that is not its ancestor, another label or icon, or a connection, or
// leaves the frame of its shape. A box may touch what it must not cover.
func assertNestedDecorationsClear(t *testing.T, diagram *d2target.Diagram) {
	t.Helper()
	type decoration struct {
		name, owner string
		box         geo.Box
	}
	bodies := make(map[string]geo.Box, len(diagram.Shapes))
	var decorations []decoration
	for _, s := range diagram.Shapes {
		bodies[s.ID] = *geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
		outline := s.Geometry()
		if s.Label != "" {
			position := label.FromString(s.LabelPosition)
			at := s.LabelTopLeft(position, s.LabelBox(position, outline))
			decorations = append(decorations, decoration{"label of " + s.ID, s.ID, *geo.NewBox(at, float64(s.LabelWidth), float64(s.LabelHeight))})
		}
		if s.Icon != nil && s.Type != d2target.ShapeImage {
			decorations = append(decorations, decoration{"icon of " + s.ID, s.ID, *s.IconBounds(outline)})
		}
	}
	// A pixel of slack on each side, for rounding.
	inset := func(b geo.Box) geo.Box {
		return *geo.NewBox(geo.NewPoint(b.TopLeft.X+1, b.TopLeft.Y+1), b.Width-2, b.Height-2)
	}
	for i, dec := range decorations {
		box := inset(dec.box)
		for id, body := range bodies {
			if id != dec.owner && !strings.HasPrefix(dec.owner, id+".") && box.Overlaps(body) {
				t.Errorf("the %s covers %s", dec.name, id)
			}
		}
		if dot := strings.LastIndex(dec.owner, "."); dot >= 0 {
			frame := bodies[dec.owner[:dot]]
			if box.TopLeft.X < frame.TopLeft.X || box.TopLeft.Y < frame.TopLeft.Y ||
				box.TopLeft.X+box.Width > frame.TopLeft.X+frame.Width || box.TopLeft.Y+box.Height > frame.TopLeft.Y+frame.Height {
				t.Errorf("the %s leaves %s", dec.name, dec.owner[:dot])
			}
		}
		for _, other := range decorations[i+1:] {
			if box.Overlaps(other.box) {
				t.Errorf("the %s covers the %s", dec.name, other.name)
			}
		}
		// The routes run in horizontal and vertical segments, each the box
		// of its ends.
		for _, e := range diagram.Connections {
			for j := 1; j < len(e.Route); j++ {
				p, q := e.Route[j-1], e.Route[j]
				if box.Overlaps(*geo.NewBox(geo.NewPoint(min(p.X, q.X), min(p.Y, q.Y)), math.Abs(p.X-q.X), math.Abs(p.Y-q.Y))) {
					t.Errorf("%s runs through the %s", e.ID, dec.name)
					break
				}
			}
		}
	}
}

// A self-loop needs room beside its shape. The nested placement keeps the room
// that each loop took in the ordinary layout, in the strips, between the peers
// of a rank and between ranks. In the second source the loop sits between the
// peers of a rank. Each loop here used to run through a neighbor that is not a
// rectangle, and only rectangles count as obstructions when the candidate is
// compared. The generated sources are kept as reduced, empty frames included,
// because their names seed the layout.
func TestNestedHierarchyKeepsLoopsClear(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"room", `lodin: {
}
zofil: {
  dumar: Nepo Sipel Meso {shape: queue}
}
zidi: {
  subo: {shape: circle}
  neko: {shape: queue}
}
lodin.maba <- zofil.dumar
lodin -> zidi.siper
lodin.maba -> lodin.rega
zofil.dumar <-> zofil.nini
zofil.nini -> zofil.kirer
zidi.siper -> zidi.subo
zofil.sufun -> zofil.sufun
zidi.neko -> zidi.neko
`},
		{"ranked", `zema: {
  rimus: {
    foza: {
    }
  }
  rovul: {
  }
}
tiga: {
  shape: hierarchy
  vunen: {
    palel: {shape: circle}
  }
  ziva: {
  }
  debo: Piru {shape: person}
}
fona: {
}
zekan: {
}
zema.mules -> zema.rimus: zipur
tiga.ziva.niti -> tiga.debo
tiga.vunen.palel -> tiga.vunen.turi
tiga.vunen.fefe -> tiga.vunen.turi
tiga.vunen.vapil -> tiga.vunen.bepa
tiga.ziva.gazes -> tiga.ziva.niti
zekan.vanon -> zekan.bisel
tiga.vunen.fefe -> tiga.vunen.fefe
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertLoopsClear(t, compileWithDefaults(t, tc.source))
		})
	}
}

func TestNestedHierarchyRoundedTerminalClearance(t *testing.T) {
	const source = `shape: hierarchy
direction: right
ingest: {api; job}
transform: {clean; merge}
serve: {web; batch; events; edge}
ingest.api -> transform.clean
ingest.api -> transform.merge
ingest.job -> transform.clean
ingest.job -> transform.merge
transform.clean -> serve.batch
transform.clean -> serve.events
transform.clean -> serve.web
transform.merge -> serve.edge
transform.clean.style.border-radius: 40
ingest.job.style.border-radius: 32
`
	d := compileRoutingDiagram(t, t.Context(), source, 1, &d2svg.RenderOpts{})
	for _, s := range d.Shapes {
		if s.ID != "transform.clean" {
			continue
		}
		r := float64(s.BorderRadius)
		x, y := float64(s.Pos.X), float64(s.Pos.Y)
		for _, e := range d.Connections {
			if e.Dst != s.ID {
				continue
			}
			tip := e.Route[len(e.Route)-1]
			cx := min(x+float64(s.Width)-r, max(x+r, tip.X))
			cy := min(y+float64(s.Height)-r, max(y+r, tip.Y))
			// A rectangular candidate previously left this arrowhead over
			// 20 units away from the rounded face.
			if gap := math.Hypot(tip.X-cx, tip.Y-cy) - r; gap > 6 {
				t.Fatalf("%s arrow terminal floats %.1f units beyond its rounded shape", e.ID, gap)
			}
		}
	}
}

// A shape connected to a shape inside a frame lines up with that shape, not
// with the frame, so the connection runs straight between their middles. The
// unconnected cache puts web and api off the middle of their frame. Before the
// fix, these connections ran straight too, but over 20 off the middles.
func TestNestedHierarchyLinesUpPorts(t *testing.T) {
	const source = `shape: hierarchy
user -> app.web
app: {
  web -> api
  cache
}
app.api -> db
`
	for _, d := range []string{"right", "left", "down", "up"} {
		t.Run(d, func(t *testing.T) {
			diagram := compileRoutingDiagram(t, t.Context(), source+"direction: "+d+"\n"+everyFrameRanked(d), 1, &d2svg.RenderOpts{})
			across := make(map[string]float64)
			for _, s := range diagram.Shapes {
				across[s.ID] = float64(s.Pos.Y) + float64(s.Height)/2
				if d == "down" || d == "up" {
					across[s.ID] = float64(s.Pos.X) + float64(s.Width)/2
				}
			}
			if off := math.Abs(across["app"] - across["app.web"]); off < 10 {
				t.Fatalf("app.web is only %.1f off the middle of app", off)
			}
			for _, pair := range [][2]string{{"user", "app.web"}, {"db", "app.api"}} {
				if off := math.Abs(across[pair[0]] - across[pair[1]]); off > 1 {
					t.Errorf("%s is %.1f off the middle of %s", pair[0], off, pair[1])
				}
			}
			for _, e := range diagram.Connections {
				assertNestedMonotone(t, d, e.ID, e.Route)
				for _, p := range e.Route[1:] {
					bend := math.Abs(p.Y - e.Route[0].Y)
					if d == "down" || d == "up" {
						bend = math.Abs(p.X - e.Route[0].X)
					}
					if bend > 1 {
						t.Errorf("%s bends: %s", e.ID, geo.Points(e.Route).ToString())
						break
					}
				}
				at := e.Route[0].Y
				if d == "down" || d == "up" {
					at = e.Route[0].X
				}
				for _, end := range []string{e.Src, e.Dst} {
					if off := math.Abs(at - across[end]); off > 1 {
						t.Errorf("%s runs %.1f off the middle of %s", e.ID, off, end)
					}
				}
			}
		})
	}
}

// Nini and kirer stand between dumar and the border of zofil that faces lodin,
// so the connection from dumar to maba could not run straight between their
// middles. Lining maba up with dumar would only send it around zofil.
func TestNestedHierarchyLeavesBlockedPorts(t *testing.T) {
	const source = `shape: hierarchy
lodin: {
  maba -> rega
}
zofil: {
  dumar: Nepo Sipel Meso {shape: queue}
  dumar <-> nini
  nini -> kirer
  sufun -> sufun
}
zofil.dumar -> lodin.maba
`
	for _, d := range []string{"down", "up", "right", "left"} {
		t.Run(d, func(t *testing.T) {
			diagram := compileRoutingDiagram(t, t.Context(), source+"direction: "+d+"\n"+everyFrameRanked(d), 1, &d2svg.RenderOpts{})
			found := false
			for _, e := range diagram.Connections {
				if e.Src != "zofil.dumar" || e.Dst != "lodin.maba" {
					continue
				}
				found = true
				bends := 0
				for i := 1; i+1 < len(e.Route); i++ {
					a, b, c := e.Route[i-1], e.Route[i], e.Route[i+1]
					if math.Abs((b.X-a.X)*(c.Y-b.Y)-(b.Y-a.Y)*(c.X-b.X)) > 0.01 {
						bends++
					}
				}
				if bends > 1 {
					// In direction: left, sufun sits to the left of dumar with its
					// top-left self-loop occupying the lower corridor between dumar
					// and maba; crossing-aware routing routes cleanly over zofil (2
					// bends, 0 crossings) instead of crossing sufun's self-loop twice,
					// allowing the nested leftward layout to win.
					if d != "left" || bends > 2 {
						t.Errorf("%s bends %d times: %s", e.ID, bends, geo.Points(e.Route).ToString())
					}
				}
			}
			if !found {
				t.Fatal("no connection from zofil.dumar to lodin.maba")
			}
		})
	}
}

// Lined up with the shapes they connect to, the blocks of these diagrams cost
// a crossing (posk) or cover text (kesto), so that candidate is refused. The
// ranked placement as it is, tried next, wins: every connection advances.
func TestNestedHierarchyRetriesRankedPlacement(t *testing.T) {
	const posk = `shape: hierarchy
tavi -> mirol
mirol -> posk.elun
tavi -> posk.barit
tavi -> quso
posk: {
  elun -> barit
  fendo
}
posk.barit -> quso
mirol -> posk.fendo
`
	const kesto = `shape: hierarchy
kesto: {
  vamir: a wide label of vamir
  vamir.width: 60
  vamir.height: 60
  vamir.label.near: outside-left-center
  vamir -> tolu.pera
  tolu: {
    pera -> duno
    sile
    gavo
  }
}
`
	for _, tc := range []struct{ name, source, dir string }{
		{"posk", posk, "down"},
		{"kesto", kesto, "down"},
		{"kesto", kesto, "up"},
	} {
		t.Run(tc.name+"/"+tc.dir, func(t *testing.T) {
			diagram := compileRoutingDiagram(t, t.Context(), tc.source+"direction: "+tc.dir+"\n"+everyFrameRanked(tc.dir), 1, &d2svg.RenderOpts{})
			if len(diagram.Connections) == 0 {
				t.Fatal("no connections")
			}
			for _, e := range diagram.Connections {
				assertNestedMonotone(t, tc.dir, e.ID, e.Route)
			}
		})
	}
}

// Lined up with the shapes they connect to, the blocks of these diagrams beat
// the ordinary layout but cost more than the ranked placement as it is: a bend
// more and a long way around the top for pemba's connection to kalv.orla, or a
// crossing of odrena's connections to yaro. The ranked placement is kept.
func TestNestedHierarchyKeepsRankedPlacementWhenLiningUpCosts(t *testing.T) {
	const pemba = `shape: hierarchy
direction: left
pemba -> suro
suro -> kalv.meti
pemba -> kalv.orla
pemba -> vasko
kalv: {
  meti -> orla
  tunik
}
kalv.orla -> vasko
suro -> lirr
`
	const odrena = `shape: hierarchy
direction: down
odrena -> rulas
rulas -> yaro.dove
odrena -> yaro.crima
odrena -> tilo
yaro: {
  dove -> crima
  shom
}
yaro.crima -> tilo
odrena -> yaro.shom
odrena -> yaro.dove
`
	for _, tc := range []struct {
		name, source, dir string
		bends, crossings  int
	}{
		{"pemba", pemba, "left", 7, 0},
		{"odrena", odrena, "down", 8, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diagram := compileRoutingDiagram(t, t.Context(), tc.source+everyFrameRanked(tc.dir), 1, &d2svg.RenderOpts{})
			if len(diagram.Connections) == 0 {
				t.Fatal("no connections")
			}
			bends := 0
			for _, e := range diagram.Connections {
				assertNestedMonotone(t, tc.dir, e.ID, e.Route)
				for i := 1; i+1 < len(e.Route); i++ {
					a, b, c := e.Route[i-1], e.Route[i], e.Route[i+1]
					if math.Abs((b.X-a.X)*(c.Y-b.Y)-(b.Y-a.Y)*(c.X-b.X)) > 0.01 {
						bends++
					}
				}
			}
			if bends > tc.bends {
				t.Errorf("bends: %d, want at most %d", bends, tc.bends)
			}
			if n := fanRouteCrossings(diagram.Connections); n > tc.crossings {
				t.Errorf("crossings: %d, want at most %d", n, tc.crossings)
			}
		})
	}
}

// The ordinary placement derives nears and clusters that nobody wrote. They
// must not keep a requested hierarchy from being laid out, nor bundle the new
// routes so that the candidate loses the comparison.
func TestNestedHierarchyReplacesDerivedNearsAndClusters(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"clusters", `shape: hierarchy
a -> x.c
b -> x.c
x: {
  c -> d
  c -> e
  c -> f
}
x.d -> g
`},
		{"nears", `shape: hierarchy
a -> x.b
a -> x.c
x: {
  b -> d
  c -> d
  c -> e
}
x.d -> f
`},
		{"cluster outside", `a -> b
a -> c
x: {
  shape: hierarchy
  y: {d -> e}
  z: {f -> g}
  w: {h -> i}
  y.e -> j
  z.g -> j
  w.i -> j
}
x.j -> a
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.source
			if strings.HasPrefix(source, "shape: hierarchy") {
				source += everyFrameRanked("down")
			}
			diagram := compileRoutingDiagram(t, t.Context(), source, 1, &d2svg.RenderOpts{})
			shapes := make(map[string]d2target.Shape)
			for _, s := range diagram.Shapes {
				shapes[s.ID] = s
			}
			var fan []*geo.Point
			for _, e := range diagram.Connections {
				if e.Src == "a" {
					fan = append(fan, e.Route[0])
				}
				// In "cluster outside" only x asks for a hierarchy.
				if tc.name == "cluster outside" && !strings.HasPrefix(e.ID, "x.") {
					continue
				}
				assertNestedMonotone(t, "down", e.ID, e.Route)
				if src, dst := shapes[e.Src], shapes[e.Dst]; dst.Pos.Y < src.Pos.Y+src.Height {
					t.Errorf("%s does not reach a lower rank", e.ID)
				}
			}
			// Only x is laid out again here, so the cluster of b and c outside
			// it survives and a's two arrows still leave on one shared shaft.
			if tc.name == "cluster outside" && !fan[0].Equals(fan[1]) {
				t.Errorf("a no longer starts one shaft for its fan: %v, %v", fan[0], fan[1])
			}
		})
	}
}
