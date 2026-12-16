package routing

import (
	"context"
	"errors"
	"math/rand"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridBoundaryIndexMatchesFullScan(t *testing.T) {
	// Include unequal dimensions, touching boxes, repeated axes, invisible
	// spacers and mixed-depth containers. Exercise the unindexed path first.
	rng := rand.New(rand.NewSource(613))
	for trial := range 12 {
		graph := fastPathTestGraph(rng, layoutgraph.MinIndexedGridNodes+rng.Intn(16))
		full, indexed := twinOVGs(t, graph)
		scan := newOVGBuildGuardForTest(t.Context(), t)
		tl, br, err := scan.tightBoundingBox(layoutgraph.Nodes(graph.Nodes))
		if err != nil {
			t.Fatal(err)
		}
		if trial%2 == 1 {
			tl.X += 13
			br.Y -= 8
		}
		if err := full.addPortConnectionNodesAtBoundaries(graph, tl, br, scan); err != nil {
			t.Fatal(err)
		}
		for _, n := range graph.Nodes {
			n.GridCell = true
		}
		guard := newOVGBuildGuardForTest(t.Context(), t)
		if err := indexed.addPortConnectionNodesAtBoundaries(graph, tl, br, guard); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(sortedOVGNodePoints(full), sortedOVGNodePoints(indexed)) {
			t.Fatalf("trial %d: boundary index changed escape points", trial)
		}
		if guard.work >= scan.work {
			t.Fatalf("trial %d: indexed %d units, full scan %d", trial, guard.work, scan.work)
		}
	}
}

func TestGridBoundaryIndexLimits(t *testing.T) {
	nodes := make([]*layoutgraph.Node, layoutgraph.MinIndexedGridNodes)
	ports := make([][]*OVGNode, len(nodes))
	for i := range nodes {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 200, 200)
		n.GridCell = true
		n.TopLeft = geo.NewPoint(0, 0)
		nodes[i] = n
		ports[i] = []*OVGNode{NewOVGNode(geo.NewPoint(float64(i), 0))}
	}
	boxes := newOVGSegmentBoxes(nodes)
	idx, err := gridBoundaryLines(nodes, ports, boxes, newOVGBuildGuardForTest(t.Context(), t))
	if err != nil {
		t.Fatal(err)
	}
	// Coincident boxes would require quadratic storage. After the cap an
	// unindexed coordinate must use the original full scan.
	if len(idx.vertical[0]) != len(nodes) || idx.vertical[float64(len(nodes)-1)] != nil {
		t.Fatal("expected both indexed and fallback lines")
	}
	guard := newOVGBuildGuardForTest(t.Context(), t)
	guard.limits.work = 10
	_, err = gridBoundaryLines(nodes, ports, boxes, guard)
	requireOVGResourceError(t, err, "work units")
	ctx, cancel := context.WithCancel(t.Context())
	guard = newOVGBuildGuardForTest(ctx, t)
	cancel()
	_, err = gridBoundaryLines(nodes, ports, boxes, guard)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled index build returned %v", err)
	}
}

func TestGridEscapeNeighborsIncludeOutsidePorts(t *testing.T) {
	owner := layoutgraph.NewNode(1, 80, 60)
	owner.GridCell = true
	owner.TopLeft = geo.NewPoint(10, 20)
	port := NewOVGNode(geo.NewPoint(160, 40))
	wall := layoutgraph.NewNode(2, 20, 70)
	wall.TopLeft = geo.NewPoint(172, 10)
	nodes := []*layoutgraph.Node{owner, wall}
	for len(nodes) < layoutgraph.MinIndexedGridNodes {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(nodes)+1), 40, 40)
		n.TopLeft = geo.NewPoint(float64(len(nodes))*200, 0)
		nodes = append(nodes, n)
	}
	guard := newOVGBuildGuardForTest(t.Context(), t)
	nearby, err := NewOVG(nodes).escapeNeighbors(owner, []*OVGNode{port, port}, guard)
	if err != nil {
		t.Fatal(err)
	}
	if len(nearby) != 1 || nearby[0] != wall {
		t.Fatalf("unexpected nearby walls %v", nearby)
	}
	if got, err := portEscapeClearance(nearby, owner, port, geo.Right, guard); err != nil || got != 6 {
		t.Fatalf("escape clearance %v, %v, want 6", got, err)
	}
}

func TestGridNearScanMatchesFullScan(t *testing.T) {
	rng := rand.New(rand.NewSource(615))
	g := fastPathTestGraph(rng, 128)
	g.Nodes = g.Nodes[:97] // End with a single obstacle in the final block.
	for _, n := range g.Nodes {
		n.GridCell = true
	}
	full := newOVGNearScan(g.Nodes)
	indexed := full
	if err := indexed.indexGrid(newOVGBuildGuardForTest(t.Context(), t)); err != nil {
		t.Fatal(err)
	}
	if len(indexed.blocks) != 7 {
		t.Fatal("missing partial block")
	}
	check := func(p *geo.Point) {
		t.Helper()
		want, _ := full.nearCounted(p)
		got, _ := indexed.nearCounted(p)
		if got != want {
			t.Fatalf("point %v: indexed %v, full scan %v", p, got, want)
		}
	}
	for _, n := range g.Nodes {
		check(n.TopLeft)
		check(geo.NewPoint(n.TopLeft.X+n.Width+layoutgraph.MinRouteNodeClearance, n.TopLeft.Y+n.Height))
	}
	for range 1000 {
		check(geo.NewPoint(full.minX+rng.Float64()*(full.maxX-full.minX), full.minY+rng.Float64()*(full.maxY-full.minY)))
	}
}

func TestGridLabelHitsKeepOrderAndChargeWork(t *testing.T) {
	var index routeLabelBoxes
	for i := range 97 {
		b := geo.Box{TopLeft: geo.NewPoint(float64(i%16)*50, float64(i/16)*100), Width: 30, Height: 30}
		index.boxes = append(index.boxes, b)
		index.bounds = append(index.bounds, makeRouteLabelBoxBounds(b))
	}
	if err := index.groupBounds(nil); err != nil {
		t.Fatal(err)
	}
	for i, line := range [][4]float64{{-10, 15, 820, 15}, {15, 610, 15, -1}, {-1, 600, 35, 600}, {10, 610, 90, 610}, {-30, -20, 800, -20}, {0, 0, 750, 610}} {
		from, to := geo.NewPoint(line[0], line[1]), geo.NewPoint(line[2], line[3])
		e := NewOVGEdge(NewOVGNode(from), NewOVGNode(to))
		if i%2 == 0 {
			e.index = int32(len(index.edges))
			index.edges = append(index.edges, e)
			index.spans = append(index.spans, routeLabelHitSpan{count: -1})
		}
		var want []int32
		for k := range index.boxes {
			if segmentIntersectsBox(from, to, &index.boxes[k]) {
				want = append(want, int32(k))
			}
		}
		got, work := index.hitsFor(e)
		if !slices.Equal(got, want) || work < len(index.blocks) || (i == 0 && work != len(index.blocks)+gridBlockSize) {
			t.Fatalf("line %v: hits %v want %v, work %d", line, got, want, work)
		}
		if cached, work := index.hitsFor(e); work != 1 || !slices.Equal(cached, want) {
			t.Fatalf("line %v: cached %v work %d", line, cached, work)
		}
	}
}
