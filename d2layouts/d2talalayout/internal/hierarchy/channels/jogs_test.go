package channels

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestCorridor(t *testing.T) {
	c := corridor{a: geo.Point{X: 10}, b: geo.Point{X: 90, Y: 200}, turn: 100, lo: 10, hi: 90}
	// The upper shaft is left of a box. The lower shaft is right of another.
	c.avoid(rect{55, 25, 80, 65}, 5, false)
	c.avoid(rect{15, 135, 25, 175}, 5, false)
	if c.lo != 30 || c.hi != 50 {
		t.Fatalf("free interval [%v, %v], want [30, 50]", c.lo, c.hi)
	}
	// Maintain an existing crossing without sliding it over the bend.
	c.avoid(rect{-20, 40, 46, 40}, 6, true)
	if c.lo != 30 || c.hi != 40 {
		t.Fatalf("crossing interval [%v, %v], want [30, 40]", c.lo, c.hi)
	}
	// The final lane looks clear, but getting there sweeps a parallel shaft.
	a, b := geo.Point{X: 65, Y: 110}, geo.Point{X: 65, Y: 220}
	r := segmentBox(a, b)
	c.avoidLines([]polyline{{first: a, last: b, path: []rect{r}, bounds: r}}, -1, false)
	if c.lo <= c.hi {
		t.Errorf("moved across a parallel shaft to [%v, %v]", c.lo, c.hi)
	}
}

func TestCorridorTerminals(t *testing.T) {
	// The leftmost branch must shift right from 16 to 28. A
	// neighboring branch starts 12 pixels to the right of that.
	c := corridor{a: geo.Point{X: 16}, b: geo.Point{X: 28, Y: 120}, turn: 24, lo: 26, hi: 28}
	q := geo.Point{X: 40}
	r := segmentBox(q, geo.Point{X: 40, Y: 80})
	line := polyline{first: q, last: geo.Point{X: 40, Y: 80}, bounds: r, path: []rect{r}}
	for _, bare := range []bool{false, true} {
		for _, tight := range []bool{false, true} {
			band := c
			line.bareFirst = bare
			band.avoidLines([]polyline{line}, -1, tight)
			if ok := band.lo <= band.hi; ok != (bare && tight) {
				t.Errorf("bare %t, retry %t: lane [%g,%g]", bare, tight, band.lo, band.hi)
			}
		}
	}

	n := layoutgraph.NewNode(1, 80, 44)
	n.LoopOffsets = map[geo.Orientation]float64{geo.Left: 40}
	c.lo = 16
	c.limit(nil, &cell{node: n, x: 40, w: 80}, nil, -1, c.a, laneInset)
	if c.lo != 16 || c.hi != 16 {
		t.Errorf("moved loop port to [%g,%g]", c.lo, c.hi)
	}
}

func TestTrimJogsCaption(t *testing.T) {
	g := testGraph(4, [][2]int{{0, 1}, {2, 3}})
	var guard limits.WorkGuard
	if err := guard.Init(t.Context(), "test", limits.MaxEngineWorkUnits); err != nil {
		t.Fatal(err)
	}
	p := plan{buffers: &buffers{}, guard: &guard}
	// A small obstacle beside the upper shaft leaves room for a straight
	// route but would cover a fixed caption at its new midpoint.
	scene := captionScene{boxes: []rect{{21, 95, 25, 105}}}
	var routes routeScene
	for i, e := range g.Edges {
		x := 40 + float64(i)*300
		e.Points = []*geo.Point{{X: x}, {X: x, Y: 160}, {X: x + 60, Y: 160}, {X: x + 60, Y: 200}}
		w := wire{edge: e, inkIndex: len(scene.ink),
			start: &cell{node: e.From, w: 100, x: x + 30},
			end:   &cell{node: e.To, w: 100, x: x + 30}}
		p.wires = append(p.wires, w)
		scene.addEdge(e)
		routes.points += len(e.Points)
		routes.lines = append(routes.lines, p.line(&w, nil))
	}
	e := g.Edges[0]
	e.Label = &layoutgraph.Label{Text: "fixed", Width: 50, Height: 16, Position: label.UnlockedMiddle}
	e.Label.FixPosition()
	e.LabelPercentage = .5
	if err := p.captions([]*wire{&p.wires[0]}, &scene); err != nil {
		t.Fatal(err)
	}
	route, boxes := slices.Clone(e.Points), slices.Clone(scene.boxes)
	if p.wires[0].crowded || len(boxes) != 2 {
		t.Fatalf("expected a clear original caption, got %v", boxes)
	}
	if err := p.trimJogs(&routes, &scene, 1); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.Points, route) || !slices.Equal(scene.boxes, boxes) || p.wires[0].crowded || e.LabelPercentage != .5 {
		t.Error("failed caption placement did not restore the route and label")
	}
	// Keep the successful simplification and its updated obstacles.
	if len(g.Edges[1].Points) != 2 || len(routes.lines[1].path) != 1 || scene.ink[3].rect != (rect{340, 0, 340, 200}) || scene.ink[4].edge != nil || scene.ink[5].edge != nil {
		t.Error("stale shafts after straightening the second connection")
	}
}

