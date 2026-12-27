package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestNestedHierarchyUnlocksConstantNearInKeywordScope(t *testing.T) {
	const base = `
title: System Title {
  shape: text
  near: top-center
}
user -> app.web
app: {
  web -> api
  cache
}
app.api -> db
`
	t.Run("keyword scope allows constant near", func(t *testing.T) {
		source, input := directionTestInput(t, "layout: hierarchical\n"+base)
		completed, err := runSeed(t.Context(), input, 1)
		if err != nil {
			t.Fatal(err)
		}
		incumbent, err := evaluateSeedResult(t.Context(), input, completed)
		if err != nil {
			t.Fatal(err)
		}
		budget := hierarchyTrialBudget(5)
		_, err = considerNestedHierarchy(t.Context(), source, input, incumbent, &budget)
		if err != nil {
			t.Fatal(err)
		}
		if budget == 5 {
			t.Fatal("expected considerNestedHierarchy to evaluate a trial with constant near in layout: hierarchical scope")
		}
	})

	t.Run("non-keyword scope still skips constant near", func(t *testing.T) {
		source, input := directionTestInput(t, "direction: down\n"+base)
		completed, err := runSeed(t.Context(), input, 1)
		if err != nil {
			t.Fatal(err)
		}
		incumbent, err := evaluateSeedResult(t.Context(), input, completed)
		if err != nil {
			t.Fatal(err)
		}
		budget := hierarchyTrialBudget(5)
		got, err := considerNestedHierarchy(t.Context(), source, input, incumbent, &budget)
		if err != nil {
			t.Fatal(err)
		}
		if budget != 5 || got.graph != incumbent.graph {
			t.Fatalf("expected non-keyword scope with constant near to skip nested trials (budget=%d)", budget)
		}
	})

	t.Run("shape-to-shape near stays skipped in keyword scope", func(t *testing.T) {
		const shapeNear = `layout: hierarchical
note: Callout {
  shape: text
  near: user
}
user -> app.web
app: {
  web -> api
}
app.api -> db
`
		source, input := directionTestInput(t, shapeNear)
		completed, err := runSeed(t.Context(), input, 1)
		if err != nil {
			t.Fatal(err)
		}
		incumbent, err := evaluateSeedResult(t.Context(), input, completed)
		if err != nil {
			t.Fatal(err)
		}
		budget := hierarchyTrialBudget(5)
		got, err := considerNestedHierarchy(t.Context(), source, input, incumbent, &budget)
		if err != nil {
			t.Fatal(err)
		}
		if budget != 5 || got.graph != incumbent.graph {
			t.Fatalf("expected shape-to-shape near to skip nested trials (budget=%d)", budget)
		}
	})
}

func TestNestedHierarchyUnlocksStyledKeywordScopeWithoutChannels(t *testing.T) {
	const styled = `
user: User {
  style.border-radius: 12
  style.shadow: true
}
user -> app.web
app: {
  style.border-radius: 12
  web -> api
}
app.api -> db: {
  style.stroke-width: 4
}
`
	t.Run("keyword styled scope runs nested placement", func(t *testing.T) {
		source, input := directionTestInput(t, "layout: hierarchical\n"+styled)
		if supportsNestedStyles(source) {
			t.Fatal("test fixture must exercise !supportsNestedStyles")
		}
		completed, err := runSeed(t.Context(), input, 1)
		if err != nil {
			t.Fatal(err)
		}
		incumbent, err := evaluateSeedResult(t.Context(), input, completed)
		if err != nil {
			t.Fatal(err)
		}
		budget := hierarchyTrialBudget(5)
		_, err = considerNestedHierarchy(t.Context(), source, input, incumbent, &budget)
		if err != nil {
			t.Fatal(err)
		}
		if budget == 5 {
			t.Fatal("expected styled layout: hierarchical scope to evaluate nested placement")
		}
	})

	t.Run("non-keyword styled scope skips nested placement", func(t *testing.T) {
		source, input := directionTestInput(t, "direction: down\n"+styled)
		completed, err := runSeed(t.Context(), input, 1)
		if err != nil {
			t.Fatal(err)
		}
		incumbent, err := evaluateSeedResult(t.Context(), input, completed)
		if err != nil {
			t.Fatal(err)
		}
		budget := hierarchyTrialBudget(5)
		got, err := considerNestedHierarchy(t.Context(), source, input, incumbent, &budget)
		if err != nil {
			t.Fatal(err)
		}
		if budget != 5 || got.graph != incumbent.graph {
			t.Fatalf("expected non-keyword styled scope to skip nested trials (budget=%d)", budget)
		}
	})
}

