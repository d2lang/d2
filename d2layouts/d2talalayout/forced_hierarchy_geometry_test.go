package d2talalayout_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestForcedHierarchySite(t *testing.T) {
	// Allow better drawings without pinning particular coordinates.
	// ELK v0.12.2 gives the first four sites 7, 45, 248 and 1013
	// crossings. The last exercises the wide-row path with 1,023 edges.
	for _, tc := range []struct{ hosts, crossings, bends int }{
		{3, 4, 32}, {7, 30, 70}, {16, 180, 144}, {32, 750, 280}, {204, 32000, 1850},
	} {
		size := tc.hosts
		d := compileWithDefaults(t, hierarchicalSite(size))
		if len(d.Connections) != 5*size+3 {
			t.Fatalf("unexpected number of connections for %d hosts", size)
		}
		if n := hiddenFanArrivals(d.Connections); n != 0 {
			t.Errorf("%d hidden arrivals", n)
		}
		assertNoOverlaps(t, d)
		bends := 0
		for _, e := range d.Connections {
			bends += len(e.Route) - 2
		}
		if x := fanRouteCrossings(d.Connections); x > tc.crossings || bends > tc.bends {
			t.Errorf("%d hosts have %d crossings and %d bends, want at most %d and %d", size, x, bends, tc.crossings, tc.bends)
		}
	}
}

// Individually fitted gaps used to leave a 7 px sideways step on
// the way from Project3 to Project8 and a 5 px step going to Project7.
// Keep the paths around the intervening projects clear in every flow.
func TestForcedHierarchyProjectDependencies(t *testing.T) {
	const src = `layout: hierarchical
Project3 -> Project8
Project8 -> Project12
Project3 -> Project5: integration tests
Project2 -> Project3
Project5 -> Project9
Project0 -> Project11
Project0 -> Project2
Project3 -> Project7
Project6 -> Project11
Project7 -> Project10
Project3 -> Project6
Project2 -> Project5
Project0 -> Project10: test helper
Project0 -> Project6: production dependency
Project6 -> Project8: production dependency
Project1 -> Project6
Project2 -> Project4: publish
Project9 -> Project11
Project1 -> Project3: publish
Project10 -> Project13: production dependency
Project0 -> Project1: publish
Project1 -> Project13: test helper
Project5 -> Project7
Project7 -> Project8
Project3 -> Project4
`
	for _, dir := range []string{"down", "up", "right", "left"} {
		t.Run(dir, func(t *testing.T) {
			d := compileWithDefaults(t, "direction: "+dir+"\n"+src)
			if len(d.Connections) != 25 {
				t.Fatalf("got %d connections", len(d.Connections))
			}
			assertNoOverlaps(t, d)
			if collisions := connectionLabelCollisions(d); len(collisions) > 0 {
				t.Errorf("labels: %v", collisions)
			}
			if n := fanRouteCrossings(d.Connections); n > 3 {
				t.Errorf("got %d crossings, want at most 3", n)
			}
			if n := hiddenFanArrivals(d.Connections); n > 0 {
				t.Errorf("got %d hidden arrivals", n)
			}
			bends := 0
			for _, e := range d.Connections {
				if len(e.Route) < 2 {
					t.Fatalf("%s has no route", e.ID)
				}
				turns := len(e.Route) - 2
				bends += turns
				if e.Src == "Project3" && (e.Dst == "Project8" && turns > 2 || e.Dst == "Project7" && turns > 0) {
					t.Errorf("%s still has %d bends", e.ID, turns)
				}
				for i := 1; i+2 < len(e.Route); i++ {
					a, b := e.Route[i], e.Route[i+1]
					if math.Hypot(b.X-a.X, b.Y-a.Y) < 15 {
						t.Errorf("%s takes a short step at %v -> %v", e.ID, a, b)
					}
				}
			}
			if bends > 23 {
				t.Errorf("got %d bends, want at most 23", bends)
			}
		})
	}
}

