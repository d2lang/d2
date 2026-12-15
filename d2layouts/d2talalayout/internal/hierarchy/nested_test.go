package hierarchy

import (
	"fmt"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// nestedTestGraph returns an empty graph, the source order of its nodes, and a
// function that adds a node of the given size at the origin of a container.
func nestedTestGraph() (*layoutgraph.Graph, map[layoutgraph.EntityID]int, func(*layoutgraph.Node, float64, float64) *layoutgraph.Node) {
	g := layoutgraph.NewGraph()
	order := make(map[layoutgraph.EntityID]int)
	add := func(parent *layoutgraph.Node, w, h float64) *layoutgraph.Node {
		id := layoutgraph.EntityID(len(order) + 1)
		order[id] = len(order)
		n := layoutgraph.NewNode(id, w, h)
		n.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(parent, n)
		return n
	}
	return g, order, add
}

// Placing one component must leave the finished ones alone. A candidate with
// overlapping boxes is dropped later on, so check the placement itself.
func TestPlaceNestedKeepsFinishedComponents(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy = true
			g.Directions[nil] = dir
			var groups [][]*layoutgraph.Node
			for i := range 3 {
				frame := add(nil, 400, 400)
				first, last := add(frame, 60, 60), add(frame, 60, 60)
				sink := add(nil, 60+40*float64(i), 60+20*float64(i))
				connectFixedHierarchyTestEdge(g, first, last)
				connectFixedHierarchyTestEdge(g, last, sink)
				groups = append(groups, []*layoutgraph.Node{frame, sink})
			}
			changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			end := math.Inf(-1)
			for i, group := range groups {
				tl, br := layoutgraph.Nodes(group).BoundingBox()
				start, next, skew := tl.X, br.X, group[0].Center().X-group[1].Center().X
				if dir.IsHorizontal() {
					start, next, skew = tl.Y, br.Y, group[0].Center().Y-group[1].Center().Y
				}
				if start <= end {
					t.Fatalf("component %d starts at %v, but the one before it ends at %v", i, start, end)
				}
				if math.Abs(skew) > 1 {
					t.Fatalf("component %d lost its alignment by %v", i, skew)
				}
				end = next
			}
		})
	}
}

// A child connected to no sibling has no rank. It still needs a place of its
// own, and the ranked children keep their order.
func TestPlaceNestedPlacesLooseChildren(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy = true
			g.Directions[nil] = dir
			add(nil, 80, 40)
			frame := add(nil, 400, 400)
			first, last := add(frame, 60, 60), add(frame, 60, 60)
			sink := add(nil, 60, 60)
			add(nil, 120, 40)
			connectFixedHierarchyTestEdge(g, first, last)
			connectFixedHierarchyTestEdge(g, last, sink)
			changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			children := g.Containers[nil]
			for i, a := range children {
				for _, b := range children[i+1:] {
					if a.TopLeft.X < b.TopLeft.X+b.Width && b.TopLeft.X < a.TopLeft.X+a.Width &&
						a.TopLeft.Y < b.TopLeft.Y+b.Height && b.TopLeft.Y < a.TopLeft.Y+a.Height {
						t.Fatalf("children %d and %d overlap at %v and %v", a.ID, b.ID, *a.TopLeft, *b.TopLeft)
					}
				}
			}
			gap := map[geo.Orientation]float64{
				geo.Right:  sink.TopLeft.X - frame.TopLeft.X - frame.Width,
				geo.Left:   frame.TopLeft.X - sink.TopLeft.X - sink.Width,
				geo.Bottom: sink.TopLeft.Y - frame.TopLeft.Y - frame.Height,
				geo.Top:    frame.TopLeft.Y - sink.TopLeft.Y - sink.Height,
			}[dir]
			if gap < 0 {
				t.Fatalf("the sink is not after its frame: gap %v", gap)
			}
		})
	}
}

