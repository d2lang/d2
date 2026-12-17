package layoutgraph

// EdgeAbduction represents the temporary transfer of an edge from a descendant
// container to the ancestor child so node placement can operate on containers.
type EdgeAbduction struct {
	Edge *Edge

	OriginallyFrom *Node
	OriginallyTo   *Node

	CurrentFrom *Node
	CurrentTo   *Node
}

// ClusterRDFSOrder returns cluster vessels in reverse depth-first container order.
func (g *Graph) ClusterRDFSOrder() []*Node {
	order := make([]*Node, 0, len(g.Clusters))

	dfsContainerOrder := append(g.containerRDFSOrder(nil), nil)
	for _, container := range dfsContainerOrder {
		for _, child := range g.Containers[container] {
			if child.isClusterVessel {
				order = append(order, child)
			}
		}
	}

	return order
}

// ClusterOrder returns cluster vessels in stable ID order.
func (g *Graph) ClusterOrder() []*Node {
	order := make([]*Node, 0, len(g.Clusters))
	for node := range g.Clusters {
		order = append(order, node)
	}
	sortNodesByID(order)
	return order
}

// TreeOrder returns tree sentinels in stable ID order.
func (g *Graph) TreeOrder() []*Node {
	order := make([]*Node, 0, len(g.Trees))
	for node := range g.Trees {
		order = append(order, node)
	}
	sortNodesByID(order)
	return order
}

// SequenceOrder returns sequence vessels in stable ID order.
func (g *Graph) SequenceOrder() []*Node {
	order := make([]*Node, 0, len(g.Sequences))
	for node := range g.Sequences {
		order = append(order, node)
	}
	sortNodesByID(order)
	return order
}

func (g *Graph) applyEdgeAbductions(edgeAbductions []*EdgeAbduction) {
	for _, edgeAbduction := range edgeAbductions {
		if edgeAbduction.OriginallyFrom != nil && edgeAbduction.CurrentFrom != nil && edgeAbduction.OriginallyFrom != edgeAbduction.CurrentFrom {
			edgeAbduction.Edge.reconnect(edgeAbduction.CurrentFrom, false)
		}
		if edgeAbduction.OriginallyTo != nil && edgeAbduction.CurrentTo != nil && edgeAbduction.OriginallyTo != edgeAbduction.CurrentTo {
			edgeAbduction.Edge.reconnect(edgeAbduction.CurrentTo, true)
		}
	}
}

func (g *Graph) restoreEdgeAbductions(edgeAbductions []*EdgeAbduction) []*EdgeAbduction {
	nodes := map[*Node]struct{}{}
	var queue []*Node
	queue = append(queue, g.Nodes...)
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		nodes[node] = struct{}{}
		if node.isContainer {
			queue = append(queue, g.Containers[node]...)
		}
		if s, is := g.Sequences[node]; is {
			queue = append(queue, s.Nodes...)
		}
		if node.isClusterVessel {
			queue = append(queue, g.Clusters[node].Nodes...)
		}
	}
	// Assign edges back to children
	var remainingAbductions []*EdgeAbduction
	for _, edgeAbduction := range edgeAbductions {
		_, existsFrom := nodes[edgeAbduction.OriginallyFrom]
		if edgeAbduction.OriginallyFrom == nil {
			_, existsFrom = nodes[edgeAbduction.CurrentFrom]
		}
		_, existsTo := nodes[edgeAbduction.OriginallyTo]
		if edgeAbduction.OriginallyTo == nil {
			_, existsTo = nodes[edgeAbduction.CurrentTo]
		}
		if !existsFrom || !existsTo {
			remainingAbductions = append(remainingAbductions, edgeAbduction)
			continue
		}
		if edgeAbduction.OriginallyFrom != nil {
			// If it is a cluster child, assign back to vessel
			if edgeAbduction.OriginallyFrom.Cluster != nil {
				edgeAbduction.OriginallyFrom = edgeAbduction.OriginallyFrom.Cluster.Vessel
			}
			// If it is a sequence child, assign back to vessel
			if edgeAbduction.OriginallyFrom.Sequence != nil {
				edgeAbduction.OriginallyFrom = edgeAbduction.OriginallyFrom.Sequence.Vessel
			}

			// If simple cluster abduction, edge didn't change
			if edgeAbduction.CurrentFrom != edgeAbduction.OriginallyFrom {
				edgeAbduction.Edge.reconnect(edgeAbduction.OriginallyFrom, false)
			}
		}
		if edgeAbduction.OriginallyTo != nil {
			if edgeAbduction.OriginallyTo.Cluster != nil {
				edgeAbduction.OriginallyTo = edgeAbduction.OriginallyTo.Cluster.Vessel
			}
			if edgeAbduction.OriginallyTo.Sequence != nil {
				edgeAbduction.OriginallyTo = edgeAbduction.OriginallyTo.Sequence.Vessel
			}
			if edgeAbduction.CurrentTo != edgeAbduction.OriginallyTo {
				edgeAbduction.Edge.reconnect(edgeAbduction.OriginallyTo, true)
			}
		}
	}
	return remainingAbductions
}

