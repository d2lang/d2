package d2talalayout

import (
	"cmp"
	"context"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	// partGap is the gap packing leaves between separate parts.
	partGap = 20.
	// Bound the pairwise item comparisons of the sweep.
	maxPartLabelNodes = 120
	maxPartLabelEdges = 180
)

// considerPartLabelClearance moves the separate parts of the root apart when
// a connection label of one part is printed over another part.
//
// Packing arranges the parts (groups of shapes that no connection joins to
// one another) before routes and connection labels exist, so the extent it
// gives a part holds the part's shapes but not its connection labels, and it
// leaves partGap between parts.
// A label placed beside its connection afterwards can reach over the next
// part.
//
// Each part moves as a unit, with its routes and labels, in one direction:
// either every part keeps its row and moves right, or every part keeps its
// column and moves down. Parts are taken in order along that direction, and
// each moves only as far as it must to keep its labels partGap from the parts
// before it, and its other items as far from those parts as they were, or
// partGap if they were farther. The drawing with the better completed-layout
// score replaces the selection only when that score is better than the
// selection's.
func considerPartLabelClearance(ctx context.Context, input seedInput, incumbent seedResult) (seedResult, error) {
	g := incumbent.graph
	if g == nil || len(g.Nodes) > maxPartLabelNodes || len(g.Edges) > maxPartLabelEdges {
		return incumbent, nil
	}
	if !partLabelsCollide(rootParts(g)) {
		return incumbent, nil
	}
	best := incumbent
	for _, vertical := range [...]bool{false, true} {
		candidate, err := refineSeedResult(ctx, incumbent, func() (seedResult, error) {
			clone, err := layoutgraph.Clone(ctx, g)
			if err != nil {
				return incumbent, err
			}
			if !separateParts(rootParts(clone), vertical) {
				return incumbent, nil
			}
			evaluated, err := evaluateSeedResult(ctx, input, clone)
			if err != nil {
				return incumbent, err
			}
			separated := incumbent
			separated.graph = evaluated.graph
			separated.sequenceEdges = evaluated.sequenceEdges
			separated.score = evaluated.score
			return separated, nil
		})
		if err != nil {
			return incumbent, err
		}
		if candidate.score.compare(best.score) < 0 {
			best = candidate
		}
	}
	return best, nil
}

// partSpan is an axis-aligned box by its edges.
type partSpan struct{ x0, y0, x1, y1 float64 }

// gap is the distance between two spans along the axis that separates them
// most; it is negative when they overlap on both axes.
func (a partSpan) gap(b partSpan) float64 {
	return max(b.x0-a.x1, a.x0-b.x1, b.y0-a.y1, a.y0-b.y1)
}

func (a partSpan) shifted(dx, dy float64) partSpan {
	return partSpan{a.x0 + dx, a.y0 + dy, a.x1 + dx, a.y1 + dy}
}

func boxSpan(topLeft *geo.Point, width, height float64) partSpan {
	return partSpan{topLeft.X, topLeft.Y, topLeft.X + width, topLeft.Y + height}
}

// partItem is something a part draws: a shape with its outside caption or
// icon, a route segment, or text along a connection (its label or an
// arrowhead label).
type partItem struct {
	span partSpan
	text bool
}

type diagramPart struct {
	nodes []*layoutgraph.Node
	edges []*layoutgraph.Edge
	items []partItem
	// shapes is the extent of the part's shapes, which orders the sweep.
	shapes partSpan
	dx, dy float64
}

// rootParts groups the root's shapes into parts: a shape belongs to the part
// of its top-level ancestor, and a connection or a near hint joins the parts
// of its two ends. It returns nil when the drawing is not one whose parts
// can move freely.
func rootParts(g *layoutgraph.Graph) []*diagramPart {
	roots := g.Containers[nil]
	if len(roots) < 2 {
		return nil
	}
	index := make(map[*layoutgraph.Node]int, len(roots))
	for i, n := range roots {
		index[n] = i
	}
	top := func(n *layoutgraph.Node) (int, bool) {
		for depth := 0; n != nil && n.Container != nil; depth++ {
			if depth > layoutgraph.MaxTopologyDepth {
				return 0, false
			}
			n = n.Container
		}
		i, ok := index[n]
		return i, ok
	}
	parent := make([]int, len(roots))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(a, b int) {
		if a, b = find(a), find(b); a != b {
			parent[max(a, b)] = min(a, b)
		}
	}
	nodeRoot := make([]int, len(g.Nodes))
	for i, n := range g.Nodes {
		// A pinned shape keeps its place, and so must its part's neighbours.
		if n.TopLeft == nil || n.FixedTopLeft != nil {
			return nil
		}
		r, ok := top(n)
		if !ok {
			return nil
		}
		nodeRoot[i] = r
		for near := range n.Nears {
			other, ok := top(near)
			if !ok {
				return nil
			}
			union(r, other)
		}
	}
	edgeRoot := make([]int, len(g.Edges))
	for i, e := range g.Edges {
		from, okFrom := top(e.From)
		to, okTo := top(e.To)
		if !okFrom || !okTo {
			return nil
		}
		union(from, to)
		edgeRoot[i] = from
	}
	byRoot := make(map[int]*diagramPart)
	var parts []*diagramPart
	partOf := func(r int) *diagramPart {
		r = find(r)
		p := byRoot[r]
		if p == nil {
			p = &diagramPart{}
			byRoot[r] = p
			parts = append(parts, p)
		}
		return p
	}
	for i, n := range g.Nodes {
		p := partOf(nodeRoot[i])
		items := nodePartItems(n)
		if len(p.nodes) == 0 {
			p.shapes = items[0].span
		}
		for _, item := range items {
			p.shapes.x0 = min(p.shapes.x0, item.span.x0)
			p.shapes.y0 = min(p.shapes.y0, item.span.y0)
			p.shapes.x1 = max(p.shapes.x1, item.span.x1)
			p.shapes.y1 = max(p.shapes.y1, item.span.y1)
		}
		p.nodes = append(p.nodes, n)
		p.items = append(p.items, items...)
	}
	for i, e := range g.Edges {
		p := partOf(edgeRoot[i])
		p.edges = append(p.edges, e)
		p.items = append(p.items, edgePartItems(e)...)
	}
	if len(parts) < 2 {
		return nil
	}
	return parts
}

