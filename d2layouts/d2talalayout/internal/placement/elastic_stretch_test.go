package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestIsElasticStretchable(t *testing.T) {
	t.Parallel()

	allowed := []string{
		shape.SQUARE_TYPE,
		shape.DOCUMENT_TYPE,
		shape.STORED_DATA_TYPE,
		shape.PACKAGE_TYPE,
		shape.STEP_TYPE,
		shape.PAGE_TYPE,
		shape.PARALLELOGRAM_TYPE,
		shape.CALLOUT_TYPE,
		shape.HEXAGON_TYPE,
		shape.OVAL_TYPE,
	}
	for _, kind := range allowed {
		n := layoutgraph.NewNode(1, 100, 50)
		n.SetShape(kind)
		if !IsElasticStretchable(n) {
			t.Errorf("IsElasticStretchable(%q) = false, want true", kind)
		}
	}

	rejected := []string{
		shape.PERSON_TYPE,
		shape.CLOUD_TYPE,
		shape.CIRCLE_TYPE,
		shape.DIAMOND_TYPE,
		shape.REAL_SQUARE_TYPE,
		shape.CYLINDER_TYPE,
		shape.QUEUE_TYPE,
		shape.TABLE_TYPE,
		shape.CLASS_TYPE,
		shape.IMAGE_TYPE,
	}
	for _, kind := range rejected {
		n := layoutgraph.NewNode(2, 100, 50)
		n.SetShape(kind)
		if IsElasticStretchable(n) {
			t.Errorf("IsElasticStretchable(%q) = true, want false", kind)
		}
	}

	w := 120.0
	h := 60.0
	nW := layoutgraph.NewNode(3, 120, 50)
	nW.DesiredWidth = &w
	if !IsElasticStretchable(nW) {
		t.Errorf("node with only DesiredWidth set should remain stretchable on height")
	}
	nWH := layoutgraph.NewNode(4, 120, 60)
	nWH.DesiredWidth = &w
	nWH.DesiredHeight = &h
	if IsElasticStretchable(nWH) {
		t.Errorf("node with both DesiredWidth and DesiredHeight set must not be stretchable")
	}

	nFixed := layoutgraph.NewNode(5, 100, 50)
	nFixed.FixedTopLeft = geo.NewPoint(10, 10)
	if IsElasticStretchable(nFixed) {
		t.Errorf("FixedTopLeft node must not be stretchable")
	}
	n3D := layoutgraph.NewNode(6, 100, 50)
	n3D.Is3D = true
	if IsElasticStretchable(n3D) {
		t.Errorf("3D node must not be stretchable")
	}
	nMult := layoutgraph.NewNode(7, 100, 50)
	nMult.IsMultiple = true
	if IsElasticStretchable(nMult) {
		t.Errorf("Multiple node must not be stretchable")
	}
	nSeq := layoutgraph.NewNode(8, 100, 50)
	nSeq.Sequence = &layoutgraph.Sequence{}
	if IsElasticStretchable(nSeq) {
		t.Errorf("Sequence node must not be stretchable")
	}
}

func TestScaleBasedOnAxisCapKeepFontSize(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 100, 44)
	n.TopLeft = geo.NewPoint(0, 0)
	fs := 16
	n.FontSize = &fs
	n.Label = &layoutgraph.Label{Text: "hub", Width: 40, Height: 18}
	g.AddNewNodeToContainer(nil, n)

	p1 := layoutgraph.NewNode(2, 80, 44)
	p2 := layoutgraph.NewNode(3, 80, 44)
	g.AddNewNodeToContainer(nil, p1)
	g.AddNewNodeToContainer(nil, p2)
	g.Connect(n, p1)
	g.Connect(n, p2)

	PrescaleWithCaps(g, map[layoutgraph.EntityID]AxisPrescale{
		n.ID: {Width: 160, Height: 88, KeepFontSize: true},
	})
	if n.Width != 160 || n.Height != 88 {
		t.Fatalf("got size %.0fx%.0f, want 160x88", n.Width, n.Height)
	}
	if *n.FontSize != 16 {
		t.Fatalf("KeepFontSize=true altered FontSize from 16 to %d", *n.FontSize)
	}
}

