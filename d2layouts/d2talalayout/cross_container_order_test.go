package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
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
