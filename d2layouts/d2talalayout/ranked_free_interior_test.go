package d2talalayout_test

import (
	"math"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
)

// In a diagram ranked by layout: hierarchical, a container whose contents have
// no connections keeps them in a row: alignment must not spread them over
// the span its connections give it.
func TestRankedRootKeepsUnconnectedContentsTogether(t *testing.T) {
	type diagram struct {
		containers []string
		edges      []string
		free       []string
	}
	block := func(name string, children ...string) string {
		return name + ": {\n  " + strings.Join(children, "\n  ") + "\n}"
	}
	nested := func(name string, inner ...string) string {
		return name + ": {\n" + strings.Join(inner, "\n") + "\n}"
	}
	diagrams := map[string]diagram{
		"four_groups": {
			containers: []string{
				nested("loom",
					block("warp", "a1", "a2"),
					block("weft", "b1", "b2"),
					block("heddle", "c1"),
					block("reed", "d1", "d2", "d3")),
				block("shuttle", "s1"),
				block("beam", "e1", "e2"),
				block("cloth", "k1", "k2", "k3", "k4", "k5", "k6"),
			},
			edges: []string{
				"loom -> shuttle", "loom -> beam", "loom -> cloth",
				"shuttle -> beam", "shuttle -> cloth", "beam -> cloth",
			},
			free: []string{"loom", "cloth"},
		},
		"uneven_groups": {
			containers: []string{
				nested("pier",
					block("berth", "b1", "b2", "b3", "b4", "b5"),
					block("jetty", "j1"),
					block("slipway", "s1", "s2")),
				block("tug", "t1"),
				block("crane", "c1", "c2"),
				block("yard", "y1", "y2", "y3", "y4", "y5", "y6", "y7", "y8"),
			},
			edges: []string{
				"pier -> tug", "pier -> crane", "pier -> yard",
				"tug -> crane", "crane -> yard", "tug -> yard",
			},
			free: []string{"pier", "yard"},
		},
		// Connections that skip levels: alignment places their waypoints far
		// from the containers. The guard leaves waypoints out, since the
		// router lays those connections out again.
		"long_connections": {
			containers: []string{
				nested("roof",
					block("vane", "v1", "v2"),
					block("loft", "o1", "o2", "o3"),
					block("eave", "e1", "e2", "e3", "e4")),
				block("stair", "x1"),
				nested("wing",
					block("hall", "h1", "h2"),
					block("room", "q1", "q2", "q3")),
				block("porch", "p1", "p2"),
				block("cellar", "z1", "z2", "z3", "z4", "z5", "z6"),
			},
			edges: []string{
				"roof -> stair", "stair -> wing", "stair -> porch", "roof -> wing",
				"roof -> porch", "roof -> cellar", "wing -> cellar", "porch -> cellar",
			},
			free: []string{"roof", "wing"},
		},
	}
	for name, d := range diagrams {
		for _, direction := range []string{"down", "right"} {
			for _, order := range []string{"containers_first", "edges_first", "reversed"} {
				t.Run(name+"/"+direction+"/"+order, func(t *testing.T) {
					t.Parallel()
					var lines []string
					switch order {
					case "containers_first":
						lines = append(append(lines, d.containers...), d.edges...)
					case "edges_first":
						lines = append(append(lines, d.edges...), d.containers...)
					case "reversed":
						for i := len(d.containers) - 1; i >= 0; i-- {
							lines = append(lines, d.containers[i])
						}
						for i := len(d.edges) - 1; i >= 0; i-- {
							lines = append(lines, d.edges[i])
						}
					}
					source := "layout: hierarchical\ndirection: " + direction + "\n" + strings.Join(lines, "\n") + "\n"
					diagram := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
					for _, id := range d.free {
						if gap := widestChildGap(diagram, id, direction == "right"); gap > 61 {
							t.Errorf("%s: neighboring contents %dpx apart, want at most the 60px sibling gap", id, gap)
						}
					}
					if t.Failed() {
						t.Logf("source:\n%s", source)
					}
				})
			}
		}
	}
}

// widestChildGap is the widest gap between neighboring children of
// container id, across the flow.
func widestChildGap(d *d2target.Diagram, id string, horizontal bool) int {
	var children []d2target.Shape
	for _, s := range d.Shapes {
		if strings.HasPrefix(s.ID, id+".") && !strings.Contains(s.ID[len(id)+1:], ".") {
			children = append(children, s)
		}
	}
	start := func(s d2target.Shape) int {
		if horizontal {
			return s.Pos.Y
		}
		return s.Pos.X
	}
	size := func(s d2target.Shape) int {
		if horizontal {
			return s.Height
		}
		return s.Width
	}
	sort.Slice(children, func(i, j int) bool { return start(children[i]) < start(children[j]) })
	widest := 0
	for i := 1; i < len(children); i++ {
		widest = max(widest, start(children[i])-start(children[i-1])-size(children[i-1]))
	}
	return widest
}