func TestForcedHierarchyShortSteps(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		edges, turns int
	}{
		// The loop owns the database ports. The login ports can
		// move instead, removing a one-pixel step in each direction.
		{"reserved loop", `direction: right
Browser -> Accounts.Login: request
Accounts.Login -> Browser: response
Accounts.Login -> Cluster.DB0
Cluster.DB0 -> Accounts.Login: read
Cluster.DB0 -> Cluster.DB0: retry
`, 5, 2},
		// B -> D cannot use a straight lane past E. It can reach
		// the outer face in two turns without the old 8 px step.
		{"outside lane", `A; B; C; D; E; F
A -> C
A -> E
A -> F
B -> D
B -> E
C -> D
C -> F
D -> F
`, 8, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileWithDefaults(t, "layout: hierarchical\n"+tc.source)
			if len(d.Connections) != tc.edges {
				t.Fatalf("got %d edges, want %d", len(d.Connections), tc.edges)
			}
			assertNoOverlaps(t, d)
			if collisions := connectionLabelCollisions(d); len(collisions) > 0 {
				t.Fatal(collisions[0])
			}
			if n := fanRouteCrossings(d.Connections); n > 0 {
				t.Errorf("got %d crossings", n)
			}
			turns := 0
			for _, e := range d.Connections {
				if len(e.Route) < 2 {
					t.Fatalf("%s has no route", e.ID)
				}
				turns += len(e.Route) - 2
				if e.Src == e.Dst && len(e.Route) < 4 {
					t.Fatal("lost the retry loop")
				}
			}
			if turns > tc.turns {
				t.Errorf("got %d bends, want at most %d", turns, tc.turns)
			}
		})
	}
}

func TestForcedHierarchyWideStages(t *testing.T) {
	// On a horizontal board the turns into the first child pass
	// through the title band. Aim them away from the heading.
	var src strings.Builder
	src.WriteString("layout: hierarchical\ndirection: right\n")
	for i := range 260 {
		fmt.Fprintf(&src, "in -> processor%d.Reader: read\nprocessor%d.Reader -> processor%d.Writer\nprocessor%d.Writer -> out: update\n", i, i, i, i)
	}
	d := compileWithDefaults(t, src.String())
	assertNoOverlaps(t, d)
	assertNestedDecorationsClear(t, d)
	if errors := connectionLabelCollisions(d); len(errors) > 0 {
		t.Fatal(errors[0])
	}
	if x := fanRouteCrossings(d.Connections); x != 0 {
		t.Fatalf("%d crossings in parallel stages", x)
	}
	for _, e := range d.Connections {
		if len(e.Route) < 2 || len(e.Route) > 3 {
			t.Fatalf("%s needs %d route points", e.ID, len(e.Route))
		}
	}
}

