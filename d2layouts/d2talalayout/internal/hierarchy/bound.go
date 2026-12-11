package hierarchy

import (
	"context"
	"maps"
	"math"
	"math/rand"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// BoundScopes returns the scopes that shape: hierarchy asks to rank and the
// ranking of single shapes left unranked: the diagram (the nil key) or a
// container with the keyword, in which a connection joins two children that no
// one hierarchy holds, in a connected part with a container among them. That
// ranking takes a container only as a frame without connections inside, whose
// children rank in the outer scope, so it gives up on such a part. A scope
// with the keyword that it does rank is bound too when one of its connections
// joins a child holding a bound scope, as the nested trial lays out again
// every scope with the keyword. A scope holding a shape with a fixed position
// is left out: its blocks cannot move.
func BoundScopes(g *layoutgraph.Graph) map[*layoutgraph.Node]bool {
	links := make(map[*layoutgraph.Node][][2]*layoutgraph.Node)
	for _, e := range g.Edges {
		scope, a, b, ok := siblingEnds(e)
		if ok && g.ForcesHierarchy(scope) {
			links[scope] = append(links[scope], [2]*layoutgraph.Node{a, b})
		}
	}
	pinned := make(map[*layoutgraph.Node]bool)
	for _, n := range g.Nodes {
		if n.FixedTopLeft != nil {
			pinned[nil] = true
			for c := n.Container; c != nil; c = c.Container {
				pinned[c] = true
			}
		}
	}
	bound := make(map[*layoutgraph.Node]bool)
	for scope, pairs := range links {
		if !pinned[scope] && unrankedFramePart(pairs) {
			bound[scope] = true
		}
	}
	// A scope that the ranking of single shapes does rank is bound as well when
	// one of its connections joins a child holding a bound scope. Laying that
	// scope out again moves the shapes inside the child, and the scope around
	// it was placed against where they were.
	for grew := true; grew; {
		grew = false
		holds := make(map[*layoutgraph.Node]bool)
		for scope := range bound {
			for c := scope; c != nil; c = c.Container {
				holds[c] = true
			}
		}
		for scope, pairs := range links {
			if bound[scope] || pinned[scope] {
				continue
			}
			for _, pair := range pairs {
				if holds[pair[0]] || holds[pair[1]] {
					bound[scope], grew = true, true
					break
				}
			}
		}
	}
	return bound
}

// siblingEnds returns the lowest scope that holds both ends of e and the two
// children of that scope that hold them. It fails for a loop and for a
// connection between a container and what it holds.
func siblingEnds(e *layoutgraph.Edge) (scope, from, to *layoutgraph.Node, ok bool) {
	return blockEnds(e.From, e.To)
}

// Ranks lists the ranked connections that PlaceBound ranks: those whose
// scope is bound, or is laid out again inside a bound one, unless the
// children of that scope holding their ends lie on a cycle of such
// connections. The steps of a run that the placement ranks as one block
// count as one child (wholeRun), so a connection between two of them lies on
// a cycle too.
//
// It also keeps the other connections of those scopes that the keyword asks
// something of, to check a drawing that the placement did not make (Holds,
// AllBackward): the ranked connections on a cycle, and the undirected
// connections between two blocks. An undirected connection takes the
// orientation that written order gives it (see WithWrittenOrder): after the
// arrows, each runs from its first end to its second, in the order the
// source writes them, unless that closes a cycle with what came before; then
// it is turned. One that closes a cycle either way asks nothing.
type Ranks struct {
	pairs              []rankedPair
	cycled, undirected []rankedPair
}

type rankedPair struct {
	from, to           layoutgraph.EntityID // tail and head
	fromBlock, toBlock layoutgraph.EntityID // the scope's children holding them
	dir                geo.Orientation
}

// BoundRanks returns the Ranks of g's bound scopes, or nil when there are
// none. g must not have been placed by PlaceBound yet, since BoundScopes reads
// which scopes the ranking of single shapes left unranked.
func BoundRanks(g *layoutgraph.Graph) *Ranks {
	bound := BoundScopes(g)
	if len(bound) == 0 {
		return nil
	}
	// A scope with the keyword below a bound one, with nothing but scopes
	// with the keyword between them, is laid out again with it (relaysInside).
	ranked := func(scope *layoutgraph.Node) bool {
		for ; scope != nil; scope = scope.Container {
			if bound[scope] {
				return true
			}
			if !g.HasHierarchyKeyword(scope) {
				return false
			}
		}
		return bound[nil]
	}
	// block is the block the placement ranks n as: the run for a step of a
	// whole run, whose connections between steps are no edges of g.
	block := func(n *layoutgraph.Node) *layoutgraph.Node {
		if run := wholeRun(n); run != nil {
			return run.Vessel
		}
		return n
	}
	var conns []RankedConnection
	next := make(map[*layoutgraph.Node][]*layoutgraph.Node)
	for _, c := range RankedConnections(g) {
		if ranked(c.Scope) {
			conns = append(conns, c)
			next[block(c.FromBlock)] = append(next[block(c.FromBlock)], block(c.ToBlock))
		}
	}
	reaches := func(start, goal *layoutgraph.Node) bool {
		seen := map[*layoutgraph.Node]bool{start: true}
		stack := []*layoutgraph.Node{start}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if n == goal {
				return true
			}
			for _, m := range next[n] {
				if !seen[m] {
					seen[m] = true
					stack = append(stack, m)
				}
			}
		}
		return false
	}
	r := &Ranks{}
	for _, c := range conns {
		p := rankedPair{c.From.ID, c.To.ID, c.FromBlock.ID, c.ToBlock.ID, c.Direction}
		if reaches(block(c.ToBlock), block(c.FromBlock)) {
			r.cycled = append(r.cycled, p)
		} else {
			r.pairs = append(r.pairs, p)
		}
	}
	for _, e := range g.Edges {
		if e.HasSourceArrow() || e.HasTargetArrow() || e.IsLoop() {
			continue
		}
		scope, from, to, ok := blockEnds(e.From, e.To)
		if !ok || !g.HasHierarchyKeyword(scope) || !ranked(scope) {
			continue
		}
		a, b := block(from), block(to)
		if a == b {
			continue
		}
		dir := g.Direction(scope)
		if dir == geo.NONE {
			dir = geo.Bottom
		}
		closes, turnedCloses := reaches(b, a), reaches(a, b)
		switch {
		case closes && turnedCloses:
		case closes:
			r.undirected = append(r.undirected, rankedPair{e.To.ID, e.From.ID, to.ID, from.ID, dir})
			next[b] = append(next[b], a)
		default:
			r.undirected = append(r.undirected, rankedPair{e.From.ID, e.To.ID, from.ID, to.ID, dir})
			next[a] = append(next[a], b)
		}
	}
	return r
}

