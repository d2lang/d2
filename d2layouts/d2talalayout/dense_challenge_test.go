package d2talalayout

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// layoutDense lays g out as Layout first draws a diagram that writes
// orthogonal: false on itself and on every container: with the dense layered
// layout, its curves compared against a second placement.
func layoutDense(ctx context.Context, g *d2graph.Graph) error {
	res, err := denseLaidOut(ctx, g)
	if err != nil {
		return err
	}
	return applySeedResult(ctx, g, res)
}

// denseLaidOut is the drawing layoutDense applies to g.
func denseLaidOut(ctx context.Context, g *d2graph.Graph) (seedResult, error) {
	input, err := newSeedInput(ctx, g)
	if err != nil {
		return seedResult{}, err
	}
	ctx = hierarchy.WithWrittenOrder(ctx, input.graph)
	res, ok, err := tryDenseDirectedLayout(ctx, g, input, false)
	if err != nil {
		return seedResult{}, err
	}
	if !ok {
		return seedResult{}, errors.New("the dense layout does not take this diagram")
	}
	return considerCurvePlacement(ctx, g, input, res)
}

func layoutTALA(ctx context.Context, g *d2graph.Graph) error {
	return Layout(ctx, g, nil)
}

// layoutFirstSeed lays g out as Layout does, from its first default seed
// only, the seed the challenge starts from.
func layoutFirstSeed(ctx context.Context, g *d2graph.Graph) error {
	return Layout(ctx, g, &Options{Seeds: DefaultOptions().Seeds[:1]})
}

// drawnWith compiles src and lays it out with layout.
func drawnWith(t *testing.T, src string, layout d2graph.LayoutGraph) *d2target.Diagram {
	t.Helper()
	return drawnIn(t.Context(), t, src, layout)
}

// probed lays src out with Layout under a challengeProbe whose fail is fail,
// and returns the drawing and the probe.
func probed(t *testing.T, src string, fail error) (*d2target.Diagram, *challengeProbe) {
	t.Helper()
	probe := &challengeProbe{fail: fail, kept: -1}
	return drawnIn(context.WithValue(t.Context(), challengeProbeKey{}, probe), t, src, layoutTALA), probe
}

// drawnIn compiles src and lays it out with layout in ctx.
func drawnIn(ctx context.Context, t *testing.T, src string, layout d2graph.LayoutGraph) *d2target.Diagram {
	t.Helper()
	d, _, err := d2lib.Compile(ctx, src, &d2lib.CompileOptions{
		Layout:         new("tala"),
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
	})
	if err != nil {
		t.Fatalf("d2lib.Compile: %v", err)
	}
	return d
}

// probedAsTheCLI compiles src as the d2 command does, its boards reusing a
// layout where they can and its steps continuing the board before them, and
// lays it out with Layout under a challengeProbe whose fail is fail.
func probedAsTheCLI(t *testing.T, src string, fail error) (*d2target.Diagram, *challengeProbe) {
	t.Helper()
	probe := &challengeProbe{fail: fail, kept: -1}
	d, _ := compiledAsTheCLI(t, src, probe)
	return d, probe
}

// compiledAsTheCLI compiles src as probedAsTheCLI does, under probe.
func compiledAsTheCLI(t *testing.T, src string, probe *challengeProbe) (*d2target.Diagram, *d2graph.Graph) {
	t.Helper()
	return compiledUnder(t, src, probe, map[string]d2graph.LayoutContinuation{"tala": ContinueBoard})
}

// compiledUnder compiles src as compiledAsTheCLI does, continuing a board
// with continuations instead.
func compiledUnder(t *testing.T, src string, probe *challengeProbe, continuations map[string]d2graph.LayoutContinuation) (*d2target.Diagram, *d2graph.Graph) {
	t.Helper()
	d, g, err := d2lib.Compile(context.WithValue(t.Context(), challengeProbeKey{}, probe), src, &d2lib.CompileOptions{
		Layout:              new("tala"),
		LayoutResolver:      func(string) (d2graph.LayoutGraph, error) { return layoutTALA, nil },
		RouterResolver:      func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
		LayoutReuse:         true,
		LayoutContinuations: continuations,
		LayoutTweens:        map[string]d2graph.LayoutTween{"tala": TweenResize},
	})
	if err != nil {
		t.Fatalf("d2lib.Compile: %v", err)
	}
	return d, g
}

// boardHeights lists the height d2 draws each board of d at, the root first,
// then its layers, scenarios and steps, each with its own boards.
func boardHeights(d *d2target.Diagram) []int {
	tl, br := d.BoundingBox()
	heights := []int{br.Y - tl.Y}
	for _, boards := range [][]*d2target.Diagram{d.Layers, d.Scenarios, d.Steps} {
		for _, b := range boards {
			heights = append(heights, boardHeights(b)...)
		}
	}
	return heights
}

// sameDrawing reports whether two drawings of a diagram put every shape and
// route every connection alike.
func sameDrawing(a, b *d2target.Diagram) bool {
	if len(a.Shapes) != len(b.Shapes) || len(a.Connections) != len(b.Connections) {
		return false
	}
	for i, s := range a.Shapes {
		if o := b.Shapes[i]; s.ID != o.ID || s.Pos != o.Pos || s.Width != o.Width || s.Height != o.Height {
			return false
		}
	}
	for i, c := range a.Connections {
		o := b.Connections[i]
		if c.ID != o.ID || len(c.Route) != len(o.Route) {
			return false
		}
		for k, p := range c.Route {
			if *p != *o.Route[k] {
				return false
			}
		}
	}
	return true
}

// bendsOf counts the bends in conns as routeBends does, loops included.
func bendsOf(conns []d2target.Connection) int {
	g := &layoutgraph.Graph{}
	for _, c := range conns {
		g.Edges = append(g.Edges, &layoutgraph.Edge{From: &layoutgraph.Node{}, To: &layoutgraph.Node{}, IsCurve: c.IsCurve, Points: c.Route})
	}
	return routeBends(g)
}

// The dense layout crosses two connections of this diagram and covers five
// labels; the regular layout's drawing, ranked along the written direction,
// crosses one and covers two. Four connections end at the release branch.
const releases = `layout: hierarchical {orthogonal: false}
direction: right
feature branch -> pull request: open
pull request -> review: request
review -> pull request: changes
review -> main: approve + merge
main -> nightly: cron
main -> release branch: cut
nightly -> qa: build
release branch -> qa: rc build
qa -> release branch: bug found
qa -> sign off: green
sign off -> app store: submit
sign off -> play store: submit
app store -> release branch: rejected
app store -> live: approved
play store -> live: approved
live -> hotfix: crash spike
hotfix -> release branch: cherry pick
`

// lengths is a diagram whose n0 has five connections to n1.
const lengths = `layout: hierarchical {orthogonal: false}
direction: left
n0: {width: 50}
n1: {width: 50}
n2: {shape: circle}
n3: {shape: person}
n4: {shape: cylinder}
n0 -> n1
n1 -> n0: write
n1 -> n0
n0 -> n1: sync
n0 -> n1
n2 -> n1
n3 -> n1
n4 -> n1
n1 -> n2: back
n2 -> n3
n3 -> n4
`

// The challenge keeps every shape at its own size, the size d2 measures it at
// before layout, where the regular layout grows shapes when it draws the
// diagram itself from the same first seed. Layout keeps the regular drawing of
// each diagram, or the ranked one, but for wide fan, whose regular drawing at
// its shapes' own sizes loses to the dense one; and each case says what grows
// a shape of it without placement.KeepShapeSizes, or else makes Layout keep
// the dense drawing. Where a case names a pass (open), Layout's drawing grows
// a shape if the challenge lets that pass grow them. The last six diagrams
// come from random generators.
func TestTheChallengeKeepsShapeSizes(t *testing.T) {
	skipSlowUnderRace(t, 12)
	for _, tc := range []struct {
		name, src, open string
		kept            int
	}{
		// Before placement, the gateway grows to space out the ends of its
		// connections, and Layout keeps the dense drawing.
		{name: "platform", src: `layout: hierarchical {orthogonal: false}
clients: Mobile and Web {shape: person}
edge: Edge {
  layout: hierarchical {orthogonal: false}
  cdn: CDN {shape: cloud}
  lb: Load Balancer
  gateway: API Gateway {shape: hexagon}
  cdn -> lb
  lb -> gateway
}
services: Services {
  layout: hierarchical {orthogonal: false}
  catalog: Catalog Service
  cart: Cart Service
  checkout: Checkout Service
  identity: Identity {
    layout: hierarchical {orthogonal: false}
    users: Users API
    tokens: Token Service
    users -> tokens: issue
  }
  cart -> catalog: prices
  checkout -> cart: read cart
}
data: Data {
  layout: hierarchical {orthogonal: false}
  pg: Postgres {shape: cylinder}
  redis: Redis Cache {shape: cylinder}
  kafka: Kafka {shape: queue}
}
clients -> edge.cdn
edge.gateway -> services.identity.tokens: verify token
edge.gateway -> services.catalog
edge.gateway -> services.cart
edge.gateway -> services.checkout
services.catalog -> data.redis
services.catalog -> data.pg
services.cart -> data.redis
services.checkout -> data.kafka: order placed
services.identity.users -> data.pg
`, kept: 0},
		// Shapes grow before placement, or the release branch in its
		// directed scope.
		{name: "releases", src: releases, kept: 1},
		// The e2e tests grow to the width of the security scan, the two
		// grouped for their same neighbours; the integration tests grow in
		// the elastic stretch; or staging grows before placement.
		{name: "pipeline", src: `layout: hierarchical {orthogonal: false}
direction: right
dev: {
  layout: hierarchical {orthogonal: false}
  direction: right
  push: git push
  pr: pull request
  push -> pr
}
build: {
  layout: hierarchical {orthogonal: false}
  direction: right
  lint
  compile
  unit: unit tests
  image: container image
  compile -> unit
  compile -> image
}
verify: {
  layout: hierarchical {orthogonal: false}
  direction: right
  integ: integration tests
  e2e: e2e tests
  scan: security scan
}
release: {
  layout: hierarchical {orthogonal: false}
  direction: right
  staging
  approve: manual approval
  prod: production
  staging -> approve -> prod
}
dev.pr -> build.lint
dev.pr -> build.compile
build.unit -> verify.integ
build.image -> verify.integ
build.image -> verify.e2e
build.image -> verify.scan
build.lint -> release.staging: gate
verify.integ -> release.staging
verify.e2e -> release.staging
verify.scan -> release.staging: report
`, kept: 1},
		// n0 grows for its five connections to n1 in the trial for its ports
		// (TestThePortLengthTrialKeepsShapeSizesWhenTold), or shapes grow in
		// their directed scope or before placement, and Layout keeps the
		// dense drawing.
		{name: "lengths", src: lengths, kept: 0},
		// Scan.start and Save.done grow to the width of the fan of nine
		// branches between them (TestMatchedBranchesKeepShapeSizesWhenTold),
		// and Layout keeps that drawing; at their own sizes the regular
		// drawing crosses nine times, and Layout keeps the dense one.
		{name: "wide fan", src: wideFan(true), kept: -1},
		// n0 and n1 grow to give the ends of the connections between them
		// room on their faces, or before placement.
		{name: "visibility", src: `layout: hierarchical {orthogonal: false}
direction: left
n0: db
n1: api
n2: api
n2 <- n0
n0 -- n2
n1 -> n0: api
n1 -> n0: api
n1 -> n0: api
n0 -> n1
n0 -> n1
`, open: "visibility", kept: 0},
		// In the nested layout, n0 grows to give the arrows that come into it
		// room on its face; or shapes grow before placement, and Layout keeps
		// the dense drawing.
		{name: "nested", src: `layout: hierarchical {orthogonal: false}
direction: left
c0: store {
  layout: hierarchical {orthogonal: false}
  direction: left
  m0: queue
  m1: auth
  m0 -> m1
}
c1: pay {
  layout: hierarchical {orthogonal: false}
  direction: left
  m0: a
  m1: auth
  m2: ledger
  m0 -> m1
}
n0: web
c1.m2 -> n0
c1.m2 -> n0
c1.m2 -> n0
c1.m2 -> n0
c0.m1 -> n0
`, kept: 0},
		// The run of steps is drawn at the height of its tallest, or shapes
		// grow before placement; or they grow in their directed scope, and
		// Layout keeps the dense drawing.
		{name: "steps", src: `layout: hierarchical {orthogonal: false}
direction: right
s0: "test\nship\nrelease" {shape: step}
s1: "verify\nrelease" {shape: step}
s2: "verify" {shape: step}
s3: "merge\ntest" {shape: step}
s4: "deploy\nplan" {shape: step}
s0 -> s1
s1 -> s2
s2 -> s3
s3 -> s4
n0: "ship"
n1: "test"
n2: "ship"
n3: "ship"
n0 <-> s2
n3 -> n1
s2 <-> s3: ship
s1 -- n0
s2 -> n0
s2 <- n1
n2 -- n0: test
s2 -> n0
`, kept: 0},
		// n3 grows to fit a fan of connections, or shapes grow before
		// placement.
		{name: "fans", src: `layout: hierarchical {orthogonal: false}
direction: right
h: h
c0: db
c0 -> h
c1: db
c1 -> h
c2: db
c2 -> h
n0: a
n1: load balancer
n2: x
n3: queue
n3 -- n1
n0 <-> c1: cache
n0 <-> c1
n0 <-> c1
n3 -> c0
`, open: "fans", kept: 0},
		// In the matched-branch placement, b.j grows to give the arrows that
		// come into it room on its face.
		{name: "matched", src: `layout: hierarchical {orthogonal: false}
a: {
  layout: hierarchical {orthogonal: false}
  f: a much wider hub label
  a3: "a much longer label for a shape api"
  a0: "logs load balancer"
  a2: "reporting pipeline"
  a1: "feed"
  f -> a3
  f -> a0
  f -> a2
  f -> a1
}
b: {
  layout: hierarchical {orthogonal: false}
  j: api
  b2: "users checkout flow\ndb"
  b3: "mail checkout flow\njobs"
  b0: "checkout flow worker"
  b1: "vault z"
  b2 -> j
  b3 -> j
  b1 -> j
  b0 -> j
}
a.a2 -> b.b2
a.a1 -> b.b1
a.a3 -> b.b3
a.a0 -> b.b0
`, kept: 0},
		// c0.n0_0 grows in the trial that straightens parallel bands, or
		// before placement.
		{name: "bands", src: `layout: hierarchical {orthogonal: false}
c0: "logs a\nindex" {
  layout: hierarchical {orthogonal: false}
  n0_0: "y queue"
}
c1: "index orders" {
  layout: hierarchical {orthogonal: false}
  n1_0: "worker"
  n1_1: "db pay\nidentity service"
  n1_2: "billing"
  n1_3: "users"
  n1_4: "jobs auth"
}
c0.n0_0 -> c1.n1_1
c0.n0_0 -> c1.n1_4
c0.n0_0 -> c1.n1_1
c0.n0_0 -> c1.n1_1
c0.n0_0 -> c1.n1_1
c0.n0_0 -> c1.n1_3
c0.n0_0 -> c1.n1_4
`, open: "bands", kept: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, probe := probed(t, tc.src, nil)
			if probe.finished != 1 || len(probe.candidates) <= tc.kept || probe.kept != tc.kept {
				t.Fatalf("the challenge finished %d regular drawings and Layout kept drawing %d of %+v, want 1 and %d", probe.finished, probe.kept, probe.candidates, tc.kept)
			}
			regular := drawnWith(t, strings.ReplaceAll(tc.src, "layout: hierarchical {orthogonal: false}", "layout: hierarchical"), layoutFirstSeed)
			if grownPastOwnSize(t, tc.src, regular) == "" {
				t.Fatal("the regular layout grows no shape of this diagram from its first seed, so the test checks nothing")
			}
			if tc.open != "" {
				probe := &challengeProbe{kept: -1, open: tc.open}
				if open := drawnIn(context.WithValue(t.Context(), challengeProbeKey{}, probe), t, tc.src, layoutTALA); grownPastOwnSize(t, tc.src, open) == "" {
					t.Fatalf("Layout's drawing grows no shape where the %s pass may grow them, so the case does not test that pass", tc.open)
				}
			}
			if id := grownPastOwnSize(t, tc.src, got); id != "" {
				t.Errorf("Layout's drawing grows %s", id)
			}
		})
	}
}

