package d2talalayout

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/packing"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func auditFindConn(t *testing.T, d *d2target.Diagram, src, dst string) d2target.Connection {
	t.Helper()
	for _, c := range d.Connections {
		if c.Src == src && c.Dst == dst {
			return c
		}
	}
	t.Fatalf("connection %s -> %s not found", src, dst)
	return d2target.Connection{}
}

func TestVerticalGapExpansionRejectsNodeEndingOnCutLine(t *testing.T) {
	// Unit check: canExpandVerticalGap must reject when a non-ancestor node's
	// bottom edge lies exactly on yCut (which would leave the node stationary
	// while shifting its bottom-face ports downward).
	g := layoutgraph.NewGraph()
	u := layoutgraph.NewNode(1, 80, 60)
	u.TopLeft = geo.NewPoint(0, 0)
	d := layoutgraph.NewNode(2, 80, 60)
	d.TopLeft = geo.NewPoint(0, 200)
	m := layoutgraph.NewNode(3, 80, 130)
	m.TopLeft = geo.NewPoint(160, 0) // bottom Y == 130 == yCut ((60+200)/2)
	g.AddNewNodeToContainer(nil, u)
	g.AddNewNodeToContainer(nil, d)
	g.AddNewNodeToContainer(nil, m)
	e := addAuditEdge(g, 1, u, d, false, true)
	e.Points = []*geo.Point{geo.NewPoint(40, 60), geo.NewPoint(40, 200)}
	b := parallelVerticalBundle{upper: u, lower: d, edges: []*layoutgraph.Edge{e}}
	refreshBundleBounds(&b)
	if canExpandVerticalGap(g, b, 40) {
		t.Fatalf("canExpandVerticalGap allowed expansion when sibling m ends on yCut=%v", (b.yTopMax+b.yBotMin)/2)
	}

	// End-to-end check: m -> k remains attached to m's bottom border.
	const src = `
direction: down
root -> u
u: { width: 80; height: 60 }
d: { width: 80; height: 60 }
u -> d: "alpha label"
u -> d: "beta label"
u -> d: "gamma label"
u -> d: "delta label"
m: { width: 80; height: 270 }
k: { width: 80; height: 60 }
m -> k
`
	diag, _ := compileAuditDiagram(t, src)
	mShape := auditFindShape(t, diag, "m")
	mk := auditFindConn(t, diag, "m", "k")
	if len(mk.Route) < 2 {
		t.Fatalf("m -> k route too short: %v", mk.Route)
	}
	mBottom := float64(mShape.Pos.Y + mShape.Height)
	if gap := math.Abs(mk.Route[0].Y - mBottom); gap > 3 {
		t.Fatalf("m -> k start Y=%v detached from m bottom Y=%v (gap=%v)", mk.Route[0].Y, mBottom, gap)
	}
}