func TestMeetAcrossLanes(t *testing.T) {
	g := testGraph(2, [][2]int{{0, 1}})
	f := &cell{rows: make([]row, 2)}
	a := &cell{node: g.Nodes[0], parent: f, w: 100, x: 50}
	b := &cell{node: g.Nodes[1], parent: f, w: 100, x: 142, rank: 1, order: 1}
	f.rows[0].cells = []*cell{a, {w: throughLaneWidth, x: 126}}
	f.rows[1].cells = []*cell{{w: throughLaneWidth, x: 66}, b}
	l := &link{a: a, from: a, b: b, to: b, dx: 42, ex: -42}
	a.after = []*link{{dx: -25}, l}
	b.before = []*link{l, {ex: 25}}
	var p plan
	b.node.RigidSize = true
	if p.meetAcrossLanes(l) || a.w != 100 || b.w != 100 {
		t.Fatal("changed a rigid pair")
	}
	b.node.RigidSize = false
	if !p.meetAcrossLanes(l) || l.x1() != l.x2() {
		t.Fatal("did not join the facing ports")
	}
	if a.x-a.w/2 != 0 || b.x+b.w/2 != 192 || a.x+a.after[0].dx != 25 || b.x+b.before[1].ex != 167 {
		t.Fatal("moving one port changed another port or the frame extent")
	}
}

// Sliding the end of a straightened shaft along a sloped face changes
// both coordinates. The diamond's bounding box is not its outline.
func TestTrimJogsDiamond(t *testing.T) {
	g := testGraph(2, [][2]int{{0, 1}})
	g.RootHierarchyKeyword = true
	e := g.Edges[0]
	e.From.TopLeft = geo.NewPoint(0, 0)
	e.From.Height = 100
	e.From.SetShape(shape.DIAMOND_TYPE)
	e.To.TopLeft = geo.NewPoint(65, 200)
	e.To.Width = 40
	e.Points = []*geo.Point{{X: 50, Y: 100}, {X: 50, Y: 130}, {X: 85, Y: 130}, {X: 85, Y: 200}}
	var guard limits.WorkGuard
	if err := guard.Init(t.Context(), "test", limits.MaxEngineWorkUnits); err != nil {
		t.Fatal(err)
	}
	p := plan{buffers: &buffers{}, guard: &guard}
	p.wires = []wire{{
		edge:  e,
		start: &cell{node: e.From, w: 100, h: 100, x: 50},
		end:   &cell{node: e.To, w: 40, h: 60, x: 85, y: 200},
	}}
	routes := routeScene{lines: []polyline{p.line(&p.wires[0], nil)}, points: len(e.Points)}
	if err := p.trimJogs(&routes, &captionScene{}, 0); err != nil {
		t.Fatal(err)
	}
	// Rounded corners offset the painted side by up to one pixel.
	if len(e.Points) != 2 || e.Points[0].X != 85 || math.Abs(e.Points[0].Y-65) > 1 || *e.Points[1] != (geo.Point{X: 85, Y: 200}) {
		t.Errorf("expected a straight connection starting on the diamond, got %s", geo.Points(e.Points).ToString())
	}
}
