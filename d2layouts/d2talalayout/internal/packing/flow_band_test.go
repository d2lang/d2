package packing

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func newTestPackingGuard(t *testing.T) *limits.WorkGuard {
	t.Helper()
	g, err := limits.NewWorkGuard(t.Context(), "test", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func buildEdgelessWorkflowStage(dir geo.Orientation, localDir geo.Orientation, withParentEdge bool, childWidths []float64) (*layoutgraph.Graph, *layoutgraph.Node, []*layoutgraph.Node, []*layoutgraph.Graph) {
	master := layoutgraph.NewGraph()
	if dir != geo.NONE {
		master.Directions[nil] = dir
	}
	stage := layoutgraph.NewNode(1, 100, 100)
	stage.TopLeft = geo.NewPoint(0, 0)
	master.AddNewNodeToContainer(nil, stage)
	if localDir != geo.NONE {
		master.Directions[stage] = localDir
	}
	if withParentEdge {
		peer := layoutgraph.NewNode(2, 120, 66)
		peer.TopLeft = geo.NewPoint(0, 0)
		master.AddNewNodeToContainer(nil, peer)
		master.Connect(peer, stage).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	children := make([]*layoutgraph.Node, 0, len(childWidths))
	subgraphs := make([]*layoutgraph.Graph, 0, len(childWidths))
	for i, w := range childWidths {
		leaf := layoutgraph.NewNode(layoutgraph.EntityID(10+i), w, 66)
		leaf.TopLeft = geo.NewPoint(0, 0)
		master.AddNewNodeToContainer(stage, leaf)
		children = append(children, leaf)

		sg := layoutgraph.NewGraph()
		sg.CopyEntitiesFrom(master)
		sg.AddNodeUnchecked(leaf)
		subgraphs = append(subgraphs, sg)
	}
	return master, stage, children, subgraphs
}

func TestFlowBandPackingVerticalStagePairsHorizontally(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  geo.Orientation
	}{
		{"down", geo.Bottom},
		{"up", geo.Top},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master, stage, children, subgraphs := buildEdgelessWorkflowStage(tc.dir, geo.NONE, true, []float64{217, 153})
			if _, err := CombineSubgraphsInContainer(context.Background(), master, stage, subgraphs, nil); err != nil {
				t.Fatal(err)
			}
			a, b := children[0], children[1]
			if a.TopLeft.Y != b.TopLeft.Y {
				t.Fatalf("%s: expected 2-leaf vertical-flow stage children side-by-side, got a=%v b=%v", tc.name, a.TopLeft, b.TopLeft)
			}
			if !(a.TopLeft.X < b.TopLeft.X) {
				t.Fatalf("%s: expected declaration order a (%v) left of b (%v)", tc.name, a.TopLeft, b.TopLeft)
			}
		})
	}
}

func TestFlowBandPackingHorizontalStageStacksVertically(t *testing.T) {
	for _, tc := range []struct {
		name string
		dir  geo.Orientation
	}{
		{"right", geo.Right},
		{"left", geo.Left},
	} {
		t.Run(tc.name, func(t *testing.T) {
			widths := []float64{130, 130, 130, 130}
			master, stage, children, subgraphs := buildEdgelessWorkflowStage(tc.dir, geo.NONE, true, widths)
			frame, err := newPackingFrame(stage, master.Containers[stage], false, newTestPackingGuard(t))
			if err != nil {
				t.Fatal(err)
			}
			if frame.flowBand != flowBandVerticalStage {
				t.Fatalf("%s: expected flowBandVerticalStage, got %v", tc.name, frame.flowBand)
			}
			if _, err := CombineSubgraphsInContainer(context.Background(), master, stage, subgraphs, nil); err != nil {
				t.Fatal(err)
			}
			// 4 leaves under horizontal flow should stack vertically into 1 column (height > width).
			for i := 1; i < len(children); i++ {
				if children[i].TopLeft.X != children[0].TopLeft.X || !(children[i].TopLeft.Y > children[i-1].TopLeft.Y) {
					t.Fatalf("%s: expected 1-column vertical stack, got item %d=%v prev=%v", tc.name, i, children[i].TopLeft, children[i-1].TopLeft)
				}
			}
		})
	}
}

func TestFlowBandPackingVerticalStageElevenLeavesAlignedHorizontalRows(t *testing.T) {
	widths := []float64{130, 130, 155, 190, 111, 130, 198, 234, 204, 224, 140}
	master, stage, children, subgraphs := buildEdgelessWorkflowStage(geo.Bottom, geo.NONE, true, widths)
	if _, err := CombineSubgraphsInContainer(context.Background(), master, stage, subgraphs, nil); err != nil {
		t.Fatal(err)
	}
	rows := make(map[float64]int)
	for i, c := range children {
		rows[math.Round(c.TopLeft.Y)]++
		if i > 0 {
			prev := children[i-1]
			if c.TopLeft.Y < prev.TopLeft.Y-1 || (math.Abs(c.TopLeft.Y-prev.TopLeft.Y) <= 1 && c.TopLeft.X <= prev.TopLeft.X) {
				t.Fatalf("left-to-right reading order broken between item %d (%v) and %d (%v)", i-1, prev.TopLeft, i, c.TopLeft)
			}
		}
	}
	if len(rows) > 3 {
		t.Fatalf("expected compact horizontal stage band (<= 3 rows) for 11 leaves under direction: down, got %d rows", len(rows))
	}
}

