package d2talalayout

import (
	"cmp"
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	// partGap is the gap packing leaves between separate parts.
	partGap = 20.
	// The trial considers diagrams of up to this many shapes and connections.
	maxPartLabelNodes = 120
	maxPartLabelEdges = 180
	// maxPartLabelWork bounds the comparisons of one item with another that the
	// trial makes: the check that starts it and the moves of both candidates.
	// A candidate compares each pair of items at most once, so a diagram of n
	// items needs at most 2n² comparisons besides the check: about 400,000 for
	// a diagram at the caps above with routes of a few bends, some 450 items.
	maxPartLabelWork = 4_000_000
)

// considerPartLabelClearance moves the separate parts of the root apart when
// a connection label of one part is printed over another part.
//
// Packing arranges the parts (groups of shapes that no connection joins to
// one another) before routes and connection labels exist, so the extent it
// gives a part holds the part's shapes but not its connection labels, and it
// leaves partGap between parts. A label placed beside its connection
// afterwards can reach over the next part.
//
// Two candidates move whole parts, with their routes and labels, and keep the
// arrangement packing chose: one keeps its rows of parts and the other its
// columns (see separateParts). A candidate replaces the selection only when
// its completed-layout score is better than the selection's. Of two that are,
// the one with the smaller penalty wins; with equal penalties, the one that
// keeps more of packing's alignments, even if it is larger, and then the
// smaller. So parts stay lined up whenever a candidate clears as much without
// moving them out of line. When the comparisons reach maxPartLabelWork the
// selection stands.
func considerPartLabelClearance(ctx context.Context, input seedInput, incumbent seedResult) (seedResult, error) {
	g := incumbent.graph
	if g == nil || len(g.Nodes) > maxPartLabelNodes || len(g.Edges) > maxPartLabelEdges {
		return incumbent, nil
	}
	return clearPartLabels(ctx, input, incumbent, maxPartLabelWork)
}

// clearPartLabels is the trial of considerPartLabelClearance within a limit
// of comparisons, which the check and both candidates share.
func clearPartLabels(ctx context.Context, input seedInput, incumbent seedResult, workLimit int64) (seedResult, error) {
	g := incumbent.graph
	guard, err := limits.NewWorkGuard(ctx, "PartLabelClearance", workLimit)
	if err != nil {
		return incumbent, err
	}
	collide, err := partLabelsCollide(rootParts(g), guard)
	if err != nil {
		// Past the work limit the selection stands; a cancelled layout stops.
		return incumbent, ctx.Err()
	}
	if !collide {
		return incumbent, nil
	}
	best, bestKept := incumbent, -1
	for _, rows := range [...]bool{true, false} {
		kept := 0
		candidate, err := refineSeedResult(ctx, incumbent, func() (seedResult, error) {
			clone, err := layoutgraph.Clone(ctx, g)
			if err != nil {
				return incumbent, err
			}
			parts := rootParts(clone)
			moved, err := separateParts(parts, rows, guard)
			if err != nil || !moved {
				return incumbent, err
			}
			if kept, err = keptAlignments(parts, guard); err != nil {
				return incumbent, err
			}
			evaluated, err := evaluateSeedResult(ctx, input, clone)
			if err != nil {
				return incumbent, err
			}
			separated := incumbent
			separated.graph = evaluated.graph
			separated.sequenceEdges = evaluated.sequenceEdges
			separated.score = evaluated.score
			separated.metrics = evaluated.metrics
			separated.set(seedHasMetrics, evaluated.has(seedHasMetrics))
			return separated, nil
		})
		if err != nil {
			return incumbent, err
		}
		// A candidate replaces the selection only when it scores better. Of
		// two that do, the one with the smaller penalty wins; with equal
		// penalties, the one keeping more alignments, and then the smaller.
		if candidate.score.compare(incumbent.score) >= 0 {
			continue
		}
		c := -1
		if bestKept >= 0 {
			c = cmp.Or(candidate.score.compareBeforeArea(best.score),
				cmp.Compare(bestKept, kept), compareArea(candidate.score.area, best.score.area))
		}
		if c < 0 {
			best, bestKept = candidate, kept
		}
	}
	// A candidate that reached the limit was dropped, and the guard rejects
	// all work after it. The other may have finished first; it is dropped too.
	if guard.Used() > workLimit {
		return incumbent, nil
	}
	return best, nil
}