// Alignment places the shapes a container connects to against its spread
// contents. Where narrowing the container would leave such a shape beyond
// it, its connection would leave through the container's side, so the
// contents keep the room alignment gave them.
func TestRankedRootCompactionKeepsConnectionsOnFlowFaces(t *testing.T) {
	type naming struct{ hub, a, b, c, d string }
	namings := map[string]naming{
		"short": {"t", "u", "k", "d", "w"},
		"words": {"hub", "users", "kinds", "docs", "web"},
	}
	for name, n := range namings {
		lines := []string{
			n.d + ": {\n  p2\n  n3\n}",
			n.hub + " -> " + n.a + ": ok",
			n.a + ": {\n  m3\n  t3\n  i3\n  p3\n  n4\n}",
			n.hub + " -> " + n.b + ": yes",
			n.hub + " -> " + n.c + ": no",
			n.hub + " -> " + n.d,
			n.hub + ": {\n  s0: {\n    n1\n    m1\n    t1\n    i1\n  }\n  s1: {\n    p1\n    n2\n  }\n  s2: {\n    m2\n    t2\n    i2\n  }\n}",
			n.b + ": {\n  s0: {\n    m4\n  }\n  s1: {\n    t4\n    i4\n  }\n}",
			n.c + " -> " + n.d,
		}
		for _, direction := range []string{"down", "right"} {
			for _, order := range []string{"as_written", "reversed"} {
				t.Run(name+"/"+direction+"/"+order, func(t *testing.T) {
					t.Parallel()
					written := append([]string(nil), lines...)
					if order == "reversed" {
						slices.Reverse(written)
					}
					source := "layout: hierarchical\ndirection: " + direction + "\n" + strings.Join(written, "\n") + "\n"
					diagram := compileRoutingDiagram(t, testLogCtx(t), source, 1, nil)
					hub, ok := shapeMap(diagram)[n.hub]
					if !ok {
						t.Fatalf("missing %s", n.hub)
					}
					for _, c := range diagram.Connections {
						if c.Src != n.hub || len(c.Route) == 0 {
							continue
						}
						start := c.Route[0]
						onFace := math.Abs(start.Y-float64(hub.Pos.Y+hub.Height)) <= 1
						if direction == "right" {
							onFace = math.Abs(start.X-float64(hub.Pos.X+hub.Width)) <= 1
						}
						if !onFace {
							t.Errorf("%s leaves %s at (%.0f, %.0f), not through its %s face", c.ID, n.hub, start.X, start.Y, direction)
						}
					}
					if t.Failed() {
						t.Logf("source:\n%s", source)
					}
				})
			}
		}
	}
}

// Nested placement lays the scopes nested in the diagram out again and scores
// its candidates against each other. Compacting the contents of those scopes
// changes the candidates, and here a candidate won that ran every connection
// from the first group up into the second.
func TestRankedRootCompactionKeepsNestedScopesForward(t *testing.T) {
	groups := []string{
		"logs4: {\n  audit4\n  admin\n  orders\n}",
		"host: {\n  billing3: {\n    api4\n    report4\n    gateway4\n" +
			"    media4: { cdn3: { unit }; audit2: { unit } }\n" +
			"    metrics4: { logs2: { unit }; admin4: { unit } }\n" +
			"    export3: { worker4: { unit }; ledger4: { unit } }\n  }\n}",
	}
	boxesOnly := "host: {\n  billing3: {\n" +
		"    media4: { cdn3: { unit }; audit2: { unit } }\n" +
		"    metrics4: { logs2: { unit }; admin4: { unit } }\n" +
		"    export3: { worker4: { unit }; ledger4: { unit } }\n  }\n}"
	boxesReversed := "host: {\n  billing3: {\n" +
		"    export3: { worker4: { unit }; ledger4: { unit } }\n" +
		"    metrics4: { logs2: { unit }; admin4: { unit } }\n" +
		"    media4: { cdn3: { unit }; audit2: { unit } }\n  }\n}"
	edges := []string{
		"logs4.audit4 -> host.billing3.api4",
		"host.billing3.api4 -> host.billing3.gateway4",
		"logs4.admin <-> host.billing3.api4",
		"host.billing3.gateway4 <-> host.billing3.media4",
		"host.billing3.api4 <-> host.billing3.metrics4",
		"logs4.audit4 <-> host.billing3.api4",
		"host.billing3.api4 -> host.billing3.report4",
		"logs4.admin -> host.billing3.api4",
		"host.billing3.api4 <-> host.billing3.media4",
		"logs4.orders -> host.billing3.api4",
		"host.billing3.api4 <-> host.billing3.export3",
	}
	reversedEdges := slices.Clone(edges)
	slices.Reverse(reversedEdges)
	orders := map[string][]string{
		"groups_first":   append(slices.Clone(groups), edges...),
		"edges_first":    append(slices.Clone(edges), boxesOnly),
		"edges_reversed": append([]string{boxesReversed}, reversedEdges...),
	}
	namings := map[string]*strings.Replacer{
		"generated": strings.NewReplacer(),
		"rivers": strings.NewReplacer("logs4", "north", "host", "south", "billing3", "delta", "api4", "inlet",
			"gateway4", "weir", "report4", "lock", "media4", "pool1", "metrics4", "pool2", "export3", "pool3",
			"cdn3", "reed1", "audit2", "reed2", "logs2", "reed3", "admin4", "reed4", "worker4", "reed5", "ledger4", "reed6",
			"audit4", "eel", "admin", "carp", "orders", "pike", "unit", "stone"),
	}
	for name, rename := range namings {
		for order, lines := range orders {
			t.Run(name+"/"+order, func(t *testing.T) {
				t.Parallel()
				source := rename.Replace("layout: hierarchical\ndirection: down\n" + strings.Join(lines, "\n") + "\n" +
					"***: {\n  &leaf: false\n  &shape: rectangle\n  layout: hierarchical\n}\n" +
					"***: {\n  &leaf: false\n  direction: down\n}\n")
				shapes := shapeMap(compileRoutingDiagram(t, testLogCtx(t), source, 1, nil))
				from, to := shapes[rename.Replace("logs4")], shapes[rename.Replace("host")]
				if to.Pos.Y < from.Pos.Y+from.Height-1 {
					t.Errorf("%s at y=%d is not below %s, which ends at y=%d: its connections run backward",
						to.ID, to.Pos.Y, from.ID, from.Pos.Y+from.Height)
					t.Logf("source:\n%s", source)
				}
			})
		}
	}
}