// wholeRun returns the run of steps that n is a step of when the placement
// ranks that run as one block (runBlock): a run of two steps or more that all
// lie in n's container and have a place. It returns nil otherwise.
func wholeRun(n *layoutgraph.Node) *layoutgraph.Sequence {
	run := n.Sequence
	if run == nil || run.Vessel == nil || len(run.Nodes) < 2 {
		return nil
	}
	for _, step := range run.Nodes {
		if step.Container != n.Container || step.TopLeft == nil {
			return nil
		}
	}
	return run
}

// Backward counts the connections of r that g does not draw forward: neither
// the head's shape nor the block holding it starts where the tail's shape or
// block ends, or later, along the scope's direction, to within a pixel.
func (r *Ranks) Backward(g *layoutgraph.Graph) int {
	if r == nil {
		return 0
	}
	return backward(g, r.pairs)
}

// Holds reports whether g draws every connection of r forward and every
// undirected connection of r's scopes in its written orientation.
func (r *Ranks) Holds(g *layoutgraph.Graph) bool {
	return r == nil || (backward(g, r.pairs) == 0 && backward(g, r.undirected) == 0)
}

// AllBackward counts the ranked connections of r's scopes that g does not
// draw forward, those on a cycle included.
func (r *Ranks) AllBackward(g *layoutgraph.Graph) int {
	if r == nil {
		return 0
	}
	return backward(g, r.pairs) + backward(g, r.cycled)
}

// backward counts the pairs that g does not draw forward (see
// Ranks.Backward).
func backward(g *layoutgraph.Graph, pairs []rankedPair) int {
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(g.Nodes))
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	n := 0
	for _, p := range pairs {
		if !drawnForward(byID[p.from], byID[p.to], p.dir) && !drawnForward(byID[p.fromBlock], byID[p.toBlock], p.dir) {
			n++
		}
	}
	return n
}

