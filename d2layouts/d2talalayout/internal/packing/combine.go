package packing

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"reflect"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type exactSliceSnapshot[S ~[]V, V any] struct {
	original S
	backing  []V
}

func captureExactSlice[S ~[]V, V any](values S) exactSliceSnapshot[S, V] {
	if values == nil {
		return exactSliceSnapshot[S, V]{}
	}
	full := values[:cap(values)]
	backing := make([]V, len(full))
	copy(backing, full)
	return exactSliceSnapshot[S, V]{original: values, backing: backing}
}

func (snapshot exactSliceSnapshot[S, V]) restore() S {
	if snapshot.original == nil {
		return nil
	}
	copy(snapshot.original[:cap(snapshot.original)], snapshot.backing)
	return snapshot.original
}

type combineEdgeSnapshot struct {
	value                layoutgraph.Edge
	d2ID                 pointerSnapshot[string]
	points               exactSliceSnapshot[[]*geo.Point, *geo.Point]
	pointValues          []pointerSnapshot[geo.Point]
	label                pointerSnapshot[layoutgraph.Label]
	sourceArrowheadLabel pointerSnapshot[layoutgraph.Label]
	targetArrowheadLabel pointerSnapshot[layoutgraph.Label]
	fromTableColumnIndex pointerSnapshot[int]
	toTableColumnIndex   pointerSnapshot[int]
}

func captureCombineEdge(edge *layoutgraph.Edge) combineEdgeSnapshot {
	fullPoints := edge.Points[:cap(edge.Points)]
	pointValues := make([]pointerSnapshot[geo.Point], len(fullPoints))
	for i, point := range fullPoints {
		pointValues[i] = snapshotPointer(point)
	}
	return combineEdgeSnapshot{
		value:                *edge,
		d2ID:                 snapshotPointer(edge.D2ID),
		points:               captureExactSlice(edge.Points),
		pointValues:          pointValues,
		label:                snapshotPointer(edge.Label),
		sourceArrowheadLabel: snapshotPointer(edge.SourceArrowheadLabel),
		targetArrowheadLabel: snapshotPointer(edge.TargetArrowheadLabel),
		fromTableColumnIndex: snapshotPointer(edge.FromTableColumnIndex),
		toTableColumnIndex:   snapshotPointer(edge.ToTableColumnIndex),
	}
}

func (snapshot combineEdgeSnapshot) restore(edge *layoutgraph.Edge) {
	snapshot.d2ID.restore()
	snapshot.label.restore()
	snapshot.sourceArrowheadLabel.restore()
	snapshot.targetArrowheadLabel.restore()
	snapshot.fromTableColumnIndex.restore()
	snapshot.toTableColumnIndex.restore()
	for _, point := range snapshot.pointValues {
		point.restore()
	}
	originalPoints := snapshot.points.restore()
	*edge = snapshot.value
	edge.D2ID = snapshot.d2ID.pointer
	edge.Points = originalPoints
	edge.Label = snapshot.label.pointer
	edge.SourceArrowheadLabel = snapshot.sourceArrowheadLabel.pointer
	edge.TargetArrowheadLabel = snapshot.targetArrowheadLabel.pointer
	edge.FromTableColumnIndex = snapshot.fromTableColumnIndex.pointer
	edge.ToTableColumnIndex = snapshot.toTableColumnIndex.pointer
}

// CombineSubgraphs arranges laid-out subgraphs and returns a combined graph
// view that shares the master graph's topology.
func CombineSubgraphs(ctx context.Context, masterGraph *layoutgraph.Graph, graphs []*layoutgraph.Graph, ancestorObstacles []geo.Box) (*layoutgraph.Graph, error) {
	return CombineSubgraphsInContainer(ctx, masterGraph, nil, graphs, ancestorObstacles)
}

// CombineSubgraphsInContainer arranges laid-out subgraphs belonging to root
// (nil for the top-level canvas) and returns a combined graph view sharing
// masterGraph's topology. Passing root lets packing account for container
// padding, inside label room, shape constraints, and authored dimensions.
func CombineSubgraphsInContainer(ctx context.Context, masterGraph *layoutgraph.Graph, root *layoutgraph.Node, graphs []*layoutgraph.Graph, ancestorObstacles []geo.Box) (_ *layoutgraph.Graph, err error) {
	if masterGraph == nil {
		return nil, fmt.Errorf("TALA CombineSubgraphs requires a master graph")
	}
	if err := layoutgraph.Validate(ctx, "CombineSubgraphs", masterGraph); err != nil {
		return nil, err
	}
	if len(graphs) > limits.MaxEngineNodes {
		return nil, fmt.Errorf("TALA CombineSubgraphs subgraph count %d exceeds limit %d", len(graphs), limits.MaxEngineNodes)
	}
	type topologyIdentity struct {
		containers, clusters, trees, nodeToTree uintptr
		hubs, sequences, directions, siblings   uintptr
	}
	identityOf := func(graph *layoutgraph.Graph) topologyIdentity {
		return topologyIdentity{
			containers: reflect.ValueOf(graph.Containers).Pointer(),
			clusters:   reflect.ValueOf(graph.Clusters).Pointer(),
			trees:      reflect.ValueOf(graph.Trees).Pointer(),
			nodeToTree: reflect.ValueOf(graph.NodeToTree).Pointer(),
			hubs:       reflect.ValueOf(graph.Hubs).Pointer(),
			sequences:  reflect.ValueOf(graph.Sequences).Pointer(),
			directions: reflect.ValueOf(graph.Directions).Pointer(),
			siblings:   reflect.ValueOf(graph.CommonUncleSiblings).Pointer(),
		}
	}
	// Identical map identities mean identical graph-owned topology, so that
	// expensive portion only needs one full preflight. Node-owned topology is
	// deliberately validated for every graph below as one distinct-record union.
	validatedGraphOwnedTopologies := map[topologyIdentity]struct{}{
		identityOf(masterGraph): {},
	}
	allGraphs := make([]*layoutgraph.Graph, 1, len(graphs)+1)
	allGraphs[0] = masterGraph
	for _, graph := range graphs {
		if graph == nil {
			return nil, fmt.Errorf("TALA CombineSubgraphs received a nil subgraph")
		}
		identity := identityOf(graph)
		if _, validated := validatedGraphOwnedTopologies[identity]; !validated {
			if err := layoutgraph.Validate(ctx, "CombineSubgraphs", graph); err != nil {
				return nil, err
			}
			validatedGraphOwnedTopologies[identity] = struct{}{}
		}
		allGraphs = append(allGraphs, graph)
	}
	if err := layoutgraph.ValidateSubgraphCombination(ctx, allGraphs); err != nil {
		return nil, err
	}

	guard, err := limits.NewWorkGuard(ctx, "CombineSubgraphs", limits.MaxBinPackWorkUnits)
	if err != nil {
		return nil, err
	}
	allNodes := make([]*layoutgraph.Node, 0, len(masterGraph.Nodes))
	uniqueNodes := make(map[*layoutgraph.Node]struct{}, len(masterGraph.Nodes))
	edgeSnapshots := make(map[*layoutgraph.Edge]combineEdgeSnapshot, len(masterGraph.Edges))
	var routePointCapacity int64
	hasNears := false
	hasAnyEdge := len(masterGraph.Edges) > 0
	collectGraph := func(graph *layoutgraph.Graph) error {
		for _, node := range graph.Nodes {
			if err := guard.Step(); err != nil {
				return err
			}
			if node == nil {
				return fmt.Errorf("TALA CombineSubgraphs contains a nil node")
			}
			if _, captured := uniqueNodes[node]; !captured {
				uniqueNodes[node] = struct{}{}
				if len(uniqueNodes) > limits.MaxEngineNodes {
					return fmt.Errorf("TALA CombineSubgraphs unique node count exceeds limit %d", limits.MaxEngineNodes)
				}
				allNodes = append(allNodes, node)
				hasNears = hasNears || len(node.Nears) > 0
			}
		}
		for _, edge := range graph.Edges {
			if err := guard.Step(); err != nil {
				return err
			}
			if edge == nil {
				return fmt.Errorf("TALA CombineSubgraphs contains a nil edge")
			}
			if edge.From == nil || edge.To == nil {
				return fmt.Errorf("TALA CombineSubgraphs edge %d has missing endpoints", edge.ID)
			}
			hasAnyEdge = true
			if _, captured := edgeSnapshots[edge]; !captured {
				if len(edgeSnapshots) >= limits.MaxEngineEdges {
					return fmt.Errorf("TALA CombineSubgraphs unique edge count exceeds limit %d", limits.MaxEngineEdges)
				}
				capacity := int64(cap(edge.Points))
				if capacity > layoutgraph.MaxRoutePoints-routePointCapacity {
					return fmt.Errorf("TALA CombineSubgraphs route point count exceeds limit %d", layoutgraph.MaxRoutePoints)
				}
				routePointCapacity += capacity
				for _, point := range edge.Points {
					if err := guard.Step(); err != nil {
						return err
					}
					if point == nil {
						return fmt.Errorf("TALA CombineSubgraphs edge %d contains a nil route point", edge.ID)
					}
				}
				edgeSnapshots[edge] = captureCombineEdge(edge)
			}
		}
		return nil
	}
	if err := collectGraph(masterGraph); err != nil {
		return nil, err
	}
	for _, graph := range graphs {
		if err := collectGraph(graph); err != nil {
			return nil, err
		}
	}
	nodeSnapshots, err := snapshotCombineNodePositions(ctx, allNodes)
	if err != nil {
		return nil, err
	}
	nodeGraphReferences := make(map[*layoutgraph.Node]*layoutgraph.Graph, len(nodeSnapshots))
	for _, snapshot := range nodeSnapshots {
		nodeGraphReferences[snapshot.node] = snapshot.node.Graph
	}
	complete := false
	defer func() {
		if complete {
			return
		}
		restoreCombineNodePositions(nodeSnapshots)
		for node, graph := range nodeGraphReferences {
			node.Graph = graph
		}
		for edge, snapshot := range edgeSnapshots {
			snapshot.restore(edge)
		}
	}()

	combined := layoutgraph.NewGraph()
	combined.CopyEntitiesFrom(masterGraph)
	nonEmpty := make([]*layoutgraph.Graph, 0, len(graphs))
	for _, g := range graphs {
		if len(g.Nodes) == 0 {
			for _, edge := range g.Edges {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				combined.AddEdge(edge)
			}
			continue
		}
		nonEmpty = append(nonEmpty, g)
	}
	graphs = nonEmpty
	if len(graphs) == 0 {
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		complete = true
		return combined, nil
	}

	var fixedGraph *layoutgraph.Graph
	movable := graphs
	if graphs[0].HasFixedNode() {
		fixedGraph = graphs[0]
		movable = graphs[1:]
	}

	// Collect direct child nodes participating in this combination for frame scoring.
	directChildren := make(layoutgraph.Nodes, 0, len(graphs))
	for _, graph := range graphs {
		directChildren = append(directChildren, graph.Nodes...)
	}
	frameRoot := root
	if frameRoot == nil && len(graphs) > 1 && len(masterGraph.Containers[nil]) == 1 {
		candidate := masterGraph.Containers[nil][0]
		if len(masterGraph.Containers[candidate]) == len(graphs) {
			frameRoot = candidate
		}
	}
	// The free corners around wide captions are usable packing positions. In a
	// frame of independent tiles, an automatic caption still needs room to
	// choose its side after packing.
	compactCorners := false
	if frameRoot != nil && len(graphs) > 1 {
		children := layoutgraph.Nodes(masterGraph.Containers[frameRoot])
		if len(children) == len(graphs) {
			if err := guard.Add(int64(len(children))); err != nil {
				return nil, err
			}
			compactCorners = frameRoot.NeedsAutomaticCaptionRoom(children)
		}
	}
	frame, err := newPackingFrame(root, directChildren, !hasAnyEdge, guard)
	if err != nil {
		return nil, err
	}

	if len(movable) == 0 {
		if err := addGraphToCombined(masterGraph, combined, fixedGraph, 0, 0, guard); err != nil {
			return nil, err
		}
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		complete = true
		return combined, nil
	}

	if fixedGraph == nil && len(movable) == 1 && len(ancestorObstacles) == 0 {
		tl, _ := movable[0].BoundingBox()
		if err := addGraphToCombined(masterGraph, combined, movable[0], -tl.X, -tl.Y, guard); err != nil {
			return nil, err
		}
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		complete = true
		return combined, nil
	}

	if fixedGraph == nil && !hasNears && len(ancestorObstacles) == 0 {
		offsets, err := combineFreeSubgraphs(movable, frame, compactCorners, guard)
		if err != nil {
			return nil, err
		}
		for i, graph := range movable {
			if err := addGraphToCombined(masterGraph, combined, graph, offsets[i].X, offsets[i].Y, guard); err != nil {
				return nil, err
			}
		}
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		complete = true
		return combined, nil
	}

	if err := combineObstacleSubgraphs(masterGraph, combined, fixedGraph, movable, ancestorObstacles, frame, compactCorners, hasNears, guard); err != nil {
		return nil, err
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	complete = true
	return combined, nil
}

func addGraphToCombined(masterGraph, combined, graph *layoutgraph.Graph, offsetX, offsetY float64, guard *limits.WorkGuard) error {
	for _, n := range graph.Nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		if offsetX != 0 || offsetY != 0 {
			n.MoveWithChildren(offsetX, offsetY)
		}
		combined.AddNodeUnchecked(n)
		descendants, err := masterGraph.AllDescendantNodesWithWorkGuard(n, true, guard)
		if err != nil {
			return err
		}
		for _, child := range descendants {
			if err := guard.Step(); err != nil {
				return err
			}
			combined.AddNodeUnchecked(child)
		}
	}
	for _, edge := range graph.Edges {
		if err := guard.Step(); err != nil {
			return err
		}
		if offsetX != 0 || offsetY != 0 {
			for _, point := range edge.Points {
				if err := guard.Step(); err != nil {
					return err
				}
				point.X += offsetX
				point.Y += offsetY
			}
		}
		combined.AddEdge(edge)
	}
	return nil
}

