package d2talalayout

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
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

// Those connections count where they cross the others but not how far they
// run, since the shapes outside are placed after the container. Pulled toward
// audit, agent would stand between api and backup, and its connection to
// audit would cross media -> backup.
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
