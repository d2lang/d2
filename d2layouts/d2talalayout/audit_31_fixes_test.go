package d2talalayout

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/packing"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileAuditDiagram(t *testing.T, src string) (*d2target.Diagram, string) {
	t.Helper()
	ctx := t.Context()
	layout := func(ctx context.Context, g *d2graph.Graph) error {
		return Layout(ctx, g, nil)
	}
	diagram, _, err := d2lib.Compile(ctx, src, &d2lib.CompileOptions{
		Layout:         new("tala"),
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
	})
	if err != nil {
		t.Fatalf("d2lib.Compile failed: %v", err)
	}
	pad := int64(24)
	svgBytes, err := d2svg.Render(diagram, &d2svg.RenderOpts{Pad: &pad})
	if err != nil {
		t.Fatalf("d2svg.Render failed: %v", err)
	}
	return diagram, string(svgBytes)
}

func compileAuditD2Graph(t *testing.T, src string) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
	if err != nil {
		t.Fatalf("d2compiler.Compile: %v", err)
	}
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatalf("NewRuler: %v", err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatalf("SetDimensions: %v", err)
	}
	return g
}

func addAuditEdge(g *layoutgraph.Graph, id layoutgraph.EntityID, from, to *layoutgraph.Node, srcArrow, dstArrow bool) *layoutgraph.Edge {
	e := g.Connect(from, to)
	e.ID = id
	if srcArrow {
		e.SourceArrowhead = "triangle"
	}
	if dstArrow {
		e.TargetArrowhead = "triangle"
	}
	return e
}

func auditNodeLabel(n *layoutgraph.Node) string {
	if n.D2ID != nil && *n.D2ID != "" {
		return *n.D2ID
	}
	if n.Label != nil {
		return n.Label.Text
	}
	return ""
}

func auditShapeLabelTL(s d2target.Shape) *geo.Point {
	pos := label.FromString(s.LabelPosition)
	return s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry()))
}

func auditFindShape(t *testing.T, d *d2target.Diagram, id string) d2target.Shape {
	t.Helper()
	for _, s := range d.Shapes {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("shape %q not found", id)
	return d2target.Shape{}
}

func TestTALA01_FiveSelfLoopsMixedArrowheadsNoPanic(t *testing.T) {
	src := `
a -> a: { target-arrowhead.shape: triangle }
a -> a: { target-arrowhead.shape: diamond }
a -> a: { target-arrowhead.shape: circle }
a -> a: { target-arrowhead.shape: box }
a -- a
`
	d, _ := compileAuditDiagram(t, src)
	if len(d.Connections) != 5 {
		t.Fatalf("expected 5 routed self-loops, got %d", len(d.Connections))
	}
	for _, c := range d.Connections {
		if len(c.Route) < 2 {
			t.Fatalf("self-loop %s has invalid route %v", c.ID, c.Route)
		}
	}
}

func TestTALA02_C4PersonRightCenterPortSymmetric(t *testing.T) {
	src := `
direction: right
a: { shape: c4-person }
b: { shape: c4-person }
c: { shape: c4-person }
a -> b
a -> c
`
	d, _ := compileAuditDiagram(t, src)
	sa := auditFindShape(t, d, "a")
	for _, conn := range d.Connections {
		yFrac := (conn.Route[0].Y - float64(sa.Pos.Y)) / float64(sa.Height)
		if math.Abs(yFrac-0.65) > 0.05 {
			t.Fatalf("c4-person right exit yFrac = %.3f, want ~0.65 (port 8, not shoulder port 7 at 0.45)", yFrac)
		}
	}
}

func TestTALA03_ClusterRespectsExplicitDesiredDimensions(t *testing.T) {
	src := `
h1 -- h2
h1 -- small
h2 -- small
h1 -- wide
h2 -- wide
small: { width: 100; height: 60 }
wide: { width: 260; height: 140 }
`
	d, _ := compileAuditDiagram(t, src)
	sm := auditFindShape(t, d, "small")
	if sm.Width != 100 || sm.Height != 60 {
		t.Fatalf("small size = %dx%d, want authored 100x60", sm.Width, sm.Height)
	}
	wd := auditFindShape(t, d, "wide")
	if wd.Width != 260 || wd.Height != 140 {
		t.Fatalf("wide size = %dx%d, want authored 260x140", wd.Width, wd.Height)
	}
}

func TestTALA04_NearOnTreeJunctionStaysNearTarget(t *testing.T) {
	src := `
direction: down
n1 -> n2 -> n3 -> n4 -> c
c -> d
c -> e
note: { near: c }
`
	d, _ := compileAuditDiagram(t, src)
	note := auditFindShape(t, d, "note")
	c := auditFindShape(t, d, "c")
	n1 := auditFindShape(t, d, "n1")
	distC := math.Hypot(float64(note.Pos.X+note.Width/2-(c.Pos.X+c.Width/2)), float64(note.Pos.Y+note.Height/2-(c.Pos.Y+c.Height/2)))
	distN1 := math.Hypot(float64(note.Pos.X+note.Width/2-(n1.Pos.X+n1.Width/2)), float64(note.Pos.Y+note.Height/2-(n1.Pos.Y+n1.Height/2)))
	if distC >= distN1 || distC > 300 {
		t.Fatalf("note is stranded far from target c: distC=%.1f, distN1=%.1f", distC, distN1)
	}
}

func TestTALA05_TranslateGraphLoadExistingPreservesIsCurve(t *testing.T) {
	src := `
h: {
  shape: hierarchy { orthogonal: false }
  a -> b
  b -> c
  a -> c: "skip"
}
`
	dg := compileAuditD2Graph(t, src)
	if err := Layout(t.Context(), dg, nil); err != nil {
		t.Fatal(err)
	}
	d2Curves := 0
	for _, e := range dg.Edges {
		if e.IsCurve {
			d2Curves++
		}
	}
	if d2Curves == 0 {
		t.Fatal("expected curved edges in non-orthogonal hierarchy")
	}
	tg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), dg, tg, true); err != nil {
		t.Fatal(err)
	}
	talaCurves := 0
	for _, e := range tg.Edges {
		if e.IsCurve {
			talaCurves++
		}
	}
	if talaCurves != d2Curves {
		t.Fatalf("translateGraph dropped IsCurve: got %d, want %d", talaCurves, d2Curves)
	}
	cloned, err := engine.CloneForPlacement(t.Context(), tg)
	if err != nil {
		t.Fatal(err)
	}
	clonedCurves := 0
	for _, e := range cloned.Edges {
		if e.IsCurve {
			clonedCurves++
		}
	}
	if clonedCurves != d2Curves {
		t.Fatalf("CloneForPlacement dropped IsCurve: got %d, want %d", clonedCurves, d2Curves)
	}
}

