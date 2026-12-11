package d2talalayout

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
)

// compileAndLayoutBoundTALA lays out dsl as compileAndLayoutNestedTALA does,
// but keeps the bound drawing where the nested trial's would win
// (boundDrawingKey). The tests of the bound placement check its drawing: on
// some of their diagrams, the nested trial's drawing wins with the change at
// issue or without it.
func compileAndLayoutBoundTALA(t *testing.T, dsl string) *d2graph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("bound.d2", strings.NewReader(dsl), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(log.WithDefault(t.Context()), boundDrawingKey{}, true)
	if err := d2layouts.LayoutNested(ctx, g, d2layouts.NestedGraphInfo(g.Root), DefaultLayout, RouteEdges); err != nil {
		t.Fatal(err)
	}
	return g
}

// requireUncrossedBoundScopes lays out s and its variants
// (boundSource.variants) and requires that no two connections cross. The
// scopes of the cases below write shape: hierarchy and hold containers, so
// they rank their children as blocks; as written, each case crossed
// connections between the containers without the change its test is named
// for.
func requireUncrossedBoundScopes(t *testing.T, s boundSource) {
	t.Helper()
	for variant, source := range s.variants() {
		t.Run(variant, func(t *testing.T) {
			t.Parallel()
			g := compileAndLayoutBoundTALA(t, source)
			requireKeywordScopesRanked(t, g)
			if n := countD2RouteCrossings(g); n != 0 {
				t.Errorf("%d crossings, want none", n)
			}
		})
	}
}

// requireBoundScopesCrossAtMost lays out s and its variants like
// requireUncrossedBoundScopes, for a diagram whose ranks leave it some
// crossings: together the three cross at most most times.
func requireBoundScopesCrossAtMost(t *testing.T, s boundSource, most int) {
	t.Helper()
	n, counts := 0, make(map[string]int)
	for variant, source := range s.variants() {
		g := compileAndLayoutBoundTALA(t, source)
		requireKeywordScopesRanked(t, g)
		counts[variant] = countD2RouteCrossings(g)
		n += counts[variant]
	}
	if n > most {
		t.Errorf("%d crossings in all (%v), want at most %d", n, counts, most)
	}
}

// A part ranked inside a container orders its rows by the connections that
// leave the container too: in router, agent, which connects to orders
// outside, stands on the side of orders, and audit, whose media connects to
// batch.worker, on the other, so router.agent -> orders does not cross
// router.audit.media -> batch.worker. The diagram is from the generator: as
// written, it crosses once if the order does not count the connections that
// leave router.
func TestBoundScopesOrderRanksByConnectionsOutside(t *testing.T) {
	t.Parallel()
	requireUncrossedBoundScopes(t, boundSource{"outside", []string{
		"shape: hierarchy",
		"router: {shape: hierarchy; config; agent; config -> agent; audit: {shape: hierarchy; media; ingest; metrics; media -> ingest; ingest -> metrics}; config -> audit.ingest}",
		"batch: {shape: hierarchy; users; gateway; worker; users -> gateway; gateway -> worker}",
		"orders",
		"batch.worker -> orders",
		"orders -> batch.worker",
		"router.agent -> orders",
		"router.audit.media -> batch.worker",
		"router.config -> orders",
	}, []string{"router", "config", "agent", "audit", "media", "ingest", "metrics", "batch", "users", "gateway", "worker", "orders"}})
}

// A keyworded scope whose shapes connect into a bound scope is bound as well,
// and ordered before the shapes outside it are placed: alerts puts worker
// right of auth, and alerts.worker -> ledger.jobs.billing crosses
// ledger.audit -> ledger.jobs.files. Ordering the ranks by the connections
// outside does not take that crossing back. Turning the rows toward their
// connections does, with worker left of auth and over jobs, where the turns
// stand (turnsHold): here once lining up puts back only the blocks whose move
// cost a link (keepStoppedBlocks).
func TestBoundScopesTurnTheRowsOfAScopeBoundThroughAConnection(t *testing.T) {
	t.Parallel()
	requireUncrossedBoundScopes(t, boundSource{"bound through a connection", []string{
		"shape: hierarchy",
		"alerts: {shape: hierarchy; worker; auth}",
		"ledger: {shape: hierarchy; audit; mailer; audit -> mailer; jobs: {shape: hierarchy; parser; files; billing; metrics; parser -> files; files -> billing; files -> metrics}; audit -> jobs.files}",
		"vault",
		"render",
		"alerts.worker -> ledger.jobs.billing",
		"render -> alerts.worker",
		"vault -> alerts.worker",
		"vault -> render",
	}, []string{"alerts", "worker", "auth", "ledger", "audit", "mailer", "jobs", "parser", "files", "billing", "metrics", "vault", "render"}})
}

// Those connections count where they cross the others but not how far they
// run, since the shapes outside are placed after the container. Pulled toward
// audit, agent would stand between api and backup, and its connection to
// audit would cross media -> backup. Turning the row inside replica, which
// counts straight lines, puts agent there too; the drawing with that turn
// crosses, so the one without it stands (turnsHold).
func TestBoundScopesCountConnectionsOutsideByCrossingsOnly(t *testing.T) {
	t.Parallel()
	requireUncrossedBoundScopes(t, boundSource{"outside length", []string{
		"shape: hierarchy",
		"direction: right",
		"replica: {shape: hierarchy; media; agent; api; backup; media -> agent; media -> api; media -> backup}",
		"audit",
		"proxy",
		"replica.agent -> audit",
		"replica.backup -> audit",
	}, []string{"replica", "media", "agent", "api", "backup", "audit", "proxy"}})
}