func TestContainerHorizontalRefitSlidesDirectWallPorts(t *testing.T) {
	// Unit check: widening a non-self-contained container slides orthogonal
	// exterior wall ports flush to the new wall, and rejects curved edges
	// without mutating container bounds.
	makeScene := func(curved bool) (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Edge) {
		g := layoutgraph.NewGraph()
		ext := layoutgraph.NewNode(1, 60, 40)
		ext.TopLeft = geo.NewPoint(0, 80)
		c := layoutgraph.NewNode(2, 120, 200)
		c.TopLeft = geo.NewPoint(200, 0)
		u := layoutgraph.NewNode(3, 60, 40)
		u.TopLeft = geo.NewPoint(230, 30)
		d := layoutgraph.NewNode(4, 60, 40)
		d.TopLeft = geo.NewPoint(230, 130)
		g.AddNewNodeToContainer(nil, ext)
		g.AddNewNodeToContainer(nil, c)
		g.AddNewNodeToContainer(c, u)
		g.AddNewNodeToContainer(c, d)
		ec := addAuditEdge(g, 1, ext, c, false, true)
		ec.IsCurve = curved
		ec.Points = []*geo.Point{geo.NewPoint(60, 100), geo.NewPoint(200, 100)}
		return g, c, u, d, ec
	}

	g, c, u, d, ec := makeScene(false)
	if !refitEnclosingContainersHorizontally(g, u, d, 160, 310) {
		t.Fatalf("expected horizontal refit to succeed for orthogonal exterior wall port")
	}
	if math.Abs(ec.Points[1].X-c.TopLeft.X) > 1e-6 {
		t.Fatalf("wall port X=%v did not slide onto widened container left X=%v", ec.Points[1].X, c.TopLeft.X)
	}

	g2, c2, u2, d2, ec2 := makeScene(true)
	origLeft, origWidth := c2.TopLeft.X, c2.Width
	if refitEnclosingContainersHorizontally(g2, u2, d2, 160, 310) {
		t.Fatalf("expected horizontal refit to reject curved direct wall port")
	}
	if c2.TopLeft.X != origLeft || c2.Width != origWidth || ec2.Points[1].X != origLeft {
		t.Fatalf("rejected refit mutated container or port: left=%v width=%v portX=%v", c2.TopLeft.X, c2.Width, ec2.Points[1].X)
	}

	// End-to-end check: ext -> c terminates flush on c's left wall.
	const src = `
direction: right
ext -> c: "very wide spacing label to keep ext clear to the left"
c: {
  direction: down
  top1 -> top2
  top2 -> root
  root -> u
  root -> m: "wide horizontal separation label"
  u: { width: 80; height: 60 }
  d: { width: 80; height: 60 }
  m: { width: 80; height: 60 }
  k: { width: 80; height: 60 }
  u -> d: "alpha label"
  u -> d: "beta label"
  u -> d: "gamma label"
  u -> d: "delta label"
  m -> k
}
`
	diag, _ := compileAuditDiagram(t, src)
	cShape := auditFindShape(t, diag, "c")
	extToC := auditFindConn(t, diag, "ext", "c")
	endPt := extToC.Route[len(extToC.Route)-1]
	if pen := endPt.X - float64(cShape.Pos.X); math.Abs(pen) > 4 {
		t.Fatalf("ext -> c endpoint X=%v is not flush with container c left X=%v (delta=%v)", endPt.X, cShape.Pos.X, pen)
	}
}

func TestSecondTreeGroupRespectsFixedOriginAndContainerBounds(t *testing.T) {
	const src = `
c: {
  root: { top: 50; left: 50 }
  in1 -> root
  in2 -> root
  root -> out1
  root -> out2
}
`
	diag, _ := compileAuditDiagram(t, src)
	c := auditFindShape(t, diag, "c")
	for _, id := range []string{"c.root", "c.in1", "c.in2", "c.out1", "c.out2"} {
		n := auditFindShape(t, diag, id)
		if n.Pos.X < c.Pos.X || n.Pos.X+n.Width > c.Pos.X+c.Width ||
			n.Pos.Y < c.Pos.Y || n.Pos.Y+n.Height > c.Pos.Y+c.Height {
			t.Fatalf("child %s (%d,%d %dx%d) overflows container c (%d,%d %dx%d)",
				id, n.Pos.X, n.Pos.Y, n.Width, n.Height, c.Pos.X, c.Pos.Y, c.Width, c.Height)
		}
	}
}

func TestPrescaleTrimPreservesPinnedContainerPosition(t *testing.T) {
	const src = `
anchor: { top: 100; left: 0 }
box: {
  top: 100
  left: 200
  hub -> a
  hub -> b
  hub -> c
  hub -> d
  hub -> e
  hub -> f
}
`
	diag, _ := compileAuditDiagram(t, src)
	anchor := auditFindShape(t, diag, "anchor")
	box := auditFindShape(t, diag, "box")
	if box.Pos.Y != anchor.Pos.Y {
		t.Fatalf("pinned container box shifted vertically: box.Y=%d, anchor.Y=%d", box.Pos.Y, anchor.Pos.Y)
	}
	if dx := box.Pos.X - anchor.Pos.X; dx != 200 {
		t.Fatalf("pinned container box shifted horizontally: dx=%d, want 200", dx)
	}
}

