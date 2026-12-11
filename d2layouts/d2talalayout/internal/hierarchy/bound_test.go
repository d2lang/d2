package hierarchy

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// writeKeyword marks scope, the diagram when nil, the way the adapter marks a
// scope whose source writes shape: hierarchy.
func writeKeyword(g *layoutgraph.Graph, scope *layoutgraph.Node) {
	if scope == nil {
		g.IsRootHierarchy, g.RootHierarchyKeyword = true, true
		return
	}
	scope.ForceHierarchy, scope.HierarchyKeyword = true, true
}

// boundTestGraph returns a diagram with the keyword whose two frames each hold
// a connection, with a connection from the first frame's shape to the
// second's: the ranking of single shapes leaves such a scope unranked.
func boundTestGraph() (g *layoutgraph.Graph, frames [2]*layoutgraph.Node, shapes [4]*layoutgraph.Node) {
	g, _, add := nestedTestGraph()
	writeKeyword(g, nil)
	for i := range frames {
		frames[i] = add(nil, 200, 200)
		shapes[2*i], shapes[2*i+1] = add(frames[i], 40, 40), add(frames[i], 40, 40)
		connectFixedHierarchyTestEdge(g, shapes[2*i], shapes[2*i+1])
	}
	connectFixedHierarchyTestEdge(g, shapes[1], shapes[2])
	return g, frames, shapes
}

// Each condition of BoundScopes, taken away on its own, leaves the scope out.
func TestBoundScopesConditions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bound bool
		edit  func(g *layoutgraph.Graph, frames [2]*layoutgraph.Node, shapes [4]*layoutgraph.Node)
	}{
		{"keyword and frames with connections", true, nil},
		{"no keyword", false, func(g *layoutgraph.Graph, _ [2]*layoutgraph.Node, _ [4]*layoutgraph.Node) {
			g.IsRootHierarchy, g.RootHierarchyKeyword = false, false
		}},
		{"no connection between children", false, func(g *layoutgraph.Graph, _ [2]*layoutgraph.Node, shapes [4]*layoutgraph.Node) {
			for _, e := range g.Edges {
				if e.From == shapes[1] {
					g.Disconnect(e)
					break
				}
			}
		}},
		{"connected part without a container", false, func(g *layoutgraph.Graph, _ [2]*layoutgraph.Node, _ [4]*layoutgraph.Node) {
			for _, e := range g.Edges {
				if e.To.Container != e.From.Container {
					g.Disconnect(e)
					break
				}
			}
			a, b := layoutgraph.NewNode(90, 40, 40), layoutgraph.NewNode(91, 40, 40)
			a.TopLeft, b.TopLeft = geo.NewPoint(0, 0), geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, a)
			g.AddNewNodeToContainer(nil, b)
			connectFixedHierarchyTestEdge(g, a, b)
		}},
		{"part held by one hierarchy", false, func(_ *layoutgraph.Graph, frames [2]*layoutgraph.Node, _ [4]*layoutgraph.Node) {
			h := layoutgraph.NewHierarchy()
			for i, f := range frames {
				f.Hierarchy = h
				h.Levels()[f] = i
			}
		}},
		{"pinned shape inside", false, func(_ *layoutgraph.Graph, _ [2]*layoutgraph.Node, shapes [4]*layoutgraph.Node) {
			shapes[3].FixedTopLeft = geo.NewPoint(0, 0)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, frames, shapes := boundTestGraph()
			if tc.edit != nil {
				tc.edit(g, frames, shapes)
			}
			if got := BoundScopes(g)[nil]; got != tc.bound {
				t.Fatalf("diagram bound %v, want %v", got, tc.bound)
			}
		})
	}
}

// A pinned shape keeps only the scopes around it out: a container with the
// keyword beside it is still ranked.
func TestBoundScopesLeaveOutOnlyScopesAroundPins(t *testing.T) {
	g, _, add := nestedTestGraph()
	writeKeyword(g, nil)
	ranked := add(nil, 400, 400)
	writeKeyword(g, ranked)
	var inner [2][2]*layoutgraph.Node
	for i := range inner {
		frame := add(ranked, 120, 120)
		inner[i][0], inner[i][1] = add(frame, 40, 40), add(frame, 40, 40)
		connectFixedHierarchyTestEdge(g, inner[i][0], inner[i][1])
	}
	connectFixedHierarchyTestEdge(g, inner[0][1], inner[1][0])
	held := add(nil, 200, 200)
	pin, spot := add(held, 40, 40), add(held, 40, 40)
	pin.FixedTopLeft = geo.NewPoint(0, 0)
	connectFixedHierarchyTestEdge(g, inner[1][1], spot)
	connectFixedHierarchyTestEdge(g, ranked, held)
	bound := BoundScopes(g)
	if bound[nil] || !bound[ranked] || len(bound) != 1 {
		t.Fatalf("bound scopes %v, want only the container beside the pin", bound)
	}
}

// The ranks hold the connections of a scope with the keyword that PlaceBound
// lays out again inside a bound one, in that scope's own direction, and not
// those of a container it keeps as it is or of a scope behind one.
func TestBoundRanksCoverScopesLaidOutAgain(t *testing.T) {
	g, frames, shapes := boundTestGraph()
	writeKeyword(g, frames[0])
	g.Directions[frames[0]] = geo.Right
	add := func(parent *layoutgraph.Node, id layoutgraph.EntityID) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, 40, 40)
		n.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(parent, n)
		return n
	}
	behind := add(frames[1], 60)
	writeKeyword(g, behind)
	a, b := add(behind, 61), add(behind, 62)
	connectFixedHierarchyTestEdge(g, a, b)
	if bound := BoundScopes(g); !bound[nil] || len(bound) != 1 {
		t.Fatalf("bound scopes %v, want the diagram only", bound)
	}

	ranks := BoundRanks(g)
	if ranks == nil {
		t.Fatal("no ranks")
	}
	got := make(map[[2]layoutgraph.EntityID]geo.Orientation)
	for _, p := range ranks.pairs {
		got[[2]layoutgraph.EntityID{p.from, p.to}] = p.dir
	}
	for _, want := range []struct {
		from, to *layoutgraph.Node
		dir      geo.Orientation
	}{
		{shapes[0], shapes[1], geo.Right},
		{shapes[1], shapes[2], geo.Bottom},
	} {
		key := [2]layoutgraph.EntityID{want.from.ID, want.to.ID}
		if dir, ok := got[key]; !ok || dir != want.dir {
			t.Errorf("%d -> %d ranked %v (%v), want %v", want.from.ID, want.to.ID, ok, dir, want.dir)
		}
		delete(got, key)
	}
	if len(got) > 0 {
		t.Errorf("also ranked %v", got)
	}
}