// A connection that skips a rank keeps a way through it while the blocks of
// that rank are ordered: search.render to parser.report passes index's rank,
// so trace stands on the other side of that way and index -> trace does not
// cross it.
func TestBoundScopesKeepAWayForConnectionsThatSkipARank(t *testing.T) {
	t.Parallel()
	requireUncrossedBoundScopes(t, boundSource{"lanes", []string{
		"shape: hierarchy",
		"direction: up",
		"parser: {shape: hierarchy; direction: right; report; notify; report -> notify}",
		"search: {shape: hierarchy; render; metrics}",
		"index",
		"trace",
		"index -> parser.notify",
		"index -> trace",
		"search.metrics -> index",
		"search.render -> parser.report",
	}, []string{"parser", "search", "index", "trace", "report", "notify", "render", "metrics"}})
}

// Diagrams from a seeded generator of keyworded scopes two levels deep, held
// to the crossings they have with the rules of the lanes: a lane that would
// pass a peer of its rank moves out to the peer's nearer side, and the frame
// of a scope takes in the ways of its lanes. Without the first rule the third
// crosses more, and without the second rule the second.
func TestBoundScopesLanesOnGeneratedDiagrams(t *testing.T) {
	skipSlowUnderRace(t, 23)
	t.Parallel()
	for _, c := range []struct {
		s    boundSource
		most int
	}{
		{boundSource{"lane beside its peers", []string{
			"shape: hierarchy",
			"client: {shape: hierarchy; direction: down; replica; orders; replica -> orders}",
			"config: {shape: hierarchy; api; cache; gateway; billing; cache -> gateway; gateway -> billing; gateway -> api}",
			"media: {shape: hierarchy; portal; ledger; backup; render; portal -> ledger; backup -> render}",
			"client.orders -> media.portal",
			"client.orders -> media.render",
			"client.replica -> media.portal",
			"config.api -> client.replica",
			"media.backup -> config.api",
			"media.ledger -> client.orders",
		}, []string{"client", "replica", "orders", "config", "api", "cache", "gateway", "billing", "media", "portal", "ledger", "backup", "render"}}, 3},
		{boundSource{"frame round its lanes", []string{
			"shape: hierarchy",
			"worker: {shape: hierarchy; backup; index; queue; backup -> index}",
			"search: {shape: hierarchy; direction: left; users; gateway; notify; users -> gateway; gateway -> notify; notify -> users; trace: {shape: hierarchy; direction: left; deploy; auth; config; auth -> config}; notify -> trace.deploy}",
			"ingest: {shape: hierarchy; orders; report; orders -> report; metrics: {shape: hierarchy; events; jobs; replica; events -> jobs; jobs -> replica; events -> jobs}; report -> metrics.replica}",
			"search.gateway -> worker.index",
			"search.trace.config -> worker.index",
			"search.trace.deploy -> ingest.report",
			"worker.backup -> search.notify",
			"worker.index -> ingest.metrics.replica",
			"worker.queue -> search.trace.auth",
		}, []string{"worker", "backup", "index", "queue", "search", "users", "gateway", "notify", "trace", "deploy", "auth", "config", "ingest", "orders", "report", "metrics", "events", "jobs", "replica"}}, 2},
		{boundSource{"lanes beside their peers", []string{
			"shape: hierarchy",
			"stream: {shape: hierarchy; index; vault; alerts; vault -> alerts; notify: {shape: hierarchy; events; jobs; billing; report; jobs -> billing; billing -> report}; alerts -> notify.billing}",
			"server: {shape: hierarchy; cache; router; proxy; cache -> router; orders: {shape: hierarchy; render; shard; ingest; worker; render -> shard; ingest -> worker}; cache -> orders.ingest}",
			"api",
			"api -> stream.notify.report",
			"server.orders.worker -> api",
			"server.router -> api",
			"stream.index -> server.orders.render",
			"stream.notify.jobs -> api",
			"stream.vault -> server.proxy",
		}, []string{"stream", "index", "vault", "alerts", "notify", "events", "jobs", "billing", "report", "server", "cache", "router", "proxy", "orders", "render", "shard", "ingest", "worker", "api"}}, 3},
	} {
		t.Run(c.s.name, func(t *testing.T) {
			t.Parallel()
			requireBoundScopesCrossAtMost(t, c.s, c.most)
		})
	}
}

// Only a part that lanes run through puts back the blocks the alignment moved
// (keepStoppedBlocks); elsewhere the alignment stands as it does without
// lanes. These diagrams from the generator, one running left and one right,
// each cross a connection in every variant when a part without lanes puts
// back a block whose move left fewer of its links straight.
func TestBoundScopesKeepTheAlignmentWhereNoLaneRuns(t *testing.T) {
	t.Parallel()
	for _, s := range []boundSource{
		{"left", []string{
			"shape: hierarchy",
			"direction: left",
			"shard: {shape: hierarchy; router {api; notify}; events; index; router -> events; router.notify -> index; router.api -> index}",
			"batch",
			"auth: {shape: hierarchy; loader}",
			"shard.events -> batch",
			"shard.router.api -> auth.loader",
		}, []string{"shard", "router", "api", "notify", "events", "index", "batch", "auth", "loader"}},
		{"right", []string{
			"shape: hierarchy",
			"direction: right",
			"config: {shape: hierarchy; trace {search; parser}; jobs; worker; trace -> jobs; trace.search -> worker; trace.parser -> worker}",
			"notify: {shape: hierarchy; replica}",
			"report",
			"config.worker -> notify.replica",
			"report -> config.trace.parser",
		}, []string{"config", "trace", "search", "parser", "jobs", "worker", "notify", "replica", "report"}},
	} {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			requireUncrossedBoundScopes(t, s)
		})
	}
}

