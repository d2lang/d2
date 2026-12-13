package routing

import "testing"

// TestPooledRouteScratchIsBounded checks that route-search and OVG-line
// scratch grown past maxPooledRouteSearchNodes is not returned to its pool
// (TinyGo's sync.Pool never frees, so every
// released scratch, sized to the largest OVG routed, stayed allocated).
func TestPooledRouteScratchIsBounded(t *testing.T) {
	for _, nodes := range []int{100, maxPooledRouteSearchNodes, maxPooledRouteSearchNodes + 1} {
		router := &ovgEdgeRouter{}
		router.carveSearchState(nodes)
		scratch := router.scratch
		if got, want := scratch.retainable(), nodes <= maxPooledRouteSearchNodes; got != want {
			t.Fatalf("%d nodes: retainable %v", nodes, got)
		}
		router.releaseSearchScratch()
		if nodes > maxPooledRouteSearchNodes {
			for i := 0; i < 4; i++ {
				if routeSearchScratchPool.Get() == scratch {
					t.Fatalf("%d nodes: oversized search scratch returned to the pool", nodes)
				}
			}
		}
	}
	// A large queue alone also keeps the scratch out of the pool.
	router := &ovgEdgeRouter{}
	router.carveSearchState(10)
	scratch := router.scratch
	scratch.queue.items = make([]searchQueueItem, 0, maxPooledRouteSearchNodes+1)
	router.releaseSearchScratch()
	for i := 0; i < 4; i++ {
		if routeSearchScratchPool.Get() == scratch {
			t.Fatal("search scratch with an oversized queue returned to the pool")
		}
	}

	lines := ovgLineScratchPool.Get()
	if !lines.retainable() {
		t.Fatal("empty line scratch not retainable")
	}
	lines.eligible = make([]*OVGNode, 0, maxPooledRouteSearchNodes+1)
	lines.release()
	for i := 0; i < 4; i++ {
		if ovgLineScratchPool.Get() == lines {
			t.Fatal("oversized OVG line scratch returned to the pool")
		}
	}
	lines = ovgLineScratchPool.Get()
	lines.vertical.nodes = make([]*OVGNode, maxPooledRouteSearchNodes+1)
	lines.release()
	for i := 0; i < 4; i++ {
		if ovgLineScratchPool.Get() == lines {
			t.Fatal("OVG line scratch with oversized line groups returned to the pool")
		}
	}
}

func TestOversizedOVGStorage(t *testing.T) {
	const limit = min(maxPooledRouteSearchNodes, 16384)
	g := newBuildOVG(nil, nil)
	g.Nodes = make([]*OVGNode, 0, limit+1)
	g.Edges = make([]*OVGEdge, 0, 2*limit+1)
	g.lineSlab = make([]*OVGEdge, 0, 2*limit+1)
	for i := range limit + 1 {
		g.newSlabNode(float64(i), 0)
	}
	g.resetStorage()
	if g.Nodes != nil || g.OccupiedPoints != nil || g.Edges != nil || g.lineSlab != nil || len(g.slabs) != limit/ovgSlabSize {
		t.Fatal("unexpected retained storage")
	}
	for _, s := range g.slabs {
		if s.nodes[0].node.Point != nil {
			t.Fatal("retained node pointer")
		}
	}
	for _, s := range g.slabs[len(g.slabs):cap(g.slabs)] {
		if s != nil {
			t.Fatal("retained excess slab")
		}
	}
	g.initBuild(nil, nil)
	if g.OccupiedPoints == nil || g.newSlabNode(1, 1).X != 1 {
		t.Fatal("failed to reuse the retained slabs")
	}
}

func TestOVGReleasesLinePointers(t *testing.T) {
	slab := []*OVGEdge{new(OVGEdge), new(OVGEdge)}
	g := &OVG{lineSlab: slab}
	g.resetStorage()
	if len(g.lineSlab) != 0 || cap(g.lineSlab) != 2 || slab[0] != nil || slab[1] != nil {
		t.Fatal("retained per-line edges")
	}
}
