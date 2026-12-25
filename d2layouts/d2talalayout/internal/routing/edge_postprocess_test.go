package routing

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestBalanceBoundsReuseUnchangedSegments(t *testing.T) {
	guard, err := newRouteWorkGuard(t.Context(), "BalanceEdgeSegments", maxRouteStageWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	vertical := func(x, y0, y1 float64) balanceBoundSegment {
		return balanceBoundSegment{segment: &geo.Segment{Start: geo.NewPoint(x, y0), End: geo.NewPoint(x, y1)}}
	}
	moving := vertical(10, 20, 80)
	locked := []balanceBoundSegment{vertical(0, 20, 80), vertical(30, 20, 80)}
	var bounds balanceSegmentBounds
	check := func(known int, wantFloor, wantCeil float64, wantWork uint64) {
		t.Helper()
		before := guard.used
		floor, ceil, err := bounds.updateBound(moving, locked, known, nil, guard)
		if err != nil || floor != wantFloor || ceil != wantCeil || guard.used-before != wantWork {
			t.Fatalf("bounds (%g, %g), work %d, err %v", floor, ceil, guard.used-before, err)
		}
	}
	check(0, 0, 30, 2)
	locked = append(locked, vertical(15, 20, 80))
	check(2, 0, 15, 1)
	moving.segment.Start.X, moving.segment.End.X = 20, 20
	check(3, 15, 30, 3)

	// Flipping startBlocked/endBlocked on the same coordinates must invalidate
	// the cached bounds so segments inside segmentSpacingBuffer are re-evaluated.
	locked = append(locked, vertical(25, 0, 10))
	check(3, 15, 25, 1)
	moving.startBlocked = true
	check(4, 15, 30, 4)

	// A port sitting within balancePortTouchTolerance (0.5px) of a fractional
	// owner node face must still retain the owner node's own walls as bounds.
	node := layoutgraph.NewNode(1, 100, 37.5)
	node.TopLeft = geo.NewPoint(0, 0)
	dst := layoutgraph.NewNode(2, 100, 40)
	dst.TopLeft = geo.NewPoint(0, 80)
	edge := &layoutgraph.Edge{
		From:   node,
		To:     dst,
		Points: []*geo.Point{geo.NewPoint(50, 38), geo.NewPoint(50, 80)},
	}
	es := layoutgraph.NewEdgeSegment(edge.Points[0], edge.Points[1], edge)
	target := makeBalanceBoundSegment(es, true)
	assert.True(t, target.startBlocked)
	assert.True(t, target.endBlocked)
	walls := []balanceBoundSegment{
		vertical(0, 0, 37.5),
		vertical(100, 0, 37.5),
	}
	floor, ceil, err := balanceBoundSegmentBounds(target, walls, segmentSpacingBuffer, nil, guard)
	assert.NoError(t, err)
	assert.Equal(t, 0.0, floor)
	assert.Equal(t, 100.0, ceil)
}

// A wire on the left or top side of a cell has the gap before that cell to
// move in. Only the ends of the wire itself can lie on both sides of it.
func TestBalanceAlongCellSide(t *testing.T) {
	guard, err := newRouteWorkGuard(t.Context(), "BalanceEdgeSegments", maxRouteStageWorkUnits)
	assert.NoError(t, err)
	cell := layoutgraph.NewNode(1, 80, 80)
	own := layoutgraph.NewNode(2, 80, 80)
	for _, vertical := range []bool{true, false} {
		line := func(at, from, to float64) *geo.Segment {
			if vertical {
				return geo.NewSegment(geo.NewPoint(at, from), geo.NewPoint(at, to))
			}
			return geo.NewSegment(geo.NewPoint(from, at), geo.NewPoint(to, at))
		}
		walls := []balanceBoundSegment{{segment: line(80, 0, 80)}, {segment: line(100, 0, 80)}, {segment: line(180, 0, 80)}}
		walls[1].cellSide = true
		cell.TopLeft = walls[1].segment.Start
		for _, tc := range []struct {
			to          *layoutgraph.Node
			floor, ceil float64
		}{{own, 80, 100}, {cell, 100, 180}} {
			s := line(100, 0, 80)
			e := &layoutgraph.Edge{From: own, To: tc.to, Points: []*geo.Point{s.Start, s.End}}
			target := balanceBoundSegment{segment: s, edgeSegment: layoutgraph.NewEdgeSegment(s.Start, s.End, e)}
			floor, ceil, err := balanceBoundSegmentBounds(target, walls, segmentSpacingBuffer, nil, guard)
			assert.NoError(t, err)
			assert.Equal(t, [2]float64{tc.floor, tc.ceil}, [2]float64{floor, ceil}, "vertical %v, to cell %v", vertical, tc.to == cell)
		}
	}
}

// evenlyDistribute returns a list of positions of length num, where the values are evenly distributed between floor and ceiling
func evenlyDistribute(floor, ceil float64, num int) []float64 {
	out := make([]float64, 0)
	if num <= 0 || floor >= ceil {
		return out
	}
	increment := math.Floor((ceil - floor) / float64(num+1))
	if increment <= 0 {
		return out
	}
	out = make([]float64, 0, num)
	for i := 1; i <= num; i++ {
		out = append(out, floor+float64(i)*increment)
	}
	return out
}

func TestEvenlyDistribute(t *testing.T) {
	type testCase struct {
		floor float64
		ceil  float64
		num   int
	}
	cases := map[testCase][]float64{
		{0, 10, 1}:  {5},
		{0, 10, 2}:  {3, 6},
		{0, 5, 3}:   {1, 2, 3},
		{20, 40, 5}: {23, 26, 29, 32, 35},
		{0, 10, 0}:  {},
		{0, 10, -1}: {},
		// shouldn't infinite loop
		{-235, -234, 1}: {},
	}
	for tc, expectedVals := range cases {
		assert.Equal(t, expectedVals, evenlyDistribute(tc.floor, tc.ceil, tc.num))
	}
}

func TestFixClusterEdgeBranchingChoosesLowestCostPoint(t *testing.T) {
	g := layoutgraph.NewGraph()
	external := layoutgraph.NewNode(1, 10, 10)
	left := layoutgraph.NewNode(2, 10, 10)
	right := layoutgraph.NewNode(3, 10, 10)
	external.TopLeft = geo.NewPoint(10_000, 10_000)
	left.TopLeft = geo.NewPoint(11_000, 11_000)
	right.TopLeft = geo.NewPoint(12_000, 12_000)
	for _, n := range []*layoutgraph.Node{external, left, right} {
		g.AddNewNodeToContainer(nil, n)
	}

	cluster := &layoutgraph.Cluster{
		Vessel:             layoutgraph.NewNode(4, 10, 10),
		Nodes:              []*layoutgraph.Node{left, right},
		Arrangement:        layoutgraph.Row,
		DesiredArrangement: layoutgraph.Row,
		Graph:              g,
	}
	left.Cluster = cluster
	right.Cluster = cluster

	leftEdge := g.Connect(external, left)
	leftEdge.Points = []*geo.Point{
		geo.NewPoint(0, 0),
		geo.NewPoint(0, -10),
		geo.NewPoint(-100, -10),
		geo.NewPoint(-100, 100),
	}
	rightEdge := g.Connect(external, right)
	rightEdge.Points = []*geo.Point{
		geo.NewPoint(0, 0),
		geo.NewPoint(0, 10),
		geo.NewPoint(100, 10),
		geo.NewPoint(100, -5),
	}

	if err := FixClusterEdgeBranching(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	if leftEdge.Points[1].Y != 10 || rightEdge.Points[1].Y != 10 {
		t.Fatalf("branch point y coordinates = (%v, %v), want (10, 10)", leftEdge.Points[1].Y, rightEdge.Points[1].Y)
	}
}

func TestBounds(t *testing.T) {
	type testCase struct {
		line       *geo.Segment
		otherLines []*geo.Segment
		buffer     float64

		expectedFloor float64
		expectedCeil  float64
	}
	cases := []testCase{
		// Test basic horizontal direction
		{
			line: &geo.Segment{Start: geo.NewPoint(10, 0), End: geo.NewPoint(10, 10)},
			otherLines: []*geo.Segment{
				{Start: geo.NewPoint(0, 0), End: geo.NewPoint(0, 10)},
				{Start: geo.NewPoint(20, 0), End: geo.NewPoint(20, 10)},
			},
			buffer: 2,

			expectedFloor: 0,
			expectedCeil:  20,
		},
		// Test basic vertical direction
		{
			line: &geo.Segment{Start: geo.NewPoint(0, 10), End: geo.NewPoint(10, 10)},
			otherLines: []*geo.Segment{
				{Start: geo.NewPoint(0, 0), End: geo.NewPoint(10, 0)},
				{Start: geo.NewPoint(0, 20), End: geo.NewPoint(10, 20)},
			},
			buffer: 2,

			expectedFloor: 0,
			expectedCeil:  20,
		},
		// Test non-overlaps not considered
		{
			line: &geo.Segment{Start: geo.NewPoint(10, 0), End: geo.NewPoint(10, 10)},
			otherLines: []*geo.Segment{
				{Start: geo.NewPoint(0, 0), End: geo.NewPoint(0, 10)},
				{Start: geo.NewPoint(20, 0), End: geo.NewPoint(20, 10)},
				// Non overlaps
				{Start: geo.NewPoint(8, 100), End: geo.NewPoint(8, 110)},
				{Start: geo.NewPoint(18, -100), End: geo.NewPoint(18, -110)},
				{Start: geo.NewPoint(15, -2), End: geo.NewPoint(15, -12)},
			},
			buffer: 2,

			expectedFloor: 0,
			expectedCeil:  20,
		},
		// Test no lower bound
		{
			line: &geo.Segment{Start: geo.NewPoint(10, 0), End: geo.NewPoint(10, 10)},
			otherLines: []*geo.Segment{
				{Start: geo.NewPoint(21, 0), End: geo.NewPoint(21, 10)},
				{Start: geo.NewPoint(20, 0), End: geo.NewPoint(20, 10)},
			},
			buffer: 2,

			expectedFloor: math.Inf(-1),
			expectedCeil:  20,
		},
		// Test point (start = end)
		{
			line: &geo.Segment{Start: geo.NewPoint(10, 0), End: geo.NewPoint(10, 0)},
			otherLines: []*geo.Segment{
				{Start: geo.NewPoint(21, 0), End: geo.NewPoint(21, 10)},
				{Start: geo.NewPoint(20, 0), End: geo.NewPoint(20, 10)},
			},
			buffer: 2,

			expectedFloor: math.Inf(-1),
			expectedCeil:  math.Inf(0),
		},
	}
	for _, tc := range cases {
		actualFloor, actualCeil := tc.line.GetBounds(tc.otherLines, tc.buffer)
		assert.Equal(t, tc.expectedFloor, actualFloor)
		assert.Equal(t, tc.expectedCeil, actualCeil)
	}
}

// . ┌─────────────┐
// . │             │
// . │             │
// . │             │
// . └─┬───────────┘
// .   │
// .   │
// .   │
// .   │
// .   │
// .   ▼
// . ┌─────────────┐
// . │             │
// . │             │
// . │             │
// . └─────────────┘
func TestBalanceEdgeSegmentsSimpleSingle(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e1 := g.Connect(a, b)
	e1.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 2000},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, e1.Points[0].X, 500.0)
	assert.Equal(t, e1.Points[1].X, 500.0)
}