// BoundRanks takes the one-way connections of a bound scope between its
// children, except those whose children lie on a cycle, and ranks a
// connection written backwards from its head.
func TestBoundRanksSkipCycles(t *testing.T) {
	g, frames, shapes := boundTestGraph()
	third := layoutgraph.NewNode(50, 40, 40)
	third.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, third)
	// shapes[1] -> shapes[2] and this one form a cycle of the two frames.
	connectFixedHierarchyTestEdge(g, shapes[3], shapes[0])
	back := g.Connect(third, shapes[3])
	back.SourceArrowhead = layoutgraph.TriangleArrowhead
	ranks := BoundRanks(g)
	if ranks == nil || len(ranks.pairs) != 1 {
		t.Fatalf("ranks %v, want only the connection to the third block", ranks)
	}
	if p := ranks.pairs[0]; p.from != shapes[3].ID || p.to != third.ID || p.fromBlock != frames[1].ID || p.dir != geo.Bottom {
		t.Fatalf("ranked %+v", p)
	}
	// Drawn above the frame, it runs backward; below, forward.
	frames[1].TopLeft = geo.NewPoint(0, 100)
	shapes[3].TopLeft = geo.NewPoint(20, 200)
	third.TopLeft = geo.NewPoint(0, 0)
	if n := ranks.Backward(g); n != 1 {
		t.Fatalf("%d backward, want 1", n)
	}
	third.TopLeft = geo.NewPoint(0, 400)
	if n := ranks.Backward(g); n != 0 {
		t.Fatalf("%d backward, want 0", n)
	}
}

// makeRoom moves the steps of a run as one shape, from where the run starts:
// a run below a grown child that reaches past its old right side moves down
// whole, rather than losing the steps that start right of that side. So does
// a run inside a frame that reaches past that side, and the frame keeps its
// width, as the run inside it does not move right.
func TestMakeRoomMovesStepRunsWhole(t *testing.T) {
	for _, tc := range []struct {
		name   string
		framed bool
	}{{"run", false}, {"run in a frame", true}} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, add := nestedTestGraph()
			child := add(nil, 100, 100)
			var frame *layoutgraph.Node
			if tc.framed {
				frame = add(nil, 260, 80)
				frame.TopLeft = geo.NewPoint(40, 180)
			}
			var steps []*layoutgraph.Node
			run := &layoutgraph.Sequence{Vessel: layoutgraph.NewNode(99, 0, 0), Graph: g}
			x := 60.0
			for range 3 {
				step := add(frame, 60, 40)
				step.TopLeft = geo.NewPoint(x, 200)
				x += layoutgraph.SequenceAdvance(step.Width)
				step.Sequence = run
				steps = append(steps, step)
			}
			run.Nodes = steps
			if steps[2].TopLeft.X < 100 {
				t.Fatalf("the last step starts at %v, left of the child's side", steps[2].TopLeft.X)
			}
			child.Width, child.Height = 160, 140
			p := nestedPlacement{g: g}
			if !p.makeRoom(nil, child, 100, 100) {
				t.Fatal("makeRoom failed")
			}
			x = 60
			for i, step := range steps {
				if math.Abs(step.TopLeft.X-x) > 0.5 || step.TopLeft.Y != 240 {
					t.Errorf("step %d at %v, want (%v, 240)", i, *step.TopLeft, x)
				}
				x += layoutgraph.SequenceAdvance(step.Width)
			}
			if tc.framed && (*frame.TopLeft != geo.Point{X: 40, Y: 220} || frame.Width != 260) {
				t.Errorf("the frame at %v is %v wide, want (40, 220) and 260", *frame.TopLeft, frame.Width)
			}
		})
	}
}

// makeRoom grows a frame by as much as the child inside it grew, once.
func TestMakeRoomGrowsTheFrameOnce(t *testing.T) {
	g, _, add := nestedTestGraph()
	frame := add(nil, 400, 300)
	child := add(frame, 200, 200)
	child.TopLeft = geo.NewPoint(20, 20)
	under := add(frame, 100, 40)
	under.TopLeft = geo.NewPoint(20, 240)
	child.Width, child.Height = 260, 300
	p := nestedPlacement{g: g}
	if !p.makeRoom(frame, child, 200, 200) {
		t.Fatal("makeRoom failed")
	}
	if frame.Width != 460 || frame.Height != 400 {
		t.Errorf("the frame is %vx%v, want 460x400", frame.Width, frame.Height)
	}
	if under.TopLeft.Y != 340 {
		t.Errorf("the shape under the child at %v, want y 340", *under.TopLeft)
	}
}

// makeRoom moves shapes only along an axis the child grew along, so a shape
// with a fixed position beside a child that grew down does not stop it.
func TestMakeRoomLeavesPinnedShapesOffItsAxis(t *testing.T) {
	g, _, add := nestedTestGraph()
	child := add(nil, 200, 200)
	beside := add(nil, 100, 100)
	beside.TopLeft = geo.NewPoint(300, 0)
	beside.FixedTopLeft = geo.NewPoint(300, 0)
	under := add(nil, 100, 40)
	under.TopLeft = geo.NewPoint(0, 260)
	child.Height = 300
	p := nestedPlacement{g: g}
	if !p.makeRoom(nil, child, 200, 200) {
		t.Fatal("makeRoom failed for a pinned shape beside the child")
	}
	if under.TopLeft.Y != 360 || *beside.TopLeft != *geo.NewPoint(300, 0) {
		t.Errorf("the shape under the child at %v and the pinned one at %v, want y 360 and (300, 0)", *under.TopLeft, *beside.TopLeft)
	}
}