// The nears and clusters that the ordinary placement derived for the shapes of
// a scope describe the arrangement it replaces, so they go with it. Those
// outside that scope stay.
func TestPlaceNestedDropsOnlyReplacedNearsAndClusters(t *testing.T) {
	g, order, add := nestedTestGraph()
	// Like a cluster after placement: its vessel has left the graph.
	cluster := func(id layoutgraph.EntityID, container *layoutgraph.Node, members ...*layoutgraph.Node) *layoutgraph.Cluster {
		vessel := layoutgraph.NewNode(id, 140, 60)
		vessel.SetClusterVessel(true)
		c := &layoutgraph.Cluster{Vessel: vessel, Nodes: members, Container: container, Graph: g}
		g.Clusters[vessel] = c
		for _, n := range members {
			n.Cluster = c
		}
		return c
	}
	// Only x asks for a hierarchy, and its frame y gives it a scope to lay out.
	x := add(nil, 1000, 1000)
	x.ForceHierarchy = true
	y := add(x, 400, 400)
	d, e := add(y, 60, 60), add(y, 60, 60)
	j, k := add(x, 60, 60), add(x, 60, 60)
	a, b := add(nil, 60, 60), add(nil, 60, 60)
	connectFixedHierarchyTestEdge(g, d, e)
	connectFixedHierarchyTestEdge(g, e, j)
	connectFixedHierarchyTestEdge(g, e, k)
	j.AddNear(k)
	a.AddNear(b)
	inside, outside := cluster(100, x, j, k), cluster(101, nil, a, b)

	changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	for _, n := range []*layoutgraph.Node{j, k} {
		if len(n.Nears) > 0 || n.Cluster != nil {
			t.Errorf("child %d of x kept %d nears and cluster %v", n.ID, len(n.Nears), n.Cluster != nil)
		}
	}
	if g.Clusters[inside.Vessel] != nil || inside.Vessel.IsClusterVessel() {
		t.Error("the graph kept the cluster of x")
	}
	for _, n := range []*layoutgraph.Node{a, b} {
		if len(n.Nears) != 1 || n.Cluster != outside {
			t.Errorf("node %d outside x lost its near or its cluster", n.ID)
		}
	}
	if g.Clusters[outside.Vessel] != outside || !outside.Vessel.IsClusterVessel() {
		t.Error("the graph lost the cluster outside x")
	}
}

// A child's self-loops need room beside it, which its loop offsets record. The
// nested placement keeps that room clear between the children of a scope
// without connections, between the peers of a rank, and between ranks.
func TestPlaceNestedKeepsRoomForLoops(t *testing.T) {
	const room = 100.0
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		for _, arrangement := range []string{"strip", "rank", "flow"} {
			t.Run(fmt.Sprintf("%s/%s", dir.ToString(), arrangement), func(t *testing.T) {
				g, order, add := nestedTestGraph()
				g.IsRootHierarchy = true
				g.Directions[nil] = dir
				frame := add(nil, 800, 800)
				connectFixedHierarchyTestEdge(g, frame, add(nil, 60, 60))
				var looped *layoutgraph.Node
				var peers []*layoutgraph.Node
				switch arrangement {
				case "strip":
					// No connection joins these children.
					peers = []*layoutgraph.Node{add(frame, 60, 60)}
					looped = add(frame, 60, 60)
					peers = append(peers, add(frame, 60, 60))
				case "rank":
					hub := add(frame, 60, 60)
					for range 3 {
						leaf := add(frame, 60, 60)
						connectFixedHierarchyTestEdge(g, hub, leaf)
						peers = append(peers, leaf)
					}
					looped, peers = peers[1], []*layoutgraph.Node{peers[0], peers[2]}
				case "flow":
					first, last := add(frame, 60, 60), add(frame, 60, 60)
					looped = add(frame, 60, 60)
					connectFixedHierarchyTestEdge(g, first, looped)
					connectFixedHierarchyTestEdge(g, looped, last)
					peers = []*layoutgraph.Node{first, last}
				}
				// The strip and the rank run across the flow, the ranks along it.
				sides := []geo.Orientation{geo.Left, geo.Right}
				if dir.IsHorizontal() == (arrangement != "flow") {
					sides = []geo.Orientation{geo.Top, geo.Bottom}
				}
				looped.LoopOffsets = map[geo.Orientation]float64{sides[0]: room, sides[1]: room}
				changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
				if err != nil || !changed {
					t.Fatalf("changed %v, err %v", changed, err)
				}
				o := looped.LoopOffsets
				x0, y0 := looped.TopLeft.X-o[geo.Left], looped.TopLeft.Y-o[geo.Top]
				x1, y1 := looped.TopLeft.X+looped.Width+o[geo.Right], looped.TopLeft.Y+looped.Height+o[geo.Bottom]
				for _, n := range peers {
					if n.TopLeft.X < x1 && x0 < n.TopLeft.X+n.Width && n.TopLeft.Y < y1 && y0 < n.TopLeft.Y+n.Height {
						t.Errorf("node %d at %v stands in the room of the loops of node %d at %v", n.ID, *n.TopLeft, looped.ID, *looped.TopLeft)
					}
				}
			})
		}
	}
}