// . ┌─────────────┐
// . │             │
// . │             │
// . │             │
// . └─┬─┬─────────┘
// .   │ │
// .   │ │
// .   │ │
// .   │ │
// .   │ │
// .   ▼ ▼
// . ┌─────────────┐
// . │             │
// . │             │
// . │             │
// . └─────────────┘
func TestBalanceEdgeSegmentsSimpleDouble(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e1 := g.Connect(a, b)
	e1.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 2000},
	}

	e2 := g.Connect(a, b)
	e2.Points = []*geo.Point{
		{X: 3, Y: 1000},
		{X: 3, Y: 2000},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, math.Floor(1000/3.0), e1.Points[0].X)
	assert.Equal(t, math.Floor(1000/3.0), e1.Points[1].X)
	assert.Equal(t, math.Floor(1000*2/3.0), e2.Points[0].X)
	assert.Equal(t, math.Floor(1000*2/3.0), e2.Points[1].X)
}

// . ┌─────────────┐
// . │             │
// . │             │
// . │             │
// . └─┬───────────┘
// .   │ ▲
// .   │ │
// .   │ │
// .   │ │
// .   │ │
// .   ▼ │
// . ┌───┴─────────┐
// . │             │
// . │             │
// . │             │
// . └─────────────┘
func TestBalanceEdgeSegmentsSimpleDoubleOppositeDirections(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e1 := g.Connect(a, b)
	e1.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 2000},
	}

	e2 := g.Connect(b, a)
	e2.Points = []*geo.Point{
		{X: 3, Y: 2000},
		{X: 3, Y: 1000},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, math.Floor(1000/3.0), e1.Points[0].X)
	assert.Equal(t, math.Floor(1000/3.0), e1.Points[1].X)
	assert.Equal(t, math.Floor(1000*2/3.0), e2.Points[0].X)
	assert.Equal(t, math.Floor(1000*2/3.0), e2.Points[1].X)
}

