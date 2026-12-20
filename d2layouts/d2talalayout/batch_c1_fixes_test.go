package d2talalayout

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

func TestFinishSelectedLayoutIncludesNestedAnchorCrossingsInPenalty(t *testing.T) {
	ctx := context.Background()

	g := layoutgraph.NewGraph()
	g.CellSize = 40

	browser := layoutgraph.NewNode(1, 400, 180)
	browser.TopLeft = geo.NewPoint(0, 0)
	browser.RigidSize = true
	g.AddNewNodeToContainer(nil, browser)

	worker := layoutgraph.NewNode(2, 300, 160)
	worker.TopLeft = geo.NewPoint(-40, 260)
	worker.RigidSize = true
	g.AddNewNodeToContainer(nil, worker)

	owner := layoutgraph.NewNode(3, 100, 80)
	owner.TopLeft = geo.NewPoint(300, 260)
	g.AddNewNodeToContainer(nil, owner)

	e1 := g.Connect(owner, browser)
	e1.ID = 101
	e1.IsNestedProxy = true
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e1.ToAnchor = layoutgraph.NestedAnchor{
		ID: "browser.page", X: 20, Y: 50, Width: 140, Height: 80, Valid: true,
	}
	e1.Points = []*geo.Point{geo.NewPoint(350, 260), geo.NewPoint(350, 180)}

	e2 := g.Connect(browser, worker)
	e2.ID = 102
	e2.IsNestedProxy = true
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2.FromAnchor = layoutgraph.NestedAnchor{
		ID: "browser.store", X: 240, Y: 50, Width: 140, Height: 80, Valid: true,
	}
	e2.ToAnchor = layoutgraph.NestedAnchor{
		ID: "worker.api", X: 20, Y: 40, Width: 120, Height: 80, Valid: true,
	}
	e2.Points = []*geo.Point{geo.NewPoint(110, 180), geo.NewPoint(110, 260)}

	anchorCrossings, err := placementcost.NestedAnchorCrossings(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if anchorCrossings != 1 {
		t.Fatalf("expected 1 nested anchor crossing, got %d", anchorCrossings)
	}

	evalScore, err := quality.Evaluate(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	d2g := d2graph.NewGraph()
	best := seedResult{graph: g}
	got, err := finishSelectedLayout(ctx, d2g, seedInput{graph: g}, best, false)
	if err != nil {
		t.Fatal(err)
	}
	if !got.has(seedHasMetrics) {
		t.Fatalf("expected finishSelectedLayout to populate metrics")
	}
	wantPenalty := evalScore.Penalty + float64(anchorCrossings)
	if math.Abs(got.score.penalty-wantPenalty) > 1e-9 {
		t.Fatalf("finishSelectedLayout penalty = %.4f, want %.4f (eval=%.4f + anchorCrossings=%d)",
			got.score.penalty, wantPenalty, evalScore.Penalty, anchorCrossings)
	}
}

func TestResizeSamplePlanShiftsDescendantsOfClampedSwitchingContainer(t *testing.T) {
	makeBoard := func(parentBox, subBox, grandBox geo.Box) (*d2graph.Graph, map[string]*d2graph.Object) {
		g := d2graph.NewGraph()
		parent := &d2graph.Object{ID: "p", Parent: g.Root, Box: parentBox.Copy()}
		sub := &d2graph.Object{ID: "sub", Parent: parent, Box: subBox.Copy()}
		grand := &d2graph.Object{ID: "g", Parent: sub, Box: grandBox.Copy()}

		g.Root.ChildrenArray = []*d2graph.Object{parent}
		parent.ChildrenArray = []*d2graph.Object{sub}
		sub.ChildrenArray = []*d2graph.Object{grand}
		g.Objects = []*d2graph.Object{parent, sub, grand}

		byID := map[string]*d2graph.Object{
			parent.AbsID(): parent,
			sub.AbsID():    sub,
			grand.AbsID():  grand,
		}
		return g, byID
	}

	// First board: wide parent with switching sub-container far right (x=300..400) and grandchild inside (x=320..360).
	_, first := makeBoard(
		geo.Box{TopLeft: geo.NewPoint(0, 0), Width: 450, Height: 200},
		geo.Box{TopLeft: geo.NewPoint(300, 40), Width: 100, Height: 100},
		geo.Box{TopLeft: geo.NewPoint(320, 60), Width: 40, Height: 40},
	)
	// Last board: smaller parent (width=200), sub-container on left.
	_, last := makeBoard(
		geo.Box{TopLeft: geo.NewPoint(0, 0), Width: 200, Height: 200},
		geo.Box{TopLeft: geo.NewPoint(20, 40), Width: 100, Height: 100},
		geo.Box{TopLeft: geo.NewPoint(40, 60), Width: 40, Height: 40},
	)
	sample, sampleByID := makeBoard(
		geo.Box{TopLeft: geo.NewPoint(0, 0), Width: 200, Height: 200},
		geo.Box{TopLeft: geo.NewPoint(300, 40), Width: 100, Height: 100},
		geo.Box{TopLeft: geo.NewPoint(320, 60), Width: 40, Height: 40},
	)

	// At t=0.5, index=2, count=6: u=0 (before cut=3), window [0.4, 0.6] gives alpha=0,
	// parent has shrunk halfway (width ~325) so sub at x=300..400 is clamped leftward.
	switching := map[string]resizeSwitch{
		"p.sub": {from: 0.4, to: 0.6},
	}
	plan := resizeSamplePlan(sample, first, last, switching, 0.5, 2, 6)

	parentBox := plan[sampleByID["p"]]
	subBox := plan[sampleByID["p.sub"]]
	grandBox := plan[sampleByID["p.sub.g"]]

	if subBox.TopLeft.X >= 300 {
		t.Fatalf("expected switching container to be clamped leftward inside parent (width=%.1f), got sub.X=%.1f",
			parentBox.Width, subBox.TopLeft.X)
	}
	wantGrandX := subBox.TopLeft.X + 20
	wantGrandY := subBox.TopLeft.Y + 20
	if math.Abs(grandBox.TopLeft.X-wantGrandX) > 1e-6 || math.Abs(grandBox.TopLeft.Y-wantGrandY) > 1e-6 {
		t.Fatalf("grandchild not shifted with clamped switching container: got (%.1f, %.1f), want (%.1f, %.1f) (sub at %.1f, %.1f)",
			grandBox.TopLeft.X, grandBox.TopLeft.Y, wantGrandX, wantGrandY, subBox.TopLeft.X, subBox.TopLeft.Y)
	}
}