// The parts of a scope that nothing joins stand side by side, and a lane
// moves with its part, so the frame keeps room for the lane's way where the
// lane runs: a shape that nothing joins widens backup by its own width and the
// gap beside it, no more. proxy -> alerts skips the rank of config, so it has
// a lane there.
func TestBoundScopesMoveLanesWithTheirPart(t *testing.T) {
	t.Parallel()
	for _, inside := range []string{
		"config; proxy; alerts; %s config -> proxy; proxy -> alerts; alerts -> config",
		"%s config; proxy; alerts; config -> proxy; proxy -> alerts; alerts -> config",
		"alerts -> config; config -> proxy; proxy -> alerts; %s",
	} {
		t.Run(fmt.Sprintf(inside, "auth;"), func(t *testing.T) {
			t.Parallel()
			layout := func(lone string) *d2graph.Graph {
				g := compileAndLayoutBoundTALA(t, "shape: hierarchy\naudit: {shape: hierarchy; stream; backup: {shape: hierarchy; "+fmt.Sprintf(inside, lone)+"}; backup.config -> stream}")
				requireKeywordScopesRanked(t, g)
				return g
			}
			with, without := layout("auth;"), layout("")
			auth := objectByAbsID(t, with, "audit.backup.auth")
			got := objectByAbsID(t, with, "audit.backup").Width - objectByAbsID(t, without, "audit.backup").Width
			if want := auth.Width + layoutgraph.NodeGap; math.Abs(got-want) > 1 {
				t.Errorf("auth widens backup by %v, want %v", got, want)
			}
		})
	}
}

// The alignment moves a block toward the places its connections ask for, and
// a block whose move lines up none of its links and bends one that ran
// straight goes back where it was (keepStoppedBlocks). This is the diagram of
// the test that keeps pemba's ranked placement, kalv's keyword written: the
// lanes shift the rows so that the alignment centers suro between lirr and
// kalv.meti, which bends suro -> lirr and straightens nothing. Reversed, suro
// -> lirr runs straight either way.
func TestBoundScopesPutBackABlockWhoseMoveStraightensNothing(t *testing.T) {
	t.Parallel()
	s := boundSource{"pemba", []string{
		"shape: hierarchy",
		"direction: left",
		"pemba -> suro",
		"suro -> kalv.meti",
		"pemba -> kalv.orla",
		"pemba -> vasko",
		"kalv: {shape: hierarchy; direction: left; meti -> orla; tunik}",
		"kalv.orla -> vasko",
		"suro -> lirr",
	}, []string{"pemba", "suro", "kalv", "meti", "orla", "tunik", "vasko", "lirr"}}
	for variant, source := range s.variants() {
		t.Run(variant, func(t *testing.T) {
			t.Parallel()
			g := compileAndLayoutBoundTALA(t, source)
			requireKeywordScopesRanked(t, g)
			found := false
			for _, e := range g.Edges {
				if !strings.HasSuffix(e.Src.ID, "suro") || !strings.HasSuffix(e.Dst.ID, "lirr") {
					continue
				}
				found = true
				for i := 1; i+1 < len(e.Route); i++ {
					a, b, c := e.Route[i-1], e.Route[i], e.Route[i+1]
					if math.Abs((b.X-a.X)*(c.Y-b.Y)-(b.Y-a.Y)*(c.X-b.X)) > 0.01 {
						t.Errorf("%s bends at %v, want it straight", e.AbsID(), *b)
					}
				}
			}
			if !found {
				t.Fatal("no connection from suro to lirr")
			}
		})
	}
}

// A part in which many connections skip the same ranks is ordered without
// lanes: digest.publish reaches each step of a chain of 32, so those
// connections would take 496 lanes, and ordering the ranks with all of them
// ran out of work and left the scope unranked. Without the lanes, the
// placement with stand-ins and row turns holds, so the ranks do not come from
// the placement without them (TestFailedBoundPlacementRanksWithoutLanes).
func TestBoundScopesRankWhereManyConnectionsSkipRanks(t *testing.T) {
	skipSlowUnderRace(t, 92)
	t.Parallel()
	var b strings.Builder
	b.WriteString("shape: hierarchy\ndigest: {collect; publish; collect -> publish}\n")
	for i := 1; i <= 32; i++ {
		fmt.Fprintf(&b, "digest.publish -> step%d\n", i)
		if i > 1 {
			fmt.Fprintf(&b, "step%d -> step%d\n", i-1, i)
		}
	}
	requireKeywordScopesRanked(t, compileAndLayoutBoundTALA(t, b.String()))
	g, input, incumbent := seedForTest(t, b.String())
	if _, failed, err := placeBoundScopesWith(t.Context(), g, input, incumbent, true); err != nil || failed {
		t.Errorf("the placement with stand-ins and row turns failed (err %v)", err)
	}
}