// makeRoom gives back the room that a child no longer takes after it shrank:
// what lies past its old box moves back toward it, as far as keeps it clear of
// the shapes that stay and keeps its connections running the way they ran, and
// a container that reaches across ends as far past its shapes as it did.
func TestMakeRoomGivesBackRoom(t *testing.T) {
	setup := func() (*nestedPlacement, *layoutgraph.Node, func(*layoutgraph.Node, float64, float64, float64, float64) *layoutgraph.Node) {
		g, _, add := nestedTestGraph()
		at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
			n := add(parent, w, h)
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		child := at(nil, 0, 0, 300, 400)
		at(child, 20, 20, 100, 50)
		return &nestedPlacement{g: g}, child, at
	}
	want := func(t *testing.T, name string, n *layoutgraph.Node, x, y float64) {
		t.Helper()
		if math.Abs(n.TopLeft.X-x) > 0.5 || math.Abs(n.TopLeft.Y-y) > 0.5 {
			t.Errorf("%s at %v, want (%v, %v)", name, *n.TopLeft, x, y)
		}
	}
	t.Run("below", func(t *testing.T) {
		p, child, at := setup()
		under := at(nil, 50, 460, 100, 50)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the shape under the child", under, 50, 310)
	})
	t.Run("right", func(t *testing.T) {
		p, child, at := setup()
		beside := at(nil, 360, 50, 100, 50)
		child.Width = 150
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the shape beside the child", beside, 210, 50)
	})
	t.Run("close under the child", func(t *testing.T) {
		p, child, at := setup()
		under := at(nil, 50, 430, 100, 50)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the shape under the child", under, 50, 310)
	})
	t.Run("a shape with a fixed position", func(t *testing.T) {
		p, child, at := setup()
		pinned := at(nil, 50, 460, 100, 50)
		pinned.FixedTopLeft = geo.NewPoint(50, 460)
		other := at(nil, 200, 500, 50, 50)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the pinned shape", pinned, 50, 460)
		want(t, "the other shape under the child", other, 200, 500)
	})
	t.Run("a shape that stays in the way", func(t *testing.T) {
		p, child, at := setup()
		under := at(nil, 50, 460, 100, 50)
		at(nil, 400, 0, 100, 600)
		blocked := at(nil, 420, 660, 60, 40)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the shape under the child", under, 50, 460)
		want(t, "the shape under the tall one", blocked, 420, 660)
	})
	t.Run("a connection that would turn", func(t *testing.T) {
		p, child, at := setup()
		under := at(nil, 50, 560, 100, 50)
		tail := at(nil, 600, 380, 80, 40)
		connectFixedHierarchyTestEdge(p.g, tail, under)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the head of the connection", under, 50, 480)
	})
	t.Run("a label outside the child", func(t *testing.T) {
		p, child, at := setup()
		child.Label = &layoutgraph.Label{Position: label.OutsideBottomCenter, Width: 80, Height: 30}
		under := at(nil, 50, 460, 100, 50)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		if under.TopLeft.Y >= 460 || under.TopLeft.Y < 250+30+60 {
			t.Errorf("the shape under the child at y %v, want it moved up and clear of the child's label", under.TopLeft.Y)
		}
	})
	t.Run("a labelled connection", func(t *testing.T) {
		p, child, at := setup()
		under := at(nil, 50, 560, 100, 50)
		tail := at(nil, 600, 380, 80, 40)
		e := p.g.Connect(tail, under)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Label = &layoutgraph.Label{Width: 60, Height: 40}
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the head of the connection", under, 50, 520)
	})
	t.Run("a frame's own label", func(t *testing.T) {
		p, _, at := setup()
		frame := at(nil, 1000, 0, 340, 460)
		frame.Label = &layoutgraph.Label{Position: label.InsideTopCenter, Width: 260, Height: 20}
		child := at(frame, 1020, 40, 300, 400)
		at(child, 1040, 60, 60, 50)
		child.Width = 100
		if !p.makeRoom(frame, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		if want := 260 + 2*float64(label.PADDING); frame.Width != want {
			t.Errorf("the frame is %v wide, want %v to hold its label", frame.Width, want)
		}
	})
	t.Run("a written size", func(t *testing.T) {
		p, _, at := setup()
		frame := at(nil, 1000, 0, 340, 460)
		written := 420.0
		frame.DesiredHeight = &written
		child := at(frame, 1020, 20, 300, 400)
		at(child, 1040, 40, 100, 50)
		child.Height = 250
		if !p.makeRoom(frame, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		if frame.Height != written {
			t.Errorf("the frame is %v tall, want the %v written on it", frame.Height, written)
		}
	})
	t.Run("a frame round the child", func(t *testing.T) {
		p, _, at := setup()
		frame := at(nil, 1000, 0, 340, 460)
		child := at(frame, 1020, 20, 300, 400)
		at(child, 1040, 40, 100, 50)
		child.Height = 250
		if !p.makeRoom(frame, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		if frame.Height != 310 {
			t.Errorf("the frame is %v tall, want 310", frame.Height)
		}
	})
	t.Run("a container that starts just above the line", func(t *testing.T) {
		p, child, at := setup()
		frame := at(nil, 400, 380, 200, 220)
		inside := at(frame, 420, 440, 100, 50)
		child.Height = 250
		if !p.makeRoom(nil, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the frame", frame, 400, 380)
		if inside.TopLeft.Y < frame.TopLeft.Y+60 {
			t.Errorf("the shape in the frame at y %v, nearer the frame's top at %v than before", inside.TopLeft.Y, frame.TopLeft.Y)
		}
	})
	t.Run("containers", func(t *testing.T) {
		p, _, at := setup()
		frame := at(nil, 1000, 0, 700, 600)
		child := at(frame, 1020, 20, 300, 400)
		at(child, 1040, 40, 100, 50)
		under := at(frame, 1040, 480, 100, 50)
		tall := at(frame, 1400, 20, 200, 520)
		top := at(tall, 1420, 40, 60, 40)
		low := at(tall, 1420, 460, 60, 40)
		child.Height = 250
		if !p.makeRoom(frame, child, 300, 400) {
			t.Fatal("makeRoom failed")
		}
		want(t, "the shape under the child", under, 1040, 330)
		want(t, "the low shape in the tall container", low, 1420, 310)
		want(t, "the top shape in the tall container", top, 1420, 40)
		if tall.Height != 370 {
			t.Errorf("the tall container is %v tall, want 370", tall.Height)
		}
		if frame.Height != 450 {
			t.Errorf("the frame is %v tall, want 450", frame.Height)
		}
	})
}

// settle puts a scope it laid out again back at its top left corner before it
// makes room for any scope: an upper scope that grows pushes the scope below
// it down, and that one keeps the place it was pushed to.
func TestSettleKeepsWhereRoomWasMade(t *testing.T) {
	g, order, add := nestedTestGraph()
	// A frame with the keyword ranks a container above the shape it leads
	// to, so it comes out taller than the 100 it starts at.
	scope := func(y float64) *layoutgraph.Node {
		frame := add(nil, 120, 100)
		frame.TopLeft = geo.NewPoint(0, y)
		writeKeyword(g, frame)
		inner := add(frame, 100, 80)
		inner.TopLeft = geo.NewPoint(10, y+10)
		first, second := add(inner, 40, 20), add(inner, 40, 20)
		first.TopLeft, second.TopLeft = geo.NewPoint(20, y+20), geo.NewPoint(20, y+50)
		connectFixedHierarchyTestEdge(g, first, second)
		last := add(frame, 60, 40)
		last.TopLeft = geo.NewPoint(10, y+10)
		connectFixedHierarchyTestEdge(g, second, last)
		return frame
	}
	upper, lower := scope(0), scope(150)
	if bound := BoundScopes(g); !bound[upper] || !bound[lower] || bound[nil] {
		t.Fatalf("bound scopes %v, want the two frames", bound)
	}
	changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if upper.Height <= 150 {
		t.Fatalf("the upper scope is %v tall, so it did not grow past the lower one", upper.Height)
	}
	if gap := lower.TopLeft.Y - (upper.TopLeft.Y + upper.Height); math.Abs(gap-50) > 0.5 {
		t.Errorf("the lower scope starts %v below the upper one, want 50 as before", gap)
	}
}

// Two scopes with the keyword in a container without it, one above the other,
// each with a frame that leads to a shape. The container makes room for each
// scope as it is ranked, one at a time: it ends as far past them as it did,
// and neither scope's change in size stretches the other's inside or counts
// as the other's own.
func TestSettleMakesRoomForEachScopeOnItsOwn(t *testing.T) {
	stack := func(dir geo.Orientation, width float64) (g *layoutgraph.Graph, order map[layoutgraph.EntityID]int, box *layoutgraph.Node, scopes, frames [2]*layoutgraph.Node) {
		g, order, add := nestedTestGraph()
		at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
			n := add(parent, w, h)
			n.TopLeft = geo.NewPoint(x, y)
			return n
		}
		box = at(nil, 0, 0, width+60, 690)
		for i := range scopes {
			y := 30 + float64(i)*330
			scope := at(box, 30, y, width, 300)
			writeKeyword(g, scope)
			if dir != geo.NONE {
				g.Directions[scope] = dir
			}
			frame := at(scope, 40, y+40, 120, 100)
			a, b := at(frame, 50, y+50, 40, 30), at(frame, 50, y+100, 40, 30)
			connectFixedHierarchyTestEdge(g, a, b)
			last := at(scope, 40, y+180, 60, 40)
			connectFixedHierarchyTestEdge(g, b, last)
			scopes[i], frames[i] = scope, frame
		}
		return g, order, box, scopes, frames
	}
	place := func(t *testing.T, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int, scopes [2]*layoutgraph.Node) {
		t.Helper()
		if bound := BoundScopes(g); len(bound) != 2 || !bound[scopes[0]] || !bound[scopes[1]] {
			t.Fatalf("bound scopes %v, want the two scopes", bound)
		}
		changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
		if err != nil || !changed {
			t.Fatalf("changed %v, err %v", changed, err)
		}
	}
	holds := func(t *testing.T, box *layoutgraph.Node, scopes [2]*layoutgraph.Node) {
		t.Helper()
		right, bottom := 0.0, 0.0
		for i, s := range scopes {
			if s.TopLeft.X < box.TopLeft.X || s.TopLeft.Y < box.TopLeft.Y ||
				s.TopLeft.X+s.Width > box.TopLeft.X+box.Width+0.5 || s.TopLeft.Y+s.Height > box.TopLeft.Y+box.Height+0.5 {
				t.Errorf("scope %d at %v, %vx%v, reaches out of the container at %v, %vx%v",
					i, *s.TopLeft, s.Width, s.Height, *box.TopLeft, box.Width, box.Height)
			}
			right, bottom = max(right, s.TopLeft.X+s.Width), max(bottom, s.TopLeft.Y+s.Height)
		}
		if pad := box.TopLeft.X + box.Width - right; math.Abs(pad-30) > 0.5 {
			t.Errorf("the container ends %v past its scopes, want 30 as before", pad)
		}
		if pad := box.TopLeft.Y + box.Height - bottom; math.Abs(pad-30) > 0.5 {
			t.Errorf("the container ends %v below its scopes, want 30 as before", pad)
		}
	}
	// Ranked down, the wide scopes shrink across the axis they are stacked
	// on.
	t.Run("shrink", func(t *testing.T) {
		g, order, box, scopes, _ := stack(geo.NONE, 600)
		place(t, g, order, scopes)
		if scopes[0].Width >= 600 || scopes[1].Width >= 600 {
			t.Fatalf("the scopes are %v and %v wide, so they did not shrink", scopes[0].Width, scopes[1].Width)
		}
		holds(t, box, scopes)
	})
	// Ranked right, the narrow scopes grow along it.
	t.Run("grow", func(t *testing.T) {
		g, order, box, scopes, frames := stack(geo.Right, 150)
		place(t, g, order, scopes)
		if scopes[0].Width <= 150 || scopes[1].Width <= 150 {
			t.Fatalf("the scopes are %v and %v wide, so they did not grow", scopes[0].Width, scopes[1].Width)
		}
		for i, f := range frames {
			if f.Width != 120 || f.Height != 100 {
				t.Errorf("frame %d is %vx%v, want 120x100 as it was", i, f.Width, f.Height)
			}
		}
		if scopes[0].Width != scopes[1].Width {
			t.Errorf("the scopes are %v and %v wide, want the same", scopes[0].Width, scopes[1].Width)
		}
		holds(t, box, scopes)
	})
}

// A scope with the keyword inside a circle, with a shape far to its right,
// grows across and shrinks along when it is ranked. The circle is fitted
// round its content again, which moves the scope down with the rest of it,
// further than the scope was tall: the room given back below the scope is
// measured from where the scope is now, so the scope keeps its inside, and
// the far shape, which stood level with the scope's top, still does.
func TestMakeRoomFollowsTheScopeTheCircleMoved(t *testing.T) {
	g, order, add := nestedTestGraph()
	at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := add(parent, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	round := at(nil, 0, 0, 2000, 400)
	round.SetShape(shape.CIRCLE_TYPE)
	scope := at(round, 30, 50, 150, 300)
	writeKeyword(g, scope)
	g.Directions[scope] = geo.Right
	frame := at(scope, 40, 90, 120, 100)
	a, b := at(frame, 50, 100, 40, 30), at(frame, 50, 150, 40, 30)
	connectFixedHierarchyTestEdge(g, a, b)
	last := at(scope, 40, 230, 60, 40)
	connectFixedHierarchyTestEdge(g, b, last)
	far := at(round, 1800, 50, 60, 40)
	if bound := BoundScopes(g); len(bound) != 1 || !bound[scope] {
		t.Fatalf("bound scopes %v, want the scope", bound)
	}
	top := scope.TopLeft.Y
	changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if scope.Width <= 150 || scope.Height >= 300 {
		t.Fatalf("the scope is %vx%v, so it did not grow across and shrink along", scope.Width, scope.Height)
	}
	if scope.TopLeft.Y-top < 300 {
		t.Fatalf("the circle moved the scope down by %v, want more than it was tall", scope.TopLeft.Y-top)
	}
	if math.Abs(far.TopLeft.Y-scope.TopLeft.Y) > 1 {
		t.Errorf("the far shape starts at y %v and the scope at %v, want them level", far.TopLeft.Y, scope.TopLeft.Y)
	}
	for _, n := range []*layoutgraph.Node{frame, a, b, last} {
		c := n.Container
		if n.TopLeft.X < c.TopLeft.X-1 || n.TopLeft.Y < c.TopLeft.Y-1 ||
			n.TopLeft.X+n.Width > c.TopLeft.X+c.Width+1 || n.TopLeft.Y+n.Height > c.TopLeft.Y+c.Height+1 {
			t.Errorf("shape %d at %v, %vx%v, reaches out of %d at %v, %vx%v",
				n.ID, *n.TopLeft, n.Width, n.Height, c.ID, *c.TopLeft, c.Width, c.Height)
		}
	}
}

// A scope with the keyword that grows down beside a taller shape takes the
// room that is already there: the container round it ends as far below its
// shapes as before, rather than growing by what the scope gained. The taller
// shape is a single shape, or another container round a scope with the
// keyword, which is settled on its own and kept tall by a shape beside that
// scope.
func TestMakeRoomTakesTheRoomBesideATallerShape(t *testing.T) {
	for _, tc := range []struct {
		name string
		unit bool
	}{{"a single shape", false}, {"a container round a scope", true}} {
		unit := tc.unit
		t.Run(tc.name, func(t *testing.T) {
			g, order, add := nestedTestGraph()
			at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := add(parent, w, h)
				n.TopLeft = geo.NewPoint(x, y)
				return n
			}
			box := at(nil, 0, 0, 800, 900)
			scope := at(box, 40, 40, 160, 110)
			writeKeyword(g, scope)
			frame := at(scope, 50, 50, 130, 70)
			a, b := at(frame, 60, 70, 40, 30), at(frame, 120, 70, 40, 30)
			connectFixedHierarchyTestEdge(g, a, b)
			last := at(scope, 50, 125, 60, 20)
			connectFixedHierarchyTestEdge(g, b, last)
			if unit {
				tall := at(box, 480, 40, 280, 820)
				at(tall, 490, 50, 60, 800)
				inner := at(tall, 570, 50, 180, 220)
				writeKeyword(g, inner)
				pair := at(inner, 580, 60, 120, 100)
				c, d := at(pair, 590, 70, 40, 30), at(pair, 590, 120, 40, 30)
				connectFixedHierarchyTestEdge(g, c, d)
				e := at(inner, 580, 200, 60, 40)
				connectFixedHierarchyTestEdge(g, d, e)
			} else {
				at(box, 480, 40, 80, 820)
			}
			below := func() float64 {
				low := math.Inf(-1)
				for _, n := range g.Containers[box] {
					low = max(low, n.TopLeft.Y+n.Height)
				}
				return box.TopLeft.Y + box.Height - low
			}
			before := below()
			changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			if scope.Height <= 110 || scope.TopLeft.Y+scope.Height > 860 {
				t.Fatalf("the scope is %vx%v at %v: it did not grow down, or grew past the taller shape", scope.Width, scope.Height, *scope.TopLeft)
			}
			if after := below(); math.Abs(after-before) > 1 {
				t.Errorf("the box ends %v below its shapes, %v before; it is %vx%v", after, before, box.Width, box.Height)
			}
		})
	}
}

// A scope with the keyword that shrinks across gives back room to the shapes
// that start past it, here one in a container below it. That shape stands
// under the label of the shape before it, so their margins overlap already:
// it comes no nearer, rather than slide under the label onto that shape.
func TestCloseUpKeepsOverlappingMarginsApart(t *testing.T) {
	g, order, add := nestedTestGraph()
	at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := add(parent, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	scope := at(nil, 30, 30, 600, 300)
	writeKeyword(g, scope)
	frame := at(scope, 70, 70, 120, 100)
	a, b := at(frame, 80, 80, 40, 30), at(frame, 80, 130, 40, 30)
	connectFixedHierarchyTestEdge(g, a, b)
	last := at(scope, 70, 210, 60, 40)
	connectFixedHierarchyTestEdge(g, b, last)
	box := at(nil, 30, 400, 800, 150)
	tag := at(box, 330, 450, 100, 40)
	tag.Label = &layoutgraph.Label{Text: "t", Position: label.OutsideRightMiddle, Width: 250, Height: 20}
	next := at(box, 640, 450, 60, 40)
	if bound := BoundScopes(g); len(bound) != 1 || !bound[scope] {
		t.Fatalf("bound scopes %v, want the scope", bound)
	}
	changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if scope.Width > 600-210 {
		t.Fatalf("the scope is %v wide, so it did not shrink enough to reach the label", scope.Width)
	}
	if next.TopLeft.X < 640 {
		t.Errorf("the shape under the label moved from 640 to %v; the shape the label belongs to ends at %v",
			next.TopLeft.X, tag.TopLeft.X+tag.Width)
	}
}

// The placement ranks a run of steps as one block, so connections that lead
// out of the run and back into it lie on a cycle, as they would through any
// other block: BoundRanks leaves them out, and the placement draws the rest of
// the scope's connections forward.
func TestBoundRanksTakeARunAsOneBlock(t *testing.T) {
	g, order, add := nestedTestGraph()
	writeKeyword(g, nil)
	at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := add(parent, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	box := at(nil, 0, 0, 200, 200)
	a, b := at(box, 30, 50, 40, 30), at(box, 30, 120, 40, 30)
	connectFixedHierarchyTestEdge(g, a, b)
	s1 := at(nil, 300, 0, 100, 60)
	s2 := at(nil, 300+layoutgraph.SequenceAdvance(100), 0, 100, 60)
	vessel := layoutgraph.NewNode(1000, 0, 0)
	run := &layoutgraph.Sequence{Vessel: vessel, Graph: g}
	for _, step := range []*layoutgraph.Node{s1, s2} {
		step.SetShape(shape.STEP_TYPE)
		step.Sequence = run
		run.Nodes = append(run.Nodes, step)
	}
	g.Sequences[vessel] = run
	loop := at(nil, 600, 0, 60, 40)
	connectFixedHierarchyTestEdge(g, b, s1)
	connectFixedHierarchyTestEdge(g, s2, loop)
	connectFixedHierarchyTestEdge(g, loop, s1)
	ranks := BoundRanks(g)
	if ranks == nil {
		t.Fatal("no bound scope")
	}
	type pair struct{ from, to layoutgraph.EntityID }
	var got []pair
	for _, p := range ranks.pairs {
		got = append(got, pair{p.from, p.to})
	}
	if want := []pair{{b.ID, s1.ID}}; !slices.Equal(got, want) {
		t.Errorf("ranked %v, want only %v: the two through the run lie on a cycle", got, want)
	}
	changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if back := ranks.Backward(g); back != 0 {
		t.Errorf("%d ranked connections run backward after the placement", back)
	}
}

// Blocks in one rank that score the same either way round keep the order the
// source writes them in, and a run of steps, which ranks as one block, is
// written where its first step is. Here a shape and a run as wide as it hang
// off the same shape at the far left of a frame, so either order of the two
// scores the same, and the shape, written before the steps, comes first.
func TestBoundRunTakesThePlaceOfItsFirstStep(t *testing.T) {
	g, order, add := nestedTestGraph()
	writeKeyword(g, nil)
	at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := add(parent, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	frame := at(nil, 0, 0, 1000, 200)
	a, b := at(frame, 30, 30, 40, 30), at(frame, 30, 120, 40, 30)
	connectFixedHierarchyTestEdge(g, a, b)
	width := layoutgraph.SequenceAdvance(100) + 100
	lone := at(nil, 600, 400, width, 60)
	s1 := at(nil, 100, 400, 100, 60)
	s2 := at(nil, 100+layoutgraph.SequenceAdvance(100), 400, 100, 60)
	vessel := layoutgraph.NewNode(1000, 0, 0)
	run := &layoutgraph.Sequence{Vessel: vessel, Graph: g}
	for _, step := range []*layoutgraph.Node{s1, s2} {
		step.SetShape(shape.STEP_TYPE)
		step.Sequence = run
		run.Nodes = append(run.Nodes, step)
	}
	g.Sequences[vessel] = run
	connectFixedHierarchyTestEdge(g, b, lone)
	connectFixedHierarchyTestEdge(g, b, s1)
	if BoundRanks(g) == nil {
		t.Fatal("no bound scope")
	}
	changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if lone.TopLeft.Y != s1.TopLeft.Y {
		t.Fatalf("the shape at %v and the run at %v are not in one rank", *lone.TopLeft, *s1.TopLeft)
	}
	if lone.TopLeft.X > s1.TopLeft.X {
		t.Errorf("the run at %v comes before the shape at %v, which is written first", *s1.TopLeft, *lone.TopLeft)
	}
}

// A container kept as it is keeps the hierarchies that hold only its own
// shapes, and leaves those that the new placement of the scope around it
// replaces, even once every other shape has left them. Here the old ranking
// held two shapes of the kept frame with a sibling, or with the frame itself,
// and the frame's own ranking holds two more.
func TestReleaseLeavesReplacedHierarchies(t *testing.T) {
	for _, tc := range []struct {
		name string
		// sibling puts the sibling, which is released before the frame, in
		// the old ranking, else the frame.
		sibling bool
	}{
		{"a sibling released before", true},
		{"the frame itself", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, _, add := nestedTestGraph()
			writeKeyword(g, nil)
			sibling := add(nil, 40, 30)
			frame := add(nil, 300, 300)
			var inside [4]*layoutgraph.Node
			for i := range inside {
				inside[i] = add(frame, 40, 30)
			}
			rank := func(nodes ...*layoutgraph.Node) *layoutgraph.Hierarchy {
				h := layoutgraph.NewHierarchy()
				for i, n := range nodes {
					h.Levels()[n] = i
					n.Hierarchy = h
				}
				h.LevelCount = len(nodes)
				return h
			}
			with := frame
			if tc.sibling {
				with = sibling
			}
			old := rank(with, inside[0], inside[1])
			own := rank(inside[2], inside[3])
			p := nestedPlacement{g: g}
			for _, child := range g.Containers[nil] {
				p.release(nil, child)
			}
			for _, n := range inside[:2] {
				if n.Hierarchy != nil {
					t.Errorf("shape %d is still in the old ranking, which holds %d shapes", n.ID, len(old.Levels()))
				}
			}
			for _, n := range inside[2:] {
				if n.Hierarchy != own || len(own.Levels()) != 2 {
					t.Errorf("shape %d left the frame's own ranking", n.ID)
				}
			}
		})
	}
}

// A container kept as it is keeps a ranking of its own shapes that a shape of
// a scope laid out again inside it left before: what the ranking still holds
// is the container's own. One that a shape of a scope laid out again beside
// the container left is a ranking of the scope around both, which the new
// placement of that scope replaces. Here the diagram has the keyword, frame
// is kept and holds a and b, and the ranking holds them with c, a shape of
// inner, which is bound and laid out again before the diagram, inside frame
// or beside it.
func TestReleaseKeepsRankingsLeftFromInside(t *testing.T) {
	for _, tc := range []struct {
		name string
		// within puts inner inside frame, else beside it.
		within bool
	}{
		{"a scope inside", true},
		{"a scope beside", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, order, add := nestedTestGraph()
			at := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := add(parent, w, h)
				n.TopLeft = geo.NewPoint(x, y)
				return n
			}
			writeKeyword(g, nil)
			lead := at(nil, 0, 0, 60, 40)
			frame := at(nil, 0, 100, 500, 580)
			a, b := at(frame, 30, 130, 60, 40), at(frame, 30, 210, 60, 40)
			connectFixedHierarchyTestEdge(g, a, b)
			holder, x, y := frame, 30.0, 290.0
			if !tc.within {
				holder, x, y = nil, 600, 100
			}
			inner := at(holder, x, y, 420, 360)
			writeKeyword(g, inner)
			c := at(inner, x+30, y+30, 60, 40)
			box := at(inner, x+30, y+110, 220, 220)
			d, e := at(box, x+50, y+140, 60, 40), at(box, x+50, y+240, 60, 40)
			connectFixedHierarchyTestEdge(g, d, e)
			connectFixedHierarchyTestEdge(g, c, d)
			connectFixedHierarchyTestEdge(g, b, c)
			connectFixedHierarchyTestEdge(g, lead, a)
			if bound := BoundScopes(g); !bound[nil] || !bound[inner] || bound[frame] {
				t.Fatalf("bound scopes %v, want the diagram and inner", bound)
			}
			ranking := layoutgraph.NewHierarchy()
			for i, n := range []*layoutgraph.Node{a, b, c} {
				ranking.Levels()[n] = i
				n.Hierarchy = ranking
			}
			ranking.LevelCount = 3
			changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, false)
			if err != nil || !changed {
				t.Fatalf("PlaceBound changed %v, err %v", changed, err)
			}
			if c.Hierarchy == ranking {
				t.Errorf("c is still in the old ranking")
			}
			for _, n := range []*layoutgraph.Node{a, b} {
				if kept := n.Hierarchy == ranking; kept != tc.within {
					t.Errorf("shape %d kept the ranking: %v, want %v", n.ID, kept, tc.within)
				}
			}
			if tc.within && (a.HierarchyLevel() != 0 || b.HierarchyLevel() != 1) {
				t.Errorf("a and b are at levels %d and %d of the ranking, want 0 and 1", a.HierarchyLevel(), b.HierarchyLevel())
			}
		})
	}
}

// A container kept as it is keeps the hierarchies, nears and clusters of its
// inside however deep below the laid-out scope it lies, while a container laid
// out again inside loses those of its children. Here y has the keyword and is
// laid out again, and z inside it has none and is kept.
func TestPlacementKeepsTheInsideOfKeptContainers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		place func(t *testing.T, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) (bool, error)
		// root builds the scope the placement starts from and returns the
		// container to put y in.
		root func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node) *layoutgraph.Node
		// link connects a shape in y to the rest of the scope around it.
		link func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, parent, d *layoutgraph.Node)
	}{
		{
			name: "nested",
			place: func(t *testing.T, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) (bool, error) {
				changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true)
				return changed, err
			},
			root: func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node) *layoutgraph.Node {
				x := add(nil, 1000, 1000)
				writeKeyword(g, x)
				return x
			},
			link: func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, parent, d *layoutgraph.Node) {
				connectFixedHierarchyTestEdge(g, d, add(parent, 60, 60))
			},
		},
		{
			name: "bound",
			place: func(t *testing.T, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) (bool, error) {
				changed, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true)
				return changed, err
			},
			root: func(g *layoutgraph.Graph, _ func(*layoutgraph.Node, float64, float64) *layoutgraph.Node) *layoutgraph.Node {
				writeKeyword(g, nil)
				return nil
			},
			link: func(g *layoutgraph.Graph, add func(*layoutgraph.Node, float64, float64) *layoutgraph.Node, parent, d *layoutgraph.Node) {
				connectFixedHierarchyTestEdge(g, add(parent, 60, 60), d)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, order, add := nestedTestGraph()
			parent := tc.root(g, add)
			y := add(parent, 600, 600)
			writeKeyword(g, y)
			z := add(y, 300, 200)
			d, e := add(y, 60, 60), add(y, 60, 60)
			m, n := add(z, 60, 60), add(z, 60, 60)
			connectFixedHierarchyTestEdge(g, d, e)
			connectFixedHierarchyTestEdge(g, m, n)
			tc.link(g, add, parent, d)
			d.AddNear(e)
			m.AddNear(n)
			h := layoutgraph.NewHierarchy()
			h.Levels()[m], h.Levels()[n] = 0, 1
			m.Hierarchy, n.Hierarchy = h, h
			vessel := layoutgraph.NewNode(100, 140, 60)
			vessel.SetClusterVessel(true)
			kept := &layoutgraph.Cluster{Vessel: vessel, Nodes: []*layoutgraph.Node{m, n}, Container: z, Graph: g}
			g.Clusters[vessel] = kept
			m.Cluster, n.Cluster = kept, kept
			if tc.name == "bound" && !BoundScopes(g)[nil] {
				t.Fatal("the diagram is not bound")
			}

			changed, err := tc.place(t, g, order)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			for _, s := range []*layoutgraph.Node{m, n} {
				if s.Hierarchy != h {
					t.Errorf("shape %d inside z left its hierarchy", s.ID)
				}
				if len(s.Nears) != 1 || s.Cluster != kept {
					t.Errorf("shape %d inside z has %d nears and cluster %v", s.ID, len(s.Nears), s.Cluster != nil)
				}
			}
			if g.Clusters[vessel] != kept || !vessel.IsClusterVessel() {
				t.Error("the graph lost the cluster inside z")
			}
			if len(d.Nears) > 0 || len(e.Nears) > 0 {
				t.Error("the children of y kept the near that placement derived")
			}
		})
	}
}