func drawnForward(a, b *layoutgraph.Node, dir geo.Orientation) bool {
	if a == nil || b == nil || a.TopLeft == nil || b.TopLeft == nil {
		return false
	}
	switch dir {
	case geo.Top:
		return b.TopLeft.Y+b.Height <= a.TopLeft.Y+1
	case geo.Right:
		return b.TopLeft.X >= a.TopLeft.X+a.Width-1
	case geo.Left:
		return b.TopLeft.X+b.Width <= a.TopLeft.X+1
	default:
		return b.TopLeft.Y >= a.TopLeft.Y+a.Height-1
	}
}

type ranksKey struct{}

// WithRanks returns a context whose refinements must not draw more of the
// connections of ranks backward than the drawing they refine (see
// RanksFrom). The passes that follow a bound placement run under it, so a
// later trial cannot undo the scope's ranks. A nil ranks lifts the rule.
func WithRanks(ctx context.Context, ranks *Ranks) context.Context {
	return context.WithValue(ctx, ranksKey{}, ranks)
}

// RanksFrom returns the Ranks that ctx holds refinements to, or nil.
func RanksFrom(ctx context.Context) *Ranks {
	r, _ := ctx.Value(ranksKey{}).(*Ranks)
	return r
}

// unrankedFramePart reports whether the children joined by pairs fall into a
// connected part that has a container and is not held by one hierarchy.
func unrankedFramePart(pairs [][2]*layoutgraph.Node) bool {
	parent := make(map[*layoutgraph.Node]*layoutgraph.Node)
	var find func(*layoutgraph.Node) *layoutgraph.Node
	find = func(n *layoutgraph.Node) *layoutgraph.Node {
		if p, ok := parent[n]; ok && p != n {
			root := find(p)
			parent[n] = root
			return root
		}
		parent[n] = n
		return n
	}
	for _, pair := range pairs {
		a, b := find(pair[0]), find(pair[1])
		if a != b {
			parent[a] = b
		}
	}
	type part struct {
		hierarchy       *layoutgraph.Hierarchy
		mixed, has, box bool
	}
	parts := make(map[*layoutgraph.Node]*part)
	for n := range parent {
		root := find(n)
		pt := parts[root]
		if pt == nil {
			pt = &part{}
			parts[root] = pt
		}
		if !pt.has {
			pt.hierarchy, pt.has = n.Hierarchy, true
		}
		pt.mixed = pt.mixed || n.Hierarchy == nil || n.Hierarchy != pt.hierarchy
		pt.box = pt.box || n.IsContainer()
	}
	for _, pt := range parts {
		if pt.mixed && pt.box {
			return true
		}
	}
	return false
}

type boundWorkKey struct{}

// WithBoundWork returns a context under which PlaceBound may do at most units
// of work, in place of the engine's budget (limits.MaxEngineWorkUnits).
func WithBoundWork(ctx context.Context, units int64) context.Context {
	return context.WithValue(ctx, boundWorkKey{}, units)
}

// PlaceBound ranks the scopes of BoundScopes. Each one's direct children
// become blocks at the size their own layout gave them, and every connection
// ranks in the lowest scope that holds both its ends, between the blocks that
// hold them. This is the placement of those scopes, not a trial. It works up
// from the deepest scope: a child container is laid out again inside only when
// it is such a scope itself, and any other keeps its arrangement and moves as
// one block, so nothing is ranked because a scope around it is. A scope that is
// not ranked again fits its inside to a child that changed size (makeRoom). A
// scope's direction is its own, else down. It drops the nears that placement derived
// and the clusters of the children of every scope it ranks, and keeps the
// nears in authored (each shape's ID to the ID of the shape it was written to
// be near). A child written to be near a shape that a sibling holds, and joined
// to no shape outside it, stands beside that sibling in its rank (see
// satellites). It reports whether it changed the drawing and, with align,
// whether lining blocks up with the shapes they connect to moved one.
func PlaceBound(ctx context.Context, g *layoutgraph.Graph, order map[layoutgraph.EntityID]int, authored map[layoutgraph.EntityID]layoutgraph.EntityID, headers map[*layoutgraph.Node]bool, align bool) (changed, aligned bool, err error) {
	bound := BoundScopes(g)
	if len(bound) == 0 {
		return false, false, nil
	}
	limit := limits.MaxEngineWorkUnits
	if units, ok := ctx.Value(boundWorkKey{}).(int64); ok {
		limit = units
	}
	guard, err := limits.NewWorkGuard(ctx, "Bound hierarchy", limit)
	if err != nil {
		return false, false, err
	}
	p := nestedPlacement{
		g: g, guard: guard, random: rand.New(rand.NewSource(0)), order: runsInOrder(g, order), headers: headers, align: align,
		bound: bound, holds: make(map[*layoutgraph.Node]bool), authored: authored,
		made: make(map[*layoutgraph.Node]*[2]roomMade),
	}
	for scope := range bound {
		for c := scope; c != nil; c = c.Container {
			p.holds[c] = true
		}
	}
	ok, err := p.settle(ctx, nil)
	if !ok || err != nil {
		return false, false, err
	}
	return true, p.aligned, p.guard.Finish()
}

