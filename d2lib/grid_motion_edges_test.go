package d2lib

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
)

func gridEdgeTestShape(id string, x, y int) d2target.Shape {
	s := *d2target.BaseShape()
	s.ID, s.Type = id, d2target.ShapeRectangle
	s.Pos, s.Width, s.Height = d2target.Point{X: x, Y: y}, 40, 40
	return s
}

func gridEdgeTestConnection(id, src, dst string, route ...*geo.Point) d2target.Connection {
	e := *d2target.BaseConnection()
	e.ID, e.Src, e.Dst, e.Route = id, src, dst, route
	e.Label, e.LabelPosition = "consume", "INSIDE_MIDDLE_CENTER"
	e.FontSize, e.LabelWidth, e.LabelHeight = 12, 48, 12
	return e
}

func TestGridMotionAttachedRouting(t *testing.T) {
	a, b := gridEdgeTestShape("a", 0, 0), gridEdgeTestShape("b", 200, 0)
	a.Type = d2target.ShapeOval
	e := gridEdgeTestConnection("link", "a", "b", geo.NewPoint(40, 20), geo.NewPoint(200, 20))
	before := &d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: []d2target.Connection{e}}
	a.Pos.X, b.Pos.X = 200, 0
	e.Route = []*geo.Point{geo.NewPoint(200, 20), geo.NewPoint(40, 20)}
	after := &d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: []d2target.Connection{e}}
	m := newGridMotionEdges(before, after, nil, nil, map[string]bool{"a": true, "b": true})
	a.Pos = d2target.Point{X: 100, Y: -60}
	b.Pos = d2target.Point{X: 100, Y: 60}
	a.MotionOffset = geo.NewPoint(.375, -.25)
	b.MotionOffset = geo.NewPoint(.375, .25)
	// The arc sends the two cells around different sides. The connection
	// follows their vertical separation instead of collapsing at the center.
	edges := m.sample(after.Connections, []d2target.Shape{a, b}, 0.5, 1, 1, nil)
	if len(edges) != 1 || !edges[0].Route[0].Equals(geo.NewPoint(120.375, -20.25)) || !edges[0].Route[1].Equals(geo.NewPoint(120.375, 60.25)) {
		t.Fatalf("sampled route = %+v", edges)
	}
	if err := d2target.ValidateRenderTarget(&d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: edges}); err != nil {
		t.Fatal(err)
	}
	if !before.Connections[0].Route[0].Equals(geo.NewPoint(40, 20)) || !after.Connections[0].Route[1].Equals(geo.NewPoint(40, 20)) {
		t.Fatal("mutated authored endpoint route")
	}
	a.Pos = b.Pos
	if edges := m.sample(after.Connections, []d2target.Shape{a, b}, 0.5, 1, 1, nil); len(edges) != 0 {
		t.Fatal("drew a shaft between overlapping cells")
	}
}

func TestGridMotionKeepsCenteredSQLPorts(t *testing.T) {
	board, graph := compileGridMotionTest(t, `layout: grid {rows: 1}
a: {shape: sql-table; id: int; value: int}
b: {shape: sql-table; fk: int; value: int}
a.id -> b.fk`)
	edges := newGridMotionEdges(board, board, graph, graph, map[string]bool{"b": true})
	shapes := slices.Clone(board.Shapes)
	shapes[1].Pos.Y += 80
	shapes[1].MotionOffset = geo.NewPoint(-.125, .375)
	actual := edges.sample(board.Connections, shapes, .5, 1, 1, nil)
	if len(actual) != 1 {
		t.Fatalf("moving cell lost its row edge")
	}
	original, sampled := board.Connections[0].Route, actual[0].Route
	want := geo.NewPoint(original[1].X-.125, original[1].Y+80.375)
	if !sampled[0].Equals(original[0]) || !sampled[1].Equals(want) {
		t.Fatalf("row ports moved off their table rows: %v", sampled)
	}
}

func TestGridMotionPreservesOutsideCaptionPort(t *testing.T) {
	board, graph := compileGridMotionTest(t, `layout: grid {rows: 1}
a: Caption {width: 80; height: 60; label.near: outside-right-center}
b: "" {width: 80; height: 60}
a -> b`)
	captionPort := board.Connections[0].Route[0]
	a := shapeByID(t, board, "a")
	if captionPort.X <= float64(a.Pos.X+a.Width) {
		t.Fatalf("fixture missed the caption: %v", captionPort)
	}
	m := newGridMotionEdges(board, board, graph, graph, map[string]bool{"b": true})
	shapes := slices.Clone(board.Shapes)
	shapes[1].Pos.X += 50
	got := m.sample(board.Connections, shapes, .5, 1, 1, nil)
	if len(got) != 1 || !got[0].Route[0].Equals(captionPort) {
		t.Fatal("moving the destination pulled the wire through the source caption")
	}
}