// . ┌────────┐         ┌─────────┐
// . │        │         │         │
// . │        │         │         │
// . │        │         │         │
// . │        │         │         │
// . └┬───────┘         └┬────────┘
// .  │                  │
// .  │                  │
// .  │                  │
// .  │                  │
// .  ▼                  ▼
// . ┌─────────────────────────────┐
// . │                             │
// . │                             │
// . │                             │
// . │                             │
// . └─────────────────────────────┘
func TestBalanceEdgeSegmentsMultipleNodes(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 200, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 200, 1000)
	b.TopLeft = geo.NewPoint(500, 0)
	c := layoutgraph.NewNode(0, 1000, 1000)
	c.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)
	g.AddNodeUnchecked(c)

	e1 := g.Connect(a, c)
	e1.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 2000},
	}

	e2 := g.Connect(b, c)
	e2.Points = []*geo.Point{
		{X: 501, Y: 1000},
		{X: 501, Y: 2000},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, 100.0, e1.Points[0].X)
	assert.Equal(t, 100.0, e1.Points[1].X)
	assert.Equal(t, 600.0, e2.Points[0].X)
	assert.Equal(t, 600.0, e2.Points[1].X)
}

// . ┌───────┐
// . │       │
// . │       │
// . │       │
// . └─┬─────┘
// .   │
// .   │
// .   │
// .   └──┐
// .      │
// .      ▼
// . ┌────────┐
// . │        │
// . │        │
// . │        │
// . └────────┘
func TestBalanceEdgeSegmentsSingleBendy(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e := g.Connect(a, b)
	e.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 1300},
		{X: 300, Y: 1300},
		{X: 300, Y: 2000},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, 500.0, e.Points[0].X)
	assert.Equal(t, 500.0, e.Points[1].X)
	assert.Equal(t, 500.0, e.Points[2].X)
}

