package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Leave the shape and size of an explicitly constrained scope to its owner.
func freeLayoutScopes(input seedInput, minChildren int) map[layoutgraph.EntityID]bool {
	free := make(map[layoutgraph.EntityID]bool)
	isFree := func(o *d2graph.Object) bool {
		return !o.IsHierarchical() && !o.IsOrthogonal() && (o.Shape.Value == "" || o.Shape.Value == d2target.ShapeRectangle) &&
			o.WidthAttr == nil && o.HeightAttr == nil
	}
	for o, id := range input.bindings.objectIDs {
		if len(o.ChildrenArray) >= minChildren && isFree(o) {
			free[id] = true
		}
		if p := o.Parent; p != nil && p.Parent == nil && isFree(p) && !p.IsGridDiagram() {
			free[0] = true
		}
	}
	return free
}

// Rank a meeting of independent flows. At the root, pure trees already get
// dedicated port placement, shared stems, and caption spacing. Try ranking
// the whole board only when its projected connections also contain a cycle
// in their undirected graph (for example, two lanes splitting and rejoining).
func rankedScopeTrial(ctx context.Context, input seedInput, best seedResult) (seedInput, bool, error) {
	bends := countRouteBends(best.graph)
	if bends < 2 {
		return input, false, ctx.Err()
	}
	free := freeLayoutScopes(input, 3)
	for o := range input.bindings.objectIDs {
		if o.WidthAttr == nil && o.HeightAttr == nil {
			continue
		}
		// Ranking can shrink an unconstrained peer that the ordinary placement
		// sized to match a fixed member of its group.
		for p := o.Parent; p != nil; p = p.Parent {
			delete(free, input.bindings.objectIDs[p])
		}
	}
	if len(free) == 0 {
		return input, false, ctx.Err()
	}
	g := input.graph
	type inlet struct {
		previous          *layoutgraph.Node
		merges, needsRoom bool
	}
	incoming := make(map[*layoutgraph.Node]inlet)
	small := len(g.Edges) <= 8
	worthPlacing := rankableArrivals(best.graph, small)
	if !small && len(worthPlacing) == 0 {
		return input, false, ctx.Err()
	}
	rank := make(map[layoutgraph.EntityID]bool)
	rootPairs := make(map[[2]layoutgraph.EntityID]bool)
	participants := make(map[layoutgraph.EntityID]bool)
	for _, e := range g.Edges {
		from, to, ok := e.DirectedEndpoints()
		if !ok || from == to || e.IsInvisible {
			continue
		}
		p := from.NearestSharedAncestor(to)
		id := p.IDValue()
		if !free[id] || len(g.Containers[p]) < 3 {
			continue
		}
		a, b := childInScope(from, p), childInScope(to, p)
		if a == nil || b == nil || a == b {
			continue
		}
		in := incoming[b]
		in.merges = in.merges || in.previous != nil && in.previous != a
		in.needsRoom = in.needsRoom || small && p == nil || worthPlacing[e.ID]
		in.previous = a
		incoming[b] = in
		if in.merges && in.needsRoom {
			rank[id] = true
		}
		if p == nil {
			pair := [2]layoutgraph.EntityID{min(a.ID, b.ID), max(a.ID, b.ID)}
			rootPairs[pair] = true
			participants[a.ID], participants[b.ID] = true, true
		}
	}
	// A forest has fewer distinct links than participating vertices. This
	// conservative test also skips a lone cycle surrounded by unrelated trees.
	if len(rootPairs) < len(participants) {
		delete(rank, 0)
	}
	// Forcing the whole drawing into ranks is expensive. If its paths are
	// already short and mostly straight, try local changes only. A crossing
	// or a hidden terminal still warrants a root trial even with few bends.
	if small && rank[0] && bends < len(best.graph.Edges) {
		m, err := quality.Inspect(ctx, best.graph)
		if err != nil {
			return input, false, err
		}
		if m.InteriorCrossings == 0 && m.HiddenTerminals == 0 && m.RouteObstructions == 0 &&
			m.TextOcclusions == 0 && m.NodeOverlaps == 0 && m.Detour < 0.01 {
			delete(rank, 0)
		}
	}
	if len(rank) == 0 {
		return input, false, ctx.Err()
	}
	trial, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return input, false, err
	}
	trial.IsRootHierarchy = trial.IsRootHierarchy || rank[0]
	for _, n := range trial.Nodes {
		n.ForceHierarchy = n.ForceHierarchy || rank[n.ID]
	}
	trial.MarkSharedInput()
	return seedInput{graph: trial, bindings: input.bindings}, true, nil
}