// When placing the bound scopes with lanes, stand-ins and row turns fails,
// they are ranked again without them (hierarchy.WithLocalOrder). Here the
// placement with them runs out of work: digest.publish reaches each step of a
// chain of eight, and its connections take 28 lanes, which 5,000 units of
// work cannot order. The ranks alone can, and their drawing is the one
// placed.
func TestFailedBoundPlacementRanksWithoutLanes(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("shape: hierarchy\ndigest: {collect; publish; collect -> publish}\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&b, "digest.publish -> step%d\n", i)
		if i > 1 {
			fmt.Fprintf(&b, "step%d -> step%d\n", i-1, i)
		}
	}
	g, input, incumbent := seedForTest(t, b.String())
	ctx := hierarchy.WithBoundWork(t.Context(), 5000)
	if _, failed, err := placeBoundScopesWith(ctx, g, input, incumbent, true); err != nil || !failed {
		t.Fatalf("the placement with lanes did not fail (err %v)", err)
	}
	placed, err := placeBoundScopes(ctx, g, input, incumbent)
	if err != nil {
		t.Fatal(err)
	}
	if placed.graph == incumbent.graph {
		t.Fatal("the scopes were not ranked")
	}
	local, _, err := placeBoundScopesWith(ctx, g, input, incumbent, false)
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[layoutgraph.EntityID]layoutgraph.Node)
	for _, n := range local.graph.Nodes {
		want[n.ID] = *n
	}
	for _, n := range placed.graph.Nodes {
		w := want[n.ID]
		if *n.TopLeft != *w.TopLeft || n.Width != w.Width || n.Height != w.Height {
			t.Errorf("shape %d at %v, %vx%v, want %v, %vx%v as the ranks alone place it", n.ID, *n.TopLeft, n.Width, n.Height, *w.TopLeft, w.Width, w.Height)
		}
	}
}

// Once the blocks are in place, the row inside a block turns toward the
// shapes it connects to: ledger's proxy, which three connections reach from
// search and leave for auth, stands on the side of those, and render on the
// side of backup.
func TestBoundScopesTurnRowsTowardTheirConnections(t *testing.T) {
	t.Parallel()
	requireUncrossedBoundScopes(t, boundSource{"turns", []string{
		"shape: hierarchy",
		"auth: {shape: hierarchy; ingest; audit; ingest -> audit}",
		"search: {shape: hierarchy; cache; shard; mailer; cache -> shard}",
		"ledger: {shape: hierarchy; proxy; render}",
		"backup",
		"backup -> ledger.render",
		"ledger.proxy -> auth.audit",
		"search.cache -> backup",
		"search.mailer -> ledger.proxy",
		"search.shard -> ledger.proxy",
	}, []string{"auth", "search", "ledger", "backup", "ingest", "audit", "cache", "shard", "mailer", "proxy", "render"}})
}

