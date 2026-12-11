package hierarchy

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

type rowTurnsKey struct{}

type rowTurns struct {
	off    bool
	turned *bool
}

// WithRowTurns returns a context under which PlaceBound keeps the rows inside
// the blocks it ranks in the orders their scopes gave them when off is set,
// and else sets *turned, unless turned is nil, when it turns one (see
// turnRows).
func WithRowTurns(ctx context.Context, off bool, turned *bool) context.Context {
	return context.WithValue(ctx, rowTurnsKey{}, rowTurns{off, turned})
}

// blockRow is the blocks of one rank of a scope laid out again, which
// turnRows may put in another order across that scope's flow.
type blockRow struct {
	blocks     []*compoundBlock
	horizontal bool
	// frame is the scope, whose frame holds the row.
	frame *layoutgraph.Node
}

// keepRows records the rows of scope's blocks for turnRows: the blocks of each
// rank of each ranked part and the strip of its ranked parts when ranked, else
// the one row of blocks that nothing inside scope joins.
func (p *nestedPlacement) keepRows(scope *layoutgraph.Node, blocks []*compoundBlock, ranked, horizontal bool) {
	type rank struct {
		h     *layoutgraph.Hierarchy
		level int
	}
	var ranks []rank
	byRank := make(map[rank][]*compoundBlock)
	for _, b := range blocks {
		r := rank{}
		if ranked {
			if b.proxy.Hierarchy == nil {
				continue
			}
			r = rank{b.proxy.Hierarchy, b.proxy.HierarchyLevel()}
		}
		if byRank[r] == nil {
			ranks = append(ranks, r)
		}
		byRank[r] = append(byRank[r], b)
	}
	var rows []blockRow
	for _, r := range ranks {
		if len(byRank[r]) > 1 {
			rows = append(rows, blockRow{byRank[r], horizontal, scope})
		}
	}
	if ranked {
		if parts := partBlocks(blocks, horizontal); len(parts) > 1 {
			rows = append(rows, blockRow{parts, horizontal, scope})
		}
	}
	if len(rows) == 0 {
		return
	}
	if p.rows == nil {
		p.rows = make(map[*layoutgraph.Node][]blockRow)
	}
	p.rows[scope] = rows
}

// turnWork is the most work that turning the rows inside one ranked part may
// do (turnRows): a sixteenth of the bound placement's budget. Each order a row
// tries is scored against every connection it touches, and a row of n blocks
// may try n times n orders, so the rows of a part with many blocks and many
// connections would cost far more than ranking it.
const turnWork = limits.MaxEngineWorkUnits / 16

// errTurnWork stops turnRows when its rows need more work than turnWork.
var errTurnWork = errors.New("turning rows needs more than its work")