func TestJudgeNestedPlacementStyledGuards(t *testing.T) {
	makeTwoEdge := func(ax, ay, bx, by, cx, cy, dx, dy float64, e1Pts, e2Pts []float64) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		g.IsRootHierarchy = true
		g.RootHierarchyKeyword = true
		addNode := func(id layoutgraph.EntityID, x, y float64) *layoutgraph.Node {
			n := g.AddNode(layoutgraph.NewNode(id, 60, 40))
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		a := addNode(1, ax, ay)
		b := addNode(2, bx, by)
		c := addNode(3, cx, cy)
		d := addNode(4, dx, dy)
		addEdge := func(id layoutgraph.EntityID, from, to *layoutgraph.Node, xy []float64) {
			e := g.Connect(from, to)
			e.ID = id
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			for i := 0; i+1 < len(xy); i += 2 {
				e.Points = append(e.Points, geo.NewPoint(xy[i], xy[i+1]))
			}
		}
		addEdge(10, a, b, e1Pts)
		addEdge(11, c, d, e2Pts)
		return g
	}

	t.Run("styled mode rejects keeping unresolved crossings", func(t *testing.T) {
		// Both drawings have 1 interior crossing; candidate has more forward edges
		// (c->d goes downward instead of horizontal) and equal penalty, yet still
		// fails to reduce crossings.
		incG := makeTwoEdge(
			0, 0, 200, 200,
			200, 100, 0, 100,
			[]float64{30, 40, 30, 220, 200, 220},
			[]float64{200, 120, 60, 120},
		)
		candG := makeTwoEdge(
			0, 0, 200, 200,
			200, 0, 0, 200,
			[]float64{30, 40, 30, 120, 230, 120, 230, 200},
			[]float64{230, 40, 230, 160, 30, 160, 30, 200},
		)
		inc := seedResult{graph: incG, score: layoutScore{penalty: 2.0, area: 100000}}
		cand := seedResult{graph: candG, score: layoutScore{penalty: 2.0, area: 100000}}
		kept, err := judgeNestedPlacementMode(t.Context(), inc, cand, false)
		if err != nil {
			t.Fatal(err)
		}
		if kept.graph != inc.graph {
			t.Fatal("expected styled judge to reject candidate that keeps unresolved crossings")
		}
	})

	t.Run("styled mode rejects clearerRanks that inflates bends and wire", func(t *testing.T) {
		// Incumbent has 2 forward edges (1 separated) with 0 bends and short wire.
		// Candidate separates both in smaller area, but adds bends and >1.35x wire.
		incG := makeTwoEdge(
			0, 0, 120, 10,
			120, 100, 120, 220,
			[]float64{60, 20, 120, 20},
			[]float64{150, 140, 150, 220},
		)
		candG := makeTwoEdge(
			0, 0, 120, 100,
			120, 100, 120, 220,
			[]float64{0, 20, -80, 20, -80, 120, 120, 120},
			[]float64{150, 140, 150, 220},
		)
		inc := seedResult{graph: incG, score: layoutScore{penalty: 1.0, area: 100000}}
		cand := seedResult{graph: candG, score: layoutScore{penalty: 2.0, area: 80000}}
		kept, err := judgeNestedPlacementMode(t.Context(), inc, cand, false)
		if err != nil {
			t.Fatal(err)
		}
		if kept.graph != inc.graph {
			t.Fatal("expected styled judge to reject clearerRanks with extra bends and >1.35x wire")
		}
	})
}