type combineBounds struct {
	fullTL   geo.Point
	fullBR   geo.Point
	cornerTL geo.Point
	cornerBR geo.Point
	gapX     float64
	gapY     float64
}

func expandBorderLabelBounds(n *layoutgraph.Node, tl, br *geo.Point) {
	if n == nil || n.TopLeft == nil || n.Label == nil || !n.Label.Position.IsBorder() {
		return
	}
	ltl := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height)
	if ltl == nil {
		return
	}
	pad := float64(label.PADDING)
	tl.X = math.Min(tl.X, math.Floor(ltl.X-pad))
	tl.Y = math.Min(tl.Y, math.Floor(ltl.Y-pad))
	br.X = math.Max(br.X, math.Ceil(ltl.X+n.Label.Width+pad))
	br.Y = math.Max(br.Y, math.Ceil(ltl.Y+n.Label.Height+pad))
}

func measureCombineSubgraphs(graphs []*layoutgraph.Graph, compactCorners bool, guard *limits.WorkGuard) ([]combineBounds, error) {
	out := make([]combineBounds, len(graphs))
	for i, g := range graphs {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		tl, br, err := packBoundingBox(layoutgraph.Nodes(g.Nodes), guard)
		if err != nil {
			return nil, err
		}
		for _, n := range g.Nodes {
			expandBorderLabelBounds(n, &tl, &br)
		}
		cb := combineBounds{
			fullTL:   tl,
			fullBR:   br,
			cornerTL: tl,
			cornerBR: br,
			gapX:     subgraphPadding,
			gapY:     subgraphPadding,
		}
		for _, n := range g.Nodes {
			if n.IsTable() {
				cb.gapX = layoutgraph.TableNodeGap
				break
			}
		}
		if compactCorners && len(g.Nodes) == 1 {
			n := g.Nodes[0]
			if captionTile(n) && n.FixedTopLeft == nil && n.Label != nil && n.Label.PositionFixed() && n.Label.Position.IsOutside() {
				body := *n
				body.Label = nil
				btl, bbr := body.BoundingBox(layoutgraph.Nodes{&body})
				switch n.Label.Position {
				case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight,
					label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
					cb.cornerTL.X, cb.cornerBR.X = math.Round(btl.X), math.Round(bbr.X)
				default:
					cb.cornerTL.Y, cb.cornerBR.Y = math.Round(btl.Y), math.Round(bbr.Y)
				}
			}
		}
		out[i] = cb
	}
	return out, nil
}