func TestReorderDuplicatesHandlesUpAndLeftParallelBundles(t *testing.T) {
	for _, tc := range []struct {
		dir        string
		horizontal bool
	}{
		{"down", false},
		{"up", false},
		{"right", true},
		{"left", true},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			src := "direction: " + tc.dir + "\na -> b\na -> b: \"middle label\"\na -> b\n"
			diag, _ := compileAuditDiagram(t, src)
			if len(diag.Connections) != 3 {
				t.Fatalf("expected 3 connections, got %d", len(diag.Connections))
			}
			coords := make([]float64, 0, 3)
			var labeledCoord float64
			foundLabel := false
			for _, c := range diag.Connections {
				if len(c.Route) < 2 {
					t.Fatalf("connection route too short: %v", c.Route)
				}
				v := c.Route[0].X
				if tc.horizontal {
					v = c.Route[0].Y
				}
				coords = append(coords, v)
				if c.Label == "middle label" {
					labeledCoord = v
					foundLabel = true
				}
			}
			if !foundLabel {
				t.Fatalf("labeled connection not found")
			}
			minC, maxC := coords[0], coords[0]
			for _, v := range coords[1:] {
				minC = min(minC, v)
				maxC = max(maxC, v)
			}
			if labeledCoord > minC+0.5 && labeledCoord < maxC-0.5 {
				t.Fatalf("direction=%s: middle labeled edge stayed trapped on interior lane %v (outer lanes [%v, %v])",
					tc.dir, labeledCoord, minC, maxC)
			}
		})
	}
}

func TestCenteredLabelContainerExpansionOrderIndependent(t *testing.T) {
	// Unit check for both Node.WrapChildren and packing.BinPack across child orders.
	buildContainer := func(longFirst bool) (*layoutgraph.Graph, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		c := layoutgraph.NewNode(1, 0, 0)
		c.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, c)

		mk := func(id layoutgraph.EntityID, y float64, text string, lw float64) *layoutgraph.Node {
			n := layoutgraph.NewNode(id, 60, 60)
			n.SetShape(shape.PERSON_TYPE)
			n.TopLeft = geo.NewPoint(0, y)
			n.Label = &layoutgraph.Label{Text: text, Width: lw, Height: 20, Position: label.OutsideBottomCenter}
			return n
		}
		shortNode := mk(2, 0, "Medium caption", 120)
		longNode := mk(3, 120, "Very long centered caption that overflows container c", 440)
		if longFirst {
			g.AddNewNodeToContainer(c, longNode)
			g.AddNewNodeToContainer(c, shortNode)
		} else {
			g.AddNewNodeToContainer(c, shortNode)
			g.AddNewNodeToContainer(c, longNode)
		}
		return g, c
	}

	_, cAB := buildContainer(false)
	_, cBA := buildContainer(true)
	cAB.WrapChildren()
	cBA.WrapChildren()
	if cAB.Width != cBA.Width {
		t.Fatalf("WrapChildren container width depended on child order: AB=%v, BA=%v", cAB.Width, cBA.Width)
	}

	gAB, pcAB := buildContainer(false)
	gBA, pcBA := buildContainer(true)
	if err := packing.Pack(t.Context(), gAB, pcAB); err != nil {
		t.Fatal(err)
	}
	if err := packing.Pack(t.Context(), gBA, pcBA); err != nil {
		t.Fatal(err)
	}
	if pcAB.Width != pcBA.Width {
		t.Fatalf("packing.Pack container width depended on child order: AB=%v, BA=%v", pcAB.Width, pcBA.Width)
	}

	// End-to-end check on both declaration orders.
	const ab = `
c: {
  a: "Medium caption" { shape: person; width: 60; height: 60; top: 0; left: 0 }
  b: "Very long centered caption that overflows container c" { shape: person; width: 60; height: 60; top: 120; left: 0 }
}
`
	const ba = `
c: {
  b: "Very long centered caption that overflows container c" { shape: person; width: 60; height: 60; top: 120; left: 0 }
  a: "Medium caption" { shape: person; width: 60; height: 60; top: 0; left: 0 }
}
`
	diagAB, _ := compileAuditDiagram(t, ab)
	diagBA, _ := compileAuditDiagram(t, ba)
	shapeAB := auditFindShape(t, diagAB, "c")
	shapeBA := auditFindShape(t, diagBA, "c")
	if shapeAB.Width != shapeBA.Width {
		t.Fatalf("container c width depended on child declaration order: AB=%d, BA=%d", shapeAB.Width, shapeBA.Width)
	}
	bShape := auditFindShape(t, diagAB, "c.b")
	bLabelTL := auditShapeLabelTL(bShape)
	if bLabelTL.X < float64(shapeAB.Pos.X) || bLabelTL.X+float64(bShape.LabelWidth) > float64(shapeAB.Pos.X+shapeAB.Width) {
		t.Fatalf("caption of c.b [%v..%v] overflows container c [%d..%d]",
			bLabelTL.X, bLabelTL.X+float64(bShape.LabelWidth), shapeAB.Pos.X, shapeAB.Pos.X+shapeAB.Width)
	}
}

