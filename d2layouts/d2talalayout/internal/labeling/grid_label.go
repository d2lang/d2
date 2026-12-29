package labeling

import (
	"errors"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A caption may be tested at dozens of positions along the same route.
// Each set preserves graph order, including the order of blocking labels.
type edgeLabelObstacles struct {
	nodes, labels     layoutgraph.Nodes
	edges, otherEdges layoutgraph.Edges
	markers           []layoutgraph.RouteBounds
}

// Build blocks once for the greedy pass. Only the last block of labels
// changes as captions are appended. Repair and moving endpoint labels
// use fresh scans because an earlier box can move in those passes.
type gridLabelIndex struct {
	nodes, labels, edges labelBins
	markerReach          float64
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
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		index.nodes.addNode(n)
	}
	for _, n := range labels {
		if err := guard.step(); err != nil {
			return nil, err
		}
		index.labels.addNode(n)
	}
	for _, e := range g.Edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		block := layoutgraph.NewRouteBounds()
		for _, p := range e.Points {
			if err := guard.step(); err != nil {
				return nil, err
			}
			block.Include(p)
		}
		index.edges.add(block)
		// A thick arrow can reach into the window even when its
		// centerline falls outside it. Expand only the edge query.
		for _, head := range [...]layoutgraph.Arrowhead{e.SourceArrowhead, e.TargetArrowhead} {
			length, height := e.MarkerSize(head)
			if length > 0 {
				index.markerReach = max(index.markerReach, length+max(1, e.From.GridBorder, e.To.GridBorder)+height/2)
			}
		}
	}
	return index, nil
}

// Skip distant blocks, then use the same exact checks in original order.
func nearBlocks[T any, S ~[]T](items S, idx *labelBins, box layoutgraph.RouteBounds, filter func(S, func() error) (S, error), guard *labelPlacementWorkGuard) (S, error) {
	// Count the largest possible tile rectangle, including the extra
	// neighbors and two partially covered tiles. A wide, shallow caption
	// can still be local. Use blocks for large windows or short lists.
	columns := (box.Right-box.Left)/labelBinSize + 3
	rows := (box.Bottom-box.Top)/labelBinSize + 3
	if len(items) >= 4*labelBlockSize && len(idx.blocks) != 0 && !idx.blocksOnly && binRange(box) && columns*rows <= 128 {
		ids, err := idx.query(box, guard)
		if err != nil {
			return nil, err
		}
		near := make(S, 0, len(ids))
		for _, i := range ids {
			near = append(near, items[i])
		}
		return filter(near, guard.step)
	}
	if len(idx.blocks) == 0 {
		return filter(items, guard.step)
	}
	var near S
	for j, b := range idx.blocks {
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
		// Outside the indexed pass the full list is already available.
		if err := guard.add(int64(len(all.markers))); err != nil {
			return box, near, err
		}
		for _, b := range all.markers {
			index.markerReach = max(index.markerReach, b.Right-b.Left, b.Bottom-b.Top)
		}
	}
	near.nodes, err = nearBlocks(all.nodes, &index.nodes, box, box.Nodes, guard)
	if err != nil {
		return box, near, err
	}
	near.labels, err = nearBlocks(all.labels, &index.labels, box, box.Nodes, guard)
	if err != nil {
		return box, near, err
	}
	edges := box
	if edge.From.GridCell && edge.To.GridCell {
		pad := index.markerReach
		edges.Left, edges.Right = edges.Left-pad, edges.Right+pad
		edges.Top, edges.Bottom = edges.Top-pad, edges.Bottom+pad
	}
	near.edges, err = nearBlocks(all.edges, &index.edges, edges, edges.Edges, guard)
	if err != nil {
		return box, near, err
	}
	err = near.excludeOwner(edge, guard)
	return box, near, err
}