// . ┌──────┐              ┌──────┐
// . │      ├──────┐┌──────┤      │
// . │  a   │      ││      │   c  │
// . └──────┘      ││      └──────┘
// .               ││
// .               ││
// .               ││
// .               ││
// . ┌──────┐      ││      ┌──────┐
// . │      │      ││      │      │
// . │  b   │◄─────┘└─────►│   d  │
// . └──────┘              └──────┘
func TestBalanceEdgeSegmentsBackToBack(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e1 := g.Connect(a, b)
	e1.Points = []*geo.Point{
		{X: 1000, Y: 500},
		{X: 1450, Y: 500},
		{X: 1450, Y: 2400},
		{X: 1000, Y: 2400},
	}

	c := layoutgraph.NewNode(0, 1000, 1000)
	c.TopLeft = geo.NewPoint(2000, 0)
	d := layoutgraph.NewNode(0, 1000, 1000)
	d.TopLeft = geo.NewPoint(2000, 2000)
	g.AddNodeUnchecked(c)
	g.AddNodeUnchecked(d)

	e2 := g.Connect(c, d)
	e2.Points = []*geo.Point{
		{X: 2000, Y: 500},
		{X: 1500, Y: 500},
		{X: 1500, Y: 2500},
		{X: 2000, Y: 2500},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, *geo.NewPoint(1000, 500), *e1.Points[0])
	assert.Equal(t, *geo.NewPoint(1000+math.Floor(1000/3.0), 500), *e1.Points[1])
	assert.Equal(t, *geo.NewPoint(1000+math.Floor(1000/3.0), 2500), *e1.Points[2])
	assert.Equal(t, *geo.NewPoint(1000, 2500), *e1.Points[3])

	assert.Equal(t, *geo.NewPoint(2000, 500), *e2.Points[0])
	assert.Equal(t, *geo.NewPoint(1000+2*math.Floor(1000/3.0), 500), *e2.Points[1])
	assert.Equal(t, *geo.NewPoint(1000+2*math.Floor(1000/3.0), 2500), *e2.Points[2])
	assert.Equal(t, *geo.NewPoint(2000, 2500), *e2.Points[3])
}

// . ┌───────┐
// . │       │
// . │       │◄─────────────────┐
// . │  a    │                  │
// . │       │                  │
// . └───────┘                  │
// .                            │        ┌────────────────────────┐
// .                            │        │                        │
// .                            │        │                        │
// .                            │        │                        │
// .                            │        │                        │
// .  ┌──────┐                  │        │                        │
// .  │      │                  │        │                        │
// .  │ c    │◄─────────────────┼──┐     │                        │
// .  │      │                  │  │     │                        │
// .  └──────┘                  │  │     │                        │
// .                            │  │     │           f            │
// .                            │  │     │                        │
// .  ┌──────┐                  │  │     │                        │
// .  │      ├──────────────────┘  │     │                        │
// .  │ b    │                     │     │                        │
// .  └──────┘     ┌──────┐        │     │                        │
// .               │      │        │     │                        │
// .               │   e  │        │     │                        │
// .               │      │        │     │                        │
// .               └──────┘        │     │                        │
// .                               │     │                        │
// .                               │     │                        │
// .                               │     └────────────────────────┘
// .  ┌───────┐                    │
// .  │       │                    │
// .  │ d     ├────────────────────┘
// .  │       │
// .  └───────┘

func TestBalanceEdgeSegmentsMultipleRanges(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 6000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e1 := g.Connect(a, b)
	e1.Points = []*geo.Point{
		{X: 1000, Y: 500},
		{X: 1600, Y: 500},
		{X: 1600, Y: 6200},
		{X: 1000, Y: 6200},
	}

	c := layoutgraph.NewNode(0, 1000, 1000)
	c.TopLeft = geo.NewPoint(0, 3000)
	d := layoutgraph.NewNode(0, 1000, 1000)
	d.TopLeft = geo.NewPoint(0, 10000)
	g.AddNodeUnchecked(c)
	g.AddNodeUnchecked(d)

	e2 := g.Connect(c, d)
	e2.Points = []*geo.Point{
		{X: 1000, Y: 3500},
		{X: 2640, Y: 3500},
		{X: 2640, Y: 10500},
		{X: 1000, Y: 10500},
	}

	e := layoutgraph.NewNode(0, 1000, 1000)
	e.TopLeft = geo.NewPoint(1000, 7500)
	g.AddNodeUnchecked(e)

	f := layoutgraph.NewNode(0, 1000, 10000)
	f.TopLeft = geo.NewPoint(5000, 0)
	g.AddNodeUnchecked(f)

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, *geo.NewPoint(c.TopLeft.X+c.Width, math.Floor(c.TopLeft.Y+c.Height/2.0)), *e2.Points[0])
	assert.Equal(t, *geo.NewPoint(math.Floor((e.TopLeft.X+e.Width+f.TopLeft.X)/2.0), math.Floor(c.TopLeft.Y+c.Height/2.0)), *e2.Points[1])
	assert.Equal(t, *geo.NewPoint(math.Floor((e.TopLeft.X+e.Width+f.TopLeft.X)/2.0), math.Floor(d.TopLeft.Y+d.Height/2.0)), *e2.Points[2])
	assert.Equal(t, *geo.NewPoint(d.TopLeft.X+d.Width, math.Floor(d.TopLeft.Y+d.Height/2.0)), *e2.Points[3])

	assert.Equal(t, *geo.NewPoint(a.TopLeft.X+c.Width, math.Floor(a.TopLeft.Y+a.Height/2.0)), *e1.Points[0])
	assert.Equal(t, *geo.NewPoint(math.Floor((a.TopLeft.X+a.Width+e2.Points[1].X)/2.0), math.Floor(a.TopLeft.Y+a.Height/2.0)), *e1.Points[1])
	assert.Equal(t, *geo.NewPoint(math.Floor((a.TopLeft.X+a.Width+e2.Points[1].X)/2.0), math.Floor(b.TopLeft.Y+b.Height/2.0)), *e1.Points[2])
	assert.Equal(t, *geo.NewPoint(b.TopLeft.X+d.Width, math.Floor(b.TopLeft.Y+b.Height/2.0)), *e1.Points[3])
}