func TestStaggeredParallelLanesAvoidRoundingMicroJogsAndNegativeDepth(t *testing.T) {
	const src = `
direction: down
root -> u
u: { width: 88; height: 60 }
d: { width: 88; height: 60 }
u -> d: "req 01"
u -> d: "req 01"
u -> d: "req 01"
u -> d: "req 01"
d -> tail
`
	diag, _ := compileAuditDiagram(t, src)
	u := auditFindShape(t, diag, "u")
	d := auditFindShape(t, diag, "d")
	uBot := float64(u.Pos.Y + u.Height)
	dTop := float64(d.Pos.Y)

	var bundle []d2target.Connection
	for _, c := range diag.Connections {
		if c.Src == "u" && c.Dst == "d" {
			bundle = append(bundle, c)
		}
	}
	if len(bundle) != 4 {
		t.Fatalf("expected 4 u -> d edges, got %d", len(bundle))
	}

	straightCount := 0
	for i, c := range bundle {
		if len(c.Route) == 2 {
			straightCount++
			continue
		}
		// No 1px horizontal micro-jog and no turn backtracking into u or d.
		for j := 1; j < len(c.Route); j++ {
			p0, p1 := c.Route[j-1], c.Route[j]
			if math.Abs(p0.Y-p1.Y) <= 0.5 {
				if dx := math.Abs(p1.X - p0.X); dx > 0 && dx < 10 {
					t.Fatalf("edge %d has horizontal micro-jog of %v px: %v -> %v", i, dx, p0, p1)
				}
			}
			if j < len(c.Route)-1 {
				if p1.Y <= uBot+5 || p1.Y >= dTop-5 {
					t.Fatalf("edge %d interior bend %v hooks into u (bot=%v) or d (top=%v)", i, p1, uBot, dTop)
				}
			}
		}
	}
	if straightCount != 2 {
		t.Fatalf("expected 2 straight interior lanes, got %d", straightCount)
	}
}

