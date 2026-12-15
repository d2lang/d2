package routing

import (
	"context"
	"errors"
	"testing"
)

// Start at target center 0, whose only port is 1. The span 1--2
// crosses a wire. The point 3, directly above 2, is occupied.
func TestCrossingBound(t *testing.T) {
	g := &ovgSearchGraph{
		nodes: []ovgSearchNode{
			{adjStart: 0, adjEnd: 1, flags: ovgNodeFlagCenter},
			{adjStart: 1, adjEnd: 3, flags: ovgNodeFlagPort},
			{adjStart: 3, adjEnd: 5, flags: ovgNodeFlagContainer, containerID: 1},
			{adjStart: 5, adjEnd: 6},
		},
		adjEdges: []ovgSearchAdj{
			{toIdxFlags: 1 | ovgAdjFlagHoriz, edgeIdx: 0},
			{toIdxFlags: uint32(ovgNodeFlagCenter)<<ovgAdjFlagShift | ovgAdjFlagHoriz, edgeIdx: 0},
			{toIdxFlags: 2 | ovgAdjFlagHoriz, edgeIdx: 1},
			{toIdxFlags: 1 | ovgAdjFlagHoriz, edgeIdx: 1},
			{toIdxFlags: 3 | ovgAdjFlagVert, edgeIdx: 2},
			{toIdxFlags: 2 | ovgAdjFlagVert, edgeIdx: 2},
		},
	}
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	price := func(uint32) uint8 { return turnUnit + 1 }
	occupied := func(i int32) (bool, error) { return i == 3, nil }
	var s barrierScratch
	build := func(blocked uint64, crossed []uint16) error {
		return s.build(g, 0, blocked, crossed, []int32{0, 0, 0, 3}, price, occupied, guard)
	}
	if err := build(0, []uint16{0, 1, 0}); err != nil {
		t.Fatal(err)
	}
	b := portBounds{barriers: s.points, limit: 100}
	for i, want := range [][2]float64{{5, 5}, {1, 1}, {3.5, 2.5}, {5, 5}} {
		for j, v := range want {
			if got := b.refine(0, 0, &g.nodes[i], int32(i), j == horizontalRun, false, 1); got != v {
				t.Errorf("point %d axis %d got %g want %g", i, j, got, v)
			}
		}
	}
	if got := b.refine(0, 0, &g.nodes[3], 3, true, true, 1); got != 5 {
		t.Fatalf("missed capped cost: %g", got)
	}
	b.limit = 2
	if got := b.refine(0, 9, &g.nodes[3], 3, true, false, 1); got != 11 {
		t.Fatalf("ignored sharing cap: %g", got)
	}
	if err := build(1<<1, nil); err != nil {
		t.Fatal(err)
	}
	if s.points[3].marks != [2]uint8{} {
		t.Fatal("reached point through blocked container")
	}
	if s.points[2].marks[horizontalRun] != barrierHorizon-barrierUnit {
		t.Fatal("carried a crossing over from the previous search")
	}
	if err := build(0, nil); err != nil {
		t.Fatal(err)
	}
	b.limit = 100
	if got := b.refine(0, 0, &g.nodes[3], 3, true, true, 1); got != 3.5 {
		t.Fatalf("first span charged for a bend: %g", got)
	}
	guard.limit = guard.used + 1
	if err := build(0, nil); !errors.Is(err, errRouteSearchWorkLimit) {
		t.Fatalf("got %v, want work limit", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	guard, err = newRouteSearchWorkGuard(ctx, Default, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := build(0, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
}

func TestCrossingBoundReprice(t *testing.T) {
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, 1000)
	if err != nil {
		t.Fatal(err)
	}
	g := &ovgSearchGraph{nodes: make([]ovgSearchNode, 6)}
	b := &portBounds{barriers: make([]barrierPoint, 6), limit: 100}
	states := make([]searchNodeState, 6)
	var pq searchPriorityQueue
	for i, turns := range []uint8{4, 1, 2, 1, 3, 5} {
		b.barriers[i].marks[horizontalRun] = barrierHorizon - turns*barrierUnit
		states[i].horizontalDistance = 10
		if _, err := pq.push(10, int32(i), true, guard); err != nil {
			t.Fatal(err)
		}
	}
	// The target (5) keeps its priority. Among equal revised bounds
	// the first insertion still wins.
	if err := pq.reprice(states, g, -1, 5, b, 1, guard); err != nil {
		t.Fatal(err)
	}
	for i, item := range pq.items[1:] {
		if pq.heapIndex[item.entryID] != int32(i+1) {
			t.Fatal("stale heap index")
		}
	}
	for _, want := range []int32{5, 1, 3, 2, 4, 0} {
		if got, _, _, err := pq.pop(guard); err != nil || got != want {
			t.Fatalf("got %d (%v), want %d", got, err, want)
		}
	}
}
