package routing

import (
	"reflect"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

// Routers sharing one OVG's grid lines must see the lines a router building
// its own would, and be charged exactly the units building them charges.
func TestSharedCrossingIndexMatchesOwnIndex(t *testing.T) {
	for _, size := range []int{0, 1, 2, 5, 12} {
		ovg := NewOVG(nil)
		node := func(x, y float64) *OVGNode { return NewOVGNode(geo.NewPoint(x, y)) }
		for i := range size {
			axis := float64(i) + 0.5
			ovg.Connect(node(0, axis), node(12, axis))
			ovg.Connect(node(axis, 12), node(axis, 0))
			ovg.Connect(node(axis, axis), node(axis, axis+3))
			ovg.Connect(node(axis+1, axis), node(axis+2, axis))
		}
		newGuard := func() *routeSearchWorkGuard {
			guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			return guard
		}
		ownGuard := newGuard()
		own, err := newOVGCrossingIndex(ovg, ownGuard)
		if err != nil {
			t.Fatal(err)
		}
		var shared ovgRouterShared
		for router := range 3 {
			guard := newGuard()
			index, err := newSharedOVGCrossingIndex(ovg, &shared, guard)
			if err != nil {
				t.Fatal(err)
			}
			if guard.used != ownGuard.used {
				t.Fatalf("size %d router %d: charged %d units, building charges %d", size, router, guard.used, ownGuard.used)
			}
			if !reflect.DeepEqual(index.horizontal, own.horizontal) || !reflect.DeepEqual(index.vertical, own.vertical) {
				t.Fatalf("size %d router %d: grid lines differ", size, router)
			}
			if index.crossedCount() != 0 {
				t.Fatalf("size %d router %d: crossing set is not empty", size, router)
			}
		}
		shared.releaseLines()
		if shared.buffers != nil || shared.horizontal != nil || shared.vertical != nil || shared.ovg != nil {
			t.Fatal("retained a released grid")
		}
	}
}

// Label hit lists are cached per OVG edge index; an edge outside the OVG's
// list falls back to a map. Both must equal a direct scan.
func TestRouteLabelBoxesHitsMatchScan(t *testing.T) {
	ovg := NewOVG(nil)
	node := func(x, y float64) *OVGNode { return NewOVGNode(geo.NewPoint(x, y)) }
	for i := range 10 {
		axis := float64(i) * 10
		ovg.Connect(node(-5, axis), node(105, axis))
		ovg.Connect(node(axis, -5), node(axis, 105))
	}
	extra := NewOVGEdge(node(0, 0), node(100, 100))
	boxes := &routeLabelBoxes{edges: ovg.Edges, spans: make([]routeLabelHitSpan, len(ovg.Edges))}
	for i := range boxes.spans {
		boxes.spans[i].count = -1
	}
	for i := range 7 {
		box := geo.Box{TopLeft: geo.NewPoint(float64(i)*13, float64(i)*9), Width: 12, Height: 7}
		boxes.nodes = append(boxes.nodes, nil)
		boxes.boxes = append(boxes.boxes, box)
		boxes.bounds = append(boxes.bounds, routeLabelBoxBounds{
			left: box.TopLeft.X, right: box.TopLeft.X + box.Width,
			top: box.TopLeft.Y, bottom: box.TopLeft.Y + box.Height, valid: true,
		})
	}
	for round := range 2 {
		for _, edge := range append(append([]*OVGEdge{}, ovg.Edges...), extra) {
			var want []int32
			for i := range boxes.boxes {
				if segmentIntersectsBox(edge.From.Point, edge.To.Point, &boxes.boxes[i]) {
					want = append(want, int32(i))
				}
			}
			got, work := boxes.hitsFor(edge)
			expected := len(boxes.boxes)
			if round != 0 {
				expected = 1
			}
			if work != expected {
				t.Fatalf("round %d: work %d, want %d", round, work, expected)
			}
			if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
				t.Fatalf("round %d edge %v-%v: hits %v, want %v", round, edge.From.Point, edge.To.Point, got, want)
			}
		}
	}
}

// Reusing the coordinate scratch for the other axis must not disturb
// the first axis, including when successive graphs shrink or grow.
func TestCrossingIndexStorage(t *testing.T) {
	var buffers gridBuffers
	node := func(x, y float64) *OVGNode { return NewOVGNode(geo.NewPoint(x, y)) }
	for _, size := range []int{90, 2, 0, 1, 129, 17} {
		ovg := NewOVG(nil)
		for i := size - 1; i >= 0; i-- {
			at := float64(i) - 5.5
			ovg.Connect(node(10, at), node(3, at))
			ovg.Connect(node(1, at), node(2, at))
			if i%2 == 0 {
				ovg.Connect(node(at, 7), node(at, 4))
			}
		}
		guard, err := newRouteSearchWorkGuard(t.Context(), Default, maxRouteSearchWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		idx, err := newOVGCrossingIndexWithScratch(ovg, nil, guard, &buffers)
		if err != nil {
			t.Fatal(err)
		}
		if len(idx.horizontal) != size || len(idx.vertical) != (size+1)/2 {
			t.Fatalf("wrong line counts after resize to %d", size)
		}
		for i, h := range idx.horizontal {
			at := float64(i) - 5.5
			if h.coordinate != at || len(h.intervals) != 2 || h.intervals[0].start != 1 || h.intervals[1].maxEnd != 10 || h.intervals[1].edge.From.Y != at {
				t.Fatalf("bad horizontal line %d of %d: %v", i, size, h)
			}
			if i%2 == 0 {
				v := idx.vertical[i/2]
				if v.coordinate != at || len(v.intervals) != 1 || v.intervals[0].edge.From.X != at {
					t.Fatalf("bad vertical line %d of %d: %v", i/2, size, v)
				}
			}
		}
	}
}

func BenchmarkGridCrossingIndex(b *testing.B) {
	ovg := NewOVG(nil)
	node := func(x, y float64) *OVGNode { return NewOVGNode(geo.NewPoint(x, y)) }
	for i := range 128 {
		t := float64(i)
		for j := range 8 {
			a := float64(j * 3 % 8)
			ovg.Connect(node(t, a), node(t, a+2))
			ovg.Connect(node(a, t), node(a+2, t))
		}
	}
	guard, err := newRouteSearchWorkGuard(b.Context(), Default, maxRouteSearchWorkUnits)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		var shared ovgRouterShared
		guard.used = 0
		if _, err := newSharedOVGCrossingIndex(ovg, &shared, guard); err != nil {
			b.Fatal(err)
		}
		shared.releaseLines()
	}
}