// An icon the source puts outside its shape needs room there, like loops. The
// nested placement keeps that room clear between the children of a scope
// without connections, between the peers of a rank and between ranks, and
// fits the frame around it. Every child here has its icon on the same side,
// across the flow or after its rank off the middle, where its connection
// leaves, so one icon faces a neighbor and one the border of the frame. The
// icons are 64 wide, more than the frame's padding.
func TestPlaceNestedKeepsRoomForIcons(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		for _, arrangement := range []string{"strip", "rank", "flow"} {
			t.Run(fmt.Sprintf("%s/%s", dir.ToString(), arrangement), func(t *testing.T) {
				g, order, add := nestedTestGraph()
				g.IsRootHierarchy = true
				g.Directions[nil] = dir
				frame := add(nil, 800, 800)
				connectFixedHierarchyTestEdge(g, frame, add(nil, 60, 60))
				var iconed []*layoutgraph.Node
				switch arrangement {
				case "strip":
					// No connection joins these children.
					for range 3 {
						iconed = append(iconed, add(frame, 130, 130))
					}
				case "rank":
					hub := add(frame, 60, 60)
					for range 3 {
						leaf := add(frame, 130, 130)
						connectFixedHierarchyTestEdge(g, hub, leaf)
						iconed = append(iconed, leaf)
					}
				case "flow":
					for i := range 3 {
						iconed = append(iconed, add(frame, 130, 130))
						if i > 0 {
							connectFixedHierarchyTestEdge(g, iconed[i-1], iconed[i])
						}
					}
				}
				position := map[geo.Orientation]label.Position{geo.Bottom: label.OutsideRightMiddle, geo.Top: label.OutsideRightMiddle, geo.Right: label.OutsideBottomCenter, geo.Left: label.OutsideBottomCenter}[dir]
				if arrangement == "flow" {
					position = map[geo.Orientation]label.Position{geo.Bottom: label.OutsideBottomLeft, geo.Top: label.OutsideTopLeft, geo.Right: label.OutsideRightTop, geo.Left: label.OutsideLeftTop}[dir]
				}
				for _, n := range iconed {
					n.Icon = &layoutgraph.Icon{Position: position}
					n.Icon.FixPosition()
				}
				changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
				if err != nil || !changed {
					t.Fatalf("changed %v, err %v", changed, err)
				}
				for _, n := range iconed {
					size := n.IconSize(position)
					at := n.IconTopLeft(position, size, size)
					x0, y0, x1, y1 := at.X, at.Y, at.X+size, at.Y+size
					for _, other := range g.Nodes {
						if other == n || other == frame {
							continue
						}
						if other.TopLeft.X < x1 && x0 < other.TopLeft.X+other.Width && other.TopLeft.Y < y1 && y0 < other.TopLeft.Y+other.Height {
							t.Errorf("node %d at %v stands on the icon of node %d at %v", other.ID, *other.TopLeft, n.ID, *at)
						}
					}
					if x0 < frame.TopLeft.X || y0 < frame.TopLeft.Y || x1 > frame.TopLeft.X+frame.Width || y1 > frame.TopLeft.Y+frame.Height {
						t.Errorf("the icon of node %d at %v leaves the frame at %v, %v by %v", n.ID, *at, *frame.TopLeft, frame.Width, frame.Height)
					}
				}
			})
		}
	}
}

