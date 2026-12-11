package d2talalayout

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

// boundSource is a diagram written as top-level statements, each complete on
// its own line, so that the statements can be given in another order. names
// lists the shapes that variants rename.
type boundSource struct {
	name  string
	lines []string
	names []string
}

// variants returns the diagram as written, with its statements in reverse
// order, and with its shapes renamed so that they sort the other way round.
// Declaration order and names break ties in placement, so a rule that holds
// by accident of either fails in one of them.
func (s boundSource) variants() map[string]string {
	reversed := slices.Clone(s.lines)
	slices.Reverse(reversed)
	renamed := strings.Join(s.lines, "\n")
	for i, name := range s.names {
		renamed = regexp.MustCompile(`\b`+name+`\b`).ReplaceAllString(renamed, fmt.Sprintf("%c%d_%s", 'z'-i, i, name))
	}
	return map[string]string{
		"written":  strings.Join(s.lines, "\n"),
		"reversed": strings.Join(reversed, "\n"),
		"renamed":  renamed,
	}
}

// threeBlocks is a diagram whose containers each hold a connection. The
// ranking of single shapes takes a container only as a frame without
// connections inside, so it leaves such a scope unranked.
var threeBlocks = []string{
	"api: {gate -> auth}",
	"data: {cache -> store}",
	"jobs: {queue -> worker}",
	"api.auth -> data.cache",
	"jobs.worker -> data.store",
	"api.gate -> jobs.queue",
}

// fourBlocks is a larger such diagram, with fans out of and into its blocks
// and shapes around them. Unranked, the ordinary placement packs it so that
// some of its connections run against the scope's direction.
var fourBlocks = []string{
	"api: {gate -> auth}",
	"data: {cache -> store}",
	"jobs: {queue -> worker}",
	"logs: {rx -> tx}",
	"user -> api.gate",
	"api.auth -> data.cache",
	"api.gate -> jobs.queue",
	"jobs.worker -> data.store",
	"data.store -> logs.rx",
	"api.gate -> logs.tx",
	"logs.tx -> archive",
}

var fourBlockNames = []string{"api", "data", "jobs", "logs", "gate", "auth", "cache", "store", "queue", "worker", "rx", "tx", "user", "archive"}

func withKeyword(lines ...[]string) []string {
	out := []string{"shape: hierarchy"}
	for _, l := range lines {
		out = append(out, l...)
	}
	return out
}

func withNames(extra ...string) []string {
	return append(slices.Clone(fourBlockNames), extra...)
}

// A scope with shape: hierarchy ranks its children, containers with
// connections inside among them, as blocks: every one-way connection that is
// not on a cycle runs forward along the scope's own direction, down when it
// has none. The cases carry what the optional nested placement refuses
// (styles it cannot see, nears, other container shapes, invisible shapes,
// step runs) and what D2 places itself (sequence diagrams, grids, shapes near
// a constant position).
func TestBoundScopesRankContainersAsBlocks(t *testing.T) {
	skipSlowUnderRace(t, 114)
	t.Parallel()
	sources := []boundSource{
		{"down", withKeyword(fourBlocks), fourBlockNames},
		{"right", withKeyword([]string{"direction: right"}, fourBlocks), fourBlockNames},
		{"up", withKeyword([]string{"direction: up"}, fourBlocks), fourBlockNames},
		{"left", withKeyword([]string{"direction: left"}, fourBlocks), fourBlockNames},
		// A scope's direction is its own, else down: outer and list do not
		// take the diagram's. list holds no container, so it is laid out
		// again inside the diagram rather than ranked as a scope of its own.
		{"own directions", withKeyword([]string{
			"direction: right",
			"outer: {shape: hierarchy; p: {a -> b}; q: {c -> d}; p.b -> q.c}",
			"tail: {direction: up; shape: hierarchy; e: {f -> g}; h: {i}; e.g -> h.i}",
			"list: {shape: hierarchy; x -> y -> z}",
			"outer.q.d -> tail.e.f",
			"tail.h.i -> list.x",
		}), []string{"outer", "tail", "list", "p", "q", "e", "h"}},
		// The keyword on a container in a diagram without it: the container
		// grows when it is ranked, and the scopes around it make room.
		{"inside a plain container", []string{
			"wrap: {inner: {shape: hierarchy; m: {a -> b -> c}; n: {d -> e}; m.c -> n.d}; side -> inner}",
			"start -> wrap",
			"wrap -> finish",
		}, []string{"wrap", "inner", "side", "start", "finish", "m", "n"}},
		// Several such containers side by side: the container round them
		// makes room for each one on its own, and still holds them all.
		{"siblings inside a plain container", []string{
			"hub: {" + rankedTrio("u", "right") + "; " + rankedTrio("v", "right") + "; " + rankedTrio("w", "right") + "; aside; u -> aside}",
			"entry -> hub",
		}, []string{"hub", "u", "v", "w", "aside", "entry"}},
		{"siblings inside a plain container, down", []string{
			"hub: {" + rankedTrio("u", "") + "; " + rankedTrio("v", "") + "; " + rankedTrio("w", "") + "; aside; u -> aside}",
			"entry -> hub",
		}, []string{"hub", "u", "v", "w", "aside", "entry"}},
		{"styles", withKeyword(fourBlocks, []string{
			"api.style.shadow: true",
			"data.style.3d: true",
			"jobs.style.multiple: true",
			"api.gate.link: https://example.com",
			"data.store.tooltip: kept",
			"jobs.queue.style.border-radius: 8",
			"api.auth.style.double-border: true",
			"data.cache.style.stroke-width: 4",
			"jobs -> data: {style.stroke-width: 3; tooltip: kept; link: https://example.com}",
		}), fourBlockNames},
		{"near", withKeyword(fourBlocks, []string{
			"hint: {near: data}",
			"aside: {near: api.gate}",
		}), withNames("hint", "aside")},
		// D2 puts a shape near a constant position at the edge of the
		// drawing; the rest of the scope still ranks.
		{"near a constant position", withKeyword(fourBlocks, []string{
			"corner: {near: bottom-right}",
			"logs.tx -> corner",
		}), withNames("corner")},
		{"container shapes", withKeyword(fourBlocks, []string{
			"data.shape: cylinder",
			"jobs.shape: cloud",
			"api.shape: package",
		}), fourBlockNames},
		{"invisible", withKeyword(fourBlocks, []string{
			"ghost: {style.opacity: 0}",
			"api.gate -> ghost",
			"ghost -> data.cache",
			"jobs -> data: {style.opacity: 0}",
		}), withNames("ghost")},
		{"sequence diagram", withKeyword(fourBlocks, []string{
			"talk: {shape: sequence_diagram; alice -> bob: hi}",
			"api.auth -> talk",
			"talk -> logs.rx",
		}), withNames("talk", "alice", "bob")},
		{"grid", withKeyword(fourBlocks, []string{
			"cells: {grid-columns: 2; a; b; c; d}",
			"jobs.worker -> cells",
			"cells -> logs.rx",
		}), withNames("cells")},
		// A run of steps ranks as one block (TestBoundScopesKeepStepRunsWhole
		// has more).
		{"steps", withKeyword(fourBlocks, []string{
			"s1.shape: step",
			"s2.shape: step",
			"s3.shape: step",
			"s1 -> s2 -> s3",
			"s3 -> jobs.queue",
		}), withNames("s1", "s2", "s3")},
		// Blocks on a cycle are exempt; an arrow written backwards ranks
		// from its head.
		{"cycles and reversed arrows", withKeyword(fourBlocks, []string{
			"data.cache -> api.auth",
			"logs <- archive",
			"sink: {z}",
			"sink.z <- jobs.worker",
		}), withNames("sink")},
	}
	for _, s := range sources {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				requireKeywordScopesRanked(t, g)
				requireContainersHoldChildren(t, g)
			})
		}
	}
}