// The keyword ranks the scope it is written on its own way, else down,
// wherever the nested placement meets that scope. A scope trial of the layout
// alternatives marks another scope with it while the trial runs; the placement
// treats that one as written without it, so it follows the direction around
// it, and a scope with the keyword around it does not lay its inside out
// again.
func TestPlacementTakesKeywordsAsWritten(t *testing.T) {
	for _, tc := range []struct {
		name string
		// diagram and frame say whether the source writes the keyword on
		// the diagram and on the frame. The graph marks the frame either way,
		// as a scope trial does.
		diagram, frame bool
		// down says whether e must end below d, else right of it; kept,
		// whether d and e must keep their places in the frame.
		down, kept bool
	}{
		{name: "written on the frame of a diagram without it", frame: true, down: true},
		{name: "marked by a trial on the frame of a diagram without it"},
		{name: "written on the frame of a diagram with it", diagram: true, frame: true, down: true},
		{name: "marked by a trial on the frame of a diagram with it", diagram: true, kept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, order, add := nestedTestGraph()
			g.IsRootHierarchy, g.RootHierarchyKeyword = tc.diagram, tc.diagram
			g.Directions[nil] = geo.Right
			r := add(nil, 60, 60)
			r.TopLeft = geo.NewPoint(-400, 0)
			frame := add(nil, 600, 400)
			frame.TopLeft = geo.NewPoint(100, 0)
			frame.ForceHierarchy, frame.HierarchyKeyword = true, tc.frame
			inner := add(frame, 200, 120)
			inner.TopLeft = geo.NewPoint(120, 20)
			p, q := add(inner, 40, 40), add(inner, 40, 40)
			p.TopLeft, q.TopLeft = geo.NewPoint(130, 40), geo.NewPoint(230, 40)
			connectFixedHierarchyTestEdge(g, p, q)
			d, e := add(frame, 60, 60), add(frame, 60, 60)
			d.TopLeft, e.TopLeft = geo.NewPoint(120, 300), geo.NewPoint(300, 300)
			connectFixedHierarchyTestEdge(g, d, e)
			connectFixedHierarchyTestEdge(g, r, d)
			at := func(n *layoutgraph.Node) geo.Point {
				return geo.Point{X: n.TopLeft.X - frame.TopLeft.X, Y: n.TopLeft.Y - frame.TopLeft.Y}
			}
			wasD, wasE := at(d), at(e)

			changed, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, false)
			if err != nil || !changed {
				t.Fatalf("changed %v, err %v", changed, err)
			}
			below := e.TopLeft.Y >= d.TopLeft.Y+d.Height-1
			right := e.TopLeft.X >= d.TopLeft.X+d.Width-1
			switch {
			case tc.down && !below:
				t.Errorf("e at %v is not below d at %v", *e.TopLeft, *d.TopLeft)
			case !tc.down && (below || !right):
				t.Errorf("e at %v is not right of d at %v", *e.TopLeft, *d.TopLeft)
			}
			if kept := at(d) == wasD && at(e) == wasE; kept != tc.kept {
				t.Errorf("d and e kept their places in the frame: %v, want %v", kept, tc.kept)
			}
		})
	}
}

