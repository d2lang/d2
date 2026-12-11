package d2talalayout

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

// The nested route spends a trial on the lined-up placement and, when lining
// up moved a block, one more on the ranked placement as it is. With one trial
// left it tries only the ranked placement. In chain, lining up runs kiro into
// the middle of vel.tam. In centered, every connection already joins the
// middles of its shapes, so lining up moves nothing. A scope that the keyword
// asks to rank and the ranking of single shapes leaves unranked is ranked as
// the keyword's placement, which spends no trial: in ports, app holds a
// connection, and the unconnected cache puts web and api off the middle of
// app, so lining up runs user and db into their middles whatever the budget.
func TestConsiderNestedHierarchyTrials(t *testing.T) {
	const ports = `shape: hierarchy
direction: down
user -> app.web
app: {
  web -> api
  cache
}
app.api -> db
`
	const chain = `shape: hierarchy
kiro -> vel.tam
vel: {
  tam
  sor
  pim
}
vel -> dras
dras: {
  mek
  nol
}
dras.nol -> bisk
`
	const centered = `shape: hierarchy
direction: down
user -> app.web
app: {
  web
}
app.web -> db
`
	for _, tc := range []struct {
		name, source string
		// bound tells that the keyword's placement ranks the diagram.
		bound        bool
		budget, left int
		// pair, when set, names two shapes that the result lines up across
		// the flow, or leaves apart with apart.
		pair  [2]string
		apart bool
		// replaced requires a result in place of the incumbent.
		replaced bool
	}{
		{name: "ports", source: ports, bound: true, budget: 5, left: 5, pair: [2]string{"db", "app.api"}, replaced: true},
		{name: "ports with one trial", source: ports, bound: true, budget: 1, left: 1, pair: [2]string{"db", "app.api"}, replaced: true},
		{name: "chain", source: chain, budget: 5, left: 3, pair: [2]string{"kiro", "vel.tam"}, replaced: true},
		{name: "chain with one trial", source: chain, budget: 1, left: 0, pair: [2]string{"kiro", "vel.tam"}, apart: true, replaced: true},
		{name: "centered", source: centered, budget: 5, left: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("nested.d2", strings.NewReader(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			ruler, err := textmeasure.NewRuler()
			if err != nil {
				t.Fatal(err)
			}
			if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
				t.Fatal(err)
			}
			input, err := newSeedInput(t.Context(), g)
			if err != nil {
				t.Fatal(err)
			}
			completed, err := runSeed(t.Context(), input, 1)
			if err != nil {
				t.Fatal(err)
			}
			incumbent, err := evaluateSeedResult(t.Context(), input, completed)
			if err != nil {
				t.Fatal(err)
			}
			if bound := engine.HasBoundScopes(incumbent.graph); bound != tc.bound {
				t.Fatalf("bound scopes %v, want %v", bound, tc.bound)
			}
			budget := hierarchyTrialBudget(tc.budget)
			got, _, err := considerHierarchyPlacement(t.Context(), g, input, incumbent, &budget)
			if err != nil {
				t.Fatal(err)
			}
			if int(budget) != tc.left {
				t.Errorf("%d trials left of %d, want %d", budget, tc.budget, tc.left)
			}
			if tc.replaced && got.graph == incumbent.graph {
				t.Error("the incumbent is kept")
			}
			if tc.pair == [2]string{} {
				return
			}
			across := func(id string) float64 {
				for _, obj := range g.Objects {
					if obj.AbsID() != id {
						continue
					}
					for _, n := range got.graph.Nodes {
						if n.ID == input.bindings.objectIDs[obj] {
							return n.Center().X
						}
					}
				}
				t.Fatalf("no shape %s", id)
				return 0
			}
			off := math.Abs(across(tc.pair[0]) - across(tc.pair[1]))
			if tc.apart && off <= 1 {
				t.Errorf("%s is lined up with %s", tc.pair[0], tc.pair[1])
			}
			if !tc.apart && off > 1 {
				t.Errorf("%s is %.1f off the middle of %s", tc.pair[0], off, tc.pair[1])
			}
		})
	}
}