// A connection into a frame reaches a shape inside it, which an unconnected
// sibling puts off the frame's middle. With align, the shapes outside line up
// with the shape they connect to, not with the frame, and PlaceNested reports
// that it moved them. Two peers pulled to the same shape are centered on it,
// and the one without loops keeps clear of the other's. The loops are on one
// side of their shape, toward the other peer or away from it, so the room
// between the peers must come from the sides that face each other. Without
// align, the ranked placement stays as it is.
func TestPlaceNestedLinesUpPorts(t *testing.T) {
	const room = 100.0
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		for _, c := range []struct{ align, before bool }{{false, false}, {true, false}, {true, true}} {
			align, side := c.align, geo.Right
			if c.before {
				side = geo.Left
			}
			if dir.IsHorizontal() {
				side = map[geo.Orientation]geo.Orientation{geo.Left: geo.Top, geo.Right: geo.Bottom}[side]
			}
			t.Run(fmt.Sprintf("%s/align=%t/loops=%s", dir.ToString(), align, side.ToString()), func(t *testing.T) {
				g, order, add := nestedTestGraph()
				g.IsRootHierarchy = true
				g.Directions[nil] = dir
				looped, peer := add(nil, 60, 60), add(nil, 60, 60)
				frame := add(nil, 800, 800)
				web, api := add(frame, 60, 60), add(frame, 60, 60)
				add(frame, 200, 200)
				db := add(nil, 60, 60)
				connectFixedHierarchyTestEdge(g, looped, web)
				connectFixedHierarchyTestEdge(g, peer, web)
				connectFixedHierarchyTestEdge(g, web, api)
				connectFixedHierarchyTestEdge(g, api, db)
				looped.LoopOffsets = map[geo.Orientation]float64{side: room}
				changed, aligned, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, align)
				if err != nil || !changed {
					t.Fatalf("changed %v, err %v", changed, err)
				}
				if aligned != align {
					t.Errorf("PlaceNested reports aligned %v with align %v", aligned, align)
				}
				across := func(n *layoutgraph.Node) float64 {
					if dir.IsHorizontal() {
						return n.Center().Y
					}
					return n.Center().X
				}
				if off := math.Abs(across(frame) - across(web)); off < 10 {
					t.Fatalf("web is only %v off the middle of its frame", off)
				}
				off := math.Abs(across(db) - across(api))
				if !align {
					if off < 10 {
						t.Errorf("db is only %v off the middle of api without align", off)
					}
					return
				}
				if off > 1 {
					t.Errorf("db is %v off the middle of api", off)
				}
				if mid := (across(looped) + across(peer)) / 2; math.Abs(mid-across(web)) > 1 {
					t.Errorf("the peers are centered on %v, web on %v", mid, across(web))
				}
				o := looped.LoopOffsets
				x0, y0 := looped.TopLeft.X-o[geo.Left], looped.TopLeft.Y-o[geo.Top]
				x1, y1 := looped.TopLeft.X+looped.Width+o[geo.Right], looped.TopLeft.Y+looped.Height+o[geo.Bottom]
				if peer.TopLeft.X < x1 && x0 < peer.TopLeft.X+peer.Width && peer.TopLeft.Y < y1 && y0 < peer.TopLeft.Y+peer.Height {
					t.Errorf("the peer at %v stands in the room of the loops of the node at %v", *peer.TopLeft, *looped.TopLeft)
				}
			})
		}
	}
}

// A connection that leaves a shape inside a frame through another shape of
// the frame could not run straight out of it. It leaves the shape outside
// where the ranked placement put it rather than pulling it in line.
func TestPlaceNestedLeavesBlockedPorts(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy = true
			g.Directions[nil] = dir
			frame := add(nil, 800, 800)
			top, below := add(frame, 60, 60), add(frame, 60, 60)
			add(frame, 200, 200)
			out := add(nil, 60, 60)
			connectFixedHierarchyTestEdge(g, top, below)
			connectFixedHierarchyTestEdge(g, top, out)
			changed, aligned, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			if aligned {
				t.Error("PlaceNested reports that it lined a block up")
			}
			across := func(n *layoutgraph.Node) float64 {
				if dir.IsHorizontal() {
					return n.Center().Y
				}
				return n.Center().X
			}
			if off := math.Abs(across(frame) - across(top)); off < 10 {
				t.Fatalf("top is only %v off the middle of its frame", off)
			}
			if off := math.Abs(across(below) - across(top)); off > 1 {
				t.Fatalf("below is %v off the middle of top, so it is not in the way", off)
			}
			if off := math.Abs(across(out) - across(top)); off < 10 {
				t.Errorf("out is %v off the middle of top: a connection that cannot run straight pulled it in line", off)
			}
		})
	}
}