func TestSelfLoopBorderTraceIsolatesModifierShiftPerEndpoint(t *testing.T) {
	// Direct unit check on a 3D self-loop exiting the top face and returning
	// to the right face: both endpoints must trace independently onto the
	// outer 3D extrusion faces and restore node.TopLeft afterward.
	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 100, 40)
	n.TopLeft = geo.NewPoint(50, 50)
	n.Is3D = true
	g.AddNewNodeToContainer(nil, n)
	e := g.Connect(n, n)
	e.Points = []*geo.Point{
		geo.NewPoint(100, 50), // top face
		geo.NewPoint(100, 10), // exterior above
		geo.NewPoint(190, 10), // exterior top-right
		geo.NewPoint(190, 70), // exterior right
		geo.NewPoint(150, 70), // right face
	}
	dx, dy := n.ModifierElementAdjustments()
	if err := routing.TraceEdgesToShapeBorder(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if n.TopLeft.X != 50 || n.TopLeft.Y != 50 {
		t.Fatalf("TraceToShapeBorder did not restore node.TopLeft: got %v", n.TopLeft)
	}
	if math.Abs(e.Points[0].Y-(50-dy)) > 1e-6 {
		t.Fatalf("3D self-loop start Y=%v, want %v (outer top face)", e.Points[0].Y, 50-dy)
	}
	if math.Abs(e.Points[len(e.Points)-1].X-(150+dx)) > 1e-6 {
		t.Fatalf("3D self-loop end X=%v, want %v (outer right face)", e.Points[len(e.Points)-1].X, 150+dx)
	}

	// End-to-end check on 3D box and multiple diamond self-loops.
	const src3D = `
a: {
  width: 100
  height: 40
  style.3d: true
}
a -> a
a -- a
`
	diag3D, _ := compileAuditDiagram(t, src3D)
	a3D := auditFindShape(t, diag3D, "a")
	for _, c := range diag3D.Connections {
		start, end := c.Route[0], c.Route[len(c.Route)-1]
		// No endpoint may stay buried inside the 3D extrusion on the right side
		// when approaching horizontally from the right.
		prev := c.Route[len(c.Route)-2]
		if math.Abs(end.Y-prev.Y) <= 0.5 && prev.X > float64(a3D.Pos.X+a3D.Width) {
			wantX := float64(a3D.Pos.X+a3D.Width) + dx
			if math.Abs(end.X-wantX) > 2 {
				t.Fatalf("3D self-loop %s end X=%v, want outer 3D face X=%v (start=%v)", c.ID, end.X, wantX, start)
			}
		}
	}

	const srcMult = `
a: {
  shape: diamond
  width: 100
  height: 100
  style.multiple: true
}
a -> a
a <-> a
`
	diagMult, _ := compileAuditDiagram(t, srcMult)
	aMult := auditFindShape(t, diagMult, "a")
	for _, c := range diagMult.Connections {
		start, end := c.Route[0], c.Route[len(c.Route)-1]
		// Ensure neither endpoint was displaced by a double-shifted box (> 2*10px past bounds).
		if start.X > float64(aMult.Pos.X+aMult.Width)+15 || end.X > float64(aMult.Pos.X+aMult.Width)+15 ||
			start.Y < float64(aMult.Pos.Y)-15 || end.Y < float64(aMult.Pos.Y)-15 {
			t.Fatalf("multiple diamond self-loop %s endpoint overshot modifier extrusion: start=%v end=%v box=(%d,%d %dx%d)",
				c.ID, start, end, aMult.Pos.X, aMult.Pos.Y, aMult.Width, aMult.Height)
		}
	}
}

func TestInsideIconSizeUsesInnerBox(t *testing.T) {
	// Unit check: inside icons must derive size from InnerBox, matching d2target.GetIconSize.
	for _, dim := range []float64{120, 160} {
		n := layoutgraph.NewNode(1, dim, dim)
		n.TopLeft = geo.NewPoint(0, 0)
		n.SetShape(shape.DIAMOND_TYPE)

		gotInside := n.IconSize(label.InsideTopLeft)
		wantInside := float64(d2target.GetIconSize(n.InnerBox(), label.InsideTopLeft.String()))
		if gotInside != wantInside {
			t.Fatalf("diamond %vx%v InsideTopLeft IconSize=%v, want %v (d2target.GetIconSize on InnerBox)",
				dim, dim, gotInside, wantInside)
		}
		gotOutside := n.IconSize(label.OutsideTopCenter)
		wantOutside := float64(d2target.GetIconSize(&n.Box, label.OutsideTopCenter.String()))
		if gotOutside != wantOutside {
			t.Fatalf("diamond %vx%v OutsideTopCenter IconSize=%v, want %v", dim, dim, gotOutside, wantOutside)
		}
	}

	// End-to-end check: on a 160x160 diamond with an inside top-left icon,
	// "Check" fits cleanly inside instead of being ejected outside.
	const src = `
d: "Check" {
  shape: diamond
  width: 160
  height: 160
  icon: "https://example.org/icon.svg"
  icon.near: top-left
}
`
	diag, _ := compileAuditDiagram(t, src)
	d := auditFindShape(t, diag, "d")
	if label.FromString(d.LabelPosition).IsOutside() {
		t.Fatalf("diamond caption was ejected outside (%s) despite room below true InnerBox icon", d.LabelPosition)
	}
}

