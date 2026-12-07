package routing

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestCrossContainerDirectedHubGetsFacePortsAndMonotonicArrivalsAllDirections(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dir      geo.Orientation
		fanOut   bool
		reversed bool
	}{
		{"fan_in/down", geo.Bottom, false, false},
		{"fan_in/up", geo.Top, false, false},
		{"fan_in/right", geo.Right, false, false},
		{"fan_in/left", geo.Left, false, false},
		{"fan_in/down_reversed_arrow", geo.Bottom, false, true},
		{"fan_out/down", geo.Bottom, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = tc.dir

			horizontal := tc.dir.IsHorizontal()
			container := layoutgraph.NewNode(1, 900, 200)
			hub := layoutgraph.NewNode(2, 220, 60)
			if horizontal {
				container = layoutgraph.NewNode(1, 200, 900)
				hub = layoutgraph.NewNode(2, 60, 220)
			}

			// Place upstream block at level 0, downstream block at level 1 along tc.dir.
			var cPos, hPos *geo.Point
			switch tc.dir {
			case geo.Bottom:
				if !tc.fanOut {
					cPos, hPos = geo.NewPoint(0, 0), geo.NewPoint(260, 340)
				} else {
					hPos, cPos = geo.NewPoint(260, 0), geo.NewPoint(0, 200)
				}
			case geo.Top:
				cPos, hPos = geo.NewPoint(0, 200), geo.NewPoint(260, 0)
			case geo.Right:
				cPos, hPos = geo.NewPoint(0, 0), geo.NewPoint(340, 260)
			case geo.Left:
				cPos, hPos = geo.NewPoint(200, 0), geo.NewPoint(0, 260)
			}
			container.TopLeft = cPos
			hub.TopLeft = hPos
			g.AddNewNodeToContainer(nil, container)
			g.AddNewNodeToContainer(nil, hub)

			leaves := make([]*layoutgraph.Node, 6)
			for i := range leaves {
				var n *layoutgraph.Node
				if horizontal {
					n = layoutgraph.NewNode(layoutgraph.EntityID(10+i), 50, 110)
					lx := container.TopLeft.X + 120
					if tc.dir == geo.Left {
						lx = container.TopLeft.X + 30
					}
					n.TopLeft = geo.NewPoint(lx, container.TopLeft.Y+float64(30+i*140))
				} else {
					n = layoutgraph.NewNode(layoutgraph.EntityID(10+i), 110, 50)
					ly := container.TopLeft.Y + 120
					if tc.dir == geo.Top || tc.fanOut {
						ly = container.TopLeft.Y + 30
					}
					n.TopLeft = geo.NewPoint(container.TopLeft.X+float64(30+i*140), ly)
				}
				g.AddNewNodeToContainer(container, n)
				leaves[i] = n
			}

			h := layoutgraph.NewHierarchy()
			h.LevelCount = 2
			if tc.fanOut {
				h.ReplaceLevels(map[*layoutgraph.Node]int{hub: 0, container: 1})
			} else {
				h.ReplaceLevels(map[*layoutgraph.Node]int{container: 0, hub: 1})
			}
			container.Hierarchy = h
			hub.Hierarchy = h

			edges := make([]*layoutgraph.Edge, 0, len(leaves))
			for i, leaf := range leaves {
				var e *layoutgraph.Edge
				switch {
				case tc.fanOut:
					e = g.Connect(hub, leaf)
					e.TargetArrowhead = layoutgraph.TriangleArrowhead
				case tc.reversed:
					e = g.Connect(hub, leaf)
					e.SourceArrowhead = layoutgraph.TriangleArrowhead
				default:
					e = g.Connect(leaf, hub)
					e.TargetArrowhead = layoutgraph.TriangleArrowhead
				}
				e.ID = layoutgraph.EntityID(100 + i)
				edges = append(edges, e)
			}

			g.ComputeCellSize()
			ctx := WithDirectedFlowOrder(WithDirectedFacePorts(t.Context()))
			ovg, err := buildOVGFromGraph(ctx, g, nil)
			if err != nil {
				t.Fatalf("buildOVGFromGraph error: %v", err)
			}

			wantFace := tc.dir.GetOpposite()
			if tc.fanOut {
				wantFace = tc.dir
			}
			seen := make(map[geo.Point]bool)
			for _, p := range ovg.Ports[hub] {
				if p.hasPortDirection(hub, wantFace) {
					seen[*p.Point] = true
				}
			}
			if len(seen) != 6 {
				t.Fatalf("expected 6 uniform ports on hub face %v, got %d", wantFace, len(seen))
			}

			if _, err := RouteGraph(ctx, g, GraphRouteOptions{}); err != nil {
				t.Fatalf("RouteGraph error: %v", err)
			}

			// Verify every edge attaches on hub's forward face in strict
			// unsorted monotonic order matching leaves[0..5].
			arrivals := make([]float64, 0, len(edges))
			for i, e := range edges {
				if len(e.Points) < 2 {
					t.Fatalf("edge %d missing route", i)
				}
				pt := e.Points[len(e.Points)-1]
				if tc.fanOut || tc.reversed {
					pt = e.Points[0]
				}
				var onFace bool
				var cross float64
				switch wantFace {
				case geo.Top:
					onFace = math.Abs(pt.Y-hub.TopLeft.Y) <= 1.5
					cross = pt.X
				case geo.Bottom:
					onFace = math.Abs(pt.Y-(hub.TopLeft.Y+hub.Height)) <= 1.5
					cross = pt.X
				case geo.Left:
					onFace = math.Abs(pt.X-hub.TopLeft.X) <= 1.5
					cross = pt.Y
				case geo.Right:
					onFace = math.Abs(pt.X-(hub.TopLeft.X+hub.Width)) <= 1.5
					cross = pt.Y
				}
				if !onFace {
					var pts []geo.Point
					for _, p := range e.Points {
						pts = append(pts, *p)
					}
					t.Fatalf("edge %d attached at %v off hub face %v (route=%v)", i, pt, wantFace, pts)
				}
				arrivals = append(arrivals, cross)
			}
			for i := 1; i < len(arrivals); i++ {
				if arrivals[i]-arrivals[i-1] < 20 {
					t.Fatalf("non-monotonic or crowded hub arrivals: %v", arrivals)
				}
			}
		})
	}
}