// rankedTrio returns a container named name with shape: hierarchy, running
// dir when it is not empty, whose three frames each hold a connection and
// lead one to the next.
func rankedTrio(name, dir string) string {
	if dir != "" {
		dir = "direction: " + dir + "; "
	}
	return name + ": {shape: hierarchy; " + dir + "k0: {m -> n}; k1: {m -> n}; k2: {m -> n}; k0.n -> k1.m; k1.n -> k2.m}"
}

// requireContainersHoldChildren fails t when a shape of a laid-out diagram
// reaches out of the container that holds it by more than a pixel, as it
// does when the container ends inside its children.
func requireContainersHoldChildren(t testing.TB, g *d2graph.Graph) {
	t.Helper()
	for _, obj := range g.Objects {
		p := obj.Parent
		if p == nil || p == g.Root || p.TopLeft == nil || obj.TopLeft == nil {
			continue
		}
		if obj.TopLeft.X < p.TopLeft.X-1 || obj.TopLeft.Y < p.TopLeft.Y-1 ||
			obj.TopLeft.X+obj.Width > p.TopLeft.X+p.Width+1 || obj.TopLeft.Y+obj.Height > p.TopLeft.Y+p.Height+1 {
			t.Errorf("%s at %v, %vx%v, reaches out of %s at %v, %vx%v",
				obj.AbsID(), *obj.TopLeft, obj.Width, obj.Height, p.AbsID(), *p.TopLeft, p.Width, p.Height)
		}
	}
}

// A run of steps is one strip of chevrons that interlock, so it ranks as one
// block: its steps keep abutting in a row, also where a scope makes room for
// a ranked scope that grew. The connections between the steps of a strip
// become the strip, so they are no connections of the drawing. Where TALA
// ranks the steps one by one instead of fusing them, as it may in a scope
// with the keyword that runs down, their connections stay and run forward
// like any other.
func TestBoundScopesKeepStepRunsWhole(t *testing.T) {
	skipSlowUnderRace(t, 8)
	t.Parallel()
	run := []string{"s1.shape: step", "s2.shape: step", "s3.shape: step", "s1 -> s2 -> s3"}
	sources := []boundSource{
		{"down", withKeyword(run, []string{
			"box: {a -> b}",
			"head: {x -> y}",
			"head.y -> s1",
			"s3 -> box.a",
			"box.b -> end",
		}), []string{"s1", "s2", "s3", "box", "head", "end"}},
		{"right", withKeyword([]string{"direction: right"}, run, []string{
			"box: {a -> b}",
			"s3 -> box.a",
			"box.b -> end",
		}), []string{"s1", "s2", "s3", "box", "end"}},
		{"making room", append(slices.Clone(run), []string{
			"inner: {shape: hierarchy; m: {a -> b -> c}; n: {d -> e}; m.c -> n.d}",
			"s3 -> inner",
			"first -> s1",
			"inner -> last",
		}...), []string{"s1", "s2", "s3", "inner", "first", "last"}},
		// Out of the run's last step and back into its first, where the run
		// fuses: the strip is one block, so the two lie on a cycle and
		// neither must run forward.
		{"round through the run", withKeyword([]string{"direction: right"}, run, []string{
			"box: {a -> b}",
			"box.b -> s1",
			"s3 -> loop",
			"loop -> s1",
		}), []string{"s1", "s2", "s3", "box", "loop"}},
	}
	for _, s := range sources {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				var steps []*d2graph.Object
				for _, id := range []string{"s1", "s2", "s3"} {
					for _, obj := range g.Objects {
						if strings.HasSuffix(obj.ID, "_"+id) || obj.ID == id {
							steps = append(steps, obj)
						}
					}
				}
				if len(steps) != 3 {
					t.Fatalf("found %d steps", len(steps))
				}
				fused := !slices.ContainsFunc(g.Edges, func(e *d2graph.Edge) bool {
					return slices.Contains(steps, e.Src) && slices.Contains(steps, e.Dst)
				})
				for i := 1; fused && i < len(steps); i++ {
					a, b := steps[i-1], steps[i]
					advance := layoutgraph.SequenceAdvance(a.Width)
					if math.Abs(b.TopLeft.Y-a.TopLeft.Y) > 0.5 || math.Abs(b.TopLeft.X-a.TopLeft.X-advance) > 0.5 {
						t.Errorf("%s at %v does not abut %s at %v", b.ID, *b.TopLeft, a.ID, *a.TopLeft)
					}
				}
				requireKeywordScopesRanked(t, g)
			})
		}
	}
}

// A row of steps inside a child container without the keyword belongs to
// that block: the container keeps its own arrangement, in which the steps
// fuse into one row, and the row moves with the block while the scope round
// it is ranked, down or right, also where the scope makes room for a ranked
// child that grew.
func TestBoundScopesKeepNestedStepRowsWhole(t *testing.T) {
	skipSlowUnderRace(t, 10)
	t.Parallel()
	blocks := []string{
		"flow: {s1.shape: step; s2.shape: step; s3.shape: step; s1 -> s2 -> s3}",
		"inner: {shape: hierarchy; m: {a -> b -> c}; n: {d -> e}; m.c -> n.d}",
		"box: {a -> b}",
		"first -> flow.s1",
		"flow.s3 -> box.a",
		"box.b -> inner",
		"inner -> last",
	}
	names := []string{"flow", "s1", "s2", "s3", "inner", "box", "first", "last"}
	for _, s := range []boundSource{
		{"down", withKeyword(blocks), names},
		{"right", withKeyword([]string{"direction: right"}, blocks), names},
	} {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				named := func(id string) []*d2graph.Object {
					var found []*d2graph.Object
					for _, obj := range g.Objects {
						if strings.HasSuffix(obj.ID, "_"+id) || obj.ID == id {
							found = append(found, obj)
						}
					}
					return found
				}
				flow := named("flow")
				var steps []*d2graph.Object
				for _, id := range []string{"s1", "s2", "s3"} {
					steps = append(steps, named(id)...)
				}
				if len(flow) != 1 || len(steps) != 3 {
					t.Fatalf("found %d flows and %d steps", len(flow), len(steps))
				}
				if slices.ContainsFunc(g.Edges, func(e *d2graph.Edge) bool {
					return slices.Contains(steps, e.Src) && slices.Contains(steps, e.Dst)
				}) {
					t.Fatal("the steps did not fuse into a row")
				}
				box := flow[0].Box
				for i, step := range steps {
					if step.TopLeft.X < box.TopLeft.X || step.TopLeft.Y < box.TopLeft.Y ||
						step.TopLeft.X+step.Width > box.TopLeft.X+box.Width || step.TopLeft.Y+step.Height > box.TopLeft.Y+box.Height {
						t.Errorf("%s at %v is outside %s at %v", step.ID, *step.TopLeft, flow[0].ID, *box.TopLeft)
					}
					if i == 0 {
						continue
					}
					a := steps[i-1]
					advance := layoutgraph.SequenceAdvance(a.Width)
					if math.Abs(step.TopLeft.Y-a.TopLeft.Y) > 0.5 || math.Abs(step.TopLeft.X-a.TopLeft.X-advance) > 0.5 {
						t.Errorf("%s at %v does not abut %s at %v", step.ID, *step.TopLeft, a.ID, *a.TopLeft)
					}
				}
				requireKeywordScopesRanked(t, g)
			})
		}
	}
}