func TestForcedHierarchyGeometry(t *testing.T) {
	for _, tc := range []struct {
		name, source     string
		crossings, bends int
	}{
		{"frame plus through ports", nestedScoreSource, 0, 2},
		{"fork beside an isolated node", `A; B; C; D; E; F
B -> D -> F
C -> E
C -> F`, 0, 0},
		{"chain with alternating forks", `A; B; C; D; E; F
A -> C
A -> D
B -> C
D -> F
E -> F`, 0, 0},
		{"mixed directions", `Client -> Router.Public
Router.direction: right
Router.Public -> Router.Private
Server.direction: down
Router.Public -> Server.Blue.Cache: fetch
Router.Public -> Server.Green.Cache: check
Server.Blue.Cache -> Server.Blue.DB -> Store
Server.Green.Cache -> Server.Green.DB -> Store
Router.Private -> Server.Green.DB`, 0, 14},
		{"long links", `a -> b -> c -> d -> e -> f -> g
a -> f
a -> d
b -> e
c -> f
a -> g
d -> g`, 1, 18},
		{"crowded labels", `west.a -> west.c: confirm shipment received
west.a -> west.d: send job to worker
west.b -> west.d: error
west.b -> west.e: acknowledge delivery
west.b -> west.f: dispatch`, 0, 8},
		{"stage bypasses", `A.a -> B.b
A.a -> B.a
A.b -> B.a
A.b -> B.c
A.c -> B.c
A.d -> B.d
A.e -> B.e
A.e -> B.c
A.a -> C.e
B.a -> C.d
B.a -> C.e
B.b -> C.b
B.c -> C.a
B.c -> C.c
B.d -> C.e
B.e -> C.c
B.b -> D.e
C.a -> D.a
C.a -> D.b
C.b -> D.c
C.c -> D.e
C.d -> D.b
C.d -> D.c
C.e -> D.d`, 6, 32},
		// With two physical interfaces per host, treating all the
		// wires entering the storage cluster as interchangeable traps
		// one database client behind the other switch connections.
		{"dual interfaces", `Outside.Firewall -> Outside.Switch
Outside.Switch -> Host0.en0 -> Host0.App -> Host0.en1 -> Inside.Switch
Outside.Switch -> Host1.en0 -> Host1.App -> Host1.en1 -> Inside.Switch
Outside.Switch -> Host2.en0 -> Host2.App -> Host2.en1 -> Inside.Switch
Outside.Switch -> Host3.en0 -> Host3.App -> Host3.en1 -> Inside.Switch
Outside.Switch -> Host4.en0 -> Host4.App -> Host4.en1 -> Inside.Switch
Host0.App -> Logging.Server
Host4.App -> Logging.Server
Host2.App -> Inside.Database
Host0.App -> Inside.Database: send ack
Inside.Switch -> Inside.Database
Inside.Database.shape: cylinder`, 0, 36},
		// The two links from Site0 can share the space between
		// sites without bending back to the top of each box.
		{"side exits between sites", `Site2.GW -> Site2.NAT -> Site2.Pod -> Site2.DB
Site0.GW -> Site0.NAT -> Site0.Pod -> Site0.DB
Site1.DB.shape: cylinder
Site0.GW <-> Site1.GW: replication lag
Site2.DB.shape: cylinder
Site1.GW -> Site1.NAT -> Site1.Pod -> Site1.DB
Site0.DB.shape: cylinder
Site1.Pod -> Site2.DB: git
Site0.Pod -> Site1.DB
Site1.GW <-> Site2.GW: auth`, 0, 11},
		{"site replication", `Site0.GW -> Site0.NAT -> Site0.Pod -> Site0.DB
Site1.GW -> Site1.NAT -> Site1.Pod -> Site1.DB
Site2.GW -> Site2.NAT -> Site2.Pod -> Site2.DB
Site3.GW -> Site3.NAT -> Site3.Pod -> Site3.DB
Site0.DB -> Site1.DB: auth
Site1.GW <-> Site2.GW
Site0.DB -> Site2.DB
Site0.Pod -> Site2.DB: git
Site0.GW <-> Site2.GW
Site0.GW <-> Site3.GW
Site1.Pod -> Site2.DB: replicate
Site0.GW <-> Site1.GW
Site0.DB -> Site3.DB`, 0, 32},
		{"parallel stages", `one.a -> two.f -> three.g
one.b -> two.e -> three.h
one.c -> two.d -> three.i
one.a -> two.e
two.e -> three.i`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, dir := range []string{"down", "up", "right", "left"} {
				d := compileWithDefaults(t, "layout: hierarchical\ndirection: "+dir+"\n"+tc.source)
				assertNoOverlaps(t, d)
				assertZeroBundleLabelOverlaps(t, d)
				if n := hiddenFanArrivals(d.Connections); n != 0 {
					t.Errorf("%s %d hidden arrivals", dir, n)
				}
				bends := 0
				for _, e := range d.Connections {
					if len(e.Route) < 2 {
						t.Fatalf("no route on %s", e.ID)
					}
					for i, q := range e.Route[1:] {
						p := e.Route[i]
						if math.Min(math.Abs(q.X-p.X), math.Abs(q.Y-p.Y)) > 1 {
							t.Errorf("non-orthogonal segment on %s", e.ID)
						}
					}
					bends += len(e.Route) - 2
				}
				if x := fanRouteCrossings(d.Connections); x > tc.crossings || bends > tc.bends {
					t.Errorf("%s has %d crossings and %d bends, want at most %d and %d", dir, x, bends, tc.crossings, tc.bends)
				}
				if tc.name == "mixed directions" {
					s := hierarchyShapes(d)
					if s["Router.Public"].Pos.X >= s["Router.Private"].Pos.X || s["Server.Blue.Cache"].Pos.Y >= s["Server.Blue.DB"].Pos.Y {
						t.Errorf("%s did not preserve the inner directions", dir)
					}
				}
			}
		})
	}
}

