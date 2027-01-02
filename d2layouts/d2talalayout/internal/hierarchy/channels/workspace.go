package channels

import "github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"

// A drawing may keep its best order while constructing another. Each
// plan owns disjoint backing arrays. Swapping candidates exchanges the
// complete allocation, including the links into its own cells.
type buffers struct {
	cells, lanes []cell
	wires        []wire
	links        []link
	paths        []*link
}

// Keep the most common working set across drawings. More candidates
// and larger drawings use ordinary allocations. No graph, sub-slice
// or pointer into another plan may outlive the drawing.
type workspace struct {
	sets [6]buffers
	used int
}

var workspaces = typedpool.New(func() *workspace { return new(workspace) })

func (p *plan) allocate(n, edges int) {
	if w := p.work; w != nil && w.used < len(w.sets) {
		p.buffers = &w.sets[w.used]
		w.used++
	} else {
		p.buffers = new(buffers)
	}
	p.cells = storage(p.cells, n)
	p.wires = storage(p.wires, edges)
}

// TinyGo retains pooled objects indefinitely. Bound the storage even
// when a small input expands into a large number of through lanes.
func (w *workspace) release() {
	w.reset()
	workspaces.Put(w)
}

func (w *workspace) reset() {
	for i := range w.used {
		b := &w.sets[i]
		if cap(b.cells)+cap(b.lanes) > 256 || cap(b.wires)+cap(b.links) > 384 {
			*b = buffers{}
			continue
		}
		clear(b.cells)
		clear(b.wires)
		// Rank changes can shrink these slices in later trials.
		clear(b.lanes[:cap(b.lanes)])
		clear(b.links[:cap(b.links)])
		clear(b.paths[:cap(b.paths)])
	}
	w.used = 0
}