// combineFreeSubgraphs evaluates the multi-strategy 2D packer (declaration
// order shelves/skyline/MaxRects + stable largest-first variants) and, when
// concave pockets or interlocking fixed captions can help, compares against
// exact node-level corner packing. Returns per-subgraph (offsetX, offsetY).
func combineFreeSubgraphs(
	graphs []*layoutgraph.Graph,
	frame packingFrame,
	compactCorners bool,
	guard *limits.WorkGuard,
) ([]geo.Point, error) {
	n := len(graphs)
	bounds, err := measureCombineSubgraphs(graphs, compactCorners, guard)
	if err != nil {
		return nil, err
	}
	items := make([]packItem, n)
	allNodes := make(layoutgraph.Nodes, 0, n)
	hasMultiNode := false
	for i, g := range graphs {
		if len(g.Nodes) > 1 {
			hasMultiNode = true
		}
		allNodes = append(allNodes, g.Nodes...)
		items[i] = packItem{
			index:  i,
			width:  bounds[i].fullBR.X - bounds[i].fullTL.X,
			height: bounds[i].fullBR.Y - bounds[i].fullTL.Y,
			gapX:   bounds[i].gapX,
			gapY:   bounds[i].gapY,
		}
	}

	candidates, err := generatePackLayouts(items, frame, math.Inf(1), math.Inf(1), 8, guard)
	if err != nil {
		return nil, err
	}

	bestScore := worstPackingScore
	var bestOffsets []geo.Point

	evaluateOffsets := func(offsets []geo.Point, reordered, aligned, columnMajor bool) error {
		// Temporarily translate all graphs to check exact node overlaps and full frame score.
		for i, g := range graphs {
			dx, dy := offsets[i].X, offsets[i].Y
			if dx != 0 || dy != 0 {
				for j, node := range g.Nodes {
					if err := guard.Step(); err != nil {
						for k := 0; k < j; k++ {
							g.Nodes[k].MoveWithChildren(-dx, -dy)
						}
						rollbackOffsets(graphs, offsets, i)
						return err
					}
					node.MoveWithChildren(dx, dy)
				}
			}
		}
		overlaps, overlapErr := subgraphsHaveOverlap(graphs, !compactCorners, guard)
		var sc packingScore
		var scoreErr error
		if overlapErr == nil && !overlaps {
			sc, scoreErr = frame.score(allNodes, guard)
		}
		rollbackOffsets(graphs, offsets, n)
		if overlapErr != nil {
			return overlapErr
		}
		if scoreErr != nil {
			return scoreErr
		}
		if overlaps || !sc.usable() {
			return nil
		}
		effective := sc
		effective.footprint = scaleCandidateFootprint(effective.footprint, reordered, aligned, columnMajor)
		if bestOffsets == nil || effective.compare(bestScore) < 0 {
			bestScore = effective
			bestOffsets = make([]geo.Point, n)
			copy(bestOffsets, offsets)
		}
		return nil
	}

	for _, cand := range candidates {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		offsets := make([]geo.Point, n)
		for i := range graphs {
			offsets[i] = geo.Point{
				X: cand.positions[i].X - bounds[i].fullTL.X,
				Y: cand.positions[i].Y - bounds[i].fullTL.Y,
			}
		}
		if err := evaluateOffsets(offsets, cand.reordered, cand.aligned, cand.columnMajor); err != nil {
			return nil, err
		}
	}

	// Run exact node-level corner packing whenever concave interleaving,
	// interlocking wide captions, or an authored 2D frame could improve on
	// bounding-box packing (or if all 2D layouts had an unexpected overlap).
	wantCorner := bestOffsets == nil ||
		compactCorners ||
		len(frame.decorations.first.decorations) > 0 ||
		hasMultiNode ||
		(frame.gridWidth > 0 && frame.gridHeight > 0) ||
		bestScore.decorationBodyOverlaps > 0 ||
		bestScore.decorationPairs > 0 ||
		bestScore.excessArea > 0

	if wantCorner {
		// Declaration order corner pack.
		declOrder := make([]int, n)
		for i := range declOrder {
			declOrder[i] = i
		}
		if offsets, ok, err := cornerPackFreeOrder(graphs, bounds, declOrder, frame, compactCorners, guard); err != nil {
			return nil, err
		} else if ok {
			if err := evaluateOffsets(offsets, false, false, false); err != nil {
				return nil, err
			}
		}

		// Stable largest-first corner pack (for heterogeneous / interlocking caption layouts).
		areaOrder := make([]int, n)
		for i := range areaOrder {
			areaOrder[i] = i
		}
		xsort.StableFunc(areaOrder, func(a, b int) int {
			areaA := (bounds[a].fullBR.X - bounds[a].fullTL.X) * (bounds[a].fullBR.Y - bounds[a].fullTL.Y)
			areaB := (bounds[b].fullBR.X - bounds[b].fullTL.X) * (bounds[b].fullBR.Y - bounds[b].fullTL.Y)
			if d := cmp.Compare(areaB, areaA); d != 0 {
				return d
			}
			return cmp.Compare(a, b)
		})
		sameAsDecl := true
		for i, idx := range areaOrder {
			if idx != i {
				sameAsDecl = false
				break
			}
		}
		if !sameAsDecl {
			if offsets, ok, err := cornerPackFreeOrder(graphs, bounds, areaOrder, frame, compactCorners, guard); err != nil {
				return nil, err
			} else if ok {
				// If a decoration-free or better-fitting reordered layout solves a
				// readability or excess-area problem, decoration/excessArea take
				// strict precedence before reorderedFootprintScale even applies.
				if err := evaluateOffsets(offsets, true, false, false); err != nil {
					return nil, err
				}
			}
		}
	}

	if bestOffsets == nil {
		// Defensive fallback: guaranteed non-overlapping single row.
		pos, _, _, err := packSingleRow(items, guard)
		if err != nil {
			return nil, err
		}
		bestOffsets = make([]geo.Point, n)
		for i := range graphs {
			bestOffsets[i] = geo.Point{
				X: pos[i].X - bounds[i].fullTL.X,
				Y: pos[i].Y - bounds[i].fullTL.Y,
			}
		}
	}
	return bestOffsets, nil
}

func rollbackOffsets(graphs []*layoutgraph.Graph, offsets []geo.Point, count int) {
	for i := 0; i < count; i++ {
		dx, dy := offsets[i].X, offsets[i].Y
		if dx == 0 && dy == 0 {
			continue
		}
		for _, node := range graphs[i].Nodes {
			node.MoveWithChildren(-dx, -dy)
		}
	}
}

type combineNodeBox struct {
	box     geo.Box
	isTable bool
}

func subgraphNodeBoxes(nodes []*layoutgraph.Node, fullBounds bool, guard *limits.WorkGuard) ([]combineNodeBox, error) {
	boxes := make([]combineNodeBox, 0, len(nodes))
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if n == nil || n.TopLeft == nil {
			continue
		}
		minX := n.TopLeft.X
		minY := n.TopLeft.Y
		maxX := n.TopLeft.X + n.Width
		maxY := n.TopLeft.Y + n.Height
		if dx, dy := n.ModifierElementAdjustments(); dx != 0 || dy != 0 {
			minY -= dy
			maxX += dx
		}
		minX -= n.LoopOffsets[geo.Left]
		minY -= n.LoopOffsets[geo.Top]
		maxX += n.LoopOffsets[geo.Right]
		maxY += n.LoopOffsets[geo.Bottom]
		if fullBounds {
			tl, br, err := packNodeBoundingBox(n, layoutgraph.Nodes(nodes), guard)
			if err != nil {
				return nil, err
			}
			expandBorderLabelBounds(n, &tl, &br)
			minX = math.Min(minX, tl.X)
			minY = math.Min(minY, tl.Y)
			maxX = math.Max(maxX, br.X)
			maxY = math.Max(maxY, br.Y)
		}
		boxes = append(boxes, combineNodeBox{
			box: geo.Box{
				TopLeft: geo.NewPoint(minX, minY),
				Width:   maxX - minX,
				Height:  maxY - minY,
			},
			isTable: n.IsTable(),
		})
	}
	return boxes, nil
}

// subgraphEdgeCorridors returns the axis-aligned span box for every internal
// edge connecting two nodes within g. Keeping other disconnected subgraphs out
// of these corridors prevents interlocking from dropping nodes across edges
// while still leaving concave exterior pockets (e.g. inside an L-shape) open.
func subgraphEdgeCorridors(edges []*layoutgraph.Edge, guard *limits.WorkGuard) ([]geo.Box, error) {
	if len(edges) == 0 {
		return nil, nil
	}
	corridors := make([]geo.Box, 0, len(edges))
	for _, e := range edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if e == nil || e.From == nil || e.To == nil || e.From == e.To || e.From.TopLeft == nil || e.To.TopLeft == nil {
			continue
		}
		minX := math.Min(e.From.TopLeft.X, e.To.TopLeft.X)
		minY := math.Min(e.From.TopLeft.Y, e.To.TopLeft.Y)
		maxX := math.Max(e.From.TopLeft.X+e.From.Width, e.To.TopLeft.X+e.To.Width)
		maxY := math.Max(e.From.TopLeft.Y+e.From.Height, e.To.TopLeft.Y+e.To.Height)
		corridors = append(corridors, geo.Box{
			TopLeft: geo.NewPoint(minX, minY),
			Width:   maxX - minX,
			Height:  maxY - minY,
		})
	}
	return corridors, nil
}

func combineNodeBoxesOverlap(moving []combineNodeBox, dx, dy float64, stationary []combineNodeBox, guard *limits.WorkGuard) (bool, error) {
	for _, a := range moving {
		aL := a.box.TopLeft.X + dx
		aT := a.box.TopLeft.Y + dy
		aR := aL + a.box.Width
		aB := aT + a.box.Height
		for _, b := range stationary {
			if err := guard.Step(); err != nil {
				return false, err
			}
			gapX := subgraphPadding
			if a.isTable || b.isTable {
				gapX = layoutgraph.TableNodeGap
			}
			gapY := subgraphPadding
			bL := b.box.TopLeft.X
			bT := b.box.TopLeft.Y
			if aL < bL+b.box.Width+gapX && bL < aR+gapX && aT < bT+b.box.Height+gapY && bT < aB+gapY {
				return true, nil
			}
		}
	}
	return false, nil
}

func combineNodeBoxesOverlapRaw(moving []combineNodeBox, dx, dy float64, stationary []geo.Box, guard *limits.WorkGuard) (bool, error) {
	for _, a := range moving {
		aL := a.box.TopLeft.X + dx
		aT := a.box.TopLeft.Y + dy
		aR := aL + a.box.Width
		aB := aT + a.box.Height
		for _, b := range stationary {
			if err := guard.Step(); err != nil {
				return false, err
			}
			bL := b.TopLeft.X
			bT := b.TopLeft.Y
			if aL < bL+b.Width && aR > bL && aT < bT+b.Height && aB > bT {
				return true, nil
			}
		}
	}
	return false, nil
}

func rawBoxesOverlapCombineNodes(moving []geo.Box, dx, dy float64, stationary []combineNodeBox, guard *limits.WorkGuard) (bool, error) {
	for _, a := range moving {
		aL := a.TopLeft.X + dx
		aT := a.TopLeft.Y + dy
		aR := aL + a.Width
		aB := aT + a.Height
		for _, b := range stationary {
			if err := guard.Step(); err != nil {
				return false, err
			}
			bL := b.box.TopLeft.X
			bT := b.box.TopLeft.Y
			if aL < bL+b.box.Width && aR > bL && aT < bT+b.box.Height && aB > bT {
				return true, nil
			}
		}
	}
	return false, nil
}