// Diagrams from the same generator, each crossed more with one rule of the
// row turns taken out: the rows turn in three sweeps, toward the shapes
// before them, after them and before them again, each taking among orders
// that cross as many the one that runs the connections to that side the
// shortest way (turnRow); the turns of a block stand only if they cross fewer
// in all, and then a turn the fewer crossings do not need is undone
// (turnRows); and the drawing with the turns replaces the one without only
// when it crosses less without growing or, crossing as much, scores better
// (turnsHold), in the plain ranks as in the lined-up ones.
func TestBoundScopesRowTurnsOnGeneratedDiagrams(t *testing.T) {
	skipSlowUnderRace(t, 56)
	t.Parallel()
	for _, c := range []struct {
		s    boundSource
		most int
	}{
		{boundSource{"three sweeps", []string{
			"shape: hierarchy",
			"media: {shape: hierarchy; index; billing; jobs; billing -> jobs; index -> jobs; files: {shape: hierarchy; queue; trace; metrics; orders; queue -> trace; metrics -> orders; queue -> orders}; files.queue -> jobs}",
			"proxy: {shape: hierarchy; direction: right; store; deploy; store -> deploy; audit: {shape: hierarchy; ledger; agent; users; auth; ledger -> agent; agent -> users; users -> agent}; audit.ledger -> store}",
			"alerts",
			"search",
			"media.files.orders -> search",
			"search -> alerts",
		}, []string{"media", "index", "billing", "jobs", "files", "queue", "trace", "metrics", "orders", "proxy", "store", "deploy", "audit", "ledger", "agent", "users", "auth", "alerts", "search"}}, 0},
		{boundSource{"shortest toward one side", []string{
			"shape: hierarchy",
			"direction: left",
			"replica: {shape: hierarchy; notify; auth; audit; shard; notify -> auth; audit -> shard; audit -> notify; media: {shape: hierarchy; report; ledger; alerts; report -> ledger; ledger -> alerts}; shard -> media.ledger}",
			"files: {shape: hierarchy; api; proxy; api -> proxy; config: {shape: hierarchy; stream; billing; stream -> billing}; config.billing -> api}",
			"vault: {shape: hierarchy; orders; client; orders -> client}",
			"ingest",
			"index",
			"files.config.stream -> ingest",
			"ingest -> index",
			"replica.notify -> index",
		}, []string{"replica", "notify", "auth", "audit", "shard", "media", "report", "ledger", "alerts", "files", "api", "proxy", "config", "stream", "billing", "vault", "orders", "client", "ingest", "index"}}, 0},
		{boundSource{"undone unless fewer", []string{
			"shape: hierarchy",
			"users: {shape: hierarchy; agent; files; media; agent -> files; files -> media; config: {shape: hierarchy; direction: left; portal; batch; deploy; portal -> batch; batch -> portal}; agent -> config.portal}",
			"ledger: {shape: hierarchy; billing; backup}",
			"proxy",
			"ledger.billing -> proxy",
			"ledger.billing -> users.media",
			"users.config.batch -> ledger.backup",
			"users.config.batch -> proxy",
			"users.config.deploy -> proxy",
		}, []string{"users", "agent", "files", "media", "config", "portal", "batch", "deploy", "ledger", "billing", "backup", "proxy"}}, 0},
		{boundSource{"each undone unless needed", []string{
			"shape: hierarchy",
			"direction: right",
			"stream: {shape: hierarchy; auth; batch; gateway: {shape: hierarchy; direction: right; ledger; deploy; ledger -> deploy}; batch -> gateway.ledger}",
			"portal: {shape: hierarchy; audit; metrics; cache; notify; metrics -> cache; agent: {shape: hierarchy; backup; worker; proxy; alerts; backup -> worker; proxy -> alerts; backup -> proxy}; metrics -> agent.backup}",
			"api: {shape: hierarchy; ingest; users; vault; files; users -> vault; files -> users}",
			"api.ingest -> stream.batch",
			"api.users -> portal.audit",
			"portal.audit -> api.ingest",
			"stream.auth -> portal.agent.worker",
			"stream.auth -> portal.audit",
		}, []string{"stream", "auth", "batch", "gateway", "ledger", "deploy", "portal", "audit", "metrics", "cache", "notify", "agent", "backup", "worker", "proxy", "alerts", "api", "ingest", "users", "vault", "files"}}, 1},
		{boundSource{"no more area", []string{
			"shape: hierarchy",
			"direction: left",
			"portal: {shape: hierarchy; jobs; parser; stream; client; parser -> stream; stream -> client; jobs -> parser; index: {shape: hierarchy; mailer; notify; mailer -> notify}; jobs -> index.notify}",
			"replica: {shape: hierarchy; api; vault; deploy; ledger: {shape: hierarchy; trace; loader; queue; trace -> loader; queue -> loader}; vault -> ledger.loader}",
			"gateway: {shape: hierarchy; config; report; router; report -> router}",
			"portal.index.mailer -> replica.vault",
			"portal.jobs -> replica.ledger.trace",
			"portal.parser -> replica.ledger.queue",
			"portal.stream -> gateway.report",
			"portal.stream -> replica.deploy",
			"replica.deploy -> gateway.router",
			"replica.vault -> portal.index.mailer",
		}, []string{"portal", "jobs", "parser", "stream", "client", "index", "mailer", "notify", "replica", "api", "vault", "deploy", "ledger", "trace", "loader", "queue", "gateway", "config", "report", "router"}}, 7},
		{boundSource{"a better score on a tie", []string{
			"shape: hierarchy",
			"files: {shape: hierarchy; replica; orders}",
			"deploy: {shape: hierarchy; mailer; worker; store; mailer -> worker; worker -> store; queue: {shape: hierarchy; ingest; alerts; index; server}; queue.alerts -> store}",
			"deploy.mailer -> files.replica",
			"deploy.queue.alerts -> files.replica",
			"deploy.worker -> files.replica",
			"files.orders -> deploy.queue.ingest",
			"files.orders -> deploy.worker",
			"files.replica -> deploy.queue.index",
		}, []string{"files", "replica", "orders", "deploy", "mailer", "worker", "store", "queue", "ingest", "alerts", "index", "server"}}, 2},
		{boundSource{"plain ranks too", []string{
			"shape: hierarchy",
			"direction: right",
			"report: {shape: hierarchy; cache; jobs; trace; router; cache -> jobs; jobs -> trace; trace -> router; gateway: {shape: hierarchy; api; loader; api -> loader}; gateway.api -> trace}",
			"config: {shape: hierarchy; search; vault; backup; search -> vault; vault -> backup; portal: {shape: hierarchy; server; billing; server -> billing}; portal.server -> search}",
			"agent",
			"metrics",
			"config.search -> report.gateway.api",
			"metrics -> config.vault",
			"metrics -> report.cache",
		}, []string{"report", "cache", "jobs", "trace", "router", "gateway", "api", "loader", "config", "search", "vault", "backup", "portal", "server", "billing", "agent", "metrics"}}, 2},
	} {
		t.Run(c.s.name, func(t *testing.T) {
			t.Parallel()
			requireBoundScopesCrossAtMost(t, c.s, c.most)
		})
	}
}

// The ranked parts of a scope stand side by side across the flow, and the rows
// turn that strip too, so the connections from outside decide its order: in
// server, the chain from billing, which worker reaches, goes to worker's side
// and the chain from audit to client's, so worker -> server.billing does not
// cross client -> server.audit. The second diagram runs right and has three
// chains. Both come from the generator; each crossed in every variant with its
// parts in written order.
func TestBoundScopesOrderRankedPartsByConnectionsOutside(t *testing.T) {
	t.Parallel()
	for _, s := range []boundSource{
		{"two chains", []string{
			"shape: hierarchy",
			"server: {shape: hierarchy; audit; trace; audit -> trace; billing; agent; billing -> agent}",
			"notify -> client",
			"orders -> worker",
			"client -> server.audit",
			"worker -> server.billing",
			"server.audit -> metrics",
		}, []string{"server", "audit", "trace", "billing", "agent", "notify", "client", "orders", "worker", "metrics"}},
		{"three chains", []string{
			"shape: hierarchy",
			"direction: right",
			"portal: {shape: hierarchy; router; search; router -> search; render; index; render -> index; users; alerts; users -> alerts}",
			"audit -> metrics",
			"audit -> queue",
			"batch -> vault",
			"vault -> portal.router",
			"queue -> portal.render",
			"metrics -> portal.users",
			"portal.router -> client",
		}, []string{"portal", "router", "search", "render", "index", "users", "alerts", "audit", "metrics", "queue", "batch", "vault", "client"}},
	} {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			requireUncrossedBoundScopes(t, s)
		})
	}
}

