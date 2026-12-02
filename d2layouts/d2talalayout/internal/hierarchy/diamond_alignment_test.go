package hierarchy

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/internal/testlog"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func makePlacementNode(id layoutgraph.EntityID, w, h float64, shapeType string, level, rank int, isDummy bool) *placementNode {
	gn := layoutgraph.NewNode(id, w, h)
	if shapeType != "" {
		gn.SetShape(shapeType)
	}
	gn.TopLeft = geo.NewPoint(0, 0)
	return &placementNode{
		graphNode: gn,
		level:     level,
		rank:      rank,
		isDummy:   isDummy,
		aboves:    make(map[*placementNode]struct{}),
		belows:    make(map[*placementNode]struct{}),
	}
}

func linkPlacement(parent, child *placementNode) {
	parent.belows[child] = struct{}{}
	child.aboves[parent] = struct{}{}
}

func TestAlignHierarchyAlignsDiamondSpineAndBackEdgeParent(t *testing.T) {
	ctx := log.With(context.Background(), testlog.New(t))

	// Level 0: Start (with back-edge dummy on level 1 from side branch)
	// Level 1: Auth (diamond), backDummy (dummy)
	// Level 2: Spine1 (deeper continuation), SideLeaf (short branch)
	// Level 3: Spine2 (diamond)
	// Level 4: Spine3 (deep continuation), SideLeaf2 (short branch)
	start := makePlacementNode(1, 120, 60, shape.OVAL_TYPE, 0, 0, false)
	auth := makePlacementNode(2, 200, 90, shape.DIAMOND_TYPE, 1, 0, false)
	backDummy := makePlacementNode(3, 1, 1, "", 1, 1, true)
	spine1 := makePlacementNode(4, 120, 60, "", 2, 0, false)
	sideLeaf := makePlacementNode(5, 120, 60, "", 2, 1, false)
	spine2 := makePlacementNode(6, 200, 90, shape.DIAMOND_TYPE, 3, 0, false)
	spine3 := makePlacementNode(7, 140, 60, "", 4, 0, false)
	sideLeaf2 := makePlacementNode(8, 140, 60, "", 4, 1, false)
	spine4 := makePlacementNode(9, 140, 60, "", 5, 0, false)

	linkPlacement(start, auth)
	linkPlacement(start, backDummy)
	linkPlacement(backDummy, sideLeaf)
	linkPlacement(auth, spine1)
	linkPlacement(auth, sideLeaf)
	linkPlacement(spine1, spine2)
	linkPlacement(spine2, spine3)
	linkPlacement(spine2, sideLeaf2)
	linkPlacement(spine3, spine4)

	byLevel := map[int][]*placementNode{
		0: {start},
		1: {auth, backDummy},
		2: {spine1, sideLeaf},
		3: {spine2},
		4: {spine3, sideLeaf2},
		5: {spine4},
	}

	if err := (Placement{DirectedMode: true}).alignHierarchy(ctx, byLevel); err != nil {
		t.Fatalf("alignHierarchy: %v", err)
	}

	centerX := func(pn *placementNode) float64 {
		return pn.graphNode.TopLeft.X + pn.graphNode.Width/2
	}
	wantCX := centerX(auth)
	for _, item := range []struct {
		name string
		pn   *placementNode
	}{
		{"start", start},
		{"spine1", spine1},
		{"spine2", spine2},
		{"spine3", spine3},
		{"spine4", spine4},
	} {
		if diff := math.Abs(centerX(item.pn) - wantCX); diff > 1.0 {
			t.Fatalf("%s center X = %.1f, want aligned with auth (%.1f)", item.name, centerX(item.pn), wantCX)
		}
	}
}

func TestAlignHierarchySymmetricDiamondForkClearsCorners(t *testing.T) {
	ctx := log.With(context.Background(), testlog.New(t))

	start := makePlacementNode(1, 100, 60, shape.OVAL_TYPE, 0, 0, false)
	check := makePlacementNode(2, 220, 90, shape.DIAMOND_TYPE, 1, 0, false)
	left := makePlacementNode(3, 120, 60, "", 2, 0, false)
	right := makePlacementNode(4, 120, 60, "", 2, 1, false)
	finish := makePlacementNode(5, 100, 60, shape.OVAL_TYPE, 3, 0, false)

	linkPlacement(start, check)
	linkPlacement(check, left)
	linkPlacement(check, right)
	linkPlacement(left, finish)
	linkPlacement(right, finish)

	byLevel := map[int][]*placementNode{
		0: {start},
		1: {check},
		2: {left, right},
		3: {finish},
	}

	if err := (Placement{DirectedMode: true}).alignHierarchy(ctx, byLevel); err != nil {
		t.Fatalf("alignHierarchy: %v", err)
	}

	dLeft := check.graphNode.TopLeft.X
	dRight := dLeft + check.graphNode.Width
	leftCX := left.graphNode.TopLeft.X + left.graphNode.Width/2
	rightCX := right.graphNode.TopLeft.X + right.graphNode.Width/2
	dCX := dLeft + check.graphNode.Width/2

	// Diamond must stay centered between equal-depth children.
	if diff := math.Abs(dCX - (leftCX+rightCX)/2); diff > 1.0 {
		t.Fatalf("diamond center %.1f not centered between children (%.1f, %.1f)", dCX, leftCX, rightCX)
	}
	// Each child's center must clear the diamond's lateral corners by at least MinPortClearance.
	if dLeft-leftCX < layoutgraph.MinPortClearance-1 {
		t.Fatalf("left child center %.1f too close to diamond left corner %.1f (want >= %.0fpx clearance)", leftCX, dLeft, layoutgraph.MinPortClearance)
	}
	if rightCX-dRight < layoutgraph.MinPortClearance-1 {
		t.Fatalf("right child center %.1f too close to diamond right corner %.1f (want >= %.0fpx clearance)", rightCX, dRight, layoutgraph.MinPortClearance)
	}
}