func boxesOverlapShifted(moving []geo.Box, dx, dy float64, stationary []geo.Box, guard *limits.WorkGuard) (bool, error) {
	for _, a := range moving {
		aL := a.TopLeft.X + dx
		aT := a.TopLeft.Y + dy
		aR := aL + a.Width
		aB := aT + a.Height
		for _, b := range stationary {
			if err := guard.Step(); err != nil {
				return false, err
			}
			bL := b.TopLeft.X
			bT := b.TopLeft.Y
			if aL < bL+b.Width && aR > bL && aT < bT+b.Height && aB > bT {
				return true, nil
			}
		}
	}
	return false, nil
}

func subgraphFixedDecorations(nodes []*layoutgraph.Node, guard *limits.WorkGuard) ([]geo.Box, error) {
	var decos []geo.Box
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if n == nil || n.TopLeft == nil {
			continue
		}
		if n.Label != nil && n.Label.PositionFixed() && n.Label.Position.IsOutside() {
			p := n.LabelTopLeft(n.Label.Position, n.Label.Width, n.Label.Height)
			if p != nil {
				decos = append(decos, geo.Box{TopLeft: p, Width: n.Label.Width, Height: n.Label.Height})
			}
		}
		if n.HasIconDecoration() && n.Icon.PositionFixed() && n.Icon.Position.IsOutside() {
			size := math.Ceil(n.IconSize(n.Icon.Position))
			p := n.LabelTopLeft(n.Icon.Position, size, size)
			if p != nil {
				decos = append(decos, geo.Box{TopLeft: p, Width: size, Height: size})
			}
		}
	}
	return decos, nil
}

func subgraphsHaveOverlap(graphs []*layoutgraph.Graph, checkFullBounds bool, guard *limits.WorkGuard) (bool, error) {
	nodeBoxes := make([][]combineNodeBox, len(graphs))
	corridors := make([][]geo.Box, len(graphs))
	var fixedDecos [][]geo.Box
	if !checkFullBounds {
		fixedDecos = make([][]geo.Box, len(graphs))
	}
	for i, g := range graphs {
		nb, err := subgraphNodeBoxes(g.Nodes, checkFullBounds, guard)
		if err != nil {
			return false, err
		}
		nodeBoxes[i] = nb
		ec, err := subgraphEdgeCorridors(g.Edges, guard)
		if err != nil {
			return false, err
		}
		corridors[i] = ec
		if !checkFullBounds {
			fd, err := subgraphFixedDecorations(g.Nodes, guard)
			if err != nil {
				return false, err
			}
			fixedDecos[i] = fd
		}
	}
	for i := 0; i < len(graphs); i++ {
		for j := i + 1; j < len(graphs); j++ {
			if hit, err := combineNodeBoxesOverlap(nodeBoxes[i], 0, 0, nodeBoxes[j], guard); err != nil || hit {
				return hit, err
			}
			if !checkFullBounds {
				if len(fixedDecos[i]) > 0 {
					if hit, err := rawBoxesOverlapCombineNodes(fixedDecos[i], 0, 0, nodeBoxes[j], guard); err != nil || hit {
						return hit, err
					}
					if len(fixedDecos[j]) > 0 {
						if hit, err := boxesOverlapShifted(fixedDecos[i], 0, 0, fixedDecos[j], guard); err != nil || hit {
							return hit, err
						}
					}
				}
				if len(fixedDecos[j]) > 0 {
					if hit, err := combineNodeBoxesOverlapRaw(nodeBoxes[i], 0, 0, fixedDecos[j], guard); err != nil || hit {
						return hit, err
					}
				}
			}
			if len(corridors[j]) > 0 {
				hit, err := combineNodeBoxesOverlapRaw(nodeBoxes[i], 0, 0, corridors[j], guard)
				if err != nil || hit {
					return hit, err
				}
			}
			if len(corridors[i]) > 0 {
				hit, err := combineNodeBoxesOverlapRaw(nodeBoxes[j], 0, 0, corridors[i], guard)
				if err != nil || hit {
					return hit, err
				}
			}
		}
	}
	return false, nil
}

// cornerPackFreeOrder packs graphs in the given index order using exact
// node-level overlap checks (plus outside-label bounds and edge-corridor
// protection when !compactCorners), 4-sided + interior-corner candidates,
// no swap-remove holes, and deterministic top-left tie-breaking.
func cornerPackFreeOrder(
	graphs []*layoutgraph.Graph,
	bounds []combineBounds,
	order []int,
	frame packingFrame,
	compactCorners bool,
	guard *limits.WorkGuard,
) ([]geo.Point, bool, error) {
	n := len(graphs)
	offsets := make([]geo.Point, n)
	placedIndices := make([]int, 0, n)
	placedNodes := make(layoutgraph.Nodes, 0, n)
	placedBoxes := make([]combineNodeBox, 0, n)
	placedDecos := make([]geo.Box, 0, n)
	placedCorridors := make([]geo.Box, 0, n)
	placedRects := make([]placedCornerRect, 0, n)
	checkFullBounds := !compactCorners

	combinedTL := geo.Point{X: math.Inf(1), Y: math.Inf(1)}
	combinedBR := geo.Point{X: math.Inf(-1), Y: math.Inf(-1)}

	// Always restore before returning; caller applies winning offsets once.
	defer func() {
		for _, idx := range placedIndices {
			dx, dy := offsets[idx].X, offsets[idx].Y
			if dx == 0 && dy == 0 {
				continue
			}
			for _, node := range graphs[idx].Nodes {
				node.MoveWithChildren(-dx, -dy)
			}
		}
	}()

	for step, idx := range order {
		if err := guard.Step(); err != nil {
			return nil, false, err
		}
		g := graphs[idx]
		b := bounds[idx]
		cTL, cBR := b.cornerTL, b.cornerBR
		cW, cH := cBR.X-cTL.X, cBR.Y-cTL.Y
		cornerToFullMinX := b.fullTL.X - cTL.X
		cornerToFullMinY := b.fullTL.Y - cTL.Y
		cornerToFullMaxX := b.fullBR.X - cTL.X
		cornerToFullMaxY := b.fullBR.Y - cTL.Y

		movingBoxes, err := subgraphNodeBoxes(g.Nodes, checkFullBounds, guard)
		if err != nil {
			return nil, false, err
		}
		var movingDecos []geo.Box
		if !checkFullBounds {
			movingDecos, err = subgraphFixedDecorations(g.Nodes, guard)
			if err != nil {
				return nil, false, err
			}
		}
		movingCorridors, err := subgraphEdgeCorridors(g.Edges, guard)
		if err != nil {
			return nil, false, err
		}

		var chosenCand geo.Point
		if step == 0 {
			chosenCand = geo.Point{X: 0, Y: 0}
		} else {
			candidates, err := cornerCandidatesFromRects(placedRects, cW, cH, b.gapX, b.gapY, compactCorners, guard)
			if err != nil {
				return nil, false, err
			}
			bestScore := worstPackingScore
			bestPos := geo.Point{X: math.Inf(1), Y: math.Inf(1)}
			found := false

			candFrame, err := frame.forCandidates(placedNodes, layoutgraph.Nodes(g.Nodes), frame.container, guard)
			if err != nil {
				return nil, false, err
			}
			needDecorations := len(candFrame.decorations.first.decorations) > 0 || len(candFrame.decorations.second.decorations) > 0

			for _, cand := range candidates {
				if err := guard.Step(); err != nil {
					return nil, false, err
				}
				dx := cand.X - cTL.X
				dy := cand.Y - cTL.Y

				collides, overlapErr := combineNodeBoxesOverlap(movingBoxes, dx, dy, placedBoxes, guard)
				if overlapErr == nil && !collides && !checkFullBounds {
					if len(movingDecos) > 0 {
						collides, overlapErr = rawBoxesOverlapCombineNodes(movingDecos, dx, dy, placedBoxes, guard)
						if overlapErr == nil && !collides && len(placedDecos) > 0 {
							collides, overlapErr = boxesOverlapShifted(movingDecos, dx, dy, placedDecos, guard)
						}
					}
					if overlapErr == nil && !collides && len(placedDecos) > 0 {
						collides, overlapErr = combineNodeBoxesOverlapRaw(movingBoxes, dx, dy, placedDecos, guard)
					}
				}
				if overlapErr != nil {
					return nil, false, overlapErr
				}
				if !collides && len(placedCorridors) > 0 {
					collides, overlapErr = combineNodeBoxesOverlapRaw(movingBoxes, dx, dy, placedCorridors, guard)
					if overlapErr != nil {
						return nil, false, overlapErr
					}
				}
				if !collides && len(movingCorridors) > 0 {
					collides, overlapErr = rawBoxesOverlapCombineNodes(movingCorridors, dx, dy, placedBoxes, guard)
					if overlapErr != nil {
						return nil, false, overlapErr
					}
				}
				if collides {
					continue
				}

				newMinX := math.Min(combinedTL.X, cand.X+cornerToFullMinX)
				newMinY := math.Min(combinedTL.Y, cand.Y+cornerToFullMinY)
				newMaxX := math.Max(combinedBR.X, cand.X+cornerToFullMaxX)
				newMaxY := math.Max(combinedBR.Y, cand.Y+cornerToFullMaxY)
				ex, fp := candFrame.scoreDimensions(newMaxX-newMinX, newMaxY-newMinY)
				sc := packingScore{excessArea: ex, footprint: fp}
				if needDecorations {
					for _, node := range g.Nodes {
						node.MoveWithChildren(dx, dy)
					}
					var scoreErr error
					sc.decorationBodyOverlaps, scoreErr = candFrame.decorations.count(guard)
					if scoreErr == nil {
						sc.decorationPairs, scoreErr = candFrame.decorations.decorationOverlapCount(guard)
					}
					for _, node := range g.Nodes {
						node.MoveWithChildren(-dx, -dy)
					}
					if scoreErr != nil {
						return nil, false, scoreErr
					}
				}
				if !sc.usable() {
					continue
				}
				c := sc.compare(bestScore)
				if !found || c < 0 || (c == 0 && topLeftBefore(cand, bestPos)) {
					found = true
					bestScore = sc
					bestPos = cand
				}
			}
			if !found {
				return nil, false, nil
			}
			chosenCand = bestPos
		}

		dx := chosenCand.X - cTL.X
		dy := chosenCand.Y - cTL.Y
		for j, node := range g.Nodes {
			if err := guard.Step(); err != nil {
				for k := 0; k < j; k++ {
					g.Nodes[k].MoveWithChildren(-dx, -dy)
				}
				return nil, false, err
			}
			node.MoveWithChildren(dx, dy)
			placedNodes = append(placedNodes, node)
		}
		for _, nb := range movingBoxes {
			placedBoxes = append(placedBoxes, combineNodeBox{
				box: geo.Box{
					TopLeft: geo.NewPoint(nb.box.TopLeft.X+dx, nb.box.TopLeft.Y+dy),
					Width:   nb.box.Width,
					Height:  nb.box.Height,
				},
				isTable: nb.isTable,
			})
		}
		for _, box := range movingDecos {
			placedDecos = append(placedDecos, geo.Box{
				TopLeft: geo.NewPoint(box.TopLeft.X+dx, box.TopLeft.Y+dy),
				Width:   box.Width,
				Height:  box.Height,
			})
		}
		for _, box := range movingCorridors {
			placedCorridors = append(placedCorridors, geo.Box{
				TopLeft: geo.NewPoint(box.TopLeft.X+dx, box.TopLeft.Y+dy),
				Width:   box.Width,
				Height:  box.Height,
			})
		}
		offsets[idx] = geo.Point{X: dx, Y: dy}
		placedIndices = append(placedIndices, idx)

		placedFullMinX := chosenCand.X + cornerToFullMinX
		placedFullMinY := chosenCand.Y + cornerToFullMinY
		placedFullMaxX := chosenCand.X + cornerToFullMaxX
		placedFullMaxY := chosenCand.Y + cornerToFullMaxY
		combinedTL.X = math.Min(combinedTL.X, placedFullMinX)
		combinedTL.Y = math.Min(combinedTL.Y, placedFullMinY)
		combinedBR.X = math.Max(combinedBR.X, placedFullMaxX)
		combinedBR.Y = math.Max(combinedBR.Y, placedFullMaxY)
		placedRects = append(placedRects, placedCornerRect{
			left:   chosenCand.X,
			top:    chosenCand.Y,
			right:  chosenCand.X + cW,
			bottom: chosenCand.Y + cH,
			gapX:   b.gapX,
			gapY:   b.gapY,
		})
	}

	// Normalize final offsets so the combined bounding box starts at (0, 0).
	normOffsets := make([]geo.Point, n)
	for i := range offsets {
		normOffsets[i] = geo.Point{
			X: offsets[i].X - combinedTL.X,
			Y: offsets[i].Y - combinedTL.Y,
		}
	}
	return normOffsets, true, nil
}