// requireKeywordChildrenApart fails t when two shapes directly inside a
// container with shape: hierarchy of a laid-out diagram overlap or stand
// nearer each other than blocks keep apart (layoutgraph.NodeGap).
func requireKeywordChildrenApart(t testing.TB, g *d2graph.Graph) {
	t.Helper()
	for _, scope := range g.Objects {
		if !strings.EqualFold(scope.Shape.Value, d2target.ShapeHierarchy) {
			continue
		}
		for i, a := range scope.ChildrenArray {
			for _, b := range scope.ChildrenArray[i+1:] {
				across := max(a.TopLeft.X-b.TopLeft.X-b.Width, b.TopLeft.X-a.TopLeft.X-a.Width)
				along := max(a.TopLeft.Y-b.TopLeft.Y-b.Height, b.TopLeft.Y-a.TopLeft.Y-a.Height)
				if gap := max(across, along); gap < layoutgraph.NodeGap-0.5 {
					t.Errorf("%s and %s stand %v apart (less than nothing where they overlap), want at least %v", a.AbsID(), b.AbsID(), gap, layoutgraph.NodeGap)
				}
			}
		}
	}
}

// A shape that no connection inside its scope joins stands apart from the
// ranked parts and keeps its place, so the slots of the strip of parts do not
// hold it (partBlocks): in dell, in this diagram from the generator, the oval
// hazel stands between the parts grove -> north and amber -> quill, and
// turning the strip put grove -> north over hazel. A scope with a shape apart
// among its parts or near them keeps the order of its parts. The second
// diagram runs right; there flint -> slate went over the oval reed.
func TestBoundScopesTurnNoPartOverAShapeApart(t *testing.T) {
	t.Parallel()
	for _, s := range []boundSource{
		{"up", []string{
			"shape: hierarchy",
			"direction: up",
			"dell: {shape: hierarchy; direction: up; amber: {shape: person}; hazel: {shape: oval; height: 140}; north; quill: {shape: person}; grove -> north; amber -> quill; grove}",
			"zinc -> vale",
			"zinc -> dell.grove",
			"zinc -> dell.grove",
			"dell.quill -> vale",
			"dell.hazel -> knoll",
		}, []string{"dell", "amber", "hazel", "north", "quill", "grove", "zinc", "vale", "knoll"}},
		{"right", []string{
			"shape: hierarchy",
			"direction: up",
			"north: {shape: hierarchy; direction: right; upland -> brook; brook; reed: {shape: oval; height: 100}; flint -> slate; slate; upland; flint: {height: 150}}",
			"basil -> north.upland",
			"basil -> north.upland",
			"north.reed -> larch",
		}, []string{"north", "upland", "brook", "reed", "flint", "slate", "basil", "larch"}},
	} {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutBoundTALA(t, source)
				requireKeywordScopesRanked(t, g)
				requireKeywordChildrenApart(t, g)
			})
		}
	}
}

// requireKeywordFramesKeepRoom fails t when a shape directly inside a
// container with shape: hierarchy of a laid-out diagram stands nearer a side
// of the container than the room its frame keeps clear on that side
// (ContainerPadding).
func requireKeywordFramesKeepRoom(t *testing.T, g *d2graph.Graph) {
	t.Helper()
	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
		t.Fatal(err)
	}
	frames := make(map[string]*layoutgraph.Node)
	for _, n := range lg.Nodes {
		if n.D2ID != nil {
			frames[*n.D2ID] = n
		}
	}
	for _, scope := range g.Objects {
		frame := frames[scope.AbsID()]
		if frame == nil || !strings.EqualFold(scope.Shape.Value, d2target.ShapeHierarchy) {
			continue
		}
		room := lg.ContainerPadding(frame, false)
		for _, c := range scope.ChildrenArray {
			left, top := c.TopLeft.X-scope.TopLeft.X, c.TopLeft.Y-scope.TopLeft.Y
			right, bottom := scope.TopLeft.X+scope.Width-c.TopLeft.X-c.Width, scope.TopLeft.Y+scope.Height-c.TopLeft.Y-c.Height
			if left < room.Left()-0.5 || top < room.Top()-0.5 || right < room.Right()-0.5 || bottom < room.Bottom()-0.5 {
				t.Errorf("%s stands %v, %v, %v and %v from the left, top, right and bottom of %s, inside the room of %v, %v, %v and %v its frame keeps clear",
					c.AbsID(), left, top, right, bottom, scope.AbsID(), room.Left(), room.Top(), room.Right(), room.Bottom())
			}
		}
	}
}

