package channels

import (
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
)

func TestWorkspaceIsolation(t *testing.T) {
	w := new(workspace)
	var plans []*plan
	// Include a plan outside the retained set.
	for i := 0; i <= len(w.sets); i++ {
		p := &plan{work: w}
		p.allocate(2, 1)
		p.cells[0].depth = i + 1
		p.wires[0].start = &p.cells[0]
		p.lanes = []cell{{}, {parent: &p.cells[0]}}
		p.links = []link{{}, {wire: &p.wires[0]}}
		p.paths = []*link{nil, &p.links[1]}
		// A new rank assignment can use fewer through lanes.
		p.lanes, p.links, p.paths = p.lanes[:0], p.links[:1], p.paths[:1]
		plans = append(plans, p)
	}
	for i, p := range plans {
		if p.wires[0].start.depth != i+1 {
			t.Fatal("one candidate overwrote another")
		}
	}

	w.reset()
	if w.used != 0 {
		t.Fatal("workspace still in use")
	}
	for _, b := range w.sets {
		if cap(b.cells) < 2 || cap(b.wires) == 0 {
			t.Error("lost the reusable allocation")
		}
		for _, a := range []any{b.cells, b.wires, b.lanes, b.links, b.paths} {
			s := reflect.ValueOf(a)
			s = s.Slice(0, s.Cap())
			for i := range s.Len() {
				if !s.Index(i).IsZero() {
					t.Fatalf("%T retains data from a previous graph at %d", a, i)
				}
			}
		}
	}
}

func TestWorkspaceDropsLargeBuffers(t *testing.T) {
	w := new(workspace)
	p := &plan{work: w}
	p.allocate(2, 1)
	p.lanes = make([]cell, 0, typedpool.MaxRetainedEntries+1)
	w.reset()
	if cap(p.lanes) != 0 {
		t.Fatal("retained oversized through lanes")
	}
}