func TestGridMotionSQLRowSwitchesFaces(t *testing.T) {
	for _, tc := range []struct{ engine, link string }{
		{"tala", "a.id -> b"}, {"tala", "b -> a.id"}, {"tala", "a.id -> b.id"},
	} {
		t.Run(tc.engine+"/"+tc.link, func(t *testing.T) {
			link := tc.link
			peer := "shape: circle; width: 120; height: 120"
			if link == "a.id -> b.id" {
				peer = "shape: sql-table; id: int; name: string"
			}
			source := `vars: {d2-config: {animate-interval: 1s; animate-duration: 600ms}}
layout: grid {rows: 1}
a: {shape: sql-table; id: int; name: string; value: text}
b: {` + peer + `}
` + link + `
steps: {swap: {
 a: null
 a: {shape: sql-table; id: int; name: string; value: text}
 ` + link + `
}}`
			opts := talaCompileOptions(new(int))
			if tc.engine == "tala" {
				opts.Layout = &tc.engine
				opts.LayoutResolver = func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil }
				opts.RouterResolver = func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil }
			}
			board, _, err := Compile(log.WithDefault(t.Context()), source, opts)
			if err != nil {
				t.Fatal(err)
			}
			frames := board.Steps[0].TweenFrames
			var left, right, crossing bool
			for i, f := range frames {
				a, b := shapeByID(t, f, "a"), shapeByID(t, f, "b")
				wantX := a.Pos.X
				switch {
				case a.Pos.X+a.Width < b.Pos.X:
					wantX += a.Width
					left = true
				case b.Pos.X+b.Width < a.Pos.X:
					right = true
				default:
					// A straight connection between the facing ports disappears as
					// the shapes pass through one another.
					if a.Pos.X < b.Pos.X+b.Width/2 && b.Pos.X < a.Pos.X+a.Width/2 {
						crossing = true
						if len(f.Connections) != 0 {
							t.Fatalf("frame %d drew a shaft inside the overlapping shapes", i)
						}
					}
					continue
				}
				if len(f.Connections) != 1 || len(f.Connections[0].Route) < 2 {
					t.Fatalf("frame %d lost the connection between separated shapes", i)
				}
				e := f.Connections[0]
				port, other := e.Route[0], e.Route[len(e.Route)-1]
				if e.Src != "a" {
					port, other = other, port
				}
				wantY := float64(a.Pos.Y) + 1.5*float64(a.Height)/4
				if math.Abs(port.X-float64(wantX)) > 1 || math.Abs(port.Y-wantY) > 1 {
					t.Fatalf("frame %d row endpoint (%.1f,%.1f), want (%d,%.1f)", i, port.X, port.Y, wantX, wantY)
				}
				if b.Type == d2target.ShapeSQLTable {
					otherX := b.Pos.X
					if wantX == a.Pos.X {
						otherX += b.Width
					}
					otherY := float64(b.Pos.Y) + 1.5*float64(b.Height)/3
					if math.Abs(other.X-float64(otherX)) > 1 || math.Abs(other.Y-otherY) > 1 {
						t.Fatalf("frame %d peer row endpoint (%.1f,%.1f), want (%d,%.1f)", i, other.X, other.Y, otherX, otherY)
					}
				} else if b.Type == d2target.ShapeOval {
					center := gridEdgeCenter(&b)
					if math.Abs(math.Hypot(other.X-center.X, other.Y-center.Y)-float64(b.Width)/2) > 1.5 {
						t.Fatalf("frame %d endpoint (%.1f,%.1f) left circle outline", i, other.X, other.Y)
					}
				}
			}
			if !left || !right || !crossing {
				t.Fatal("transition did not exercise separation on both sides and overlap")
			}
		})
	}
}

