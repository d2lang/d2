package routing

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestPreferLaunchingVertically(t *testing.T) {
	t.Parallel()

	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 5, 5)
	b := layoutgraph.NewNode(2, 5, 5)
	a.TopLeft = geo.NewPoint(10, 10)
	b.TopLeft = geo.NewPoint(20, 20)
	graph.AddNode(a)
	graph.AddNode(b)

	_, strong := preferLaunchingVertically(a, b, geo.TopLeft)
	assert.Equal(t, false, strong)

	graph.Connect(a, b)

	c := layoutgraph.NewNode(3, 5, 5)
	c.TopLeft = geo.NewPoint(10, 20)
	graph.AddNode(c)

	graph.Connect(a, c)

	pref, strong := preferLaunchingVertically(a, b, geo.TopLeft)
	assert.Equal(t, false, pref)
	assert.Equal(t, true, strong)

	c.TopLeft = geo.NewPoint(20, 10)
	pref, strong = preferLaunchingVertically(a, b, geo.TopLeft)
	assert.Equal(t, true, pref)
	assert.Equal(t, true, strong)
}

func TestFillPath(t *testing.T) {
	t.Parallel()

	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 4, 4)
	b := layoutgraph.NewNode(2, 4, 4)
	a.TopLeft = geo.NewPoint(10, 10)
	b.TopLeft = geo.NewPoint(20, 20)
	graph.AddNode(a)
	graph.AddNode(b)

	ovg := NewOVG(graph.Nodes)

	aCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(12, 12)))
	aPort := ovg.AddNode(NewOVGNode(geo.NewPoint(12, 14)))

	inPathNode := ovg.AddNode(NewOVGNode(geo.NewPoint(12, 16)))
	notInPathNode := ovg.AddNode(NewOVGNode(geo.NewPoint(10, 16)))

	bPort := ovg.AddNode(NewOVGNode(geo.NewPoint(20, 22)))
	bCenter := ovg.AddNode(NewOVGNode(geo.NewPoint(22, 22)))

	anchor := ovg.AddNode(NewOVGNode(geo.NewPoint(12, 22)))

	ovg.Connect(aCenter, aPort)
	ovg.Connect(aPort, inPathNode)
	ovg.Connect(aPort, notInPathNode)
	ovg.Connect(inPathNode, anchor)
	ovg.Connect(anchor, bPort)
	ovg.Connect(bPort, bCenter)

	guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	router := &ovgEdgeRouter{work: guard}
	got, ok, err := router.fillPathGuarded(aPort, anchor)
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, true, ok)
	exp := []*OVGNode{aPort, inPathNode}
	assert.Equal(t, len(exp), len(got))
	for i := 0; i < len(exp); i++ {
		assert.Equal(t, exp[i].X, got[i].X)
		assert.Equal(t, exp[i].Y, got[i].Y)
	}
}