// 2 going down, 1 going up
// . ┌─────────────┐
// . │             │
// . │             │
// . │             │
// . └─┬───────────┘
// .   │ ▲
// .   │ │
// .   │ │
// .   │ │
// .   │ │
// .   ▼ │
// . ┌───┴─────────┐
// . │             │
// . │             │
// . │             │
// . └─────────────┘
func TestBalanceEdgeSegmentsSharedRoutes(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	e1 := g.Connect(a, b)
	e1.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 2000},
	}
	e2 := g.Connect(a, b)
	e2.Points = []*geo.Point{
		{X: 1, Y: 1000},
		{X: 1, Y: 2000},
	}

	e3 := g.Connect(b, a)
	e3.Points = []*geo.Point{
		{X: 3, Y: 2000},
		{X: 3, Y: 1000},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, math.Floor(1000/3.0), e1.Points[0].X)
	assert.Equal(t, math.Floor(1000/3.0), e1.Points[1].X)
	assert.Equal(t, math.Floor(1000/3.0), e2.Points[0].X)
	assert.Equal(t, math.Floor(1000/3.0), e2.Points[1].X)

	assert.Equal(t, math.Floor(1000*2/3.0), e3.Points[0].X)
	assert.Equal(t, math.Floor(1000*2/3.0), e3.Points[1].X)
}

// a-b has smaller range of motion, but when it moves, it should also move its shared route, a-c
// and then when a-c rebalances, it shouldn't treat a-b as a boundary that it needs to move away from
// .           ┌───────────────┐
// .           │               │
// .           │       a       │
// .           │               │
// .           └───────┬───────┘
// .                   │
// . ┌────┐            │
// . │    │            │
// . │ c  │◄───────────┤
// . └────┘            │
// .                   ▼
// .                 ┌──────┐
// .                 │      │
// .                 │  b   │
// .                 │      │
// .                 └──────┘
func TestBalanceEdgeSegmentsSharedRoutesDifferentRanges(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 3000, 1000)
	a.TopLeft = geo.NewPoint(4000, 0)
	b := layoutgraph.NewNode(0, 1000, 1000)
	b.TopLeft = geo.NewPoint(4500, 4000)
	c := layoutgraph.NewNode(0, 1000, 1000)
	c.TopLeft = geo.NewPoint(0, 2000)
	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)
	g.AddNodeUnchecked(c)

	ab := g.Connect(a, b)
	ab.Points = []*geo.Point{
		{X: b.TopLeft.X + 10, Y: a.TopLeft.Y + a.Height},
		{X: b.TopLeft.X + 10, Y: b.TopLeft.Y},
	}

	ac := g.Connect(a, c)
	ac.Points = []*geo.Point{
		{X: b.TopLeft.X + 10, Y: a.TopLeft.Y + a.Height},
		{X: b.TopLeft.X + 10, Y: c.TopLeft.Y + math.Round(c.Height/2)},
		{X: c.TopLeft.X + c.Width, Y: c.TopLeft.Y + math.Round(c.Height/2)},
	}

	err := BalanceEdgeSegments(ctx, g)
	if err != nil {
		t.Fatal(err)
	}

	assert.Equal(t, *geo.NewPoint(b.TopLeft.X+math.Round(b.Width/2), a.TopLeft.Y+a.Height), *ab.Points[0])
	assert.Equal(t, *geo.NewPoint(b.TopLeft.X+math.Round(b.Width/2), b.TopLeft.Y), *ab.Points[1])

	assert.Equal(t, *geo.NewPoint(b.TopLeft.X+math.Round(b.Width/2), a.TopLeft.Y+a.Height), *ac.Points[0])
	assert.Equal(t, *geo.NewPoint(b.TopLeft.X+math.Round(b.Width/2), c.TopLeft.Y+math.Round(c.Height/2)), *ac.Points[1])
	assert.Equal(t, *geo.NewPoint(c.TopLeft.X+c.Width, c.TopLeft.Y+math.Round(c.Height/2)), *ac.Points[2])
}