// A part's block is a box around the shapes of the part and no shape, so
// placing the scope around a ranked scope moves the shapes of its parts but
// not the boxes that keepRows took for them, and the turns judged the room
// the frame keeps clear against the boxes where they stood before (fitPart):
// clove, ranked inside dell in this diagram from the generator, turned its
// parts 14 pixels into that room.
func TestBoundScopesTurnPartsClearOfAFrameInside(t *testing.T) {
	t.Parallel()
	s := boundSource{"inside", []string{
		"shape: hierarchy",
		"direction: up",
		"dell: {shape: hierarchy; direction: right; knoll: {height: 200}; clove: {shape: hierarchy; direction: left; reed; upland; brook -> coral; elm: {height: 110}; north: {shape: person}; coral; north -> elm; brook; upland -> reed}}",
		"fern -> wren",
		"fern -> dell.clove.brook",
		"zinc -> dell.clove.brook",
	}, []string{"dell", "knoll", "clove", "reed", "upland", "brook", "coral", "elm", "north", "fern", "wren", "zinc"}}
	for variant, source := range s.variants() {
		t.Run(variant, func(t *testing.T) {
			t.Parallel()
			g := compileAndLayoutBoundTALA(t, source)
			requireKeywordScopesRanked(t, g)
			requireKeywordFramesKeepRoom(t, g)
		})
	}
}

// The slots of the strip of parts keep the gaps between the parts as they
// stand, with the labels and loops that reach out of them (turnRow), so a gap
// that a label narrows comes between two shapes in another order: in north,
// in this diagram from the generator, the label under the person pine ends 15
// pixels from the part flint -> clove -> moss, and turned, flint stood 15
// pixels from pine. A scope whose parts stand nearer each other than blocks
// keep apart keeps the order of its parts (partBlocks). The second diagram
// runs right.
func TestBoundScopesTurnPartsOnlyWhereTheyStandApart(t *testing.T) {
	t.Parallel()
	for _, s := range []boundSource{
		{"left", []string{
			"shape: hierarchy",
			"direction: left",
			"north: {shape: hierarchy; direction: left; coral -> hazel; thorn; clove -> moss; flint -> clove; moss; clove: {width: 110}; pine -> thorn; pine: {shape: person}; aspen; flint; coral; hazel; thorn -> aspen}",
			"larch -> north.flint",
			"vale -> north.coral",
			"north.moss -> vale",
			"north.moss -> larch",
		}, []string{"north", "coral", "hazel", "thorn", "clove", "moss", "flint", "pine", "aspen", "larch", "vale"}},
		{"right", []string{
			"shape: hierarchy",
			"direction: right",
			"elm: {shape: hierarchy; direction: right; grove -> wren; grove: {height: 110}; coral; knoll -> coral; wren; brook: {width: 180}; clove -> brook; knoll: {shape: person}; clove}",
			"slate -> quill",
			"quill -> elm.knoll",
			"elm.brook -> slate",
			"elm.wren -> slate",
			"elm.brook -> slate",
		}, []string{"elm", "grove", "wren", "coral", "knoll", "brook", "clove", "slate", "quill"}},
	} {
		for variant, source := range s.variants() {
			t.Run(s.name+"/"+variant, func(t *testing.T) {
				t.Parallel()
				g := compileAndLayoutBoundTALA(t, source)
				requireKeywordScopesRanked(t, g)
				requireKeywordChildrenApart(t, g)
			})
		}
	}
}

// The drawing with the turns stands only if it adds no defect the inspection
// counts (turnsHold): turning the rows of this diagram from the generator
// would cross fewer connections but bring two to the same point on a shape,
// where one end hides the other.
func TestBoundScopesKeepTurnsThatAddNoDefect(t *testing.T) {
	skipSlowUnderRace(t, 11)
	t.Parallel()
	s := boundSource{"defects", []string{
		"shape: hierarchy",
		"cache: {shape: hierarchy; report; events; users; media; report -> events; events -> users; report -> media}",
		"shard: {shape: hierarchy; proxy; deploy; batch; proxy -> deploy; deploy -> batch; batch -> proxy; notify: {shape: hierarchy; billing; vault; parser; vault -> parser; billing -> parser}; notify.vault -> proxy}",
		"store: {shape: hierarchy; audit; stream; files; orders; files -> orders; orders -> stream}",
		"cache.events -> shard.proxy",
		"cache.users -> shard.deploy",
		"shard.notify.billing -> store.stream",
		"store.audit -> cache.events",
		"store.audit -> shard.notify.parser",
		"store.stream -> cache.report",
	}, []string{"cache", "report", "events", "users", "media", "shard", "proxy", "deploy", "batch", "notify", "billing", "vault", "parser", "store", "audit", "stream", "files", "orders"}}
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
			if m.HiddenTerminals != 0 || m.NodeOverlaps != 0 || m.RouteObstructions != 0 || m.TextOcclusions != 0 {
				t.Errorf("%d hidden ends, %d overlaps, %d obstructions and %d occlusions, want none", m.HiddenTerminals, m.NodeOverlaps, m.RouteObstructions, m.TextOcclusions)
			}
		})
	}
}