func TestFlowBandPackingPreservesUndirectedDetachedAndIntermediateScopes(t *testing.T) {
	// Undirected diagram keeps default aspect scoring (stacks 2 wide leaves 1x2).
	masterUndir, stageUndir, kidsUndir, sgUndir := buildEdgelessWorkflowStage(geo.NONE, geo.NONE, true, []float64{217, 153})
	if _, err := CombineSubgraphsInContainer(context.Background(), masterUndir, stageUndir, sgUndir, nil); err != nil {
		t.Fatal(err)
	}
	if kidsUndir[0].TopLeft.Y == kidsUndir[1].TopLeft.Y {
		t.Fatalf("undirected container unexpectedly switched from default 1x2 packing to 2x1: a=%v b=%v", kidsUndir[0].TopLeft, kidsUndir[1].TopLeft)
	}

	// Detached stage container (no parent edges) keeps flowBandNone.
	masterDetached, stageDetached, _, _ := buildEdgelessWorkflowStage(geo.Bottom, geo.NONE, false, []float64{217, 153})
	frameDetached, err := newPackingFrame(stageDetached, masterDetached.Containers[stageDetached], false, newTestPackingGuard(t))
	if err != nil {
		t.Fatal(err)
	}
	if frameDetached.flowBand != flowBandNone {
		t.Fatalf("expected detached container (no external edges) to keep flowBandNone, got %v", frameDetached.flowBand)
	}

	// Self-loop-only container keeps flowBandNone.
	masterLoop, stageLoop, _, _ := buildEdgelessWorkflowStage(geo.Bottom, geo.NONE, false, []float64{217, 153})
	masterLoop.Connect(stageLoop, stageLoop).TargetArrowhead = layoutgraph.TriangleArrowhead
	frameLoop, err := newPackingFrame(stageLoop, masterLoop.Containers[stageLoop], false, newTestPackingGuard(t))
	if err != nil {
		t.Fatal(err)
	}
	if frameLoop.flowBand != flowBandNone {
		t.Fatalf("expected self-loop-only container to keep flowBandNone, got %v", frameLoop.flowBand)
	}

	// Intermediate undirected container must NOT bleed root direction into local stage.
	masterNested := layoutgraph.NewGraph()
	masterNested.Directions[nil] = geo.Right
	mid := layoutgraph.NewNode(1, 300, 300)
	mid.TopLeft = geo.NewPoint(0, 0)
	masterNested.AddNewNodeToContainer(nil, mid)
	peer := layoutgraph.NewNode(2, 100, 60)
	peer.TopLeft = geo.NewPoint(0, 0)
	masterNested.AddNewNodeToContainer(mid, peer)
	stageNested := layoutgraph.NewNode(3, 100, 100)
	stageNested.TopLeft = geo.NewPoint(0, 0)
	masterNested.AddNewNodeToContainer(mid, stageNested)
	for i, w := range []float64{217, 153} {
		leaf := layoutgraph.NewNode(layoutgraph.EntityID(10+i), w, 66)
		leaf.TopLeft = geo.NewPoint(0, 0)
		masterNested.AddNewNodeToContainer(stageNested, leaf)
	}
	masterNested.Connect(peer, stageNested).TargetArrowhead = layoutgraph.TriangleArrowhead
	frameNested, err := newPackingFrame(stageNested, masterNested.Containers[stageNested], false, newTestPackingGuard(t))
	if err != nil {
		t.Fatal(err)
	}
	if frameNested.flowBand != flowBandNone {
		t.Fatalf("expected undirected intermediate scope to block root direction bleed, got %v", frameNested.flowBand)
	}

	// Conflicting local direction suppresses ancestor flow-band override.
	masterLocal, stageLocal, _, _ := buildEdgelessWorkflowStage(geo.Bottom, geo.Right, true, []float64{217, 153})
	frameLocal, err := newPackingFrame(stageLocal, masterLocal.Containers[stageLocal], false, newTestPackingGuard(t))
	if err != nil {
		t.Fatal(err)
	}
	if frameLocal.flowBand != flowBandNone {
		t.Fatalf("expected local direction override to keep flowBandNone, got %v", frameLocal.flowBand)
	}

	// AspectRatio1 container (circle) suppresses flow-band override.
	masterCircle, stageCircle, _, _ := buildEdgelessWorkflowStage(geo.Bottom, geo.NONE, true, []float64{217, 153})
	stageCircle.SetShape(shape.CIRCLE_TYPE)
	frameCircle, err := newPackingFrame(stageCircle, masterCircle.Containers[stageCircle], false, newTestPackingGuard(t))
	if err != nil {
		t.Fatal(err)
	}
	if frameCircle.flowBand != flowBandNone {
		t.Fatalf("expected AspectRatio1 container to keep flowBandNone, got %v", frameCircle.flowBand)
	}

	// Authored DesiredWidth suppresses flow-band override.
	masterDesired, stageDesired, _, _ := buildEdgelessWorkflowStage(geo.Bottom, geo.NONE, true, []float64{217, 153})
	w := 340.0
	stageDesired.DesiredWidth = &w
	frameDesired, err := newPackingFrame(stageDesired, masterDesired.Containers[stageDesired], false, newTestPackingGuard(t))
	if err != nil {
		t.Fatal(err)
	}
	if frameDesired.flowBand != flowBandNone {
		t.Fatalf("expected DesiredWidth container to keep flowBandNone, got %v", frameDesired.flowBand)
	}
}