// A near written in the source holds through the placement, so the passes
// after it keep the shape by its target. The nears that the ordinary
// placement derived between the shapes it lays out again go.
func TestPlacementKeepsWrittenNears(t *testing.T) {
	g, order, add := nestedTestGraph()
	writeKeyword(g, nil)
	frame := add(nil, 300, 200)
	a, b := add(frame, 40, 40), add(frame, 40, 40)
	connectFixedHierarchyTestEdge(g, a, b)
	c := add(nil, 40, 40)
	connectFixedHierarchyTestEdge(g, b, c)
	hint, other := add(nil, 40, 40), add(nil, 40, 40)
	hint.AddNear(frame)
	hint.AddNear(other)
	authored := map[layoutgraph.EntityID]layoutgraph.EntityID{hint.ID: frame.ID}
	if !BoundScopes(g)[nil] {
		t.Fatal("the diagram is not bound")
	}
	changed, _, err := PlaceBound(t.Context(), g, order, authored, map[*layoutgraph.Node]bool{}, true)
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if _, ok := hint.Nears[frame]; !ok {
		t.Error("hint lost the near written in the source")
	}
	if _, ok := frame.Nears[hint]; !ok {
		t.Error("frame lost the near written in the source")
	}
	if _, ok := hint.Nears[other]; ok {
		t.Error("hint kept the near that the ordinary placement derived")
	}
}

