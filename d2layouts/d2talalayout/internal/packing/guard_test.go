package packing

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestBinPackScorePreservesAreaAndHonorsDesiredAxes(t *testing.T) {
	guard, err := newWorkGuard(context.Background(), 1_000_000_000)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Area preservation: a compact 1x3 horizontal row (area 14,520, ar 3.33)
	// must beat a ragged 2+1 L-shape with an empty corner (area 21,280, ar 1.09).
	if row, lshape := footprintScore(220, 66), footprintScore(140, 152); !(row < lshape) {
		t.Fatalf("expected compact 1x3 row (%.1f) to beat ragged 2+1 L-shape (%.1f)", row, lshape)
	}
	// Extreme strips (e.g. 5.87:1) must still lose to compact balanced stacks.
	if stack, strip := footprintScore(439, 471), footprintScore(1091, 186); !(stack < strip) {
		t.Fatalf("expected balanced stack (%.1f) to beat extreme strip (%.1f)", stack, strip)
	}

	// 2. Authored single desired axis: prefer utilizing the requested axis over wrapping.
	desiredWidth := 300.
	rootW := layoutgraph.NewNode(10, 1, 1)
	rootW.DesiredWidth = &desiredWidth
	frameW, err := newPackingFrame(rootW, nil, true, guard)
	if err != nil {
		t.Fatal(err)
	}
	_, oneRow := frameW.scoreDimensions(220, 60)
	_, twoRows := frameW.scoreDimensions(140, 140)
	if !(oneRow < twoRows) {
		t.Fatalf("desired width: one row (%.1f) should beat two rows (%.1f)", oneRow, twoRows)
	}

	desiredHeight := 250.
	rootH := layoutgraph.NewNode(11, 1, 1)
	rootH.DesiredHeight = &desiredHeight
	frameH, err := newPackingFrame(rootH, nil, true, guard)
	if err != nil {
		t.Fatal(err)
	}
	_, oneCol := frameH.scoreDimensions(60, 220)
	_, twoCols := frameH.scoreDimensions(140, 140)
	if !(oneCol < twoCols) {
		t.Fatalf("desired height: one column (%.1f) should beat two columns (%.1f)", oneCol, twoCols)
	}
}

func TestPackingScoreOrdersCollisionAndFrameCosts(t *testing.T) {
	// Compactness grows quadratically with coordinates and cannot serve as a
	// safe multiplier for a collision or for overflow on a feasible frame.
	withCollision := packingScore{decorationBodyOverlaps: 1, footprint: 10}
	clear := packingScore{excessArea: 1e19, footprint: 1e20}
	withinFrame := packingScore{footprint: 1e25}
	if clear.compare(withCollision) >= 0 || withinFrame.compare(clear) >= 0 {
		t.Fatalf("packing scores did not prioritize readability and frame fit")
	}
}

func TestPackingFrameScoreMatchesDimensionsAndRespectsGuard(t *testing.T) {
	n1 := layoutgraph.NewNode(1, 80, 20)
	n1.TopLeft = geo.NewPoint(0, 0)
	n2 := layoutgraph.NewNode(2, 20, 30)
	n2.TopLeft = geo.NewPoint(90, 40)
	nodes := layoutgraph.Nodes{n1, n2}

	desiredW := 300.0
	desiredH := 250.0
	nanVal := math.NaN()
	negVal := -10.0

	rootW := layoutgraph.NewNode(10, 1, 1)
	rootW.DesiredWidth = &desiredW
	rootH := layoutgraph.NewNode(11, 1, 1)
	rootH.DesiredHeight = &desiredH
	rootNaN := layoutgraph.NewNode(12, 1, 1)
	rootNaN.DesiredWidth = &nanVal
	rootNaN.DesiredHeight = &negVal

	for _, tc := range []struct {
		name string
		root *layoutgraph.Node
	}{
		{name: "no desired axis"},
		{name: "desired width", root: rootW},
		{name: "desired height", root: rootH},
		{name: "non-finite or negative desired ignored", root: rootNaN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard, err := newWorkGuard(context.Background(), 1_000_000_000)
			if err != nil {
				t.Fatal(err)
			}
			frame, err := newPackingFrame(tc.root, nodes, true, guard)
			if err != nil {
				t.Fatal(err)
			}
			got, err := frame.score(nodes, guard)
			if err != nil {
				t.Fatal(err)
			}
			if !got.usable() {
				t.Fatalf("score was not usable: %+v", got)
			}
			wantEx, wantFp := frame.scoreDimensions(110, 70)
			if got.excessArea != wantEx || got.footprint != wantFp {
				t.Fatalf("frame.score = %+v, want excess=%v footprint=%v", got, wantEx, wantFp)
			}
		})
	}

	// Exhausting WorkGuard during frame.score must return a cancellation/limit error.
	tightGuard, err := newWorkGuard(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	okGuard, err := newWorkGuard(context.Background(), 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := newPackingFrame(nil, nodes, true, okGuard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := frame.score(nodes, tightGuard); err == nil {
		t.Fatal("expected frame.score to fail when work guard budget is exhausted")
	}
}