func TestGridMotionSQLAcrossSeparatedRows(t *testing.T) {
	for _, engine := range []string{"tala"} {
		t.Run(engine, func(t *testing.T) {
			const source = `vars: {d2-config: {animate-interval: 1s; animate-duration: 600ms}}
layout: grid {rows: 2; columns: 2}
a: {shape: sql-table; id: int; name: text}
x
y
b: {shape: sql-table; key: int; other: text}
b.key -> a.name
steps: {swap: {
  a: null; x: null; y: null; b: null
  x
  a: {shape: sql-table; id: int; name: text}
  b: {shape: sql-table; key: int; other: text}
  y
  b.key -> a.name
}}`
			opts := talaCompileOptions(new(int))
			if engine == "tala" {
				opts.Layout = &engine
				opts.LayoutResolver = func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil }
				opts.RouterResolver = func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil }
			}
			board, _, err := Compile(log.WithDefault(t.Context()), source, opts)
			if err != nil {
				t.Fatal(err)
			}
			crossed := false
			for i, f := range board.Steps[0].TweenFrames {
				a, b := shapeByID(t, f, "a"), shapeByID(t, f, "b")
				if a.Pos.Y+a.Height >= b.Pos.Y || len(f.Connections) != 1 {
					t.Fatalf("frame %d: wire count %d between %v and %v", i, len(f.Connections), a.Pos, b.Pos)
				}
				r := f.Connections[0].Route
				for _, check := range []struct {
					s    d2target.Shape
					port *geo.Point
					row  float64
				}{{b, r[0], 1.5 / 3}, {a, r[len(r)-1], 2.5 / 3}} {
					s, p := check.s, check.port
					onFace := min(math.Abs(p.X-float64(s.Pos.X)), math.Abs(p.X-float64(s.Pos.X+s.Width))) <= 1
					if !onFace || math.Abs(p.Y-float64(s.Pos.Y)-check.row*float64(s.Height)) > 1 {
						t.Fatalf("frame %d: port %v left its row on %s", i, p, s.ID)
					}
				}
				if a.Pos.X+a.Width <= b.Pos.X || b.Pos.X+b.Width <= a.Pos.X {
					continue
				}
				crossed = true
				for _, s := range []d2target.Shape{a, b} {
					box := geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
					for j := 1; j < len(r); j++ {
						if box.Intersects(*geo.NewSegment(r[j-1], r[j]), -.75) {
							t.Fatalf("frame %d: segment %v..%v enters %s", i, r[j-1], r[j], s.ID)
						}
					}
				}
			}
			if !crossed {
				t.Fatal("fixture never swapped columns")
			}
		})
	}
}

func TestGridMotionEdgeLifecycle(t *testing.T) {
	a, b, c := gridEdgeTestShape("a", 0, 0), gridEdgeTestShape("b", 100, 0), gridEdgeTestShape("c", 0, 100)
	old := gridEdgeTestConnection("old", "a", "b", geo.NewPoint(40, 20), geo.NewPoint(100, 20))
	newEdge := gridEdgeTestConnection("new", "a", "c", geo.NewPoint(20, 40), geo.NewPoint(20, 100))
	old.Opacity, newEdge.Opacity = 0.6, 0.4
	before := &d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: []d2target.Connection{old}}
	after := &d2target.Diagram{Shapes: []d2target.Shape{a, c}, Connections: []d2target.Connection{newEdge}}
	m := newGridMotionEdges(before, after, nil, nil, map[string]bool{"b": true, "c": true})
	edges := m.sample(after.Connections, []d2target.Shape{a, b, c}, 0.5, 0.25, 0.8, nil)
	if len(edges) != 2 || edges[0].ID != "new" || edges[0].Opacity != 0.1 || edges[1].ID != "old" || math.Abs(edges[1].Opacity-0.48) > 1e-9 {
		t.Fatalf("expected incoming and outgoing edges to follow their nodes' opacity: %+v", edges)
	}
	if got := m.sample(after.Connections, before.Shapes, 0, 0, 1, nil); len(got) != 1 || got[0].ID != "old" {
		t.Fatalf("unexpected edges at start: %+v", got)
	}
	if got := m.sample(after.Connections, after.Shapes, 1, 1, 0, nil); len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("unexpected edges at end: %+v", got)
	}
}