type placedCornerRect struct {
	left, top, right, bottom float64
	gapX, gapY               float64
}

func topLeftBefore(a, b geo.Point) bool {
	if math.Abs(a.Y-b.Y) > 1e-9 {
		return a.Y < b.Y
	}
	return a.X < b.X
}

func cornerCandidatesFromRects(rects []placedCornerRect, itemW, itemH, gapX, gapY float64, includeZeroPad bool, guard *limits.WorkGuard) ([]geo.Point, error) {
	seen := make(map[geo.Point]struct{}, len(rects)*12)
	out := make([]geo.Point, 0, len(rects)*12)
	add := func(x, y float64) {
		p := geo.Point{X: math.Round(x), Y: math.Round(y)}
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			out = append(out, p)
		}
	}
	for _, r := range rects {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		gx := math.Max(r.gapX, gapX)
		gy := math.Max(r.gapY, gapY)
		// Right of r (top-aligned, bottom-aligned)
		add(r.right+gx, r.top)
		add(r.right+gx, r.bottom-itemH)
		// Below r (left-aligned, right-aligned)
		add(r.left, r.bottom+gy)
		add(r.right-itemW, r.bottom+gy)
		// Diagonal below-right (properly padded on BOTH axes)
		add(r.right+gx, r.bottom+gy)
		// Left of r (top-aligned, bottom-aligned)
		add(r.left-itemW-gx, r.top)
		add(r.left-itemW-gx, r.bottom-itemH)
		// Above r (left-aligned, right-aligned)
		add(r.left, r.top-itemH-gy)
		add(r.right-itemW, r.top-itemH-gy)
		if includeZeroPad {
			// Zero-pad variants allow interlocking concave components or
			// overhanging wide captions around shorter sibling bodies.
			add(r.right, r.top)
			add(r.left, r.bottom)
			add(r.right, r.bottom)
			add(r.right+gx, r.bottom)
			add(r.right, r.bottom+gy)
		}
	}
	// Interior grid corners where one placed rect's right meets another's bottom.
	limit := len(rects)
	if limit > 16 {
		limit = 16
	}
	for i := 0; i < limit; i++ {
		for j := 0; j < limit; j++ {
			if i == j {
				continue
			}
			if err := guard.Step(); err != nil {
				return nil, err
			}
			gx := math.Max(rects[i].gapX, gapX)
			gy := math.Max(rects[j].gapY, gapY)
			add(rects[i].right+gx, rects[j].bottom+gy)
		}
	}
	return out, nil
}

func countAncestorOverlaps(nodes []*layoutgraph.Node, ancestorObstacles []geo.Box, guard *limits.WorkGuard) (int, error) {
	overlaps := 0
	for _, node := range nodes {
		for _, o := range ancestorObstacles {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if o.TopLeft == nil || o.Width <= 0 || o.Height <= 0 {
				continue
			}
			if node.Box.Overlaps(o) {
				overlaps++
			}
		}
	}
	return overlaps, nil
}

func countBoundsAncestorOverlaps(minX, minY, maxX, maxY float64, ancestorObstacles []geo.Box, guard *limits.WorkGuard) (int, error) {
	if math.IsInf(minX, 0) || math.IsInf(minY, 0) || math.IsInf(maxX, 0) || math.IsInf(maxY, 0) {
		return 0, nil
	}
	box := geo.Box{
		TopLeft: geo.NewPoint(minX, minY),
		Width:   maxX - minX,
		Height:  maxY - minY,
	}
	overlaps := 0
	for _, o := range ancestorObstacles {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if o.TopLeft == nil || o.Width <= 0 || o.Height <= 0 {
			continue
		}
		if box.Overlaps(o) {
			overlaps++
		}
	}
	return overlaps, nil
}