func TestClusterBalancing(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)

	a := layoutgraph.NewNode(1, 215, 126)
	a.TopLeft = geo.NewPoint(1349, 1232)

	b := layoutgraph.NewNode(2, 162, 126)
	b.TopLeft = geo.NewPoint(1376, 1421)

	c := layoutgraph.NewNode(3, 139, 126)
	c.TopLeft = geo.NewPoint(1387, 1610)

	d := layoutgraph.NewNode(4, 160, 126)
	d.TopLeft = geo.NewPoint(1000, 1275)

	e := layoutgraph.NewNode(5, 160, 126)
	e.TopLeft = geo.NewPoint(1000, 1421)

	f := layoutgraph.NewNode(6, 160, 126)
	f.TopLeft = geo.NewPoint(1000, 1567)

	graph := layoutgraph.NewGraph()
	for _, n := range []*layoutgraph.Node{a, b, c, d, e, f} {
		graph.AddNewNodeToContainer(nil, n)
	}

	ab := graph.Connect(a, b)
	ab.Points = []*geo.Point{geo.NewPoint(1457, 1358), geo.NewPoint(1457, 1421)}
	ab.TargetArrowhead = layoutgraph.TriangleArrowhead

	cb := graph.Connect(c, b)
	cb.Points = []*geo.Point{geo.NewPoint(1457, 1610), geo.NewPoint(1457, 1547)}
	cb.SourceArrowhead = layoutgraph.TriangleArrowhead

	bd := graph.Connect(b, d)
	bd.Points = []*geo.Point{geo.NewPoint(1376, 1484), geo.NewPoint(1268, 1484), geo.NewPoint(1268, 1338), geo.NewPoint(1160, 1338)}
	bd.SourceArrowhead = layoutgraph.TriangleArrowhead
	bd.TargetArrowhead = layoutgraph.TriangleArrowhead

	be := graph.Connect(b, e)
	be.Points = []*geo.Point{geo.NewPoint(1376, 1484), geo.NewPoint(1160, 1484)}
	be.SourceArrowhead = layoutgraph.TriangleArrowhead
	be.TargetArrowhead = layoutgraph.TriangleArrowhead

	bf := graph.Connect(b, f)
	bf.Points = []*geo.Point{geo.NewPoint(1376, 1484), geo.NewPoint(1268, 1484), geo.NewPoint(1268, 1630), geo.NewPoint(1160, 1630)}
	bf.SourceArrowhead = layoutgraph.TriangleArrowhead
	bf.TargetArrowhead = layoutgraph.TriangleArrowhead

	graph.CellSize = 215

	vessel := layoutgraph.NewNode(8, 160, 418)
	vessel.TopLeft = geo.NewPoint(0, 275)

	cluster := &layoutgraph.Cluster{
		Vessel:             vessel,
		Nodes:              []*layoutgraph.Node{d, e, f},
		Arrangement:        layoutgraph.Column,
		DesiredArrangement: layoutgraph.Column,
		EdgeAbductions: []*layoutgraph.EdgeAbduction{
			{Edge: bd, CurrentFrom: b, OriginallyTo: d, CurrentTo: vessel},
			{Edge: be, CurrentFrom: b, OriginallyTo: e, CurrentTo: vessel},
			{Edge: bf, CurrentFrom: b, OriginallyTo: f, CurrentTo: vessel},
		},
		Container: nil,
		FixedSize: false,
		Padding:   20,
	}
	graph.Clusters = map[*layoutgraph.Node]*layoutgraph.Cluster{
		vessel: cluster,
	}
	for _, n := range cluster.Nodes {
		n.Cluster = cluster
	}

	err := BalanceEdgeSegments(ctx, graph)
	if err != nil {
		t.Fatal(err)
	}

	distributionVals := evenlyDistribute(f.TopLeft.X+f.Width, a.TopLeft.X, 1)
	assert.Equal(t, len(distributionVals), 1)
	assert.Equal(t, distributionVals[0], bf.Points[1].X)
	assert.Equal(t, distributionVals[0], bf.Points[2].X)
}

