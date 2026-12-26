package d2talalayout

import (
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/shape"
)

func TestLayoutKeywordGeometry(t *testing.T) {
	const flow = "direction: right; A -> B -> D; A -> C -> D; C -> E"
	for _, tc := range []struct{ name, old, current string }{
		{"auto", flow, "layout: auto; " + flow},
		{"ranked root", "layout: hierarchical; " + flow, "layout: hierarchical; " + flow},
		{"ranked frame", "box: {layout: hierarchical; " + flow + "}", "box: {layout: hierarchical; " + flow + "}"},
		{"curved", "layout: hierarchical {orthogonal: false}; " + flow, "layout: hierarchical {orthogonal: false}; " + flow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := compileWithDefaultTALA(t, tc.old)
			got := compileWithDefaultTALA(t, tc.current)
			if len(got.Objects) != len(want.Objects) || len(got.Edges) != len(want.Edges) {
				t.Fatal("layout keyword changed topology")
			}
			for i, o := range got.Objects {
				if !reflect.DeepEqual(o.Box, want.Objects[i].Box) {
					t.Errorf("%s: layout changed box from %v to %v", o.AbsID(), want.Objects[i].Box, o.Box)
				}
			}
			for i, edge := range got.Edges {
				if edge.IsCurve != want.Edges[i].IsCurve || !reflect.DeepEqual(edge.Route, want.Edges[i].Route) {
					t.Errorf("%s: layout changed route", edge.AbsID())
				}
			}
		})
	}
}

func TestLayoutKeywordScopeSelection(t *testing.T) {
	// A directed split and rejoin qualifies for automatic ranking. Verify
	// the actual decision, since free placement may also align these nodes.
	const flow = "direction: right; a -> b -> d; a -> c -> d"
	for _, tc := range []struct {
		name, source string
		ranked       bool
	}{
		{"auto", "layout: auto; " + flow, true},
		{"orthogonal", "layout: orthogonal; " + flow, false},
		{"orthogonal inside hierarchy", "layout: hierarchical; frame: {layout: orthogonal; " + flow + "}", false},
		{"hierarchy inside orthogonal", "layout: orthogonal; frame: {layout: hierarchical; " + flow + "}", true},
		{"auto inside orthogonal", "layout: orthogonal; frame: {layout: auto; " + flow + "}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, input := directionTestInput(t, tc.source)
			g, err := runSeed(t.Context(), input, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range g.Nodes {
				if !n.IsContainer() && (n.Hierarchy != nil) != tc.ranked {
					t.Errorf("ranked %s = %v, want %v", *n.D2ID, n.Hierarchy != nil, tc.ranked)
				}
			}
			if !tc.ranked {
				trial, err := engine.DirectedScopeCandidate(t.Context(), g, input.graph, nil, nil, engine.DirectedCandidateOptions{})
				if err != nil || trial != g {
					t.Fatalf("directed trial overrode orthogonal placement: %v", err)
				}
			}
		})
	}
}

func TestLayoutKeywordPreservesShape(t *testing.T) {
	g, input := directionTestInput(t, "layout: orthogonal; frame: {shape: package; layout: hierarchical; a -> b}")
	frame := mustFindTestObject(t, g, "frame")
	if frame.Shape.Value != d2target.ShapePackage {
		t.Fatalf("frame shape = %q", frame.Shape.Value)
	}
	clone, err := layoutgraph.Clone(t.Context(), input.graph)
	if err != nil {
		t.Fatal(err)
	}
	box := clone.Containers[nil][0]
	if !clone.IsRootOrthogonal || !box.ForceHierarchy || !box.HierarchyKeyword || box.ShapeType() != shape.PACKAGE_TYPE {
		t.Fatal("seed clone lost layout or container shape")
	}
	if free := freeLayoutScopes(input, 2); free[0] || free[box.ID] {
		t.Fatal("explicit layout marked free for automatic ranking")
	}
}

func TestLayoutKeywordFrameCrossings(t *testing.T) {
	g := compileWithDefaultTALA(t, `layout: hierarchical
direction: right
before -> frame.a
frame: {layout: orthogonal; a; b}
frame.b -> after`)
	frame := mustFindTestObject(t, g, "frame")
	left := mustFindTestObject(t, g, "before")
	right := mustFindTestObject(t, g, "after")
	if left.TopLeft.X+left.Width > frame.TopLeft.X || frame.TopLeft.X+frame.Width > right.TopLeft.X {
		t.Fatal("ranked outer flow did not preserve the orthogonal frame as a block")
	}
}

func TestLayoutKeywordBoardChange(t *testing.T) {
	const flow = "direction: right; a -> b -> d; a -> c -> d"
	previous := compileWithDefaultTALA(t, flow)
	current := compileWithDefaultTALA(t, "layout: orthogonal; "+flow)
	if ok, err := ContinueBoard(t.Context(), previous, current); ok || err != nil {
		t.Fatalf("continued board across a change of layout: %v, %v", ok, err)
	}
}

func TestLayoutKeywordAutomaticGridSkipsBoardAlignment(t *testing.T) {
	g := compileAndLayoutNestedTALA(t, "layout: grid; a; b; c; d")
	if g.Root.GridRows != nil || g.Root.GridColumns != nil {
		t.Fatal("expected a grid with inferred dimensions")
	}
	if boardCanAlign(g) || validResizeSample(g) {
		t.Fatal("automatic grid eligible for ordinary board placement")
	}
}