// runsInOrder returns order with a place for each run of steps. A run ranks
// as one block that its retired vessel stands for (runBlock), which no shape
// of the source is: it takes the place of the first of its steps written.
func runsInOrder(g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) map[layoutgraph.EntityID]int {
	if order == nil || len(g.Sequences) == 0 {
		return order
	}
	written := maps.Clone(order)
	for vessel, run := range g.Sequences {
		first, found := 0, false
		for _, step := range run.Nodes {
			if at, ok := order[step.ID]; ok && (!found || at < first) {
				first, found = at, true
			}
		}
		if found {
			written[vessel.ID] = first
		}
	}
	return written
}

// settle places the bound scopes at and below parent, each one after the
// scopes inside it. A bound parent is then laid out again round its children.
// Any other parent fits the rest of its inside to each child that changed size
// (makeRoom) before the next child is settled, so that each makeRoom starts
// from a drawing in which only that child changed.
func (p *nestedPlacement) settle(ctx context.Context, parent *layoutgraph.Node) (bool, error) {
	g := p.g
	bound := p.bound[parent]
	if !bound && p.made != nil {
		p.made[parent] = &[2]roomMade{}
	}
	for _, child := range g.Containers[parent] {
		if !child.IsContainer() || !p.holds[child] {
			continue
		}
		at, width, height := *child.TopLeft, child.Width, child.Height
		ok, err := p.settle(ctx, child)
		if !ok || err != nil {
			return false, err
		}
		// The child keeps its top left corner.
		child.MoveWithChildren(at.X-child.TopLeft.X, at.Y-child.TopLeft.Y)
		if !bound && (child.Width != width || child.Height != height) && !p.makeRoom(parent, child, width, height) {
			return false, nil
		}
	}
	if bound {
		for _, child := range g.Containers[parent] {
			p.release(parent, child)
		}
		return p.scope(ctx, parent, geo.Bottom)
	}
	return true, nil
}

// rigidUnit returns the child of parent that holds n, n itself included, when
// that child is a container other than child round a bound scope. Such a unit
// is settled on its own (settle), so the room made for child moves it whole or
// not at all: it never grows, and its inside never moves apart from it.
func (p *nestedPlacement) rigidUnit(parent, child, n *layoutgraph.Node) *layoutgraph.Node {
	for c := n; c != nil; c = c.Container {
		if c.Container == parent {
			if c != child && c.IsContainer() && p.holds[c] {
				return c
			}
			return nil
		}
	}
	return nil
}

// direction returns the way scope runs when it is laid out again inside a
// scope that runs around: its own direction, else down if it has the keyword,
// else around. The keyword ranks a scope its own way, never the way of the
// scopes around it.
func (p *nestedPlacement) direction(scope *layoutgraph.Node, around geo.Orientation) geo.Orientation {
	if own := p.g.Direction(scope); own != geo.NONE {
		return own
	}
	if p.g.HasHierarchyKeyword(scope) {
		return geo.Bottom
	}
	return around
}

// relaysInside reports whether laying parent out again lays the inside of its
// child out again too. The keyword ranks only the scope it is written on, so
// below a scope that has it only a container with a keyword of its own is laid
// out again, and that one runs its own way. A bound child is settled before
// the scope around it (see PlaceBound) and moves as it is.
func (p *nestedPlacement) relaysInside(parent, child *layoutgraph.Node) bool {
	if p.bound[child] {
		return false
	}
	return !p.g.HasHierarchyKeyword(parent) || p.g.HasHierarchyKeyword(child)
}

