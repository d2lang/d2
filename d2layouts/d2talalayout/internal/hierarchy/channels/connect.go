package channels

import (
	"cmp"
	"context"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/label"
)

// A corner loop and an explicitly placed outside title can sit
// over a port. Check the actual ink before reconnecting it.
func HitsAnnotation(e *layoutgraph.Edge) bool {
	if len(e.Points) < 2 {
		return false
	}
	hits := func(box rect) bool {
		for j, q := range e.Points[1:] {
			if box.hits(segmentBox(*e.Points[j], *q), 3) {
				return true
			}
		}
		return false
	}
	for _, host := range []*layoutgraph.Node{e.From, e.To} {
		blocked := false
		decorations(host, func(b rect) { blocked = blocked || hits(b) })
		if blocked {
			return true
		}
		if e.IsLoop() || len(host.LoopOffsets) == 0 {
			continue
		}
		for _, loop := range host.Edges {
			if !loop.IsLoop() || loop.IsInvisible || len(loop.Points) < 2 {
				continue
			}
			for i, a := range []*layoutgraph.Label{loop.SourceArrowheadLabel, loop.TargetArrowheadLabel} {
				if a == nil {
					continue
				}
				if top := loop.ArrowheadLabelTopLeft(loop.Points, i == 1); top != nil {
					if hits(captionBox(top, a.Width, a.Height)) {
						return true
					}
				}
			}
		}
	}
	return false
}

// Connect joins already placed ranks, including the contents of
// a frame with a different direction. Keep the ordinary channel routes
// fixed. Try facing ports, a corner or a common track in free space. A
// connection without such a track still needs the general router.
func Connect(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge) ([]*layoutgraph.Edge, error) {
	if len(edges) == 0 {
		return nil, nil
	}
	var guard limits.WorkGuard
	if err := guard.Init(ctx, "hierarchical connectors", limits.MaxEngineWorkUnits); err != nil {
		return nil, err
	}
	var scene connectorScene
	return scene.route(g, edges, &guard, connect)
}

type routeGoal uint8

const (
	connect routeGoal = iota
	uncross
	straighten
)

// The boxes and decorations are fixed while repairing a drawing.
// Refresh only connection segments and captions between trials.
type connectorScene struct {
	nodes               []obstacle
	blocked, ink, fixed []rect
}

type obstacle struct {
	rect
	body *layoutgraph.Node
}

func (s *connectorScene) route(g *layoutgraph.Graph, edges []*layoutgraph.Edge, guard *limits.WorkGuard, goal routeGoal) ([]*layoutgraph.Edge, error) {
	if s.nodes == nil {
		obstacles := make([]obstacle, 0, len(g.Nodes)+len(g.Edges))
		for _, n := range g.Nodes {
			if n.TopLeft == nil {
				return edges, nil
			}
			if n.IsInvisible && !n.IsContainer() && n.Label != nil {
				continue
			}
			obstacles = append(obstacles, obstacle{captionBox(n.TopLeft, n.Width, n.Height), n})
			decorations(n, func(b rect) { obstacles = append(obstacles, obstacle{rect: b}) })
		}
		s.nodes = obstacles
	}
	obstacles := s.nodes
	requested := make(map[*layoutgraph.Edge]bool, len(edges))
	for _, e := range edges {
		requested[e] = true
	}
	capacity := 2 * len(edges)
	for _, e := range g.Edges {
		if !requested[e] {
			capacity += len(e.Points) - 1
		}
	}
	ink := slices.Grow(s.ink[:0], max(0, capacity))
	add := func(e *layoutgraph.Edge) {
		if e.IsInvisible || len(e.Points) < 2 {
			return
		}
		for j, z := range e.Points[1:] {
			ink = append(ink, segmentBox(*e.Points[j], *z))
		}
	}
	fixed := s.fixed[:0]
	var captions []*wire
	for _, e := range g.Edges {
		if !requested[e] {
			if len(e.Points) < 2 {
				// Let the standalone router report the incomplete input.
				return edges, nil
			}
			add(e)
			for i, a := range []*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
				if a == nil {
					continue
				}
				if pt := e.ArrowheadLabelTopLeft(e.Points, i == 1); pt != nil {
					obstacles = append(obstacles, obstacle{rect: captionBox(pt, a.Width, a.Height)})
				}
			}
			if e.Label != nil {
				if tl := e.RenderedLabelTopLeft(); tl != nil {
					b := captionBox(tl, e.Label.Width, e.Label.Height)
					obstacles = append(obstacles, obstacle{rect: b})
					fixed = append(fixed, b)
				}
			}
		}
	}
	// Sweep the fans in order of their displacement across the flow.
	// A lateral turn can then take the outside port before connections
	// coming back in the other direction block access to it.
	if len(edges) > 1 {
		horizontal := g.Direction(nil).IsHorizontal()
		across := func(n *layoutgraph.Node) float64 {
			if horizontal {
				return n.TopLeft.Y + n.Height/2
			}
			return n.TopLeft.X + n.Width/2
		}
		edges = slices.Clone(edges)
		xsort.StableFunc(edges, func(a, b *layoutgraph.Edge) int {
			return cmp.Compare(across(b.To)-across(b.From), across(a.To)-across(a.From))
		})
	}
	var remaining []*layoutgraph.Edge
	blocked := slices.Grow(s.blocked[:0], len(obstacles))
	for _, e := range edges {
		if e.IsLoop() || e.HasTableColumn() || e.MovingIcon.Footprint != 0 || e.IsCurve {
			remaining = append(remaining, e)
			continue
		}
		if err := guard.Add(int64(len(obstacles))); err != nil {
			return nil, err
		}
		blocked = blocked[:0]
		for _, o := range obstacles {
			if o.body != nil {
				n := o.body
				if n == e.From || n == e.To || n.IsContainer() && (e.From.IsDescendantOf(n) || e.To.IsDescendantOf(n)) {
					continue
				}
			}
			blocked = append(blocked, o.rect)
		}
		path, err := joinCells(e, blocked, ink, guard, goal)
		if err != nil {
			return nil, err
		}
		if len(path) == 0 {
			remaining = append(remaining, e)
			continue
		}
		e.Points = path
		add(e)
		if e.Label != nil && !e.IsInvisible {
			if e.Label.Position == label.Unset {
				e.Label.Position = label.UnlockedMiddle
				e.LabelPercentage = .5
			}
			captions = append(captions, &wire{edge: e})
		}
	}
	s.blocked, s.ink, s.fixed = blocked, ink, fixed
	s.nodes = obstacles[:len(s.nodes)]
	if len(captions) > 0 {
		scene := captionScene{boxes: append(make([]rect, 0, len(g.Nodes)+len(fixed)+len(captions)), fixed...), ink: make([]inkBox, 0, len(ink))}
		for _, n := range g.Nodes {
			scene.addNode(n, false)
		}
		for _, e := range g.Edges {
			scene.addEdge(e)
		}
		p := plan{guard: guard}
		if err := p.captions(captions, &scene); err != nil {
			return nil, err
		}
		if goal != connect && captions[0].crowded {
			remaining = append(remaining, captions[0].edge)
		}
	}
	return remaining, guard.Finish()
}
