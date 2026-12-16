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
		graph := fastPathTestGraph(rng, gridBoundaryIndexThreshold+rng.Intn(16))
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
	nodes := make([]*layoutgraph.Node, gridBoundaryIndexThreshold)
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
	for len(nodes) < gridBoundaryIndexThreshold {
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