// release takes child out of the hierarchies that the new placement of parent
// replaces, and drops the nears and the cluster that placement derived for
// child. A child laid out again inside releases its own children the same way.
// One kept as it is keeps the hierarchies that hold only its own shapes, and
// the clusters and nears of its inside, however deep it lies. A hierarchy is
// its own when every shape it holds, and every shape that left it for a new
// placement, lies inside it. One that child itself or a sibling released
// before it left, or a shape of another scope laid out again before parent,
// is one that a new placement replaces, whatever shapes it still holds. One
// that only shapes of a scope laid out again inside child left is child's own.
func (p *nestedPlacement) release(parent, child *layoutgraph.Node) {
	g := p.g
	leave := func(n *layoutgraph.Node) {
		if prev := n.Hierarchy; prev != nil {
			if p.left == nil {
				p.left = make(map[*layoutgraph.Hierarchy][]*layoutgraph.Node)
			}
			p.left[prev] = append(p.left[prev], n)
			delete(prev.Levels(), n)
			n.Hierarchy = nil
		}
	}
	leave(child)
	p.forgetDerivedNearsAndCluster(child)
	if !child.IsContainer() {
		return
	}
	if p.relaysInside(parent, child) {
		for _, grandchild := range g.Containers[child] {
			p.release(child, grandchild)
		}
		return
	}
	local := make(map[*layoutgraph.Hierarchy]bool)
	inside := func(h *layoutgraph.Hierarchy) bool {
		if is, ok := local[h]; ok {
			return is
		}
		is := true
		for _, n := range p.left[h] {
			if n == child || !n.IsDescendantOf(child) {
				is = false
				break
			}
		}
		for n := range h.Levels() {
			if !is {
				break
			}
			if n == child || !n.IsDescendantOf(child) {
				is = false
			}
		}
		local[h] = is
		return is
	}
	for _, member := range g.AllDescendantNodes(child, false) {
		if prev := member.Hierarchy; prev != nil && !inside(prev) {
			leave(member)
		}
	}
}

// forgetDerivedNearsAndCluster drops the nears of n, on both sides, except
// those written in the source, and n's cluster. Derived nears and clusters
// only join siblings, so a scope that is laid out again loses its own and the
// rest of the drawing keeps the others.
func (p *nestedPlacement) forgetDerivedNearsAndCluster(n *layoutgraph.Node) {
	g := p.g
	written := func(a, b *layoutgraph.Node) bool {
		to, ok := p.authored[a.ID]
		return ok && to == b.ID
	}
	for near := range n.Nears {
		if written(n, near) || written(near, n) {
			continue
		}
		delete(near.Nears, n)
		delete(n.Nears, near)
	}
	if c := n.Cluster; c != nil {
		delete(g.Clusters, c.Vessel)
		c.Vessel.UnmarkClusterVessel()
		g.DetachClusterVesselReferences(c.Vessel)
		n.Cluster = nil
	}
}

// roomMade is what making room for the children of one scope did along one
// axis (makeRoom): how far it moved each shape of the scope, and how far it
// grew the scope. It is lost once the shapes moved some other way.
type roomMade struct {
	moved map[*layoutgraph.Node]float64
	grown float64
	lost  bool
}

// move notes that n moved by d.
func (r *roomMade) move(n *layoutgraph.Node, d float64) {
	if r.moved == nil {
		r.moved = make(map[*layoutgraph.Node]float64)
	}
	r.moved[n] += d
}