func TestForcedHierarchyPipelineReturns(t *testing.T) {
	const src = `layout: hierarchical
direction: right
a -> b -> c -> d -> e -> f -> g -> h -> i -> j -> k -> l -> m -> n
g -> b
h -> e
k -> i
n -> i: retry
n -> a: return`
	d := compileWithDefaults(t, src)
	s := hierarchyShapes(d)
	for c := 'a'; c < 'n'; c++ {
		if s[string(c)].Pos.X >= s[string(c+1)].Pos.X {
			t.Fatalf("main path reversed at %c", c)
		}
	}
	if x := fanRouteCrossings(d.Connections); x != 0 {
		t.Errorf("%d crossings along a planar path with returns", x)
	}
	assertZeroBundleLabelOverlaps(t, d)
}

// Two terminals in each frame. One forms a mesh and the other
// replicates data down the chain. Both orders inside the frame
// must be considered without disturbing the direction of replication.
func TestForcedHierarchyPeering(t *testing.T) {
	var src strings.Builder
	src.WriteString("layout: hierarchical\ndirection: right\n")
	const count = 7
	for i := range count {
		for j := i + 1; j < count; j++ {
			fmt.Fprintf(&src, "Site%d.Edge.VPN <-> Site%d.Edge.VPN: tunnel\n", i, j)
		}
	}
	for i := 1; i < count; i++ {
		fmt.Fprintf(&src, "Site%d.Storage.Primary -> Site%d.Storage.Primary: binlog\n", i-1, i)
	}
	d := compileWithDefaults(t, src.String())
	s := hierarchyShapes(d)
	for i := 1; i < count; i++ {
		if s[fmt.Sprint("Site", i-1)].Pos.X >= s[fmt.Sprint("Site", i)].Pos.X {
			t.Fatal("replication direction reversed")
		}
	}
	if x := fanRouteCrossings(d.Connections); x > 19 {
		t.Errorf("%d crossings between site links, want at most 19", x)
	}
	assertNoOverlaps(t, d)
	assertZeroBundleLabelOverlaps(t, d)
}

// The branch networks share a bidirectional gateway and two sinks.
// Test both center gaps of an even fan and the asymmetric split of
// an odd one. The same drawing rotated may have to avoid frame titles.
func TestForcedHierarchyBranchNetworks(t *testing.T) {
	for _, tc := range []struct{ sites, crossings int }{{4, 4}, {5, 8}, {6, 8}, {7, 15}, {8, 15}, {12, 34}} {
		for _, dir := range []string{"down", "up", "left", "right"} {
			t.Run(fmt.Sprintf("%s/%d", dir, tc.sites), func(t *testing.T) {
				var src strings.Builder
				fmt.Fprintf(&src, "layout: hierarchical\ndirection: %s\n", dir)
				for i := 0; i < tc.sites; i++ {
					fmt.Fprintf(&src, `HQ.Firewall <-> Site%[1]d.Edge.Firewall: IPsec
Site%[1]d.Edge.Firewall -> Site%[1]d.Edge.Switch
Site%[1]d.Edge.Switch -> Site%[1]d.LAN.WiFi
Site%[1]d.Edge.Switch -> Site%[1]d.LAN.Desktops
Site%[1]d.LAN.Desktops -> HQ.LAN.File server: SMB
Site%[1]d.Edge.Switch -> HQ.LAN.NMS: traps
`, i)
				}
				src.WriteString("HQ.Firewall -> HQ.LAN.File server\nHQ.LAN.NMS -> HQ.LAN.Mail relay: alerts\n")
				d := compileWithDefaults(t, src.String())
				if len(d.Connections) != 6*tc.sites+2 {
					t.Fatal("lost a connection when routing return links")
				}
				frames := hierarchyShapes(d)
				first := frames["Site0"].Pos
				for i := 1; i < tc.sites; i++ {
					next := frames[fmt.Sprintf("Site%d", i)].Pos
					if dir == "left" || dir == "right" {
						if first.X != next.X {
							t.Errorf("Site%d in a different column from Site0", i)
						}
					} else if first.Y != next.Y {
						t.Errorf("Site%d in a different row from Site0", i)
					}
				}
				assertNoOverlaps(t, d)
				assertZeroBundleLabelOverlaps(t, d)
				if n := hiddenFanArrivals(d.Connections); n != 0 {
					t.Errorf("%d hidden arrivals", n)
				}
				if x := fanRouteCrossings(d.Connections); x > tc.crossings {
					t.Errorf("got %d crossings, want at most %d", x, tc.crossings)
				}
			})
		}
	}
}