// partBlocks returns a block for each ranked part of a ranked scope, for the
// strip in which the scope stacks its separate parts across the flow. Its box
// holds the boxes of the blocks of the part, its loops reach as far as their
// margins, and it moves with all their shapes and its box. A single block that
// stands apart keeps its place: turning those too crossed fewer connections
// where the turns are judged, but more in some drawings once their routes were
// finished. The slots of the strip keep the gaps between the parts as they
// stand, margins included (turnRow), and hold no such block, so a part turned
// into another's slot could stand nearer the next part, or a block apart, than
// blocks stand apart. The scope has no strip to turn unless its parts, with
// their margins, stand at least that far apart across the flow, and no block
// apart, with its margins, stands among them or nearer to them than that.
func partBlocks(blocks []*compoundBlock, horizontal bool) []*compoundBlock {
	var parts, apart []*compoundBlock
	byPart := make(map[*layoutgraph.Hierarchy]*compoundBlock)
	for _, b := range blocks {
		h := b.proxy.Hierarchy
		if h == nil {
			apart = append(apart, b)
			continue
		}
		x0, y0 := b.original.TopLeft.X, b.original.TopLeft.Y
		x1, y1 := x0+b.original.Width, y0+b.original.Height
		part := byPart[h]
		if part == nil {
			box := layoutgraph.NewNode(0, x1-x0, y1-y0)
			box.TopLeft = geo.NewPoint(x0, y0)
			box.LoopOffsets = make(map[geo.Orientation]float64)
			part = &compoundBlock{original: box, members: []*layoutgraph.Node{box}}
			parts = append(parts, part)
			byPart[h] = part
		} else {
			box := part.original
			x0, y0 = min(x0, box.TopLeft.X), min(y0, box.TopLeft.Y)
			x1, y1 = max(x1, box.TopLeft.X+box.Width), max(y1, box.TopLeft.Y+box.Height)
			box.TopLeft = geo.NewPoint(x0, y0)
			box.Width, box.Height = x1-x0, y1-y0
		}
		part.members = append(part.members, b.members...)
	}
	for _, b := range blocks {
		part := byPart[b.proxy.Hierarchy]
		if part == nil {
			continue
		}
		box := part.original
		left, top, right, bottom := b.margins()
		reach := box.LoopOffsets
		reach[geo.Left] = max(reach[geo.Left], box.TopLeft.X-b.original.TopLeft.X+left)
		reach[geo.Top] = max(reach[geo.Top], box.TopLeft.Y-b.original.TopLeft.Y+top)
		reach[geo.Right] = max(reach[geo.Right], b.original.TopLeft.X+b.original.Width+right-box.TopLeft.X-box.Width)
		reach[geo.Bottom] = max(reach[geo.Bottom], b.original.TopLeft.Y+b.original.Height+bottom-box.TopLeft.Y-box.Height)
	}
	// extent returns the box of b with its margins.
	extent := func(b *compoundBlock) (x0, y0, x1, y1 float64) {
		left, top, right, bottom := b.margins()
		o := b.original
		return o.TopLeft.X - left, o.TopLeft.Y - top, o.TopLeft.X + o.Width + right, o.TopLeft.Y + o.Height + bottom
	}
	gap := layoutgraph.NodeGap - 0.5
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i, a := range parts {
		ax0, ay0, ax1, ay1 := extent(a)
		x0, y0, x1, y1 = min(x0, ax0), min(y0, ay0), max(x1, ax1), max(y1, ay1)
		for _, c := range parts[:i] {
			cx0, cy0, cx1, cy1 := extent(c)
			if horizontal {
				ax0, ax1, cx0, cx1 = ay0, ay1, cy0, cy1
			}
			if max(cx0-ax1, ax0-cx1) < gap {
				return nil
			}
		}
	}
	for _, b := range apart {
		bx0, by0, bx1, by1 := extent(b)
		if bx0 < x1+gap && bx1 > x0-gap && by0 < y1+gap && by1 > y0-gap {
			return nil
		}
	}
	return parts
}