// makeRoom fits the rest of parent's inside, without laying parent out again,
// to child, which was width by height and keeps its top left corner. When
// child grew, every shape of parent that starts right of its old box moves
// right by the width child gained less the room already there: as far as each
// of those shapes, and parent's end, moved away from child when parent made
// room for the children settled before it. Each keeps at least the distance
// from child that it had before then. A container that reaches across that
// line, and then parent, grows as far as its shapes now need to end as far
// inside it as they did, and no further: room it already had, as beside a
// taller shape, takes what child gained. Likewise below, by the height child
// gained.
// When it shrank, the shapes past its old box move back toward it (closeUp).
// The steps of a run move as one shape, from where the run starts, so their
// chevrons still interlock, and so does another container round a bound
// scope, which keeps its inside (rigidUnit). Shapes keep their order along
// both axes, so a connection that ran forward still does. It fails if a shape
// with a fixed position would have to move out of the way.
func (p *nestedPlacement) makeRoom(parent, child *layoutgraph.Node, width, height float64) bool {
	g := p.g
	x, y := child.TopLeft.X+width, child.TopLeft.Y+height
	dx, dy := max(0, child.Width-width), max(0, child.Height-height)
	made := p.made[parent]
	if dx > 0 || dy > 0 {
		start := runStarts()
		type move struct {
			n              *layoutgraph.Node
			mx, my, gx, gy bool
		}
		var moves []move
		// room is the room already past child's old box along each axis.
		room := [2]float64{math.Inf(1), math.Inf(1)}
		if parent != nil && made != nil {
			room = [2]float64{made[0].grown - made[0].moved[child], made[1].grown - made[1].moved[child]}
		}
		for _, n := range g.Nodes {
			// A node counts as its own descendant: child and parent are not
			// among the shapes that make room.
			if n == parent || n.TopLeft == nil || n.IsDescendantOf(child) || (parent != nil && !n.IsDescendantOf(parent)) {
				continue
			}
			at, whole := start(n), n
			unit := p.rigidUnit(parent, child, n)
			if unit != nil {
				at, whole = *unit.TopLeft, unit
			}
			mx, my := dx > 0 && at.X >= x, dy > 0 && at.Y >= y
			if made != nil && mx {
				room[0] = min(room[0], made[0].moved[whole]-made[0].moved[child])
			}
			if made != nil && my {
				room[1] = min(room[1], made[1].moved[whole]-made[1].moved[child])
			}
			grows := n.IsContainer() && unit == nil
			gx := dx > 0 && grows && !mx && n.TopLeft.X+n.Width > x
			gy := dy > 0 && grows && !my && n.TopLeft.Y+n.Height > y
			moves = append(moves, move{n, mx, my, gx, gy})
		}
		if made == nil || made[0].lost {
			room[0] = 0
		}
		if made == nil || made[1].lost {
			room[1] = 0
		}
		dx, dy = max(0, dx-max(0, room[0])), max(0, dy-max(0, room[1]))
		for _, m := range moves {
			if ((m.mx || m.gx) && dx > 0 || (m.my || m.gy) && dy > 0) && m.n.FixedTopLeft != nil {
				return false
			}
		}
		// spare is how far c ends past the shapes it holds along each axis,
		// child at the size it had before it changed when before, and none
		// when it holds no shape with a place.
		spare := func(c *layoutgraph.Node, before bool) [2]float64 {
			reach := [2]float64{math.Inf(-1), math.Inf(-1)}
			for _, k := range g.Containers[c] {
				if k.TopLeft == nil {
					continue
				}
				w, h := k.Width, k.Height
				if k == child && before {
					w, h = width, height
				}
				reach = [2]float64{max(reach[0], k.TopLeft.X+w), max(reach[1], k.TopLeft.Y+h)}
			}
			if math.IsInf(reach[0], -1) {
				return [2]float64{}
			}
			return [2]float64{c.TopLeft.X + c.Width - reach[0], c.TopLeft.Y + c.Height - reach[1]}
		}
		// grow makes c, along the axes asked, end past its shapes by as much
		// as it did (was) where it no longer does, and returns how far it grew.
		grow := func(c *layoutgraph.Node, was [2]float64, alongX, alongY bool) (gx, gy float64) {
			now := spare(c, false)
			if alongX {
				gx = max(0, was[0]-now[0])
				c.Width += gx
			}
			if alongY {
				gy = max(0, was[1]-now[1])
				c.Height += gy
			}
			return gx, gy
		}
		type growing struct {
			c      *layoutgraph.Node
			x, y   bool
			was    [2]float64
			nested int
		}
		var grows []growing
		deepest := 0
		for _, m := range moves {
			if m.gx && dx > 0 || m.gy && dy > 0 {
				nested := 0
				for c := m.n.Container; c != nil; c = c.Container {
					nested++
				}
				deepest = max(deepest, nested)
				grows = append(grows, growing{m.n, m.gx && dx > 0, m.gy && dy > 0, spare(m.n, true), nested})
			}
		}
		var parentWas [2]float64
		if parent != nil {
			parentWas = spare(parent, true)
		}
		for _, m := range moves {
			n := m.n
			if m.mx && dx > 0 {
				n.TopLeft.X += dx
				if made != nil {
					made[0].move(n, dx)
				}
			}
			if m.my && dy > 0 {
				n.TopLeft.Y += dy
				if made != nil {
					made[1].move(n, dy)
				}
			}
		}
		// The deepest containers grow first, so that each one round them
		// grows to hold them as they end up.
		for nested := deepest; nested >= 0; nested-- {
			for _, gr := range grows {
				if gr.nested == nested {
					grow(gr.c, gr.was, gr.x, gr.y)
				}
			}
		}
		if parent != nil && (dx > 0 || dy > 0) {
			if parent.FixedTopLeft != nil {
				return false
			}
			at := *parent.TopLeft
			rectangular := parent.Shape.IsRectangular() && !parent.Shape.AspectRatio1()
			gx, gy := dx, dy
			if rectangular {
				gx, gy = grow(parent, parentWas, dx > 0, dy > 0)
			} else {
				parent.Width += dx
				parent.Height += dy
			}
			if made != nil {
				made[0].grown += gx
				made[1].grown += gy
			}
			if !rectangular {
				// Other shapes hold their content in a smaller box that does
				// not grow with them one to one. Fit the shape round its
				// content again and keep its top left corner.
				parent.WrapChildren()
				parent.MoveWithChildren(at.X-parent.TopLeft.X, at.Y-parent.TopLeft.Y)
				if made != nil {
					made[0].lost, made[1].lost = true, true
				}
			}
		}
	}
	// Fitting a parent that is not a rectangle round its content again can
	// move child with the rest of it: the lines its old box ended on move too.
	// Child starts before them and, as it shrank, ends before them, so it
	// stays where it is and is not fitted round its content (closeUp).
	x, y = child.TopLeft.X+width, child.TopLeft.Y+height
	if child.Height < height {
		if made != nil {
			made[1].lost = true
		}
		p.closeUp(parent, child, y, height-child.Height, false)
	}
	if child.Width < width {
		if made != nil {
			made[0].lost = true
		}
		p.closeUp(parent, child, x, width-child.Width, true)
	}
	return true
}