// Lining up is for connections that reach a shape off the middle of its frame
// and could then run straight. Where there is none, the ranked placement stays
// as it is, even where it left a block off the middle of a shape it connects
// to, as hub, long across the flow, is off the middle of first. The one shape
// off the middle of its frame, second, connects across two ranks.
func TestPlaceNestedKeepsRankedPlacementWithNothingToLineUp(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Right, geo.Left, geo.Bottom, geo.Top} {
		t.Run(dir.ToString(), func(t *testing.T) {
			across := func(n *layoutgraph.Node) float64 {
				if dir.IsHorizontal() {
					return n.Center().Y
				}
				return n.Center().X
			}
			place := func(align bool) (map[string]*layoutgraph.Node, bool) {
				g, order, add := nestedTestGraph()
				g.IsRootHierarchy = true
				g.Directions[nil] = dir
				w, h := 60.0, 290.0
				if !dir.IsHorizontal() {
					w, h = h, w
				}
				frame := add(nil, 800, 800)
				nodes := map[string]*layoutgraph.Node{"frame": frame}
				nodes["first"], nodes["second"], nodes["third"] = add(frame, 60, 60), add(frame, 60, 60), add(frame, 60, 60)
				nodes["hub"] = add(nil, w, h)
				nodes["near"], nodes["far"] = add(nil, 60, 60), add(nil, 60, 60)
				for _, e := range [][2]string{{"first", "second"}, {"first", "third"}, {"first", "hub"}, {"second", "near"}, {"hub", "near"}, {"hub", "far"}} {
					connectFixedHierarchyTestEdge(g, nodes[e[0]], nodes[e[1]])
				}
				changed, aligned, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, align)
				if err != nil || !changed {
					t.Fatalf("changed %v, err %v", changed, err)
				}
				return nodes, aligned
			}
			ranked, _ := place(false)
			if off := math.Abs(across(ranked["hub"]) - across(ranked["first"])); off < 10 {
				t.Fatalf("hub is only %v off the middle of first, so there is nothing to keep", off)
			}
			if off := math.Abs(across(ranked["frame"]) - across(ranked["first"])); off > 0.5 {
				t.Fatalf("first is %v off the middle of its frame", off)
			}
			got, aligned := place(true)
			if aligned {
				t.Error("PlaceNested reports that it lined a block up")
			}
			for name, n := range ranked {
				if *got[name].TopLeft != *n.TopLeft {
					t.Errorf("%s is at %v, at %v in the ranked placement", name, *got[name].TopLeft, *n.TopLeft)
				}
			}
		})
	}
}