// A connection that joins a wire rides along with it, whether the wire, the
// connection's other end or both move, and it comes and goes with the wire.
func TestGridMotionBranches(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		still        bool // The wire stays, and so does the place where it is joined.
	}{
		{"wire moves", "layout: grid {columns: 3; flow: column}; c; a; b; a -> b; (a -> b)[0] -> c; steps.x.layout: grid {columns: 1; flow: column}", false},
		{"cell moves", "layout: grid {columns: 3; flow: column}; a; b; c; a -> b; c -> (a -> b)[0]; steps.x.layout: grid {columns: 2; flow: column}", false},
		{"between wires", "layout: grid {columns: 2; flow: column}; a; b; c; d; (a -> b)[0] -> (c -> d)[0]; a -> b; c -> d; steps.x.layout: grid {columns: 1; flow: column}", false},
		{"outside the grid", "o; g: {layout: grid {columns: 3; flow: column}; a; b; c; d; c -> d}; (g.c -> g.d)[0] -> o; steps.x.g.layout: grid {columns: 1; flow: column}", false},
		{"arrives", "layout: grid {columns: 3}; a; b; c; d; a -> b; steps.x: {layout.columns: 2; (a -> b)[0] -> d}", true},
		{"arrives with a cell", "layout: grid {columns: 2; flow: column}; a; c; steps.x: {b; b -> a; (b -> a)[0] -> c}", false},
		{"arrives in an opening cell", `layout: grid {columns: 1; flow: column}; a: {width: 300; height: 50}; b: {width: 300; height: 50}
			steps.x: {a: {height: 150; layout: grid {rows: 1}; c; d; e; c -> d; (c -> d)[0] -> e}; (a.c -> a.d)[0] -> b}`, false},
		{"leaves", "layout: grid {columns: 3}; a; b; c; d; a -> b; d -> (a -> b)[0]; steps.x: {layout.columns: 2; (d -> (a -> b)[0])[0]: null}", true},
		{"leaves for another wire", "layout: grid {columns: 3; flow: column}; a; b; c; d; scenarios: {x: {a -> b; d -> (a -> b)[0]; (a -> b)[0] -> c}; y: {layout: grid {columns: 1; flow: column}; a -> b}}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			board, _ := compileGridMotionTest(t, "vars.d2-config: {animate-interval: 1s; animate-duration: 600ms}\n"+tc.source)
			boards := append(append([]*d2target.Diagram{board}, board.Steps...), board.Scenarios...)
			prev, next := boards[len(boards)-2], boards[len(boards)-1]
			if !next.GridMotion || len(next.TweenFrames) < 3 {
				t.Fatal("missing grid motion")
			}
			for _, e := range prev.Connections {
				if !slices.ContainsFunc(next.TweenFrames[0].Connections, func(c d2target.Connection) bool {
					// TALA can place the same wire half a pixel apart on two boards.
					return slices.EqualFunc(c.Route, e.Route, func(a, b *geo.Point) bool { return math.Hypot(a.X-b.X, a.Y-b.Y) <= 1 })
				}) {
					t.Errorf("%s does not start where it was", e.ID)
				}
			}
			for i, frame := range next.TweenFrames {
				branches := 0
				for _, e := range frame.Connections {
					last := len(e.Route) - 1
					for end, joins := range []bool{e.SrcIsConnection, e.DstIsConnection} {
						if !joins {
							continue
						}
						branches++
						id, p := []string{e.Src, e.Dst}[end], e.Route[end*last]
						if e.CenteredJunction(end == 1) {
							verifyBranchContact(t, frame, id, p, 0, .6)
						} else {
							verifyBranchContact(t, frame, id, p, 1, 10)
						}
						j := slices.IndexFunc(frame.Connections, func(c d2target.Connection) bool { return c.ID == id })
						wire := &frame.Connections[j]
						if wire.Opacity < 1 && math.Abs(e.Opacity-wire.Opacity) > 1e-9 {
							t.Errorf("sample %d: %s has opacity %.2f, its wire %.2f", i, e.ID, e.Opacity, wire.Opacity)
						}
						if strings.HasPrefix(e.ID, "a.") && (e.MotionClip == nil) != (wire.MotionClip == nil) {
							t.Errorf("sample %d: %s leaves the viewport of its wire", i, e.ID)
						}
						if tc.still && !slices.ContainsFunc(append(prev.Connections, next.Connections...), func(c d2target.Connection) bool {
							q := c.Route[end*(len(c.Route)-1)]
							return c.ID == e.ID && math.Hypot(q.X-p.X, q.Y-p.Y) <= 1
						}) {
							t.Errorf("sample %d: %s slides along its wire", i, e.ID)
						}
					}
				}
				if len(frame.Connections) == len(next.Connections) && len(prev.Connections) == len(next.Connections) &&
					!slices.EqualFunc(frame.Connections, next.Connections, func(a, b d2target.Connection) bool { return a.ID == b.ID }) {
					t.Errorf("sample %d: changed the paint order", i)
				}
				if branches == 0 && i > 0 && len(frame.Connections) != 0 {
					t.Errorf("sample %d: lost the branch", i)
				}
			}
		})
	}
}