// DetachClusterVesselReferences rewrites any surviving cluster's EdgeAbduction
// CurrentFrom/CurrentTo pointing at one of deletedVessels back to the live edge
// endpoint. This prevents selective cluster removal from leaving dangling vessel
// pointers that fail layoutgraph.Clone or graphjson serialization.
func (g *Graph) DetachClusterVesselReferences(deletedVessels ...*Node) {
	if g == nil || len(deletedVessels) == 0 || len(g.Clusters) == 0 {
		return
	}
	deleted := make(map[*Node]struct{}, len(deletedVessels))
	for _, v := range deletedVessels {
		if v != nil {
			deleted[v] = struct{}{}
		}
	}
	if len(deleted) == 0 {
		return
	}
	for _, cluster := range g.Clusters {
		if cluster == nil {
			continue
		}
		for i, abd := range cluster.EdgeAbductions {
			if abd == nil || abd.Edge == nil {
				continue
			}
			_, replaceFrom := deleted[abd.CurrentFrom]
			_, replaceTo := deleted[abd.CurrentTo]
			if !replaceFrom && !replaceTo {
				continue
			}
			updated := *abd
			if replaceFrom {
				updated.CurrentFrom = abd.Edge.From
			}
			if replaceTo {
				updated.CurrentTo = abd.Edge.To
			}
			cluster.EdgeAbductions[i] = &updated
		}
	}
}