func TestFixedNodeIconsReservedBeforeMovableLabels(t *testing.T) {
	const ab = `
a: "User" { shape: person; width: 60; height: 60; top: 0; left: 100 }
b: "" {
  width: 140; height: 140; top: 134; left: 60
  icon: "https://example.org/icon.svg"
  icon.near: outside-top-center
}
b -> c
`
	const ba = `
b: "" {
  width: 140; height: 140; top: 134; left: 60
  icon: "https://example.org/icon.svg"
  icon.near: outside-top-center
}
a: "User" { shape: person; width: 60; height: 60; top: 0; left: 100 }
b -> c
`
	diagAB, _ := compileAuditDiagram(t, ab)
	diagBA, _ := compileAuditDiagram(t, ba)
	aAB := auditFindShape(t, diagAB, "a")
	aBA := auditFindShape(t, diagBA, "a")
	if aAB.LabelPosition != "OUTSIDE_TOP_CENTER" || aBA.LabelPosition != "OUTSIDE_TOP_CENTER" {
		t.Fatalf("movable caption collided with fixed icon or depended on node order: AB=%s, BA=%s",
			aAB.LabelPosition, aBA.LabelPosition)
	}
}

func TestClusterNeighborDirectionsResolveFusedSequenceSteps(t *testing.T) {
	const src = `
s1: { shape: step }
s2: { shape: step }
s1 -> s2
a -> s1
s2 -> a
s1 -> b
b -> s2
`
	diag, _ := compileAuditDiagram(t, src)
	s1 := auditFindShape(t, diag, "s1")
	s2 := auditFindShape(t, diag, "s2")
	a := auditFindShape(t, diag, "a")
	b := auditFindShape(t, diag, "b")

	seqMidY := float64(s1.Pos.Y+s2.Pos.Y+s1.Height) / 2.0
	aSide := float64(a.Pos.Y) + float64(a.Height)/2.0 - seqMidY
	bSide := float64(b.Pos.Y) + float64(b.Height)/2.0 - seqMidY
	if aSide*bSide >= 0 {
		t.Fatalf("anti-parallel nodes a (Y=%d) and b (Y=%d) were clustered on the same side of step sequence (midY=%v)",
			a.Pos.Y, b.Pos.Y, seqMidY)
	}
}

func TestDirectionReversingTreeBranchNotFusedInverted(t *testing.T) {
	const src = `
c1 -> b1
b1 -> r
b3 -> r
b2 -> r
b2 -> c2
`
	diag, _ := compileAuditDiagram(t, src)
	shapes := make(map[string]d2target.Shape, len(diag.Shapes))
	for _, s := range diag.Shapes {
		shapes[s.ID] = s
	}
	for _, e := range [][2]string{
		{"c1", "b1"},
		{"b1", "r"},
		{"b3", "r"},
		{"b2", "r"},
		{"b2", "c2"},
	} {
		from, to := shapes[e[0]], shapes[e[1]]
		if from.Pos.Y >= to.Pos.Y {
			t.Fatalf("edge %s -> %s points upward/flat: %s.Y=%d >= %s.Y=%d",
				e[0], e[1], e[0], from.Pos.Y, e[1], to.Pos.Y)
		}
	}
}