// Most of the services call back into the requesting frame. Projecting
// every reply as a new dependency can push App below those services.
func TestForcedHierarchyReciprocalDispatch(t *testing.T) {
	var src strings.Builder
	src.WriteString("layout: hierarchical\nApp.Web -> App.Router -> App.Auth\n")
	for i := range 9 {
		fmt.Fprintf(&src, "App.Router -> Service%[1]d.Handler -> Service%[1]d.Model -> Data.DB\n", i)
		if i%4 != 1 {
			fmt.Fprintf(&src, "Service%d.Handler -> App.Auth: account\n", i)
		}
		if i%3 != 0 {
			fmt.Fprintf(&src, "Service%d.Model -> Data.Cache\n", i)
		}
	}
	d := compileWithDefaults(t, src.String())
	assertNoOverlaps(t, d)
	assertZeroBundleLabelOverlaps(t, d)
	s := hierarchyShapes(d)
	y := s["Service0"].Pos.Y
	if s["App"].Pos.Y >= y || s["Data"].Pos.Y <= y {
		t.Error("expected App above services and Data below")
	}
	for i := range 9 {
		if s[fmt.Sprintf("Service%d", i)].Pos.Y != y {
			t.Errorf("Service%d left the service row", i)
		}
	}
	bends := 0
	for _, e := range d.Connections {
		bends += len(e.Route) - 2
	}
	if n := fanRouteCrossings(d.Connections); n > 17 || bends > 60 {
		t.Errorf("got %d crossings and %d bends, want at most 17 and 60", n, bends)
	}
}

func TestForcedHierarchySharedCollector(t *testing.T) {
	var src strings.Builder
	src.WriteString("layout: hierarchical\nIngress.Route -> Ingress.Auth\nOps.Agent -> Ops.Sink\n")
	for i := range 8 {
		fmt.Fprintf(&src, "Ingress.Route -> Pool%[1]d.API -> Pool%[1]d.Jobs -> Pool%[1]d.Worker -> Pool%[1]d.Store\n", i)
		fmt.Fprintf(&src, "Pool%d.Worker -> Ops.Agent\n", i)
		if i%4 == 0 {
			fmt.Fprintf(&src, "Pool%d.Store -> Backups: dump\n", i)
		}
	}
	src.WriteString("Pool2.API -> Pool1.API -> Pool0.API\nPool6.API -> Pool4.API\n")
	d := compileWithDefaults(t, src.String())
	assertNoOverlaps(t, d)
	assertZeroBundleLabelOverlaps(t, d)
	if n := fanRouteCrossings(d.Connections); n != 0 {
		t.Errorf("%d crossings between collector, workers and backups", n)
	}
}

// Both a title at the entry face and a wide pair of destinations
// can require more space after sizing a square around its children.
func TestForcedHierarchySquareFrames(t *testing.T) {
	for _, direction := range []string{"up", "down", "left", "right"} {
		for _, wide := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/wide=%t", direction, wide), func(t *testing.T) {
				src := "layout: hierarchical\ndirection: " + direction + "\n"
				src += "Square root.shape: square\nSquare root.a -> Other.x\nSquare root.b -> Other.x\n"
				if wide {
					src += "Square root.c -> Other.y\nOther.x: First destination\nOther.y: Second destination\n"
				}
				d := compileWithDefaults(t, src)
				s := hierarchyShapes(d)["Square root"]
				if s.Width == 0 || s.Width != s.Height {
					t.Errorf("square frame measured %dx%d", s.Width, s.Height)
				}
				assertInsideContainers(t, d)
				assertNoOverlaps(t, d)
				assertZeroBundleLabelOverlaps(t, d)
			})
		}
	}
}