// The trial that lengthens a shape for its parallel ports lengthens n0 of
// lengths for its five connections to n1, which a layout that keeps the
// shapes' sizes does not.
func TestThePortLengthTrialKeepsShapeSizesWhenTold(t *testing.T) {
	t.Parallel()
	keep := placement.KeepShapeSizes(t.Context())
	_, input, current := selectedSeed(t, keep, lengths)
	height := func(r seedResult) float64 {
		for _, n := range r.graph.Nodes {
			if n.D2ID != nil && *n.D2ID == "n0" {
				return n.Height
			}
		}
		t.Fatal("no n0")
		return 0
	}
	if r, err := considerPlacementAxes(t.Context(), input, current); err != nil || height(r) <= height(current) {
		t.Fatalf("the trial leaves n0 %v tall (%v), so the test checks nothing", height(r), err)
	}
	if r, err := considerPlacementAxes(keep, input, current); err != nil || height(r) != height(current) {
		t.Errorf("the trial makes n0 %v tall (%v) in a layout that keeps the shapes' sizes, want %v", height(r), err, height(current))
	}
}

// wideFan is a fan of nine branches from Scan.start to Save.done, with the
// keyword on every scope if keyword.
func wideFan(keyword bool) string {
	var src strings.Builder
	if keyword {
		src.WriteString("layout: hierarchical {orthogonal: false}\nScan: {layout: hierarchical {orthogonal: false}}\nSave: {layout: hierarchical {orthogonal: false}}\n")
	}
	for i := range 9 {
		fmt.Fprintf(&src, "Scan.start -> Scan.page%d\nSave.key%d -> Save.done\n", i, i)
	}
	for i := range 9 {
		fmt.Fprintf(&src, "Scan.page%d -> Save.key%d\n", i, 8-i)
	}
	return src.String()
}