// turnRows puts the blocks of the rows that keepRows recorded inside members,
// the blocks of one ranked part, in other orders across when that crosses
// fewer connections, now that members have their places: a scope orders its
// rows before the scope around it places it, so it cannot tell where the
// shapes it connects to will be. Only connections between shapes of members
// count, as straight lines between the middles of their shapes. Each row in
// turn takes the order that crosses the fewest and then runs the shortest way
// across; the turns stand only if they cross fewer in all, and a turn that the
// fewer crossings do not need is undone. A row keeps its slots: the first
// starts where it did and each keeps its gap to the next, so the row keeps its
// extent, the frame around it its size and every shape its place along the
// flow. Rows that need more work than turnWork all keep their orders. It
// reports whether a row changed.
func (p *nestedPlacement) turnRows(members []*compoundBlock) (bool, error) {
	if len(p.rows) == 0 {
		return false, nil
	}
	blockOf := make(map[*layoutgraph.Node]*compoundBlock)
	var rows []blockRow
	for _, b := range members {
		for _, m := range b.members {
			blockOf[m] = b
			rows = append(rows, p.rows[m]...)
		}
	}
	if len(rows) == 0 {
		return false, nil
	}
	var edges []*layoutgraph.Edge
	for _, e := range p.g.Edges {
		if blockOf[e.From] != nil && blockOf[e.To] != nil && !e.From.IsDescendantOf(e.To) && !e.To.IsDescendantOf(e.From) {
			edges = append(edges, e)
		}
	}
	// at is where the middle of n stands among the placed members.
	at := func(n *layoutgraph.Node) geo.Point {
		b, c := blockOf[n], n.Center()
		return geo.Point{X: c.X - b.original.TopLeft.X + b.proxy.TopLeft.X, Y: c.Y - b.original.TopLeft.Y + b.proxy.TopLeft.Y}
	}
	spent := int64(0)
	charge := func(units int64) error {
		if spent += units; spent > turnWork {
			return errTurnWork
		}
		return p.guard.Add(units)
	}
	segments := make([]compoundSegment, len(edges))
	crossings := func() (int, error) {
		for i, e := range edges {
			segments[i] = compoundSegment{at(e.From), at(e.To)}
		}
		if err := charge(int64(len(edges) * len(edges) / 2)); err != nil {
			return 0, err
		}
		n := 0
		for i, a := range segments {
			for _, b := range segments[i+1:] {
				if segmentsCross(a, b) {
					n++
				}
			}
		}
		return n, nil
	}
	// middle is where the middle of a block of a row stands among the placed
	// members. The box of a part (partBlocks) is no shape of theirs, but it
	// moves with the shapes in it.
	middle := func(b *compoundBlock) geo.Point {
		c := b.original.Center()
		for _, m := range b.members {
			if o := blockOf[m]; o != nil {
				return geo.Point{X: c.X - o.original.TopLeft.X + o.proxy.TopLeft.X, Y: c.Y - o.original.TopLeft.Y + o.proxy.TopLeft.Y}
			}
		}
		return *c
	}
	// moved holds how far each row has moved each of its blocks.
	moved := make([]map[*compoundBlock]float64, len(rows))
	undo := func(i int, sign float64) {
		for b, by := range moved[i] {
			translateAcross(b, sign*by, rows[i].horizontal)
		}
	}
	// stop puts every row back in the order its scope gave it and reports
	// err, but for errTurnWork: rows that need more work than turnWork keep
	// their orders, and the placement goes on.
	stop := func(err error) (bool, error) {
		for i := range rows {
			undo(i, -1)
		}
		if errors.Is(err, errTurnWork) {
			return false, nil
		}
		return false, err
	}
	before, err := crossings()
	if err != nil {
		return stop(err)
	}
	if before == 0 {
		return false, nil
	}
	// Sweep the rows along the flow as a layered ordering does: down, each
	// row facing the shapes before it, then up, facing those after it, then
	// down again. A row turned can make the next worth turning.
	along := make([]float64, len(rows))
	for i, row := range rows {
		for _, b := range row.blocks {
			c := middle(b)
			if row.horizontal {
				along[i] += c.X
			} else {
				along[i] += c.Y
			}
		}
		along[i] /= float64(len(row.blocks))
	}
	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	xsort.StableFunc(order, func(a, b int) int { return cmp.Compare(along[a], along[b]) })
	turned := false
	for pass, side := range []int{-1, 1, -1} {
		changed := false
		for j := range order {
			i := order[j]
			if side > 0 {
				i = order[len(order)-1-j]
			}
			shift, err := p.turnRow(rows[i], edges, at, side, charge)
			if err != nil {
				return stop(err)
			}
			if shift == nil {
				continue
			}
			if moved[i] == nil {
				moved[i] = make(map[*compoundBlock]float64)
			}
			for b, by := range shift {
				moved[i][b] += by
			}
			changed = true
		}
		turned = turned || changed
		if !changed && pass > 0 {
			break
		}
	}
	if !turned {
		return false, nil
	}
	after, err := crossings()
	if err != nil {
		return stop(err)
	}
	if after >= before {
		return stop(nil)
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if moved[i] == nil {
			continue
		}
		undo(i, -1)
		n, err := crossings()
		if err == nil && n <= after {
			after, moved[i] = n, nil
			continue
		}
		undo(i, 1)
		if err != nil {
			return stop(err)
		}
	}
	return true, nil
}

// translateAcross moves b and everything in it by across the flow of a row.
func translateAcross(b *compoundBlock, by float64, horizontal bool) {
	if by == 0 {
		return
	}
	dx, dy := by, 0.0
	if horizontal {
		dx, dy = 0, by
	}
	for _, m := range b.members {
		m.Translate(dx, dy)
	}
}