// A shape written to be near another, and joined to no other shape, stands
// beside the block that holds that shape, level with it, rather than past
// that block's rank, and lands on no other shape. One that a connection joins
// to another shape is ranked by its connections.
func TestBoundScopesKeepWrittenNears(t *testing.T) {
	skipSlowUnderRace(t, 10)
	t.Parallel()
	nears := []string{
		"hint: {near: data}",
		"aside: {near: api.gate}",
		"late: {near: user}",
		"archive -> late",
	}
	for _, s := range []boundSource{
		{"down", withKeyword(fourBlocks, nears), withNames("hint", "aside", "late")},
		{"right", withKeyword([]string{"direction: right"}, fourBlocks, nears), withNames("hint", "aside", "late")},
	} {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				requireKeywordScopesRanked(t, g)
				horizontal := s.name == "right"
				for _, pair := range [][]string{{"hint", "data"}, {"aside", "api", "gate"}} {
					near, block := findNamed(t, g, pair[0]), findNamed(t, g, pair[1])
					target := findNamed(t, g, pair[1:]...)
					// Across the flow, the gap to the block; along it, the
					// stretch both the near shape and its target cover.
					gap := max(block.TopLeft.X-(near.TopLeft.X+near.Width), near.TopLeft.X-(block.TopLeft.X+block.Width))
					level := min(near.TopLeft.Y+near.Height, target.TopLeft.Y+target.Height) - max(near.TopLeft.Y, target.TopLeft.Y)
					if horizontal {
						gap = max(block.TopLeft.Y-(near.TopLeft.Y+near.Height), near.TopLeft.Y-(block.TopLeft.Y+block.Height))
						level = min(near.TopLeft.X+near.Width, target.TopLeft.X+target.Width) - max(near.TopLeft.X, target.TopLeft.X)
					}
					if gap < 0 || gap > 2*layoutgraph.NodeGap || level <= 0 {
						t.Errorf("%s at %v, %vx%v does not stand beside %s, level with %s at %v", near.AbsID(), *near.TopLeft, near.Width, near.Height,
							block.AbsID(), target.AbsID(), *target.TopLeft)
					}
					for _, other := range g.Root.ChildrenArray {
						if other != near && near.TopLeft.X < other.TopLeft.X+other.Width && other.TopLeft.X < near.TopLeft.X+near.Width &&
							near.TopLeft.Y < other.TopLeft.Y+other.Height && other.TopLeft.Y < near.TopLeft.Y+near.Height {
							t.Errorf("%s lands on %s", near.AbsID(), other.AbsID())
						}
					}
				}
			})
		}
	}
}

// findNamed returns the shape at path, each step a child named as written or
// renamed by boundSource.variants.
func findNamed(t *testing.T, g *d2graph.Graph, path ...string) *d2graph.Object {
	t.Helper()
	obj := g.Root
	for _, name := range path {
		var next *d2graph.Object
		for _, child := range obj.ChildrenArray {
			if child.ID == name || strings.HasSuffix(child.ID, "_"+name) {
				next = child
			}
		}
		if next == nil {
			t.Fatalf("no %s in %s", name, obj.AbsID())
		}
		obj = next
	}
	return obj
}

// A table's connections leave from its columns, on its left and right faces,
// so its rank keeps the room beside it that the ordinary placement keeps
// (TableNodeGap), and so does a part of the scope that no connection joins to
// the rest beside another. With only the gap between other shapes, tables side
// by side leave the routes between their columns little or no way through, and
// a route that finds none is drawn as a straight line across the drawing. The
// tables keep the direction of the scope that holds them, and that scope keeps
// its own, down, whichever way the diagram runs.
//
// Running right, the nested trial's drawing can win over the ranked one
// (considerNestedTrialInstead), and it may stand the tables closer. Only the
// routes are checked there: the trial does not win with more routes drawn
// straight than the ranked drawing.
func TestBoundScopesKeepRoomBesideTables(t *testing.T) {
	skipSlowUnderRace(t, 8)
	t.Parallel()
	tables := []string{
		"user -> api.gate",
		"api: {gate -> auth}",
		"api.auth -> db.hub",
		"db.shape: hierarchy",
		"db.orders: {shape: sql_table; id: int; hub_id: int}",
		"db.items: {shape: sql_table; id: int; hub_id: int}",
		"db.prices: {shape: sql_table; id: int; hub_id: int}",
		"db.stock: {shape: sql_table; id: int; hub_id: int}",
		"db.hub: {shape: sql_table; id: int; name: string}",
		"db.orders.hub_id -> db.hub.id",
		"db.items.hub_id -> db.hub.id",
		"db.prices.hub_id -> db.hub.id",
		"db.stock.hub_id -> db.hub.id",
		"db.users: {shape: sql_table; id: int; team_id: int}",
		"db.teams: {shape: sql_table; id: int; org_id: int}",
		"db.orgs: {shape: sql_table; id: int}",
		"db.users.team_id -> db.teams.id",
		"db.teams.org_id -> db.orgs.id",
	}
	names := []string{"user", "api", "gate", "auth", "db", "orders", "items", "prices", "stock", "hub", "users", "teams", "orgs"}
	for _, s := range []boundSource{
		{"down", withKeyword(tables), names},
		{"right", withKeyword([]string{"direction: right"}, tables), names},
	} {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				requireKeywordScopesRanked(t, g)
				for _, e := range g.Edges {
					for i := 1; i < len(e.Route); i++ {
						if a, b := e.Route[i-1], e.Route[i]; math.Abs(a.X-b.X) > 1 && math.Abs(a.Y-b.Y) > 1 {
							t.Errorf("%s runs straight across the drawing from %v to %v", e.AbsID(), *a, *b)
							break
						}
					}
				}
				if s.name != "down" {
					return
				}
				var tables []*d2graph.Object
				for _, obj := range g.Objects {
					if obj.SQLTable != nil {
						tables = append(tables, obj)
					}
				}
				for i, a := range tables {
					for _, b := range tables[i+1:] {
						if a.TopLeft.Y >= b.TopLeft.Y+b.Height || b.TopLeft.Y >= a.TopLeft.Y+a.Height {
							continue
						}
						if gap := max(b.TopLeft.X-a.TopLeft.X-a.Width, a.TopLeft.X-b.TopLeft.X-b.Width); gap < layoutgraph.TableNodeGap-0.5 {
							t.Errorf("%s and %s stand side by side %.0f apart, want at least %d", a.AbsID(), b.AbsID(), gap, layoutgraph.TableNodeGap)
						}
					}
				}
			})
		}
	}
}

