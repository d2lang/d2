package d2grid

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/label"
)

// Measure a request and its response together, in either declaration order.
type parallelLinks struct {
	count, labels           int
	labelWidth, labelHeight float64
}

func (p *parallelLinks) add(e *d2graph.Edge) {
	p.count++
	if e.Label.Value != "" {
		p.labels++
		p.labelWidth = max(p.labelWidth, float64(e.LabelDimensions.Width))
		p.labelHeight = max(p.labelHeight, float64(e.LabelDimensions.Height))
	}
}

func linkPair(a, b *d2graph.Object) cellPair {
	if a.ID > b.ID {
		a, b = b, a
	}
	return cellPair{a, b}
}

// A cell may already be taller or wider than its labels require. Apply
// the minimum before solving proportional tracks, preserving natural fit
// dimensions and keeping unrelated rows and columns at their usual size.
func (gd *gridDiagram) measureLinks(g *d2graph.Graph) {
	if len(g.Edges) < 2 {
		return
	}
	type face struct {
		d2graph.GridArea
		neighbors int
	}
	var faces map[*d2graph.Object]*face
	for _, e := range g.Edges {
		a, b := e.Src, e.Dst
		if a == b || a.Parent != g.Root || b.Parent != g.Root {
			continue
		}
		if gd.links == nil {
			gd.links = make(map[cellPair]parallelLinks, len(g.Edges))
		}
		k := linkPair(a, b)
		group := gd.links[k]
		group.add(e)
		gd.links[k] = group
		if group.count == 2 && gd.rows > 0 && gd.columns > 0 {
			if faces == nil {
				faces = make(map[*d2graph.Object]*face)
			}
			faces[a], faces[b] = &face{}, &face{}
		}
	}
	if len(faces) == 0 {
		return
	}
	for i, o := range gd.objects {
		if f := faces[o]; f != nil {
			f.GridArea = gd.area(i)
		}
	}
	for k := range gd.links {
		if f := faces[k.a]; f != nil {
			f.neighbors++
		}
		if f := faces[k.b]; f != nil {
			f.neighbors++
		}
	}
	for k, p := range gd.links {
		if p.count < 2 {
			continue
		}
		a, b := faces[k.a], faces[k.b]
		busy := a.neighbors > 1 || b.neighbors > 1
		// Bound the contribution to track minima on heavily linked boards.
		n := float64(min(p.count, 6))
		const pitch = 16
		switch {
		case (a.Column+a.Columns == b.Column || b.Column+b.Columns == a.Column) && a.Row < b.Row+b.Rows && b.Row < a.Row+a.Rows:
			h := n * max(pitch, p.labelHeight+3*label.PADDING)
			if busy {
				h += 2 * pitch
			}
			k.a.Height, k.b.Height = max(k.a.Height, h), max(k.b.Height, h)
		case (a.Row+a.Rows == b.Row || b.Row+b.Rows == a.Row) && a.Column < b.Column+b.Columns && b.Column < a.Column+a.Columns:
			// Outer captions face out. Stagger the inner ones so successive
			// wires need only half a caption width between them.
			w := n * pitch
			if n > 2 && p.labels > 0 {
				w = max(w, 24+(p.labelWidth/2+2*label.PADDING)*(n-1))
			}
			if busy {
				w = max(w, p.labelWidth+24) + 2*pitch + p.labelWidth/2
			}
			k.a.Width, k.b.Width = max(k.a.Width, w), max(k.b.Width, w)
		}
	}
}

// Vertical captions can spill into the space between neighboring
// columns. Find the nearest bars that actually span this row boundary,
// opening only the two gaps beside those bars.
func (gd *gridDiagram) fitBetweenBars(x, y axisTracks, a, b *d2graph.Object, count int, width float64) {
	if x.spans == nil {
		return
	}
	blocked := x.spans[y.slots[b].track]
	if len(blocked) == 0 {
		return
	}
	u, v := x.slots[a], x.slots[b]
	start, end := max(u.track, v.track), min(u.last, v.last)
	if start > end {
		return
	}
	cols := gd.mapped.x
	lo, hi := cols[start].start, cols[end].end
	mid := (lo + hi) / 2
	extent := width/2 + 2*label.PADDING
	if count >= 2 {
		inset := (hi - lo) / 4
		if count > 2 {
			inset = min(12, inset)
		}
		extent = (hi-lo)/2 - inset + width + 4*label.PADDING
	}
	i, _ := slices.BinarySearchFunc(blocked, start, func(run blockedRun, col int) int { return cmp.Compare(run.last, col) })
	if i > 0 {
		col := blocked[i-1].last
		x.extra[col+1] = max(x.extra[col+1], math.Ceil(cols[col].end+extent-mid))
	}
	if i < len(blocked) {
		col := blocked[i].first
		x.extra[col] = max(x.extra[col], math.Ceil(mid+extent-cols[col].start))
	}
}