// closeUp gives back the room that child, which shrank by lost along one axis
// (x when alongX), no longer takes: the shapes of parent that start past line,
// where child used to end, move back toward it together, as makeRoom moves
// them away from a child that grew. They move by lost, or by as much less as
// keeps each ConnectedNodeGap clear of every shape that stays where the two
// meet across the axis, keeps each inside the containers that stay round it
// no nearer their start than their nearest shape, and keeps a connection
// between a shape that moves and one that stays running the way it ran, with
// that gap and the room for its label between them. Then a container that
// reaches across line, parent among them, ends as far past its shapes as it
// did. Child, which starts and now ends before line, stays where it is, and
// another container round a bound scope moves whole or not at all
// (rigidUnit). Nothing moves when a shape with a
// fixed position would have to.
func (p *nestedPlacement) closeUp(parent, child *layoutgraph.Node, line, lost float64, alongX bool) {
	g := p.g
	span := func(n *layoutgraph.Node) (lo, hi, acrossLo, acrossHi float64) {
		if alongX {
			return n.TopLeft.X, n.TopLeft.X + n.Width, n.TopLeft.Y, n.TopLeft.Y + n.Height
		}
		return n.TopLeft.Y, n.TopLeft.Y + n.Height, n.TopLeft.X, n.TopLeft.X + n.Width
	}
	start := runStarts()
	moves := make(map[*layoutgraph.Node]bool)
	var movers, stays []*layoutgraph.Node
	for _, n := range g.Nodes {
		if n == parent || n.TopLeft == nil || (n != child && n.IsDescendantOf(child)) || (parent != nil && !n.IsDescendantOf(parent)) {
			continue
		}
		at := start(n)
		unit := p.rigidUnit(parent, child, n)
		if unit != nil {
			at = *unit.TopLeft
		}
		if (alongX && at.X < line) || (!alongX && at.Y < line) {
			// The inside of a unit that stays stays with it.
			if unit == nil || unit == n {
				stays = append(stays, n)
			}
			continue
		}
		if n.FixedTopLeft != nil {
			return
		}
		moves[n] = true
		movers = append(movers, n)
	}
	// reach is span widened by the outside labels, icons and loops of n.
	reach := func(n *layoutgraph.Node) (lo, hi, acrossLo, acrossHi float64) {
		lo, hi, acrossLo, acrossHi = span(n)
		left, top, right, bottom := shapeMargins(n)
		if alongX {
			return lo - left, hi + right, acrossLo - top, acrossHi + bottom
		}
		return lo - top, hi + bottom, acrossLo - left, acrossHi + right
	}
	// inner is how close to its start a container that stays keeps its
	// shapes: a shape of it that moves comes no closer than that.
	inner := make(map[*layoutgraph.Node]float64)
	innerOf := func(c *layoutgraph.Node) float64 {
		if room, ok := inner[c]; ok {
			return room
		}
		lo, _, _, _ := span(c)
		room := math.Inf(1)
		for _, d := range g.AllDescendantNodes(c, false) {
			if d.TopLeft != nil {
				dlo, _, _, _ := reach(d)
				room = min(room, dlo-lo)
			}
		}
		inner[c] = room
		return room
	}
	gap := float64(layoutgraph.ConnectedNodeGap)
	// before reports whether n's box ends where m's box starts, or earlier.
	// Their margins may overlap already: then m does not move closer.
	before := func(n, m *layoutgraph.Node) bool {
		_, hi, _, _ := span(n)
		lo, _, _, _ := span(m)
		return lo >= hi
	}
	by := lost
	for _, m := range movers {
		lo, _, alo, ahi := reach(m)
		for _, n := range stays {
			if m.IsDescendantOf(n) {
				nlo, _, _, _ := span(n)
				by = min(by, max(0, lo-nlo-innerOf(n)))
			} else if _, hi, blo, bhi := reach(n); before(n, m) && alo < bhi+gap && blo < ahi+gap {
				by = min(by, max(0, lo-hi-gap))
			}
		}
	}
	for _, e := range g.Edges {
		a, b := e.From, e.To
		if moves[b] {
			a, b = b, a
		}
		if !moves[a] || moves[b] || b.TopLeft == nil {
			continue
		}
		lo, _, _, _ := reach(a)
		if _, hi, _, _ := reach(b); before(b, a) {
			need := gap
			if e.Label != nil && alongX {
				need += e.Label.Width
			} else if e.Label != nil {
				need += e.Label.Height
			}
			by = min(by, max(0, lo-hi-need))
		}
	}
	// How far past its shapes each container that reaches across line ends,
	// read before they move. Parent ended past child's old box.
	end := func(c *layoutgraph.Node) (float64, bool) {
		last, any := math.Inf(-1), false
		for _, d := range g.AllDescendantNodes(c, false) {
			if d.TopLeft != nil {
				_, hi, _, _ := span(d)
				last, any = max(last, hi), true
			}
		}
		return last, any
	}
	fitted := func(c *layoutgraph.Node) bool {
		return c.IsContainer() && c.FixedTopLeft == nil && !c.RigidSize && c.Shape.IsRectangular() && !c.Shape.AspectRatio1()
	}
	// least is the length a container keeps whatever its shapes need: the
	// size written on it and the room for the label inside it.
	least := func(c *layoutgraph.Node) float64 {
		size, written := 0.0, c.DesiredHeight
		if alongX {
			written = c.DesiredWidth
		}
		if written != nil {
			size = *written
		}
		if c.Label != nil && !c.Label.Position.IsOutside() {
			if alongX {
				size = max(size, c.Label.Width+2*label.PADDING)
			} else {
				size = max(size, c.Label.Height+2*label.PADDING)
			}
		}
		return size
	}
	type fit struct {
		c     *layoutgraph.Node
		depth int
		pad   float64
	}
	var fits []fit
	deepest := 0
	for _, c := range stays {
		if !fitted(c) || p.rigidUnit(parent, child, c) != nil {
			continue
		}
		_, hi, _, _ := span(c)
		last, ok := end(c)
		if hi <= line || !ok {
			continue
		}
		depth := 1
		for up := c.Container; up != nil && up != parent; up = up.Container {
			depth++
		}
		deepest = max(deepest, depth)
		fits = append(fits, fit{c, depth, max(0, hi-last)})
	}
	if parent != nil && fitted(parent) {
		if last, ok := end(parent); ok {
			_, hi, _, _ := span(parent)
			fits = append(fits, fit{parent, 0, max(0, hi-max(last, line))})
		}
	}
	if by > 0 {
		for _, m := range movers {
			if alongX {
				m.TopLeft.X -= by
			} else {
				m.TopLeft.Y -= by
			}
		}
	}
	// Inner containers first, as the outer ones end past them.
	for depth := deepest; depth >= 0; depth-- {
		for _, f := range fits {
			if f.depth != depth {
				continue
			}
			lo, hi, _, _ := span(f.c)
			last, _ := end(f.c)
			if to := max(last+f.pad, lo+least(f.c)); to < hi {
				if alongX {
					f.c.Width = to - lo
				} else {
					f.c.Height = to - lo
				}
			}
		}
	}
}

// runStarts returns where a shape starts, or for a step of a run, where the
// whole run starts, so that the steps move as one shape.
func runStarts() func(*layoutgraph.Node) geo.Point {
	starts := make(map[*layoutgraph.Sequence]*geo.Point)
	return func(n *layoutgraph.Node) geo.Point {
		run := n.Sequence
		if run == nil {
			return *n.TopLeft
		}
		if starts[run] == nil {
			tl, _ := layoutgraph.Nodes(run.Nodes).BoundingBox()
			starts[run] = tl
		}
		return *starts[run]
	}
}