// satelliteBlock returns a block of one shape, w by h at x, y, with its proxy
// where the ranks would leave it: at the same place.
func satelliteBlock(id layoutgraph.EntityID, x, y, w, h float64) *compoundBlock {
	n := layoutgraph.NewNode(id, w, h)
	n.TopLeft = geo.NewPoint(x, y)
	proxy := layoutgraph.NewNode(id, w, h)
	proxy.TopLeft = geo.NewPoint(x, y)
	return &compoundBlock{original: n, proxy: proxy, members: []*layoutgraph.Node{n}}
}

// A shape written to be near another, and joined to nothing, stands beside
// the block that holds that shape, in its rank and level with the shape: on
// the side nearer the shape or, with the shape in the block's middle, on the
// side that needs less room. The blocks past it move just far enough to keep
// clear of it, along the flow too when it is longer than that block, and keep
// their order.
func TestPlaceSatellitesBesideTheirShape(t *testing.T) {
	place := func(horizontal bool, placed []*compoundBlock, s *compoundBlock, shape *layoutgraph.Node) {
		owners := make(map[*layoutgraph.Node]*compoundBlock)
		for _, b := range append(slices.Clone(placed), s) {
			for _, m := range b.members {
				owners[m] = b
			}
		}
		placeSatellites(placed, []*compoundBlock{s}, map[*compoundBlock]*layoutgraph.Node{s: shape}, owners, horizontal)
	}
	check := func(t *testing.T, name string, b *compoundBlock, x, y float64) {
		t.Helper()
		if got := *b.proxy.TopLeft; got != (geo.Point{X: x, Y: y}) {
			t.Errorf("%s at %v, want (%v, %v)", name, got, x, y)
		}
	}
	// frame returns a block of a frame at x, 0, w by h, that holds a shape of
	// 40 by 40 at sx, sy.
	frame := func(x, w, h, sx, sy float64) (*compoundBlock, *layoutgraph.Node) {
		b := satelliteBlock(1, x, 0, w, h)
		shape := layoutgraph.NewNode(9, 40, 40)
		shape.TopLeft = geo.NewPoint(sx, sy)
		b.members = append(b.members, shape)
		return b, shape
	}
	t.Run("the side with room", func(t *testing.T) {
		target, right := satelliteBlock(1, 100, 0, 40, 40), satelliteBlock(2, 180, 0, 40, 40)
		note := satelliteBlock(3, 500, 500, 40, 40)
		place(false, []*compoundBlock{target, right}, note, target.original)
		check(t, "the note", note, 40, 0)
		check(t, "the shape after the target", right, 180, 0)
	})
	t.Run("the side that needs less room", func(t *testing.T) {
		left, target, right := satelliteBlock(1, 20, 0, 40, 40), satelliteBlock(2, 100, 0, 40, 40), satelliteBlock(3, 170, 0, 40, 40)
		note := satelliteBlock(4, 500, 500, 40, 40)
		place(false, []*compoundBlock{left, target, right}, note, target.original)
		check(t, "the note", note, 40, 0)
		check(t, "the shape before the target", left, -20, 0)
		check(t, "the shape after the target", right, 170, 0)
	})
	t.Run("the side nearer the shape", func(t *testing.T) {
		target, shape := frame(100, 200, 80, 110, 0)
		left := satelliteBlock(2, 20, 0, 40, 40)
		note := satelliteBlock(3, 500, 500, 40, 40)
		place(false, []*compoundBlock{left, target}, note, shape)
		check(t, "the note", note, 40, 0)
		check(t, "the shape before the frame", left, -20, 0)
	})
	t.Run("longer than the block", func(t *testing.T) {
		target, shape := frame(100, 200, 40, 250, 0)
		under, aside := satelliteBlock(2, 320, 100, 40, 40), satelliteBlock(3, 0, 100, 40, 40)
		note := satelliteBlock(4, 500, 500, 40, 100)
		place(false, []*compoundBlock{target, under, aside}, note, shape)
		check(t, "the note", note, 320, 0)
		check(t, "the shape under the note", under, 320, 120)
		check(t, "the other shape in that rank", aside, 0, 120)
	})
	t.Run("across a horizontal flow", func(t *testing.T) {
		target, below := satelliteBlock(1, 0, 100, 40, 40), satelliteBlock(2, 0, 170, 40, 40)
		note := satelliteBlock(3, 500, 500, 40, 40)
		place(true, []*compoundBlock{target, below}, note, target.original)
		check(t, "the note", note, 0, 40)
		check(t, "the shape below the target", below, 0, 170)
	})
}