func TestTALA06_DirectedScopeSelfLoopClearsNonRectSibling(t *testing.T) {
	src := `
direction: right
hub -> a
hub -> b
hub -> c
a -> a: "retry"
b.shape: circle
a -> sink
b -> sink
c -> sink
`
	d, _ := compileAuditDiagram(t, src)
	sb := auditFindShape(t, d, "b")
	bBox := geo.Box{TopLeft: geo.NewPoint(float64(sb.Pos.X), float64(sb.Pos.Y)), Width: float64(sb.Width), Height: float64(sb.Height)}
	for _, conn := range d.Connections {
		if conn.Src == "a" && conn.Dst == "a" {
			for i := 1; i < len(conn.Route); i++ {
				a, b := conn.Route[i-1], conn.Route[i]
				// Check open interior hit against circle b's bounding box.
				minX, maxX := math.Min(a.X, b.X), math.Max(a.X, b.X)
				minY, maxY := math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
				if maxX > bBox.TopLeft.X+1 && minX < bBox.TopLeft.X+bBox.Width-1 &&
					maxY > bBox.TopLeft.Y+1 && minY < bBox.TopLeft.Y+bBox.Height-1 {
					t.Fatalf("self-loop %v -> %v collides with circle b box %+v", a, b, bBox)
				}
			}
		}
	}
}

func TestTALA07_PlaceNestedClearsOutsideLabelsAcrossRanks(t *testing.T) {
	src := `
direction: right
shape: hierarchy

team: "Team" {
  actor: "Very Long Outside Right Label Text" {
    label.near: outside-right-center
  }
  svc: "Service"
  actor -> svc
}
downstream: "Downstream" { db }
team.svc -> downstream.db
`
	d, _ := compileAuditDiagram(t, src)
	actor := auditFindShape(t, d, "team.actor")
	svc := auditFindShape(t, d, "team.svc")
	atl := auditShapeLabelTL(actor)
	if atl.X < float64(svc.Pos.X+svc.Width) && atl.X+float64(actor.LabelWidth) > float64(svc.Pos.X) &&
		atl.Y < float64(svc.Pos.Y+svc.Height) && atl.Y+float64(actor.LabelHeight) > float64(svc.Pos.Y) {
		t.Fatalf("actor outside-right label [(%.1f,%.1f)..(%.1f,%.1f)] collides with svc [(%d,%d)..(%d,%d)]",
			atl.X, atl.Y, atl.X+float64(actor.LabelWidth), atl.Y+float64(actor.LabelHeight),
			svc.Pos.X, svc.Pos.Y, svc.Pos.X+svc.Width, svc.Pos.Y+svc.Height)
	}
	// Also verify directly that PlaceNested clears actor's outside-right label
	// across horizontal ranks even when the full layout chooses a 0-occlusion
	// vertical arrangement inside team.
	g := compileAuditD2Graph(t, src)
	input, err := newSeedInput(t.Context(), g)
	if err != nil {
		t.Fatalf("newSeedInput: %v", err)
	}
	seeds, conc, err := layoutPlan(g, nil)
	if err != nil {
		t.Fatalf("layoutPlan: %v", err)
	}
	base, err := runLocalSeeds(t.Context(), input, seeds, conc)
	if err != nil {
		t.Fatalf("runLocalSeeds: %v", err)
	}
	nested, _, err := engine.NestedHierarchyCandidate(t.Context(), base.graph, nil, true)
	if err != nil {
		t.Fatalf("NestedHierarchyCandidate: %v", err)
	}
	var nActor, nSvc *layoutgraph.Node
	for _, n := range nested.Nodes {
		if n.Label == nil {
			continue
		}
		switch n.Label.Text {
		case "Very Long Outside Right Label Text":
			nActor = n
		case "Service":
			nSvc = n
		}
	}
	if nActor == nil || nSvc == nil {
		t.Fatalf("missing nested actor/svc nodes")
	}
	nATL := nActor.LabelTopLeft(nActor.Label.Position, nActor.Label.Width, nActor.Label.Height)
	if nATL.X+nActor.Label.Width > nSvc.TopLeft.X {
		t.Fatalf("PlaceNested actor outside-right label (right=%.1f) collides with svc (left=%.1f)",
			nATL.X+nActor.Label.Width, nSvc.TopLeft.X)
	}
}

func TestTALA08_LabelNearDoesNotAbortAlignedContainerPass(t *testing.T) {
	srcClean := `
direction: right
start: "Start"
stage: "Pipeline Stage" {
  a -> b -> c
}
end: "End"
start -> stage.a
stage.c -> end
`
	srcWithNear := `
direction: right
start: "Start" {
  label.near: outside-top-left
}
stage: "Pipeline Stage" {
  a -> b -> c
}
end: "End"
start -> stage.a
stage.c -> end
`
	dClean, _ := compileAuditDiagram(t, srcClean)
	dNear, _ := compileAuditDiagram(t, srcWithNear)
	stClean := auditFindShape(t, dClean, "stage")
	stNear := auditFindShape(t, dNear, "stage")
	if stNear.Width <= stNear.Height {
		t.Fatalf("stage flipped vertical (%dx%d) when unrelated start.label.near was added (clean was %dx%d)",
			stNear.Width, stNear.Height, stClean.Width, stClean.Height)
	}
	startNear := auditFindShape(t, dNear, "start")
	if startNear.LabelPosition != label.OutsideTopLeft.String() {
		t.Fatalf("start fixed label moved to %s, want %s", startNear.LabelPosition, label.OutsideTopLeft.String())
	}
}

func TestTALA09_CompoundNonOrthoInvisibleLabeledEdgeRenders(t *testing.T) {
	src := `
shape: hierarchy { orthogonal: false }
c: {
  shape: hierarchy { orthogonal: false }
  a -> b: "visible"
  b -> d: "floating note" {
    style.stroke: transparent
  }
}
`
	d, _ := compileAuditDiagram(t, src)
	for _, c := range d.Connections {
		if c.Label != "" && c.LabelPosition == "" {
			t.Fatalf("connection %s has empty labelPosition", c.ID)
		}
	}
}

