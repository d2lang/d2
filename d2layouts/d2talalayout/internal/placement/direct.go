package placement

import (
	"cmp"
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

type directionCounts struct {
	left, right, top, bottom int
}

func (counts *directionCounts) add(other directionCounts) {
	counts.left += other.left
	counts.right += other.right
	counts.top += other.top
	counts.bottom += other.bottom
}

func edgeDirectionCounts(edge *layoutgraph.Edge) directionCounts {
	from, to, directed := edge.DirectedEndpoints()
	if !directed {
		return directionCounts{}
	}
	return endpointDirectionCounts(from, to)
}

func authoredEdgeDirectionCounts(edge *layoutgraph.Edge) directionCounts {
	if edge == nil || edge.From == nil || edge.To == nil || edge.From == edge.To {
		return directionCounts{}
	}
	return endpointDirectionCounts(edge.From, edge.To)
}

func endpointDirectionCounts(from, to *layoutgraph.Node) directionCounts {
	var counts directionCounts
	if from == nil || to == nil || from == to {
		return counts
	}
	switch from.Orientation(to).GetOpposite() {
	case geo.Left:
		counts.left++
	case geo.TopLeft:
		counts.top++
		counts.left++
	case geo.BottomLeft:
		counts.bottom++
		counts.left++
	case geo.Right:
		counts.right++
	case geo.TopRight:
		counts.top++
		counts.right++
	case geo.BottomRight:
		counts.bottom++
		counts.right++
	case geo.Top:
		counts.top++
	case geo.Bottom:
		counts.bottom++
	}
	return counts
}

type directionTransforms struct{ mirrorX, mirrorY bool }

type directionCount struct {
	direction geo.Orientation
	count     int
}

func compareDirectionCounts(a, b directionCount, preferred geo.Orientation) int {
	if order := cmp.Compare(b.count, a.count); order != 0 {
		return order
	}
	aPreferred := a.direction == preferred
	bPreferred := b.direction == preferred
	switch {
	case aPreferred && !bPreferred:
		return -1
	case !aPreferred && bPreferred:
		return 1
	default:
		return 0
	}
}

func (counts directionCounts) transformsTo(direction geo.Orientation) directionTransforms {
	values := []directionCount{
		{geo.Right, counts.right},
		{geo.Bottom, counts.bottom},
		{geo.Left, counts.left},
		{geo.Top, counts.top},
	}
	xsort.StableFunc(values, func(a, b directionCount) int {
		return compareDirectionCounts(a, b, direction)
	})
	primary, secondary := values[0], values[1]
	if secondary.direction == primary.direction.GetOpposite() {
		secondary = values[2]
	}
	if direction == geo.NONE {
		if primary.direction.IsHorizontal() {
			direction = geo.Right
		} else {
			direction = geo.Bottom
		}
	}
	xDirection, yDirection := geo.Right, geo.Bottom
	if direction.IsHorizontal() {
		xDirection = direction
	} else {
		yDirection = direction
	}
	var transforms directionTransforms
	if primary.direction.IsHorizontal() {
		transforms.mirrorX = primary.direction != xDirection
	} else {
		transforms.mirrorY = primary.direction != yDirection
	}
	if secondary.count > values[3].count {
		if secondary.direction.IsHorizontal() {
			transforms.mirrorX = secondary.direction != xDirection
		} else {
			transforms.mirrorY = secondary.direction != yDirection
		}
	}
	return transforms
}

func containerEdgeDirections(graph *layoutgraph.Graph, container *layoutgraph.Node, abductions []*layoutgraph.EdgeAbduction) (directionCounts, map[*layoutgraph.Edge]struct{}) {
	counted := make(map[*layoutgraph.Edge]struct{})
	var counts directionCounts
	var undirectedCounts directionCounts
	var inContainer map[*layoutgraph.Node]struct{}
	hasContainer := false
	if len(abductions) > 0 {
		inContainer = make(map[*layoutgraph.Node]struct{}, len(graph.Nodes))
	}
	var topContainers []*layoutgraph.Node
	for _, node := range graph.Nodes {
		if node == nil || node.Graph != graph || node.Container != container {
			continue
		}
		if node.IsContainer() || node.IsClusterVessel() {
			topContainers = append(topContainers, node)
		}
		if inContainer != nil {
			inContainer[node] = struct{}{}
			if node.IsContainer() {
				hasContainer = true
			}
		}
		for _, edge := range node.Edges {
			if _, seen := counted[edge]; seen {
				continue
			}
			counted[edge] = struct{}{}
			dc := edgeDirectionCounts(edge)
			counts.add(dc)
			if dc == (directionCounts{}) {
				undirectedCounts.add(authoredEdgeDirectionCounts(edge))
			}
		}
	}
	// Cross-container edges temporarily abducted onto direct container children
	// are restored before mirroring so reachability can recurse into containers.
	// Include their directions here so container-to-container flows still orient
	// consistently (e.g. top-to-bottom / left-to-right).
	if hasContainer && len(abductions) > 0 {
		seenAbducted := make(map[*layoutgraph.Edge]struct{})
		for _, abd := range abductions {
			if abd == nil || abd.Edge == nil {
				continue
			}
			if _, seen := counted[abd.Edge]; seen {
				continue
			}
			if _, seen := seenAbducted[abd.Edge]; seen {
				continue
			}
			_, fromIn := inContainer[abd.CurrentFrom]
			_, toIn := inContainer[abd.CurrentTo]
			if !fromIn || !toIn || abd.CurrentFrom == abd.CurrentTo {
				continue
			}
			seenAbducted[abd.Edge] = struct{}{}
			_, _, directed := abd.Edge.DirectedEndpoints()
			if directed {
				from, to := abd.CurrentFrom, abd.CurrentTo
				if abd.Edge.HasSourceArrow() {
					from, to = to, from
				}
				counts.add(endpointDirectionCounts(from, to))
			} else {
				undirectedCounts.add(endpointDirectionCounts(abd.CurrentFrom, abd.CurrentTo))
			}
		}
	}
	// Include internal directed edges inside already-ranked descendant
	// hierarchy containers (strictly same-container, same-hierarchy edges so
	// abducted cross-container edges are never double-counted) so direct() at
	// an outer undirected scope does not flip an already-oriented nested
	// hierarchy upside-down based solely on a couple of cross-boundary edges.
	// Walk downward from this scope's container/cluster children so component
	// subgraphs (whose graph.Nodes hold only direct children of container) are
	// covered, and mask out axes frozen by explicit descendant directions so
	// protected containers never vote to invert outer flows.
	if graph.Direction(container) == geo.NONE && len(topContainers) > 0 {
		type descendantScope struct {
			node               *layoutgraph.Node
			protectX, protectY bool
		}
		stack := make([]descendantScope, 0, len(topContainers))
		visited := make(map[*layoutgraph.Node]struct{}, len(topContainers))
		for _, child := range topContainers {
			if _, seen := visited[child]; seen {
				continue
			}
			visited[child] = struct{}{}
			stack = append(stack, descendantScope{node: child})
		}
		for len(stack) > 0 {
			item := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			cur := item.node
			px, py := containerWrittenAxes(graph, container, cur)
			nextPX := item.protectX || px
			nextPY := item.protectY || py
			if nextPX && nextPY {
				continue
			}
			if cur.IsContainer() {
				for _, desc := range graph.Containers[cur] {
					if desc == nil {
						continue
					}
					if desc.Hierarchy != nil {
						for _, edge := range desc.Edges {
							if _, seen := counted[edge]; seen {
								continue
							}
							if edge == nil || edge.From == nil || edge.To == nil || edge.From == edge.To {
								continue
							}
							if edge.From.TopLeft == nil || edge.To.TopLeft == nil {
								continue
							}
							if edge.From.Container != cur || edge.To.Container != cur {
								continue
							}
							if edge.From.Hierarchy != desc.Hierarchy || edge.To.Hierarchy != desc.Hierarchy {
								continue
							}
							counted[edge] = struct{}{}
							dc := edgeDirectionCounts(edge)
							if nextPX {
								dc.left, dc.right = 0, 0
							}
							if nextPY {
								dc.top, dc.bottom = 0, 0
							}
							counts.add(dc)
						}
					}
					if desc.IsContainer() || desc.IsClusterVessel() {
						if _, seen := visited[desc]; !seen {
							visited[desc] = struct{}{}
							stack = append(stack, descendantScope{node: desc, protectX: nextPX, protectY: nextPY})
						}
					}
				}
			}
			if cur.IsClusterVessel() {
				if cluster := graph.Clusters[cur]; cluster != nil {
					for _, member := range cluster.Nodes {
						if member == nil || (!member.IsContainer() && !member.IsClusterVessel()) {
							continue
						}
						if _, seen := visited[member]; !seen {
							visited[member] = struct{}{}
							stack = append(stack, descendantScope{node: member, protectX: nextPX, protectY: nextPY})
						}
					}
				}
			}
		}
	}
	// When every edge in the component is bidirectional or undirected (e.g.
	// a1 <-> b1), fall back to authored From -> To order so peer pairs orient
	// consistently instead of flipping randomly.
	if counts == (directionCounts{}) && undirectedCounts != (directionCounts{}) {
		counts = undirectedCounts
	}
	return counts, counted
}

func distinctEdgeDirections(ctx context.Context, edges map[*layoutgraph.Edge]struct{}) (directionCounts, error) {
	var counts directionCounts
	guard, err := limits.NewWorkGuard(ctx, "DistinctEdgeDirections", limits.MaxEngineEdges)
	if err != nil {
		return counts, err
	}
	seen := make(map[[2]*layoutgraph.Node]struct{})
	for edge := range edges {
		if err := guard.Step(); err != nil {
			return counts, err
		}
		from, to, directed := edge.DirectedEndpoints()
		if !directed {
			continue
		}
		if !edge.IsInvisible {
			pair := [2]*layoutgraph.Node{from, to}
			if _, exists := seen[pair]; exists {
				continue
			}
			seen[pair] = struct{}{}
		}
		counts.add(edgeDirectionCounts(edge))
	}
	return counts, guard.Finish()
}

func hasFixedDescendant(node *layoutgraph.Node) bool {
	if node.FixedTopLeft != nil {
		return true
	}
	if node.IsContainer() {
		for _, child := range node.Graph.Containers[node] {
			if hasFixedDescendant(child) {
				return true
			}
		}
	}
	if node.IsClusterVessel() {
		for _, child := range node.Graph.Clusters[node].Nodes {
			if hasFixedDescendant(child) {
				return true
			}
		}
	} else if sequence := node.Graph.Sequences[node]; sequence != nil {
		for _, child := range sequence.Nodes {
			if hasFixedDescendant(child) {
				return true
			}
		}
	}
	return false
}

// containerProtectedMirrorAxes reports which axes must not be mirrored inside a
// proper descendant container c (c != nil && c != rootContainer) because c
// carries an explicit author-declared direction, shape: hierarchy, or a
// sequence diagram (which always flows left-to-right). The keyword ranks c
// down when no direction is written, so mirroring that axis would turn its
// ranks over. Inferred hierarchies without an explicit direction are respected
// via containerEdgeDirections instead of frozen inside mirrorAxes, so outer
// mirrors never twist cross-container wires into crossings.
func containerProtectedMirrorAxes(graph *layoutgraph.Graph, rootContainer, c *layoutgraph.Node) (protectX, protectY bool) {
	protectX, protectY = containerWrittenAxes(graph, rootContainer, c)
	if c == nil || c == rootContainer || !graph.HasHierarchyKeyword(c) {
		return protectX, protectY
	}
	if ownDir, ok := graph.Directions[c]; !ok || ownDir == geo.NONE {
		protectY = true
	}
	return protectX, protectY
}

// containerWrittenAxes reports the axes that a direction or a sequence diagram
// written on c fixes, as containerProtectedMirrorAxes does without the
// keyword. The connections inside c do not vote on those axes when the scope
// around c turns (containerEdgeDirections). Those of a scope with the keyword
// and no direction still vote, as they did before the turn kept its axis:
// they run down, so they vote against turning that scope over. Without them
// a scope whose own connections have no arrows turns by their written order,
// and a turn across sends the shapes of a container with a label fixed outside
// one of its shapes past the container's other side, since that label stays
// on its side and the container's inside is moved back by its extent.
func containerWrittenAxes(graph *layoutgraph.Graph, rootContainer, c *layoutgraph.Node) (protectX, protectY bool) {
	if c == nil || c == rootContainer {
		return false, false
	}
	if graph.Sequences[c] != nil {
		protectX = true
	}
	if ownDir, ok := graph.Directions[c]; ok && ownDir != geo.NONE {
		if ownDir.IsHorizontal() {
			protectX = true
		} else {
			protectY = true
		}
	}
	return protectX, protectY
}

func mirrorAxes(ctx context.Context, graph *layoutgraph.Graph, mirrorX, mirrorY bool) error {
	return mirrorAxesInContainer(ctx, graph, nil, mirrorX, mirrorY)
}

func mirrorAxesInContainer(ctx context.Context, graph *layoutgraph.Graph, rootContainer *layoutgraph.Node, mirrorX, mirrorY bool) error {
	guard, err := limits.NewWorkGuard(ctx, "MirrorAxesReachability", limits.MaxEngineWorkUnits)
	if err != nil {
		return err
	}
	reachableContainers := make(map[*layoutgraph.Node]struct{})
	visited := make(map[*layoutgraph.Node]struct{})
	for _, node := range graph.Nodes {
		if _, seen := visited[node]; seen {
			continue
		}
		reachable, err := node.AllReachableNodesContext(true, true, false, nil, guard)
		if err != nil {
			return err
		}
		for _, current := range reachable {
			visited[current] = struct{}{}
			reachableContainers[current.EffectiveContainer()] = struct{}{}
		}
	}
	if err := guard.Finish(); err != nil {
		return err
	}

	type axisMask struct{ x, y bool }
	containerMirror := make(map[*layoutgraph.Node]axisMask, len(reachableContainers))
	for c := range reachableContainers {
		mx, my := mirrorX, mirrorY
		for cur, depth := c, 0; cur != nil && cur != rootContainer && depth < layoutgraph.MaxTopologyDepth; cur, depth = cur.EffectiveContainer(), depth+1 {
			if err := guard.Step(); err != nil {
				return err
			}
			px, py := containerProtectedMirrorAxes(graph, rootContainer, cur)
			if cur.Sequence != nil && cur.Sequence.IsActive() {
				px = true
			}
			if px {
				mx = false
			}
			if py {
				my = false
			}
			if !mx && !my {
				break
			}
		}
		containerMirror[c] = axisMask{x: mx, y: my}
	}

	originalPositions, err := snapshotNodePositionsContext(ctx, "MirrorAxes", graph.Nodes)
	if err != nil {
		return err
	}
	originalTreeOrientations := make(map[*layoutgraph.Tree]geo.Orientation)
	for _, snapshot := range originalPositions {
		if tree := graph.NodeToTree[snapshot.node]; tree != nil {
			originalTreeOrientations[tree] = tree.Orientation
		}
	}
	complete := false
	defer func() {
		if complete {
			return
		}
		restoreNodePositions(originalPositions)
		for tree, orientation := range originalTreeOrientations {
			tree.Orientation = orientation
		}
	}()

	mirrored := make(map[*layoutgraph.Node]struct{})
	var mutationErr error
	mirrorNode := func(node *layoutgraph.Node) {
		if mutationErr != nil {
			return
		}
		if err := guard.Step(); err != nil {
			mutationErr = err
			return
		}
		if _, seen := mirrored[node]; seen {
			return
		}
		if mask, reachable := containerMirror[node.EffectiveContainer()]; reachable {
			if node.Sequence != nil && node.Sequence.IsActive() {
				mask.x = false
			}
			mirrored[node] = struct{}{}
			if mask.x || mask.y {
				node.Mirror(mask.x, mask.y)
				if err := guard.Finish(); err != nil {
					mutationErr = err
					return
				}
				if tree := graph.NodeToTree[node]; tree != nil &&
					(mask.x && tree.Orientation.IsHorizontal() || mask.y && tree.Orientation.IsVertical()) {
					tree.Orientation = tree.Orientation.GetOpposite()
					if err := guard.Finish(); err != nil {
						mutationErr = err
						return
					}
				}
				if seq := graph.Sequences[node]; seq != nil && seq.IsActive() && node.TopLeft != nil {
					tl := node.TopLeft.Copy()
					for _, step := range seq.Nodes {
						if err := guard.Step(); err != nil {
							mutationErr = err
							return
						}
						if step == nil {
							continue
						}
						if step.TopLeft != nil {
							step.MoveAbsWithChildren(tl.X, tl.Y)
						} else {
							step.TopLeft = tl.Copy()
						}
						tl.X += layoutgraph.SequenceAdvance(step.Width)
					}
				}
			}
		}
		node.PositionContainerChildren(true)
		if err := guard.Finish(); err != nil {
			mutationErr = err
		}
	}
	for _, node := range graph.Nodes {
		if mutationErr != nil {
			break
		}
		if _, seen := mirrored[node]; !seen {
			node.WalkRDFS(mirrorNode)
		}
	}
	if mutationErr != nil {
		return mutationErr
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

// direct mirrors a placed subgraph toward its dominant edge direction when
// doing so preserves or improves the placement cost.
type directOptions struct {
	checkEdgeLength bool
	edgeAbductions  []*layoutgraph.EdgeAbduction
}

func direct(ctx context.Context, graph *layoutgraph.Graph, nodes layoutgraph.Nodes, container *layoutgraph.Node, options directOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(nodes) == 0 || nodes[0].Hierarchy != nil {
		return nil
	}
	for _, node := range nodes {
		if hasFixedDescendant(node) {
			return nil
		}
		if sequence := graph.Sequences[node]; sequence != nil && len(sequence.EdgeAbductions) > 0 {
			return nil
		}
		if node.Sequence != nil && len(node.Sequence.EdgeAbductions) > 0 {
			return nil
		}
	}
	direction := graph.Direction(container)
	trial, _ := ctx.Value(orientationTrialKey{}).(*OrientationTrial)
	counts, counted := containerEdgeDirections(graph, container, options.edgeAbductions)
	transforms := counts.transformsTo(direction)
	// A connected tree cannot contain parallel returns. An uncontested axis
	// gives the same vote whichever way the relationships are counted.
	if trial != nil && (trial.DistinctDirections || !trial.DirectionEligible) && direction != geo.NONE && len(counted) >= len(nodes) &&
		(direction.IsHorizontal() && counts.left > 0 && counts.right > 0 ||
			direction.IsVertical() && counts.top > 0 && counts.bottom > 0) {
		distinct, err := distinctEdgeDirections(ctx, counted)
		if err != nil {
			return err
		}
		alternative := distinct.transformsTo(direction)
		if direction.IsHorizontal() && alternative.mirrorX != transforms.mirrorX ||
			direction.IsVertical() && alternative.mirrorY != transforms.mirrorY {
			trial.DirectionEligible = true
			if trial.DistinctDirections {
				transforms = alternative
			}
		}
	}
	if !transforms.mirrorX && !transforms.mirrorY {
		return nil
	}
	hasNestedAnchors := false
	for _, node := range nodes {
		for _, e := range node.Edges {
			if e.HasNestedAnchor() {
				hasNestedAnchors = true
				break
			}
		}
		if hasNestedAnchors {
			break
		}
	}
	if !options.checkEdgeLength {
		if !hasNestedAnchors {
			return mirrorAxesInContainer(ctx, graph, container, transforms.mirrorX, transforms.mirrorY)
		}
		beforeCrossings, err := placementcost.GraphEdgeCrossings(ctx, graph)
		if err != nil {
			return err
		}
		originalPositions, err := snapshotNodePositionsContext(ctx, "Direct", graph.Nodes)
		if err != nil {
			return err
		}
		originalTreeOrientations := make(map[*layoutgraph.Tree]geo.Orientation)
		for _, snapshot := range originalPositions {
			if tree := graph.NodeToTree[snapshot.node]; tree != nil {
				originalTreeOrientations[tree] = tree.Orientation
			}
		}
		if err := mirrorAxesInContainer(ctx, graph, container, transforms.mirrorX, transforms.mirrorY); err != nil {
			return err
		}
		afterCrossings, err := placementcost.GraphEdgeCrossings(ctx, graph)
		if err != nil {
			restoreNodePositions(originalPositions)
			for tree, orientation := range originalTreeOrientations {
				tree.Orientation = orientation
			}
			return err
		}
		if afterCrossings > beforeCrossings {
			restoreNodePositions(originalPositions)
			for tree, orientation := range originalTreeOrientations {
				tree.Orientation = orientation
			}
		}
		return nil
	}
	currentLength, err := placementcost.EdgeLength(ctx, graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
	if err != nil {
		return err
	}
	var currentCrossings int64
	if hasNestedAnchors {
		currentCrossings, err = placementcost.GraphEdgeCrossings(ctx, graph)
		if err != nil {
			return err
		}
	}
	transaction, err := graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true})
	if err != nil {
		return err
	}
	defer transaction.Release()
	transaction.AddOp(func() error {
		return mirrorAxesInContainer(ctx, graph, container, transforms.mirrorX, transforms.mirrorY)
	})
	if err := transaction.Commit(ctx); err != nil {
		if layoutgraph.IsCandidateRejection(err) {
			return nil
		}
		return err
	}
	if hasNestedAnchors {
		newCrossings, err := placementcost.GraphEdgeCrossings(ctx, graph)
		if err != nil {
			transaction.Rollback()
			return err
		}
		if newCrossings > currentCrossings {
			transaction.Rollback()
			return nil
		}
	}
	newLength, err := placementcost.EdgeLength(ctx, graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
	if err != nil {
		transaction.Rollback()
		return err
	}
	if geo.PrecisionCompare(newLength, currentLength, geo.PRECISION) > 0 {
		transaction.Rollback()
	}
	return nil
}