func TestOuterVisualMarginsDirectionsAndBorders(t *testing.T) {
	t.Parallel()

	// Bottom outside icon must reserve bottom clearance, not only top.
	nBotIcon := layoutgraph.NewNode(1, 100, 50)
	nBotIcon.TopLeft = geo.NewPoint(100, 100)
	nBotIcon.Icon = &layoutgraph.Icon{Position: label.OutsideBottomCenter}
	nBotIcon.Icon.FixPosition()
	top, _, bot, _ := nBotIcon.OuterVisualMargins()
	if bot <= 0 {
		t.Fatalf("OutsideBottomCenter icon gave bottom margin %.1f, want > 0", bot)
	}
	if top != 0 {
		t.Fatalf("OutsideBottomCenter icon unexpectedly gave top margin %.1f, want 0", top)
	}

	// Border-top label must reserve top clearance.
	nBorderTop := layoutgraph.NewNode(2, 100, 50)
	nBorderTop.TopLeft = geo.NewPoint(100, 100)
	nBorderTop.Label = &layoutgraph.Label{Text: "header", Width: 60, Height: 20, Position: label.BorderTopCenter}
	nBorderTop.Label.FixPosition()
	top, _, _, _ = nBorderTop.OuterVisualMargins()
	if top <= 0 {
		t.Fatalf("BorderTopCenter label gave top margin %.1f, want > 0", top)
	}

	// Person with explicit InsideMiddleCenter label must not trigger false bottom clearance.
	nPersonInside := layoutgraph.NewNode(3, 100, 80)
	nPersonInside.SetShape(shape.PERSON_TYPE)
	nPersonInside.TopLeft = geo.NewPoint(100, 100)
	nPersonInside.Label = &layoutgraph.Label{Text: "u", Width: 20, Height: 16, Position: label.InsideMiddleCenter}
	nPersonInside.Label.FixPosition()
	_, _, bot, _ = nPersonInside.OuterVisualMargins()
	if bot != 0 {
		t.Fatalf("Person with InsideMiddleCenter label gave bottom margin %.1f, want 0", bot)
	}
}

func TestElasticStretchCorridorsBridgesNearMissAndUsesMeasuredBounds(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 120, 44)
	a.TopLeft = geo.NewPoint(0, 100)
	b := layoutgraph.NewNode(2, 120, 44)
	b.TopLeft = geo.NewPoint(220, 118) // vertical overlap = 26px (< 40px tunnel floor)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)
	g.Connect(a, b)

	if !ElasticStretchCorridors(g, nil) {
		t.Fatalf("expected ElasticStretchCorridors to bridge 26px near-miss vertical overlap")
	}
	ov := min(a.TopLeft.Y+a.Height, b.TopLeft.Y+b.Height) - max(a.TopLeft.Y, b.TopLeft.Y)
	if ov < 44 {
		t.Fatalf("post-stretch vertical overlap = %.1f, want >= 44", ov)
	}

	// Already-prescaled node at its ElasticStretchBounds ceiling relative to measured
	// must not compound another 2.2x stretch.
	g2 := layoutgraph.NewGraph()
	origW, origH := 80.0, 40.0
	maxW, maxH := ElasticStretchBounds(origW, origH)
	measured := layoutgraph.NewGraph()
	mHub := layoutgraph.NewNode(1, origW, origH)
	measured.AddNewNodeToContainer(nil, mHub)

	hub := layoutgraph.NewNode(1, maxW, maxH)
	hub.TopLeft = geo.NewPoint(100, 100)
	g2.AddNewNodeToContainer(nil, hub)
	for i := 0; i < 4; i++ {
		p := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 60, 40)
		p.TopLeft = geo.NewPoint(400, float64(i*70))
		g2.AddNewNodeToContainer(nil, p)
		g2.Connect(hub, p)
	}
	ElasticStretchCorridors(g2, measured)
	if hub.Height > maxH+0.5 || hub.Width > maxW+0.5 {
		t.Fatalf("hub compounded past measured bounds: got %.0fx%.0f, max %.0fx%.0f", hub.Width, hub.Height, maxW, maxH)
	}
}