func TestForcedHierarchyOpposingFans(t *testing.T) {
	for _, arrow := range []string{"->", "<-"} {
		for _, direction := range []string{"", "down"} {
			var src strings.Builder
			src.WriteString("layout: hierarchical\ndirection: down\n")
			if direction != "" {
				fmt.Fprintf(&src, "Region.direction: %s\n", direction)
			}
			for i := range 5 {
				fmt.Fprintf(&src, "Region.Dispatch %s Region.Site%d\n", arrow, i)
				fmt.Fprintf(&src, "Branch%[1]d.Linker %[2]s Region.Site%[1]d\n", i, arrow)
			}
			d := compileWithDefaults(t, src.String())
			assertNoOverlaps(t, d)
			s := hierarchyShapes(d)
			level := s["Region.Site0"].Pos.Y
			for i := range 5 {
				leaf := s[fmt.Sprintf("Region.Site%d", i)]
				branch := s[fmt.Sprintf("Branch%d", i)]
				if (branch.Pos.Y < leaf.Pos.Y) != (arrow == "->") {
					t.Errorf("branch %d opposes the board direction", i)
				}
				if direction == "" && leaf.Pos.Y != level {
					t.Errorf("site %d left its peers", i)
				}
				if direction != "" && (s["Region.Dispatch"].Pos.Y < leaf.Pos.Y) != (arrow == "->") {
					t.Errorf("site %d ignores the frame direction", i)
				}
			}
			if direction == "" && fanRouteCrossings(d.Connections) != 0 {
				t.Errorf("internal and external %s arms cross", arrow)
			}
		}
	}
}

func TestForcedHierarchySeparateRowReferences(t *testing.T) {
	const source = `layout: hierarchical
orders: {shape: sql-table; id; address}
items: {shape: sql-table; order; id}
returns: {shape: sql-table; order; id}
claims: {shape: sql-table; order; id}
items.order -> orders.id
orders.id <- returns.order
orders.id <- claims.order`
	for _, dir := range []string{"right", "left"} {
		d := compileWithDefaults(t, source+"\ndirection: "+dir)
		table := hierarchyShapes(d)["orders"]
		var ys []float64
		for _, e := range d.Connections {
			tip := e.Route[0]
			if e.Dst == "orders" {
				tip = e.Route[len(e.Route)-1]
			}
			y := tip.Y - float64(table.Pos.Y)
			h := float64(table.Height) / 3
			if y <= h || y >= 2*h {
				t.Errorf("row reference at y = %g, want between %g and %g", y, h, 2*h)
			}
			ys = append(ys, y)
		}
		slices.Sort(ys)
		if len(ys) != 3 || ys[1]-ys[0] < 9 || ys[2]-ys[1] < 9 {
			t.Errorf("overlapping or missing row references %v", ys)
		}
	}
}

// Each side of a relay is shared by the incoming and outgoing fans.
// Checking only exact duplicates misses a whole row of stacked markers.
func TestForcedHierarchyRelay(t *testing.T) {
	var src strings.Builder
	for i := range 32 {
		fmt.Fprintf(&src, "source -> worker%d -> relay -> batch%d -> sink\n", i, i)
	}
	for _, dir := range []string{"right", "down"} {
		d := compileWithDefaults(t, "layout: hierarchical\ndirection: "+dir+"\n"+src.String())
		assertNoOverlaps(t, d)
		if n := fanRouteCrossings(d.Connections); n != 0 {
			t.Errorf("%s relay has %d crossings", dir, n)
		}
		var ports []*geo.Point
		for _, e := range d.Connections {
			if e.Src == "relay" {
				ports = append(ports, e.Route[0])
			}
			if e.Dst == "relay" {
				ports = append(ports, e.Route[len(e.Route)-1])
			}
		}
		if len(ports) != 64 {
			t.Fatalf("%s relay has %d ports", dir, len(ports))
		}
		for i, a := range ports {
			for _, b := range ports[:i] {
				if math.Hypot(a.X-b.X, a.Y-b.Y) < 10 {
					t.Fatalf("%s relay ports too close at %v and %v", dir, a, b)
				}
			}
		}
	}
}

func TestForcedHierarchyFrameTerminals(t *testing.T) {
	// Frame arrivals sit between two paths into the same child.
	const source = `a -> panel.queue
b -> panel
c -> panel
d -> panel
e -> panel.queue
panel.queue -> sink`
	for _, dir := range []string{"up", "down", "right", "left"} {
		d := compileWithDefaults(t, "layout: hierarchical\ndirection: "+dir+"\n"+source)
		var xs []float64
		for _, c := range d.Connections {
			if c.Dst != "panel" && c.Dst != "panel.queue" {
				continue
			}
			tip := c.Route[len(c.Route)-1]
			if dir == "up" || dir == "down" {
				xs = append(xs, tip.X)
			} else {
				xs = append(xs, tip.Y)
			}
		}
		slices.Sort(xs)
		if len(xs) != 5 {
			t.Fatalf("%s missing terminal in %v", dir, xs)
		}
		for i, x := range xs[1:] {
			if x-xs[i] < 10 {
				t.Errorf("%s crowded frame terminals %v", dir, xs)
				break
			}
		}
	}
}