// A shape with a fixed position cannot move, so neither can the scopes that
// hold it: those are left as the ordinary placement drew them. Other scopes
// with the keyword are still ranked.
func TestBoundScopesLeavePinnedScopes(t *testing.T) {
	t.Parallel()
	const body = `ranked: {shape: hierarchy; p: {a -> b}; q: {c -> d}; p.b -> q.c}
held: {pin: {top: 400; left: 600}; spot}
ranked -> held.spot
`
	g := compileAndLayoutNestedTALA(t, "shape: hierarchy\n"+body)
	for _, back := range backwardInKeywordScopes(g) {
		if !strings.HasSuffix(back, "in the diagram, down") {
			t.Errorf("not forward outside the pinned scopes: %s", back)
		}
	}
	plain := compileAndLayoutNestedTALA(t, strings.ReplaceAll(body, "shape: hierarchy; ", ""))
	if got, want := *findObject(t, g, "held.pin").TopLeft, *findObject(t, plain, "held.pin").TopLeft; got != want {
		t.Errorf("the pinned shape is at %v, and at %v without the keyword", got, want)
	}
}

// The bound placement and its ranks are for the scopes the source writes the
// keyword on. A scope trial of the layout alternatives (rankedScopeTrial) sets
// the keyword on more scopes of its input while it runs, and there the nested
// placement stays a trial: with no trial left, it leaves the drawing as it is.
// Written, the same keyword ranks the scope with no trial left.
func TestScopeTrialsLeaveBoundPlacementOut(t *testing.T) {
	for _, tc := range []struct {
		name, source, keyword string
		// flip sets the keyword on the scope the way a scope trial does.
		flip func(t *testing.T, g *d2graph.Graph, input seedInput, graph *layoutgraph.Graph)
	}{
		{
			name:    "diagram",
			source:  "a -> b\nb -> box.p\nbox: {\n  p -> q\n}\n",
			keyword: "shape: hierarchy\n",
			flip: func(_ *testing.T, _ *d2graph.Graph, _ seedInput, graph *layoutgraph.Graph) {
				graph.IsRootHierarchy = true
			},
		},
		{
			name:    "container",
			source:  "outer: {\n  a -> b\n  b -> box.p\n  box: {\n    p -> q\n  }\n}\nc -> outer.a\n",
			keyword: "outer.shape: hierarchy\n",
			flip: func(t *testing.T, g *d2graph.Graph, input seedInput, graph *layoutgraph.Graph) {
				id := input.bindings.objectIDs[findObject(t, g, "outer")]
				for _, n := range graph.Nodes {
					if n.ID == id {
						n.ForceHierarchy = true
					}
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, input, _ := seedForTest(t, tc.source)
			flipped, err := layoutgraph.Clone(t.Context(), input.graph)
			if err != nil {
				t.Fatal(err)
			}
			tc.flip(t, g, input, flipped)
			flipped.MarkSharedInput()
			trial := seedInput{graph: flipped, bindings: input.bindings}
			completed, err := runSeed(t.Context(), trial, 1)
			if err != nil {
				t.Fatal(err)
			}
			incumbent, err := evaluateSeedResult(t.Context(), trial, completed)
			if err != nil {
				t.Fatal(err)
			}
			if !engine.HasBoundScopes(incumbent.graph) {
				t.Fatal("the scope would not be bound")
			}
			if boundRanks(incumbent.graph) != nil {
				t.Error("the trial's keyword has ranks")
			}
			budget := hierarchyTrialBudget(0)
			got, ranks, err := considerHierarchyPlacement(t.Context(), g, trial, incumbent, &budget)
			if err != nil {
				t.Fatal(err)
			}
			if got.graph != incumbent.graph || ranks != nil {
				t.Error("the trial's keyword was placed with no trial left")
			}

			g, input, incumbent = seedForTest(t, tc.keyword+tc.source)
			if boundRanks(incumbent.graph) == nil {
				t.Error("the written keyword has no ranks")
			}
			got, ranks, err = considerHierarchyPlacement(t.Context(), g, input, incumbent, &budget)
			if err != nil {
				t.Fatal(err)
			}
			if got.graph == incumbent.graph || ranks == nil {
				t.Error("the written keyword was not placed")
			}
		})
	}
}

// Passes after the nested placement must keep the ranks of the scopes it
// ranked: a refinement that draws more of their connections backward is not
// taken, and one that keeps them is. Laying the diagram out again from the
// seed, as some later passes do, stands for the first kind here. The final
// spacing passes keep ranked connections forward with bounds of their own
// (forwardRankedPairs).
func TestRefinementsKeepBoundRanks(t *testing.T) {
	t.Parallel()
	g, input, incumbent := seedForTest(t, "shape: hierarchy\ndirection: right\n"+strings.Join(threeBlocks, "\n"))
	ranks := engine.BoundRanks(incumbent.graph)
	if ranks == nil {
		t.Fatal("no bound scope")
	}
	if ranks.Backward(incumbent.graph) == 0 {
		t.Fatal("the seed already ranks the diagram")
	}
	budget := hierarchyTrialBudget(5)
	placed, _, err := considerHierarchyPlacement(t.Context(), g, input, incumbent, &budget)
	if err != nil {
		t.Fatal(err)
	}
	if back := ranks.Backward(placed.graph); back != 0 {
		t.Fatalf("the nested placement draws %d ranked connections backward", back)
	}
	ctx := hierarchy.WithRanks(t.Context(), ranks)
	kept, err := refineSeedResult(ctx, placed, func() (seedResult, error) { return incumbent, nil })
	if err != nil {
		t.Fatal(err)
	}
	if kept.graph != placed.graph {
		t.Error("a refinement that undoes the ranks was taken")
	}
	shifted, err := engine.CloneForPlacement(t.Context(), placed.graph)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range shifted.Nodes {
		n.TopLeft.X += 10
	}
	for _, e := range shifted.Edges {
		for _, p := range e.Points {
			p.X += 10
		}
	}
	taken, err := refineSeedResult(ctx, placed, func() (seedResult, error) { return evaluateSeedResult(t.Context(), input, shifted) })
	if err != nil {
		t.Fatal(err)
	}
	if taken.graph != shifted {
		t.Error("a refinement that keeps the ranks was not taken")
	}
}

// When the bound scopes cannot be ranked, here because the room the ranked
// scope needs would move a shape with a fixed position, the drawing takes the
// nested trial instead, as a drawing whose keywords bind no scope does, and no
// connection counts as ranked: no later pass is held to ranks that the
// drawing does not have.
func TestFailedBoundPlacementTakesTheTrial(t *testing.T) {
	t.Parallel()
	g, input, incumbent := seedForTest(t, `pin.top: 1500
pin.left: 300
box: {shape: hierarchy; m: {a -> b -> c}; n: {d -> e -> f}; k: {g -> h -> i}; m.c -> n.d; n.f -> k.g; m.a -> k.i}
start -> box
`)
	if !engine.HasBoundScopes(incumbent.graph) {
		t.Fatal("box is not bound")
	}
	if placed, err := placeBoundScopes(t.Context(), g, input, incumbent); err != nil || placed.graph != incumbent.graph {
		t.Fatalf("ranking box did not fail (err %v)", err)
	}
	budget := hierarchyTrialBudget(5)
	got, ranks, err := considerHierarchyPlacement(t.Context(), g, input, incumbent, &budget)
	if err != nil {
		t.Fatal(err)
	}
	if ranks != nil {
		t.Error("the failed placement counts as ranked")
	}
	if budget == 5 {
		t.Error("the nested trial was not tried")
	}
	budget = hierarchyTrialBudget(5)
	want, err := considerNestedHierarchy(t.Context(), g, input, incumbent, &budget)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(drawnBoxes(got.graph), drawnBoxes(want.graph)) {
		t.Error("the drawing is not the one the nested trial keeps")
	}
}

// A drawing too large for the bound placement takes the nested trial, as one
// whose placement fails, and nothing counts as ranked. Box is a scope the
// placement ranks; the chain and the shapes beside it take the drawing past
// the placement's size.
func TestLargeDrawingsTakeTheTrial(t *testing.T) {
	skipSlowUnderRace(t, 53)
	t.Parallel()
	var source strings.Builder
	source.WriteString("box: {shape: hierarchy; m: {a -> b}; n: {c -> d}; m.b -> n.c}\n")
	for i := range 71 {
		fmt.Fprintf(&source, "s%d -> s%d\n", i, i+1)
	}
	for i := range 49 {
		fmt.Fprintf(&source, "lone%d\n", i)
	}
	g, input, incumbent := seedForTest(t, source.String())
	if boundPlacementFits(incumbent.graph) {
		t.Fatalf("%d shapes and %d connections fit the bound placement", len(incumbent.graph.Nodes), len(incumbent.graph.Edges))
	}
	if placed, err := placeBoundScopes(t.Context(), g, input, incumbent); err != nil || placed.graph == incumbent.graph {
		t.Fatalf("box is not ranked when its placement runs (err %v)", err)
	}
	budget := hierarchyTrialBudget(5)
	got, ranks, err := considerHierarchyPlacement(t.Context(), g, input, incumbent, &budget)
	if err != nil {
		t.Fatal(err)
	}
	if ranks != nil {
		t.Error("the large drawing counts as ranked")
	}
	budget = hierarchyTrialBudget(5)
	want, err := considerNestedHierarchy(t.Context(), g, input, incumbent, &budget)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(drawnBoxes(got.graph), drawnBoxes(want.graph)) {
		t.Error("the drawing is not the one the nested trial keeps")
	}
}

// The bound placement takes drawings up to the size of 100 shapes and 120
// connections, by shapes squared times connections.
func TestBoundPlacementFits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		nodes, edges int
		fits         bool
	}{
		{100, 120, true},
		{100, 121, false},
		{128, 73, true},
		{128, 74, false},
		{50, 256, true},
		{128, 256, false},
	} {
		g := &layoutgraph.Graph{Nodes: make([]*layoutgraph.Node, tc.nodes), Edges: make([]*layoutgraph.Edge, tc.edges)}
		if got := boundPlacementFits(g); got != tc.fits {
			t.Errorf("%d shapes and %d connections: fits %v, want %v", tc.nodes, tc.edges, got, tc.fits)
		}
	}
}