// placeNamesAgain places the names of shapes without children again in g, the
// finished drawing of input, if it has separate parts. A name makes way for a
// connection label of the part beside its own. Once the parts have moved apart
// it would stay off the middle of its box, or outside it, with nothing near to
// clear. A name in its usual place, beside an icon, or where the input puts it
// stays. So does the title of a container, which may have cleared a wire: Place
// would rather put a wide title over a wire than beside its container.
func placeNamesAgain(ctx context.Context, input, g *layoutgraph.Graph) error {
	if len(rootParts(g)) < 2 {
		return nil
	}
	trial, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return ctx.Err()
	}
	// Mark what stays. A clone does not keep the marks of the input.
	written := make(map[layoutgraph.EntityID]bool, len(input.Nodes))
	for _, n := range input.Nodes {
		written[n.ID] = n.Label != nil && n.Label.Position != label.Unset
	}
	var names []int
	for i, n := range trial.Nodes {
		if n.Icon != nil {
			n.Icon.FixPosition()
		}
		if n.Label == nil {
			continue
		}
		if n.Icon != nil || n.IsContainer() || written[n.ID] || n.Label.Position == labeling.Positions(n, false)[0] {
			n.Label.FixPosition()
		} else {
			names = append(names, i)
		}
	}
	for _, e := range trial.Edges {
		if e.Label != nil {
			e.Label.FixPosition()
		}
	}
	if len(names) == 0 || labeling.Place(ctx, trial) != nil {
		return ctx.Err()
	}
	for _, i := range names {
		g.Nodes[i].Label.Position = trial.Nodes[i].Label.Position
	}
	return nil
}

// keptAlignments counts the pairs of parts that packing lined up, by the top
// or the left edges of their shapes, and that are still lined up after the
// moves.
func keptAlignments(parts []*diagramPart, guard *limits.WorkGuard) (int, error) {
	kept := 0
	for i, p := range parts {
		if err := guard.Add(int64(len(parts) - i)); err != nil {
			return 0, err
		}
		for _, q := range parts[i+1:] {
			if math.Abs(p.shapes.y0-q.shapes.y0) < 0.5 && p.dy == q.dy {
				kept++
			}
			if math.Abs(p.shapes.x0-q.shapes.x0) < 0.5 && p.dx == q.dx {
				kept++
			}
		}
	}
	return kept, nil
}

// partSpan is an axis-aligned box by its edges.
type partSpan struct{ x0, y0, x1, y1 float64 }

// gap is the distance between two spans along the axis that separates them
// most; it is negative when they overlap on both axes.
func (a partSpan) gap(b partSpan) float64 {
	return max(b.x0-a.x1, a.x0-b.x1, b.y0-a.y1, a.y0-b.y1)
}

// beside reports whether two spans overlap vertically, so that one stands
// beside the other rather than above it.
func (a partSpan) beside(b partSpan) bool {
	return a.y0 < b.y1 && b.y0 < a.y1
}

func (a partSpan) shifted(dx, dy float64) partSpan {
	return partSpan{a.x0 + dx, a.y0 + dy, a.x1 + dx, a.y1 + dy}
}

// transposed reflects the span across the diagonal x = y.
func (a partSpan) transposed() partSpan {
	return partSpan{a.y0, a.x0, a.y1, a.x1}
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
	// shapes is the extent of the part's shapes, which places the part in its
	// row and column.
	shapes partSpan
	dx, dy float64
}