func TestAddBoundaryNodesAboveLevelNodesCountsFanOutAndSkipRankToChildContainer(t *testing.T) {
	for _, skipRank := range []bool{false, true} {
		name := "adjacent"
		if skipRank {
			name = "skip_rank"
		}
		t.Run(name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			g.Directions[nil] = geo.Bottom

			hub := layoutgraph.NewNode(1, 220, 60)
			hub.TopLeft = geo.NewPoint(120, 0)
			g.AddNewNodeToContainer(nil, hub)

			mid := layoutgraph.NewNode(3, 120, 50)
			mid.TopLeft = geo.NewPoint(170, 180)
			g.AddNewNodeToContainer(nil, mid)

			downstream := layoutgraph.NewNode(2, 900, 200)
			downstream.TopLeft = geo.NewPoint(0, 320)
			g.AddNewNodeToContainer(nil, downstream)

			h := layoutgraph.NewHierarchy()
			if skipRank {
				h.LevelCount = 3
				h.ReplaceLevels(map[*layoutgraph.Node]int{hub: 0, mid: 1, downstream: 2})
				mid.Hierarchy = h
			} else {
				downstream.TopLeft = geo.NewPoint(0, 180)
				h.LevelCount = 2
				h.ReplaceLevels(map[*layoutgraph.Node]int{hub: 0, downstream: 1})
			}
			hub.Hierarchy = h
			downstream.Hierarchy = h

			for i := 0; i < 6; i++ {
				n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 110, 50)
				n.TopLeft = geo.NewPoint(float64(30+i*140), downstream.TopLeft.Y+30)
				g.AddNewNodeToContainer(downstream, n)
				g.Connect(hub, n).TargetArrowhead = layoutgraph.TriangleArrowhead
			}

			guard, err := newOVGBuildGuard(WithDirectedFacePorts(t.Context()), defaultOVGBuildLimits())
			if err != nil {
				t.Fatal(err)
			}
			nodesAbove := []*layoutgraph.Node{hub}
			nodesBelow := []*layoutgraph.Node{downstream}
			if skipRank {
				nodesBelow = []*layoutgraph.Node{mid}
			}
			ovg := newBuildOVG([]*layoutgraph.Node{hub, mid, downstream}, guard)
			ys, err := ovg.addBoundaryNodesAboveLevelNodes(nodesAbove, nodesBelow, h.Levels(), 0, 900, guard)
			if err != nil {
				t.Fatalf("addBoundaryNodesAboveLevelNodes error: %v", err)
			}
			if len(ys) < 4 {
				t.Fatalf("%s: expected >= 4 corridor Y tracks for 6-way fan-out, got %d (%v)", name, len(ys), ys)
			}
		})
	}
}