// The bound placement takes the lined-up ranks when the plain ranks hide an
// end that the lined-up ones show, at no more than one crossing inside for
// each end shown (plainHidesEnds): ranked plainly, this diagram from the
// generator brings the connections from both shapes in worker to one point on
// top of orders, where one arrowhead hides the other; lined up, report stands
// over orders and the three connections end apart.
func TestBoundScopesShowEndsThePlainRanksHide(t *testing.T) {
	t.Parallel()
	s := boundSource{"hidden", []string{
		"shape: hierarchy",
		"events: {shape: hierarchy; worker {ingest; server}; report; router; report <-> worker; worker.ingest -> router}",
		"parser: {shape: hierarchy; orders}",
		"events.report -> parser.orders",
		"events.worker.ingest -> parser.orders",
		"events.worker.server -> parser.orders",
	}, []string{"events", "worker", "ingest", "server", "report", "router", "parser", "orders"}}
	for variant, source := range s.variants() {
		t.Run(variant, func(t *testing.T) {
			t.Parallel()
			g := compileAndLayoutBoundTALA(t, source)
			requireKeywordScopesRanked(t, g)
			lg := layoutgraph.NewGraph()
			if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
				t.Fatal(err)
			}
			m, err := quality.Inspect(t.Context(), lg)
			if err != nil {
				t.Fatal(err)
			}
			if m.HiddenTerminals != 0 {
				t.Errorf("%d hidden ends, want none", m.HiddenTerminals)
			}
		})
	}
}

// drawnBoxes returns the box of each shape of graph.
func drawnBoxes(graph *layoutgraph.Graph) map[layoutgraph.EntityID][4]float64 {
	out := make(map[layoutgraph.EntityID][4]float64)
	for _, n := range graph.Nodes {
		out[n.ID] = [4]float64{n.TopLeft.X, n.TopLeft.Y, n.Width, n.Height}
	}
	return out
}

// A pass that lays the diagram out again and keeps the new drawing returns
// the connections that the new drawing's bound scopes rank, and the passes
// after it are held to those. A new drawing whose own bound placement brings
// none, as when that placement fails, keeps the ranks of the drawing it
// replaced, and one that draws more of those backward does not replace it.
// Each case holds the drawing it may replace to ranks that the new drawing
// does not bring. In the first two they are empty, and the flows of
// TestTwoWayFlowIsNotACrossedColumn and TestInterfaceAnchorsDirectCrossings
// win. In the other two they are those of the diagram with the keyword
// written, running down and right, and the new drawing, laid out from the
// diagram without it, draws more of them backward than the drawing it would
// replace: the keyword's drawing in the first, the plain one in the second.
func TestReRunWinnersKeepTheRanksTheyReplace(t *testing.T) {
	skipSlowUnderRace(t, 14)
	t.Parallel()
	twoWay := `portal -> reports.check
portal <-> reports.plan
reports.check -> support.load
reports.check -> support.post
reports.check -> support.queue
reports.plan -> support.queue
`
	anchors := `App {
  A -- B -- C -- D -- E
}
Store {
  A -- B
}
App.C %[1]s Store.B
App.C %[1]s Store.A
App.A %[1]s Store.A
App.E %[1]s Store.A
`
	blocks := strings.Join(fourBlocks, "\n") + "\n"
	directed := fmt.Sprintf(anchors, "->")
	twoWayRerun := func(t *testing.T, g *d2graph.Graph, input seedInput, seeds []int64, concurrency int, best seedResult, ranks *hierarchy.Ranks) (seedResult, *hierarchy.Ranks) {
		return considerTwoWayFlows(t.Context(), g, input, seeds, concurrency, best, ranks)
	}
	anchorRerun := func(t *testing.T, g *d2graph.Graph, input seedInput, seeds []int64, _ int, best seedResult, ranks *hierarchy.Ranks) (seedResult, *hierarchy.Ranks) {
		kept, keptRanks, err := considerInterfaceAnchors(t.Context(), g, input, seeds, best, ranks)
		if err != nil {
			t.Fatal(err)
		}
		return kept, keptRanks
	}
	for _, tc := range []struct {
		name string
		// source is laid out again, from the drawing of replaced, held to
		// the ranks of ranked, empty when ranked is empty.
		source, replaced, ranked string
		// stretch runs the elastic stretch on the drawing first, as the
		// layout does before the anchor trial.
		stretch bool
		wins    bool
		// rerun lays the diagram out again from best and returns the drawing
		// it keeps with its ranks, given ranks for best.
		rerun func(t *testing.T, g *d2graph.Graph, input seedInput, seeds []int64, concurrency int, best seedResult, ranks *hierarchy.Ranks) (seedResult, *hierarchy.Ranks)
	}{
		{name: "two-way flow wins", source: twoWay, replaced: twoWay, wins: true, rerun: twoWayRerun},
		{name: "interface anchors win", source: fmt.Sprintf(anchors, "--"), replaced: fmt.Sprintf(anchors, "--"), stretch: true, wins: true, rerun: anchorRerun},
		{name: "two-way flow loses", source: blocks, replaced: "shape: hierarchy\n" + blocks, ranked: "shape: hierarchy\n" + blocks, rerun: twoWayRerun},
		{name: "interface anchors lose", source: directed, replaced: directed, ranked: "shape: hierarchy\ndirection: right\n" + directed, stretch: true, rerun: anchorRerun},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			drawing := func(source string) (seedResult, *hierarchy.Ranks) {
				g, input, _ := seedForTest(t, source)
				seeds, concurrency, err := layoutPlan(g, nil)
				if err != nil {
					t.Fatal(err)
				}
				var found atomic.Bool
				ctx := hierarchy.WithTwoWayFlows(t.Context(), &found)
				best, err := runLocalSeeds(ctx, input, seeds, concurrency)
				if err != nil {
					t.Fatal(err)
				}
				ranks, err := finishLayout(ctx, g, input, &best)
				if err != nil {
					t.Fatal(err)
				}
				if tc.stretch {
					if best, err = considerElasticStretch(t.Context(), g, input, best); err != nil {
						t.Fatal(err)
					}
				}
				return best, ranks
			}
			best, _ := drawing(tc.replaced)
			given := &hierarchy.Ranks{}
			if tc.ranked != "" {
				if _, given = drawing(tc.ranked); given == nil {
					t.Fatal("the diagram with the keyword ranks nothing")
				}
			}
			g, input, _ := seedForTest(t, tc.source)
			seeds, concurrency, err := layoutPlan(g, nil)
			if err != nil {
				t.Fatal(err)
			}
			kept, ranks := tc.rerun(t, g, input, seeds, concurrency, best, given)
			if tc.wins && kept.graph == best.graph {
				t.Fatal("the drawing laid out again did not win")
			}
			if back, was := given.Backward(kept.graph), given.Backward(best.graph); back > was {
				t.Errorf("the drawing kept draws %d ranked connections backward, the one it replaced %d", back, was)
			}
			if ranks != given {
				t.Errorf("the drawing kept came with ranks %p, not with those of the drawing it replaced", ranks)
			}
		})
	}
}