// A block whose connections on one side ask for different places across the
// flow goes to the lower median of those places, where one of them runs
// straight, when the drawing then crosses fewer connections inside
// (medianHolds): in index, alerts, which both shapes of ledger reach, goes
// under config, and the connections between index and auth run straight past
// it instead of around. The diagrams come from the generator; each crossed
// once in every variant with such blocks kept in place.
func TestBoundScopesMoveBlocksToTheMedianOfTheirConnections(t *testing.T) {
	t.Parallel()
	for _, s := range []boundSource{
		{"down", []string{
			"shape: hierarchy",
			"index: {shape: hierarchy; ledger {config; trace}; replica; alerts; ledger -> replica; ledger.config -> alerts; ledger.trace -> alerts}",
			"auth: {shape: hierarchy; worker; report}",
			"auth.report -> index.ledger.trace",
			"index.ledger.config -> auth.worker",
		}, []string{"index", "ledger", "config", "trace", "replica", "alerts", "auth", "worker", "report"}},
		{"left", []string{
			"shape: hierarchy",
			"direction: left",
			"shard: {shape: hierarchy; router {api; notify}; events; index; router -> events; router.notify -> index; router.api -> index}",
			"batch",
			"auth: {shape: hierarchy; loader}",
			"shard.events -> batch",
			"shard.router.api -> auth.loader",
		}, []string{"shard", "router", "api", "notify", "events", "index", "batch", "auth", "loader"}},
		{"right", []string{
			"shape: hierarchy",
			"direction: right",
			"config: {shape: hierarchy; trace {search; parser}; jobs; worker; trace -> jobs; trace.search -> worker; trace.parser -> worker}",
			"notify: {shape: hierarchy; replica}",
			"report",
			"config.worker -> notify.replica",
			"report -> config.trace.parser",
		}, []string{"config", "trace", "search", "parser", "jobs", "worker", "notify", "replica", "report"}},
	} {
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			requireUncrossedBoundScopes(t, s)
		})
	}
}

// The median stands only where its drawing crosses fewer connections inside
// than the blocks kept in place (medianHolds). In the first diagram, the
// trial keeps blocks in place whose median crosses more once drawn: with the
// median always kept, the three cross 3 times instead of 2. In the second,
// the median stands, and the lined-up placement hides one more end of a
// connection at another's than the plain ranks: it may, where the median
// stood, and without that the diagram as written crosses 6 times instead of
// 2.
func TestBoundScopesKeepTheMedianWhereItCrossesFewer(t *testing.T) {
	skipSlowUnderRace(t, 16)
	t.Parallel()
	for _, tc := range []struct {
		source boundSource
		most   int
	}{
		{boundSource{"refused", []string{
			"shape: hierarchy",
			"orders: {shape: hierarchy; queue; deploy; ingest; queue -> deploy; deploy -> ingest}",
			"batch: {shape: hierarchy; jobs; proxy; render; jobs -> render; index: {shape: hierarchy; portal; worker; loader; auth; portal -> worker; worker -> loader; worker -> loader}; jobs -> index.auth}",
			"cache: {shape: hierarchy; store; client; store -> client}",
			"batch.jobs -> cache.store",
			"batch.render -> cache.client",
			"cache.client -> orders.queue",
			"cache.store -> batch.jobs",
			"orders.deploy -> cache.client",
			"orders.ingest -> batch.index.auth",
		}, []string{"orders", "queue", "deploy", "ingest", "batch", "jobs", "proxy", "render", "index", "portal", "worker", "loader", "auth", "cache", "store", "client"}}, 2},
		{boundSource{"hidden end", []string{
			"shape: hierarchy",
			"notify: {shape: hierarchy; deploy; batch; gateway: {shape: hierarchy; report; auth}; batch -> gateway.auth}",
			"files: {shape: hierarchy; search; server; store; alerts; search -> server; server -> store; parser: {shape: hierarchy; users; ledger}; server -> parser.ledger}",
			"vault: {shape: hierarchy; proxy; backup; render; proxy -> backup}",
			"media",
			"files.alerts -> vault.render",
			"files.search -> media",
			"media -> files.parser.users",
			"media -> files.search",
			"notify.gateway.auth -> media",
			"vault.backup -> files.parser.users",
			"vault.render -> files.parser.users",
		}, []string{"notify", "deploy", "batch", "gateway", "report", "auth", "files", "search", "server", "store", "alerts", "parser", "users", "ledger", "vault", "proxy", "backup", "render", "media"}}, 8},
	} {
		t.Run(tc.source.name, func(t *testing.T) {
			t.Parallel()
			requireBoundScopesCrossAtMost(t, tc.source, tc.most)
		})
	}
}

// The median is judged with the rows turned, before the turns are; where the
// turns then do not stand, the median is judged again, against blocks kept in
// place without turns (placeBoundScopesWith). In this diagram from the
// generator, as written and reversed, the median stood with the turns, which
// did not; without them it crossed one connection where the blocks kept in
// place crossed none.
func TestBoundScopesJudgeTheMedianAgainWithoutTheTurns(t *testing.T) {
	skipSlowUnderRace(t, 12)
	t.Parallel()
	requireBoundScopesCrossAtMost(t, boundSource{"median", []string{
		"shape: hierarchy",
		"billing: {shape: hierarchy; notify; worker; portal: {shape: hierarchy; loader; ledger; loader -> ledger}; worker -> portal.loader}",
		"jobs: {shape: hierarchy; users; vault; trace: {shape: hierarchy; auth; report; client; report -> client; auth -> client}; trace.auth -> users}",
		"stream: {shape: hierarchy; proxy; audit; files}",
		"mailer",
		"media",
		"billing.portal.ledger -> media",
		"jobs.trace.client -> mailer",
		"media -> mailer",
		"stream.files -> mailer",
		"stream.proxy -> billing.worker",
		"stream.proxy -> jobs.users",
	}, []string{"billing", "notify", "worker", "portal", "loader", "ledger", "jobs", "users", "vault", "trace", "auth", "report", "client", "stream", "proxy", "audit", "files", "mailer", "media"}}, 1)
}