func TestForcedHierarchyLoopCaptions(t *testing.T) {
	const source = `start -> job -> end
job -> job: back off
job -> job: retry
job -> job: verify the result
job -> job: renew lease`
	for _, dir := range []string{"up", "down", "right", "left"} {
		for _, shape := range []string{"rectangle", "cloud", "callout", "diamond"} {
			t.Run(dir+"/"+shape, func(t *testing.T) {
				d := compileWithDefaults(t, "layout: hierarchical\ndirection: "+dir+"\njob.shape: "+shape+"\n"+source)
				assertNoOverlaps(t, d)
				assertZeroBundleLabelOverlaps(t, d)
				if len(d.Connections) != 6 || hiddenFanArrivals(d.Connections) != 0 {
					t.Fatalf("%s lost an arrival", dir)
				}
				for _, c := range d.Connections {
					if c.Src != c.Dst {
						continue
					}
					if len(c.Route) != 4 || c.GetLabelTopLeft() == nil {
						t.Errorf("%s incomplete self loop on %s", dir, c.ID)
					}
					for i, p := range c.Route[1:] {
						q := c.Route[i]
						if p.X != q.X && p.Y != q.Y {
							t.Errorf("slanted self loop on %s", c.ID)
						}
					}
				}
			})
		}
	}
}

func TestForcedHierarchyMovingIcon(t *testing.T) {
	d := compileWithDefaults(t, `layout: hierarchical
direction: right
source -> processor: received {icon.shape: diamond; icon.style.animated: 200ms}
processor -> sink: accepted {icon.shape: circle; icon.style.animated: 2/s}
processor -> retry: rejected`)
	if len(d.Connections) != 3 {
		t.Fatal("lost a connection")
	}
	for _, c := range d.Connections[:2] {
		if c.IconAnimation == nil {
			t.Fatalf("missing animation on %s", c.ID)
		}
		top := c.GetLabelTopLeft()
		if top == nil {
			t.Fatalf("missing label on %s", c.ID)
		}
		caption := geo.Box{TopLeft: top, Width: float64(c.LabelWidth), Height: float64(c.LabelHeight)}
		if len(c.Route) != 2 || c.Route[0].Y != c.Route[1].Y {
			t.Fatalf("unnecessary detour on %s", c.ID)
		}
		y := c.Route[0].Y
		radius := float64(c.IconSize()) / 2
		if top.Y < y+radius && top.Y+caption.Height > y-radius {
			t.Errorf("label on %s obscures its moving icon", c.ID)
		}
		for _, s := range d.Shapes {
			if caption.Overlaps(geo.Box{TopLeft: geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), Width: float64(s.Width), Height: float64(s.Height)}) {
				t.Fatalf("%s overlaps %s", c.ID, s.ID)
			}
		}
	}
}

func TestForcedHierarchyNestedInterfaces(t *testing.T) {
	// Putting the two groups side by side forces an inversion. One
	// group can feed both sinks through the gaps beside the other.
	d := compileWithDefaults(t, `layout: hierarchical
inputs.east.a -> outputs.live.receive
outputs.deferred.flush <- inputs.east.a
inputs.east.b -> outputs.deferred.flush
inputs.west.x -> outputs.live.receive
outputs.deferred.flush <- inputs.west.y`)
	assertNoOverlaps(t, d)
	if len(d.Connections) != 5 || fanRouteCrossings(d.Connections) != 0 {
		t.Fatal("expected five uncrossed connections between nested groups")
	}
}

func TestForcedHierarchyTaps(t *testing.T) {
	for _, input := range []string{
		`a -> b
(a -> b)[0] -> x: first
(a -> b)[0] -> x: second`,
		`Team.Bank -> Team.Logs: HTTPS
Web -> Team.Logs
(Web -> Team.Logs)[0] -> Team.Bank: retries
Team.Logs -> Web`,
	} {
		d := compileWithDefaults(t, "layout: hierarchical\n"+input)
		assertZeroBundleLabelOverlaps(t, d)
		if len(d.Connections) < 3 || fanRouteCrossings(d.Connections) != 0 {
			t.Errorf("expected distinct uncrossed branches in %s", input)
		}
	}
}