// A connection runs straight between the middles of its two shapes, once they
// line up, only between neighboring ranks, to no table column, and when
// nothing else in either block, loops and outside icons included, stands in
// its way, nor the label of the shape it connects, outside it or on its
// border, nor its outside icon.
func TestStraightBetweenMiddles(t *testing.T) {
	// A box as its start and length along the flow, then across it. The end
	// spans 40 to 100 across the flow, so its middle is at 70.
	type box struct{ flow, cross, length, breadth float64 }
	type other struct {
		box
		// across is the room for loops on the side of the shape that faces
		// the end's middle across the flow, along the room on its side that
		// faces the peer along the flow.
		across, along float64
		// label gives the shape an outside label, 60 by 60, and icon an
		// outside icon, on its side that faces the end's middle across the
		// flow.
		label, icon bool
		// inEnd puts the shape inside the end, and group puts the end
		// inside the shape.
		inEnd, group bool
	}
	for _, horizontal := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			// others are more shapes of the frame.
			others []other
			// before puts the peer before the frame along the flow.
			before bool
			// apart is the number of ranks between the two blocks.
			apart int
			// column ends the connection at a table column, at the
			// frame's end or at the peer's.
			column string
			// self connects the frame itself.
			self bool
			// own gives the connected shape an outside label, 40 by 20,
			// toward the peer, away from it, or beside the shape across
			// the flow, or one 10 by 10 toward the peer at a corner, clear
			// of the shape's middle, or a label on its border toward the
			// peer or away from it.
			own string
			// ownIcon gives the connected shape an outside icon toward the
			// peer, away from it, or beside the shape across the flow.
			ownIcon string
			want    bool
		}{
			{name: "clear", apart: 1, want: true},
			{name: "shape in the way", others: []other{{box: box{200, 50, 40, 60}}}, apart: 1},
			{name: "shape just clear", others: []other{{box: box{200, 81, 40, 60}}}, apart: 1, want: true},
			{name: "shape within the clearance", others: []other{{box: box{200, 79, 40, 60}}}, apart: 1},
			{name: "loops in the way", others: []other{{box: box{200, 120, 40, 60}, across: 60}}, apart: 1},
			{name: "label in the way", others: []other{{box: box{200, 120, 40, 60}, label: true}}, apart: 1},
			{name: "icon in the way", others: []other{{box: box{200, 120, 40, 60}, icon: true}}, apart: 1},
			{name: "shape behind the end", others: []other{{box: box{20, 50, 40, 60}}}, apart: 1, want: true},
			{name: "shape in the way of a peer before", others: []other{{box: box{20, 50, 40, 60}}}, before: true, apart: 1},
			{name: "group around the end", others: []other{{box: box{100, 20, 180, 200}, group: true}}, apart: 1, want: true},
			{name: "loops of a shape inside the end", others: []other{{box: box{130, 50, 20, 20}, along: 100, inEnd: true}}, apart: 1, want: true},
			{name: "the frame itself", others: []other{{box: box{200, 50, 40, 60}}}, apart: 1, self: true, want: true},
			{name: "ranks apart", apart: 2},
			{name: "table column inside", apart: 1, column: "frame"},
			{name: "table column outside", apart: 1, column: "peer"},
			{name: "own label toward the peer", apart: 1, own: "toward"},
			{name: "own label toward a peer before", before: true, apart: 1, own: "toward"},
			{name: "own label away from the peer", apart: 1, own: "away", want: true},
			{name: "own label beside", apart: 1, own: "beside", want: true},
			{name: "own label toward the peer off the middle", apart: 1, own: "corner", want: true},
			{name: "the frame's own label toward the peer", apart: 1, self: true, own: "toward"},
			{name: "own border label toward the peer", apart: 1, own: "border"},
			{name: "own border label toward a peer before", before: true, apart: 1, own: "border"},
			{name: "own border label away from the peer", apart: 1, own: "border away", want: true},
			{name: "own icon toward the peer", apart: 1, ownIcon: "toward"},
			{name: "own icon toward a peer before", before: true, apart: 1, ownIcon: "toward"},
			{name: "own icon away from the peer", apart: 1, ownIcon: "away", want: true},
			{name: "own icon beside", apart: 1, ownIcon: "beside", want: true},
		} {
			t.Run(fmt.Sprintf("horizontal=%t/%s", horizontal, tc.name), func(t *testing.T) {
				g, _, add := nestedTestGraph()
				place := func(n *layoutgraph.Node, b box) {
					n.TopLeft, n.Width, n.Height = geo.NewPoint(b.cross, b.flow), b.breadth, b.length
					if horizontal {
						n.TopLeft, n.Width, n.Height = geo.NewPoint(b.flow, b.cross), b.length, b.breadth
					}
				}
				frame := add(nil, 0, 0)
				place(frame, box{0, 0, 300, 400})
				parent := frame
				for _, o := range tc.others {
					if o.group {
						parent = add(frame, 0, 0)
						place(parent, o.box)
					}
				}
				end := add(parent, 0, 0)
				place(end, box{120, 40, 40, 60})
				for _, o := range tc.others {
					if o.group {
						continue
					}
					in := frame
					if o.inEnd {
						in = end
					}
					n := add(in, 0, 0)
					place(n, o.box)
					across, along := geo.Left, geo.Bottom
					if o.cross < 70 {
						across = geo.Right
					}
					if tc.before {
						along = geo.Top
					}
					if horizontal {
						across = map[geo.Orientation]geo.Orientation{geo.Left: geo.Top, geo.Right: geo.Bottom}[across]
						along = map[geo.Orientation]geo.Orientation{geo.Top: geo.Left, geo.Bottom: geo.Right}[along]
					}
					n.LoopOffsets = map[geo.Orientation]float64{across: o.across, along: o.along}
					position := label.OutsideLeftMiddle
					if horizontal {
						position = label.OutsideTopCenter
					}
					if o.label {
						n.Label = &layoutgraph.Label{Text: "lbl", Position: position, Width: 60, Height: 60}
					}
					if o.icon {
						n.Icon = &layoutgraph.Icon{Position: position}
						n.Icon.FixPosition()
					}
				}
				peer := add(nil, 0, 0)
				place(peer, box{400, 0, 60, 60})
				level := 2 + tc.apart
				if tc.before {
					place(peer, box{-200, 0, 60, 60})
					level = 2 - tc.apart
				}
				h := layoutgraph.NewHierarchy()
				block := func(n *layoutgraph.Node, level int) *compoundBlock {
					proxy := layoutgraph.NewNode(n.ID, n.Width, n.Height)
					proxy.TopLeft = geo.NewPoint(n.TopLeft.X, n.TopLeft.Y)
					proxy.Hierarchy = h
					h.Levels()[proxy] = level
					return &compoundBlock{original: n, proxy: proxy, members: append([]*layoutgraph.Node{n}, g.AllDescendantNodes(n, false)...)}
				}
				inner := end
				if tc.self {
					inner = frame
				}
				if tc.own != "" {
					// Below, above, to the right, and below at the right
					// corner in a vertical flow.
					toward, away, beside, corner := label.OutsideBottomCenter, label.OutsideTopCenter, label.OutsideRightMiddle, label.OutsideBottomRight
					border, borderAway := label.BorderBottomCenter, label.BorderTopCenter
					if horizontal {
						toward, away, beside, corner = label.OutsideRightMiddle, label.OutsideLeftMiddle, label.OutsideBottomCenter, label.OutsideRightBottom
						border, borderAway = label.BorderRightMiddle, label.BorderLeftMiddle
					}
					if tc.before {
						toward, away = away, toward
						border, borderAway = borderAway, border
					}
					position := map[string]label.Position{"toward": toward, "away": away, "beside": beside, "corner": corner, "border": border, "border away": borderAway}[tc.own]
					width, height := 40.0, 20.0
					if tc.own == "corner" {
						width, height = 10, 10
					}
					inner.Label = &layoutgraph.Label{Text: "lbl", Position: position, Width: width, Height: height}
				}
				if tc.ownIcon != "" {
					toward, away, beside := label.OutsideBottomCenter, label.OutsideTopCenter, label.OutsideRightMiddle
					if horizontal {
						toward, away, beside = label.OutsideRightMiddle, label.OutsideLeftMiddle, label.OutsideBottomCenter
					}
					if tc.before {
						toward, away = away, toward
					}
					inner.Icon = &layoutgraph.Icon{Position: map[string]label.Position{"toward": toward, "away": away, "beside": beside}[tc.ownIcon]}
					inner.Icon.FixPosition()
				}
				fb, pb := block(frame, 2), block(peer, level)
				e, edge := compoundInterface{from: fb, to: pb}, g.Connect(inner, peer)
				innerColumn, peerColumn := &edge.FromTableColumnIndex, &edge.ToTableColumnIndex
				if tc.before {
					e, edge = compoundInterface{from: pb, to: fb}, g.Connect(peer, inner)
					innerColumn, peerColumn = &edge.ToTableColumnIndex, &edge.FromTableColumnIndex
				}
				column := 0
				switch tc.column {
				case "frame":
					*innerColumn = &column
				case "peer":
					*peerColumn = &column
				}
				if got := straightBetweenMiddles(e, edge, horizontal); got != tc.want {
					t.Errorf("straightBetweenMiddles = %t, want %t", got, tc.want)
				}
			})
		}
	}
}

