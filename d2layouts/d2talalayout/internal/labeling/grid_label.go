package labeling

import (
	"errors"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/label"
)

// A caption may be tested at dozens of positions along the same route.
// Each set preserves graph order, including the order of blocking labels.
type edgeLabelObstacles struct {
	nodes, labels     layoutgraph.Nodes
	edges, otherEdges layoutgraph.Edges
}

// Build blocks once for the greedy pass. Only the last block of labels
// changes as captions are appended. Repair and moving endpoint labels
// use fresh scans because an earlier box can move in those passes.
type gridLabelIndex struct {
	nodes, labels, edges []layoutgraph.RouteBounds
}

const labelBlockSize = 32

func nextLabelBlock(blocks *[]layoutgraph.RouteBounds, i int) *layoutgraph.RouteBounds {
	if i%labelBlockSize == 0 {
		*blocks = append(*blocks, layoutgraph.NewRouteBounds())
	}
	return &(*blocks)[i/labelBlockSize]
}

func newGridLabelIndex(g *layoutgraph.Graph, labels layoutgraph.Nodes, guard *labelPlacementWorkGuard) (*gridLabelIndex, error) {
	index := &gridLabelIndex{}
	for i, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		nextLabelBlock(&index.nodes, i).IncludeBox(n.Box)
	}
	for i, n := range labels {
		if err := guard.step(); err != nil {
			return nil, err
		}
		nextLabelBlock(&index.labels, i).IncludeBox(n.Box)
	}
	for i, e := range g.Edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		block := nextLabelBlock(&index.edges, i)
		for _, p := range e.Points {
			if err := guard.step(); err != nil {
				return nil, err
			}
			block.Include(p)
		}
	}
	return index, nil
}

// Skip distant blocks, then use the same exact checks in original order.
func nearBlocks[T any, S ~[]T](items S, blocks []layoutgraph.RouteBounds, box layoutgraph.RouteBounds, filter func(S, func() error) (S, error), guard *labelPlacementWorkGuard) (S, error) {
	if len(blocks) == 0 {
		return filter(items, guard.step)
	}
	var near S
	for j, b := range blocks {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if box.Left > b.Right || box.Right < b.Left || box.Top > b.Bottom || box.Bottom < b.Top {
			continue
		}
		start := j * labelBlockSize
		matches, err := filter(items[start:min(start+labelBlockSize, len(items))], guard.step)
		if err != nil {
			return nil, err
		}
		near = append(near, matches...)
	}
	return near, nil
}

func labelSearchWindow(edge *layoutgraph.Edge, guard *labelPlacementWorkGuard) (layoutgraph.RouteBounds, error) {
	box := layoutgraph.NewRouteBounds()
	for _, p := range edge.Points {
		if err := guard.step(); err != nil {
			return box, err
		}
		box.Include(p)
	}
	// This is a search window, not a limit on placement. Candidates whose
	// padded bounds escape the window are scored against the full lists.
	dx, dy := edge.Label.Width+4*label.PADDING, edge.Label.Height+4*label.PADDING
	box.Left, box.Right = box.Left-dx, box.Right+dx
	box.Top, box.Bottom = box.Top-dy, box.Bottom+dy
	return box, nil
}

// A rare large icon or a caption pinned outside the route window needs
// the full search. Retry from the original hint on the remaining budget.
var errOutsideGridWindow = errors.New("edge caption outside grid search window")

func (all edgeLabelObstacles) nearRoute(edge *layoutgraph.Edge, index *gridLabelIndex, guard *labelPlacementWorkGuard) (layoutgraph.RouteBounds, edgeLabelObstacles, error) {
	var near edgeLabelObstacles
	box, err := labelSearchWindow(edge, guard)
	if err != nil {
		return box, near, err
	}
	if index == nil {
		index = &gridLabelIndex{}
	}
	near.nodes, err = nearBlocks(all.nodes, index.nodes, box, box.Nodes, guard)
	if err != nil {
		return box, near, err
	}
	near.labels, err = nearBlocks(all.labels, index.labels, box, box.Nodes, guard)
	if err != nil {
		return box, near, err
	}
	near.edges, err = nearBlocks(all.edges, index.edges, box, box.Edges, guard)
	if err != nil {
		return box, near, err
	}
	err = near.excludeOwner(edge, guard)
	return box, near, err
}

// An on-edge caption may cover its own wire.
func (obs *edgeLabelObstacles) excludeOwner(edge *layoutgraph.Edge, guard *labelPlacementWorkGuard) error {
	obs.otherEdges = make(layoutgraph.Edges, 0, len(obs.edges))
	for _, e := range obs.edges {
		if err := guard.step(); err != nil {
			return err
		}
		if e != edge {
			obs.otherEdges = append(obs.otherEdges, e)
		}
	}
	return nil
}