func TestTALA10_NestedNonOrthoAncestorDescendantEdgeRenders(t *testing.T) {
	src := `
direction: right
outer: {
  shape: hierarchy { orthogonal: false }
  inner: "" {
    direction: down
    a: X
    mid: Y
    b: Z
    a -> mid -> b
  }
  peer: P
  inner -> peer
  inner -> inner.mid
}
`
	d, _ := compileAuditDiagram(t, src)
	if len(d.Connections) != 4 {
		t.Fatalf("expected 4 connections, got %d", len(d.Connections))
	}
}

func TestTALA11_DenseEdgeLabelDeconflictionUsesUnlockedMiddle(t *testing.T) {
	src := `
shape: hierarchy { orthogonal: false }
direction: down
a -> c
b -> d
a -> d: "Alpha Flow"
b -> c: "Beta Flow"
`
	// Layout keeps the dense layered layout's drawing of this diagram,
	// which this test is about, as the regular layout's is taller; it is
	// checked directly too, in case that changes.
	d, _ := compileAuditDiagram(t, src)
	for _, drawn := range []struct {
		name string
		d    *d2target.Diagram
	}{{"Layout", d}, {"dense layout", drawnWith(t, src, layoutDense)}} {
		name, d := drawn.name, drawn.d
		var boxes [][4]float64
		var details []string
		for _, c := range d.Connections {
			if c.Label == "" {
				continue
			}
			if c.LabelPosition != label.UnlockedMiddle.String() {
				t.Fatalf("%s: dense edge %s emitted labelPosition %q, want %q", name, c.ID, c.LabelPosition, label.UnlockedMiddle.String())
			}
			tl := c.GetLabelTopLeft()
			details = append(details, fmt.Sprintf("%s(pct=%.2f pos=%s tl=(%.1f,%.1f) sz=%dx%d pts=%v)", c.ID, c.LabelPercentage, c.LabelPosition, tl.X, tl.Y, c.LabelWidth, c.LabelHeight, c.Route))
			boxes = append(boxes, [4]float64{tl.X, tl.Y, float64(c.LabelWidth), float64(c.LabelHeight)})
		}
		if len(boxes) != 2 {
			t.Fatalf("%s: expected 2 labeled edges, got %d", name, len(boxes))
		}
		b0, b1 := boxes[0], boxes[1]
		ox := math.Min(b0[0]+b0[2], b1[0]+b1[2]) - math.Max(b0[0], b1[0])
		oy := math.Min(b0[1]+b0[3], b1[1]+b1[3]) - math.Max(b0[1], b1[1])
		if ox > 0 && oy > 0 {
			t.Fatalf("%s: dense edge labels still overlap by %.1fx%.1f px: %v", name, ox, oy, details)
		}
	}
}

func TestTALA12_ClipToNodeShapeTracesPackageInward(t *testing.T) {
	src := `
shape: hierarchy { orthogonal: false }
direction: right
pkg: Package {
  shape: package
  width: 360
  height: 200
}
pkg -> a
pkg -> b
pkg -> c
`
	d, _ := compileAuditDiagram(t, src)
	pkg := auditFindShape(t, d, "pkg")
	tabRight := float64(pkg.Pos.X + min(150, pkg.Width/2))
	for _, c := range d.Connections {
		p0 := c.Route[0]
		// If y is in the upper tab region (top ~20% of 200px = 40px), x must not float past tabRight!
		if p0.Y < float64(pkg.Pos.Y)+38 && p0.X > tabRight+2 {
			t.Fatalf("package port %v floats %.1f px off tab right edge %.1f", p0, p0.X-tabRight, tabRight)
		}
	}
}

func TestTALA13_NonOrthoSQLTableFKUsesRowSidePorts(t *testing.T) {
	src := `
shape: hierarchy { orthogonal: false }
direction: down
orders: {
  shape: sql_table
  id: int { constraint: primary_key }
  user_id: int { constraint: foreign_key }
  total: int
}
users: {
  shape: sql_table
  id: int { constraint: primary_key }
  name: text
  email: text
}
orders.user_id -> users.id
`
	d, _ := compileAuditDiagram(t, src)
	orders := auditFindShape(t, d, "orders")
	users := auditFindShape(t, d, "users")
	c := d.Connections[0]
	p0, pEnd := c.Route[0], c.Route[len(c.Route)-1]
	onSide := func(s d2target.Shape, p *geo.Point) bool {
		return math.Abs(p.X-float64(s.Pos.X)) <= 1.5 || math.Abs(p.X-float64(s.Pos.X+s.Width)) <= 1.5
	}
	if !onSide(orders, p0) {
		t.Fatalf("orders.user_id port %v is not on left/right side of orders (%d..%d)", p0, orders.Pos.X, orders.Pos.X+orders.Width)
	}
	if !onSide(users, pEnd) {
		t.Fatalf("users.id port %v is not on left/right side of users (%d..%d)", pEnd, users.Pos.X, users.Pos.X+users.Width)
	}
}

func TestTALA14_CompoundDenseUnifiesIntraAndCrossFacePorts(t *testing.T) {
	src := `
shape: hierarchy { orthogonal: false }
direction: down
client: Client
svc: Service {
  api: API
  db: Database
  api -> db
}
client -> svc.api
client -> svc.db
`
	d, _ := compileAuditDiagram(t, src)
	var ends []*geo.Point
	for _, c := range d.Connections {
		if c.Dst == "svc.db" {
			ends = append(ends, c.Route[len(c.Route)-1])
		}
	}
	if len(ends) != 2 {
		t.Fatalf("expected 2 arrivals at svc.db, got %d", len(ends))
	}
	sep := math.Hypot(ends[0].X-ends[1].X, ends[0].Y-ends[1].Y)
	if sep < 10.0 {
		t.Fatalf("intra and cross ports on svc.db stacked %.1f px apart (%v vs %v)", sep, ends[0], ends[1])
	}
}

