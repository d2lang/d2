package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A shared face is too narrow to fan these four splines through the same
// gap. The return wire has to stay clear of all three outgoing captions.
func TestNonOrthogonalParallelLabelLanes(t *testing.T) {
	for _, dir := range []string{"down", "right"} {
		t.Run(dir, func(t *testing.T) {
			_, edges := scopeDrawing(t, "shape: hierarchy {orthogonal: false}\ndirection: "+dir+`
Client -> Server: sessions issued
Client -> Server: refresh token
Client -> Server: request
Server -> Client: response
`)
			if len(edges) != 4 {
				t.Fatalf("got %d connections, want four", len(edges))
			}
			requireCurvedIn(t, edges, "")
			if n := crossingsOf(edges); n != 0 {
				t.Fatalf("parallel connections cross %d times", n)
			}
			for i, e := range edges {
				if e.Label == "" || e.GetLabelTopLeft() == nil {
					t.Fatalf("%s lost its caption", e.ID)
				}
				box := geo.NewBox(e.GetLabelTopLeft(), float64(e.LabelWidth), float64(e.LabelHeight))
				for j, other := range edges {
					if j == i {
						continue
					}
					for _, p := range sampleCubics(other.Route, 64) {
						if box.Contains(&p) {
							t.Fatalf("%s passes through %q", other.ID, e.Label)
						}
					}
				}
			}
		})
	}
}

func TestCurvePlacementGuard(t *testing.T) {
	before := curveMeasure{area: 100, wire: 100, crossings: 3, labels: 1}
	clean := curveMeasure{area: 120, wire: 105}
	if !clean.improves(before) {
		t.Fatal("rejected a clear drawing")
	}
	for _, test := range []struct {
		name   string
		change func(*curveMeasure)
	}{
		{"label still cut", func(m *curveMeasure) { m.labels = 1 }},
		{"extra crossings", func(m *curveMeasure) { m.crossings = 4 }},
		{"obstructed route", func(m *curveMeasure) { m.boxes = 1 }},
		{"coincident arrows", func(m *curveMeasure) { m.tips = 1 }},
		{"overlapping text", func(m *curveMeasure) { m.TextOcclusions = 1 }},
		{"extra area", func(m *curveMeasure) { m.area = 200 }},
		{"longer routes", func(m *curveMeasure) { m.wire = 175 }},
	} {
		after := clean
		test.change(&after)
		if after.improves(before) {
			t.Errorf("accepted %s", test.name)
		}
	}
	if clean.improves(clean) {
		t.Fatal("replaced an equally clear drawing")
	}
}

// Both cubics cross at exactly half their length. Counting only strict
// intersections between consecutive samples misses the shared vertex.
func TestCurvePlacementMidpointCrossing(t *testing.T) {
	g := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{
		{IsCurve: true, Points: []*geo.Point{{X: 0, Y: 50}, {X: 33, Y: 50}, {X: 67, Y: 50}, {X: 100, Y: 50}}},
		{IsCurve: true, Points: []*geo.Point{{X: 50, Y: 0}, {X: 50, Y: 33}, {X: 50, Y: 67}, {X: 50, Y: 100}}},
	}}
	if n, _, _, _ := hierarchy.CurveClearance(g); n != 1 {
		t.Fatalf("got %d crossings, want one", n)
	}
}

func TestCurvePlacementFrameBoundary(t *testing.T) {
	g := compileAuditGraph(t, "box: {a -> b}")
	e := g.Edges[0]
	frame := e.From.Container
	frame.TopLeft = geo.NewPoint(0, 0)
	frame.Width, frame.Height = 100, 100
	e.IsCurve = true
	e.Points = []*geo.Point{{X: 10, Y: 50}, {X: 30, Y: 90}, {X: 70, Y: 90}, {X: 90, Y: 50}}
	if !curvesStayInFrames(g) {
		t.Fatal("rejected a curve inside its frame")
	}
	e.Points[1].Y, e.Points[2].Y = 150, 150
	if curvesStayInFrames(g) {
		t.Fatal("accepted a curve leaving its frame")
	}
}

func TestCurvePlacementNestedRanks(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
a -> g.b -> d.h.c
d -> g.e -> f -> g -> d.h
***: {
  &leaf: false
  &shape: rectangle
  shape: hierarchy {orthogonal: false}
}
`
	// Layout keeps the regular hierarchical layout's drawing of this
	// diagram; the dense layered layout's, which the comparison places,
	// is checked too.
	_, edges := scopeDrawing(t, src)
	for _, drawn := range []struct {
		name  string
		edges []d2target.Connection
	}{{"Layout", edges}, {"dense layout", drawnWith(t, src, layoutDense).Connections}} {
		name, edges := drawn.name, drawn.edges
		if len(edges) != 6 || crossingsOf(edges) != 0 {
			t.Fatalf("%s: got %d connections, %d crossings", name, len(edges), crossingsOf(edges))
		}
		for _, e := range edges {
			if !e.IsCurve {
				t.Fatalf("%s: %s lost its curve", name, e.ID)
			}
		}
	}
}

// Each caption belongs at the join of its cubics even when the entering
// and leaving ports are at different distances from its lane.
func TestCurvePlacementUnequalPorts(t *testing.T) {
	g := compileAuditGraph(t, "a -> b: first\na -> b: second")
	g.Directions[nil] = geo.Bottom
	for i, n := range g.Nodes {
		n.TopLeft = geo.NewPoint(0, float64(i)*200)
	}
	for i, e := range g.Edges {
		e.Points = []*geo.Point{geo.NewPoint(10+float64(i)*20, 80), geo.NewPoint(115+float64(i)*40, 200)}
	}
	if !fanCurvePair(g) {
		t.Fatal("failed to place two captions")
	}
	for _, e := range g.Edges {
		r := geo.Route(e.Points)
		p, _ := r.GetPointAtDistance(e.LabelPercentage * r.Length())
		if !near(*p, *e.Points[3], 0.001) {
			t.Fatalf("caption centered on %v, want %v", p, e.Points[3])
		}
	}
}

func TestCurvePlacementSharedPort(t *testing.T) {
	g := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{
		{IsCurve: true, Points: []*geo.Point{{}, {Y: 100}, {X: 100, Y: 100}, {X: 100}}},
		{IsCurve: true, Points: []*geo.Point{{}, {X: 5, Y: 5}, {X: 10, Y: 10}, {X: 15, Y: 15}}},
	}}
	if n, _, _, _ := hierarchy.CurveClearance(g); n != 0 {
		t.Fatalf("counted %d crossings at a shared port", n)
	}
	g.Edges[1].Points = []*geo.Point{{X: 50}, {X: 50, Y: 50}, {X: 50, Y: 100}, {X: 50, Y: 150}}
	if n, _, _, _ := hierarchy.CurveClearance(g); n != 1 {
		t.Fatalf("got %d crossings at a curved midpoint, want one", n)
	}
}