// transpose reflects the part across the diagonal x = y, its move included.
func (p *diagramPart) transpose() {
	for i := range p.items {
		p.items[i].span = p.items[i].span.transposed()
	}
	p.shapes = p.shapes.transposed()
	p.dx, p.dy = p.dy, p.dx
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
func partLabelsCollide(parts []*diagramPart, guard *limits.WorkGuard) (bool, error) {
	for i, p := range parts {
		for _, a := range p.items {
			if !a.text {
				continue
			}
			for j, q := range parts {
				if i == j {
					continue
				}
				if err := guard.Add(int64(len(q.items))); err != nil {
					return false, err
				}
				for _, b := range q.items {
					if a.span.gap(b.span) < label.PADDING {
						return true, nil
					}
				}
			}
		}
	}
	return false, nil
}

// separateParts moves whole parts, with their shapes and routes, until text
// along a connection of one part is partGap from the parts it must clear, and
// every other item is at least as far from other parts' items as it was, up to
// partGap. It keeps the arrangement packing chose, by rows or by columns.
//
// A row is a run of parts whose shape extents overlap vertically, directly or
// through other parts of the row. Each part moves right, within its row, as
// far as it must to clear the parts before it that stand beside it, whose
// shape extents overlap its own vertically. A wide or tall part can join parts
// that stand above one another into one row; a part never moves right to clear
// those, which would push it out of line with them, and keeps only its
// distance from them. Then each row moves down as a whole, as far as it must
// to clear the rows above it. The parts of a row keep their common line, and a
// part moves down only with its row. Without rows, columns do the same: parts
// move down within their column, and then each column moves right as a whole.
//
// It reports whether any part moved.
func separateParts(parts []*diagramPart, rows bool, guard *limits.WorkGuard) (bool, error) {
	if len(parts) < 2 {
		return false, nil
	}
	// The columns of a drawing are the rows of its reflection across x = y.
	if !rows {
		for _, p := range parts {
			p.transpose()
		}
	}
	err := separateRows(parts, guard)
	if !rows {
		for _, p := range parts {
			p.transpose()
		}
	}
	if err != nil {
		return false, err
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
	return moved, nil
}

// separateRows sets the moves of separateParts for its rows.
func separateRows(parts []*diagramPart, guard *limits.WorkGuard) error {
	var above, fixed []*diagramPart
	for _, row := range partRows(parts) {
		xsort.StableFunc(row, func(a, b *diagramPart) int {
			return cmp.Or(cmp.Compare(a.shapes.x0, b.shapes.x0), cmp.Compare(a.shapes.y0, b.shapes.y0))
		})
		for k, p := range row {
			// The parts before p that stand beside it come first: p clears
			// those, and only keeps its distance from the others.
			fixed = fixed[:0]
			for _, q := range row[:k] {
				if q.shapes.beside(p.shapes) {
					fixed = append(fixed, q)
				}
			}
			cleared := len(fixed)
			for _, q := range row[:k] {
				if !q.shapes.beside(p.shapes) {
					fixed = append(fixed, q)
				}
			}
			dx, err := clearance(row[k:k+1], fixed, cleared, false, guard)
			if err != nil {
				return err
			}
			p.dx = dx
		}
		dy, err := clearance(row, above, len(above), true, guard)
		if err != nil {
			return err
		}
		for _, p := range row {
			p.dy = dy
		}
		above = append(above, row...)
	}
	return nil
}

// partRows groups parts into rows, from the top: a part joins the row above
// it when its shape extent overlaps the extent of the row's shapes vertically.
func partRows(parts []*diagramPart) [][]*diagramPart {
	order := slices.Clone(parts)
	xsort.StableFunc(order, func(a, b *diagramPart) int {
		return cmp.Or(cmp.Compare(a.shapes.y0, b.shapes.y0), cmp.Compare(a.shapes.x0, b.shapes.x0))
	})
	var rows [][]*diagramPart
	bottom := 0.
	for _, p := range order {
		if len(rows) == 0 || p.shapes.y0 >= bottom {
			rows = append(rows, nil)
			bottom = p.shapes.y1
		}
		rows[len(rows)-1] = append(rows[len(rows)-1], p)
		bottom = max(bottom, p.shapes.y1)
	}
	return rows
}

// clearance is the shortest move, right (or down), of the moving parts
// together that keeps each of their items the gap separateParts requires from
// every item of the fixed parts. Both sets keep their moves so far. The first
// cleared of the fixed parts are the ones to clear: text along a connection
// ends partGap from them. From the others every item only keeps its distance.
//
// Each pair of items that is too close across the direction of travel rules
// out an open range of moves; the answer is the first move, from zero, that
// falls in none of them.
func clearance(moving, fixed []*diagramPart, cleared int, down bool, guard *limits.WorkGuard) (float64, error) {
	var blocked [][2]float64
	for _, p := range moving {
		for j, q := range fixed {
			if err := guard.Add(int64(len(p.items)) * int64(len(q.items))); err != nil {
				return 0, err
			}
			for _, a := range p.items {
				// Work along x: a move down is a move right in the reflection.
				current := a.span.shifted(p.dx, p.dy)
				if down {
					current = current.transposed()
				}
				for _, b := range q.items {
					required := partGap
					if j >= cleared || !a.text && !b.text {
						required = min(partGap, a.span.gap(b.span))
					}
					other := b.span.shifted(q.dx, q.dy)
					if down {
						other = other.transposed()
					}
					// Only a pair too close across the direction of travel can
					// block a move, and only one that ends past zero matters.
					if max(other.y0-current.y1, current.y0-other.y1) >= required {
						continue
					}
					if end := other.x1 - current.x0 + required; end > 0 {
						blocked = append(blocked, [2]float64{other.x0 - current.x1 - required, end})
					}
				}
			}
		}
	}
	// Sort pointers to the ranges: the binary already has a sorter for slices
	// of pointers, and a slice of [2]float64 would add one of its own.
	order := make([]*[2]float64, len(blocked))
	for i := range blocked {
		order[i] = &blocked[i]
	}
	xsort.Func(order, func(a, b *[2]float64) int { return cmp.Compare(a[0], b[0]) })
	move := 0.
	for _, r := range order {
		if r[0] >= move {
			break
		}
		move = max(move, r[1])
	}
	return move, nil
}