func TestTALA15_Layer3FallbackCountsGeometricCrossingsOnCompoundDense(t *testing.T) {
	src := `
direction: down
A: { a0; a1; a2; a3; a4 }
B: { b0; b1; b2; b3; b4 }
A.a0 -> B.b0; A.a0 -> B.b1; A.a0 -> B.b2; A.a0 -> B.b3; A.a0 -> B.b4
A.a1 -> B.b0; A.a1 -> B.b1; A.a1 -> B.b2; A.a1 -> B.b3; A.a1 -> B.b4
A.a2 -> B.b0; A.a2 -> B.b1; A.a2 -> B.b2; A.a2 -> B.b3; A.a2 -> B.b4
A.a3 -> B.b0; A.a3 -> B.b1; A.a3 -> B.b2; A.a3 -> B.b3; A.a3 -> B.b4
A.a4 -> B.b0; A.a4 -> B.b1; A.a4 -> B.b2; A.a4 -> B.b3; A.a4 -> B.b4
`
	dg := compileAuditD2Graph(t, src)
	input, err := newSeedInput(t.Context(), dg)
	if err != nil {
		t.Fatal(err)
	}
	work, err := layoutgraph.Clone(t.Context(), input.graph)
	if err != nil {
		t.Fatal(err)
	}
	_, ok, err := hierarchy.LayoutDenseDirectedWithStats(t.Context(), work, nil, hierarchy.DenseLayeredOptions{RouteStyle: hierarchy.DenseRouteSpline})
	if err != nil || !ok {
		t.Fatalf("LayoutDenseDirectedWithStats failed: ok=%v err=%v", ok, err)
	}
	geomCross := hierarchy.CountGeometricCrossings(work)
	if geomCross < 50 {
		t.Fatalf("expected >=50 actual geometric crossings in K5,5 dense spline layout, got %d", geomCross)
	}
}