// In a vertical flow, the loose children of a frame go in rows under a group
// that is wider than tall, which keeps the frame compact. A connection between
// the group's bottom rank and a shape outside the frame would have to cross
// those rows, so then the loose children go beside the group.
func TestPlaceNestedKeepsLooseChildrenOffExits(t *testing.T) {
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Top} {
		for _, exit := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/exit=%t", dir.ToString(), exit), func(t *testing.T) {
				g, order, add := nestedTestGraph()
				g.IsRootHierarchy = true
				g.Directions[nil] = dir
				frame := add(nil, 800, 800)
				hub := add(frame, 60, 60)
				group := []*layoutgraph.Node{hub}
				for range 4 {
					leaf := add(frame, 60, 60)
					connectFixedHierarchyTestEdge(g, hub, leaf)
					group = append(group, leaf)
				}
				loose := []*layoutgraph.Node{add(frame, 60, 60), add(frame, 60, 60), add(frame, 60, 60)}
				outside := add(nil, 60, 60)
				switch {
				case !exit:
					connectFixedHierarchyTestEdge(g, frame, outside)
				case dir == geo.Bottom:
					// The leaves are the bottom rank of a downward flow.
					connectFixedHierarchyTestEdge(g, group[1], outside)
				default:
					// The hub is the bottom rank of an upward flow.
					connectFixedHierarchyTestEdge(g, outside, hub)
				}
				changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
				if err != nil || !changed {
					t.Fatalf("changed %v, err %v", changed, err)
				}
				right, bottom := math.Inf(-1), math.Inf(-1)
				for _, n := range group {
					right, bottom = max(right, n.TopLeft.X+n.Width), max(bottom, n.TopLeft.Y+n.Height)
				}
				for _, n := range loose {
					if exit && n.TopLeft.X < right {
						t.Errorf("loose child %d at %v is not beside the group, which ends at x=%v", n.ID, *n.TopLeft, right)
					}
					if !exit && n.TopLeft.Y < bottom {
						t.Errorf("loose child %d at %v is not under the group, which ends at y=%v", n.ID, *n.TopLeft, bottom)
					}
				}
			})
		}
	}
}

