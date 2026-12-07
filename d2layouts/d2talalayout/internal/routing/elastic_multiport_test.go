package routing

import (
	"math"
	"sort"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestElasticMultiPortsContextGatedAndSpaced(t *testing.T) {
	t.Parallel()

	buildGraph := func(kind string, w, h float64) (*layoutgraph.Graph, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		hub := layoutgraph.NewNode(1, w, h)
		hub.SetShape(kind)
		hub.TopLeft = geo.NewPoint(100, 100)
		g.AddNewNodeToContainer(nil, hub)
		for i := 0; i < 4; i++ {
			peer := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 80, 44)
			peer.TopLeft = geo.NewPoint(float64(i*100), 320)
			g.AddNewNodeToContainer(nil, peer)
			g.Connect(hub, peer)
		}
		return g, hub
	}

	// Default context must remain at the standard 12 snap points (3 per side).
	gDefault, hubDefault := buildGraph(shape.SQUARE_TYPE, 200, 140)
	guardDefault, err := newOVGBuildGuard(t.Context(), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	ovgDefault := NewOVG(gDefault.Nodes)
	if err := ovgDefault.addPorts(gDefault, guardDefault); err != nil {
		t.Fatal(err)
	}
	if got := len(ovgDefault.Ports[hubDefault]); got != 12 {
		t.Fatalf("default context port count = %d, want 12", got)
	}

	// 128px wide rectangle must add outer ports while keeping >= 16px pixel spacing
	// between every adjacent port on the face (never 8px crowded ports).
	g128, hub128 := buildGraph(shape.SQUARE_TYPE, 128, 128)
	guard128, err := newOVGBuildGuard(WithElasticMultiPorts(t.Context()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	ovg128 := NewOVG(g128.Nodes)
	if err := ovg128.addPorts(g128, guard128); err != nil {
		t.Fatal(err)
	}
	var topXs []float64
	for _, p := range ovg128.Ports[hub128] {
		if p.Point.Y == hub128.TopLeft.Y {
			topXs = append(topXs, p.Point.X)
		}
	}
	sort.Float64s(topXs)
	if len(topXs) <= 3 {
		t.Fatalf("expected > 3 top ports on 128px rectangle, got %v", topXs)
	}
	for i := 1; i < len(topXs); i++ {
		if gap := topXs[i] - topXs[i-1]; gap < 16.0 {
			t.Fatalf("crowded ports on 128px rectangle top face: %v (gap %.1f < 16px)", topXs, gap)
		}
	}

	// Package: skip top tab AND skip right-face notch above topHeight.
	gPkg, hubPkg := buildGraph(shape.PACKAGE_TYPE, 200, 200)
	guardPkg, err := newOVGBuildGuard(WithElasticMultiPorts(t.Context()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	ovgPkg := NewOVG(gPkg.Nodes)
	if err := ovgPkg.addPorts(gPkg, guardPkg); err != nil {
		t.Fatal(err)
	}
	topH := math.Min(55.0, 0.2*hubPkg.Height)
	topPorts := 0
	bottomPorts := 0
	for _, p := range ovgPkg.Ports[hubPkg] {
		if p.Point.Y == hubPkg.TopLeft.Y {
			topPorts++
		}
		if p.Point.Y == hubPkg.TopLeft.Y+hubPkg.Height {
			bottomPorts++
		}
		if p.Point.X == hubPkg.TopLeft.X+hubPkg.Width && p.Point.Y < hubPkg.TopLeft.Y+topH {
			t.Fatalf("Package right port placed in empty tab notch at y=%.1f (topH=%.1f)", p.Point.Y-hubPkg.TopLeft.Y, topH)
		}
	}
	if topPorts > 3 {
		t.Fatalf("Package top tab received %d ports, want <= 3", topPorts)
	}
	if bottomPorts <= 3 {
		t.Fatalf("Package bottom face received %d ports, want > 3", bottomPorts)
	}

	// Document: no extra bottom ports and no right ports below the 0.80*H wave shoulder.
	gDoc, hubDoc := buildGraph(shape.DOCUMENT_TYPE, 200, 180)
	guardDoc, err := newOVGBuildGuard(WithElasticMultiPorts(t.Context()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	ovgDoc := NewOVG(gDoc.Nodes)
	if err := ovgDoc.addPorts(gDoc, guardDoc); err != nil {
		t.Fatal(err)
	}
	for _, p := range ovgDoc.Ports[hubDoc] {
		if p.Point.X == hubDoc.TopLeft.X+hubDoc.Width && p.Point.Y > hubDoc.TopLeft.Y+0.80*hubDoc.Height+1 {
			t.Fatalf("Document right port placed below wave shoulder: y=%.1f > %.1f", p.Point.Y-hubDoc.TopLeft.Y, 0.80*hubDoc.Height)
		}
	}

	// StoredData & Step: no extra left/right ports on curved/chevron sides.
	for _, kind := range []string{shape.STORED_DATA_TYPE, shape.STEP_TYPE} {
		gS, hubS := buildGraph(kind, 220, 180)
		guardS, err := newOVGBuildGuard(WithElasticMultiPorts(t.Context()), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		ovgS := NewOVG(gS.Nodes)
		if err := ovgS.addPorts(gS, guardS); err != nil {
			t.Fatal(err)
		}
		leftExtra, rightExtra := 0, 0
		for _, p := range ovgS.Ports[hubS] {
			if p.Point.X == hubS.TopLeft.X {
				leftExtra++
			}
			if p.Point.X == hubS.TopLeft.X+hubS.Width {
				rightExtra++
			}
		}
		if leftExtra > 3 || rightExtra > 3 {
			t.Fatalf("%s received extra side ports on non-flat face (left=%d right=%d)", kind, leftExtra, rightExtra)
		}
	}

	// Ineligible shapes must return false from IsElasticMultiPortCandidate.
	for _, kind := range []string{shape.CLOUD_TYPE, shape.CIRCLE_TYPE, shape.DIAMOND_TYPE, shape.REAL_SQUARE_TYPE, shape.TABLE_TYPE} {
		gBad, hubBad := buildGraph(kind, 220, 220)
		if IsElasticMultiPortCandidate(gBad, hubBad) {
			t.Fatalf("IsElasticMultiPortCandidate(%q) = true, want false", kind)
		}
	}

	// 3D, Multiple, and Invisible nodes must also be skipped (3D bevel mismatch).
	for _, mod := range []struct {
		name string
		fn   func(*layoutgraph.Node)
	}{
		{"3D", func(n *layoutgraph.Node) { n.Is3D = true }},
		{"Multiple", func(n *layoutgraph.Node) { n.IsMultiple = true }},
		{"Invisible", func(n *layoutgraph.Node) { n.IsInvisible = true }},
	} {
		gMod, hubMod := buildGraph(shape.SQUARE_TYPE, 200, 140)
		mod.fn(hubMod)
		if IsElasticMultiPortCandidate(gMod, hubMod) {
			t.Fatalf("IsElasticMultiPortCandidate(%s) = true, want false", mod.name)
		}
	}

	// Tree, tree sentinel, and hierarchy nodes must be skipped even when WithElasticMultiPorts is active.
	gTree, hubTree := buildGraph(shape.SQUARE_TYPE, 200, 140)
	gTree.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{hubTree: {}}
	if IsElasticMultiPortCandidate(gTree, hubTree) {
		t.Fatalf("IsElasticMultiPortCandidate(tree node) = true, want false")
	}
	gSent, hubSent := buildGraph(shape.SQUARE_TYPE, 200, 140)
	gSent.Trees = map[*layoutgraph.Node][]*layoutgraph.Tree{hubSent: {{}}}
	if IsElasticMultiPortCandidate(gSent, hubSent) {
		t.Fatalf("IsElasticMultiPortCandidate(tree sentinel) = true, want false")
	}
	gHier, hubHier := buildGraph(shape.SQUARE_TYPE, 200, 140)
	hubHier.Hierarchy = layoutgraph.NewHierarchy()
	if IsElasticMultiPortCandidate(gHier, hubHier) {
		t.Fatalf("IsElasticMultiPortCandidate(hierarchy node) = true, want false")
	}
}
