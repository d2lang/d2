package labeling

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/label"
)

// A caption may be tested at dozens of positions along the same route.
// Each set preserves graph order, including the order of blocking labels.
type edgeLabelObstacles struct {
	nodes, labels     layoutgraph.Nodes
	edges, otherEdges layoutgraph.Edges
}

func (all edgeLabelObstacles) nearRoute(edge *layoutgraph.Edge, guard *labelPlacementWorkGuard) (layoutgraph.RouteBounds, edgeLabelObstacles, error) {
	box := layoutgraph.NewRouteBounds()
	var near edgeLabelObstacles
	for _, p := range edge.Points {
		if err := guard.step(); err != nil {
			return box, near, err
		}
		box.Include(p)
	}
	// This is a search window, not a limit on placement. Candidates whose
	// padded bounds escape the window are scored against the full lists.
	dx, dy := edge.Label.Width+4*label.PADDING, edge.Label.Height+4*label.PADDING
	box.Left, box.Right = box.Left-dx, box.Right+dx
	box.Top, box.Bottom = box.Top-dy, box.Bottom+dy
	var err error
	near.nodes, err = box.Nodes(all.nodes, guard.step)
	if err != nil {
		return box, near, err
	}
	near.labels, err = box.Nodes(all.labels, guard.step)
	if err != nil {
		return box, near, err
	}
	near.edges, err = box.Edges(all.edges, guard.step)
	if err != nil {
		return box, near, err
	}
	for _, e := range near.edges {
		if err := guard.step(); err != nil {
			return box, near, err
		}
		if e != edge {
			near.otherEdges = append(near.otherEdges, e)
		}
	}
	return box, near, nil
}