// The matched-branch placement widens Scan.start and Save.done of wideFan to
// the width of the fan between them, which a layout that keeps the shapes'
// sizes does not: it leaves the fan to the nested router.
func TestMatchedBranchesKeepShapeSizesWhenTold(t *testing.T) {
	t.Parallel()
	keep := placement.KeepShapeSizes(t.Context())
	in, err := newSeedInput(keep, handoffGraph(t, wideFan(false)))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := runLocalSeeds(keep, in, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	hubs := func(g *layoutgraph.Graph) (widths []float64) {
		for _, n := range g.Nodes {
			if len(n.Edges) == 9 {
				widths = append(widths, n.Width)
			}
		}
		return widths
	}
	own := hubs(seed.graph)
	if len(own) != 2 {
		t.Fatalf("the drawing has %d hubs, not 2", len(own))
	}
	if g, err := engine.MatchedBranchesCandidate(t.Context(), seed.graph); err != nil || slices.Equal(hubs(g), own) {
		t.Fatalf("the placement leaves the hubs %v wide (%v), so the test checks nothing", hubs(g), err)
	}
	g, err := engine.MatchedBranchesCandidate(keep, seed.graph)
	if err != nil {
		t.Fatal(err)
	}
	if g == seed.graph {
		t.Fatal("the placement does not place the branches, so the test checks nothing")
	}
	if !slices.Equal(hubs(g), own) {
		t.Errorf("the placement makes the hubs %v wide in a layout that keeps the shapes' sizes, want %v", hubs(g), own)
	}
}

// grownPastOwnSize names a shape of the drawing d of src that holds no other
// and is wider or taller than its own size, the size d2 measures it at before
// layout, or returns "".
func grownPastOwnSize(t *testing.T, src string, d *d2target.Diagram) string {
	t.Helper()
	own := make(map[string]*d2graph.Object)
	for _, o := range compileAuditD2Graph(t, src).Objects {
		own[o.AbsID()] = o
	}
	for _, s := range d.Shapes {
		if o := own[s.ID]; o != nil && len(o.ChildrenArray) == 0 && (float64(s.Width) > math.Ceil(o.Width) || float64(s.Height) > math.Ceil(o.Height)) {
			return s.ID
		}
	}
	return ""
}

// grewShape notices a shape that holds no other drawn wider or taller in a
// copy of a drawing, and not a container that grew to hold what it holds.
func TestGrewShape(t *testing.T) {
	before := layoutgraph.NewGraph()
	group, shape := layoutgraph.NewNode(1, 200, 100), layoutgraph.NewNode(2, 60, 40)
	before.AddNewNodeToContainer(nil, group)
	before.AddNewNodeToContainer(group, shape)
	for _, tc := range []struct {
		name string
		grow func(group, shape *layoutgraph.Node)
		want bool
	}{
		{"same", func(_, _ *layoutgraph.Node) {}, false},
		{"wider", func(_, s *layoutgraph.Node) { s.Width++ }, true},
		{"taller", func(_, s *layoutgraph.Node) { s.Height++ }, true},
		{"smaller", func(_, s *layoutgraph.Node) { s.Width, s.Height = s.Width-1, s.Height-1 }, false},
		{"container", func(g, _ *layoutgraph.Node) { g.Width, g.Height = g.Width+1, g.Height+1 }, false},
	} {
		after, err := layoutgraph.Clone(t.Context(), before)
		if err != nil {
			t.Fatal(err)
		}
		tc.grow(after.Nodes[0], after.Nodes[1])
		if got := grewShape(before, after); got != tc.want {
			t.Errorf("%s: grewShape is %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The challenge measures a drawing as tall as d2 draws it, with the icon of a
// link or tooltip over the top right corner of a shape. Here the regular
// drawing would be the best but for the icon of n2 on its top row, which
// makes it taller than the dense drawing, so Layout keeps the ranked one. d2
// sizes the box of a tooltip pinned near a shape with the font it draws with,
// which TALA does not know, so the regular layout does not challenge a drawing
// with one. The diagram comes from a random generator.
func TestTheChallengeMeasuresTheHeightD2Draws(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  n0: {shape: hexagon; tooltip: hello there}
}
n1: {shape: person; link: https://example.com}
n2: {shape: oval; link: https://example.com}
n3: {shape: circle; link: https://example.com}
n4: {shape: circle; tooltip: hello there}
n5: {shape: hexagon}
n4 <- n5: read
n1 -- n3
n2 -> n1: notify
`
	height := func(d *d2target.Diagram) int {
		tl, br := d.BoundingBox()
		return br.Y - tl.Y
	}
	got, probe := probed(t, src, nil)
	dense := drawnWith(t, src, layoutDense)
	if probe.finished != 1 || len(probe.candidates) == 0 {
		t.Fatalf("the challenge finished %d regular drawings and measured %d, so the test checks nothing", probe.finished, len(probe.candidates))
	}
	regular := probe.candidates[0]
	lower := regular
	lower.height = probe.dense.height
	if regular.height <= probe.dense.height || !lower.improvesOn(probe.dense) || len(probe.candidates) > 1 && !lower.beats(probe.candidates[1]) {
		t.Fatalf("the regular drawing %+v would not be kept over the dense one %+v and the ranked one but for its height, so the test checks nothing", regular, probe.dense)
	}
	if h := float64(height(dense)); probe.dense.height != h {
		t.Errorf("the challenge measured the dense drawing %v tall, d2 draws it %v tall", probe.dense.height, h)
	}
	if probe.kept != 1 || height(got) > height(dense) {
		t.Fatalf("Layout kept drawing %d, %d tall, the dense one %d tall", probe.kept, height(got), height(dense))
	}
	if h := probe.candidates[1].height; h != float64(height(got)) {
		t.Errorf("the challenge measured the drawing it kept %v tall, d2 draws it %d tall", h, height(got))
	}
	pinned := strings.Replace(src, "n2: {shape: oval; link: https://example.com}", "n2: {shape: oval; tooltip: pinned note; tooltip.near: top-center}", 1)
	got, probe = probed(t, pinned, nil)
	if probe.challenges != 0 || !sameDrawing(got, drawnWith(t, pinned, layoutDense)) {
		t.Errorf("the regular layout challenged the dense drawing of a diagram with a pinned tooltip %d times", probe.challenges)
	}
}

// The challenge measures a connection's label where d2 draws it, set off from
// its route by the connection's own stroke. Here the ranked drawing would
// replace the dense one were it as tall, but d2 draws the labels beside its
// wide loops farther out than TALA's nominal stroke puts them, which makes it
// taller, so Layout keeps a drawing no taller than the dense one. The diagram
// comes from a random generator.
func TestTheChallengeMeasuresLabelsBesideWideConnections(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
direction: left
n0: {shape: rectangle}
n1: {shape: circle}
n2: {shape: stored_data}
n3: {shape: oval}
n3 <-> n2
n3 -> n0
n2 -> n0
n0 -> n1
n0 -> n0: {label: loop; style.stroke-width: 12; target-arrowhead.shape: none}
n3 -> n3: {label: loop; style.stroke-width: 12; target-arrowhead.shape: none}
n2 -> n2: {label: loop; style.stroke-width: 12; target-arrowhead.shape: none}
`
	height := func(d *d2target.Diagram) int {
		tl, br := d.BoundingBox()
		return br.Y - tl.Y
	}
	got, probe := probed(t, src, nil)
	if probe.finished != 1 || len(probe.candidates) != 2 {
		t.Fatalf("the challenge finished %d regular drawings and measured %d, so the test checks nothing", probe.finished, len(probe.candidates))
	}
	lower := probe.candidates[1]
	lower.height = probe.dense.height
	if !lower.improvesOn(probe.dense) {
		t.Fatalf("the ranked drawing %+v would not replace the dense one %+v were it as tall, so the test checks nothing", probe.candidates[1], probe.dense)
	}
	if dense := drawnWith(t, src, layoutDense); height(got) > height(dense) {
		t.Errorf("Layout kept drawing %d, %d tall as d2 draws it, the dense one %d", probe.kept, height(got), height(dense))
	}
}

// The dense layout crosses two of the four connections between n0 and n1 in
// this diagram, one of them invisible; the regular layout's drawing crosses
// none. The diagram comes from a random generator.
const parallels = `shape: hierarchy {orthogonal: false}
direction: left
n0: {shape: cylinder}
n1: {shape: person}
n2: {shape: circle}
n3: {shape: person}
n4: {shape: cylinder}
n0 -> n1
n1 -> n0: write {style.opacity: 0; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n1 -> n0
n0 -> n1
`

// When the dense drawing crosses connections or bends a route that the
// regular hierarchical layout does not, and that layout's drawing has no flaw
// of any kind more, Layout draws the diagram with the regular layout.
func TestTheRegularLayoutReplacesAFlawedDenseDrawing(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		flaws     func(*d2target.Diagram) int
	}{
		{"crossings", parallels, func(d *d2target.Diagram) int { return crossingsOf(d.Connections) }},
		// The diagram comes from a random generator.
		{"bends", `shape: hierarchy {orthogonal: false}
direction: left
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  direction: left
  n2: {shape: queue}
  n3: {shape: oval}
  n4
  n5: {shape: hexagon}
}
n0: {shape: oval}
n1: {shape: hexagon}
n6: {shape: circle}
g0.n5 <- n6
n0 -- g0.n2
n1 -> n6
g0.n5 -> n0
n1 -> n6
n0 -> n6
g0.n4 -> g0.n5: x {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
g0.n3 -> n0
`, func(d *d2target.Diagram) int { return bendsOf(d.Connections) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dense, got := drawnWith(t, tc.src, layoutDense), drawnWith(t, tc.src, layoutTALA)
			was := tc.flaws(dense)
			if was == 0 {
				t.Fatalf("the dense drawing has no %s, so the test checks nothing", tc.name)
			}
			if n := tc.flaws(got); n >= was {
				t.Errorf("Layout's drawing has %d %s, the dense drawing %d", n, tc.name, was)
			}
		})
	}
}

// The dense and regular drawings of this diagram each run an arrow against
// its flow, so the drawing Layout keeps is the regular one ranked down from
// where it puts the shapes: it has no arrow against the flow and fewer flaws
// than the dense drawing. The diagram comes from a random generator.
func TestTheRankedRegularDrawingReplacesAFlawedDenseOne(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
n0: {shape: hexagon}
n1: {shape: oval}
n2: {shape: queue}
n3: {shape: queue}
n4: {shape: hexagon}
n5: {shape: diamond}
n6: {shape: circle}
n3 -> n0
n3 -- n4: read
n6 -> n0: notify {style.opacity: 0; source-arrowhead: 1; target-arrowhead: "*"; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n1 -> n6
n3 -> n6: notify
n0 -> n3
n0 -> n3
n5 -> n4
n0 -> n4: sync
n4 -> n5
n5 -- n3:  {style.opacity: 0}
`
	got, probe := probed(t, src, nil)
	if len(probe.candidates) != 2 || probe.candidates[0].against == 0 {
		t.Fatalf("the regular drawing %+v runs no arrow against the flow, so the test checks nothing", probe.candidates)
	}
	if probe.kept != 1 || sameDrawing(got, drawnWith(t, src, layoutDense)) {
		t.Fatalf("Layout kept drawing %d of %+v, not the ranked one", probe.kept, probe.candidates)
	}
	if ranked := probe.candidates[1]; ranked.against != 0 || ranked.main() >= probe.dense.main() {
		t.Errorf("the ranked drawing %+v has an arrow against the flow, or no fewer main flaws than the dense drawing %+v", ranked, probe.dense)
	}
}

// The dense drawing stays unless another is better: here the regular layout
// crosses less but runs arrows up (replicas), crosses as often (pipeline),
// crosses less but bends routes (chat), or bends no route but makes the
// drawing taller (tables).
func TestTheDenseDrawingStaysUnlessBeaten(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		raceSecs  int
		// short tells how the regular drawing, with flaws regular, falls
		// short of the dense one, with flaws dense.
		short func(regular, dense drawnFlaws) bool
	}{
		{name: "replicas", raceSecs: 2, short: func(r, d drawnFlaws) bool {
			return r.crossings < d.crossings && r.against > d.against
		}, src: `layout: hierarchical {orthogonal: false}
primary: primary site {
  layout: hierarchical {orthogonal: false}
  api
  auth
  billing
  search
  api -> auth
  api -> billing
  api -> search
}
dr: DR site {
  layout: hierarchical {orthogonal: false}
  api
  auth
  billing
  search
}
reporting: reporting site {
  layout: hierarchical {orthogonal: false}
  auth
  billing
  search
}
primary.api -> dr.api: config
primary.auth -> dr.auth: replicate
primary.billing -> dr.billing: replicate
primary.search -> dr.search: replicate
primary.auth -> reporting.auth
primary.billing -> reporting.billing
primary.search -> reporting.search
`},
		{name: "pipeline", short: func(r, d drawnFlaws) bool { return r.crossings == d.crossings }, src: `shape: hierarchy {orthogonal: false}
ingest -> parse
ingest -> validate
parse -> score
validate -> score
parse -> route
validate -> route
score -> store
route -> store
score -> notify
route -> notify
store -> audit
notify -> audit
ingest -> audit
`},
		{name: "chat", short: func(r, d drawnFlaws) bool {
			return r.crossings < d.crossings && r.bends > d.bends
		}, src: `layout: hierarchical {orthogonal: false}
phone -> edge: connect
edge -> phone: hello
phone -> edge: send
edge -> chat: message
chat -> edge: ack
edge -> phone: delivered
chat -> store: save
store -> chat: id
chat -> push: notify
push -> phone: banner
chat -> search: index
search -> chat: indexed
`},
		// The dense layout routes a table column's connection again once the
		// shapes are placed, around them.
		{name: "tables", short: func(r, d drawnFlaws) bool {
			lower := r
			lower.height = d.height
			return r.height > d.height && lower.improvesOn(d)
		}, src: `shape: hierarchy {orthogonal: false}
direction: right
orders: {shape: sql_table; id: int; status: text; user_id: int}
users: {shape: sql_table; id: int; name: text; email: text}
orders.user_id -> users.id: FK
users -> client: read
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.raceSecs > 0 {
				skipSlowUnderRace(t, tc.raceSecs)
			}
			got, probe := probed(t, tc.src, nil)
			if probe.challenges != 1 || len(probe.candidates) == 0 || probe.dense.main() == 0 {
				t.Fatalf("the dense drawing has no main flaw, or the regular layout did not challenge it (%d times, %d candidates), so the test checks nothing", probe.challenges, len(probe.candidates))
			}
			if !tc.short(probe.candidates[0], probe.dense) {
				t.Errorf("the regular drawing %+v does not fall short of the dense one %+v as the test says", probe.candidates[0], probe.dense)
			}
			if probe.kept != -1 || !sameDrawing(got, drawnWith(t, tc.src, layoutDense)) {
				t.Error("Layout did not keep the dense drawing")
			}
		})
	}
}

// A dense drawing without a flaw is kept as it is, and the regular layout
// does not draw the diagram: no drawing could improve on it.
func TestACleanDenseDrawingIsKept(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
direction: right
users
east: {
  shape: hierarchy {orthogonal: false}
  direction: right
  gw -> svc -> db
}
west: {
  shape: hierarchy {orthogonal: false}
  direction: right
  gw -> svc -> db
}
users -> east.gw
users -> west.gw
east.db -> west.db: sync
west.svc -> east.svc: failover
`
	if f, err := measureDrawn(t.Context(), denseDrawn(t, src), geo.Right); err != nil || f.main()+f.minor() != 0 {
		t.Fatalf("the dense drawing has flaws %+v (%v), so the test checks nothing", f, err)
	}
	got, probe := probed(t, src, nil)
	if probe.challenges != 0 {
		t.Error("the regular layout drew a diagram whose dense drawing has no flaw")
	}
	if !sameDrawing(got, drawnWith(t, src, layoutDense)) {
		t.Error("Layout did not keep the dense drawing")
	}
	if _, probe := probed(t, parallels, nil); probe.challenges != 1 {
		t.Errorf("the regular layout drew a flawed diagram %d times, not once, so the test checks nothing", probe.challenges)
	}
}

// When the regular layout fails on a diagram whose dense drawing it
// challenges, Layout keeps the dense drawing, as it would without the
// challenge.
func TestTheDenseDrawingStaysWhenTheRegularLayoutFails(t *testing.T) {
	got, probe := probed(t, parallels, errors.New("the regular layout failed"))
	if probe.challenges != 1 {
		t.Fatalf("the regular layout drew the diagram %d times, not once, so the test checks nothing", probe.challenges)
	}
	if !sameDrawing(got, drawnWith(t, parallels, layoutDense)) {
		t.Error("Layout did not keep the dense drawing")
	}
}

// A challenge that its caller stops says so; it does not keep the dense
// drawing as if the regular layout had failed.
func TestAChallengeStopsWithItsCaller(t *testing.T) {
	g, input, ctx, dense := denseSeed(t, parallels)
	flaws, err := measureResult(ctx, g, dense, writtenFlow(input.graph))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := challengeOrKeep(ctx, g, input, dense, flaws, dense); !errors.Is(err, context.Canceled) {
		t.Errorf("the stopped challenge returned %v", err)
	}
}

// No preview of the regular layout's drawing of this diagram comes near the
// dense drawing. The diagram comes from a random generator.
const farFromDense = `shape: hierarchy {orthogonal: false}
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  n1: {shape: circle}
}
n0: {shape: diamond}
n2: {shape: oval}
n3: {shape: oval}
n4: {shape: diamond}
n2 -> n4
g0.n1 -> n0: read
n3 -> g0.n1: read {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n4 -> g0.n1
g0.n1 -> n2
n4 -> g0.n1
n2 <- n4
g0.n1 <- n0:  {source-arrowhead: 1; target-arrowhead: "*"}
n4 -> n3:  {source-arrowhead: 1; target-arrowhead: "*"}
`

// Before the passes that finish the regular drawing, the challenge previews
// it, curved and then ranked, and goes on only if a preview comes near the
// dense drawing: at most two more of each kind of flaw, and for the curved
// preview, of bends and arrows against the flow, two plus a quarter of the
// connections more, up to five. Here no preview comes near (far); the curved
// one does with more of a kind than the dense drawing (curved); only the
// ranked one does (ranked); the curved one has six more bends, no more than
// two plus a quarter of its 17 connections but over five (five), or the
// ranked one three more (two). Finished, a challenger replaces the dense
// drawing. All but the last diagram come from a random generator.
func TestOnlyANearRegularDrawingIsFinished(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		// near is the preview that comes near, or -1.
		near int
		// over tells how the previews that do not come near would with more
		// slack on bends and arrows against the flow: two plus a quarter of
		// the connections more.
		over func(previews []drawnFlaws, dense drawnFlaws, quarter int) bool
	}{
		{name: "far", near: -1, src: farFromDense},
		{name: "curved", near: 0, src: `shape: hierarchy {orthogonal: false}
direction: down
n0: {shape: diamond}
n1: {shape: circle}
n2: {shape: oval}
n3: {shape: hexagon}
n4: {shape: oval}
n5: {shape: circle}
n5 -> n0
n4 -- n3
n4 -> n2
n3 <- n4: sync
n2 <- n1
n5 <- n0:  {source-arrowhead: 1; target-arrowhead: "*"}
n0 -> n1: sync {style.opacity: 0}
n4 -- n3:  {style.opacity: 0}
n0 -> n3: read {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
`},
		{name: "ranked", near: 1, src: `shape: hierarchy {orthogonal: false}
direction: left
n0: {shape: cylinder}
n1: {shape: person}
n2: {shape: oval}
n3
n4
n5: {shape: queue}
n4 -> n3: x
n0 -> n1
n2 -> n3:  {style.opacity: 0}
n4 -> n3:  {source-arrowhead: 1; target-arrowhead: "*"}
n1 -> n4: write
n4 -> n3: notify {source-arrowhead: 1; target-arrowhead: "*"}
`},
		{name: "five", near: -1, over: func(p []drawnFlaws, d drawnFlaws, quarter int) bool {
			return !p[0].exceeds(d, 2, 2+quarter)
		}, src: `shape: hierarchy {orthogonal: false}
direction: up
n0: {shape: person}
n1: {shape: diamond}
n2
n3
n4
n5: {shape: cylinder}
n6: {shape: oval}
n7: {shape: cylinder}
n8: {shape: diamond}
n9: {shape: person}
n10: {shape: queue}
n10 -> n7
n5 <- n8: notify
n9 <- n7
n7 -> n3:  {source-arrowhead: 1; target-arrowhead: "*"}
n5 -> n9
n3 -> n1: read
n9 -> n5
n5 -> n9:  {style.opacity: 0}
n3 -> n1: a much longer label
n2 -> n8:  {style.opacity: 0; source-arrowhead: 1; target-arrowhead: "*"}
n9 -> n5: x {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n7 -> n3
n0 -> n10: x {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n1 -> n5
n4 -- n10
n6 <- n2: a much longer label
n5 -> n9: x
`},
		{name: "two", near: -1, over: func(p []drawnFlaws, d drawnFlaws, quarter int) bool {
			return p[0].exceeds(d, 2, 2+quarter) && !p[1].exceeds(d, 2, 2+quarter)
		}, src: `layout: hierarchical {orthogonal: false}
browser -> app: open page
app -> browser: redirect
browser -> idp: sign in
idp -> browser: code
browser -> app: code
app -> idp: exchange
idp -> app: tokens
app -> api: call
api -> idp: verify
idp -> api: keys
api -> app: data
app -> browser: render
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, probe := probed(t, tc.src, nil)
			if probe.challenges != 1 {
				t.Fatalf("the regular layout drew the diagram %d times, not once, so the test checks nothing", probe.challenges)
			}
			quarter := len(compileAuditGraph(t, tc.src).Edges) / 4
			loose := []int{2 + min(quarter, 3), 2}
			for i, f := range probe.previews {
				if near := !f.exceeds(probe.dense, 2, loose[i]); near != (i == tc.near) {
					t.Errorf("preview %d %+v is near the dense drawing %+v: %v", i, f, probe.dense, near)
				}
			}
			if tc.near == -1 {
				if len(probe.previews) != 2 || probe.finished != 0 || !sameDrawing(got, drawnWith(t, tc.src, layoutDense)) {
					t.Errorf("the challenge measured %d previews and finished %d regular drawings: Layout did not keep the dense drawing", len(probe.previews), probe.finished)
				}
				if tc.over != nil && (len(probe.previews) != 2 || !tc.over(probe.previews, probe.dense, quarter)) {
					t.Errorf("the previews %+v are not as the test says against the dense drawing %+v, so the test does not check the cap", probe.previews, probe.dense)
				}
				return
			}
			if len(probe.previews) != tc.near+1 || probe.finished != 1 || probe.kept == -1 {
				t.Fatalf("the challenge measured %d previews, finished %d regular drawings and kept drawing %d, want %d, 1 and a challenger", len(probe.previews), probe.finished, probe.kept, tc.near+1)
			}
			if f := probe.previews[0]; tc.near == 0 && !f.exceeds(probe.dense, 0, loose[0]) {
				t.Errorf("the curved preview %+v has no kind of flaw more often than the dense drawing %+v, so the test does not check the slack", f, probe.dense)
			}
		})
	}
}

// A probe shows the last challenge it saw: here Layout challenges the dense
// drawing of the diagram, which the regular layout's drawing replaces, and
// then of its layer, where no preview of that drawing comes near.
func TestTheProbeShowsTheLastChallenge(t *testing.T) {
	if _, probe := probed(t, parallels, nil); probe.kept < 0 {
		t.Fatal("the dense drawing of the diagram stays, so the test checks nothing")
	}
	_, probe := probed(t, parallels+"layers: {\n  far: {\n"+farFromDense+"  }\n}\n", nil)
	if probe.challenges != 2 || probe.finished != 1 || len(probe.previews) != 2 || len(probe.candidates) != 0 || probe.kept != -1 {
		t.Errorf("after %d challenges, %d finished, the probe shows %d previews, %d candidates and kept %d", probe.challenges, probe.finished, len(probe.previews), len(probe.candidates), probe.kept)
	}
}

// The slack of the previews reaches its limits: the challenge finishes the
// regular drawing of a diagram of 12 connections or more whose curved preview
// has five more bends than the dense drawing (five), and of one whose ranked
// preview has two more (two). Finished, neither drawing replaces the dense
// one. The diagrams come from a random generator.
func TestThePreviewSlackReachesItsLimits(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		// near is the preview that comes near.
		near int
	}{
		{"five", `shape: hierarchy {orthogonal: false}
direction: right
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  direction: right
  n0: {shape: diamond}
  n1: {shape: hexagon}
  n2: {shape: oval}
  n3: {shape: hexagon}
  n4
  n5: {shape: cylinder}
}
n6: {shape: hexagon}
n7: {shape: queue}
g0.n2 -> g0.n1
n7 <- g0.n4
g0.n2 -> g0.n0
g0.n3 -> n7:  {style.opacity: 0; source-arrowhead: 1; target-arrowhead: "*"}
g0.n2 -> g0.n5
g0.n5 -> n7: notify {style.opacity: 0}
g0.n2 <- n7: sync
g0.n2 -- g0.n4
g0.n1 <- n7
n6 -> g0.n4
g0.n0 -> g0.n5
g0.n5 -> g0.n2
g0.n5 -> n6:  {source-arrowhead: 1; target-arrowhead: "*"}
`, 0},
		{"two", `shape: hierarchy {orthogonal: false}
direction: right
n0
n1
n2: {shape: circle}
n3: {shape: hexagon}
n4: {shape: oval}
n3 -> n0
n2 -> n3: x
n3 -> n4: a much longer label {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n1 -> n3
n3 -> n0
n2 -> n4
n2 -> n1: x {style.opacity: 0; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n0 -> n4:  {source-arrowhead: 1; target-arrowhead: "*"}
n1 -> n0
n4 -> n2
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, probe := probed(t, tc.src, nil)
			if len(probe.previews) != tc.near+1 || probe.finished != 1 {
				t.Fatalf("the challenge measured %d previews and finished %d regular drawings, want %d and 1", len(probe.previews), probe.finished, tc.near+1)
			}
			quarter := len(compileAuditGraph(t, tc.src).Edges) / 4
			limit := []int{2 + min(quarter, 3), 2}[tc.near]
			if f := probe.previews[tc.near]; tc.near == 0 && quarter < 3 || !f.exceeds(probe.dense, 2, limit-1) {
				t.Errorf("preview %d %+v has fewer than %d more bends or arrows against the flow than the dense drawing %+v, so the test does not check the limit", tc.near, f, limit, probe.dense)
			}
		})
	}
}

// When the regular drawing and the ranked one both improve on the dense
// drawing, Layout keeps the better: here the regular one (regular), there
// the ranked one (ranked), each with no more flaws than the other and
// smaller. The diagrams come from a random generator.
func TestTheBetterChallengerWins(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		kept      int
	}{
		{"regular", `shape: hierarchy {orthogonal: false}
direction: down
n0: {shape: queue}
n1
n2: {shape: person}
n3: {shape: person}
n4
n5: {shape: queue}
n6
n1 -> n6
n0 -> n1
n4 -> n5:  {style.opacity: 0}
n4 -> n6
`, 0},
		{"ranked", `shape: hierarchy {orthogonal: false}
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  n0
  n2: {shape: cylinder}
  n3: {shape: cylinder}
}
g1: group 1 {
  shape: hierarchy {orthogonal: false}
  e1: {shape: queue}
}
n1: {shape: oval}
n4
n1 -> g1.e1
g0.n3 -> g1.e1:  {style.opacity: 0}
g0.n3 -> n4
`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, probe := probed(t, tc.src, nil)
			if len(probe.candidates) != 2 || !probe.candidates[0].improvesOn(probe.dense) || !probe.candidates[1].improvesOn(probe.dense) {
				t.Fatalf("the regular and ranked drawings %+v do not both improve on the dense one %+v, so the test checks nothing", probe.candidates, probe.dense)
			}
			if probe.kept != tc.kept {
				t.Errorf("Layout kept drawing %d of %+v, want %d", probe.kept, probe.candidates, tc.kept)
			}
		})
	}
}

// The regular layout challenges the dense drawing from its first seed only,
// so Layout draws these diagrams with every default seed as it does with the
// first alone. With all three, the regular layout draws them differently.
func TestTheChallengeStartsFromTheFirstSeed(t *testing.T) {
	skipSlowUnderRace(t, 3)
	for _, tc := range []struct{ name, src string }{
		{"jobs", `layout: hierarchical {orthogonal: false}
cron: Cron Trigger {shape: oval}
api: Jobs API
scheduler: Scheduler
queue: Work Queue {shape: queue}
worker: Worker Pool {shape: package}
lock: Distributed Lock {shape: cylinder}
results: Results Store {shape: cylinder}
check: Succeeded? {shape: diamond}
backoff: Backoff Timer
dlq: Dead Letter Queue {shape: queue}
alerts: Alert Manager
ops: Operator {shape: person}
runbook: Runbook {shape: callout}
cron -> scheduler
api -> scheduler: enqueue
scheduler -> queue
queue -> worker
worker <-> lock
worker -> check
check -> results: yes
check -> backoff: no
backoff -> queue: retry
backoff -> dlq: max attempts
dlq -> alerts
alerts -> ops
ops -> api: replay
ops -- runbook
`},
		{"release", releases},
		{"pipeline", `layout: hierarchical {orthogonal: false}
direction: right

dev: {
  layout: hierarchical {orthogonal: false}
  direction: right
  push: git push
  pr: pull request
  push -> pr
}

build: {
  layout: hierarchical {orthogonal: false}
  direction: right
  lint
  compile
  unit: unit tests
  image: container image
  compile -> unit
  compile -> image
}

verify: {
  layout: hierarchical {orthogonal: false}
  direction: right
  integ: integration tests
  e2e: e2e tests
  scan: security scan
}

release: {
  layout: hierarchical {orthogonal: false}
  direction: right
  staging
  approve: manual approval
  prod: production
  staging -> approve -> prod
}

dev.pr -> build.lint
dev.pr -> build.compile
build.unit -> verify.integ
build.image -> verify.integ
build.image -> verify.e2e
build.image -> verify.scan
build.lint -> release.staging: gate
verify.integ -> release.staging
verify.e2e -> release.staging
verify.scan -> release.staging: report
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := strings.ReplaceAll(tc.src, "layout: hierarchical {orthogonal: false}", "layout: hierarchical")
			if sameDrawing(drawnWith(t, plain, layoutTALA), drawnWith(t, plain, layoutFirstSeed)) {
				t.Fatal("the regular layout draws the diagram alike from every seed and from the first, so the test checks nothing")
			}
			got := drawnWith(t, tc.src, layoutTALA)
			if sameDrawing(got, drawnWith(t, tc.src, layoutDense)) {
				t.Fatal("Layout kept the dense drawing, so the test checks nothing")
			}
			if !sameDrawing(got, drawnWith(t, tc.src, layoutFirstSeed)) {
				t.Error("Layout drew the diagram differently with every default seed than with the first")
			}
		})
	}
}

// The regular layout challenges a dense drawing only under 40 connections and
// 100 shapes, and not on a mesh with two connections per shape.
func TestRegularMayChallenge(t *testing.T) {
	chain := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "n%d -> n%d\n", i, i+1)
		}
		return b.String()
	}
	shapes := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "s%d\n", i)
		}
		return b.String()
	}
	// ring links each of n shapes to the next steps shapes around a ring,
	// leaving out the last skip connections.
	ring := func(n, steps, skip int) string {
		var b strings.Builder
		for i := range n {
			for step := 1; step <= steps; step++ {
				if i*steps+step > n*steps-skip {
					return b.String()
				}
				fmt.Fprintf(&b, "m%d -> m%d\n", i, (i+step)%n)
			}
		}
		return b.String()
	}
	for _, tc := range []struct {
		name, src string
		want      bool
	}{
		{"39 connections", chain(39), true},
		{"40 connections", chain(40), false},
		{"39 connections and a loop", chain(39) + "n0 -> n0\n", true},
		{"99 shapes", chain(1) + shapes(97), true},
		{"100 shapes", chain(1) + shapes(98), false},
		// A mesh, two connections per shape.
		{"a mesh of 15 shapes and 30 connections", ring(15, 2, 0), false},
		{"15 shapes and 29 connections", ring(15, 2, 1), true},
		{"16 shapes and 30 connections", ring(16, 2, 2), true},
	} {
		if got := regularMayChallenge(compileAuditGraph(t, tc.src)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDrawnFlawsImprovesOn(t *testing.T) {
	dense := drawnFlaws{crossings: 3, labels: 1, titles: 1, area: 100, height: 10, wire: 100}
	for _, tc := range []struct {
		name string
		f    drawnFlaws
		want bool
	}{
		{"no flaw", drawnFlaws{area: 100, wire: 100}, true},
		{"fewer crossings, larger", drawnFlaws{crossings: 1, labels: 1, titles: 1, area: 400, height: 10, wire: 300}, true},
		{"fewer crossings, over four times the area", drawnFlaws{crossings: 1, labels: 1, titles: 1, area: 401, wire: 100}, false},
		{"fewer crossings, taller", drawnFlaws{crossings: 1, labels: 1, titles: 1, area: 100, height: 10.5, wire: 100}, false},
		{"fewer crossings, a label more", drawnFlaws{crossings: 1, labels: 2, titles: 1, area: 100, wire: 100}, false},
		{"fewer crossings, an arrow against the flow", drawnFlaws{crossings: 1, labels: 1, titles: 1, against: 1, area: 100, wire: 100}, false},
		{"fewer crossings, a bend", drawnFlaws{crossings: 1, labels: 1, titles: 1, bends: 1, area: 100, wire: 100}, false},
		{"fewer crossings, an overlap", drawnFlaws{crossings: 1, labels: 1, titles: 1, overlaps: 1, area: 100, wire: 100}, false},
		{"fewer crossings, through a shape", drawnFlaws{crossings: 1, labels: 1, titles: 1, through: 1, area: 100, wire: 100}, false},
		{"fewer crossings, through a title more", drawnFlaws{crossings: 1, labels: 1, titles: 2, area: 100, wire: 100}, false},
		{"fewer crossings, text over text", drawnFlaws{crossings: 1, labels: 1, titles: 1, text: 1, area: 100, wire: 100}, false},
		{"fewer crossings, a shape on an icon", drawnFlaws{crossings: 1, labels: 1, titles: 1, icons: 1, area: 100, wire: 100}, false},
		{"fewer crossings, through an icon", drawnFlaws{crossings: 1, labels: 1, titles: 1, struckIcons: 1, area: 100, wire: 100}, false},
		{"fewer crossings, through an arrowhead label", drawnFlaws{crossings: 1, labels: 1, titles: 1, ends: 1, area: 100, wire: 100}, false},
		{"fewer crossings, through another shape's name", drawnFlaws{crossings: 1, labels: 1, titles: 1, outside: 1, area: 100, wire: 100}, false},
		{"fewer crossings, through an end's own name", drawnFlaws{crossings: 1, labels: 1, titles: 1, ownOutside: 1, area: 100, wire: 100}, false},
		{"a crossing more, no label or title", drawnFlaws{crossings: 4, area: 100, wire: 100}, false},
		{"the same", dense, false},
		{"fewer minor flaws, about the same size", drawnFlaws{crossings: 3, labels: 1, area: 110, wire: 114}, true},
		{"fewer minor flaws, larger", drawnFlaws{crossings: 3, labels: 1, area: 111, wire: 100}, false},
		{"fewer minor flaws, longer", drawnFlaws{crossings: 3, labels: 1, area: 100, wire: 116}, false},
		{"fewer minor flaws, taller", drawnFlaws{crossings: 3, labels: 1, area: 100, height: 10.5, wire: 100}, false},
	} {
		if got := tc.f.improvesOn(dense); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// beats puts fewer main flaws first, then fewer minor ones, then the
// smaller drawing.
func TestDrawnFlawsBeats(t *testing.T) {
	for _, tc := range []struct {
		name string
		f, b drawnFlaws
		want bool
	}{
		{"fewer main flaws, more minor ones, larger", drawnFlaws{crossings: 1, titles: 3, area: 200}, drawnFlaws{crossings: 2, area: 100}, true},
		{"more main flaws, fewer minor ones, smaller", drawnFlaws{crossings: 2, area: 100}, drawnFlaws{crossings: 1, titles: 3, area: 200}, false},
		{"as many main flaws, fewer minor ones, larger", drawnFlaws{bends: 1, area: 200}, drawnFlaws{crossings: 1, ends: 1, area: 100}, true},
		{"as many main flaws, more minor ones, smaller", drawnFlaws{crossings: 1, ends: 1, area: 100}, drawnFlaws{bends: 1, area: 200}, false},
		{"as many flaws, smaller", drawnFlaws{crossings: 1, area: 100}, drawnFlaws{bends: 1, area: 101}, true},
		{"the same", drawnFlaws{crossings: 1, area: 100}, drawnFlaws{crossings: 1, area: 100}, false},
	} {
		if got := tc.f.beats(tc.b); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// writtenFlow is the direction the diagram writes, or down.
func TestWrittenFlow(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want geo.Orientation
	}{
		{"a -> b", geo.Bottom},
		{"direction: up\na -> b", geo.Top},
		{"direction: right\na -> b", geo.Right},
		{"direction: left\na -> b", geo.Left},
	} {
		if got := writtenFlow(compileAuditGraph(t, tc.src)); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestArrowsAgainstFlow(t *testing.T) {
	g := compileAuditGraph(t, `a -> b
b -> c
c -> b
c -- a
a -> box.x
box.x -> box.y
`)
	put := func(id string, x, y float64) {
		t.Helper()
		for _, n := range g.Nodes {
			if n.D2ID != nil && *n.D2ID == id {
				n.TopLeft = geo.NewPoint(x, y)
				n.Width, n.Height = 50, 50
				if n.IsContainer() {
					n.Width, n.Height = 100, 300
				}
				return
			}
		}
		t.Fatalf("no shape %s", id)
	}
	// a over b over c; box under a's bottom, its y over its x.
	put("a", 0, 0)
	put("b", 0, 100)
	put("c", 0, 200)
	put("box", 100, 100)
	put("box.x", 120, 300)
	put("box.y", 120, 150)
	// b and c are in a cycle; c -- a has no direction.
	for _, tc := range []struct {
		way  geo.Orientation
		want int
	}{
		{geo.Bottom, 1}, // box.x -> box.y
		{geo.Top, 2},    // a -> b, a -> box.x
	} {
		if got := arrowsAgainstFlow(g, tc.way); got != tc.want {
			t.Errorf("%v: %d arrows against the flow, want %d", tc.way, got, tc.want)
		}
	}
	// The same drawing on its side: a left of b left of c, box right of
	// a's right side, its y left of its x.
	for _, n := range g.Nodes {
		n.TopLeft = geo.NewPoint(n.TopLeft.Y, n.TopLeft.X)
		n.Width, n.Height = n.Height, n.Width
	}
	for _, tc := range []struct {
		way  geo.Orientation
		want int
	}{
		{geo.Right, 1},  // box.x -> box.y
		{geo.Left, 2},   // a -> b, a -> box.x
		{geo.Bottom, 2}, // a -> b, box.x -> box.y: nothing is under anything
	} {
		if got := arrowsAgainstFlow(g, tc.way); got != tc.want {
			t.Errorf("on its side, %v: %d arrows against the flow, want %d", tc.way, got, tc.want)
		}
	}
}

func TestRouteBends(t *testing.T) {
	a, b := &layoutgraph.Node{}, &layoutgraph.Node{}
	g := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{
		{From: a, To: b, Points: []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 50}, {X: 100, Y: 50}, {X: 100, Y: 100}}},
		// Points along a line, one of them twice, turn nowhere.
		{From: a, To: b, Points: []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 50}, {X: 0, Y: 50}, {X: 0, Y: 100}}},
		{From: a, To: b, IsCurve: true, Points: []*geo.Point{{X: 0, Y: 0}, {X: 50, Y: 0}, {X: 50, Y: 100}, {X: 100, Y: 100}}},
		// A loop turns in every drawing.
		{From: a, To: a, Points: []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: -20}, {X: -20, Y: -20}, {X: -20, Y: 10}, {X: 0, Y: 10}}},
	}}
	if n := routeBends(g); n != 2 {
		t.Errorf("got %d bends, want 2", n)
	}
	for _, tc := range []struct {
		name string
		pts  []*geo.Point
		want int
	}{
		// Two straight cubics that meet square, at 45 degrees, at 20.
		{"kink", []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 10}, {X: 0, Y: 20}, {X: 0, Y: 30}, {X: 10, Y: 30}, {X: 20, Y: 30}, {X: 30, Y: 30}}, 1},
		{"45-degree kink", []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 10}, {X: 0, Y: 20}, {X: 0, Y: 30}, {X: 10.6, Y: 40.6}, {X: 21.2, Y: 51.2}, {X: 31.8, Y: 61.8}}, 1},
		{"20-degree kink", []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 10}, {X: 0, Y: 20}, {X: 0, Y: 30}, {X: 5.13, Y: 44.1}, {X: 10.26, Y: 58.2}, {X: 15.39, Y: 72.3}}, 0},
		// A straight run, then a corner rounded as roundedRoute rounds one:
		// 48 px of each leg, the control points 95% of the way to the corner.
		{"rounded", []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 17}, {X: 0, Y: 35}, {X: 0, Y: 52}, {X: 0, Y: 97.6}, {X: 2.4, Y: 100}, {X: 48, Y: 100}}, 1},
		// A quarter circle turns as far, smoothly.
		{"arc", []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 27.6}, {X: 22.4, Y: 50}, {X: 50, Y: 50}}, 0},
	} {
		g := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{{From: a, To: b, IsCurve: true, Points: tc.pts}}}
		if n := routeBends(g); n != tc.want {
			t.Errorf("%s: got %d bends, want %d", tc.name, n, tc.want)
		}
	}
}