func TestStaggeredFanAdmission(t *testing.T) {
	for _, incoming := range []bool{false, true} {
		g, _, add := nestedTestGraph()
		hub := add(nil, 60, 60)
		var last *layoutgraph.Node
		for i := range 3 {
			frame := add(nil, 300, 200)
			last = add(frame, 50, 40)
			frame.TopLeft.X = float64(i) * 340
			last.TopLeft.X = frame.TopLeft.X + 125
			if incoming {
				connectFixedHierarchyTestEdge(g, last, hub)
			} else {
				connectFixedHierarchyTestEdge(g, hub, last)
			}
		}
		if HasStaggeredFan(g) {
			t.Fatal("already aligned frames should not trigger a trial")
		}
		last.Container.TopLeft.Y += 125
		last.TopLeft.Y += 125
		if !HasStaggeredFan(g) {
			t.Fatalf("matching staggered frames missed (incoming=%v)", incoming)
		}
		g.Directions[nil] = geo.Right
		if HasStaggeredFan(g) {
			t.Fatal("explicit flow must retain its own trial selection")
		}
		delete(g.Directions, nil)
		last.TopLeft.X += 30
		last.Container.Width++
		last.Container.Height += 20
		if !HasStaggeredFan(g) {
			t.Fatal("placement and text dimensions should not disqualify matching branches")
		}
		connectFixedHierarchyTestEdge(g, last.Container, g.Containers[nil][1])
		if HasStaggeredFan(g) {
			t.Fatal("connected arms are not independent")
		}
	}
}

func TestPlaceNestedKeepsOrthogonalFrame(t *testing.T) {
	g, order, add := nestedTestGraph()
	g.IsRootHierarchy = true
	g.Directions[nil] = geo.Bottom
	frame := add(nil, 400, 200)
	frame.ForceOrthogonal = true
	a, b := add(frame, 60, 60), add(frame, 60, 60)
	a.TopLeft, b.TopLeft = geo.NewPoint(60, 80), geo.NewPoint(280, 80)
	end := add(nil, 60, 60)
	connectFixedHierarchyTestEdge(g, a, b)
	connectFixedHierarchyTestEdge(g, b, end)

	changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if frame.Hierarchy == nil || frame.TopLeft.Y+frame.Height > end.TopLeft.Y {
		t.Fatal("outer scope did not rank the orthogonal frame")
	}
	if a.Hierarchy != nil || b.Hierarchy != nil || b.TopLeft.X-a.TopLeft.X != 220 || a.TopLeft.Y != b.TopLeft.Y {
		t.Fatal("outer rank changed the orthogonal interior")
	}
}