func TestTALA16_DynamicMaxSafeDeltaRemoves500pxBlindZone(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 80, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 80, 60)
	b.TopLeft = geo.NewPoint(600, 0)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)
	e := addAuditEdge(g, 1, a, b, false, true)
	e.MinWidth = 700
	g.ComputeCellSize()

	guard, err := limits.NewWorkGuard(ctx, "audit", 100000)
	if err != nil {
		t.Fatal(err)
	}
	ov480, err := g.WouldOverlapWithWorkGuard(b, geo.NewPoint(80+480, 0), nil, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	ov520, err := g.WouldOverlapWithWorkGuard(b, geo.NewPoint(80+520, 0), nil, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	ov710, err := g.WouldOverlapWithWorkGuard(b, geo.NewPoint(80+710, 0), nil, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	if !ov480 || !ov520 || ov710 {
		t.Fatalf("overlap checks = (480:%v, 520:%v, 710:%v), want (true, true, false)", ov480, ov520, ov710)
	}
}

func TestTALA17_EdgeLengthSessionTracks2HopDiamondDependencies(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	dNode := layoutgraph.NewNode(1, 100, 100)
	dNode.SetShape(shape.DIAMOND_TYPE)
	a := layoutgraph.NewNode(2, 80, 60)
	b := layoutgraph.NewNode(3, 80, 60)
	c := layoutgraph.NewNode(4, 80, 60)
	for _, n := range []*layoutgraph.Node{dNode, a, b, c} {
		g.AddNewNodeToContainer(nil, n)
	}
	dNode.TopLeft = geo.NewPoint(300, 300)
	a.TopLeft = geo.NewPoint(160, 160)
	b.TopLeft = geo.NewPoint(500, 100)
	c.TopLeft = geo.NewPoint(300, 500)
	addAuditEdge(g, 1, a, dNode, false, true)
	addAuditEdge(g, 2, b, dNode, false, true)
	addAuditEdge(g, 3, dNode, c, false, true)
	g.ComputeCellSize()
	_ = g.TurnCost()
	_ = g.CrossingCost()

	sess := placementcost.NewEdgeLengthSession(g, placementcost.EdgeLengthOptions{IncludeNodeSizes: true})
	if _, err := sess.EdgeLengthBase(ctx); err != nil {
		t.Fatal(err)
	}
	b.TopLeft = geo.NewPoint(20, 20)
	afterInc, err := sess.EdgeLength(ctx)
	if err != nil {
		t.Fatal(err)
	}
	savedCosts := g.RoutingCosts()
	g.ResetPlacementCosts()
	g.RestoreRoutingCosts(savedCosts)
	trueFresh, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{IncludeNodeSizes: true})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(afterInc-trueFresh) > 1e-6 {
		t.Fatalf("incremental EdgeLength = %.4f, fresh = %.4f (drift %.4f)", afterInc, trueFresh, trueFresh-afterInc)
	}
}

func TestTALA18_PackingTreatsContainerWithFixedDescendantAsFixed(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	boxB := layoutgraph.NewNode(3, 180, 160)
	boxB.TopLeft = geo.NewPoint(0, 0)
	b1 := layoutgraph.NewNode(4, 60, 60)
	b1.TopLeft = geo.NewPoint(60, 60)
	boxA := layoutgraph.NewNode(1, 180, 160)
	boxA.TopLeft = geo.NewPoint(220, 0)
	pinned := layoutgraph.NewNode(2, 60, 60)
	pinned.TopLeft = geo.NewPoint(280, 60)
	pinned.FixedTopLeft = geo.NewPoint(280, 60)
	boxC := layoutgraph.NewNode(5, 180, 160)
	boxC.TopLeft = geo.NewPoint(860, 0)
	c1 := layoutgraph.NewNode(6, 60, 60)
	c1.TopLeft = geo.NewPoint(920, 60)
	g.AddNewNodeToContainer(nil, boxB)
	g.AddNewNodeToContainer(boxB, b1)
	g.AddNewNodeToContainer(nil, boxA)
	g.AddNewNodeToContainer(boxA, pinned)
	g.AddNewNodeToContainer(nil, boxC)
	g.AddNewNodeToContainer(boxC, c1)
	g.ComputeCellSize()

	if err := packing.Pack(ctx, g, nil); err != nil {
		t.Fatal(err)
	}
	if pinned.TopLeft.X != 280 || pinned.TopLeft.Y != 60 {
		t.Fatalf("pinned node moved to %v", pinned.TopLeft)
	}
	if boxC.TopLeft.X >= 600 {
		t.Fatalf("boxC remained stranded at X=%.1f (packing aborted)", boxC.TopLeft.X)
	}
}

func TestTALA19_PrescaleTrimMovesContainerChildrenWithRank(t *testing.T) {
	ctx := t.Context()
	src := `
shape: hierarchy
direction: down
hub -> c1: "1"
hub -> c1: "2"
hub -> c1: "3"
hub -> svc
svc: {
  x
  y
}
`
	dg := compileAuditD2Graph(t, src)
	input, err := newSeedInput(ctx, dg)
	if err != nil {
		t.Fatal(err)
	}
	best, err := runLocalSeeds(ctx, input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	caps := map[layoutgraph.EntityID]placement.AxisPrescale{}
	for _, n := range best.graph.Nodes {
		if auditNodeLabel(n) == "hub" {
			caps[n.ID] = placement.AxisPrescale{Width: n.Width, Height: 66}
		}
	}
	cand, err := engine.TrimPrescaledCandidate(ctx, best.graph, input.graph, caps, false)
	if err != nil {
		t.Fatal(err)
	}
	var c1, svc *layoutgraph.Node
	for _, n := range cand.Nodes {
		switch auditNodeLabel(n) {
		case "c1":
			c1 = n
		case "svc":
			svc = n
		}
	}
	c1Cy := c1.TopLeft.Y + c1.Height/2
	svcCy := svc.TopLeft.Y + svc.Height/2
	if math.Abs(svcCy-c1Cy) > 10.0 {
		t.Fatalf("rank-1 container svc desynchronized from c1: c1Cy=%.1f svcCy=%.1f (drift=%.1f)", c1Cy, svcCy, svcCy-c1Cy)
	}
}

func TestTALA20_ColumnCrossingCostIgnoresSharedPortOppositeDirection(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	users := layoutgraph.NewNode(1, 160, 120)
	users.SetShape(shape.TABLE_TYPE)
	users.SetNumColumns(2)
	users.TopLeft = geo.NewPoint(0, 100)
	orders := layoutgraph.NewNode(2, 160, 120)
	orders.SetShape(shape.TABLE_TYPE)
	orders.SetNumColumns(2)
	orders.TopLeft = geo.NewPoint(300, 0)
	profiles := layoutgraph.NewNode(3, 160, 120)
	profiles.SetShape(shape.TABLE_TYPE)
	profiles.SetNumColumns(2)
	profiles.TopLeft = geo.NewPoint(300, 220)
	for _, n := range []*layoutgraph.Node{users, orders, profiles} {
		g.AddNewNodeToContainer(nil, n)
	}
	e1 := addAuditEdge(g, 1, orders, users, false, true)
	e1.FromTableColumnIndex = new(0)
	e1.ToTableColumnIndex = new(0)
	e2 := addAuditEdge(g, 2, users, profiles, false, true)
	e2.FromTableColumnIndex = new(0)
	e2.ToTableColumnIndex = new(0)
	g.ComputeCellSize()

	cost, err := placementcost.ColumnCrossingCost(ctx, users, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cost != 0 {
		t.Fatalf("ColumnCrossingCost = %.2f, want 0 for non-crossing FKs sharing a column port", cost)
	}
}

func TestTALA21_DisjointSubgraphNearbyObstaclesRespectedByOVGAndTunnels(t *testing.T) {
	// Mode B: disconnected container box between a and b.
	src := `
a: { left: 0; top: 120 }
b: { left: 620; top: 240 }
c: { left: 300; top: 440 }
box: {
  left: 160; top: 40
  x: { left: 220; top: 100 }
  y: { left: 220; top: 220 }
}
a -> b
b -> c
c -> a
`
	d, _ := compileAuditDiagram(t, src)
	box := auditFindShape(t, d, "box")
	for _, conn := range d.Connections {
		if conn.Src == "a" && conn.Dst == "b" {
			for i := 1; i < len(conn.Route); i++ {
				p0, p1 := conn.Route[i-1], conn.Route[i]
				minX, maxX := math.Min(p0.X, p1.X), math.Max(p0.X, p1.X)
				minY, maxY := math.Min(p0.Y, p1.Y), math.Max(p0.Y, p1.Y)
				if maxX > float64(box.Pos.X)+1 && minX < float64(box.Pos.X+box.Width)-1 &&
					maxY > float64(box.Pos.Y)+1 && minY < float64(box.Pos.Y+box.Height)-1 {
					t.Fatalf("Mode B: a->b segment %v->%v cuts through unrelated container box (%d,%d,%dx%d)",
						p0, p1, box.Pos.X, box.Pos.Y, box.Width, box.Height)
				}
			}
		}
	}

	// Mode A: disconnected leaf blocker between a and b.
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 60, 60)
	a.TopLeft = geo.NewPoint(0, 100)
	b := layoutgraph.NewNode(2, 60, 60)
	b.TopLeft = geo.NewPoint(400, 100)
	c := layoutgraph.NewNode(3, 60, 60)
	c.TopLeft = geo.NewPoint(200, 260)
	blk := layoutgraph.NewNode(4, 80, 60)
	blk.TopLeft = geo.NewPoint(190, 100)
	for _, nd := range []*layoutgraph.Node{a, b, c, blk} {
		g.AddNewNodeToContainer(nil, nd)
	}
	addAuditEdge(g, 1, a, b, false, true)
	addAuditEdge(g, 2, b, c, false, true)
	addAuditEdge(g, 3, c, a, false, true)
	g.ComputeCellSize()
	if _, err := routing.RouteGraph(t.Context(), g, routing.GraphRouteOptions{ForceReroute: true}); err != nil {
		t.Fatal(err)
	}
	insp, err := quality.Inspect(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if insp.RouteObstructions != 0 {
		t.Fatalf("Mode A: RouteObstructions = %d, want 0 (tunnel sliced disjoint blocker)", insp.RouteObstructions)
	}
}

func TestTALA22_BuildTunnelsSkipsAdjTableAndPreservesRowPorts(t *testing.T) {
	src := `
tbl: {
  shape: sql_table
  id: int {constraint: primary_key}
  name: varchar
  left: 250; top: 100
}
a: { left: 20; top: 124; height: 60 }
d: { left: 520; top: 124; height: 60 }
c: { left: 20; top: 10 }

a -> tbl.id
d -> tbl.id
c -> tbl.id
a -> c
c -> d
`
	d, _ := compileAuditDiagram(t, src)
	for _, conn := range d.Connections {
		if conn.Src == "c" && conn.Dst == "tbl" {
			for i := 1; i < len(conn.Route); i++ {
				dx := math.Abs(conn.Route[i].X - conn.Route[i-1].X)
				dy := math.Abs(conn.Route[i].Y - conn.Route[i-1].Y)
				if dx > 1 && dy > 1 {
					t.Fatalf("c -> tbl.id fell back to diagonal segment %v -> %v", conn.Route[i-1], conn.Route[i])
				}
			}
		}
	}
}

func TestTALA23_SwapPortsChecksSecondSegmentAndInspectCatchesEndpointPiercing(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 260, 80)
	n.TopLeft = geo.NewPoint(40, 0)
	t1 := layoutgraph.NewNode(2, 70, 60)
	t1.TopLeft = geo.NewPoint(130, 200)
	t2 := layoutgraph.NewNode(3, 60, 60)
	t2.TopLeft = geo.NewPoint(-80, 120)
	for _, nd := range []*layoutgraph.Node{n, t1, t2} {
		g.AddNewNodeToContainer(nil, nd)
	}
	e1 := addAuditEdge(g, 1, n, t1, false, true)
	e1.Points = []*geo.Point{geo.NewPoint(70, 80), geo.NewPoint(70, 230), geo.NewPoint(130, 230)}
	e2 := addAuditEdge(g, 2, n, t2, false, true)
	e2.Points = []*geo.Point{geo.NewPoint(260, 80), geo.NewPoint(260, 150), geo.NewPoint(-20, 150)}

	if err := routing.SwapAllEdgePorts(ctx, g); err != nil {
		t.Fatal(err)
	}
	if e1.Points[1].X > 130 {
		t.Fatalf("SwapAllEdgePorts reversed e1 through target t1: %v", e1.Points)
	}
	// Also verify quality.Inspect flags a manually pierced target endpoint!
	e1.Points = []*geo.Point{geo.NewPoint(260, 80), geo.NewPoint(260, 230), geo.NewPoint(130, 230)}
	insp, err := quality.Inspect(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if insp.RouteObstructions == 0 {
		t.Fatal("quality.Inspect failed to detect reversed wire piercing its own target")
	}
}

func TestTALA24_BalanceRegularEdgesRespectsEveryBatchMemberOwnRange(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	hub := layoutgraph.NewNode(1, 80, 50)
	hub.TopLeft = geo.NewPoint(0, -40)
	lw := layoutgraph.NewNode(2, 60, 50)
	lw.TopLeft = geo.NewPoint(40, 30)
	rw := layoutgraph.NewNode(3, 60, 50)
	rw.TopLeft = geo.NewPoint(220, 30)
	mid := layoutgraph.NewNode(4, 100, 60)
	mid.TopLeft = geo.NewPoint(75, 280)
	t1 := layoutgraph.NewNode(5, 80, 60)
	t1.TopLeft = geo.NewPoint(440, 180)
	t2 := layoutgraph.NewNode(6, 80, 60)
	t2.TopLeft = geo.NewPoint(440, 380)
	for _, nd := range []*layoutgraph.Node{hub, lw, rw, mid, t1, t2} {
		g.AddNewNodeToContainer(nil, nd)
	}
	e1 := addAuditEdge(g, 1, hub, t1, false, true)
	e1.Points = []*geo.Point{geo.NewPoint(80, -15), geo.NewPoint(190, -15), geo.NewPoint(190, 210), geo.NewPoint(440, 210)}
	e2 := addAuditEdge(g, 2, hub, t2, false, true)
	e2.Points = []*geo.Point{geo.NewPoint(20, 10), geo.NewPoint(20, 170), geo.NewPoint(190, 170), geo.NewPoint(190, 410), geo.NewPoint(440, 410)}

	if err := routing.BalanceEdgeSegments(ctx, g); err != nil {
		t.Fatal(err)
	}
	insp, err := quality.Inspect(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if insp.RouteObstructions != 0 {
		t.Fatalf("BalanceEdgeSegments created %d route obstructions (e2=%v)", insp.RouteObstructions, e2.Points)
	}
}

func TestTALA25_FixClusterEdgeBranchingHandlesMixedOrderUndirectedEdges(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	hub := layoutgraph.NewNode(1, 80, 60)
	hub.TopLeft = geo.NewPoint(160, 0)
	c1 := layoutgraph.NewNode(2, 80, 60)
	c1.TopLeft = geo.NewPoint(0, 200)
	c2 := layoutgraph.NewNode(3, 80, 60)
	c2.TopLeft = geo.NewPoint(100, 200)
	c3 := layoutgraph.NewNode(4, 80, 60)
	c3.TopLeft = geo.NewPoint(320, 200)
	for _, nd := range []*layoutgraph.Node{hub, c1, c2, c3} {
		g.AddNewNodeToContainer(nil, nd)
	}
	vessel := layoutgraph.NewNode(99, 400, 60)
	vessel.TopLeft = geo.NewPoint(0, 200)
	cl := &layoutgraph.Cluster{Vessel: vessel, Nodes: []*layoutgraph.Node{c1, c2, c3}, Arrangement: layoutgraph.Row, DesiredArrangement: layoutgraph.Row, Graph: g}
	c1.Cluster, c2.Cluster, c3.Cluster = cl, cl, cl
	e1 := addAuditEdge(g, 1, hub, c2, false, false)
	e1.Points = []*geo.Point{geo.NewPoint(200, 60), geo.NewPoint(200, 110), geo.NewPoint(140, 110), geo.NewPoint(140, 200)}
	e2 := addAuditEdge(g, 2, hub, c3, false, false)
	e2.Points = []*geo.Point{geo.NewPoint(200, 60), geo.NewPoint(200, 140), geo.NewPoint(360, 140), geo.NewPoint(360, 200)}
	e3 := addAuditEdge(g, 3, c1, hub, false, false)
	e3.Points = []*geo.Point{geo.NewPoint(40, 200), geo.NewPoint(40, 130), geo.NewPoint(200, 130), geo.NewPoint(200, 60)}

	if err := routing.FixClusterEdgeBranching(ctx, g); err != nil {
		t.Fatal(err)
	}
	for _, e := range []*layoutgraph.Edge{e1, e2, e3} {
		for i := 0; i+1 < len(e.Points); i++ {
			dx := math.Abs(e.Points[i+1].X - e.Points[i].X)
			dy := math.Abs(e.Points[i+1].Y - e.Points[i].Y)
			if dx < 1e-6 && dy < 1e-6 {
				t.Fatalf("edge %d has zero-length segment at %v", e.ID, e.Points)
			}
			if dx > 1e-6 && dy > 1e-6 {
				t.Fatalf("edge %d became diagonal at %v", e.ID, e.Points)
			}
		}
	}
}

func TestTALA26_SlingshotChecksFinalHopOverlap(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	a1 := layoutgraph.NewNode(1, 50, 50)
	a1.TopLeft = geo.NewPoint(0, 70)
	a2 := layoutgraph.NewNode(2, 50, 50)
	a2.TopLeft = geo.NewPoint(0, 0)
	a3 := layoutgraph.NewNode(3, 50, 50)
	a3.TopLeft = geo.NewPoint(340, 70)
	a4 := layoutgraph.NewNode(4, 50, 50)
	a4.TopLeft = geo.NewPoint(420, 70)
	dNode := layoutgraph.NewNode(5, 60, 60)
	dNode.TopLeft = geo.NewPoint(200, 140)
	wL := layoutgraph.NewNode(6, 50, 60)
	wL.TopLeft = geo.NewPoint(120, 140)
	wR := layoutgraph.NewNode(7, 50, 60)
	wR.TopLeft = geo.NewPoint(290, 140)
	for _, nd := range []*layoutgraph.Node{a1, a2, a3, a4, dNode, wL, wR} {
		g.AddNewNodeToContainer(nil, nd)
	}
	e1 := addAuditEdge(g, 1, a1, dNode, false, true)
	e1.Style.Stroke = &layoutgraph.StyleScalar{Value: "#DC2626"}
	e3 := addAuditEdge(g, 2, a3, dNode, false, true)
	e3.Style.Stroke = &layoutgraph.StyleScalar{Value: "#2563EB"}
	e4 := addAuditEdge(g, 3, a4, dNode, false, true)
	e4.Style.Stroke = &layoutgraph.StyleScalar{Value: "#16A34A"}
	e2 := addAuditEdge(g, 4, a2, dNode, false, true)
	e2.Style.Stroke = &layoutgraph.StyleScalar{Value: "#9333EA"}
	g.ComputeCellSize()

	if _, err := routing.RouteGraph(ctx, g, routing.GraphRouteOptions{ForceReroute: true}); err != nil {
		t.Fatal(err)
	}
	// Verify e1 and e2 do not collinearly overlap along the final hop into dNode!
	for i := 1; i < len(e1.Points); i++ {
		a1, a2 := e1.Points[i-1], e1.Points[i]
		for j := 1; j < len(e2.Points); j++ {
			b1, b2 := e2.Points[j-1], e2.Points[j]
			if math.Abs(a1.X-a2.X) < 1e-6 && math.Abs(b1.X-b2.X) < 1e-6 && math.Abs(a1.X-b1.X) < 1e-6 {
				lo := math.Max(math.Min(a1.Y, a2.Y), math.Min(b1.Y, b2.Y))
				hi := math.Min(math.Max(a1.Y, a2.Y), math.Max(b1.Y, b2.Y))
				if hi-lo > 1.0 {
					var p1s, p2s []geo.Point
					for _, p := range e1.Points {
						p1s = append(p1s, *p)
					}
					for _, p := range e2.Points {
						p2s = append(p2s, *p)
					}
					t.Fatalf("differently-styled edges collinearly overlap vertically by %.1f px: e1=%v e2=%v", hi-lo, p1s, p2s)
				}
			}
			if math.Abs(a1.Y-a2.Y) < 1e-6 && math.Abs(b1.Y-b2.Y) < 1e-6 && math.Abs(a1.Y-b1.Y) < 1e-6 {
				lo := math.Max(math.Min(a1.X, a2.X), math.Min(b1.X, b2.X))
				hi := math.Min(math.Max(a1.X, a2.X), math.Max(b1.X, b2.X))
				if hi-lo > 1.0 {
					t.Fatalf("differently-styled edges collinearly overlap horizontally by %.1f px: e1=%v e2=%v", hi-lo, e1.Points, e2.Points)
				}
			}
		}
	}
}

func TestTALA27_NodeLabelTopLeftMatchesOuterBoxForBorderLabels(t *testing.T) {
	n := layoutgraph.NewNode(1, 200, 160)
	n.SetShape(shape.DIAMOND_TYPE)
	n.TopLeft = geo.NewPoint(100, 200)
	got := n.LabelTopLeft(label.BorderTopCenter, 100, 25)
	wantY := 200.0 - 25.0/2.0
	if math.Abs(got.Y-wantY) > 0.5 {
		t.Fatalf("diamond BorderTopCenter Y = %.2f, want %.2f (outer box, not inner box)", got.Y, wantY)
	}
}

func TestTALA28_MeasureLabelsExemptsBorderSelfOverlap(t *testing.T) {
	srcWithout := `
shape: hierarchy
direction: down
source: { width: 420 }
sink: { width: 420 }
source -> worker0 -> sink
source -> worker1 -> sink
source -> worker2 -> sink
`
	srcWith := `
shape: hierarchy
direction: down
source: {
  width: 420
  label.near: border-top-center
}
sink: { width: 420 }
source -> worker0 -> sink
source -> worker1 -> sink
source -> worker2 -> sink
`
	d1, _ := compileAuditDiagram(t, srcWithout)
	d2, _ := compileAuditDiagram(t, srcWith)
	bends := func(d *d2target.Diagram) int {
		n := 0
		for _, c := range d.Connections {
			n += len(c.Route) - 2
		}
		return n
	}
	if b1, b2 := bends(d1), bends(d2); b2 > b1 {
		t.Fatalf("adding border-top-center regressed bends from %d to %d", b1, b2)
	}
}

func TestTALA29_EvaluateScoresArrowheadAndSelfLoopLabelCollisions(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 100, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 100, 60)
	b.TopLeft = geo.NewPoint(220, 0)
	c := layoutgraph.NewNode(3, 90, 60)
	c.TopLeft = geo.NewPoint(110, 0)
	for _, n := range []*layoutgraph.Node{a, b, c} {
		g.AddNewNodeToContainer(nil, n)
	}
	e1 := addAuditEdge(g, 1, a, b, false, true)
	e1.Points = []*geo.Point{geo.NewPoint(100, 30), geo.NewPoint(220, 30)}
	e1.SourceArrowheadLabel = &layoutgraph.Label{Text: "1..*", Width: 40, Height: 20}
	e2 := addAuditEdge(g, 2, a, b, false, true)
	e2.Points = []*geo.Point{geo.NewPoint(100, 30), geo.NewPoint(220, 30)}
	e2.SourceArrowheadLabel = &layoutgraph.Label{Text: "primary", Width: 50, Height: 20}
	loop := addAuditEdge(g, 3, a, a, false, true)
	loop.Points = []*geo.Point{geo.NewPoint(100, 15), geo.NewPoint(130, 15), geo.NewPoint(130, 45), geo.NewPoint(100, 45)}
	loop.Label = &layoutgraph.Label{Text: "self retry loop", Width: 90, Height: 20, Position: label.OutsideTopCenter}

	score, _, err := quality.EvaluateWithArea(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	// Baseline without label collisions was 3.00 (bends only). With collisions scored, penalty must be much higher!
	if score <= 5.0 {
		t.Fatalf("EvaluateWithArea ignored arrowhead/loop label collisions: score = %.2f", score)
	}
}

func TestTALA30_FinishSelectedLayoutRefreshesScore(t *testing.T) {
	ctx := t.Context()
	src := `
shape: hierarchy
direction: down
r -> a; r -> b; r -> c; r -> d; r -> e
a -> x; b -> x; c -> x; d -> x; e -> x
`
	dg := compileAuditD2Graph(t, src)
	input, err := newSeedInput(ctx, dg)
	if err != nil {
		t.Fatal(err)
	}
	best, err := runLocalSeeds(ctx, input, []int64{1, 2, 3}, 1)
	if err != nil {
		t.Fatal(err)
	}
	repaired, err := finishSelectedLayout(ctx, dg, input, best, true)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := evaluateSeedResult(ctx, input, repaired.graph)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(repaired.score.penalty-actual.score.penalty) > 1e-6 ||
		repaired.score.hardDefects != actual.score.hardDefects ||
		math.Abs(repaired.score.area-actual.score.area) > 1e-6 {
		t.Fatalf("finishSelectedLayout returned stale score %+v, actual %+v", repaired.score, actual.score)
	}
}

func TestTALA31_LabelingIgnoresInvisibleEdges(t *testing.T) {
	ctx := t.Context()
	g := layoutgraph.NewGraph()
	u := layoutgraph.NewNode(1, 60, 80)
	u.TopLeft = geo.NewPoint(100, 0)
	u.SetShape(shape.PERSON_TYPE)
	u.Label = &layoutgraph.Label{Text: "Alpha", Width: 50, Height: 20, Position: label.Unset}
	v := layoutgraph.NewNode(2, 60, 60)
	v.TopLeft = geo.NewPoint(100, 140)
	g.AddNewNodeToContainer(nil, u)
	g.AddNewNodeToContainer(nil, v)
	e := addAuditEdge(g, 1, u, v, false, true)
	e.IsInvisible = true
	e.Points = []*geo.Point{geo.NewPoint(130, 80), geo.NewPoint(130, 140)}
	g.ComputeCellSize()

	if err := labeling.Place(ctx, g); err != nil {
		t.Fatal(err)
	}
	if u.Label.Position != label.OutsideBottomCenter {
		t.Fatalf("invisible edge displaced person label to %s, want %s", u.Label.Position, label.OutsideBottomCenter)
	}
}

func findAuditShape(t *testing.T, d *d2target.Diagram, id string) d2target.Shape {
	t.Helper()
	for _, s := range d.Shapes {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("shape %q not found", id)
	return d2target.Shape{}
}

func TestTALAIter1_ClusterEqualizesUnconstrainedSiblingsWithFixedMember(t *testing.T) {
	src := `
long: { width: 500 }
join: { width: 1000 }
long -> cluster.a
long -> cluster.b
long -> cluster.c
cluster.a -> join
cluster.b -> join
cluster.c -> join
cluster.a.shape: diamond
cluster.b.shape: diamond
cluster.c.shape: diamond
cluster.a.width: 150
cluster.a.height: 150
`
	d, _ := compileAuditDiagram(t, src)
	a := findAuditShape(t, d, "cluster.a")
	b := findAuditShape(t, d, "cluster.b")
	c := findAuditShape(t, d, "cluster.c")
	if a.Width != 150 || a.Height != 150 {
		t.Fatalf("fixed member cluster.a = %dx%d, want 150x150", a.Width, a.Height)
	}
	if b.Width != 150 || b.Height != 150 || c.Width != 150 || c.Height != 150 {
		t.Fatalf("unconstrained cluster siblings squished: b=%dx%d c=%dx%d, want 150x150", b.Width, b.Height, c.Width, c.Height)
	}
}

func TestTALAIter1_SelfLoopOverhangDoesNotLeakAcrossRanks(t *testing.T) {
	src := `
root -> root
root <- c: loop
c <- ca
c <- cb
c <- cc
`
	d, _ := compileAuditDiagram(t, src)
	ca := findAuditShape(t, d, "ca")
	cb := findAuditShape(t, d, "cb")
	cc := findAuditShape(t, d, "cc")
	gap1 := cb.Pos.X - (ca.Pos.X + ca.Width)
	gap2 := cc.Pos.X - (cb.Pos.X + cb.Width)
	if math.Abs(float64(gap1-gap2)) > 4 {
		t.Fatalf("rank-0 siblings pushed asymmetrically by rank-2 self-loop: gap(ca,cb)=%d gap(cb,cc)=%d", gap1, gap2)
	}
}

func TestTALAIter1_PlainTableStillUsesDirectTunnels(t *testing.T) {
	src := `
a -> b
a -> c
b -> c
c -> d
d -> a
a: { shape: sql_table; id: int }
b.shape: sql_table
`
	d, _ := compileAuditDiagram(t, src)
	bends := 0
	for _, conn := range d.Connections {
		if len(conn.Route) > 2 {
			bends += len(conn.Route) - 2
		}
	}
	if bends > 2 {
		t.Fatalf("plain table graph lost direct tunnels: got %d bends, want <= 2", bends)
	}
}
