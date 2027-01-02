package channels

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

type tapSpaceKey struct{}

// WithTapSpace reserves room beside the nodes where a projected
// branch will meet a connector after the ranker has finished.
func WithTapSpace(ctx context.Context, space map[string]geo.Point) context.Context {
	return context.WithValue(ctx, tapSpaceKey{}, space)
}

// Layout lays out an explicitly ranked diagram on a private graph.
// The caller discards the graph if a constraint needs the general solver.
func Layout(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	dir := g.Direction(nil)
	if dir == geo.NONE {
		dir = defaultFlow(g)
	}
	var guard limits.WorkGuard
	if err := guard.Init(ctx, "hierarchical channels", limits.MaxEngineWorkUnits); err != nil {
		return false, err
	}
	input := scope{nodes: g.Nodes, edges: g.Edges, dir: dir}
	input.space, _ = ctx.Value(tapSpaceKey{}).(map[string]geo.Point)
	return input.draw(g, &guard)
}

// With a single external connection the child position inside a rigid
// diagram is already known. In the absence of an authored direction,
// use the nearest exit and leave the other ranks in their default flow.
func defaultFlow(g *layoutgraph.Graph) geo.Orientation {
	if len(g.Nodes) != 2 || len(g.Edges) != 1 || !g.Edges[0].IsNestedProxy {
		return geo.Bottom
	}
	e := g.Edges[0]
	dir, distance := geo.Bottom, math.Inf(1)
	for _, side := range []geo.Orientation{geo.Bottom, geo.Right, geo.Left, geo.Top} {
		d := anchorDistance(e.From, e.FromAnchor, side) + anchorDistance(e.To, e.ToAnchor, side.GetOpposite())
		if d < distance {
			dir, distance = side, d
		}
	}
	return dir
}

func anchorDistance(n *layoutgraph.Node, a layoutgraph.NestedAnchor, side geo.Orientation) float64 {
	if !a.Valid {
		return 0
	}
	switch side {
	case geo.Left:
		return a.X
	case geo.Right:
		return n.Width - a.X - a.Width
	case geo.Top:
		return a.Y
	default:
		return n.Height - a.Y - a.Height
	}
}

func (s *scope) draw(g *layoutgraph.Graph, guard *limits.WorkGuard) (bool, error) {
	if err := guard.Add(int64(len(s.nodes) + len(s.edges))); err != nil {
		return false, err
	}
	p := plan{stack: s.stack, outerReverse: s.outerReverse, horizontal: s.dir.IsHorizontal(), reverse: s.dir == geo.Left || s.dir == geo.Top, guard: guard}
	nodes, edges := s.nodes, s.edges
	// A one-shape board (including each sample of a tween) has no
	// sibling order, channel or frame to solve. Use the same sizing
	// and label rules as for a leaf inside an ordinary row.
	if s.frame == nil && len(nodes) == 1 && len(edges) == 0 && nodes[0].FixedTopLeft == nil && len(nodes[0].Nears) == 0 && !nodes[0].ForceOrthogonal {
		n := nodes[0]
		if err := p.fit(&cell{node: n}); err != nil {
			return false, err
		}
		t, _, _, l := n.OuterVisualMargins()
		n.TopLeft.X, n.TopLeft.Y = l, t
		return true, guard.Finish()
	}
	var split map[*layoutgraph.Node]*scope
	var children []*scope
	for _, n := range nodes {
		if n.IsContainer() && g.Direction(n) != geo.NONE && g.Direction(n) != s.dir {
			var err error
			nodes, edges, split, children, err = s.split(g, guard)
			if err != nil {
				return false, err
			}
			p.dock = projectPorts(edges, split)
			for _, child := range children {
				child.dock, child.space = p.dock, s.space
				if ok, err := child.draw(g, guard); err != nil || !ok {
					return false, err
				}
			}
			break
		}
	}
	if s.dock {
		for _, n := range nodes {
			if err := guard.Add(int64(len(n.Edges))); err != nil {
				return false, err
			}
		}
		s.spacePorts(nodes)
	}
	p.work = workspaces.Get()
	defer p.work.release()
	if ok, err := p.build(s.frame, nodes, edges, split, s.frame != nil && !s.stack); !ok || err != nil {
		return false, err
	}
	// Mixed directions have fixed projections from each child drawing.
	// Reconsider rank assignments only while both endpoints can move.
	if split == nil && p.crossings > 0 {
		if err := p.refineRanks(nodes, edges); err != nil {
			return false, err
		}
	}
	if split == nil {
		if err := p.relaxPaths(); err != nil {
			return false, err
		}
	}
	if err := p.untwist(); err != nil {
		return false, err
	}
	p.space = s.space
	p.exposeSinks()
	p.reserveReturns()
	for pass := 0; ; pass++ {
		if err := p.fit(p.root); err != nil {
			return false, err
		}
		if pass == 0 && split == nil && p.root.w > spanLimit {
			if ok, err := p.wrap(); err != nil || !ok {
				return false, err
			}
			if err := p.fit(p.root); err != nil {
				return false, err
			}
		}
		if p.root.h > spanLimit && split == nil && !p.fold() {
			return false, nil
		}
		if math.Max(p.root.w, p.root.h) > spanLimit {
			return false, nil
		}
		p.place(p.root, 0, 0)
		if err := p.route(); err != nil {
			return false, err
		}
		if pass == 3 || !p.reserveCaptions(pass == 2) {
			break
		}
	}
	for _, child := range children {
		child.translate()
	}
	if split != nil {
		for i := range p.wires {
			w := &p.wires[i]
			if w.enter != nil || w.leave != nil {
				for _, n := range []*layoutgraph.Node{w.leave, w.enter} {
					if c := split[n]; c != nil && p.dock {
						if err := guard.Add(int64(len(c.nodes) + len(c.ink))); err != nil {
							return false, err
						}
					}
				}
				p.extend(w, split)
			}
		}
	}
	return true, p.guard.Finish()
}