// Ranking can separate branches that disappear into one tip. Compare the
// actual endpoints inside each scope: paths running to different children of
// the same frame are already distinct arrivals. A small drawing also tries
// bent approaches: a single detour can account for much of its total wire.
func rankableArrivals(g *layoutgraph.Graph, small bool) map[layoutgraph.EntityID]bool {
	type port struct {
		scope, target *layoutgraph.Node
		point         geo.Point
	}
	type approach struct {
		edge   layoutgraph.EntityID
		branch *layoutgraph.Node
	}
	needsRoom := make(map[layoutgraph.EntityID]bool)
	first := make(map[port]approach)
	for _, e := range g.Edges {
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		if small && !e.IsStraight() {
			needsRoom[e.ID] = true
		}
		tip := e.Points[len(e.Points)-1]
		if to == e.From {
			tip = e.Points[0]
		}
		scope := from.NearestSharedAncestor(to)
		key := port{scope, to, *tip}
		branch := childInScope(from, scope)
		if prior, ok := first[key]; !ok {
			first[key] = approach{e.ID, branch}
		} else if prior.branch != branch {
			needsRoom[prior.edge], needsRoom[e.ID] = true, true
		}
	}
	return needsRoom
}

// A single process chain can run across its frame while the enclosing diagram
// reads downward. Try that when at least one stage also talks to the outside.
func perpendicularScopeTrial(ctx context.Context, input seedInput, best seedResult) (seedInput, bool, error) {
	if countRouteBends(best.graph) < 2 {
		return input, false, ctx.Err()
	}
	free := freeLayoutScopes(input, 3)
	if len(free) == 0 {
		return input, false, ctx.Err()
	}
	g := input.graph
	// Turning a chain can shorten its bent connections to adjacent stages.
	// The rest of the drawing may be tangled even when every connection
	// along this particular chain already runs straight.
	bent := make(map[layoutgraph.EntityID]bool)
	for _, e := range best.graph.Edges {
		if e.IsInvisible || e.IsStraight() {
			continue
		}
		bent[e.From.ID], bent[e.To.ID] = true, true
		bent[e.From.Container.IDValue()], bent[e.To.Container.IDValue()] = true, true
	}
	lo, hi := best.graph.BoundingBox()
	width := hi.X - lo.X
	maxWidth := max(width/0.8, width+layoutgraph.ConnectedNodeGap)
	turn := make(map[layoutgraph.EntityID]geo.Orientation)
	for _, p := range g.Nodes {
		if !bent[p.ID] || !free[p.ID] || g.Direction(p) != geo.NONE || !exposedProcessChain(p, g.Containers[p]) {
			continue
		}
		parent := p.Container
		dir := g.Direction(parent)
		for dir == geo.NONE && parent != nil {
			parent = parent.Container
			dir = g.Direction(parent)
		}
		if dir.IsHorizontal() {
			turn[p.ID] = geo.Bottom
			continue
		}
		// Even with zero gaps, a horizontal row must fit within the
		// finished selector's width allowance.
		row := 0.
		for _, child := range g.Containers[p] {
			row += child.Width
		}
		if row <= maxWidth {
			turn[p.ID] = geo.Right
		}
	}
	if len(turn) == 0 {
		return input, false, ctx.Err()
	}
	trial, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return input, false, err
	}
	for _, n := range trial.Nodes {
		if dir, ok := turn[n.ID]; ok {
			trial.Directions[n] = dir
		}
	}
	trial.MarkSharedInput()
	return seedInput{graph: trial, bindings: input.bindings}, true, nil
}

func exposedProcessChain(scope *layoutgraph.Node, kids []*layoutgraph.Node) bool {
	if len(kids) < 3 {
		return false
	}
	next := make(map[*layoutgraph.Node]*layoutgraph.Node)
	prev := make(map[*layoutgraph.Node]*layoutgraph.Node)
	exposed := false
	for _, n := range kids {
		if n.IsContainer() || n.RigidSize {
			return false
		}
		for _, e := range n.Edges {
			if e.IsInvisible {
				continue
			}
			if e.From.Container != scope || e.To.Container != scope {
				exposed = true
				continue
			}
			from, to, directed := e.DirectedEndpoints()
			if !directed || from == to {
				return false
			}
			if (next[from] != nil && next[from] != to) || (prev[to] != nil && prev[to] != from) {
				return false
			}
			next[from], prev[to] = to, from
		}
	}
	if !exposed || len(next) != len(kids)-1 {
		return false
	}
	// A path plus an isolated cycle can satisfy the degree checks.
	for _, n := range kids {
		if prev[n] == nil {
			count := 0
			for n != nil {
				count++
				n = next[n]
			}
			return count == len(kids)
		}
	}
	return false
}

// Rebind authored hints to the trial's node pointers before scoring the
// completed drawing against the original input. A temporary direction must
// not be counted as a direction the author asked the diagram to follow.
func restoreScopeHints(original seedInput, candidate *layoutgraph.Graph) {
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(original.graph.Nodes))
	for _, n := range original.graph.Nodes {
		byID[n.ID] = n
	}
	candidate.IsRootHierarchy = original.graph.IsRootHierarchy
	for _, n := range candidate.Nodes {
		if o := byID[n.ID]; o != nil {
			n.ForceHierarchy = o.ForceHierarchy
			if _, ok := original.graph.Directions[o]; !ok {
				delete(candidate.Directions, n)
			}
		}
	}
}
