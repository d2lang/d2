package channels

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// Containers that change direction have their own coordinate system.
// Place each one before the enclosing ranks. The parent sees its fitted
// frame and the same external connections. Only the wires between two
// coordinate systems need a separate connector.
type scope struct {
	space                     map[string]geo.Point
	frame                     *layoutgraph.Node
	ink                       []rect
	nodes                     []*layoutgraph.Node
	edges                     []*layoutgraph.Edge
	dir                       geo.Orientation
	stack, dock, outerReverse bool
}

func (s *scope) split(g *layoutgraph.Graph, guard *limits.WorkGuard) ([]*layoutgraph.Node, []*layoutgraph.Edge, map[*layoutgraph.Node]*scope, []*scope, error) {
	var local []*layoutgraph.Node
	var internal []*layoutgraph.Edge
	byFrame := make(map[*layoutgraph.Node]*scope)
	byNode := make(map[*layoutgraph.Node]*scope)
	var children []*scope
	for _, n := range s.nodes {
		var frame *layoutgraph.Node
		for f := n.Container; f != s.frame; f = f.Container {
			if err := guard.Step(); err != nil {
				return nil, nil, nil, nil, err
			}
			if d := g.Direction(f); d != geo.NONE && d != s.dir {
				frame = f
			}
		}
		if frame == nil {
			local = append(local, n)
			continue
		}
		child := byFrame[frame]
		if child == nil {
			child = &scope{frame: frame, dir: g.Direction(frame), outerReverse: s.dir == geo.Left || s.dir == geo.Top, stack: g.Direction(frame).IsHorizontal() != s.dir.IsHorizontal()}
			byFrame[frame] = child
			children = append(children, child)
		}
		child.nodes = append(child.nodes, n)
		byNode[n] = child
	}
	for _, e := range s.edges {
		if child := byNode[e.From]; child != nil && child == byNode[e.To] {
			child.edges = append(child.edges, e)
		} else {
			internal = append(internal, e)
		}
	}
	return local, internal, byNode, children, nil
}

func (s *scope) translate() {
	// Once positioned, all incoming connections can share the
	// same inventory of occupied space inside this frame.
	mark := func(b rect) { s.ink = append(s.ink, b) }
	if s.dock {
		decorations(s.frame, mark)
	}
	offset := s.frame.TopLeft
	for _, n := range s.nodes {
		n.TopLeft.X += offset.X
		n.TopLeft.Y += offset.Y
		if s.dock && !n.IsInvisible {
			decorations(n, mark)
		}
	}
	for _, e := range s.edges {
		for _, pt := range e.Points {
			pt.X += offset.X
			pt.Y += offset.Y
		}
		if !s.dock || e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		for i, pt := range e.Points[1:] {
			mark(wireBox(e.Points[i], pt, e))
		}
		if a := e.Label; a != nil {
			if tl := e.RenderedLabelTopLeft(); tl != nil {
				mark(captionBox(tl, a.Width, a.Height))
			}
		}
		for i, a := range []*layoutgraph.Label{e.SourceArrowheadLabel, e.TargetArrowheadLabel} {
			if a != nil {
				if tl := e.ArrowheadLabelTopLeft(e.Points, i == 1); tl != nil {
					mark(captionBox(tl, a.Width, a.Height))
				}
			}
		}
	}
}
