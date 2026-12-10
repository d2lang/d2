package hierarchy

import (
	"context"
	"math/rand"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// BoundScopes returns the scopes that shape: hierarchy asks to rank and the
// ranking of single shapes left unranked: the diagram (the nil key) or a
// container with the keyword, in which a connection joins two children that no
// one hierarchy holds, in a connected part with a container among them. That
// ranking takes a container only as a frame without connections inside, whose
// children rank in the outer scope, so it gives up on such a part. A scope
// holding a shape with a fixed position is left out: its blocks cannot move.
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
// connections.
type Ranks struct {
	pairs []rankedPair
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
	var conns []RankedConnection
	next := make(map[*layoutgraph.Node][]*layoutgraph.Node)
	for _, c := range RankedConnections(g) {
		if ranked(c.Scope) {
			conns = append(conns, c)
			next[c.FromBlock] = append(next[c.FromBlock], c.ToBlock)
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
		if !reaches(c.ToBlock, c.FromBlock) {
			r.pairs = append(r.pairs, rankedPair{c.From.ID, c.To.ID, c.FromBlock.ID, c.ToBlock.ID, c.Direction})
		}
	}
	return r
}

// Backward counts the connections of r that g does not draw forward: neither
// the head's shape nor the block holding it starts where the tail's shape or
// block ends, or later, along the scope's direction, to within a pixel.
func (r *Ranks) Backward(g *layoutgraph.Graph) int {
	if r == nil {
		return 0
	}
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(g.Nodes))
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	backward := 0
	for _, p := range r.pairs {
		if !drawnForward(byID[p.from], byID[p.to], p.dir) && !drawnForward(byID[p.fromBlock], byID[p.toBlock], p.dir) {
			backward++
		}
	}
	return backward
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

// PlaceBound ranks the scopes of BoundScopes. Each one's direct children
// become blocks at the size their own layout gave them, and every connection
// ranks in the lowest scope that holds both its ends, between the blocks that
// hold them. This is the placement of those scopes, not a trial. It works up
// from the deepest scope: a child container is laid out again inside only when
// it is such a scope itself, and any other keeps its arrangement and moves as
// one block, so nothing is ranked because a scope around it is. A scope that is
// not ranked again makes room for a child that grew (makeRoom). A scope's
// direction is its own, else down. It drops the nears that placement derived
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
	guard, err := limits.NewWorkGuard(ctx, "Bound hierarchy", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, false, err
	}
	p := nestedPlacement{
		g: g, guard: guard, random: rand.New(rand.NewSource(0)), order: order, headers: headers, align: align,
		bound: bound, holds: make(map[*layoutgraph.Node]bool), authored: authored,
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

// settle places the bound scopes at and below parent, each one after the
// scopes inside it, and makes room in parent for a child that grew.
func (p *nestedPlacement) settle(ctx context.Context, parent *layoutgraph.Node) (bool, error) {
	g := p.g
	type grown struct {
		child *layoutgraph.Node
		was   geo.Box
	}
	var changed []grown
	for _, child := range g.Containers[parent] {
		if !child.IsContainer() || !p.holds[child] {
			continue
		}
		was := geo.Box{TopLeft: geo.NewPoint(child.TopLeft.X, child.TopLeft.Y), Width: child.Width, Height: child.Height}
		ok, err := p.settle(ctx, child)
		if !ok || err != nil {
			return false, err
		}
		if *child.TopLeft != *was.TopLeft || child.Width != was.Width || child.Height != was.Height {
			changed = append(changed, grown{child, was})
		}
	}
	if p.bound[parent] {
		for _, child := range g.Containers[parent] {
			p.release(parent, child)
		}
		return p.scope(ctx, parent, geo.Bottom)
	}
	for _, c := range changed {
		if !p.makeRoom(parent, c.child, c.was) {
			return false, nil
		}
	}
	return true, nil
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
// the clusters and nears of its inside, however deep it lies.
func (p *nestedPlacement) release(parent, child *layoutgraph.Node) {
	g := p.g
	leave := func(n *layoutgraph.Node) {
		if prev := n.Hierarchy; prev != nil {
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
		for n := range h.Levels() {
			if n == child || !n.IsDescendantOf(child) {
				is = false
				break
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

// makeRoom keeps child, which grew from the box was, clear of the rest of
// parent's inside without laying parent out again. child keeps its top left
// corner. Every shape of parent that starts right of was moves right by the
// width child gained, every one that starts below it moves down by the height
// child gained, and a container that reaches across either line grows by as
// much, as does parent. The steps of a run move as one shape, from where the
// run starts, so their chevrons still interlock. Shapes keep their order along
// both axes, so a connection that ran forward still does. It fails if a shape
// with a fixed position would have to move.
func (p *nestedPlacement) makeRoom(parent, child *layoutgraph.Node, was geo.Box) bool {
	g := p.g
	child.MoveWithChildren(was.TopLeft.X-child.TopLeft.X, was.TopLeft.Y-child.TopLeft.Y)
	x, y := was.TopLeft.X+was.Width, was.TopLeft.Y+was.Height
	dx, dy := max(0, child.Width-was.Width), max(0, child.Height-was.Height)
	if dx == 0 && dy == 0 {
		return true
	}
	runStarts := make(map[*layoutgraph.Sequence]*geo.Point)
	start := func(n *layoutgraph.Node) geo.Point {
		run := n.Sequence
		if run == nil {
			return *n.TopLeft
		}
		if runStarts[run] == nil {
			tl, _ := layoutgraph.Nodes(run.Nodes).BoundingBox()
			runStarts[run] = tl
		}
		return *runStarts[run]
	}
	type move struct {
		n      *layoutgraph.Node
		mx, my bool
	}
	var moved []move
	for _, n := range g.Nodes {
		if n == child || n.TopLeft == nil || n.IsDescendantOf(child) || (parent != nil && !n.IsDescendantOf(parent)) {
			continue
		}
		at := start(n)
		mx, my := at.X >= x, at.Y >= y
		gx := n.IsContainer() && !mx && n.TopLeft.X+n.Width > x
		gy := n.IsContainer() && !my && n.TopLeft.Y+n.Height > y
		if (mx || my || gx || gy) && n.FixedTopLeft != nil {
			return false
		}
		moved = append(moved, move{n, mx, my})
	}
	for _, m := range moved {
		n := m.n
		if m.mx {
			n.TopLeft.X += dx
		} else if n.IsContainer() && n.TopLeft.X+n.Width > x {
			n.Width += dx
		}
		if m.my {
			n.TopLeft.Y += dy
		} else if n.IsContainer() && n.TopLeft.Y+n.Height > y {
			n.Height += dy
		}
	}
	if parent == nil {
		return true
	}
	if parent.FixedTopLeft != nil {
		return false
	}
	at := *parent.TopLeft
	parent.Width += dx
	parent.Height += dy
	if !parent.Shape.IsRectangular() || parent.Shape.AspectRatio1() {
		// Other shapes hold their content in a smaller box that does not grow
		// with them one to one. Fit the shape round its content again and keep
		// its top left corner.
		parent.WrapChildren()
		parent.MoveWithChildren(at.X-parent.TopLeft.X, at.Y-parent.TopLeft.Y)
	}
	return true
}