// seedForTest compiles source and lays it out with one seed, before the
// passes that finish a layout.
func seedForTest(t *testing.T, source string) (*d2graph.Graph, seedInput, seedResult) {
	t.Helper()
	g, _, err := d2compiler.Compile("bound.d2", strings.NewReader(source), nil)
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
	return g, input, incumbent
}

// The keyword ranks only the scope it is written on. A container without it
// takes part in the ranks as one block and keeps the arrangement that the
// drawing gave its inside; one with the keyword is ranked inside by its own.
// The rings below are no layered drawing: ranked, each would turn into a
// column. In bound, the diagram's ranking of single shapes gives up on loop,
// so the nested placement ranks the diagram; in trial, nothing joins loop to
// its siblings, so that ranking holds and the nested placement is a trial.
func TestKeywordStopsAtItsScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source string }{
		{"bound", `shape: hierarchy
loop: {n1 -- n2; n2 -- n3; n3 -- n4; n4 -- n1; n1 -> n5}
kw: {shape: hierarchy; u -> v; w -> v}
loop -> mid
mid -> kw.u
kw.v -> last
`},
		{"trial", `shape: hierarchy
first -> mid -> last
loop: {n1 -- n2; n2 -- n3; n3 -- n4; n4 -- n1; n1 -> n5}
kw: {shape: hierarchy; u -> v; w -> v}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, input, incumbent := seedForTest(t, tc.source)
			placed, _, err := engine.NestedHierarchyCandidate(t.Context(), incumbent.graph, nil, false)
			if tc.name == "bound" {
				budget := hierarchyTrialBudget(5)
				var result seedResult
				result, _, err = considerHierarchyPlacement(t.Context(), g, input, incumbent, &budget)
				placed = result.graph
			}
			if err != nil {
				t.Fatal(err)
			}
			if placed == incumbent.graph {
				t.Fatal("the nested placement changed nothing")
			}
			node := func(graph *layoutgraph.Graph, id string) *layoutgraph.Node {
				obj := findObject(t, g, id)
				for _, n := range graph.Nodes {
					if n.ID == input.bindings.objectIDs[obj] {
						return n
					}
				}
				t.Fatalf("no node for %s", id)
				return nil
			}
			// loop keeps its inside: each shape in it moved as much as loop.
			was, now := node(incumbent.graph, "loop"), node(placed, "loop")
			for _, id := range []string{"loop.n1", "loop.n2", "loop.n3", "loop.n4", "loop.n5"} {
				a, b := node(incumbent.graph, id), node(placed, id)
				dx := (b.TopLeft.X - now.TopLeft.X) - (a.TopLeft.X - was.TopLeft.X)
				dy := (b.TopLeft.Y - now.TopLeft.Y) - (a.TopLeft.Y - was.TopLeft.Y)
				if math.Abs(dx) > 0.5 || math.Abs(dy) > 0.5 {
					t.Errorf("%s moved by %.1f, %.1f inside loop, which has no keyword", id, dx, dy)
				}
			}
			// kw is ranked inside, down.
			u, v, w := node(placed, "kw.u"), node(placed, "kw.v"), node(placed, "kw.w")
			for _, tail := range []*layoutgraph.Node{u, w} {
				if v.TopLeft.Y < tail.TopLeft.Y+tail.Height-1 {
					t.Errorf("kw.v at %v is not below its tail at %v", *v.TopLeft, *tail.TopLeft)
				}
			}
		})
	}
}

// A scope with the keyword inside a container without it keeps its ranks when
// the placement of a scope around it turns that scope over to run its own
// connections down: the turn moves the scope as one block, as it moves a
// container with a direction of its own. In the first diagram nothing else
// has the keyword, so no scope is bound; in the second the outer container
// has it too, and the container between them is one of its blocks.
func TestKeywordScopeKeepsItsRanksWhenTheScopeAroundTurns(t *testing.T) {
	skipSlowUnderRace(t, 13)
	t.Parallel()
	names := []string{"outer", "far", "box", "mid", "inner", "start", "p", "q", "a", "b", "c", "s", "w"}
	outer := "outer: {far; box: {label: box calls; p; q: q stores checks; p -> q}; " +
		"mid: {label: mid stores; a -> b -> c; b -> inner.s; " +
		"inner: {shape: hierarchy; s: s sends calls feeds stores; w: w loads writes sends sends; s -> w}}}"
	around := []string{
		"outer.mid.inner.s -> outer.far: feeds",
		"outer.mid.c -> outer.box.q",
		"outer.box.q <- outer.far",
		"outer.mid.inner.s -> outer.far: loads",
		"start -> outer",
	}
	sources := []boundSource{
		{"no scope bound", append([]string{"direction: down", outer}, around...), names},
		{"bound scope around", append([]string{"direction: down", "outer.shape: hierarchy", outer}, around...), names},
	}
	for _, s := range sources {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				requireKeywordScopesRanked(t, compileAndLayoutNestedTALA(t, source))
			})
		}
	}
}

// The connections of a scope with the keyword vote on the turn of the scope
// around it, though the turn leaves that scope's ranks as they are. Without
// their vote the diagram, whose own connections have no arrows, turns across
// by their written order, and the turn sent auth past the side of core: the
// labels written outside read and write stay on their left, and core's inside
// is moved back by its extent with them.
func TestKeywordScopesVoteOnTheTurnAround(t *testing.T) {
	t.Parallel()
	names := []string{"web", "app", "db", "site", "log", "cdn", "core", "auth", "read", "write", "mail"}
	lines := []string{
		"web", "app", "db",
		"site.shape: hierarchy", "site.log", "site.cdn",
		"site.core.shape: hierarchy", "site.core.auth",
		"site.core.read", "site.core.read.label.near: outside-left-center", "site.core.read.label: reads what comes in",
		"site.core.write", "site.core.write.label.near: outside-left-center", "site.core.write.label: writes what goes out",
		"site.core.mail",
		"site.core.auth -- web",
		"site.core.read -> site.core.mail",
		"app -- site.cdn",
	}
	for variant, source := range (boundSource{"vote", lines, names}).variants() {
		t.Run(variant, func(t *testing.T) {
			t.Parallel()
			g := compileAndLayoutNestedTALA(t, source)
			requireContainersHoldChildren(t, g)
			requireKeywordScopesRanked(t, g)
		})
	}
}

// A scope with shape: hierarchy keeps each of its blocks whole, at its own
// size, when a cycle of the scope's connections runs through one: here box,
// b and c. Spreading box over the scope's ranks would turn that cycle into a
// path, but box would stretch over the ranks of b and c and hold them as an
// empty band between p and q.
func TestKeywordScopeKeepsBlocksWhole(t *testing.T) {
	t.Parallel()
	names := []string{"outer", "box", "p", "q", "b", "c"}
	cycle := []string{"box: {p; q}", "box.p -> b", "b -> c", "c -> box.q"}
	sources := []struct {
		boundSource
		scope []string // path to the scope with the keyword
	}{
		{boundSource{"diagram runs down", append([]string{"direction: down", "shape: hierarchy"}, cycle...), names}, nil},
		{boundSource{"diagram runs right", append([]string{"direction: right", "shape: hierarchy"}, cycle...), names}, nil},
		{boundSource{"container runs down", []string{"outer: {shape: hierarchy; direction: down; " + strings.Join(cycle, "; ") + "}"}, names}, []string{"outer"}},
	}
	for _, s := range sources {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				box := findNamed(t, g, append(slices.Clone(s.scope), "box")...)
				p := findNamed(t, g, append(slices.Clone(s.scope), "box", "p")...)
				q := findNamed(t, g, append(slices.Clone(s.scope), "box", "q")...)
				// The room between p and q along the way the scope runs.
				pLo, pHi, qLo, qHi := p.TopLeft.Y, p.TopLeft.Y+p.Height, q.TopLeft.Y, q.TopLeft.Y+q.Height
				if strings.Contains(source, "direction: right") {
					pLo, pHi, qLo, qHi = p.TopLeft.X, p.TopLeft.X+p.Width, q.TopLeft.X, q.TopLeft.X+q.Width
				}
				if band := max(qLo-pHi, pLo-qHi); band > 2*layoutgraph.ConnectedNodeGap {
					t.Errorf("%s holds an empty band of %.0f between p and q (box %.0fx%.0f)", box.AbsID(), band, box.Width, box.Height)
				}
			})
		}
	}
}

// A scope with shape: hierarchy that the ranking of single shapes ranks is
// laid out again with a bound scope it connects into. Here the diagram ranks
// three people beside app, a scope that ranking gives up on: it holds q, a
// container with connections inside. Laying app out again ranks t1, t2 and t3
// in an order of its own. Kept as first placed, the diagram left the people
// where the tasks had been, the other way round in two of the three namings,
// so that their connections crossed.
func TestScopesAroundABoundScopeFollowIt(t *testing.T) {
	skipSlowUnderRace(t, 3)
	t.Parallel()
	s := boundSource{"people beside app", append([]string{"direction: right", "shape: hierarchy"}, peopleBesideApp("")...), peopleBesideAppNames}
	for variant, source := range s.variants() {
		t.Run(variant, func(t *testing.T) {
			t.Parallel()
			g := compileAndLayoutNestedTALA(t, source)
			if n := countD2RouteCrossings(g); n > 0 {
				t.Errorf("connections cross %d times", n)
			}
			// The people stand in the order of their tasks, down the column
			// beside app.
			var people, tasks []float64
			for _, i := range []string{"1", "2", "3"} {
				person, task := findNamed(t, g, "u"+i), findNamed(t, g, "app", "t"+i)
				people = append(people, person.TopLeft.Y+person.Height/2)
				tasks = append(tasks, task.TopLeft.Y+task.Height/2)
			}
			for i := 1; i < len(people); i++ {
				if (people[i] > people[i-1]) != (tasks[i] > tasks[i-1]) {
					t.Errorf("the people stand at %.0f, against the order of their tasks at %.0f", people, tasks)
					break
				}
			}
		})
	}
}

// peopleBesideApp is the diagram of TestScopesAroundABoundScopeFollowIt
// without its first lines: three people beside app, a scope with the keyword
// that holds q, another. The people connect to app's tasks; around is put
// before app's path, "mid." for a container around app.
func peopleBesideApp(around string) []string {
	return []string{
		"u1: {shape: person; style.multiple: true; style.font-size: 28}",
		"u2: {shape: person; style.multiple: true; style.font-size: 28}",
		"u3: {shape: person; style.multiple: true; style.font-size: 28}",
		"u1 -> " + around + "app.t1: make job {style.font-size: 28}",
		"u2 -> " + around + "app.t2: make job {style.font-size: 28}",
		"u3 -> " + around + "app.t3: make job {style.font-size: 28}",
		around + "app: {shape: hierarchy; direction: right; " +
			"t1: {style.multiple: true; style.font-size: 32}; " +
			"t2: {style.multiple: true; style.font-size: 32}; " +
			"t3: {style.multiple: true; style.font-size: 32}; " +
			"q: {shape: hierarchy; direction: right; p -> d -> c}; " +
			"t1 -> q.p: push; t2 -> q.p: push; t3 -> q.p: push; " +
			"q.c -> w1: hands out; q.c -> w2: hands out; q.c -> w3: hands out; q.c -> w4: hands out}",
	}
}

var peopleBesideAppNames = []string{"u1", "u2", "u3", "app", "t1", "t2", "t3", "q", "p", "d", "c", "w1", "w2", "w3", "w4"}

// Where the nested trial's drawing keeps what the keyword asks too, it can win
// over the ranked one (considerNestedTrialInstead). The diagram of
// TestScopesAroundABoundScopeFollowIt is drawn here without the keyword on the
// diagram, and again with a container without it around app. The people then
// stand in a scope that nothing lays out again with app: ranked again, app's
// tasks moved and the people stayed where the tasks had been first, so that
// two or three of their connections crossed. The nested trial lays out the
// people with the tasks, and keeps app and q ranked.
func TestNestedTrialWinsWhereItKeepsTheKeyword(t *testing.T) {
	skipSlowUnderRace(t, 9)
	t.Parallel()
	for _, s := range []boundSource{
		{"plain diagram", append([]string{"direction: right"}, peopleBesideApp("")...), peopleBesideAppNames},
		{"plain container", append([]string{"direction: right"}, peopleBesideApp("mid.")...), append([]string{"mid"}, peopleBesideAppNames...)},
	} {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutNestedTALA(t, source)
				requireKeywordScopesRanked(t, g)
				if n := countD2RouteCrossings(g); n > 0 {
					t.Errorf("connections cross %d times", n)
				}
			})
		}
	}
}

// The nested trial's drawing does not win where it breaks what the keyword
// asks (considerNestedTrialInstead), however well it scores. The diagram ranks
// dill and plot, a container with connections inside: dill's connection into
// plot runs down. The nested trial stands dill beside plot instead, in a
// drawing that scores better and that the trial's judge would take.
func TestNestedTrialLosesWhereItBreaksTheKeyword(t *testing.T) {
	t.Parallel()
	g := compileAndLayoutNestedTALA(t, `shape: hierarchy
plot.fir.shape: hierarchy
plot.fir.fern -> plot.fir.rye
plot.fir.fern -- plot.fir.ivy
dill -> plot.fir.rye
plot.oak.leek -> plot.fir.fern
plot.oak.leek -- plot.box
plot.fir.rye -> plot.fir.ivy
plot.oak.leek -> plot.fir.fern
`)
	requireKeywordScopesRanked(t, g)
}

// The arrows of a cycle cannot all run forward. The ranked drawing turns as few
// of them as it can, and the nested trial's drawing does not win where it turns
// more (considerNestedTrialInstead). The diagram ranks plot, a container with
// a connection inside, and oak, joined by an arrow each way. Ranked, oak stands
// above plot and only the arrow up from plot runs backward. The nested trial
// stands oak beside plot, where neither arrow runs forward, in a drawing that
// scores better and that the trial's judge would take.
func TestNestedTrialTurnsNoMoreOfACycle(t *testing.T) {
	t.Parallel()
	g := compileAndLayoutNestedTALA(t, `shape: hierarchy
plot.oat.box -> oak
plot.sage.bean -> plot.oat.box
oak -> plot.oat.bay
`)
	plot, oak := findNamed(t, g, "plot"), findNamed(t, g, "oak")
	if !drawnForwardIn("down", plot, oak) && !drawnForwardIn("down", oak, plot) {
		t.Errorf("oak at %v stands beside plot at %v: neither arrow between them runs forward", *oak.TopLeft, *plot.TopLeft)
	}
}

// The nested trial's drawing does not win where it turns an undirected
// connection of a ranked scope against the order it is written in, though it
// draws every ranked arrow forward (considerNestedTrialInstead, Ranks.Holds).
// The diagram ranks yew, plot, a container with connections inside, and moss.
// yew -- plot.ash.leek is written yew first, so yew stands above plot, and
// plot.ash.leek -> moss runs down from plot. The nested trial stands plot
// above yew and moss, in a drawing that scores better and that the trial's
// judge would take.
func TestNestedTrialLosesWhereItTurnsAnUndirectedConnection(t *testing.T) {
	t.Parallel()
	g := compileAndLayoutNestedTALA(t, `shape: hierarchy
plot.direction: right
plot.ash.shape: hierarchy
plot.ash.ivy -> plot.fern
yew -- plot.ash.leek
plot.bay -> plot.ash.leek
plot.ash.leek -> moss
`)
	yew, plot := findNamed(t, g, "yew"), findNamed(t, g, "plot")
	if !drawnForwardIn("down", yew, plot) {
		t.Errorf("plot at %v does not stand below yew at %v, as yew -- plot.ash.leek is written", *plot.TopLeft, *yew.TopLeft)
	}
}

func findObject(t *testing.T, g *d2graph.Graph, id string) *d2graph.Object {
	t.Helper()
	for _, obj := range g.Objects {
		if obj.AbsID() == id {
			return obj
		}
	}
	t.Fatalf("no shape %s", id)
	return nil
}

// A connection between blocks in successive ranks runs through the channel
// between them, so it leaves the upper block through the face that looks the
// way the scope runs. A frame with the keyword runs down unless it has a
// direction of its own, though the diagram runs right; one that a scope trial
// marks with the keyword runs right like the diagram.
func TestNestedChannelsFollowTheScopeDirection(t *testing.T) {
	t.Parallel()
	const blocks = "a: {x}; b: {y}; c: {z}; a.x -> b.y; a.x -> c.z"
	for _, tc := range []struct {
		name, source string
		// trial marks frame with the keyword in the graph only, as a scope
		// trial does, and builds the candidate such a trial builds.
		trial bool
		// down says whether the routes from a.x leave a through its bottom,
		// else through its right.
		down bool
	}{
		{"keyword on the diagram and the frame", "shape: hierarchy\ndirection: right\nr -> frame.a.x\nframe: {shape: hierarchy; " + blocks + "}\n", false, true},
		{"keyword on the frame", "direction: right\nr -> frame.a.x\nframe: {shape: hierarchy; " + blocks + "}\n", false, true},
		{"keyword and a direction on the frame", "direction: down\nr -> frame.a.x\nframe: {shape: hierarchy; direction: right; " + blocks + "}\n", false, false},
		{"frame marked by a trial", "direction: right\nr -> frame.a.x\nframe: {" + blocks + "}\n", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, input, incumbent := seedForTest(t, tc.source)
			node := func(graph *layoutgraph.Graph, id string) *layoutgraph.Node {
				obj := findObject(t, g, id)
				for _, n := range graph.Nodes {
					if n.ID == input.bindings.objectIDs[obj] {
						return n
					}
				}
				t.Fatalf("no node for %s", id)
				return nil
			}
			ctx := t.Context()
			var placed *layoutgraph.Graph
			var err error
			if tc.trial {
				node(incumbent.graph, "frame").ForceHierarchy = true
				placed, _, err = engine.NestedHierarchyCandidate(ctx, incumbent.graph, nil, false)
			} else {
				budget := hierarchyTrialBudget(5)
				var result seedResult
				result, _, err = considerHierarchyPlacement(ctx, g, input, incumbent, &budget)
				placed = result.graph
			}
			if err != nil {
				t.Fatal(err)
			}
			if placed == incumbent.graph {
				t.Fatal("the nested placement changed nothing")
			}
			a, x := node(placed, "frame.a"), node(placed, "frame.a.x")
			inA := func(p *geo.Point) bool {
				return p.X >= a.TopLeft.X && p.X <= a.TopLeft.X+a.Width && p.Y >= a.TopLeft.Y && p.Y <= a.TopLeft.Y+a.Height
			}
			routes := 0
			for _, edge := range placed.Edges {
				if edge.From != x {
					continue
				}
				routes++
				to := fmt.Sprint(edge.To.ID)
				if edge.To.D2ID != nil {
					to = *edge.To.D2ID
				}
				for i := 1; i < len(edge.Points); i++ {
					p, q := edge.Points[i-1], edge.Points[i]
					if inA(q) {
						continue
					}
					if tc.down && (p.X != q.X || q.Y <= a.TopLeft.Y+a.Height) {
						t.Errorf("the route to %s leaves a at %v, %vx%v on %v -> %v, not through its bottom", to, *a.TopLeft, a.Width, a.Height, *p, *q)
					}
					if !tc.down && (p.Y != q.Y || q.X <= a.TopLeft.X+a.Width) {
						t.Errorf("the route to %s leaves a at %v, %vx%v on %v -> %v, not through its right", to, *a.TopLeft, a.Width, a.Height, *p, *q)
					}
					break
				}
			}
			if routes != 2 {
				t.Fatalf("%d routes from a.x, want 2", routes)
			}
		})
	}
}