func nodePartItems(n *layoutgraph.Node) []partItem {
	body := boxSpan(n.TopLeft, n.Width, n.Height)
	if dx, dy := n.ModifierElementAdjustments(); dx != 0 || dy != 0 {
		body.y0 -= dy
		body.x1 += dx
	}
	body.x0 -= n.LoopOffsets[geo.Left]
	body.y0 -= n.LoopOffsets[geo.Top]
	body.x1 += n.LoopOffsets[geo.Right]
	body.y1 += n.LoopOffsets[geo.Bottom]
	items := []partItem{{span: body}}
	if l := n.Label; l != nil && l.Position.IsOutside() {
		items = append(items, partItem{span: boxSpan(n.LabelTopLeft(l.Position, l.Width, l.Height), l.Width, l.Height)})
	}
	if n.Icon != nil && !n.IsImage() && n.Icon.Position.IsOutside() {
		size := n.IconSize(n.Icon.Position)
		items = append(items, partItem{span: boxSpan(n.IconTopLeft(n.Icon.Position, size, size), size, size)})
	}
	return items
}

func edgePartItems(e *layoutgraph.Edge) []partItem {
	var items []partItem
	for i := 1; i < len(e.Points); i++ {
		a, b := e.Points[i-1], e.Points[i]
		items = append(items, partItem{span: partSpan{min(a.X, b.X), min(a.Y, b.Y), max(a.X, b.X), max(a.Y, b.Y)}})
	}
	if len(e.Points) < 2 {
		return items
	}
	text := func(topLeft *geo.Point, l *layoutgraph.Label) {
		if l.Width > 0 && l.Height > 0 {
			items = append(items, partItem{span: boxSpan(topLeft, l.Width, l.Height), text: true})
		}
	}
	if l := e.Label; l != nil && l.Position != label.Unset {
		text(e.LabelTopLeft(l.Position, l.Width, l.Height), l)
	}
	if l := e.SourceArrowheadLabel; l != nil {
		text(e.ArrowheadLabelTopLeft(e.Points, false), l)
	}
	if l := e.TargetArrowheadLabel; l != nil {
		text(e.ArrowheadLabelTopLeft(e.Points, true), l)
	}
	return items
}

// partLabelsCollide reports whether text along a connection of one part
// overlaps, or comes within label padding of, something another part draws.
// The completed-layout score counts that much as a label collision.
func partLabelsCollide(parts []*diagramPart) bool {
	for i, p := range parts {
		for _, a := range p.items {
			if !a.text {
				continue
			}
			for j, q := range parts {
				if i == j {
					continue
				}
				for _, b := range q.items {
					if a.span.gap(b.span) < label.PADDING {
						return true
					}
				}
			}
		}
	}
	return false
}

// separateParts sweeps the parts right (or down) in order of the left (or
// top) edges of their shapes, so that the parts keep the order packing gave
// them along the sweep. Each part moves as far as it must to keep its text
// partGap from every item of the parts already swept, and its other items at
// least as far from theirs as they were, up to partGap. It translates the
// shapes and routes of the parts that move and reports whether any did; when
// the sweep does not settle, nothing moves.
func separateParts(parts []*diagramPart, vertical bool) bool {
	if len(parts) < 2 {
		return false
	}
	order := slices.Clone(parts)
	xsort.StableFunc(order, func(a, b *diagramPart) int {
		if vertical {
			return cmp.Or(cmp.Compare(a.shapes.y0, b.shapes.y0), cmp.Compare(a.shapes.x0, b.shapes.x0))
		}
		return cmp.Or(cmp.Compare(a.shapes.x0, b.shapes.x0), cmp.Compare(a.shapes.y0, b.shapes.y0))
	})
	// A round leaves at least one pair of items apart for good, so the sweep
	// settles. Cap the rounds at the number of items, and give up past that
	// rather than search further.
	rounds := 1
	for _, p := range parts {
		rounds += len(p.items)
	}
	for k, p := range order {
		shift := 0.
		for round := 0; ; round++ {
			if round > rounds {
				return false
			}
			need := 0.
			for _, q := range order[:k] {
				for _, a := range p.items {
					current := a.span
					if vertical {
						current = current.shifted(0, shift)
					} else {
						current = current.shifted(shift, 0)
					}
					for _, b := range q.items {
						required := partGap
						if !a.text && !b.text {
							required = min(partGap, a.span.gap(b.span))
						}
						other := b.span.shifted(q.dx, q.dy)
						if current.gap(other) >= required {
							continue
						}
						if vertical {
							need = max(need, other.y1+required-current.y0)
						} else {
							need = max(need, other.x1+required-current.x0)
						}
					}
				}
			}
			if need <= 0 {
				break
			}
			shift += need
		}
		if vertical {
			p.dy = shift
		} else {
			p.dx = shift
		}
	}
	moved := false
	for _, p := range parts {
		if p.dx == 0 && p.dy == 0 {
			continue
		}
		moved = true
		for _, n := range p.nodes {
			n.Translate(p.dx, p.dy)
		}
		for _, e := range p.edges {
			for _, point := range e.Points {
				point.X += p.dx
				point.Y += p.dy
			}
		}
	}
	return moved
}