func TestSlingshot(t *testing.T) {
	t.Parallel()

	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 40, 40)
	b := layoutgraph.NewNode(2, 40, 40)
	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(100, 100)
	graph.AddNode(a)
	graph.AddNode(b)
	graph.Connect(a, b)

	ovg, err := buildOVGFromGraph(context.Background(), graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	router, _ := newOVGEdgeRouter(context.Background(), Default, ovg, graph, []*Route{}, graph.Edges)

	// Works in isolation
	ctx := withTestLogger(context.Background(), t)
	_, distance, err := router.slingshot(ctx, graph.Edges[0])
	assert.Nil(t, err)
	assert.Greater(t, distance, 0.0)

	// Works when a node blocks one side
	c := layoutgraph.NewNode(3, 10, 40)
	c.TopLeft = geo.NewPoint(80, 0)
	graph.AddNode(c)

	ovg, err = buildOVGFromGraph(context.Background(), graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	router, _ = newOVGEdgeRouter(context.Background(), Default, ovg, graph, []*Route{}, graph.Edges)

	_, distance2, err := router.slingshot(ctx, graph.Edges[0])
	assert.Nil(t, err)
	assert.Equal(t, distance, distance2)

	// Goes to s-shape when both sides are blocked
	d := layoutgraph.NewNode(4, 10, 40)
	d.TopLeft = geo.NewPoint(0, 80)
	graph.AddNode(d)

	ovg, err = buildOVGFromGraph(context.Background(), graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	router, _ = newOVGEdgeRouter(context.Background(), Default, ovg, graph, []*Route{}, graph.Edges)

	_, distance3, err := router.slingshot(ctx, graph.Edges[0])
	assert.Nil(t, err)
	// s-shapes cost more
	assert.Greater(t, distance3, distance)
	assert.Greater(t, distance3, distance2)

	// block all slingshot routes
	e := layoutgraph.NewNode(5, 1000, 10)
	e.TopLeft = geo.NewPoint(0, 20)
	graph.AddNode(e)

	ovg, err = buildOVGFromGraph(context.Background(), graph, nil)
	if err != nil {
		t.Fatal(err)
	}
	router, _ = newOVGEdgeRouter(context.Background(), Default, ovg, graph, []*Route{}, graph.Edges)

	_, distance4, err := router.slingshot(ctx, graph.Edges[0])
	assert.Nil(t, err)
	assert.Equal(t, math.Inf(1), distance4)
}

func TestSlingshotPrefersCenterPortsOnUncontestedFaces(t *testing.T) {
	t.Run("l_shape_tall_target_exceeds_minsize_third", func(t *testing.T) {
		graph := layoutgraph.NewGraph()
		// Mirror disconnect_direction_right default geometry: 53x66 source
		// connecting up-right to 54x66 target and down-right to 51x66 target.
		// minSize/3 = 17.0 ties the 75% port offset (17px), so slingshot must
		// still pick the 50% center port on both targets.
		src := layoutgraph.NewNode(1, 53, 66)
		src.TopLeft = geo.NewPoint(60, 163)
		topDst := layoutgraph.NewNode(2, 54, 66)
		topDst.TopLeft = geo.NewPoint(292, 60)
		botDst := layoutgraph.NewNode(3, 51, 66)
		botDst.TopLeft = geo.NewPoint(294, 266)
		graph.AddNode(src)
		graph.AddNode(topDst)
		graph.AddNode(botDst)
		eTop := graph.Connect(src, topDst)
		eBot := graph.Connect(src, botDst)

		ovg, err := buildOVGFromGraph(context.Background(), graph, nil)
		assert.Nil(t, err)
		router, err := newOVGEdgeRouter(context.Background(), Default, ovg, graph, nil, graph.Edges)
		assert.Nil(t, err)

		ctx := withTestLogger(context.Background(), t)
		for _, tc := range []struct {
			name string
			edge *layoutgraph.Edge
			dst  *layoutgraph.Node
		}{
			{"top", eTop, topDst},
			{"bottom", eBot, botDst},
		} {
			path, dist, err := router.slingshot(ctx, tc.edge)
			assert.Nil(t, err)
			assert.Greater(t, len(path), 2)
			assert.False(t, math.IsInf(dist, 1))
			sPort := path[1]
			tPort := path[len(path)-2]
			assert.True(t, sPort.isCenterPortOf(src), "%s: source port %v should be center port", tc.name, sPort.Point)
			assert.True(t, tPort.isCenterPortOf(tc.dst), "%s: target port %v should be center port", tc.name, tPort.Point)
		}
	})

	t.Run("s_shape_prefers_center_ports", func(t *testing.T) {
		graph := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 160, 60)
		b := layoutgraph.NewNode(2, 160, 60)
		a.TopLeft = geo.NewPoint(0, 0)
		b.TopLeft = geo.NewPoint(220, 140)
		// Block both L-shaped corners so slingshot must use an S-shape.
		blockTopRight := layoutgraph.NewNode(3, 40, 60)
		blockTopRight.TopLeft = geo.NewPoint(240, 0)
		blockBotLeft := layoutgraph.NewNode(4, 60, 60)
		blockBotLeft.TopLeft = geo.NewPoint(0, 140)
		graph.AddNode(a)
		graph.AddNode(b)
		graph.AddNode(blockTopRight)
		graph.AddNode(blockBotLeft)
		edge := graph.Connect(a, b)

		ovg, err := buildOVGFromGraph(context.Background(), graph, nil)
		assert.Nil(t, err)
		router, err := newOVGEdgeRouter(context.Background(), Default, ovg, graph, nil, graph.Edges)
		assert.Nil(t, err)

		ctx := withTestLogger(context.Background(), t)
		path, dist, err := router.slingshot(ctx, edge)
		assert.Nil(t, err)
		assert.Greater(t, len(path), 2)
		assert.False(t, math.IsInf(dist, 1))
		assert.True(t, path[1].isCenterPortOf(a), "source port %v should be center port", path[1].Point)
		assert.True(t, path[len(path)-2].isCenterPortOf(b), "target port %v should be center port", path[len(path)-2].Point)
	})
}

func TestSlingshotRecognizesOccupiedCenterPort(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := g.AddNode(layoutgraph.NewNode(1, 120, 80))
	b := g.AddNode(layoutgraph.NewNode(2, 120, 80))
	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(220, 140)
	edge := g.Connect(a, b)
	ovg, err := buildOVGFromGraph(t.Context(), g, nil)
	if err != nil {
		t.Fatal(err)
	}
	router, err := newOVGEdgeRouter(t.Context(), Default, ovg, g, nil, g.Edges)
	if err != nil {
		t.Fatal(err)
	}
	var center, off *OVGNode
	for _, p := range ovg.Ports[a] {
		if !p.hasPortDirection(a, geo.Right) {
			continue
		}
		if p.isCenterPortOf(a) {
			center = p
		} else {
			off = p
		}
	}
	if center == nil || off == nil {
		t.Fatal("missing right face ports")
	}
	if got := router.slingshotNonCenterPortPenalty(off, a, edge); got <= 0 {
		t.Fatalf("unoccupied face penalty = %g, want positive", got)
	}
	hidden := g.Connect(a, b)
	hidden.IsInvisible = true
	if got := router.slingshotNonCenterPortPenalty(off, a, edge); got <= 0 {
		t.Error("an invisible edge claimed the free center port")
	}
	g.Disconnect(hidden)
	router.addRouteAtPoint(*center.Point, &Route{})
	if got := router.slingshotNonCenterPortPenalty(off, a, edge); got != 0 {
		t.Fatalf("center %v is occupied, but port %v still pays %g", center.Point, off.Point, got)
	}
}