func TestBalanceEdgeSegmentsDoesNotMergeOnePixelApartTracks(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)

	t.Run("vertical_tracks_1px_apart", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		d := layoutgraph.NewNode(1, 54, 66)
		d.TopLeft = geo.NewPoint(0, 156)
		b := layoutgraph.NewNode(2, 54, 66)
		b.TopLeft = geo.NewPoint(204, 156)
		e := layoutgraph.NewNode(3, 53, 66)
		e.TopLeft = geo.NewPoint(0, 312)
		c := layoutgraph.NewNode(4, 53, 66)
		c.TopLeft = geo.NewPoint(205, 312)
		for _, n := range []*layoutgraph.Node{d, b, e, c} {
			g.AddNewNodeToContainer(nil, n)
		}

		de := g.Connect(d, e)
		de.TargetArrowhead = layoutgraph.TriangleArrowhead
		de.Points = []*geo.Point{geo.NewPoint(27, 222), geo.NewPoint(27, 312)}

		be := g.Connect(b, e)
		be.TargetArrowhead = layoutgraph.TriangleArrowhead
		be.Points = []*geo.Point{
			geo.NewPoint(218, 222),
			geo.NewPoint(218, 252),
			geo.NewPoint(40, 252),
			geo.NewPoint(40, 312),
		}

		dc := g.Connect(d, c)
		dc.TargetArrowhead = layoutgraph.TriangleArrowhead
		dc.Points = []*geo.Point{
			geo.NewPoint(41, 222),
			geo.NewPoint(41, 272),
			geo.NewPoint(218, 272),
			geo.NewPoint(218, 312),
		}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}

		if overlap := balanceCollinearOverlap(be.Points[2], be.Points[3], dc.Points[0], dc.Points[1]); overlap > 0 {
			t.Fatalf("BalanceEdgeSegments fused 1px-apart disjoint tracks onto X=%.0f (overlap=%.1f): b->e=%v d->c=%v",
				be.Points[2].X, overlap, be.Points, dc.Points)
		}
		if be.Points[2].X == dc.Points[0].X {
			t.Fatalf("expected distinct X coordinates for b->e and d->c, both landed at %.1f", be.Points[2].X)
		}
	})

	t.Run("horizontal_tracks_1px_apart", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		d := layoutgraph.NewNode(1, 66, 54)
		d.TopLeft = geo.NewPoint(156, 0)
		b := layoutgraph.NewNode(2, 66, 54)
		b.TopLeft = geo.NewPoint(156, 204)
		e := layoutgraph.NewNode(3, 66, 53)
		e.TopLeft = geo.NewPoint(312, 0)
		c := layoutgraph.NewNode(4, 66, 53)
		c.TopLeft = geo.NewPoint(312, 205)
		for _, n := range []*layoutgraph.Node{d, b, e, c} {
			g.AddNewNodeToContainer(nil, n)
		}

		de := g.Connect(d, e)
		de.TargetArrowhead = layoutgraph.TriangleArrowhead
		de.Points = []*geo.Point{geo.NewPoint(222, 27), geo.NewPoint(312, 27)}

		be := g.Connect(b, e)
		be.TargetArrowhead = layoutgraph.TriangleArrowhead
		be.Points = []*geo.Point{
			geo.NewPoint(222, 218),
			geo.NewPoint(252, 218),
			geo.NewPoint(252, 40),
			geo.NewPoint(312, 40),
		}

		dc := g.Connect(d, c)
		dc.TargetArrowhead = layoutgraph.TriangleArrowhead
		dc.Points = []*geo.Point{
			geo.NewPoint(222, 41),
			geo.NewPoint(272, 41),
			geo.NewPoint(272, 218),
			geo.NewPoint(312, 218),
		}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}

		if overlap := balanceCollinearOverlap(be.Points[2], be.Points[3], dc.Points[0], dc.Points[1]); overlap > 0 {
			t.Fatalf("BalanceEdgeSegments fused 1px-apart disjoint horizontal tracks onto Y=%.0f (overlap=%.1f): b->e=%v d->c=%v",
				be.Points[2].Y, overlap, be.Points, dc.Points)
		}
		if be.Points[2].Y == dc.Points[0].Y {
			t.Fatalf("expected distinct Y coordinates for b->e and d->c, both landed at %.1f", be.Points[2].Y)
		}
	})
}

func TestBalanceEdgeSegmentsDoesNotCollideAcrossShortNode(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)

	t.Run("vertical_varying_widths_short_nodes", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		// 37px-tall nodes (< segmentSpacingBuffer=40) centered at X=140.5.
		a := layoutgraph.NewNode(1, 211, 37)
		a.TopLeft = geo.NewPoint(35, 0)
		b := layoutgraph.NewNode(2, 281, 37)
		b.TopLeft = geo.NewPoint(0, 79)
		c := layoutgraph.NewNode(3, 237, 37)
		c.TopLeft = geo.NewPoint(22, 158)
		d := layoutgraph.NewNode(4, 211, 37)
		d.TopLeft = geo.NewPoint(35, 237)
		for _, n := range []*layoutgraph.Node{a, b, c, d} {
			g.AddNewNodeToContainer(nil, n)
		}

		ab := g.Connect(a, b)
		ab.Points = []*geo.Point{geo.NewPoint(141, 37), geo.NewPoint(141, 79)}
		bc := g.Connect(b, c)
		bc.Points = []*geo.Point{geo.NewPoint(141, 116), geo.NewPoint(141, 158)}
		cd := g.Connect(c, d)
		cd.Points = []*geo.Point{geo.NewPoint(141, 195), geo.NewPoint(141, 237)}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		for name, e := range map[string]*layoutgraph.Edge{"a->b": ab, "b->c": bc, "c->d": cd} {
			assert.Equal(t, 140.0, e.Points[0].X, "%s start X", name)
			assert.Equal(t, 140.0, e.Points[1].X, "%s end X", name)
		}
	})

	t.Run("vertical_equal_widths_short_nodes_not_bundled", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 200, 37)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(2, 200, 37)
		b.TopLeft = geo.NewPoint(0, 79)
		c := layoutgraph.NewNode(3, 200, 37)
		c.TopLeft = geo.NewPoint(0, 158)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(nil, n)
		}

		ab := g.Connect(a, b)
		ab.Points = []*geo.Point{geo.NewPoint(80, 37), geo.NewPoint(80, 79)}
		bc := g.Connect(b, c)
		bc.Points = []*geo.Point{geo.NewPoint(120, 116), geo.NewPoint(120, 158)}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		assert.Equal(t, 100.0, ab.Points[0].X)
		assert.Equal(t, 100.0, ab.Points[1].X)
		assert.Equal(t, 100.0, bc.Points[0].X)
		assert.Equal(t, 100.0, bc.Points[1].X)
	})

	t.Run("parallel_edges_same_gap_still_distribute_without_affecting_next_gap", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 300, 37)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(2, 300, 37)
		b.TopLeft = geo.NewPoint(0, 79)
		c := layoutgraph.NewNode(3, 300, 37)
		c.TopLeft = geo.NewPoint(0, 158)
		for _, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(nil, n)
		}

		ab1 := g.Connect(a, b)
		ab1.Points = []*geo.Point{geo.NewPoint(100, 37), geo.NewPoint(100, 79)}
		ab2 := g.Connect(a, b)
		ab2.Points = []*geo.Point{geo.NewPoint(200, 37), geo.NewPoint(200, 79)}
		bc := g.Connect(b, c)
		bc.Points = []*geo.Point{geo.NewPoint(100, 116), geo.NewPoint(100, 158)}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		assert.Equal(t, 100.0, ab1.Points[0].X)
		assert.Equal(t, 200.0, ab2.Points[0].X)
		assert.Equal(t, 150.0, bc.Points[0].X)
		assert.Equal(t, 150.0, bc.Points[1].X)
	})

	t.Run("horizontal_varying_heights_narrow_nodes", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 37, 200)
		a.TopLeft = geo.NewPoint(0, 40)
		b := layoutgraph.NewNode(2, 37, 280)
		b.TopLeft = geo.NewPoint(79, 0)
		c := layoutgraph.NewNode(3, 37, 240)
		c.TopLeft = geo.NewPoint(158, 20)
		d := layoutgraph.NewNode(4, 37, 200)
		d.TopLeft = geo.NewPoint(237, 40)
		for _, n := range []*layoutgraph.Node{a, b, c, d} {
			g.AddNewNodeToContainer(nil, n)
		}

		ab := g.Connect(a, b)
		ab.Points = []*geo.Point{geo.NewPoint(37, 141), geo.NewPoint(79, 141)}
		bc := g.Connect(b, c)
		bc.Points = []*geo.Point{geo.NewPoint(116, 141), geo.NewPoint(158, 141)}
		cd := g.Connect(c, d)
		cd.Points = []*geo.Point{geo.NewPoint(195, 141), geo.NewPoint(237, 141)}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		for name, e := range map[string]*layoutgraph.Edge{"a->b": ab, "b->c": bc, "c->d": cd} {
			assert.Equal(t, 140.0, e.Points[0].Y, "%s start Y", name)
			assert.Equal(t, 140.0, e.Points[1].Y, "%s end Y", name)
		}
	})
}

