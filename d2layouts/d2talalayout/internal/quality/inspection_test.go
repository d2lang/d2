package quality

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestInspectFindsRepairTriggersWithoutChangingLegacyScore(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := g.AddNode(layoutgraph.NewNode(1, 20, 20))
	a.TopLeft = geo.NewPoint(0, 0)
	b := g.AddNode(layoutgraph.NewNode(2, 20, 20))
	b.TopLeft = geo.NewPoint(100, 0)
	obstacle := g.AddNode(layoutgraph.NewNode(3, 20, 20))
	obstacle.TopLeft = geo.NewPoint(50, 30)
	for range 2 {
		edge := g.Connect(a, b)
		edge.TargetArrowhead = layoutgraph.TriangleArrowhead
		edge.Points = []*geo.Point{geo.NewPoint(10, 20), geo.NewPoint(10, 40), geo.NewPoint(110, 40), geo.NewPoint(110, 20)}
		edge.Label = &layoutgraph.Label{Text: "relationship", Position: label.UnlockedMiddle, Width: 40, Height: 10}
		edge.LabelPercentage = 0.5
	}
	before, err := Evaluate(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := Inspect(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.HiddenTerminals != 1 || metrics.RouteObstructions == 0 || metrics.TextOcclusions == 0 || metrics.Detour <= 0 || metrics.RouteLength <= 0 {
		t.Fatalf("inspection missed repair triggers: %+v", metrics)
	}
	after, err := Evaluate(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	penalty, area, err := EvaluateWithArea(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	if before != after || after.Penalty != penalty || after.Area != area {
		t.Fatalf("diagnostic inspection changed the original score: before=%+v after=%+v penalty=%v area=%v", before, after, penalty, area)
	}
}

func TestScoreRetainsOriginalExactPenaltyAreaOrdering(t *testing.T) {
	for _, test := range []struct {
		a, b Score
		want int
	}{
		{Score{Penalty: 1, Area: 100}, Score{Penalty: 2, Area: 1}, -1},
		{Score{Penalty: 1, Area: 100, Skew: .8}, Score{Penalty: 1, Area: 101}, 1},
		{Score{Penalty: 1, Area: 10}, Score{Penalty: math.Nextafter(1, 2), Area: 1}, -1},
		{Score{Penalty: 1, Area: 10}, Score{Penalty: 1, Area: 20}, -1},
		{Score{Penalty: math.NaN(), Area: 10}, Score{Penalty: math.Inf(1), Area: 20}, -1},
		{Score{Penalty: 1, Area: -1}, Score{Penalty: 1, Area: 20}, 1},
		{Score{Penalty: 1, Area: 100}, Score{Penalty: math.NaN(), Area: 1}, -1},
		{Score{Penalty: math.Inf(1), Area: 1}, Score{Penalty: 1, Area: 100}, 1},
		{Score{Penalty: 1, Area: 10}, Score{Penalty: 1, Area: math.NaN()}, -1},
		{Score{Penalty: 1, Area: math.Inf(1)}, Score{Penalty: 1, Area: 10}, 1},
		{Score{Penalty: math.NaN(), Area: math.Inf(1)}, Score{Penalty: math.Inf(1), Area: math.NaN()}, 0},
	} {
		if got := test.a.Compare(test.b); got != test.want {
			t.Fatalf("%+v compared with %+v = %v, want %v", test.a, test.b, got, test.want)
		}
	}
}

func TestInspectRejectsCancellationBeforeWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Inspect(ctx, layoutgraph.NewGraph()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
}

func TestInteriorCrossingsDistinguishForksFromThroughCrossings(t *testing.T) {
	a, b := geo.NewPoint(0, 0), geo.NewPoint(10, 0)
	for _, tc := range []struct {
		name     string
		c, d     *geo.Point
		interior bool
	}{
		{"crossing", geo.NewPoint(5, -10), geo.NewPoint(5, 10), true},
		{"diagonal crossing", geo.NewPoint(1, -3), geo.NewPoint(9, 3), true},
		{"fork", geo.NewPoint(0, -10), geo.NewPoint(0, 10), false},
		{"shared end", geo.NewPoint(10, 0), geo.NewPoint(10, 10), false},
		{"collinear overlap", geo.NewPoint(5, 0), geo.NewPoint(15, 0), false},
		{"disjoint", geo.NewPoint(25, -10), geo.NewPoint(25, 10), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, forward := classifyCrossing(a, b, tc.c, tc.d)
			_, reverse := classifyCrossing(tc.d, tc.c, b, a)
			if forward != tc.interior || reverse != tc.interior {
				t.Fatalf("segment interior intersection in forward/reversed order = %t/%t, want %t", forward, reverse, tc.interior)
			}
		})
	}
}

func TestInspectCountsNonRectangularShapeInnerBoxOcclusions(t *testing.T) {
	// 1. Edge label intruding into a Cylinder's vertical barrel (GetInnerBox)
	// must increment TextOcclusions.
	gHit := layoutgraph.NewGraph()
	src := gHit.AddNode(layoutgraph.NewNode(1, 100, 60))
	src.TopLeft = geo.NewPoint(0, 70)
	cyl := gHit.AddNode(layoutgraph.NewNode(2, 140, 140))
	cyl.TopLeft = geo.NewPoint(160, 0)
	cyl.SetShape(shape.CYLINDER_TYPE)
	edge := gHit.Connect(src, cyl)
	edge.Points = []*geo.Point{geo.NewPoint(100, 90), geo.NewPoint(160, 90)}
	// Midpoint is (130, 90); a 100px-wide label spans x=[80, 180], cutting 20px
	// deep into cyl.GetInnerBox() (x=[160,300], y=[48,116]).
	edge.Label = &layoutgraph.Label{Text: "Create position", Position: label.UnlockedMiddle, Width: 100, Height: 20}
	edge.LabelPercentage = 0.5
	mHit, err := Inspect(t.Context(), gHit)
	if err != nil {
		t.Fatal(err)
	}
	if mHit.TextOcclusions == 0 {
		t.Fatalf("expected cylinder inner-box label overlap to increment TextOcclusions, got %+v", mHit)
	}

	// 2. Edge label sitting in the empty corner outside a Diamond's inner box
	// (inside its outer bounding box, clear of GetInnerBox) must not falsely
	// increment TextOcclusions.
	gMiss := layoutgraph.NewGraph()
	s2 := gMiss.AddNode(layoutgraph.NewNode(10, 60, 40))
	s2.TopLeft = geo.NewPoint(0, 0)
	dia := gMiss.AddNode(layoutgraph.NewNode(11, 160, 160))
	dia.TopLeft = geo.NewPoint(100, 0)
	dia.SetShape(shape.DIAMOND_TYPE)
	// Diamond GetInnerBox is centered at [140,220] x [40,120]; place a small
	// label strictly inside the empty top-left corner [102,122] x [2,16].
	e2 := gMiss.Connect(s2, dia)
	e2.Points = []*geo.Point{geo.NewPoint(60, 9), geo.NewPoint(164, 9)}
	e2.Label = &layoutgraph.Label{Text: "ok", Position: label.UnlockedMiddle, Width: 20, Height: 14}
	e2.LabelPercentage = 0.5
	mMiss, err := Inspect(t.Context(), gMiss)
	if err != nil {
		t.Fatal(err)
	}
	if mMiss.TextOcclusions != 0 {
		t.Fatalf("label in empty diamond corner outside GetInnerBox falsely incremented TextOcclusions: %+v", mMiss)
	}

	// 3. Child label inside a non-rectangular container's inner box must not
	// false-positive against its own enclosing ancestor.
	gNested := layoutgraph.NewGraph()
	cloud := gNested.AddNode(layoutgraph.NewNode(20, 300, 300))
	cloud.TopLeft = geo.NewPoint(0, 0)
	cloud.SetShape(shape.CIRCLE_TYPE)
	cloud.SetContainer(true)
	cloud.Label = &layoutgraph.Label{Text: "Cluster", Position: label.InsideTopCenter, Width: 50, Height: 16}
	child := layoutgraph.NewNode(21, 80, 40)
	child.TopLeft = geo.NewPoint(110, 130)
	child.Label = &layoutgraph.Label{Text: "Node", Position: label.InsideMiddleCenter, Width: 40, Height: 16}
	gNested.AddNewNodeToContainer(cloud, child)
	mNested, err := Inspect(t.Context(), gNested)
	if err != nil {
		t.Fatal(err)
	}
	if mNested.TextOcclusions != 0 {
		t.Fatalf("child label inside circle container falsely incremented TextOcclusions: %+v", mNested)
	}

	// 4. InspectLoopClearance increments LoopConflicts when a loop label hits a
	// non-rectangular shape's GetInnerBox, but keeps LoopConflicts == 0 (while
	// still recording the bounding-box veto pair) when only an empty corner is touched.
	gLoopHit := layoutgraph.NewGraph()
	loopCyl := gLoopHit.AddNode(layoutgraph.NewNode(30, 140, 140))
	loopCyl.TopLeft = geo.NewPoint(160, 0)
	loopCyl.SetShape(shape.CYLINDER_TYPE)
	leHit := gLoopHit.Connect(loopCyl, loopCyl)
	leHit.Points = []*geo.Point{geo.NewPoint(160, 90), geo.NewPoint(130, 90), geo.NewPoint(160, 90)}
	leHit.Label = &layoutgraph.Label{Text: "retry", Position: label.UnlockedMiddle, Width: 100, Height: 20}
	leHit.LabelPercentage = 0.5
	issuesHit, err := InspectLoopClearance(t.Context(), gLoopHit)
	if err != nil {
		t.Fatal(err)
	}
	if issuesHit.LoopConflicts == 0 {
		t.Fatalf("expected InspectLoopClearance to count LoopConflicts for cylinder GetInnerBox hit, got %+v", issuesHit)
	}

	gLoopMiss := layoutgraph.NewGraph()
	loopDia := gLoopMiss.AddNode(layoutgraph.NewNode(31, 160, 160))
	loopDia.TopLeft = geo.NewPoint(100, 0)
	loopDia.SetShape(shape.DIAMOND_TYPE)
	leMiss := gLoopMiss.Connect(loopDia, loopDia)
	leMiss.Points = []*geo.Point{geo.NewPoint(100, 9), geo.NewPoint(124, 9), geo.NewPoint(100, 9)}
	leMiss.Label = &layoutgraph.Label{Text: "ok", Position: label.UnlockedMiddle, Width: 20, Height: 14}
	leMiss.LabelPercentage = 0.5
	issuesMiss, err := InspectLoopClearance(t.Context(), gLoopMiss)
	if err != nil {
		t.Fatal(err)
	}
	if issuesMiss.LoopConflicts != 0 {
		t.Fatalf("expected LoopConflicts == 0 for empty diamond corner overlap, got %+v", issuesMiss)
	}
}

func TestInspectBorderDecorations(t *testing.T) {
	for _, tc := range []struct {
		name     string
		icon     bool
		position label.Position
	}{
		{"border title", false, label.BorderTopCenter},
		{"border icon", true, label.BorderTopCenter},
		{"unset icon", true, label.Unset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			node := g.AddNode(layoutgraph.NewNode(1, 160, 100))
			node.TopLeft = geo.NewPoint(0, 0)
			if tc.icon {
				node.Icon = &layoutgraph.Icon{Position: tc.position}
			} else {
				node.Label = &layoutgraph.Label{Text: "API", Width: 40, Height: 16, Position: tc.position}
			}
			check := func(want int64) {
				t.Helper()
				m, err := Inspect(t.Context(), g)
				if err != nil {
					t.Fatal(err)
				}
				if m.TextOcclusions != want {
					t.Errorf("got %d text occlusions, want %d", m.TextOcclusions, want)
				}
			}
			check(0)
			// A separate shape crossing the top edge still covers a placed
			// decoration. An unset icon has no position to obstruct.
			sibling := g.AddNode(layoutgraph.NewNode(2, 160, 40))
			sibling.TopLeft = geo.NewPoint(0, -20)
			if tc.position == label.Unset {
				check(0)
			} else {
				check(1)
			}
		})
	}
}