// Only a child joined to nothing stands beside the shape it is written to be
// near, and only when another block holds that shape. A child near one that
// stands beside another comes after it, and a ring of them, one near a shape
// of its own among them, keeps one in the ranks.
func TestSatellitesTakeChildrenJoinedToNothing(t *testing.T) {
	g, _, add := nestedTestGraph()
	a, b := add(nil, 40, 40), add(nil, 40, 40)
	connectFixedHierarchyTestEdge(g, a, b)
	box := add(nil, 100, 100)
	inner := add(box, 40, 40)
	second, first := add(nil, 40, 40), add(nil, 40, 40)
	linked := add(nil, 40, 40)
	connectFixedHierarchyTestEdge(g, linked, b)
	own := add(nil, 100, 100)
	ownChild := add(own, 40, 40)
	away := add(nil, 40, 40)
	r1, r2 := add(nil, 40, 40), add(nil, 40, 40)
	inside := add(nil, 40, 40)
	authored := map[layoutgraph.EntityID]layoutgraph.EntityID{
		second.ID: first.ID, first.ID: a.ID, linked.ID: a.ID, own.ID: ownChild.ID,
		away.ID: 999, r1.ID: r2.ID, r2.ID: r1.ID, inside.ID: inner.ID,
	}
	var blocks []*compoundBlock
	owners := make(map[*layoutgraph.Node]*compoundBlock)
	for _, child := range g.Containers[nil] {
		block := &compoundBlock{original: child, proxy: layoutgraph.NewNode(child.ID, child.Width, child.Height),
			members: append([]*layoutgraph.Node{child}, g.AllDescendantNodes(child, false)...)}
		blocks = append(blocks, block)
		for _, m := range block.members {
			owners[m] = block
		}
	}
	p := nestedPlacement{g: g, authored: authored}
	order, near := p.satellites(blocks, owners)
	var got []layoutgraph.EntityID
	for _, s := range order {
		got = append(got, s.original.ID)
	}
	if want := []layoutgraph.EntityID{first.ID, second.ID, r1.ID, inside.ID}; !slices.Equal(got, want) {
		t.Errorf("satellites %v, want %v", got, want)
	}
	if len(near) != len(order) {
		t.Errorf("%d blocks near a shape, want %d", len(near), len(order))
	}
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node)
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	for _, s := range order {
		if near[s] != byID[authored[s.original.ID]] {
			t.Errorf("%d stands beside %d, not the shape it is written to be near", s.original.ID, near[s].ID)
		}
	}
}
