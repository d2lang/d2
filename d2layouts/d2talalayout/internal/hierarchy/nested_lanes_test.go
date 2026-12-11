package hierarchy

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// A lane has no written order. Where a lane and a block beside it cross as
// many connections and run as far in either order, the block's place in the
// source does not move the lane.
func TestLaneKeepsItsPlaceWhereTheOrderTies(t *testing.T) {
	g := layoutgraph.NewGraph()
	h := layoutgraph.NewHierarchy()
	h.LevelCount = 3
	node := func(id layoutgraph.EntityID, x, w float64, level int) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, w, 40)
		n.TopLeft = geo.NewPoint(x, float64(level)*100)
		g.AddNewNodeToContainer(nil, n)
		n.Hierarchy = h
		h.Levels()[n] = level
		return n
	}
	block := func(n *layoutgraph.Node) *compoundBlock {
		return &compoundBlock{original: n, proxy: n, members: []*layoutgraph.Node{n}}
	}
	top, bottom := block(node(1, 40, 40, 0)), block(node(2, 40, 40, 2))
	// note shares the middle rank with the lane of top -> bottom and joins
	// nothing. The lane stands as far right of the connection's ends as it
	// would stand left of them in note's place, so swapping the two changes
	// nothing the order counts.
	note := block(node(3, 0, 40, 1))
	way := node(-1, 119, 1, 1)
	lane := &compoundBlock{original: way, proxy: way, beside: laneBeside}
	links := laneLinks(compoundInterface{from: top, to: bottom, fromOffset: geo.Point{X: 20, Y: 40}, toOffset: geo.Point{X: 20}}, []*compoundBlock{lane})
	order := map[layoutgraph.EntityID]int{1: 0, 2: 1, 3: 2}
	guard, err := limits.NewWorkGuard(t.Context(), "lane tie test", 10000)
	if err != nil {
		t.Fatal(err)
	}
	if err := orderCompoundSlots([]*compoundBlock{top, note, lane, bottom}, links, false, guard, order); err != nil {
		t.Fatal(err)
	}
	if way.TopLeft.X != 119 || note.proxy.TopLeft.X != 0 {
		t.Fatalf("lane at %v and note at %v, want the lane kept at 119 and note at 0", way.TopLeft.X, note.proxy.TopLeft.X)
	}
}

// keepStoppedBlocks puts back a block that the alignment moved without lining
// up any of its links, and only where the block keeps clear of its peers: b,
// whose connection from top asks for x 100, goes back to 0 from 60, where a
// lane stopped it; it stays at 100, where it lines that connection up; and it
// stays at 60 when a peer now stands where it was.
func TestKeepStoppedBlocksPutsBackOnlyBlocksStoppedShort(t *testing.T) {
	for _, c := range []struct {
		name      string
		now, want float64
		peer      bool
	}{
		{"stopped short", 60, 0, false},
		{"lined up", 100, 100, false},
		{"no room where it was", 60, 60, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := layoutgraph.NewHierarchy()
			h.LevelCount = 2
			block := func(id layoutgraph.EntityID, x float64, level int) *compoundBlock {
				n := layoutgraph.NewNode(id, 60, 60)
				n.TopLeft = geo.NewPoint(x, float64(level)*120)
				n.Hierarchy = h
				h.Levels()[n] = level
				return &compoundBlock{original: n, proxy: n}
			}
			top, b := block(1, 100, 0), block(2, c.now, 1)
			members := []*compoundBlock{top, b}
			was := []geo.Point{*top.proxy.TopLeft, {X: 0, Y: 120}}
			if c.peer {
				peer := block(3, -40, 1)
				members = append(members, peer)
				was = append(was, *peer.proxy.TopLeft)
			}
			links := []compoundInterface{{from: top, to: b, fromOffset: geo.Point{X: 30, Y: 60}, toOffset: geo.Point{X: 30}}}
			keepStoppedBlocks(members, members, links, was, false)
			if got := b.proxy.TopLeft.X; got != c.want {
				t.Errorf("b at x %v, want %v", got, c.want)
			}
		})
	}
}

// A part in which many connections skip the same ranks takes no lanes: c2
// reaches each shape of a chain of 32, so those connections would take 496
// lanes, and ordering the ranks with all of them runs out of work. Without
// them, the chain is ranked shape below shape.
func TestPartWithTooManyLanesTakesNone(t *testing.T) {
	g, order, add := nestedTestGraph()
	writeKeyword(g, nil)
	hub := add(nil, 200, 200)
	c1, c2 := add(hub, 40, 40), add(hub, 40, 40)
	c2.TopLeft = geo.NewPoint(0, 100)
	connectFixedHierarchyTestEdge(g, c1, c2)
	chain := make([]*layoutgraph.Node, 32)
	for i := range chain {
		chain[i] = add(nil, 60, 60)
	}
	for i, n := range chain {
		connectFixedHierarchyTestEdge(g, c2, n)
		if i > 0 {
			connectFixedHierarchyTestEdge(g, chain[i-1], n)
		}
	}
	if _, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(chain); i++ {
		if chain[i].TopLeft.Y < chain[i-1].TopLeft.Y+chain[i-1].Height {
			t.Fatalf("shape %d of the chain starts above the bottom of shape %d", i+1, i)
		}
	}
}

// A lane keeps its room across the flow whichever way its scope runs: the
// connection from top to bottom passes the rank of k and k1 on a line through
// k, so its lane stands between them, and once the row closes up the lane
// keeps the gap between peers and its own room clear of both, in a scope
// that runs down and in one that runs right.
func TestLaneKeepsItsRoomAcrossEitherFlow(t *testing.T) {
	for _, horizontal := range []bool{false, true} {
		h := layoutgraph.NewHierarchy()
		h.LevelCount = 3
		// block returns a block of the given length across the flow, at
		// across in its rank.
		block := func(id layoutgraph.EntityID, level int, across, length float64) *compoundBlock {
			n := layoutgraph.NewNode(id, length, 60)
			n.TopLeft = geo.NewPoint(across, float64(level)*120)
			if horizontal {
				n = layoutgraph.NewNode(id, 60, length)
				n.TopLeft = geo.NewPoint(float64(level)*120, across)
			}
			n.Hierarchy = h
			h.Levels()[n] = level
			return &compoundBlock{original: n, proxy: n, members: []*layoutgraph.Node{n}}
		}
		top, k, k1, bottom := block(1, 0, 70, 60), block(2, 1, 0, 100), block(3, 1, 100+layoutgraph.NodeGap, 100), block(4, 2, 70, 60)
		members := []*compoundBlock{top, k, k1, bottom}
		middle := geo.Point{X: 30, Y: 30}
		lanes, _ := laneLongLinks(members, h, []compoundInterface{{from: top, to: bottom, fromOffset: middle, toOffset: middle}}, horizontal)
		if len(lanes) != 1 {
			t.Fatalf("%d lanes, want 1", len(lanes))
		}
		compactNestedRows(append(members, lanes...), horizontal)
		at := func(b *compoundBlock) (float64, float64) {
			if horizontal {
				return b.proxy.TopLeft.Y, b.proxy.Height
			}
			return b.proxy.TopLeft.X, b.proxy.Width
		}
		k0, kn := at(k)
		l0, ln := at(lanes[0])
		k10, _ := at(k1)
		want := float64(layoutgraph.NodeGap + laneBeside)
		if before, after := l0-k0-kn, k10-l0-ln; before != want || after != want {
			t.Errorf("running right %v: the lane stands %v clear of k and %v of k1, want %v of both", horizontal, before, after, want)
		}
	}
}