// Edge abduction turns this graph
// .               ┌───────────────────┐
// .               │                   │
// . ┌───┐         │   ┌──┐            │
// . │   ├─────────┼──►│  ├─────┐      │
// . └───┘         │   └──┘     │      │
// .               │            ▼      │
// .   ┌────┐      │          ┌───┐    │
// .   │    │ ◄────┼──────────┤   │    │
// .   └────┘      │          └───┘    │
// .               │                   │
// .               └───────────────────┘
// . into this
// .               ┌───────────────────┐
// .               │                   │
// . ┌───┐         │   ┌──┐            │
// . │   ├────────►│   │  ├─────┐      │
// . └───┘         │   └──┘     │      │
// .               │            ▼      │
// .   ┌────┐      │          ┌───┐    │
// .   │    │◄─────┤          │   │    │
// .   └────┘      │          └───┘    │
// .               │                   │
// .               └───────────────────┘
// to make node placement work on containers instead of moving around container children
// But we still store data on these edge reassignments so that
// 1. we can revert back after node placement
// 2. we can resolve the true location of nodes within containers for median and edge length calculations
func (fromGraph *Graph) abductEdges(container *Node, toGraph *Graph) []*EdgeAbduction {
	edgeAbductions := []*EdgeAbduction{}
	for _, vessel := range fromGraph.ClusterOrder() {
		edgeAbductions = append(edgeAbductions, fromGraph.Clusters[vessel].EdgeAbductions...)
	}
	for _, vessel := range fromGraph.SequenceOrder() {
		edgeAbductions = append(edgeAbductions, fromGraph.Sequences[vessel].EdgeAbductions...)
	}

	used := make([]bool, len(edgeAbductions))
	byEdge := make(map[*Edge][]int, len(edgeAbductions))
	var noEdgeIdx []int
	for i, ea := range edgeAbductions {
		if ea == nil {
			continue
		}
		if ea.Edge != nil {
			byEdge[ea.Edge] = append(byEdge[ea.Edge], i)
		} else {
			noEdgeIdx = append(noEdgeIdx, i)
		}
	}

	containerAbductions := []*EdgeAbduction{}
	// Find the edges which are connected to a descendant at one end and to a child at another end
	for _, edge := range fromGraph.Edges {
		fromAChild := false
		toAChild := false

		fromAChildDescendant := false
		toAChildDescendant := false

		var fromChildAncestor *Node
		var toChildAncestor *Node

		for _, child := range fromGraph.Containers[container] {
			if child == edge.From {
				fromAChild = true
			} else if edge.From.isDescendantOf(child) {
				fromAChildDescendant = true
				fromChildAncestor = child
			}
			if child == edge.To {
				toAChild = true
			} else if edge.To.isDescendantOf(child) {
				toAChildDescendant = true
				toChildAncestor = child
			}
		}

		if (fromAChild && (edge.From == toChildAncestor)) || (toAChild && (edge.To == fromChildAncestor)) {
			// This is an intra-container edge (points from a child into a descendant of child, or vice versa)
			// TODO (Mon Mar 28 21:06:30 2022) The ideal is perhaps having it prefer the outer borders, but that's a lot of work for a dubious use case
			// Do nothing special for now, just ignore the edge during placement and restore it at the end to avoid panics
			// Without this, both the inner node and container would consider each other for median placements
			// ┌──────────┐
			// │     ▲    │
			// │     │    │
			// │   ┌─┼─┐  │
			// │   └───┘  │
			// │          │
			// └──────────┘
			containerAbductions = append(containerAbductions, &EdgeAbduction{
				Edge:           edge,
				OriginallyTo:   edge.To,
				OriginallyFrom: edge.From,
			})
			edge.From.removeEdge(edge)
			edge.To.removeEdge(edge)
		} else if fromAChild && toAChild {
			toGraph.AddEdge(edge)
			var containerAbduction *EdgeAbduction
			matchSiblingAbduction := func(indices []int, checkEndpoints bool) {
				for _, i := range indices {
					if used[i] {
						continue
					}
					ea := edgeAbductions[i]
					if checkEndpoints && (ea.CurrentFrom != edge.From || ea.CurrentTo != edge.To) {
						continue
					}
					wantFrom := ea.OriginallyFrom != nil && (containerAbduction == nil || containerAbduction.OriginallyFrom == nil)
					wantTo := ea.OriginallyTo != nil && (containerAbduction == nil || containerAbduction.OriginallyTo == nil)
					if !wantFrom && !wantTo {
						continue
					}
					if containerAbduction == nil {
						containerAbduction = &EdgeAbduction{
							Edge:        edge,
							CurrentFrom: edge.From,
							CurrentTo:   edge.To,
						}
					}
					if wantFrom {
						containerAbduction.OriginallyFrom = ea.OriginallyFrom
					}
					if wantTo {
						containerAbduction.OriginallyTo = ea.OriginallyTo
					}
					used[i] = true
					if containerAbduction.OriginallyFrom != nil && containerAbduction.OriginallyTo != nil {
						return
					}
				}
			}
			matchSiblingAbduction(byEdge[edge], false)
			if containerAbduction == nil || containerAbduction.OriginallyFrom == nil || containerAbduction.OriginallyTo == nil {
				matchSiblingAbduction(noEdgeIdx, true)
			}
			if containerAbduction != nil {
				containerAbductions = append(containerAbductions, containerAbduction)
			}
		} else {
			// Else, if the edge is connected at one end to a child and another to a nested child, then temporarily reassign
			if fromAChildDescendant && toAChild {
				containerAbductions = append(containerAbductions, &EdgeAbduction{
					Edge:           edge,
					OriginallyFrom: edge.From,
					CurrentFrom:    fromChildAncestor,
					CurrentTo:      edge.To,
				})
				edge.reconnect(fromChildAncestor, false)
				toGraph.AddEdge(edge)
			} else if toAChildDescendant && fromAChild {
				containerAbductions = append(containerAbductions, &EdgeAbduction{
					Edge:         edge,
					OriginallyTo: edge.To,
					CurrentTo:    toChildAncestor,
					CurrentFrom:  edge.From,
				})
				edge.reconnect(toChildAncestor, true)
				toGraph.AddEdge(edge)
			} else if fromAChildDescendant && toAChildDescendant && (fromChildAncestor != toChildAncestor) {
				// Edge can also be from one child descendant to another
				// But if they are the same ancestor, then leave it be
				containerAbductions = append(containerAbductions, &EdgeAbduction{
					Edge:           edge,
					OriginallyTo:   edge.To,
					OriginallyFrom: edge.From,
					CurrentTo:      toChildAncestor,
					CurrentFrom:    fromChildAncestor,
				})
				edge.reconnect(fromChildAncestor, false)
				edge.reconnect(toChildAncestor, true)
				toGraph.AddEdge(edge)
			}
		}
	}

	// For every edge abduction, the current or original pointer at to or from can be a vessel.
	for _, containerAbduction := range containerAbductions {
		origFrom := containerAbduction.OriginallyFrom
		if origFrom == nil {
			origFrom = containerAbduction.CurrentFrom
		}
		origTo := containerAbduction.OriginallyTo
		if origTo == nil {
			origTo = containerAbduction.CurrentTo
		}
		fromResolved := false
		toResolved := false
		resolveFromIndices := func(indices []int, checkEndpoints bool) {
			for _, i := range indices {
				if used[i] {
					continue
				}
				ea := edgeAbductions[i]
				if checkEndpoints && (ea.CurrentFrom != origFrom || ea.CurrentTo != origTo) {
					continue
				}
				matched := false
				if ea.OriginallyFrom != nil && !fromResolved {
					containerAbduction.OriginallyFrom = ea.OriginallyFrom
					fromResolved = true
					matched = true
				}
				if ea.OriginallyTo != nil && !toResolved {
					containerAbduction.OriginallyTo = ea.OriginallyTo
					toResolved = true
					matched = true
				}
				if matched {
					used[i] = true
				}
				if fromResolved && toResolved {
					return
				}
			}
		}
		if containerAbduction.Edge != nil {
			resolveFromIndices(byEdge[containerAbduction.Edge], false)
		}
		if !fromResolved || !toResolved {
			resolveFromIndices(noEdgeIdx, true)
		}
	}

	return containerAbductions
}

// Keep one ancestry walk for the obstacle tests in routing and placement.
// Inlining the loop at every call site costs about 8 KiB on amd64.
//
//go:noinline
func (maybeDescendant *Node) isDescendantOf(maybeAncestor *Node) bool {
	// The former tail recursion as a loop: same steps, same answer.
	for current := maybeDescendant; ; {
		if maybeAncestor == current {
			return true
		}
		if current == nil {
			return false
		}
		if current.Container != nil {
			current = current.Container
		} else if current.Cluster != nil {
			current = current.Cluster.Vessel
		} else if current.Sequence != nil {
			current = current.Sequence.Vessel
		} else {
			// Covers the case of nil ancestor
			return maybeAncestor == nil
		}
	}
}

// routes is provided when graph is still undergoing edge routing and the edges don't have points locked in yet.
func (g *Graph) ComputeNodeSpacing() {
	for _, node := range g.Nodes {
		node.UpdateSpacing()
	}
}