// An on-edge caption may cover its own wire. The mask behind the text
// must still clear its arrowheads, as well as those on nearby wires.
func (obs *edgeLabelObstacles) excludeOwner(edge *layoutgraph.Edge, guard *labelPlacementWorkGuard) error {
	obs.otherEdges = make(layoutgraph.Edges, 0, len(obs.edges))
	grid := edge.From.GridCell && edge.To.GridCell
	if grid {
		obs.markers = make([]layoutgraph.RouteBounds, 0, len(obs.edges))
	}
	for _, e := range obs.edges {
		if err := guard.step(); err != nil {
			return err
		}
		if grid && e != nil && !e.IsInvisible && len(e.Points) > 1 {
			if e.HasSourceArrow() {
				obs.markers = append(obs.markers, e.MarkerBounds(e.From, e.SourceArrowhead, e.Points[0], e.Points[1]))
			}
			if e.HasTargetArrow() {
				last := len(e.Points) - 1
				obs.markers = append(obs.markers, e.MarkerBounds(e.To, e.TargetArrowhead, e.Points[last], e.Points[last-1]))
			}
		}
		if e != edge {
			obs.otherEdges = append(obs.otherEdges, e)
		}
	}
	return nil
}

// With parallel horizontal runs, center each caption on its own wire.
// On a vertical stack the outside captions can face away. Stagger the
// inside ones in screen order, accounting for both directions of travel.
// Score these hints against the same obstacles as every other position.
func parallelCaption(e *layoutgraph.Edge, guard *labelPlacementWorkGuard) (label.Position, float64, error) {
	if !e.From.GridCell || !e.To.GridCell || e.From.Container != e.To.Container || e.From == e.To ||
		e.HasTableColumn() || e.KeepExplicit && !e.GridStyleOnly || e.Label.StaticIcon.Left != 0 ||
		e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
		(len(e.Points) != 2 && len(e.Points) != 4) || e.LabelPercentage != 0 || e.Label.PositionFixed() || len(e.From.Edges) < 2 || len(e.To.Edges) < 2 {
		return label.Unset, 0, nil
	}
	a, b := e.Points[0], e.Points[1]
	// Compare the vertical runs, including a middle run reached
	// after a horizontal turn.
	run := 0
	if len(e.Points) == 4 {
		run = 1
	}
	total, left := 0, 0
	incident := e.From.Edges
	if len(incident) > len(e.To.Edges) {
		incident = e.To.Edges
	}
	for _, other := range incident {
		if err := guard.step(); err != nil {
			return label.Unset, 0, err
		}
		if len(other.Points) == len(e.Points) && e.IsDuplicateOf(other) && !other.IsInvisible {
			total++
			if other.Points[run].X < e.Points[run].X {
				left++
			}
		}
	}
	if run == 1 {
		return turnCaption(e, total, left)
	}
	if total >= 2 && a.Y == b.Y {
		return label.InsideMiddleCenter, 0, nil
	}
	if a.X != b.X || left == 0 || left == total-1 {
		return label.Unset, 0, nil
	}
	if total == 3 {
		return label.InsideMiddleCenter, 0, nil
	}
	if (left%2 == 0) != (a.Y > b.Y) {
		return label.UnlockedMiddle, 2.0 / 3, nil
	}
	return label.UnlockedMiddle, 1.0 / 3, nil
}

// A four-point orthogonal route has one middle run between the two
// terminal legs. Staggering is based on screen order, in either direction.
func turnCaption(e *layoutgraph.Edge, total, left int) (label.Position, float64, error) {
	a, b := e.Points[0], e.Points[1]

	c, d := e.Points[2], e.Points[3]
	if total < 2 || !(a.Y == b.Y && b.X == c.X && c.Y == d.Y || a.X == b.X && b.Y == c.Y && c.X == d.X) {
		return label.Unset, 0, nil
	}
	// Unequal end legs move the midpoint off the shared run.
	// Center on that run and stagger adjacent vertical captions.
	first := geo.Route(e.Points[:2]).Length()
	middle := geo.Route(e.Points[1:3]).Length()
	last := geo.Route(e.Points[2:]).Length()
	if middle == 0 {
		return label.Unset, 0, nil
	}
	offset := 0.
	if b.X == c.X && (a.X != d.X || total >= 3) {
		offset = (e.Label.Height + 12) / 2
		if (left%2 == 0) != (b.Y > c.Y) {
			offset = -offset
		}
		if middle < e.Label.Height+12 {
			return label.Unset, 0, nil
		}
	}
	if offset == 0 && first == last {
		return label.InsideMiddleCenter, 0, nil
	}
	return label.UnlockedMiddle, (first + middle/2 + offset) / (first + middle + last), nil
}