func TestBalanceEdgeSegmentsOpenSideBounds(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)

	t.Run("asymmetric_corner_setback", func(t *testing.T) {
		// Models regression/disconnect_direction_right with compact 44px nodes:
		// container wall a.top = 92 squeezes against c.d's bottom corner at y = 104.
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 159, 164)
		a.TopLeft = geo.NewPoint(0, 92)
		b := layoutgraph.NewNode(2, 39, 44)
		b.TopLeft = geo.NewPoint(60, 152)
		d := layoutgraph.NewNode(3, 40, 44)
		d.TopLeft = geo.NewPoint(278, 60)
		g.AddNewNodeToContainer(nil, a)
		g.AddNewNodeToContainer(a, b)
		g.AddNewNodeToContainer(nil, d)

		e := g.Connect(b, d)
		e.Points = []*geo.Point{
			geo.NewPoint(79, 152),
			geo.NewPoint(79, 93),
			geo.NewPoint(278, 93),
		}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		// Without open-side clamping, [92, 104] balances to y = 98 (6px from corner).
		// With the closed corner margin (y > 96) excluded, y clamps to 96 (8px clear).
		assert.Equal(t, 96.0, e.Points[2].Y)
		assert.Equal(t, 96.0, e.Points[1].Y)
	})

	t.Run("high_multiplicity_bundle", func(t *testing.T) {
		// 20 parallel edges on a 400px face: raw evenlyDistribute(0, 400, 20)
		// places the first port at x = 19 (4.75% < 5%). Open-side redistribution
		// must keep every port inside [20, 380] while remaining distinct.
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 400, 60)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(2, 400, 60)
		b.TopLeft = geo.NewPoint(0, 200)
		g.AddNodeUnchecked(a)
		g.AddNodeUnchecked(b)

		edges := make([]*layoutgraph.Edge, 20)
		for i := range edges {
			x := 20.0 + float64(i)*18.0
			e := g.Connect(a, b)
			e.Points = []*geo.Point{geo.NewPoint(x, 60), geo.NewPoint(x, 200)}
			edges[i] = e
		}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		prev := -1.0
		for i, e := range edges {
			x := e.Points[0].X
			assert.Equal(t, x, e.Points[1].X, "edge %d must remain straight", i)
			assert.GreaterOrEqual(t, x, 20.0, "edge %d left of 5%% open bound", i)
			assert.LessOrEqual(t, x, 380.0, "edge %d right of 95%% open bound", i)
			assert.Greater(t, x, prev, "edge %d must remain strictly distinct", i)
			prev = x
		}
	})

	t.Run("narrow_to_wide_clamps_into_open_side", func(t *testing.T) {
		// Narrow node [0, 80] above wide node [0, 1000]: midpoint x = 40 is only 4%
		// of the wide node, so balancing must move into the shared open span [50, 72].
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 80, 100)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(2, 1000, 100)
		b.TopLeft = geo.NewPoint(0, 200)
		g.AddNodeUnchecked(a)
		g.AddNodeUnchecked(b)

		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(60, 100), geo.NewPoint(60, 200)}

		if err := BalanceEdgeSegments(ctx, g); err != nil {
			t.Fatal(err)
		}
		assert.Equal(t, e.Points[0].X, e.Points[1].X)
		assert.GreaterOrEqual(t, e.Points[0].X, 50.0)
		assert.LessOrEqual(t, e.Points[0].X, 72.0)
	})
}