// fitPart fits the box of b to the boxes of the shapes in it when b is the
// block of a part (partBlocks), which has no proxy. The box is no shape, so
// placing the scope around the part's scope moves those shapes but not the box
// that keepRows took for them, and turnRow would place the part and judge the
// room its frame keeps clear by where they stood before. The box holds no
// labels or loops; its margins reach those.
func fitPart(b *compoundBlock) {
	if b.proxy != nil || len(b.members) < 2 {
		return
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, m := range b.members[1:] {
		x0, y0 = min(x0, m.TopLeft.X), min(y0, m.TopLeft.Y)
		x1, y1 = max(x1, m.TopLeft.X+m.Width), max(y1, m.TopLeft.Y+m.Height)
	}
	b.original.TopLeft = geo.NewPoint(x0, y0)
	b.original.Width, b.original.Height = x1-x0, y1-y0
}

// turnRow is turnRows for one row. Among orders that cross as many, it
// takes the one that runs the connections to shapes on side of the row the
// shortest way across: before it along the flow when side is negative, after
// it when positive, on either side when zero. It returns how far it moved
// each block across, or nil when it kept the order. charge takes the work of
// scoring an order.
func (p *nestedPlacement) turnRow(row blockRow, edges []*layoutgraph.Edge, at func(*layoutgraph.Node) geo.Point, side int, charge func(int64) error) (map[*compoundBlock]float64, error) {
	for _, b := range row.blocks {
		fitPart(b)
	}
	across := func(pt geo.Point) float64 {
		if row.horizontal {
			return pt.Y
		}
		return pt.X
	}
	alongOf := func(pt geo.Point) float64 {
		if row.horizontal {
			return pt.X
		}
		return pt.Y
	}
	// faces reports whether a connection from the shape at from to the one
	// at to, outside the row, lies on side.
	faces := func(from, to geo.Point) bool {
		d := alongOf(to) - alongOf(from)
		return side == 0 || (side < 0 && d < 0) || (side > 0 && d > 0)
	}
	k := len(row.blocks)
	lo, size := make([]float64, k), make([]float64, k)
	blocks := slices.Clone(row.blocks)
	// extent returns where b starts across the flow and how far it reaches,
	// with its margins.
	extent := func(b *compoundBlock) (float64, float64) {
		left, top, right, bottom := b.margins()
		if row.horizontal {
			return b.original.TopLeft.Y - top, b.original.Height + top + bottom
		}
		return b.original.TopLeft.X - left, b.original.Width + left + right
	}
	xsort.Func(blocks, func(a, b *compoundBlock) int {
		la, _ := extent(a)
		lb, _ := extent(b)
		return cmp.Compare(la, lb)
	})
	item := make(map[*layoutgraph.Node]int)
	for i, b := range blocks {
		lo[i], size[i] = extent(b)
		for _, m := range b.members {
			item[m] = i + 1
		}
	}
	gaps := make([]float64, k)
	for i := 0; i+1 < k; i++ {
		gaps[i] = lo[i+1] - lo[i] - size[i]
	}
	// box returns where the box of b starts and ends across the flow.
	box := func(b *compoundBlock) (float64, float64) {
		if row.horizontal {
			return b.original.TopLeft.Y, b.original.TopLeft.Y + b.original.Height
		}
		return b.original.TopLeft.X, b.original.TopLeft.X + b.original.Width
	}
	// The frame around the row was fit to it as it stands, and the label,
	// icon or loops of a block at an end may reach into the room the frame
	// keeps clear around the boxes inside it. An order stands no box in that
	// room unless the row as it stands does, so that a block without such a
	// margin does not take the place of one that has it.
	low, high := math.Inf(-1), math.Inf(1)
	if f := row.frame; f != nil && f.TopLeft != nil {
		padding := p.g.ContainerPadding(f, false)
		low, high = f.TopLeft.X+padding.Left(), f.TopLeft.X+f.Width-padding.Right()
		if row.horizontal {
			low, high = f.TopLeft.Y+padding.Top(), f.TopLeft.Y+f.Height-padding.Bottom()
		}
	}
	for _, b := range blocks {
		start, end := box(b)
		low, high = min(low, start), max(high, end)
	}
	var touch []*layoutgraph.Edge
	var still []compoundSegment
	for _, e := range edges {
		if item[e.From] > 0 || item[e.To] > 0 {
			touch = append(touch, e)
		} else {
			still = append(still, compoundSegment{at(e.From), at(e.To)})
		}
	}
	if len(touch) == 0 {
		return nil, nil
	}
	shift := make([]float64, k)
	place := func(order []int) {
		next := lo[0]
		for j, i := range order {
			shift[i] = next - lo[i]
			next += size[i] + gaps[j]
		}
	}
	moved := func(n *layoutgraph.Node) geo.Point {
		pt := at(n)
		if i := item[n]; i > 0 {
			if row.horizontal {
				pt.Y += shift[i-1]
			} else {
				pt.X += shift[i-1]
			}
		}
		return pt
	}
	segments := make([]compoundSegment, len(touch))
	// score scores order, or, when the order stands a box in the room the
	// frame keeps clear, returns a score that no order does better than.
	score := func(order []int) (compoundScore, error) {
		place(order)
		for i, b := range blocks {
			if start, end := box(b); start+shift[i] < low-0.5 || end+shift[i] > high+0.5 {
				return compoundScore{crossings: math.MaxInt}, nil
			}
		}
		s := compoundScore{}
		for i, e := range touch {
			segments[i] = compoundSegment{moved(e.From), moved(e.To)}
			from, to := item[e.From], item[e.To]
			a, b := segments[i].a, segments[i].b
			if from == 0 {
				a, b = b, a
			}
			if from == 0 || to == 0 || from != to {
				if faces(a, b) {
					s.span += math.Abs(across(a) - across(b))
				}
			}
		}
		if err := charge(int64(len(touch) * (len(touch) + len(still)))); err != nil {
			return s, err
		}
		for i, a := range segments {
			for _, b := range segments[i+1:] {
				if segmentsCross(a, b) {
					s.crossings++
				}
			}
			for _, b := range still {
				if segmentsCross(a, b) {
					s.crossings++
				}
			}
		}
		return s, nil
	}
	better := func(a, b compoundScore) bool {
		return a.crossings < b.crossings || (a.crossings == b.crossings && a.span < b.span-1)
	}
	current := make([]int, k)
	for i := range current {
		current[i] = i
	}
	start, err := score(current)
	if err != nil {
		return nil, err
	}
	best, order := start, slices.Clone(current)
	// Start from the order of the middles of the shapes each block connects
	// to as well, then swap neighbors while that does better.
	key := make([]float64, k)
	count := make([]int, k)
	place(current)
	for _, e := range touch {
		from, to := item[e.From], item[e.To]
		if from > 0 && to != from && faces(at(e.From), at(e.To)) {
			key[from-1] += across(at(e.To))
			count[from-1]++
		}
		if to > 0 && from != to && faces(at(e.To), at(e.From)) {
			key[to-1] += across(at(e.From))
			count[to-1]++
		}
	}
	for i := range key {
		if count[i] > 0 {
			key[i] /= float64(count[i])
		} else {
			key[i] = lo[i] + size[i]/2
		}
	}
	middles := slices.Clone(current)
	xsort.StableFunc(middles, func(a, b int) int { return cmp.Compare(key[a], key[b]) })
	if s, err := score(middles); err != nil {
		return nil, err
	} else if better(s, best) {
		best, order = s, middles
	}
	for pass := 0; pass < k; pass++ {
		improved := false
		for j := 0; j+1 < k; j++ {
			order[j], order[j+1] = order[j+1], order[j]
			s, err := score(order)
			if err != nil {
				return nil, err
			}
			if better(s, best) {
				best, improved = s, true
			} else {
				order[j], order[j+1] = order[j+1], order[j]
			}
		}
		if !improved {
			break
		}
	}
	if !better(best, start) {
		return nil, nil
	}
	place(order)
	shifts := make(map[*compoundBlock]float64, k)
	for i, b := range blocks {
		translateAcross(b, shift[i], row.horizontal)
		shifts[b] = shift[i]
	}
	return shifts, nil
}

// segmentsCross reports whether a and b cross at a point inside both.
func segmentsCross(a, b compoundSegment) bool {
	orientation := func(p, q, r geo.Point) float64 { return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X) }
	return orientation(a.a, a.b, b.a)*orientation(a.a, a.b, b.b) < 0 && orientation(b.a, b.b, a.a)*orientation(b.a, b.b, a.b) < 0
}