// denseSeed lays src out as layoutDense does and returns the diagram, its
// layout input, the context Layout would use, and the dense drawing before
// it is applied.
func denseSeed(t *testing.T, src string) (*d2graph.Graph, seedInput, context.Context, seedResult) {
	t.Helper()
	g := compileAuditD2Graph(t, src)
	ctx := t.Context()
	input, err := newSeedInput(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	ctx = hierarchy.WithWrittenOrder(ctx, input.graph)
	res, ok, err := tryDenseDirectedLayout(ctx, g, input, false)
	if err != nil || !ok {
		t.Fatalf("the dense layout does not take this diagram: %v", err)
	}
	if res, err = considerCurvePlacement(ctx, g, input, res); err != nil {
		t.Fatal(err)
	}
	return g, input, ctx, res
}

// denseDrawn lays src out as layoutDense does and returns the drawing before
// it is applied.
func denseDrawn(t *testing.T, src string) *layoutgraph.Graph {
	t.Helper()
	_, _, _, res := denseSeed(t, src)
	return res.graph
}

// The regular layout draws the connection between these two shapes, which
// it puts side by side, as a route of one repeated point. That drawing has
// no size and cannot be applied, so Layout does not take it. A drawing of
// the shapes alone crosses no connection, but cannot be applied either, nor
// can one without its bindings to the diagram.
func TestTheChallengeTakesOnlyADrawingThatApplies(t *testing.T) {
	const touching = `shape: hierarchy {orthogonal: false}
direction: right
n7: {shape: oval}
n7 -> n7: {label: a much longer connection label here}
n11 -> n7: {source-arrowhead.label: 1; target-arrowhead.label: N}
`
	if f, err := measureDrawn(t.Context(), denseDrawn(t, touching), geo.Right); err != nil || f.main()+f.minor() == 0 {
		t.Fatalf("the dense drawing has no flaw (%v), so the regular layout does not run", err)
	}
	drawnWith(t, touching, layoutTALA)

	g, input, ctx, dense := denseSeed(t, parallels)
	flaws, err := measureResult(ctx, g, dense, writtenFlow(input.graph))
	if err != nil || flaws.crossings == 0 {
		t.Fatalf("the dense drawing does not cross (%v), so the test checks nothing", err)
	}
	shapes := dense
	shapes.graph = &layoutgraph.Graph{Nodes: dense.graph.Nodes, Directions: dense.graph.Directions}
	if _, ok := drawnHeight(ctx, g, shapes); ok {
		t.Fatal("a drawing without connections applies, so the test checks nothing")
	}
	unbound := dense
	unbound.bindings.edgeDestinations = nil
	if _, ok := drawnHeight(ctx, g, unbound); ok {
		t.Error("measured a drawing that applySeedResult refuses for want of its bindings")
	}
	got, err := challengeDense(ctx, g, input, dense, flaws, shapes)
	if err != nil {
		t.Fatal(err)
	}
	if got.graph == shapes.graph {
		t.Error("the challenge took a drawing that cannot be applied")
	}
}

// A challenge that panics leaves the dense drawing, as does a preview of the
// regular drawing that panics, and a drawing that cannot be measured is no
// challenger: one with a missing shape, a shape without a size, a label
// without a place or a labelled connection without a route.
func TestAChallengeThatPanicsKeepsTheDenseDrawing(t *testing.T) {
	g, input, ctx, dense := denseSeed(t, parallels)
	flaws, err := measureResult(ctx, g, dense, writtenFlow(input.graph))
	if err != nil {
		t.Fatal(err)
	}
	broken := dense
	broken.graph = &layoutgraph.Graph{Nodes: []*layoutgraph.Node{nil}}
	got, err := challengeOrKeep(ctx, g, input, dense, flaws, broken)
	if err != nil || got.graph != dense.graph {
		t.Errorf("the challenge returned %v and not the dense drawing", err)
	}
	if worthFinishing(ctx, g, input, broken, flaws) {
		t.Error("a drawing with a missing shape is worth finishing")
	}
	if _, err := measureDrawn(ctx, broken.graph, geo.Bottom); err == nil {
		t.Error("measured a drawing with a missing shape")
	}
	if _, err := measureDrawn(ctx, &layoutgraph.Graph{}, geo.Bottom); err == nil {
		t.Error("measured a drawing without a size")
	}
	shape := func(id layoutgraph.EntityID, x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	dot := &layoutgraph.Graph{Nodes: []*layoutgraph.Node{shape(1, 0, 0, 0, 0)}}
	if _, err := measureDrawn(ctx, dot, geo.Bottom); err == nil {
		t.Error("measured a drawing whose shapes have no size")
	}
	a, b := shape(1, 0, 0, 10, 10), shape(2, 0, 50, 10, 10)
	e := layoutgraph.NewEdge(a, b)
	e.Label = &layoutgraph.Label{Text: "x", Width: 10, Height: 10}
	e.Points = []*geo.Point{{X: 5, Y: 10}, {X: 5, Y: 50}}
	unplaced := &layoutgraph.Graph{Nodes: []*layoutgraph.Node{a, b}, Edges: []*layoutgraph.Edge{e}}
	if _, err := measureDrawn(ctx, unplaced, geo.Bottom); err == nil {
		t.Error("measured a drawing whose label has no place")
	}
	e.Label.Position = label.InsideMiddleCenter
	if _, err := measureDrawn(ctx, unplaced, geo.Bottom); err != nil {
		t.Errorf("could not measure the drawing with its label placed: %v", err)
	}
	e.Points = nil
	if _, err := measureDrawn(ctx, unplaced, geo.Bottom); err == nil {
		t.Error("measured a drawing whose labelled connection has no route")
	}
	// A measure that panics fails, here on a connection or a shape that is
	// not there.
	if _, err := measureDrawn(ctx, &layoutgraph.Graph{Nodes: []*layoutgraph.Node{a, b}, Edges: []*layoutgraph.Edge{nil}}, geo.Bottom); err == nil {
		t.Error("measured a drawing with a missing connection")
	}
	objects := g.Objects
	g.Objects = append(slices.Clip(objects), nil)
	_, err = measureResult(ctx, g, dense, writtenFlow(input.graph))
	g.Objects = objects
	if err == nil {
		t.Error("measured the height of a diagram with a missing shape")
	}
}

// Invisible connections and the bends of loops are no flaw, so they do not
// start the regular layout: here the dense drawing crosses only invisible
// connections, or bends only a loop.
func TestMeasureDrawnLeavesOutInvisibleConnectionsAndLoops(t *testing.T) {
	const crossing = `shape: hierarchy {orthogonal: false}
a -> c
b -> d
a -> d
b -> c
`
	for _, tc := range []struct{ name, src, flawed string }{
		{"invisible", strings.ReplaceAll(crossing, "a -> d\nb -> c\n", "a -> d: {style.opacity: 0}\nb -> c: {style.opacity: 0}\n"), crossing},
		{"loop", `shape: hierarchy {orthogonal: false}
a -> b -> c
a -> d
b -> b: retry
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := denseDrawn(t, tc.src)
			f, err := measureDrawn(t.Context(), g, geo.Bottom)
			if err != nil {
				t.Fatal(err)
			}
			if f.main()+f.minor() != 0 {
				t.Errorf("flaws %+v in the dense drawing", f)
			}
			if tc.flawed != "" {
				if f, err := measureDrawn(t.Context(), denseDrawn(t, tc.flawed), geo.Bottom); err != nil || f.crossings == 0 {
					t.Errorf("the visible connections do not cross (%v), so the test checks nothing", err)
				}
			}
			for _, e := range g.Edges {
				if e.IsLoop() && len(e.Points) < 4 {
					t.Error("the loop does not turn, so the test checks nothing")
				}
			}
		})
	}
}

func TestCurveLabelCollisions(t *testing.T) {
	g := compileAuditGraph(t, "a -> b: hello\nc -> d: world\nbox: {e}\nf -> g\nh -> i\n")
	nodes := map[string]*layoutgraph.Node{}
	for _, n := range g.Nodes {
		if n.D2ID != nil {
			nodes[*n.D2ID] = n
		}
	}
	put := func(id string, x, y, w, h float64) {
		nodes[id].TopLeft = geo.NewPoint(x, y)
		nodes[id].Width, nodes[id].Height = w, h
	}
	put("a", 0, 0, 60, 40)
	put("b", 0, 400, 60, 40)
	put("c", 300, 0, 60, 40)
	put("d", 300, 400, 60, 40)
	put("box", 600, 0, 200, 200)
	put("box.e", 650, 80, 60, 40)
	put("f", 1000, 0, 60, 40)
	put("g", 1000, 400, 60, 40)
	put("h", 1100, 0, 60, 40)
	put("i", 1100, 400, 60, 40)
	g.Edges[3].Points = []*geo.Point{geo.NewPoint(1130, 40), geo.NewPoint(1130, 400)}
	hello, world, stroke := g.Edges[0], g.Edges[1], g.Edges[2]
	for _, e := range []*layoutgraph.Edge{hello, world} {
		e.Label.Position = label.InsideMiddleCenter
		e.LabelPercentage = 0.5
	}
	hello.Points = []*geo.Point{geo.NewPoint(30, 40), geo.NewPoint(30, 400)}
	world.Points = []*geo.Point{geo.NewPoint(330, 40), geo.NewPoint(330, 400)}
	stroke.Points = []*geo.Point{geo.NewPoint(1030, 40), geo.NewPoint(1030, 400)}
	// strike runs f -> g down through the middle of the box at (x, y) of
	// size w by h, as a curve or not.
	strike := func(x, y, w, h float64, curve bool) {
		a, b := geo.NewPoint(x+w/2, y-30), geo.NewPoint(x+w/2, y+h+30)
		stroke.IsCurve = curve
		stroke.Points = []*geo.Point{a, b}
		if curve {
			stroke.Points = []*geo.Point{a, geo.NewPoint((2*a.X+b.X)/3, (2*a.Y+b.Y)/3), geo.NewPoint((a.X+2*b.X)/3, (a.Y+2*b.Y)/3), b}
		}
	}
	tl := hello.RenderedLabelTopLeft()
	w, h := hello.Label.Width, hello.Label.Height
	check := func(name string, want hierarchy.LabelHits) {
		t.Helper()
		if got := hierarchy.CurveLabelCollisions(g); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	check("apart", hierarchy.LabelHits{})
	// A curve whose highest point is 3.7 pixels into the label, between
	// the points that eight samples of it would take.
	cx, cy := tl.X+w/2, tl.Y+h
	stroke.IsCurve = true
	stroke.Points = []*geo.Point{geo.NewPoint(cx-40, cy+100), geo.NewPoint(cx-40+80.0/3, cy), geo.NewPoint(cx-40+160.0/3, cy-72), geo.NewPoint(cx+40, cy+100)}
	check("a curve 3.7 pixels into it", hierarchy.LabelHits{Text: 1})
	stroke.IsCurve = false
	stroke.Points = []*geo.Point{geo.NewPoint(1030, 40), geo.NewPoint(1030, 400)}
	put("c", tl.X+w/2, tl.Y, 60, 40)
	check("on a shape", hierarchy.LabelHits{Text: 1})
	put("c", tl.X+w-1, tl.Y, 60, 40)
	check("touching a shape", hierarchy.LabelHits{})
	put("c", 300, 0, 60, 40)
	world.Points = []*geo.Point{geo.NewPoint(tl.X-20, tl.Y+h/2), geo.NewPoint(tl.X+w+20, tl.Y+h/2)}
	check("on a connection, the labels on each other", hierarchy.LabelHits{Text: 2})
	hello.Label.PadX = 4
	check("drawn with padding", hierarchy.LabelHits{Text: 2})
	hello.Label.PadX = 0
	world.Points = []*geo.Point{geo.NewPoint(330, 40), geo.NewPoint(330, 400)}
	put("box", tl.X-80, tl.Y-10, w+160, h+20)
	nodes["box"].Label.Position = label.InsideTopLeft
	check("inside a container", hierarchy.LabelHits{})
	nodes["box"].Label.Position = label.InsideTopCenter
	check("through a container's label", hierarchy.LabelHits{Titles: 1})
	put("box", 600, 0, 200, 200)

	// A label drawn with an icon 10 pixels taller than its text, at the
	// text's left and 8 pixels from it: what covers the text counts apart
	// from what covers the icon, and the gap between them is neither.
	size := h + 10
	left := size + d2target.CONNECTION_ICON_LABEL_GAP
	hello.Label.StaticIcon = layoutgraph.StaticIcon{Left: int(left), ExtraHeight: 10}
	hello.Label.Width, hello.Label.Height = w+left, h+10
	if p := hello.RenderedLabelTopLeft(); p.X != tl.X-left || p.Y != tl.Y-5 {
		t.Fatalf("the label with an icon is at %v, its text at %v, so the test checks nothing", p, tl)
	}
	strike(tl.X, tl.Y, w, h, false)
	check("a connection through the text of a label with an icon", hierarchy.LabelHits{Text: 1})
	strike(tl.X-left, tl.Y-5, size, size, false)
	check("a connection through its icon", hierarchy.LabelHits{StruckIcons: 1})
	other := g.Edges[3]
	other.Points = []*geo.Point{geo.NewPoint(stroke.Points[0].X+2, stroke.Points[0].Y), geo.NewPoint(stroke.Points[1].X+2, stroke.Points[1].Y)}
	check("two connections through its icon", hierarchy.LabelHits{StruckIcons: 2})
	other.Points = []*geo.Point{geo.NewPoint(1130, 40), geo.NewPoint(1130, 400)}
	stroke.Points = []*geo.Point{geo.NewPoint(tl.X-left-30, tl.Y-1), geo.NewPoint(tl.X+w+30, tl.Y-1)}
	check("a connection through the icon above the text", hierarchy.LabelHits{StruckIcons: 1})
	strike(tl.X-d2target.CONNECTION_ICON_LABEL_GAP, tl.Y-5, d2target.CONNECTION_ICON_LABEL_GAP, size, false)
	check("a connection between the icon and the text", hierarchy.LabelHits{})
	stroke.Points = []*geo.Point{geo.NewPoint(1030, 40), geo.NewPoint(1030, 400)}
	title := nodes["box"].Label
	nodes["box"].Label = nil
	put("box", tl.X-d2target.CONNECTION_ICON_LABEL_GAP/2, tl.Y-40, w+80, h+80)
	check("the text inside a container, the icon outside it", hierarchy.LabelHits{})
	put("box", tl.X-left/2, tl.Y-40, w+80, h+80)
	check("the text inside a container, the icon across its side", hierarchy.LabelHits{Icons: 1})
	put("box", 600, 0, 200, 200)
	nodes["box"].Label = title
	hello.Label.Text, hello.Label.Width, hello.Label.Height = "", 24, 24
	hello.Label.StaticIcon = layoutgraph.StaticIcon{Position: label.InsideMiddleCenter}
	p := hello.RenderedLabelTopLeft()
	strike(p.X, p.Y, 24, 24, false)
	check("a connection through an icon without text", hierarchy.LabelHits{StruckIcons: 1})
	hello.Label = nil
	stroke.Points = []*geo.Point{geo.NewPoint(1030, 40), geo.NewPoint(1030, 400)}

	// quality.Inspect counts the straight connections through arrowhead
	// labels and through labels outside shapes; here the curves count.
	world.TargetArrowheadLabel = &layoutgraph.Label{Text: "N", Width: 12, Height: 21}
	p = world.ArrowheadLabelTopLeft(world.Points, true)
	strike(p.X, p.Y, 12, 21, true)
	check("a curve through an arrowhead label", hierarchy.LabelHits{Ends: 1})
	strike(p.X, p.Y, 12, 21, false)
	check("a straight connection through an arrowhead label", hierarchy.LabelHits{})
	world.TargetArrowheadLabel = nil
	world.SourceArrowheadLabel = &layoutgraph.Label{Text: "1", Width: 12, Height: 21}
	p = world.ArrowheadLabelTopLeft(world.Points, false)
	strike(p.X, p.Y, 12, 21, true)
	check("a curve through a source arrowhead label", hierarchy.LabelHits{Ends: 1})
	world.SourceArrowheadLabel = nil
	l := nodes["d"].Label
	for _, pos := range []label.Position{label.OutsideBottomCenter, label.BorderBottomCenter} {
		l.Position = pos
		p = nodes["d"].LabelTopLeft(pos, l.Width, l.Height)
		strike(p.X, p.Y, l.Width, l.Height, true)
		check(fmt.Sprintf("a curve through a label at %v", pos), hierarchy.LabelHits{Outside: 1})
		strike(p.X, p.Y, l.Width, l.Height, false)
		check(fmt.Sprintf("a straight connection through a label at %v", pos), hierarchy.LabelHits{})
	}
	l.Position = label.InsideMiddleCenter
	p = nodes["d"].LabelTopLeft(l.Position, l.Width, l.Height)
	strike(p.X, p.Y, l.Width, l.Height, true)
	check("a curve through a label inside its shape", hierarchy.LabelHits{})
	nodes["d"].Icon = &layoutgraph.Icon{Position: label.OutsideTopLeft}
	size = nodes["d"].IconSize(label.OutsideTopLeft)
	p = nodes["d"].IconTopLeft(label.OutsideTopLeft, size, size)
	strike(p.X, p.Y, size, size, true)
	check("a curve through an icon outside its shape", hierarchy.LabelHits{Outside: 1})
	nodes["d"].Icon = nil
	l = nodes["f"].Label
	l.Position = label.OutsideBottomCenter
	p = nodes["f"].LabelTopLeft(l.Position, l.Width, l.Height)
	strike(p.X, p.Y, l.Width, l.Height, true)
	check("a curve through the label outside its own end", hierarchy.LabelHits{OwnOutside: 1})
}

// drawnHeight measures a drawing as tall as d2 draws it, on the diagram that
// d2 lays out: the dense drawings of shapes with what stands out of them on
// their top or bottom row, and of a loop above them with what it draws, in
// a theme with square corners too, with its notes, marks and caption. It does
// not measure a drawing with a tooltip or link pinned near a shape, nor one
// that d2 changes after the layout (nestedhints.WithChangedDrawing).
func TestDrawnHeight(t *testing.T) {
	const icon = "https://icons.terrastruct.com/essentials/004-picture.svg"
	for _, tc := range []struct{ name, a, b, more string }{
		{name: "plain"},
		{name: "link", a: "link: https://example.com"},
		{name: "tooltip", a: "tooltip: hello"},
		{name: "shadow", b: "style.shadow: true"},
		{name: "3d", a: "style.3d: true"},
		{name: "3d hexagon", a: "shape: hexagon; style.3d: true"},
		{name: "multiple", a: "style.multiple: true"},
		{name: "c4 person", a: "shape: c4-person; width: 240; height: 80"},
		{name: "outside label", a: "label.near: outside-top-center", b: "label.near: outside-bottom-center"},
		{name: "border label", a: "label.near: border-top-center"},
		{name: "outside icon", a: "icon: " + icon + "; icon.near: outside-top-center"},
		{name: "border icon", a: "icon: " + icon + "; icon.near: border-top-center"},
		{name: "cloud border icon", b: "label: internet; shape: cloud; icon: " + icon + "; icon.near: border-bottom-center"},
		{name: "label past a short shape", b: "height: 12; label: \"one\\ntwo\\nthree\"; label.near: top-center"},
		{name: "short text", b: "shape: text; height: 12; label: \"one\\ntwo\\nthree\""},
		{name: "3d outside label", a: "style.3d: true; label.near: outside-top-center"},
		{name: "stroke", a: "style.stroke-width: 8", b: "style.stroke-width: 8"},
		{name: "loop", more: "a -> a\n"},
		{name: "loop stroke", more: "a -> a: {style.stroke-width: 8}\n"},
		{name: "loop label", more: "a -> a: a loop with a label\n"},
		{name: "loop code", more: "a -> a: |md a loop with *markdown*|\n"},
		{name: "loop code fill", more: "a -> a: |go x := 1| {style.fill: yellow}\n"},
		{name: "loop clear label", more: "a -> a: a loop {style.fill: transparent}\n"},
		{name: "loop hidden label", more: "a -> a: a loop {style.opacity: 0}\n"},
		{name: "clear diagram", more: "style.fill: transparent\na -> a: a loop\n"},
		{name: "end label", more: "a -> a: {target-arrowhead.label: \"1\\n2\\n3\\n4\"}\n"},
		{name: "end label outline", more: "a -> a: {target-arrowhead: {label: \"1\\n2\\n3\\n4\"; style.stroke-width: 6}}\n"},
		{name: "end label fill", more: "a -> a: {target-arrowhead: {label: \"1\\n2\\n3\\n4\"; style.fill: yellow}}\n"},
		{name: "end label clear outline", more: "a -> a: {target-arrowhead: {label: \"1\\n2\\n3\\n4\"; style.stroke: transparent}}\n"},
		{name: "reversed end label", more: "a <- a: {target-arrowhead: {label: \"1\\n2\\n3\\n4\"; style.stroke-width: 6}}\n"},
		{name: "square corners", more: "vars: {d2-config: {theme-id: 300}}\na -> a: a loop {target-arrowhead.label: \"1\\n2\\n3\\n4\"}\n"},
		{name: "loop arrowhead", more: "a -> a: {style.stroke-width: 8; target-arrowhead.shape: diamond}\n"},
		{name: "reversed loop arrowhead", more: "a <- a: {style.stroke-width: 8; source-arrowhead.shape: diamond}\n"},
		{name: "loop icon", more: "a -> a: {icon: " + icon + "}\n"},
		{name: "loop moving icon", more: "a -> a: {icon: " + icon + "; icon.style.animated: true}\n"},
		{name: "loop label icon", more: "a -> a: a loop {icon: " + icon + "}\n"},
		{name: "wide labels", more: "direction: right\nn2 -> n0: sync {style.stroke-width: 12}\nn1 -> n2: write {style.stroke-width: 9}\nn0 -> n1: a much longer label {style.stroke-width: 10}\nn1 -> n2: write {style.stroke-width: 8}\nn2 -> n1: notify {style.stroke-width: 13}\nn1 -> n0: sync {style.stroke-width: 14}\n"},
		{name: "note", a: "annotation: a note"},
		{name: "note below", b: "annotation: \"a much longer note\\nover two lines\" {near: bottom-center}"},
		{name: "box mark", b: "annotation: boxed {shape: box; near: center-left}"},
		{name: "brace", a: "annotation: \"- first\\n- second\\n- third\" {shape: brace}"},
		{name: "lasso", a: "annotation.shape: lasso", b: "annotation.shape: lasso"},
		{name: "connection note", more: "(a -> b)[0].annotation: a note on a connection {near: bottom-center}\n"},
		{name: "loop note", more: "a -> a: busy {annotation: slow {shape: highlight}}\n"},
		{name: "caption", more: "annotation: a caption for the whole diagram\n"},
		{name: "caption cues", more: "annotation: |md The [a](a) calls [b](b) and [c](c). |\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf("shape: hierarchy {orthogonal: false}\na: {%s}\nb: {%s}\na -> b\na -> c\n%s", tc.a, tc.b, tc.more)
			var got float64
			var ok bool
			measured := func(ctx context.Context, g *d2graph.Graph) error {
				res, err := denseLaidOut(ctx, g)
				if err != nil {
					return err
				}
				got, ok = drawnHeight(ctx, g, res)
				return applySeedResult(ctx, g, res)
			}
			tl, br := drawnWith(t, src, measured).BoundingBox()
			if want := float64(br.Y - tl.Y); !ok || got != want {
				t.Errorf("drawnHeight measured %v (%v), d2 draws the diagram %v tall", got, ok, want)
			}
		})
	}
	const src = "shape: hierarchy {orthogonal: false}\na -> b\na -> c\n"
	for name, more := range map[string]string{
		"a pinned tooltip": "a: {tooltip: hello; tooltip.near: top-center}\n",
		"a pinned link":    "a: {link: https://example.com; tooltip.near: top-center}\n",
	} {
		g, _, ctx, dense := denseSeed(t, src+more)
		if _, ok := drawnHeight(ctx, g, dense); ok {
			t.Errorf("drawnHeight measured a drawing with %s", name)
		}
	}
	g, _, ctx, dense := denseSeed(t, src)
	if _, ok := drawnHeight(ctx, g, dense); !ok {
		t.Fatal("drawnHeight cannot measure the plain drawing, so the test checks nothing")
	}
	if _, ok := drawnHeight(nestedhints.WithChangedDrawing(ctx), g, dense); ok {
		t.Error("drawnHeight measured a drawing that d2 changes after the layout")
	}
}

// d2 draws some layouts otherwise than the board TALA lays out: it puts back
// a board with ports and routes the wires to them; it lays a board out whose
// steps change its arrowhead labels with room for the labels of all of them,
// which no board draws; it draws the boards of an animation in one frame,
// every board aligned with the one before it and the frame as large as all of
// them; and it draws the layout of a board on each step or scenario that has
// the same layout inputs, under that board's own notes, caption, label
// backgrounds, arrowhead-label outlines and 3D or multiple shapes. TALA cannot
// measure how tall d2 draws those (nestedhints.WithChangedDrawing), so it
// keeps their dense drawings. Compiled as the d2 command compiles them, each
// diagram has a regular drawing that measures shorter than the dense one, but
// that d2 draws taller on some board when TALA keeps it. The diagrams come
// from random generators.
func TestDrawingsThatD2ChangesKeepTheDenseDrawing(t *testing.T) {
	const loops = `shape: hierarchy {orthogonal: false}
n0 -> n1: {target-arrowhead.label: "N"}
n0 <-> n2: {style.fill: transparent}
n1 -> n1: {label: "re\ntry"; style.fill: transparent}
n1 -> n1: {label: "loop"}
`
	const notes = `layout: hierarchical {orthogonal: false}
direction: right
n1: {shape: circle}
n0 -> n1: {source-arrowhead.label: "1\n2\n3"}
n0 -> n2: {target-arrowhead.shape: cf-many}
n0 -> n2: {source-arrowhead.label: "many"}
`
	const shapes = `layout: hierarchical {orthogonal: false}
direction: right
n0: {shape: c4-person}
n2: {width: 300}
n4: {style.font-size: 36; height: 30; style.fill: "#e8f0ff"}
n5: {width: 300}
n0 -> n1: {source-arrowhead.shape: circle}
n1 <- n2: {source-arrowhead.label: "1\n2\n3"}
n2 -> n3: {label: "x"}
n1 -> n4: {label: "a much longer connection label"}
`
	for _, tc := range []struct{ name, src string }{
		{name: "ports", src: `layout: hierarchical {orthogonal: false}
direction: right
n0
n1
n1.p0: P0 {shape: port {side: top}}
n2
n3
n4
n4.p0: P0 {shape: port {side: bottom; marker: tab}}
n1.p0 -> n4.p0: w0
n0 -> n4.p0: w1
n2 -> n0: w2
n1.p0 -> n4: w3
n0 -> n2: w7
n1.p0 -> n2
`},
		{name: "arrowhead labels of steps", src: `layout: hierarchical {orthogonal: false}
direction: up
n0 -> n1: {style.stroke-width: 5}
n0 -> n2
n2 -> n2
steps: {
  s1: {
    (n2 -> n2)[0].source-arrowhead.label: "1\n2\n3\n4\n5\n6"
  }
}
`},
		{name: "an animation", src: `layout: hierarchical {orthogonal: false}
direction: right
c0: "db" {
  shape: hierarchy {orthogonal: false}
  direction: right
}
c1: "queue service" {
}
c0.n0: {shape: text}
c0.n2: {label: "two\nlines"; style.font-size: 35; tooltip: hello there; link: https://example.com}
n3: {label: "queue service"}
c0.n0 -> n1: {label: "sync\nasync"}
c0.n2 -> n3: {label: "x"}
n3 <-> n4: {source-arrowhead.label: "many"}
n3 -> n4
vars: {d2-config: {animate-interval: 1000}}
steps: {
  s1: {
    n4 -> x1: new
  }
  s2: {
    annotation: "step caption"
  }
}
`},
		{name: "notes of a step", src: `vars: {d2-config: {theme-id: 200}}
layout: hierarchical {orthogonal: false}
direction: down
n0: {shape: document; icon: https://icons.terrastruct.com/essentials/004-picture.svg; width: 300}
n1: {shape: person; label: "api"; label.near: center-center; style.font-size: 15}
n2: {shape: text; label.near: top-center; icon: https://icons.terrastruct.com/essentials/004-picture.svg; icon.near: outside-left-center; style.font-size: 36}
n3: {shape: c4-person; link: https://example.com}
n4: {shape: cloud; style.stroke-width: 12; style.font-size: 31; tooltip: hello there}
n5: {shape: package; label: "queue service"; tooltip: hello there}
n6: {shape: square; style.font-size: 17; tooltip: hello there}
n0 -> n1: {label: "write"; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n1 -> n2: {label: "x"; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n2 -> n3: {label: "x"; source-arrowhead.label: "1"; source-arrowhead.shape: cross; style.stroke-width: 12}
n0 -- n4: {label: "a much longer connection label"}
n0 <-> n5: {label: "x"; target-arrowhead.shape: triangle}
n2 -- n6: {label: "read"; target-arrowhead.shape: cf-many; style.animated: true}
n0 -> n4: {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n1 -> n6: {label: "a much longer connection label"; source-arrowhead.label: "many"; target-arrowhead.label: "N"; style.stroke-width: 11; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
steps: {
  s1: {
    n1.annotation: "a note"
    n5.annotation: "a much longer note\nover two lines"
    n3.annotation: "a note"
    annotation: "a much longer caption for the whole diagram"
  }
}
`},
		{name: "a note of a step", src: notes + `steps: {
  s1: {
    n2.annotation: "one\ntwo\nthree\nfour\nfive\nsix" {near: bottom-center}
  }
}
`},
		{name: "a note of a scenario", src: notes + `scenarios: {
  sc1: {
    n2.annotation: "one\ntwo\nthree" {near: bottom-center}
  }
}
`},
		{name: "a note of the board before", src: `layout: hierarchical {orthogonal: false}
direction: left
c0: {
  shape: hierarchy {orthogonal: false}
  direction: left
}
c0.n1: {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
c0.n0 -> c0.n1: {style.stroke-width: 12}
c0.n0 -> c0.n3: {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
c0.n3 -> n4: {label: "a much longer connection label"}
c0.n3.annotation: "a much longer note\nover two lines"
steps: {
  s1: {
  }
}
`},
		{name: "a label background of a step", src: loops + `steps: {
  s1: {
    (n1 -> n1)[0].style.fill: yellow
  }
}
`},
		{name: "a label background of a scenario", src: loops + `scenarios: {
  s1: {
    (n1 -> n1)[0].style.fill: yellow
  }
}
`},
		{name: "a label background of a step of a scenario", src: loops + `scenarios: {
  s1: {
    steps: {
      t1: {
        (n1 -> n1)[0].style.fill: yellow
      }
    }
  }
}
`},
		{name: "a label background of the second step", src: loops + `steps: {
  s1: {
    n0.style.fill: red
  }
  s2: {
    (n1 -> n1)[0].style.fill: yellow
  }
}
`},
		{name: "the fill of a step", src: `shape: hierarchy {orthogonal: false}
style.fill: transparent
n0 -> n1: {target-arrowhead.label: "N"}
n0 <-> n2
n1 -> n1: {label: "re\ntry"}
n1 -> n1: {label: "loop"}
steps: {
  s1: {
    style.fill: white
  }
}
`},
		{name: "a 3D shape of a step", src: shapes + `steps: {
  s1: {
    n4.style.3d: 1
  }
}
`},
		{name: "a multiple shape of a scenario", src: shapes + `scenarios: {
  s1: {
    n4.style.multiple: 1
  }
}
`},
		{name: "the outline of a source arrowhead label of a step", src: `shape: hierarchy {orthogonal: false}
direction: right
n1: {shape: c4-person; label: "x"}
n2: {shape: cylinder}
n3: {shape: circle; style.multiple: true}
n4: {shape: text}
n6: {shape: oval; label: "queue service"}
n0 -> n1: {label: "sync\nasync"}
n1 -> n2: {label: "read"}
n1 -> n3
n3 -> n4: {source-arrowhead.label: "1\n2\n3\n4"}
n0 -> n6: {style.fill: transparent}
n6 -> n6: {label: "a much longer loop label"}
steps: {
  s1: {
    (n3 -> n4)[0].source-arrowhead.style.stroke-width: 15
  }
}
`},
		{name: "the outline of an arrowhead label of a step", src: `shape: hierarchy {orthogonal: false}
direction: right
n1: {shape: c4-person; label: "x"}
n2: {shape: cylinder}
n3: {shape: circle; style.multiple: true}
n4: {shape: text}
n6: {shape: oval; label: "queue service"}
n0 -> n1: {label: "sync\nasync"}
n1 -> n2: {label: "read"}
n1 -> n3
n3 -> n4: {target-arrowhead.label: "1\n2\n3\n4"}
n0 -> n6: {style.fill: transparent}
n6 -> n6: {label: "a much longer loop label"}
steps: {
  s1: {
    (n3 -> n4)[0].target-arrowhead.style.stroke-width: 15
  }
}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := probedAsTheCLI(t, tc.src, nil)
			dense, _ := probedAsTheCLI(t, tc.src, errors.New("keep the dense drawing"))
			heights, want := boardHeights(got), boardHeights(dense)
			if len(heights) != len(want) || len(heights) < 2 && tc.name != "ports" {
				t.Fatalf("d2 draws %d boards, and %d with the dense drawings", len(heights), len(want))
			}
			for i, h := range heights {
				if h > want[i] {
					t.Errorf("d2 draws board %d %d tall, and %d with the dense drawing", i, h, want[i])
				}
			}
			unmarked, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1, unmarked: true})
			taller := false
			for i, h := range boardHeights(unmarked) {
				taller = taller || i < len(want) && h > want[i]
			}
			if !taller {
				t.Error("kept where TALA measures them shorter, the regular drawings are drawn no taller than the dense ones, so the case checks nothing")
			}
		})
	}
}

// d2 moves a step to line its shapes up with the board before it
// (ContinueBoard), and rounds some labels and route points by where they
// land, so the move can draw a hierarchy with curved connections a pixel
// taller or shorter than where TALA lays it out. TALA measures each drawing
// of a step where d2 moves it, and keeps the dense drawings of these steps,
// which d2 would draw a pixel taller with the regular drawing: by a loop label
// that it rounds half away from zero, and by an arrowhead label that it
// places with float error. Measured where TALA lays them out, the regular
// drawings would be kept. The diagrams come from random generators.
func TestAStepIsMeasuredWhereD2MovesIt(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{name: "a loop label", src: `layout: hierarchical {orthogonal: false}
direction: right
n4: {height: 21; width: 21}
n3 -> n4
n4 -> n4: {label: "w"}
steps: {
  s1: {
    p: {height: 7}
    n4 -> p: {target-arrowhead.label: "1\n2\n3\n4\n5\n6"}
  }
}
`},
		{name: "an arrowhead label", src: `layout: hierarchical {orthogonal: false}
direction: left
n0: {height: 31}
n2: {height: 31}
n3: {height: 20}
n0 -> n1: {target-arrowhead.label: "1\n2\n3"}
n2 -> n3: {target-arrowhead.label: "1\n2\n3\n4\n5\n6\n7\n8"}
n2 -> n2: {target-arrowhead.label: "1\n2\n3"}
n1 -> n2: {source-arrowhead.label: "1\n2\n3"}
steps: {
  s1: {
    p: {height: 40}
    p -> n1
  }
}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1})
			dense, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1, fail: errors.New("keep the dense drawing")})
			if taller(boardHeights(got), boardHeights(dense)) {
				t.Errorf("d2 draws the boards %v tall, and %v with the dense drawings", boardHeights(got), boardHeights(dense))
			}
			if len(got.Steps) != len(dense.Steps) {
				t.Fatalf("d2 draws %d steps, and %d with the dense drawings", len(got.Steps), len(dense.Steps))
			}
			for i := range got.Steps {
				if !sameDrawing(got.Steps[i], dense.Steps[i]) {
					t.Errorf("d2 draws step %d otherwise than with the dense drawing", i+1)
				}
			}
			inPlace, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1, inPlace: true})
			if !taller(boardHeights(inPlace), boardHeights(dense)) {
				t.Error("measured where TALA lays them out, the drawings are drawn no taller, so the case checks nothing")
			}
		})
	}
}

// Where TALA replaces the dense drawing of a board, it leaves where d2 would
// draw the board's shapes with the dense drawing (boardShadow), and d2 moves
// the steps after it to line up with that, as it would without the
// challenge. So every board that keeps its dense drawing is drawn exactly as
// without the challenge: after shapes with capital letters in their IDs, after
// two improved boards in a row, after a step that keeps its dense drawing and
// so leaves no shadow, after an improved step that d2 does not move because it
// changes direction, and where a step adds a row to a table, which d2 lines up
// by its top. Lined up with the regular drawing, the step after the first two
// diagrams would be drawn a pixel taller: by an arrowhead label that d2 places
// with float error, and by route ends that it truncates toward zero. The
// diagrams come from random generators.
func TestStepsAfterAnImprovedBoardAreDrawnAsWithout(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		improved  []int // the boards TALA improves: 0 for the diagram, i for its ith step
		taller    bool  // lined up with the regular drawing, a step is drawn taller
	}{
		{name: "arrowhead labels", improved: []int{0}, taller: true, src: `layout: hierarchical {orthogonal: false}
direction: left
N0: {height: 20}
N1: {height: 12}
N2: {width: 41}
N3: {width: 40}
N0 -> N1: {source-arrowhead.label: "1\n2\n3\n4\n5\n6\n7\n8"}
N1 -> N2
N2 -> N3
N0 -> N0: {target-arrowhead.label: "1\n2\n3"}
N2 -> N1: {source-arrowhead.label: "1\n2\n3\n4\n5\n6"}
N0 -> N3: {source-arrowhead.label: "1\n2\n3\n4\n5\n6\n7\n8"}
steps: {
  s1: {
    p -> N2
  }
}
`},
		{name: "route ends", improved: []int{0}, taller: true, src: `layout: hierarchical {orthogonal: false}
direction: right
n0: {height: 7; width: 60}
n1: {height: 20}
n2: {height: 40}
n0 -> n1
n1 -> n2: {source-arrowhead.label: "1\n2\n3\n4\n5\n6\n7\n8"}
n2 -> n3: {target-arrowhead.label: "1\n2\n3\n4\n5\n6\n7\n8"}
n2 -> n0: {source-arrowhead.label: "1\n2\n3\n4\n5\n6\n7\n8"}
steps: {
  s1: {
    p: {height: 31}
    p -> n1
  }
}
`},
		{name: "a step after an improved step", improved: []int{1}, src: `layout: hierarchical {orthogonal: false}
direction: left
n0: {height: 21; width: 60}
n1: {height: 12; width: 20}
n2: {height: 40; width: 20}
n0 -> n1: {source-arrowhead.label: "1\n2\n3"}
n1 -> n2: {target-arrowhead.label: "1\n2\n3"}
n1 -> n1: {target-arrowhead.label: "1\n2\n3"}
steps: {
  s1: {
    p: {height: 7}
    p -> n2
  }
  s2: {
    q -> p
  }
}
`},
		{name: "a step after two improved boards", improved: []int{0, 1}, src: `layout: hierarchical {orthogonal: false}
direction: left
n1: {height: 13}
n0 -> n1
n0 -> n2: {source-arrowhead.label: "1\n2\n3"}
n1 -> n1
steps: {
  s1: {
    p -> n0
  }
  s2: {
    n0 -> p
  }
}
`},
		{name: "a step after a step that keeps its dense drawing", improved: []int{0}, src: `layout: hierarchical {orthogonal: false}
direction: right
n0: {height: 13}
n0 -> n1: {source-arrowhead.label: "1\n2\n3"}
n1 -> n2: {target-arrowhead.label: "1\n2\n3\n4\n5\n6"}
n2 -> n0: {source-arrowhead.label: "many"}
steps: {
  s1: {
    n2 -> n1
  }
  s2: {
    n1 -> n2
  }
}
`},
		{name: "a step after an improved step that changes direction", improved: []int{1}, src: `layout: hierarchical {orthogonal: false}
direction: down
n0: {height: 20}
n0 -> n1: {target-arrowhead.label: "1\n2\n3"}
n1 -> n2
steps: {
  s1: {
    direction: left
    n1 -> p
  }
  s2: {
    n0 -> q
  }
}
`},
		{name: "a table that a step adds a row to", improved: []int{0}, src: `layout: hierarchical {orthogonal: false}
direction: up
n0: {height: 21; width: 21}
n3: {height: 12; width: 41}
n0 -> n1: {source-arrowhead.label: "1\n2\n3\n4\n5\n6"}
n0 -> n2
n2 -> n3
n0 -> n4
t: {
  shape: sql_table
  id: int
  customer_name: varchar
}
n2 -> t
steps: {
  s1: {
    t.x: int
    p -> n1
  }
}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1})
			dense, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1, fail: errors.New("keep the dense drawing")})
			unshadowed, _ := compiledAsTheCLI(t, tc.src, &challengeProbe{kept: -1, unshadowed: true})
			boards := append([]*d2target.Diagram{got}, got.Steps...)
			denseBoards := append([]*d2target.Diagram{dense}, dense.Steps...)
			unshadowedBoards := append([]*d2target.Diagram{unshadowed}, unshadowed.Steps...)
			if len(boards) != len(denseBoards) || len(boards) != len(unshadowedBoards) || len(boards) < tc.improved[len(tc.improved)-1]+2 {
				t.Fatalf("d2 draws %d boards, %d with the dense drawings and %d unshadowed", len(boards), len(denseBoards), len(unshadowedBoards))
			}
			moved := false
			for i := range boards {
				if slices.Contains(tc.improved, i) {
					if sameDrawing(boards[i], denseBoards[i]) {
						t.Fatalf("TALA keeps the dense drawing of board %d, so the case checks nothing", i)
					}
					continue
				}
				if !sameDrawing(boards[i], denseBoards[i]) {
					t.Errorf("d2 draws board %d otherwise than with the dense drawings", i)
				}
				moved = moved || i > tc.improved[0] && !sameDrawing(unshadowedBoards[i], denseBoards[i])
			}
			if taller(boardHeights(got), boardHeights(dense)) {
				t.Errorf("d2 draws the boards %v tall, and %v with the dense drawings", boardHeights(got), boardHeights(dense))
			}
			if !moved {
				t.Error("lined up with the regular drawings, the boards after them are drawn as with the dense drawings, so the case checks nothing")
			}
			if tc.taller && !taller(boardHeights(unshadowed), boardHeights(dense)) {
				t.Error("lined up with the regular drawing, the step is drawn no taller, so the case checks nothing")
			}
		})
	}
}

// taller reports whether some board of heights is taller than the same
// board of others.
func taller(heights, others []int) bool {
	for i, h := range heights {
		if i < len(others) && h > others[i] {
			return true
		}
	}
	return false
}

// d2 replays the layout of a board on a step or scenario that changes only
// colors, so the regular layout still challenges the dense drawing of that
// board. The diagram comes from a random generator.
func TestStepsThatOnlyRecolorAreChallenged(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  n0: {shape: hexagon; tooltip: hello there}
}
n1: {shape: person; link: https://example.com; style.fill: yellow}
n2: {shape: oval; link: https://example.com}
n3: {shape: circle; link: https://example.com}
n4: {shape: circle; tooltip: hello there}
n5: {shape: hexagon}
n4 <- n5: read {style.fill: yellow}
n1 -- n3
n2 -> n1: notify
steps: {
  s1: {
    n1.style.fill: red
    (n4 <- n5)[0].style.fill: red
  }
}
`
	got, probe := probedAsTheCLI(t, src, nil)
	if probe.challenges != 1 || probe.kept < 0 {
		t.Fatalf("the regular layout challenged %d dense drawings and kept candidate %d, want one challenge that keeps the regular drawing", probe.challenges, probe.kept)
	}
	dense, _ := probedAsTheCLI(t, src, errors.New("keep the dense drawing"))
	heights, want := boardHeights(got), boardHeights(dense)
	if len(heights) != 2 || len(want) != 2 || heights[1] != heights[0] || heights[0] >= want[0] {
		t.Errorf("d2 draws the boards %v tall, and %v with the dense drawing", heights, want)
	}
}

// d2 draws a diagram of one board alike whether or not it animates it, so the
// regular layout challenges its dense drawing either way, as D2.js and the
// GIF and video exports of the d2 command animate it.
func TestAOneBoardAnimationIsChallenged(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
g0: group 0 {
  shape: hierarchy {orthogonal: false}
  n0: {shape: hexagon; tooltip: hello there}
}
n1: {shape: person; link: https://example.com}
n2: {shape: oval; link: https://example.com}
n3: {shape: circle; link: https://example.com}
n4: {shape: circle; tooltip: hello there}
n5: {shape: hexagon}
n4 <- n5: read
n1 -- n3
n2 -> n1: notify
`
	var drawings [2]*d2target.Diagram
	for i, animate := range []bool{false, true} {
		probe := &challengeProbe{kept: -1}
		d, _, err := d2lib.Compile(context.WithValue(t.Context(), challengeProbeKey{}, probe), src, &d2lib.CompileOptions{
			Layout:         new("tala"),
			LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layoutTALA, nil },
			RouterResolver: func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
			LayoutReuse:    true,
			AnimateTweens:  &animate,
		})
		if err != nil {
			t.Fatalf("d2lib.Compile: %v", err)
		}
		if probe.challenges != 1 || probe.kept < 0 {
			t.Fatalf("animated %v: the regular layout challenged %d dense drawings and kept candidate %d, want one challenge that keeps the regular drawing", animate, probe.challenges, probe.kept)
		}
		drawings[i] = d
	}
	if !sameDrawing(drawings[0], drawings[1]) {
		t.Error("d2 draws the diagram otherwise when it animates it")
	}
}

// The editor cache of d2 --watch and D2.js (d2lib.LayoutCache) replays the
// layout of a diagram after an edit that only repaints it. An edit to a note
// or to the background of a connection label changes how tall d2 draws a
// layout, so the diagram is laid out again, and d2 draws what a fresh compile
// draws. In each pair, the first diagram keeps a regular drawing, and before
// the cache knew those edits, d2 replayed it for the second and drew that
// taller than its dense drawing. The diagrams come from random generators.
func TestTheEditorCacheReplaysOnlyADrawingOfTheSameHeight(t *testing.T) {
	compile := func(src string, cache *d2lib.LayoutCache, fail error) (*d2target.Diagram, *challengeProbe) {
		probe := &challengeProbe{fail: fail, kept: -1}
		d, _, err := d2lib.Compile(context.WithValue(t.Context(), challengeProbeKey{}, probe), src, &d2lib.CompileOptions{
			Layout:         new("tala"),
			LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return layoutTALA, nil },
			RouterResolver: func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
			LayoutReuse:    true,
			LayoutCache:    cache,
		})
		if err != nil {
			t.Fatalf("d2lib.Compile: %v", err)
		}
		return d, probe
	}
	const loops = `shape: hierarchy {orthogonal: false}
n0 -> n1: {target-arrowhead.label: "N"}
n0 <-> n2: {style.fill: transparent}
n1 -> n1: {label: "re\ntry"; style.fill: transparent}
n1 -> n1: {label: "loop"}
`
	const wires = `layout: hierarchical {orthogonal: false}
direction: right
n0 -> n1: "sync\nasync"
n0 -> n2: "a much longer connection label" {source-arrowhead.label: many}
n1 -> n2: "sync\nasync" {source-arrowhead.label: many}
n0 -> n1: "sync\nasync"
`
	const steps = `layout: hierarchical {orthogonal: false}
direction: left
n0: {style.stroke-width: 13}
n1: {shape: step; icon: https://icons.terrastruct.com/essentials/004-picture.svg}
n4: {height: 12}
n0 -> n1: {label: "write"}
n0 -> n2: {style.fill: yellow}
n1 -> n3: {source-arrowhead.shape: triangle}
n3 -> n4: {source-arrowhead.label: "many"}
n1 -> n4: {source-arrowhead.label: "many"}
`
	const shapes = `layout: hierarchical {orthogonal: false}
direction: right
n0: {shape: c4-person}
n2: {width: 300}
n4: {style.font-size: 36; height: 30; style.3d: 0}
n5: {width: 300}
n0 -> n1: {source-arrowhead.shape: circle}
n1 <- n2: {source-arrowhead.label: "1\n2\n3"}
n2 -> n3: {label: "x"}
n1 -> n4: {label: "a much longer connection label"}
`
	for _, tc := range []struct{ name, first, second string }{
		{name: "a 3D shape", first: shapes, second: strings.Replace(shapes, "3d: 0", "3d: 1", 1)},
		{name: "a note", first: steps + `n1.annotation: "x" {near: center-right}` + "\n", second: steps + `n1.annotation: "one\ntwo\nthree\nfour\nfive\nsix" {near: bottom-center}` + "\n"},
		{name: "a mark", first: wires + `n0.annotation: "a note" {shape: underline; near: top-center}` + "\n", second: wires + `n0.annotation: "- first\n- second\n- third" {shape: brace}` + "\n"},
		{name: "a label background", first: loops, second: strings.Replace(loops, `"re\ntry"; style.fill: transparent`, `"re\ntry"; style.fill: yellow`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cache d2lib.LayoutCache
			if _, probe := compile(tc.first, &cache, nil); probe.kept < 0 {
				t.Fatal("the first diagram keeps its dense drawing, so the test checks nothing")
			}
			got, _ := compile(tc.second, &cache, nil)
			fresh, _ := compile(tc.second, nil, nil)
			dense, _ := compile(tc.second, nil, errors.New("keep the dense drawing"))
			if !sameDrawing(got, fresh) {
				t.Error("after the edit, d2 draws the diagram otherwise than a fresh compile")
			}
			if h, want := boardHeights(got)[0], boardHeights(dense)[0]; h > want {
				t.Errorf("after the edit, d2 draws the diagram %d tall, and %d with the dense drawing", h, want)
			}
		})
	}
}

// drawnHeight and denseShadow put the diagram back as it was, before its
// layout and after it, and also where they move it as d2 moves a step to
// follow the board before it, measuring a drawing that moves and resizes its
// shapes and their labels, moves its connections and widens their labels,
// and sets fonts, one where layout set it and one over a font the diagram
// sets: what d2 keeps of the diagram, and which fonts layout set.
func TestDrawnHeightLeavesTheDiagramAsItWas(t *testing.T) {
	const src = `shape: hierarchy {orthogonal: false}
a: {label.near: outside-top-center}
b: {icon: https://icons.terrastruct.com/essentials/004-picture.svg}
a -> b: x
a -> c: y {style.stroke-width: 4}
c -> c: loop
c -> d
d: {style.font-size: 20}
`
	g, _, ctx, dense := denseSeed(t, src)
	state := func() string {
		t.Helper()
		b, err := d2graph.SerializeGraph(g)
		if err != nil {
			t.Fatal(err)
		}
		fonts := make([]bool, len(g.Objects))
		for i, o := range g.Objects {
			fonts[i] = o.HasLayoutFontSize()
		}
		return fmt.Sprint(string(b), fonts)
	}
	other, err := layoutgraph.Clone(ctx, dense.graph)
	if err != nil {
		t.Fatal(err)
	}
	fonts := 0
	for _, n := range other.Nodes {
		switch {
		case n.D2ID != nil && *n.D2ID == "d":
			// Over the font that d sets itself.
			n.FontSize = new(24)
			fonts++
		case n.FontSize != nil && n.D2ID != nil && *n.D2ID == "a":
			*n.FontSize += 2
			fonts++
		}
		n.TopLeft = geo.NewPoint(n.TopLeft.X+10, n.TopLeft.Y+20)
		n.Width, n.Height = n.Width+4, n.Height+2
		if n.Label != nil {
			n.Label.Width += 3
		}
	}
	for _, e := range other.Edges {
		if e.Label != nil {
			e.Label.Width += 3
		}
		for _, p := range e.Points {
			p.Y += 20
		}
	}
	if fonts != 2 {
		t.Fatalf("the drawing sets %d fonts, not 2, so the test checks less", fonts)
	}
	moved := dense
	moved.graph = other
	// The same diagram laid out and moved, as the board before it.
	previous, _, previousCtx, previousDense := denseSeed(t, src)
	if err := applySeedResult(previousCtx, previous, previousDense); err != nil {
		t.Fatal(err)
	}
	shiftBoardObjects(previous.Objects, previous.Edges, 40, 30)
	followed := nestedhints.WithPreviousBoard(ctx, previous, nil)
	for _, laidOut := range []bool{false, true} {
		if laidOut {
			if err := applySeedResult(ctx, g, dense); err != nil {
				t.Fatal(err)
			}
		}
		before := state()
		for _, c := range []context.Context{ctx, followed} {
			for _, r := range []seedResult{dense, moved} {
				if _, ok := drawnHeight(c, g, r); !ok {
					t.Fatal("drawnHeight measured nothing")
				}
				if state() != before {
					t.Errorf("drawnHeight changed the diagram (laid out: %v, moved: %v)", laidOut, c == followed)
				}
			}
			denseShadow(c, g, dense)
			if state() != before {
				t.Errorf("denseShadow changed the diagram (laid out: %v, moved: %v)", laidOut, c == followed)
			}
		}
		if sameShadow(denseShadow(ctx, g, dense), denseShadow(followed, g, dense)) {
			t.Fatal("d2 would not move the diagram to follow the board before it, so the test checks less")
		}
	}
}

// sameShadow reports whether a and b place every shape in the same box.
func sameShadow(a, b boardShadow) bool {
	if len(a) != len(b) {
		return false
	}
	for id, box := range a {
		other, ok := b[id]
		if !ok || *box.TopLeft != *other.TopLeft || box.Width != other.Width || box.Height != other.Height {
			return false
		}
	}
	return true
}