// combineObstacleSubgraphs handles subgraph combination when a fixed subgraph,
// near hints, or ancestor obstacles constrain placement.
func combineObstacleSubgraphs(
	masterGraph, combined, fixedGraph *layoutgraph.Graph,
	movable []*layoutgraph.Graph,
	ancestorObstacles []geo.Box,
	frame packingFrame,
	compactCorners, hasNears bool,
	guard *limits.WorkGuard,
) error {
	bounds, err := measureCombineSubgraphs(movable, compactCorners, guard)
	if err != nil {
		return err
	}

	var fixedTL, fixedBR geo.Point
	var fixedRects []placedCornerRect
	hasMinOrigin := false
	minOriginX, minOriginY := 0.0, 0.0
	placedBoxes := make([]combineNodeBox, 0, len(movable))
	placedDecos := make([]geo.Box, 0, len(movable))
	placedCorridors := make([]geo.Box, 0, len(movable))
	checkFullBounds := !compactCorners
	checkBoundsObstacles := len(ancestorObstacles) > 0 && frame.container != nil && frame.container.FixedTopLeft != nil
	if fixedGraph == nil && checkBoundsObstacles {
		// Ancestor obstacles are projected into the fixed container's local frame
		// starting at (0, 0). Allowing negative packing coordinates would falsely
		// dodge obstacles above/left of (0, 0) only for FitToGraph to shift the
		// combined bounding box back into the obstacle.
		hasMinOrigin = true
	}
	if fixedGraph != nil {
		var err error
		fixedTL, fixedBR, err = packBoundingBox(layoutgraph.Nodes(fixedGraph.Nodes), guard)
		if err != nil {
			return err
		}
		for _, node := range fixedGraph.Nodes {
			expandBorderLabelBounds(node, &fixedTL, &fixedBR)
		}
		// Containers with fixed-origin children anchor their local coordinate
		// frame at the fixed origin (typically (0, 0)). Placing any movable
		// child above or left of that origin causes it to escape the container
		// boundary when FitToGraph wraps the container around FixedBoundingBox.
		// On the root canvas (frame.container == nil) there is no enclosing
		// container border, so keeping placement strictly relative to fixedTL
		// preserves exact translation invariance under canvas pin shifts.
		if frame.container != nil {
			hasMinOrigin = true
			for _, node := range fixedGraph.Nodes {
				if fo := node.FixedOrigin(); fo != nil {
					minOriginX, minOriginY = fo.X, fo.Y
					break
				}
			}
		}
		if err := addGraphToCombined(masterGraph, combined, fixedGraph, 0, 0, guard); err != nil {
			return err
		}
		fb, err := subgraphNodeBoxes(fixedGraph.Nodes, checkFullBounds, guard)
		if err != nil {
			return err
		}
		placedBoxes = append(placedBoxes, fb...)
		if !checkFullBounds {
			fd, err := subgraphFixedDecorations(fixedGraph.Nodes, guard)
			if err != nil {
				return err
			}
			placedDecos = append(placedDecos, fd...)
		}
		fc, err := subgraphEdgeCorridors(fixedGraph.Edges, guard)
		if err != nil {
			return err
		}
		placedCorridors = append(placedCorridors, fc...)
		fixedGapX := subgraphPadding
		for _, n := range fixedGraph.Nodes {
			if n.IsTable() {
				fixedGapX = layoutgraph.TableNodeGap
				break
			}
		}
		fixedRects = append(fixedRects, placedCornerRect{
			left:   fixedTL.X,
			top:    fixedTL.Y,
			right:  fixedBR.X,
			bottom: fixedBR.Y,
			gapX:   fixedGapX,
			gapY:   subgraphPadding,
		})
	}

	// Optional cohesive-block trial when packing multiple non-near movable
	// subgraphs alongside a fixed subgraph: pack the movable subgraphs cleanly
	// as a unit and evaluate placing the unit on each side of the fixed block.
	var blockOffsets []geo.Point
	var blockScore packingScore
	blockAncOverlaps := math.MaxInt
	if fixedGraph != nil && !hasNears && len(movable) >= 2 {
		freeOffsets, err := combineFreeSubgraphs(movable, frame, compactCorners, guard)
		if err != nil {
			return err
		}
		movBoxes := make([][]combineNodeBox, len(movable))
		movDecos := make([][]geo.Box, len(movable))
		movCorridors := make([][]geo.Box, len(movable))
		for i, g := range movable {
			mb, err := subgraphNodeBoxes(g.Nodes, checkFullBounds, guard)
			if err != nil {
				return err
			}
			movBoxes[i] = mb
			if !checkFullBounds {
				md, err := subgraphFixedDecorations(g.Nodes, guard)
				if err != nil {
					return err
				}
				movDecos[i] = md
			}
			mc, err := subgraphEdgeCorridors(g.Edges, guard)
			if err != nil {
				return err
			}
			movCorridors[i] = mc
		}
		// Compute cohesive block bounds once placed at freeOffsets.
		blkMinX, blkMinY := math.Inf(1), math.Inf(1)
		blkMaxX, blkMaxY := math.Inf(-1), math.Inf(-1)
		blkGapX := subgraphPadding
		for i, b := range bounds {
			blkMinX = math.Min(blkMinX, b.fullTL.X+freeOffsets[i].X)
			blkMinY = math.Min(blkMinY, b.fullTL.Y+freeOffsets[i].Y)
			blkMaxX = math.Max(blkMaxX, b.fullBR.X+freeOffsets[i].X)
			blkMaxY = math.Max(blkMaxY, b.fullBR.Y+freeOffsets[i].Y)
			if b.gapX > blkGapX {
				blkGapX = b.gapX
			}
		}
		blkW, blkH := blkMaxX-blkMinX, blkMaxY-blkMinY
		sideGapX := math.Max(fixedRects[0].gapX, blkGapX)
		sideGapY := subgraphPadding
		sideCandidates := []geo.Point{
			{X: fixedBR.X + sideGapX, Y: fixedTL.Y},
			{X: fixedBR.X + sideGapX, Y: fixedTL.Y + (fixedBR.Y-fixedTL.Y-blkH)/2},
			{X: fixedTL.X, Y: fixedBR.Y + sideGapY},
			{X: fixedTL.X + (fixedBR.X-fixedTL.X-blkW)/2, Y: fixedBR.Y + sideGapY},
			{X: fixedTL.X - blkW - sideGapX, Y: fixedTL.Y},
			{X: fixedTL.X, Y: fixedTL.Y - blkH - sideGapY},
		}
		if hasMinOrigin {
			sideCandidates = append(sideCandidates,
				geo.Point{X: fixedBR.X + sideGapX, Y: minOriginY},
				geo.Point{X: minOriginX, Y: fixedBR.Y + sideGapY},
			)
		}
		allDirectNodes := make(layoutgraph.Nodes, 0, len(fixedGraph.Nodes)+len(movable))
		allDirectNodes = append(allDirectNodes, fixedGraph.Nodes...)
		for _, g := range movable {
			allDirectNodes = append(allDirectNodes, g.Nodes...)
		}
		for _, sp := range sideCandidates {
			if err := guard.Step(); err != nil {
				return err
			}
			rx, ry := math.Round(sp.X), math.Round(sp.Y)
			if hasMinOrigin && (rx < minOriginX-1e-9 || ry < minOriginY-1e-9) {
				continue
			}
			shiftX := rx - blkMinX
			shiftY := ry - blkMinY
			trialOffsets := make([]geo.Point, len(movable))
			collides := false
			for i := range movable {
				off := geo.Point{X: freeOffsets[i].X + shiftX, Y: freeOffsets[i].Y + shiftY}
				trialOffsets[i] = off
				hit, err := combineNodeBoxesOverlap(movBoxes[i], off.X, off.Y, placedBoxes, guard)
				if err != nil {
					return err
				}
				if hit {
					collides = true
					break
				}
				if !checkFullBounds {
					if len(movDecos[i]) > 0 {
						hit, err = rawBoxesOverlapCombineNodes(movDecos[i], off.X, off.Y, placedBoxes, guard)
						if err != nil {
							return err
						}
						if !hit && len(placedDecos) > 0 {
							hit, err = boxesOverlapShifted(movDecos[i], off.X, off.Y, placedDecos, guard)
							if err != nil {
								return err
							}
						}
						if hit {
							collides = true
							break
						}
					}
					if len(placedDecos) > 0 {
						hit, err = combineNodeBoxesOverlapRaw(movBoxes[i], off.X, off.Y, placedDecos, guard)
						if err != nil {
							return err
						}
						if hit {
							collides = true
							break
						}
					}
				}
				if len(placedCorridors) > 0 {
					hit, err = combineNodeBoxesOverlapRaw(movBoxes[i], off.X, off.Y, placedCorridors, guard)
					if err != nil {
						return err
					}
					if hit {
						collides = true
						break
					}
				}
				if len(movCorridors[i]) > 0 {
					hit, err = rawBoxesOverlapCombineNodes(movCorridors[i], off.X, off.Y, placedBoxes, guard)
					if err != nil {
						return err
					}
					if hit {
						collides = true
						break
					}
				}
			}
			if collides {
				continue
			}
			for i, g := range movable {
				for _, node := range g.Nodes {
					node.MoveWithChildren(trialOffsets[i].X, trialOffsets[i].Y)
				}
			}
			ancOverlaps := 0
			for _, g := range movable {
				ov, err := countAncestorOverlaps(g.Nodes, ancestorObstacles, guard)
				if err != nil {
					rollbackOffsets(movable, trialOffsets, len(movable))
					return err
				}
				ancOverlaps += ov
			}
			if checkBoundsObstacles {
				bMinX, bMinY, bMaxX, bMaxY := fixedTL.X, fixedTL.Y, fixedBR.X, fixedBR.Y
				for i := range movable {
					bMinX = math.Min(bMinX, bounds[i].fullTL.X+trialOffsets[i].X)
					bMinY = math.Min(bMinY, bounds[i].fullTL.Y+trialOffsets[i].Y)
					bMaxX = math.Max(bMaxX, bounds[i].fullBR.X+trialOffsets[i].X)
					bMaxY = math.Max(bMaxY, bounds[i].fullBR.Y+trialOffsets[i].Y)
				}
				bOv, err := countBoundsAncestorOverlaps(bMinX, bMinY, bMaxX, bMaxY, ancestorObstacles, guard)
				if err != nil {
					rollbackOffsets(movable, trialOffsets, len(movable))
					return err
				}
				ancOverlaps += bOv
			}
			var sc packingScore
			var scoreErr error
			if ancOverlaps <= blockAncOverlaps {
				sc, scoreErr = frame.score(allDirectNodes, guard)
			}
			rollbackOffsets(movable, trialOffsets, len(movable))
			if scoreErr != nil {
				return scoreErr
			}
			if !sc.usable() {
				continue
			}
			if ancOverlaps < blockAncOverlaps || (ancOverlaps == blockAncOverlaps && (blockOffsets == nil || sc.compare(blockScore) < 0)) {
				blockAncOverlaps = ancOverlaps
				blockScore = sc
				blockOffsets = trialOffsets
			}
		}
	}

	// Step-by-step obstacle-aware corner packing (preserving declaration order,
	// prioritizing near-linked components once their target is already packed).
	n := len(movable)
	placed := make([]bool, n)
	placedRects := append([]placedCornerRect(nil), fixedRects...)
	combinedTL := geo.Point{X: math.Inf(1), Y: math.Inf(1)}
	combinedBR := geo.Point{X: math.Inf(-1), Y: math.Inf(-1)}
	if fixedGraph != nil {
		combinedTL = fixedTL
		combinedBR = fixedBR
	}

	stepOffsets := make([]geo.Point, n)
	stepPlacedOrder := make([]int, 0, n)
	stepFailed := false

	// Precompute each movable subgraph's near targets once with WorkGuard so
	// selecting the next near-linked subgraph stays O(N) without unguarded
	// descendant walks.
	var nearTargets [][]*layoutgraph.Node
	if hasNears {
		nearTargets = make([][]*layoutgraph.Node, n)
		for i, g := range movable {
			seen := make(map[*layoutgraph.Node]struct{})
			collectNears := func(node *layoutgraph.Node) error {
				if len(node.Nears) == 0 {
					return nil
				}
				if err := guard.Add(int64(len(node.Nears))); err != nil {
					return err
				}
				for near := range node.Nears {
					if near == nil {
						continue
					}
					if _, ok := seen[near]; !ok {
						seen[near] = struct{}{}
						nearTargets[i] = append(nearTargets[i], near)
					}
				}
				return nil
			}
			for _, node := range g.Nodes {
				if err := guard.Step(); err != nil {
					return err
				}
				if err := collectNears(node); err != nil {
					return err
				}
				desc, err := masterGraph.AllDescendantNodesWithWorkGuard(node, true, guard)
				if err != nil {
					return err
				}
				for _, child := range desc {
					if err := guard.Step(); err != nil {
						return err
					}
					if err := collectNears(child); err != nil {
						return err
					}
				}
			}
		}
	}

	// Snapshot combined nodes so we can roll back if blockOffsets wins.
	initialCombinedNodes := len(combined.Nodes)
	initialCombinedEdges := len(combined.Edges)
	stepNodeGraphs := make([]*layoutgraph.Graph, 0)
	stepMovedNodes := make([]*layoutgraph.Node, 0)

	for placedCount := 0; placedCount < n; placedCount++ {
		if err := guard.Step(); err != nil {
			return err
		}
		// Pick the next unplaced subgraph: prefer the first in declaration order
		// that already has a placed near target; otherwise the first unplaced in
		// declaration order.
		idx := -1
		if hasNears && len(combined.Nodes) > 0 {
			for i := 0; i < n; i++ {
				if err := guard.Step(); err != nil {
					return err
				}
				if placed[i] || len(nearTargets[i]) == 0 {
					continue
				}
				for _, near := range nearTargets[i] {
					if near.Graph == combined {
						idx = i
						break
					}
				}
				if idx >= 0 {
					break
				}
			}
		}
		if idx < 0 {
			for i := 0; i < n; i++ {
				if !placed[i] {
					idx = i
					break
				}
			}
		}
		placed[idx] = true
		g := movable[idx]
		b := bounds[idx]
		cTL, cBR := b.cornerTL, b.cornerBR
		cW, cH := cBR.X-cTL.X, cBR.Y-cTL.Y
		cornerToFullMinX := b.fullTL.X - cTL.X
		cornerToFullMinY := b.fullTL.Y - cTL.Y
		cornerToFullMaxX := b.fullBR.X - cTL.X
		cornerToFullMaxY := b.fullBR.Y - cTL.Y

		candidates, err := cornerCandidatesFromRects(placedRects, cW, cH, b.gapX, b.gapY, compactCorners, guard)
		if err != nil {
			return err
		}
		if hasMinOrigin && frame.container != nil && fixedGraph != nil {
			// Inside a fixed-origin container, allow placing at the container's
			// local origin (e.g. (0, 0)) and along the top/left edges aligned
			// with that origin.
			originExtras := []geo.Point{
				{X: minOriginX, Y: minOriginY},
				{X: math.Max(minOriginX, fixedBR.X+b.gapX), Y: minOriginY},
				{X: minOriginX, Y: math.Max(minOriginY, fixedBR.Y+b.gapY)},
			}
			seen := make(map[geo.Point]struct{}, len(candidates)+len(originExtras))
			for _, p := range candidates {
				seen[p] = struct{}{}
			}
			for _, p := range originExtras {
				rp := geo.Point{X: math.Round(p.X), Y: math.Round(p.Y)}
				if _, ok := seen[rp]; !ok {
					seen[rp] = struct{}{}
					candidates = append(candidates, rp)
				}
			}
		}
		if len(candidates) == 0 {
			if hasMinOrigin {
				candidates = append(candidates, geo.Point{
					X: minOriginX - cornerToFullMinX,
					Y: minOriginY - cornerToFullMinY,
				})
			} else {
				candidates = append(candidates, geo.Point{X: minOriginX, Y: minOriginY})
			}
		}
		var nearCenter *geo.Point
		if hasNears && len(combined.Nodes) != 0 {
			var nearCands []*geo.Point
			nearCands, nearCenter, err = componentNearCandidates(masterGraph, g, combined, &cTL, guard)
			if err != nil {
				return err
			}
			seen := make(map[geo.Point]struct{}, len(candidates)+len(nearCands))
			for _, p := range candidates {
				seen[p] = struct{}{}
			}
			for _, p := range nearCands {
				if _, ok := seen[*p]; !ok {
					seen[*p] = struct{}{}
					candidates = append(candidates, *p)
				}
			}
		}

		candFrame, err := frame.forCandidates(layoutgraph.Nodes(combined.Nodes), layoutgraph.Nodes(g.Nodes), frame.container, guard)
		if err != nil {
			return err
		}
		movingBoxes, err := subgraphNodeBoxes(g.Nodes, checkFullBounds, guard)
		if err != nil {
			return err
		}
		var movingDecos []geo.Box
		if !checkFullBounds {
			movingDecos, err = subgraphFixedDecorations(g.Nodes, guard)
			if err != nil {
				return err
			}
		}
		movingCorridors, err := subgraphEdgeCorridors(g.Edges, guard)
		if err != nil {
			return err
		}

		// Always include an outer right/below escape candidate beyond the entire
		// current bounding box so non-overlapping placement can succeed even when
		// all tight corner candidates are blocked by border labels or minOrigin.
		if !math.IsInf(combinedBR.X, -1) && !math.IsInf(combinedTL.Y, 1) {
			maxGapX := math.Max(b.gapX, layoutgraph.TableNodeGap)
			escapeX := math.Ceil(math.Max(minOriginX-cornerToFullMinX, combinedBR.X+maxGapX-cornerToFullMinX))
			escapeY := math.Ceil(math.Max(minOriginY-cornerToFullMinY, combinedTL.Y-cornerToFullMinY))
			candidates = append(candidates, geo.Point{X: escapeX, Y: escapeY})
			if len(ancestorObstacles) > 0 && !math.IsInf(combinedBR.Y, -1) && !math.IsInf(combinedTL.X, 1) {
				escapeBelowX := math.Ceil(math.Max(minOriginX-cornerToFullMinX, combinedTL.X-cornerToFullMinX))
				escapeBelowY := math.Ceil(math.Max(minOriginY-cornerToFullMinY, combinedBR.Y+b.gapY-cornerToFullMinY))
				candidates = append(candidates, geo.Point{X: escapeBelowX, Y: escapeBelowY})
			}
		}

		minOverlaps := math.MaxInt
		minDistance := math.Inf(1)
		bestScore := worstPackingScore
		bestCand := geo.Point{X: minOriginX, Y: minOriginY}
		found := false

		for _, cand := range candidates {
			if err := guard.Step(); err != nil {
				return err
			}
			if hasMinOrigin && (cand.X+cornerToFullMinX < minOriginX-1e-9 || cand.Y+cornerToFullMinY < minOriginY-1e-9) {
				continue
			}
			dx := cand.X - cTL.X
			dy := cand.Y - cTL.Y
			collides, overlapErr := combineNodeBoxesOverlap(movingBoxes, dx, dy, placedBoxes, guard)
			if overlapErr == nil && !collides && !checkFullBounds {
				if len(movingDecos) > 0 {
					collides, overlapErr = rawBoxesOverlapCombineNodes(movingDecos, dx, dy, placedBoxes, guard)
					if overlapErr == nil && !collides && len(placedDecos) > 0 {
						collides, overlapErr = boxesOverlapShifted(movingDecos, dx, dy, placedDecos, guard)
					}
				}
				if overlapErr == nil && !collides && len(placedDecos) > 0 {
					collides, overlapErr = combineNodeBoxesOverlapRaw(movingBoxes, dx, dy, placedDecos, guard)
				}
			}
			if overlapErr == nil && !collides && len(placedCorridors) > 0 {
				collides, overlapErr = combineNodeBoxesOverlapRaw(movingBoxes, dx, dy, placedCorridors, guard)
			}
			if overlapErr == nil && !collides && len(movingCorridors) > 0 {
				collides, overlapErr = rawBoxesOverlapCombineNodes(movingCorridors, dx, dy, placedBoxes, guard)
			}
			if overlapErr != nil {
				return overlapErr
			}
			if collides {
				continue
			}
			for _, node := range g.Nodes {
				node.MoveWithChildren(dx, dy)
			}
			ancOverlaps, ancErr := countAncestorOverlaps(g.Nodes, ancestorObstacles, guard)
			newMinX := math.Min(combinedTL.X, cand.X+cornerToFullMinX)
			newMinY := math.Min(combinedTL.Y, cand.Y+cornerToFullMinY)
			newMaxX := math.Max(combinedBR.X, cand.X+cornerToFullMaxX)
			newMaxY := math.Max(combinedBR.Y, cand.Y+cornerToFullMaxY)
			if ancErr == nil && checkBoundsObstacles {
				boundsOverlaps, bErr := countBoundsAncestorOverlaps(newMinX, newMinY, newMaxX, newMaxY, ancestorObstacles, guard)
				if bErr != nil {
					ancErr = bErr
				} else {
					ancOverlaps += boundsOverlaps
				}
			}
			var sc packingScore
			var scoreErr error
			if ancErr == nil && ancOverlaps <= minOverlaps {
				ex, fp := candFrame.scoreDimensions(newMaxX-newMinX, newMaxY-newMinY)
				sc = packingScore{excessArea: ex, footprint: fp}
				sc.decorationBodyOverlaps, scoreErr = candFrame.decorations.count(guard)
				if scoreErr == nil {
					sc.decorationPairs, scoreErr = candFrame.decorations.decorationOverlapCount(guard)
				}
			}
			for _, node := range g.Nodes {
				node.MoveWithChildren(-dx, -dy)
			}
			if ancErr != nil {
				return ancErr
			}
			if scoreErr != nil {
				return scoreErr
			}
			if ancOverlaps > minOverlaps || !sc.usable() {
				continue
			}

			distance := 0.0
			if nearCenter != nil {
				ddx, ddy := cand.X-nearCenter.X, cand.Y-nearCenter.Y
				distance = ddx*ddx + ddy*ddy
			}
			better := !found || ancOverlaps < minOverlaps
			if !better && ancOverlaps == minOverlaps {
				if nearCenter != nil {
					if distance < minDistance-1e-9 {
						better = true
					} else if math.Abs(distance-minDistance) <= 1e-9 {
						c := sc.compare(bestScore)
						better = c < 0 || (c == 0 && topLeftBefore(cand, bestCand))
					}
				} else {
					c := sc.compare(bestScore)
					better = c < 0 || (c == 0 && topLeftBefore(cand, bestCand))
				}
			}
			if better {
				found = true
				minOverlaps = ancOverlaps
				minDistance = distance
				bestScore = sc
				bestCand = cand
			}
		}

		if !found {
			stepFailed = true
			if !math.IsInf(combinedBR.X, -1) && !math.IsInf(combinedTL.Y, 1) {
				maxGapX := math.Max(b.gapX, layoutgraph.TableNodeGap)
				bestCand = geo.Point{
					X: math.Ceil(math.Max(minOriginX-cornerToFullMinX, combinedBR.X+maxGapX-cornerToFullMinX)),
					Y: math.Ceil(math.Max(minOriginY-cornerToFullMinY, combinedTL.Y-cornerToFullMinY)),
				}
			}
		}

		dx := bestCand.X - cTL.X
		dy := bestCand.Y - cTL.Y
		stepOffsets[idx] = geo.Point{X: dx, Y: dy}
		stepPlacedOrder = append(stepPlacedOrder, idx)
		for _, node := range g.Nodes {
			stepMovedNodes = append(stepMovedNodes, node)
			stepNodeGraphs = append(stepNodeGraphs, node.Graph)
		}
		if err := addGraphToCombined(masterGraph, combined, g, dx, dy, guard); err != nil {
			return err
		}
		for _, nb := range movingBoxes {
			placedBoxes = append(placedBoxes, combineNodeBox{
				box: geo.Box{
					TopLeft: geo.NewPoint(nb.box.TopLeft.X+dx, nb.box.TopLeft.Y+dy),
					Width:   nb.box.Width,
					Height:  nb.box.Height,
				},
				isTable: nb.isTable,
			})
		}
		for _, box := range movingDecos {
			placedDecos = append(placedDecos, geo.Box{
				TopLeft: geo.NewPoint(box.TopLeft.X+dx, box.TopLeft.Y+dy),
				Width:   box.Width,
				Height:  box.Height,
			})
		}
		for _, box := range movingCorridors {
			placedCorridors = append(placedCorridors, geo.Box{
				TopLeft: geo.NewPoint(box.TopLeft.X+dx, box.TopLeft.Y+dy),
				Width:   box.Width,
				Height:  box.Height,
			})
		}

		combinedTL.X = math.Min(combinedTL.X, bestCand.X+cornerToFullMinX)
		combinedTL.Y = math.Min(combinedTL.Y, bestCand.Y+cornerToFullMinY)
		combinedBR.X = math.Max(combinedBR.X, bestCand.X+cornerToFullMaxX)
		combinedBR.Y = math.Max(combinedBR.Y, bestCand.Y+cornerToFullMaxY)
		placedRects = append(placedRects, placedCornerRect{
			left:   bestCand.X,
			top:    bestCand.Y,
			right:  bestCand.X + cW,
			bottom: bestCand.Y + cH,
			gapX:   b.gapX,
			gapY:   b.gapY,
		})
	}

	// If a cohesive-block placement around fixedGraph strictly beat step-by-step
	// obstacle packing, switch to it cleanly.
	if blockOffsets != nil {
		allDirectNodes := make(layoutgraph.Nodes, 0, len(fixedGraph.Nodes)+len(movable))
		allDirectNodes = append(allDirectNodes, fixedGraph.Nodes...)
		stepFinalAncOverlaps := 0
		for _, g := range movable {
			allDirectNodes = append(allDirectNodes, g.Nodes...)
			ov, err := countAncestorOverlaps(g.Nodes, ancestorObstacles, guard)
			if err != nil {
				return err
			}
			stepFinalAncOverlaps += ov
		}
		if checkBoundsObstacles {
			bOv, err := countBoundsAncestorOverlaps(combinedTL.X, combinedTL.Y, combinedBR.X, combinedBR.Y, ancestorObstacles, guard)
			if err != nil {
				return err
			}
			stepFinalAncOverlaps += bOv
		}
		stepFinalScore, err := frame.score(allDirectNodes, guard)
		if err != nil {
			return err
		}
		blockWins := stepFailed ||
			blockAncOverlaps < stepFinalAncOverlaps ||
			(blockAncOverlaps == stepFinalAncOverlaps && blockScore.compare(stepFinalScore) < 0)
		if blockWins {
			// Restore node.Graph pointers BEFORE rolling back MoveWithChildren
			// so container/descendant lookups walk each subgraph cleanly.
			for i, node := range stepMovedNodes {
				if err := guard.Step(); err != nil {
					return err
				}
				node.Graph = stepNodeGraphs[i]
			}
			for _, idx := range stepPlacedOrder {
				g := movable[idx]
				dx, dy := stepOffsets[idx].X, stepOffsets[idx].Y
				for _, node := range g.Nodes {
					if err := guard.Step(); err != nil {
						return err
					}
					node.MoveWithChildren(-dx, -dy)
				}
				for _, edge := range g.Edges {
					for _, point := range edge.Points {
						if err := guard.Step(); err != nil {
							return err
						}
						point.X -= dx
						point.Y -= dy
					}
				}
			}
			combined.Nodes = combined.Nodes[:initialCombinedNodes]
			combined.Edges = combined.Edges[:initialCombinedEdges]
			for i, g := range movable {
				if err := addGraphToCombined(masterGraph, combined, g, blockOffsets[i].X, blockOffsets[i].Y, guard); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// componentNearCandidates aligns each moving endpoint beside its already
// packed neighbor. The mean ideal translation minimizes the sum of squared
// center distances for all such hints, so scoring each candidate is O(1).
func componentNearCandidates(master, moving, packed *layoutgraph.Graph, graphTL *geo.Point, guard *limits.WorkGuard) ([]*geo.Point, *geo.Point, error) {
	var candidates []*geo.Point
	var ideal geo.Point
	count := 0
	// Keep the endpoints aligned along the common side. Their enclosing
	// boxes may need more clearance than the endpoints themselves.
	addSides := func(node, near *layoutgraph.Node, dx, dy float64) error {
		center := near.Center()
		for _, side := range [...]geo.Point{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}} {
			point := geo.Point{X: node.TopLeft.X + dx, Y: node.TopLeft.Y + dy}
			if side.X != 0 {
				point.X = center.X - node.Width/2 + side.X*(node.Width+near.Width)/2
			} else {
				point.Y = center.Y - node.Height/2 + side.Y*(node.Height+near.Height)/2
			}
			gap, units, err := node.DeltaToCounted(near, &point)
			if err != nil {
				return err
			}
			if err := guard.Add(units + 1); err != nil {
				return err
			}
			candidates = append(candidates, geo.NewPoint(
				graphTL.X+point.X-node.TopLeft.X+side.X*float64(gap),
				graphTL.Y+point.Y-node.TopLeft.Y+side.Y*float64(gap),
			))
		}
		return nil
	}
	addHints := func(node, root *layoutgraph.Node) error {
		if len(node.Nears) == 0 {
			return nil
		}
		nears, err := binPackOrderedNears(node, guard)
		if err != nil {
			return err
		}
		for _, near := range nears {
			if err := guard.Step(); err != nil {
				return err
			}
			if near.Graph != packed {
				continue
			}
			a, b := node.Center(), near.Center()
			dx, dy := b.X-a.X, b.Y-a.Y
			ideal.X += graphTL.X + dx
			ideal.Y += graphTL.Y + dy
			count++
			if err := addSides(node, near, dx, dy); err != nil {
				return err
			}
			outer := near
			for parent := outer.OwningContainer(); parent != nil && parent.Graph == packed; parent = outer.OwningContainer() {
				if err := guard.Step(); err != nil {
					return err
				}
				outer = parent
			}
			if root != node || outer != near {
				if err := addSides(root, outer, dx, dy); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, n := range moving.Nodes {
		if err := guard.Step(); err != nil {
			return nil, nil, err
		}
		if err := addHints(n, n); err != nil {
			return nil, nil, err
		}
		children, err := master.AllDescendantNodesWithWorkGuard(n, true, guard)
		if err != nil {
			return nil, nil, err
		}
		for _, child := range children {
			if err := guard.Step(); err != nil {
				return nil, nil, err
			}
			if err := addHints(child, n); err != nil {
				return nil, nil, err
			}
		}
	}
	if count == 0 {
		return nil, nil, nil
	}
	ideal.X /= float64(count)
	ideal.Y /= float64(count)
	return candidates, &ideal, nil
}