// linedUpHolds keeps the lined-up candidate in place of the ranked one, even
// when it is larger, unless it scores worse or adds a crossing, covered text,
// wire, a loop through a neighbor, a connection against the flow or a hidden
// end, which it may add only where allowed and only for more crossings. Each
// case draws the ranked candidate, then the lined-up one with one change.
// Where a change costs wire, the lined-up candidate runs s to t straight, so
// that only the change at issue tells the two apart. The cases marked median
// ask medianHolds instead, of a candidate whose blocks went to their median
// against one whose blocks kept their places: it must cross fewer, a hidden
// end counted as a crossing, and add no other defect and at most one hidden
// end.
func TestLinedUpHolds(t *testing.T) {
	type drawing struct {
		g     *layoutgraph.Graph
		nodes map[string]*layoutgraph.Node
		edges map[string]*layoutgraph.Edge
	}
	route := func(e *layoutgraph.Edge, xy ...float64) {
		e.Points = nil
		for i := 0; i+1 < len(xy); i += 2 {
			e.Points = append(e.Points, geo.NewPoint(xy[i], xy[i+1]))
		}
	}
	draw := func(changes []func(drawing)) drawing {
		d := drawing{layoutgraph.NewGraph(), map[string]*layoutgraph.Node{}, map[string]*layoutgraph.Edge{}}
		for i, n := range []struct {
			name string
			x, y float64
		}{{"a", 100, 0}, {"b", 100, 200}, {"c", 0, 100}, {"s", 400, 0}, {"t", 400, 200}} {
			node := d.g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(i+1), 60, 40))
			node.TopLeft = geo.NewPoint(n.x, n.y)
			d.nodes[n.name] = node
		}
		// c's connection comes first: traced first, a route that runs into
		// another one counts as crossing it.
		for i, e := range []struct {
			name, from, to string
			xy             []float64
		}{
			{"cb", "c", "b", []float64{30, 140, 30, 220, 100, 220}},
			{"ab", "a", "b", []float64{130, 40, 130, 200}},
			{"st", "s", "t", []float64{460, 20, 560, 20, 560, 220, 460, 220}},
		} {
			edge := d.g.Connect(d.nodes[e.from], d.nodes[e.to])
			edge.ID = layoutgraph.EntityID(100 + i)
			edge.TargetArrowhead = layoutgraph.TriangleArrowhead
			route(edge, e.xy...)
			d.edges[e.name] = edge
		}
		for _, change := range changes {
			change(d)
		}
		return d
	}
	straight := func(d drawing) { route(d.edges["st"], 430, 40, 430, 200) }
	// o, a circle, stands left of c. The inspection does not count routes
	// through circles, so only the loop check sees c's loop run into it.
	looped := func(d drawing) {
		o := d.g.AddNode(layoutgraph.NewNode(10, 40, 40))
		o.SetShape(shape.CIRCLE_TYPE)
		o.TopLeft = geo.NewPoint(-100, 100)
		loop := d.g.Connect(d.nodes["c"], d.nodes["c"])
		loop.ID = 110
		loop.TargetArrowhead = layoutgraph.TriangleArrowhead
		route(loop, 20, 100, 20, 70, 40, 70, 40, 100)
		d.edges["loop"] = loop
	}
	// twice runs c's connection across a's twice.
	twice := func(d drawing) { route(d.edges["cb"], 60, 120, 190, 120, 190, 170, 115, 170, 115, 200) }
	// shared brings c's connection to b's top where a's ends, along a's.
	shared := func(d drawing) { route(d.edges["cb"], 30, 140, 30, 180, 130, 180, 130, 200) }
	// labeled gives c a label at its right, and overLabel runs c's connection
	// through it.
	labeled := func(d drawing) {
		d.nodes["c"].Label = &layoutgraph.Label{Text: "c", Position: label.OutsideRightMiddle, Width: 40, Height: 20}
	}
	overLabel := func(d drawing) { route(d.edges["cb"], 60, 120, 90, 120, 90, 220, 100, 220) }
	// under runs c's connection across a's twice from c's bottom, clear of
	// c's label.
	under := func(d drawing) { route(d.edges["cb"], 30, 140, 30, 150, 190, 150, 190, 180, 115, 180, 115, 200) }
	// sb connects s to b across a's and c's connections, and sbShared brings
	// it to b's top where a's ends too, along a's.
	sb := func(d drawing) {
		edge := d.g.Connect(d.nodes["s"], d.nodes["b"])
		edge.ID = 103
		edge.TargetArrowhead = layoutgraph.TriangleArrowhead
		route(edge, 430, 40, 430, 90, 110, 90, 110, 200)
		d.edges["sb"] = edge
	}
	sbShared := func(d drawing) { route(d.edges["sb"], 430, 40, 430, 180, 130, 180, 130, 200) }
	for _, tc := range []struct {
		name string
		// both changes both candidates, plain the ranked one and lined the
		// lined-up one.
		both, plain, lined []func(drawing)
		// worse scores the lined-up candidate a bend worse.
		worse bool
		// hidden is how many more ends linedUpHolds lets the lined-up
		// candidate hide.
		hidden int64
		// median asks medianHolds.
		median bool
		want   bool
	}{
		{name: "the same drawing", want: true},
		{name: "larger with less wire", lined: []func(drawing){func(d drawing) {
			d.nodes["s"].TopLeft = geo.NewPoint(900, 0)
			d.nodes["t"].TopLeft = geo.NewPoint(900, 200)
			route(d.edges["st"], 930, 40, 930, 200)
		}}, want: true},
		{name: "a worse score", worse: true},
		{name: "a crossing", lined: []func(drawing){straight, func(d drawing) {
			route(d.edges["cb"], 60, 120, 190, 120, 190, 220, 160, 220)
		}}},
		{name: "running into another connection", lined: []func(drawing){straight, func(d drawing) {
			route(d.edges["cb"], 60, 120, 130, 120, 130, 160, 90, 160, 90, 220, 100, 220)
		}}},
		{name: "covered text", both: []func(drawing){labeled}, lined: []func(drawing){overLabel}},
		{name: "more wire", lined: []func(drawing){func(d drawing) {
			route(d.edges["cb"], 30, 140, 30, 260, 130, 260, 130, 240)
		}}},
		{name: "a loop through a neighbor", both: []func(drawing){looped}, lined: []func(drawing){straight, func(d drawing) {
			route(d.edges["loop"], 0, 110, -80, 110, -80, 130, 0, 130)
		}}},
		{name: "a connection against the flow", lined: []func(drawing){func(d drawing) {
			d.nodes["c"].TopLeft = geo.NewPoint(0, 300)
			route(d.edges["cb"], 30, 300, 30, 220, 100, 220)
		}}},
		{name: "a hidden end", lined: []func(drawing){shared}, hidden: 1},
		{name: "a hidden end for two crossings", plain: []func(drawing){twice}, lined: []func(drawing){shared}, hidden: 1, want: true},
		{name: "a hidden end not allowed", plain: []func(drawing){twice}, lined: []func(drawing){shared}},
		{name: "the median crossing as much", median: true},
		{name: "the median two crossings fewer", plain: []func(drawing){twice}, median: true, want: true},
		{name: "the median a hidden end for two crossings", plain: []func(drawing){twice}, lined: []func(drawing){shared}, median: true, want: true},
		{name: "the median a hidden end for none", lined: []func(drawing){shared}, median: true},
		{name: "the median scoring worse", plain: []func(drawing){twice}, worse: true, median: true},
		{name: "the median covering text for two crossings", both: []func(drawing){labeled}, plain: []func(drawing){under}, lined: []func(drawing){overLabel}, median: true},
		{name: "the median two hidden ends for four crossings", both: []func(drawing){sb}, plain: []func(drawing){twice}, lined: []func(drawing){shared, sbShared}, median: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := seedResult{graph: draw(slices.Concat(tc.both, tc.plain)).g, score: layoutScore{penalty: 2}}
			lined := seedResult{graph: draw(slices.Concat(tc.both, tc.lined)).g, score: layoutScore{penalty: 2}}
			if tc.worse {
				lined.score.penalty += 0.5
			}
			hold, holds := linedUpHolds, "linedUpHolds"
			if tc.median {
				hold = func(ctx context.Context, kept, pulled seedResult, _ int64) (bool, error) {
					return medianHolds(ctx, kept, pulled)
				}
				holds = "medianHolds"
			}
			got, err := hold(t.Context(), plain, lined, tc.hidden)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("%s = %v, want %v", holds, got, tc.want)
			}
		})
	}
}