func TestElasticStretchCorridorsProtectsContainerPaddingCircleTitleAndLoops(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 300, 220)
	container.TopLeft = geo.NewPoint(0, 0)
	container.Label = &layoutgraph.Label{Text: "AWS VPC", Width: 90, Height: 24, Position: label.InsideTopCenter}
	container.Icon = &layoutgraph.Icon{Position: label.InsideTopLeft}
	g.AddNewNodeToContainer(nil, container)

	child := layoutgraph.NewNode(2, 120, 44)
	child.TopLeft = geo.NewPoint(90, 74)
	g.AddNewNodeToContainer(container, child)

	p1 := layoutgraph.NewNode(3, 100, 44)
	p1.TopLeft = geo.NewPoint(380, 58)
	p2 := layoutgraph.NewNode(4, 100, 44)
	p2.TopLeft = geo.NewPoint(380, 110)
	g.AddNewNodeToContainer(nil, p1)
	g.AddNewNodeToContainer(nil, p2)
	g.Connect(child, p1)
	g.Connect(child, p2)

	ElasticStretchCorridors(g, nil)
	padT, _, _, _ := g.ContainerInteriorPadding(container)
	if child.TopLeft.Y < container.TopLeft.Y+padT {
		t.Fatalf("child top %.1f invaded container interior top padding %.1f", child.TopLeft.Y, container.TopLeft.Y+padT)
	}

	// Circle container title inside InnerBox must not be invaded even though
	// circle containerPadding scales down.
	gCirc := layoutgraph.NewGraph()
	circ := layoutgraph.NewNode(20, 320, 320)
	circ.SetShape(shape.CIRCLE_TYPE)
	circ.TopLeft = geo.NewPoint(0, 0)
	circ.Label = &layoutgraph.Label{Text: "Cluster Ring", Width: 100, Height: 28, Position: label.InsideTopCenter}
	circ.Label.FixPosition()
	gCirc.AddNewNodeToContainer(nil, circ)

	decBoxes := ContainerInsideDecorationBoxes(circ)
	if len(decBoxes) == 0 {
		t.Fatalf("expected non-empty inside decoration box for circle title")
	}
	titleBottom := decBoxes[0].TopLeft.Y + decBoxes[0].Height
	cChild := layoutgraph.NewNode(21, 100, 44)
	cChild.TopLeft = geo.NewPoint(110, titleBottom+2)
	gCirc.AddNewNodeToContainer(circ, cChild)
	q1 := layoutgraph.NewNode(22, 80, 44)
	q1.TopLeft = geo.NewPoint(420, titleBottom-20)
	q2 := layoutgraph.NewNode(23, 80, 44)
	q2.TopLeft = geo.NewPoint(420, titleBottom+40)
	gCirc.AddNewNodeToContainer(nil, q1)
	gCirc.AddNewNodeToContainer(nil, q2)
	gCirc.Connect(cChild, q1)
	gCirc.Connect(cChild, q2)

	ElasticStretchCorridors(gCirc, nil)
	if cChild.TopLeft.Y < titleBottom-0.5 {
		t.Fatalf("child top %.1f invaded circle container title bottom %.1f", cChild.TopLeft.Y, titleBottom)
	}

	// Self-loop offsets must freeze expansion on sides carrying a loop.
	g2 := layoutgraph.NewGraph()
	loopNode := layoutgraph.NewNode(10, 100, 44)
	loopNode.TopLeft = geo.NewPoint(100, 100)
	loopNode.LoopOffsets = map[geo.Orientation]float64{geo.Top: 32, geo.Right: 32}
	r1 := layoutgraph.NewNode(11, 100, 44)
	r1.TopLeft = geo.NewPoint(320, 84)
	r2 := layoutgraph.NewNode(12, 100, 44)
	r2.TopLeft = geo.NewPoint(320, 120)
	g2.AddNewNodeToContainer(nil, loopNode)
	g2.AddNewNodeToContainer(nil, r1)
	g2.AddNewNodeToContainer(nil, r2)
	g2.Connect(loopNode, r1)
	g2.Connect(loopNode, r2)

	ElasticStretchCorridors(g2, nil)
	if loopNode.TopLeft.Y < 100 {
		t.Fatalf("loopNode expanded upward across top self-loop corridor: TopLeft.Y=%.1f", loopNode.TopLeft.Y)
	}
	if loopNode.TopLeft.X+loopNode.Width > 200 {
		t.Fatalf("loopNode expanded rightward across right self-loop corridor: right=%.1f", loopNode.TopLeft.X+loopNode.Width)
	}
}