func TestForcedHierarchyProjectedConnections(t *testing.T) {
	const grid = `G: {layout: grid {columns: 2}; a; b; c; d}
G.a -> G.b
`
	for _, tc := range []struct {
		name, src    string
		edges, bends int
	}{
		{"parallel hosts", `a -> b
a -> b
ops.x -> (a -> b)[1]`, 3, 1},
		{"child port", `panel: {layout: grid {columns: 3}; a; b; rail}
panel.rail -> outside`, 1, 0},
		{"through heading", "direction: up\n" + grid + `(G.a -> G.b)[0] -> next`, 2, 0},
		{"along row", "direction: right\n" + grid + `(G.a -> G.b)[0] -> next`, 2, 1},
		{"toward tap", grid + `next -> (G.a -> G.b)[0]`, 2, 0},
		{"mixed", grid + `(G.a -> G.b)[0] -> next
G.d -> result`, 3, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileWithDefaults(t, "layout: hierarchical\n"+tc.src)
			assertNoOverlaps(t, d)
			if len(d.Connections) != tc.edges {
				t.Fatalf("got %d connections, want %d", len(d.Connections), tc.edges)
			}
			bends := 0
			for _, c := range d.Connections {
				if len(c.Route) < 2 {
					t.Fatalf("missing route on %s", c.ID)
				}
				bends += len(c.Route) - 2
			}
			if bends > tc.bends {
				t.Errorf("got %d bends, want at most %d", bends, tc.bends)
			}
		})
	}
}

func TestForcedHierarchyEndpointLabels(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		captions  int
	}{
		{"fixed fan", `direction: left
H: Main {width: 80; height: 75}
N0 <- H: {target-arrowhead: Next}
H -> N1: {source-arrowhead: Next}
N4 <- H
H -> N5
N6 <- H`, 2},
		{"join", `Issue: {width: 190; height: 84}
Step0 -> Issue
Step1 -> Issue: {target-arrowhead: Review}
Step2 -> Issue: {source-arrowhead: Log; target-arrowhead: Log}
Step3 -> Issue
Step4 -> Issue: {source-arrowhead: Log; target-arrowhead: Log}`, 5},
		{"mixed frame ends", `A -> B.x: Call {source-arrowhead: sent}
B -> A: ACK {source-arrowhead: yes}
A.k -> B: Next`, 2},
		{"loop banks", `direction: right
start -> job -> end
job -> job: retry {source-arrowhead: ready; target-arrowhead: done}
job -> job: renew {source-arrowhead: begin; target-arrowhead: ready}
job -> job: check {source-arrowhead: seen; target-arrowhead: valid}
job -> job: wait {source-arrowhead: start; target-arrowhead: end}`, 8},
		{"person loops", `user.shape: person
start -> user -> end
user -> user: test {source-arrowhead: ready; target-arrowhead: replay}
user -> user: retry {target-arrowhead: pass}
user -> user: cancel {target-arrowhead: stop}
user -> user: check {source-arrowhead: tick; target-arrowhead: ok}`, 6},
		{"neighbors", `order -> gateway
stock -> proxy: {target-arrowhead: writes entries every night at two}
billing -> queue
queue -> cache: sends the daily report to finance`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileWithDefaults(t, "layout: hierarchical\n"+tc.src)
			var captions []geo.Box
			for _, e := range d.Connections {
				for _, target := range []bool{false, true} {
					txt := e.SrcLabel
					if target {
						txt = e.DstLabel
					}
					if txt == nil {
						continue
					}
					box := geo.NewBox(e.GetArrowheadLabelPosition(target), float64(txt.LabelWidth), float64(txt.LabelHeight))
					for _, prev := range captions {
						if box.Overlaps(prev) {
							t.Errorf("overlapping endpoint labels on %s", e.ID)
						}
					}
					for _, wire := range d.Connections {
						for i := 1; i < len(wire.Route); i++ {
							if box.Intersects(geo.Segment{Start: wire.Route[i-1], End: wire.Route[i]}, -1) {
								t.Errorf("%s passes through the endpoint label on %s", wire.ID, e.ID)
							}
						}
					}
					captions = append(captions, *box)
				}
			}
			if len(captions) != tc.captions {
				t.Errorf("got %d endpoint captions, want %d", len(captions), tc.captions)
			}
		})
	}
}