func TestGridMotionRouteTopology(t *testing.T) {
	a, b := gridEdgeTestShape("a", 0, 0), gridEdgeTestShape("b", 200, 0)
	e := gridEdgeTestConnection("link", "a", "b", geo.NewPoint(40, 10), geo.NewPoint(72, -30), geo.NewPoint(180, -20), geo.NewPoint(200, 10))
	e.IsCurve = true
	before := &d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: []d2target.Connection{e}}
	b.Pos.Y = 90
	e.IsCurve = false
	e.Route = []*geo.Point{geo.NewPoint(40, 10), geo.NewPoint(100, 10), geo.NewPoint(100, 100), geo.NewPoint(200, 100)}
	e.Stroke = "#00ff00"
	after := &d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: []d2target.Connection{e}}
	m := newGridMotionEdges(before, after, nil, nil, map[string]bool{"b": true})
	// A non-centered port on a moving shape keeps its offset.
	b.Pos.Y = 58
	edges := m.sample(after.Connections, []d2target.Shape{a, b}, 0.5, 1, 1, nil)
	if len(edges) != 1 || edges[0].IsCurve || edges[0].Stroke != "#00ff00" || !edges[0].Route[len(edges[0].Route)-1].Equals(geo.NewPoint(200, 68)) {
		t.Fatalf("intermediate routed link = %+v", edges)
	}
	if err := d2target.ValidateRenderTarget(&d2target.Diagram{Shapes: []d2target.Shape{a, b}, Connections: edges}); err != nil {
		t.Fatal(err)
	}
}

func TestGridSequenceLifelinesFollowActors(t *testing.T) {
	board, _ := compileGridMotionTest(t, `
vars: {d2-config: {animate-interval: 1s; animate-duration: 900ms}}
layout: grid {columns: 2; flow: column}
read: {layout: sequence; client -> server: request; server -> client: reply}
write: {layout: sequence; client -> server: append; server -> client: ack}
steps: {
 swap: {read: null; read: {layout: sequence; client -> server: request; server -> client: reply}}
 remove: {read: null}
 restore: {read: {layout: sequence; client -> server: request; server -> client: reply}}
}
`)
	// Both panels use the same actor names and synthetic destination IDs.
	// Each lifeline still follows its own fully qualified actor, including
	// during the pop when its shape and the route change scale.
	shapes := gridEdgeShapeMap(board.Shapes)
	lines := 0
	for _, line := range board.Connections {
		if shapes[line.Dst] != nil {
			continue
		}
		lines++
		actor := shapes[line.Src]
		for _, step := range board.Steps {
			if len(step.TweenFrames) == 0 {
				t.Fatalf("step %s has no samples", step.Name)
			}
			for i, frame := range step.TweenFrames {
				actorIndex := slices.IndexFunc(frame.Shapes, func(s d2target.Shape) bool { return s.ID == line.Src })
				edgeIndex := slices.IndexFunc(frame.Connections, func(e d2target.Connection) bool { return e.ID == line.ID })
				if actorIndex < 0 && edgeIndex < 0 {
					continue
				}
				if actorIndex < 0 || edgeIndex < 0 {
					t.Fatalf("%s frame %d: %s and its actor should appear together", step.Name, i, line.ID)
				}
				s, moved := frame.Shapes[actorIndex], frame.Connections[edgeIndex]
				// The lifeline fades with its actor, retaining its own base opacity.
				if len(moved.Route) != len(line.Route) || moved.Dst != line.Dst || moved.Opacity != line.Opacity*s.Opacity {
					t.Fatalf("%s frame %d changed lifeline topology or visibility %s", step.Name, i, line.ID)
				}
				for j, p := range line.Route {
					wantX := float64(s.Pos.X) + (p.X-float64(actor.Pos.X))*float64(s.Width)/float64(actor.Width)
					wantY := float64(s.Pos.Y) + (p.Y-float64(actor.Pos.Y))*float64(s.Height)/float64(actor.Height)
					got := moved.Route[j]
					if math.Abs(got.X-wantX) > 1 || math.Abs(got.Y-wantY) > 1 {
						t.Fatalf("%s frame %d detached lifeline %s from %s", step.Name, i, line.ID, s.ID)
					}
				}
			}
		}
	}
	if lines != 4 {
		t.Fatalf("expected four lifelines, got %d", lines)
	}
}
