package placement

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type gapNormalizationOptions struct {
	axis      layoutAxis
	direction traversalDirection
	costTxn   *layoutgraph.Transaction
	// noops carries the no-op replay state across consecutive passes that use
	// the same transaction with nothing else changing the graph in between.
	// Nil starts a fresh one.
	noops *gapNoopReplay
}

type gapReductionOptions struct {
	axis                   layoutAxis
	direction              traversalDirection
	attemptRecoverSymmetry bool
	costTxn                *layoutgraph.Transaction
}

func gapNormalization(ctx context.Context, nodes layoutgraph.Nodes, txn *layoutgraph.Transaction, g *layoutgraph.Graph, options gapNormalizationOptions) (bool, error) {
	if !options.axis.valid() {
		return false, fmt.Errorf("TALA GapNormalization requires an axis")
	}
	if !options.direction.valid() {
		return false, fmt.Errorf("TALA GapNormalization requires a direction")
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "GapNormalizationTransactions")
	if err != nil {
		return false, err
	}
	// We gap reduce by order of most connected nodes to least connected
	// This should achieve the effect of bringing nodes into central areas of the diagram instead of isolated nodes dragging stuff to it
	sortedByConnections := make([]*layoutgraph.Node, len(nodes))
	copy(sortedByConnections, nodes)
	xsort.Func(sortedByConnections, func(a, b *layoutgraph.Node) int {
		if order := cmp.Compare(len(b.Edges), len(a.Edges)); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})

	changed := false
	noops := options.noops
	if noops == nil || (!noops.disabled && noops.guard != guard) {
		noops = &gapNoopReplay{guard: guard}
	}

	// whole trees can move towards other nodes but we don't want to move within trees
	for _, node := range sortedByConnections {
		if _, in := g.NodeToTree[node]; in {
			continue
		}
		if node.Hierarchy != nil {
			continue
		}
		reductionOptions := gapReductionOptions{
			axis:                   options.axis,
			direction:              options.direction,
			attemptRecoverSymmetry: true,
			costTxn:                options.costTxn,
		}
		// reduceGapToNeighbors starts with this prelude; when it finds no
		// connected node ahead the operation changes nothing (see gapNoopReplay).
		_, _, nearestAhead, preludeErr := gapReductionPrelude(ctx, node, reductionOptions)
		preludeNoop := preludeErr == nil && nearestAhead == nil
		if preludeNoop && noops.replayable() {
			if err := noops.replay(); err != nil {
				return changed, err
			}
			changed = true
			continue
		}
		noops.begin(g)
		// The trial ends before the outer transaction commits or
		// refreshes its snapshot.
		candidateTxn, err := txn.BorrowGeometryContext()
		if err != nil {
			return changed, err
		}
		// The operation runs here rather than as the outer transaction's
		// operation: Commit would run it first thing (after charging one step for
		// it) and then validate whatever it left, which the Commit below does
		// with an operation that changes nothing, charging that same step. A
		// failed operation is committed as an operation returning its error, so
		// Commit charges the step, rolls back and returns the same error.
		if preludeNoop {
			candidateTxn.Release()
		} else {
			_, _, operationErr := reduceGapToNeighbors(ctx, node, candidateTxn, reductionOptions)
			// The clone is not used again: its own states go back to the graph.
			candidateTxn.Release()
			if operationErr != nil {
				txn.AddOp(func() error { return operationErr })
				if err := txn.Commit(ctx); !layoutgraph.IsCandidateRejection(err) {
					return changed, err
				}
				txn.Clear()
				noops.reset()
				continue
			}
		}
		operationUnchanged := preludeNoop || noops.unchangedSinceBegin(g)
		if operationUnchanged && noops.replayable() {
			if err := noops.replay(); err != nil {
				return changed, err
			}
			changed = true
			continue
		}
		usedBefore := guard.Used()
		txn.AddOp(func() error { return nil })
		accepted := false
		if err := txn.Commit(ctx); err != nil {
			if !layoutgraph.IsCandidateRejection(err) {
				return changed, err
			}
		} else {
			if err := txn.UpdateState(); err != nil {
				return changed, err
			}
			changed = true
			accepted = true
		}
		txn.Clear()
		noops.finish(g, operationUnchanged && accepted, guard.Used()-usedBefore)
	}

	return changed, nil
}

// Assumes ahead is ahead of behind when forwards is true
func isBetween(node *layoutgraph.Node, behind, ahead *layoutgraph.Node, isHorizontal, forwards bool) bool {
	delta := float64(behind.DeltaTo(node, behind.TopLeft))
	if isHorizontal {
		// . ┌──────┐
		// . │ node │     false
		// . └──────┘   ─┬──────
		// .             │ delta
		// . ┌────────┐  ┴      ┌───────┐
		// . │ behind │         │ ahead │
		// . └────────┘         └───────┘
		if (node.TopLeft.Y + node.Height) < behind.TopLeft.Y-delta {
			return false
		}
		// . ┌────────┐         ┌───────┐
		// . │ behind │         │ ahead │
		// . └────────┘  ┬      └───────┘
		// .             │ delta
		// . ┌──────┐   ─┴───────
		// . │ node │     false
		// . └──────┘
		if node.TopLeft.Y > behind.TopLeft.Y+behind.Height+delta {
			return false
		}

		if !forwards {
			behind, ahead = ahead, behind
		}
		// ┌──────┐    ┌────────┐         ┌───────┐
		// │ node │    │ behind │         │ ahead │
		// └──────┘    └────────┘         └───────┘
		// n is behind behind
		if node.TopLeft.X+node.Width < behind.TopLeft.X+behind.Width {
			return false
		}
		// ┌────────┐         ┌───────┐     ┌──────┐
		// │ behind │         │ ahead │     │ node │
		// └────────┘         └───────┘     └──────┘
		// n is ahead of ahead
		if node.TopLeft.X > ahead.TopLeft.X {
			return false
		}
	} else {
		if (node.TopLeft.X + node.Width) < behind.TopLeft.X-delta {
			return false
		}
		if node.TopLeft.X > behind.TopLeft.X+behind.Width+delta {
			return false
		}

		if !forwards {
			behind, ahead = ahead, behind
		}
		if node.TopLeft.Y+node.Height < behind.TopLeft.Y+behind.Height {
			return false
		}
		if node.TopLeft.Y > ahead.TopLeft.Y {
			return false
		}
	}
	return true
}

// Assumes otherNode is ahead of node when forwards is true
func nearestBetween(nodes layoutgraph.Nodes, behind, ahead, inContainer *layoutgraph.Node, isHorizontal, forwards bool) *layoutgraph.Node {
	var nearest *layoutgraph.Node
	for _, n := range nodes {
		if n == behind || n == ahead {
			continue
		}
		if n.OwningContainer() != inContainer {
			continue
		}
		if !isBetween(n, behind, ahead, isHorizontal, forwards) {
			continue
		}
		if nearest == nil {
			nearest = n
			continue
		}
		if isHorizontal {
			if forwards {
				if n.TopLeft.X < nearest.TopLeft.X {
					nearest = n
				}
			} else {
				if (n.TopLeft.X + n.Width) > (nearest.TopLeft.X + nearest.Width) {
					nearest = n
				}
			}
		} else {
			if forwards {
				if n.TopLeft.Y < nearest.TopLeft.Y {
					nearest = n
				}
			} else {
				if (n.TopLeft.Y + n.Height) > (nearest.TopLeft.Y + nearest.Height) {
					nearest = n
				}
			}
		}
	}

	return nearest
}

// nearestBetweenConnected is nearestBetween(ahead.ConnectedNodes(excluded,
// graph), behind, ahead, inContainer, isHorizontal, forwards). nearestBetween
// keeps the first node, in list order, whose key no later node beats, so when
// exactly one candidate has the best key and no key is NaN the list order is
// irrelevant, and ConnectedNodeSet (the same set, cheaper, unordered) gives
// the same node. Otherwise the ordered list decides as before.
// Return the complete set too. The caller can move it as a unit unless a
// fixed node must stop the traversal.
func nearestBetweenConnected(ahead *layoutgraph.Node, excluded []*layoutgraph.Node, graph *layoutgraph.Graph, behind, inContainer *layoutgraph.Node, isHorizontal, forwards bool) (*layoutgraph.Node, []*layoutgraph.Node) {
	var best *layoutgraph.Node
	var bestKey float64
	unique := true
	connected := ahead.ConnectedNodeSet(excluded, graph)
	for _, n := range connected {
		if n == behind || n == ahead {
			continue
		}
		if n.OwningContainer() != inContainer {
			continue
		}
		if !isBetween(n, behind, ahead, isHorizontal, forwards) {
			continue
		}
		var key float64
		if isHorizontal {
			if forwards {
				key = n.TopLeft.X
			} else {
				key = n.TopLeft.X + n.Width
			}
		} else {
			if forwards {
				key = n.TopLeft.Y
			} else {
				key = n.TopLeft.Y + n.Height
			}
		}
		if math.IsNaN(key) {
			unique = false
			break
		}
		// forwards keeps the least key, backwards the greatest.
		if best == nil || (forwards && key < bestKey) || (!forwards && key > bestKey) {
			best, bestKey, unique = n, key, true
		} else if key == bestKey {
			unique = false
		}
	}
	if unique {
		return best, connected
	}
	return nearestBetween(layoutgraph.Nodes(ahead.ConnectedNodes(excluded, graph)), behind, ahead, inContainer, isHorizontal, forwards), connected
}

func nearestConnectedAhead(node *layoutgraph.Node, isHorizontal, forwards bool) *layoutgraph.Node {
	var nearest *layoutgraph.Node

	for _, e := range node.Edges {
		adj := node.Adjacent(e)
		if isHorizontal {
			if forwards {
				// if adj's left is behind node's right its not ahead
				if adj.TopLeft.X < (node.TopLeft.X + node.Width) {
					continue
				}
				if nearest == nil || adj.TopLeft.X < nearest.TopLeft.X {
					nearest = adj
				}
			} else {
				// if adj's right is ahead of node's left its not behind
				if (adj.TopLeft.X + adj.Width) > node.TopLeft.X {
					continue
				}
				if nearest == nil || (adj.TopLeft.X+adj.Width > nearest.TopLeft.X+nearest.Width) {
					nearest = adj
				}
			}
		} else {
			if forwards {
				if adj.TopLeft.Y < (node.TopLeft.Y + node.Height) {
					continue
				}
				if nearest == nil || adj.TopLeft.Y < nearest.TopLeft.Y {
					nearest = adj
				}
			} else {
				if adj.TopLeft.Y+adj.Height > node.TopLeft.Y {
					continue
				}
				if nearest == nil || (adj.TopLeft.Y+adj.Height) > (nearest.TopLeft.Y+nearest.Height) {
					nearest = adj
				}
			}
		}
	}

	return nearest
}

// gapReductionPrelude is the part of reduceGapToNeighbors before its first
// possible mutation of node geometry. It returns the connected node ahead that
// reduceGapToNeighbors would pull; when that is nil, reduceGapToNeighbors
// returns (false, 0, nil) having done exactly this and nothing more.
func gapReductionPrelude(ctx context.Context, node *layoutgraph.Node, options gapReductionOptions) (isHorizontal, forwards bool, nearestAhead *layoutgraph.Node, err error) {
	if err := ctx.Err(); err != nil {
		return false, false, nil, err
	}
	if !options.axis.valid() {
		return false, false, nil, fmt.Errorf("TALA gap reduction requires an axis")
	}
	if !options.direction.valid() {
		return false, false, nil, fmt.Errorf("TALA gap reduction requires a direction")
	}
	isHorizontal = options.axis.isHorizontal()
	forwards = options.direction.isForward()
	// Needed for calculating partial symmetry
	if node.Graph.CellSize == 0 {
		node.Graph.ComputeCellSize()
	}
	return isHorizontal, forwards, nearestConnectedAhead(node, isHorizontal, forwards), nil
}

// reduceGapToNeighbors attempts to reduce the gap between this node and its neighbors in front of it
// returns true if reduced, false if no changes. If true, also returns the reduced global edge length
//
// Imagine a scenario like this
// . ┌────┐
// . │ A  │
// . │    ├───┐
// . └───┬┘   │
// .     │  ┌─▼┐
// .     │  │B │
// .     │  └──┘
// .     │
// .     │
// .     │
// .     │
// .     │
// .     │
// .   ┌─▼───┐
// .   │     │
// .   │ C   │
// .   └─────┘
// IF C IS PULLING NEIGHBORS --------------
//
// C's nearest ahead is A, but it won't be able to move A + B down since it'll error
// Nonetheless, there's still a large gap, and the optimal place is to consider B to be its nearest ahead
// So we don't really want nearest ahead, we want the node connected to nearest ahead closest to C
//
// IF A IS PULLING NEIGHBORS --------------
//
// A's nearest ahead is C, but it won't be able to move to A
// So we sweep, get node B, and consider the gap between C and B as the amount it should try to close
func reduceGapToNeighbors(ctx context.Context, node *layoutgraph.Node, txn *layoutgraph.Transaction, options gapReductionOptions) (bool, float64, error) {
	isHorizontal, forwards, nearestAhead, err := gapReductionPrelude(ctx, node, options)
	if err != nil {
		return false, 0, err
	}
	attemptRecoverSymmetry := options.attemptRecoverSymmetry
	if nearestAhead == nil {
		return false, 0, nil
	}
	// if nearest ahead is fixed or is within a fixed node, we can't pull it closer
	for c := nearestAhead.Container; c != nil; c = c.Container {
		if c.FixedTopLeft != nil {
			return false, 0, nil
		}
	}
	excluded := []*layoutgraph.Node{node}
	if node.HerdAssignment != nil {
		// when normalizing the gap from `4` to `1`, it selects `c1`, `2`, `3`, `5`, `6`
		// as connected nodes, however, `5` and `6` shouldn't be considered because
		// when moving the connected nodes towards `4` it will break the herd alignment
		// ┌─────────────────────────────────────────────────────────────────┐
		// │    ┌─────────────┐        ┌─────────────┐     ┌─────────────┐   │
		// │    │             │        │             │     │             │   │
		// │    │             │        │             │     │             │   │
		// │    │     1       │   c1   │     2       │     │      3      │   │
		// │    │             │        │             │     │             │   │
		// │    │             │        │             │     │             │   │
		// │    └─────┬───────┘        └──────┬──────┘     └──────┬──────┘   │
		// └──────────┼───────────────────────┼───────────────────┼──────────┘
		//            │                       │                   │
		//            │                       │                   │
		//  ┌─────────┼───────────────────────┼───────────────────┼──────────┐
		//  │    ┌────▼────────┐        ┌─────▼───────┐     ┌─────▼───────┐  │
		//  │    │             │        │             │     │             │  │
		//  │    │             │        │             │     │             │  │
		//  │    │     4       │   c2   │     5       │     │     6       │  │
		//  │    │             │        │             │     │             │  │
		//  │    │             │        │             │     │             │  │
		//  │    └─────────────┘        └─────────────┘     └─────────────┘  │
		//  └────────────────────────────────────────────────────────────────┘
		for _, sibling := range node.Graph.Containers[node.Container] {
			if sibling == node || sibling.HerdAssignment == nil || nearestAhead.IsDescendantOf(sibling) {
				continue
			}
			if sibling.HerdAssignment.Orientation == node.HerdAssignment.Orientation {
				excluded = append(excluded, sibling)
			}
		}
	}

	sharedContainer := node.NearestSharedAncestor(nearestAhead)
	nearestBetween, connectedNodes := nearestBetweenConnected(nearestAhead, excluded, node.Graph, node,
		sharedContainer,
		isHorizontal,
		forwards,
	)

	// Fixed nodes can still be the nearest obstacle, so exclude them only
	// when computing which nodes may move.
	if fixed := node.Graph.FixedNodes(); len(fixed) > 0 {
		connectedNodes = nearestAhead.ConnectedNodeSet(append(excluded, fixed...), node.Graph)
	}

	if nearestBetween != nil {
		nearestAhead = nearestBetween
	}

	if options.costTxn != nil {
		if err := options.costTxn.CapturePlacementCosts("GapNormalizationTransactions"); err != nil {
			return false, 0, err
		}
	}
	oldEdgeLength, err := placementcost.EdgeLength(ctx, node.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: false})
	if err != nil {
		return false, 0, err
	}
	newEdgeLength := oldEdgeLength

	nodesInBetween := []*layoutgraph.Node{}
	for _, n := range node.Graph.Nodes {
		if n == node || n == nearestAhead {
			continue
		}
		isAConnectedNode := slices.Contains(connectedNodes, n)
		if isAConnectedNode {
			continue
		}
		if forwards {
			if n.IsBlocked(node, nearestAhead, true, isHorizontal) {
				nodesInBetween = append(nodesInBetween, n)
			}
		} else {
			if n.IsBlocked(nearestAhead, node, true, isHorizontal) {
				nodesInBetween = append(nodesInBetween, n)
			}
		}
	}

	var backwardTxn *layoutgraph.Transaction
	defer func() {
		if backwardTxn != nil {
			backwardTxn.Release()
		}
	}()
	leafContainer := leafOnlyExternalContainer(node, nearestAhead)
	// We try pulling the nearest ahead to any nodes in between
	for _, candidateNode := range append([]*layoutgraph.Node{node}, nodesInBetween...) {
		// if nearest ahead is less nested, we only want move it to the candidate's ancestor in the same container
		// Note: we should always reach nearestAhead's Container, since it should be the outermost connected node
		for candidateNode.OwningContainer() != nearestAhead.OwningContainer() {
			candidateNode = candidateNode.OwningContainer()
			if candidateNode == nil {
				break
			}
		}
		if candidateNode == nil {
			continue
		}
		var gapSize float64
		if isHorizontal {
			if forwards {
				gapSize = nearestAhead.TopLeft.X - (candidateNode.TopLeft.X + candidateNode.Width)
			} else {
				gapSize = candidateNode.TopLeft.X - (nearestAhead.TopLeft.X + nearestAhead.Width)
			}
		} else {
			if forwards {
				gapSize = nearestAhead.TopLeft.Y - (candidateNode.TopLeft.Y + candidateNode.Height)
			} else {
				gapSize = candidateNode.TopLeft.Y - (nearestAhead.TopLeft.Y + nearestAhead.Height)
			}
		}

		if gapSize <= largeGapThreshold*node.Graph.CellSize {
			continue
		}

		// The fixed target is the only one unless this layout is a tight-gap
		// trial. There the pair lands on the smallest gap it is allowed: a
		// pair that may not sit that close (a table, say) falls back to the
		// next rung.
		targets := gapTargets(ctx, node.Graph, candidateNode, nearestAhead, connectedNodes, gapSize, isHorizontal)
		settled := false
		for rung, target := range targets {
			delta := target - gapSize
			if !forwards {
				delta = -delta
			}
			if delta == 0 {
				continue
			}

			var candidateEdgeLength float64
			if txn == nil {
				var transactionErr error
				txn, transactionErr = node.Graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: true})
				if transactionErr != nil {
					return false, newEdgeLength, transactionErr
				}
			} else {
				txn.Clear()
				if err := txn.UpdateState(); err != nil {
					return false, newEdgeLength, err
				}
			}
			beforeSpan, checkLeafTear := containerChildSpan(node.Graph, leafContainer, isHorizontal)
			txn.AddOp(func() error {
				for _, n := range connectedNodes {
					if isHorizontal {
						n.Translate(delta, 0)
					} else {
						n.Translate(0, delta)
					}
				}
				node.Graph.SyncClusters()
				node.Graph.SyncSequences()
				if checkLeafTear {
					if afterSpan, ok := containerChildSpan(node.Graph, leafContainer, isHorizontal); ok && afterSpan > beforeSpan+maxLeafContainerGapGrowth {
						return layoutgraph.ErrInvalidCandidate
					}
				}
				var err error
				candidateEdgeLength, err = placementcost.EdgeLength(ctx, node.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: false})
				if err != nil {
					return err
				}

				// Before we commit to anything, we try to "recover symmetry" by running gap reduction on the opposite side
				// E.g. if running on b, c might be brought closer and lose symmetry. But bringing a closer recovers that symmetry
				// ┌───────────────────────────────────────────────────┐
				// │                                                   │
				// │  ┌──┐                 ┌──┐                  ┌──┐  │
				// │  │a │---------------->│b │<-----------------│c │  │
				// │  └──┘                 └┬─┘                  └──┘  │
				// │                        │                          │
				// │                        │                          │
				// │                        │                          │
				// │                       ┌┴─┐                        │
				// │                       │d │                        │
				// │                       └──┘                        │
				// │                                                   │
				// └───────────────────────────────────────────────────┘
				// There are 3 scenarios:
				// 1. The gap reduction without backwards run is best
				// 2. The gap reduction plus backwards run is best
				// 3. No gap reduction is best
				// There is a fourth, which is that gap reduction backwards is best, but that's checked in outer
				if attemptRecoverSymmetry {
					if backwardTxn == nil {
						var cloneErr error
						backwardTxn, cloneErr = txn.BorrowGeometryContext()
						if cloneErr != nil {
							return cloneErr
						}
					}
					// Detach from the current forward snapshot before
					// trying the reverse move.
					backwardTxn.Clear()
					if err := backwardTxn.UpdateState(); err != nil {
						return err
					}
					mirroredTxn, cloneErr := backwardTxn.BorrowGeometryContext()
					if cloneErr != nil {
						return cloneErr
					}
					defer mirroredTxn.Release()
					backwardTxn.AddOp(func() error {
						moved, mirroredEdgeLength, err := reduceGapToNeighbors(ctx, node, mirroredTxn, gapReductionOptions{
							axis:      options.axis,
							direction: options.direction.opposite(),
							costTxn:   options.costTxn,
						})
						if err != nil {
							return err
						}

						if moved && (mirroredEdgeLength < candidateEdgeLength && mirroredEdgeLength < oldEdgeLength) {
							return nil
						}
						return layoutgraph.ErrNonImprovingCandidate
					})
					if err := backwardTxn.Commit(ctx); err != nil {
						if !layoutgraph.IsCandidateRejection(err) {
							return err
						}
					} else {
						if checkLeafTear {
							if afterSpan, ok := containerChildSpan(node.Graph, leafContainer, isHorizontal); ok && afterSpan > beforeSpan+maxLeafContainerGapGrowth {
								return layoutgraph.ErrInvalidCandidate
							}
						}
						// If the backward commit was successful, it means it was optimal
						return nil
					}
				}

				if candidateEdgeLength >= oldEdgeLength {
					return layoutgraph.ErrNonImprovingCandidate
				}

				return nil
			})
			if err := txn.Commit(ctx); err != nil {
				txn.Clear()
				// Continue searching after an invalid candidate. A non-improving
				// candidate cannot get better by searching farther forward, but a
				// wider rung still can.
				if errors.Is(err, layoutgraph.ErrNonImprovingCandidate) {
					if rung == len(targets)-1 {
						settled = true
						break
					}
					continue
				}
				if !errors.Is(err, layoutgraph.ErrInvalidCandidate) {
					return false, newEdgeLength, err
				}
			} else {
				newEdgeLength = candidateEdgeLength
				txn.Clear()
				if err := txn.UpdateState(); err != nil {
					return false, newEdgeLength, err
				}
				settled = true
				break
			}
		}
		if settled {
			break
		}
	}

	// try moving non-fixed node to the side of its container

	if node.Container != nil && node.Container != nearestAhead.Container && node.FixedTopLeft == nil {
		stopContainer := node.NearestSharedAncestor(nearestAhead)
		for node.OwningContainer() != nearestAhead.OwningContainer() {
			if node.OwningContainer() == stopContainer {
				otherAnc := nearestAhead
				for depth := 0; otherAnc != nil && otherAnc.OwningContainer() != stopContainer && depth < layoutgraph.MaxTopologyDepth; depth++ {
					otherAnc = otherAnc.OwningContainer()
				}
				if otherAnc != nil && otherAnc != node && node.TopLeft != nil && otherAnc.TopLeft != nil {
					perpX, perpY := node.OrthogonalDistanceTo(otherAnc)
					perpGap := perpX
					if isHorizontal {
						perpGap = perpY
					}
					if perpGap > 0 && perpGap < float64(layoutgraph.ConnectedNodeGap) {
						break
					}
				}
			}
			innerBox := node.Container.InnerBox()

			var gapSize float64
			if isHorizontal {
				if forwards {
					gapSize = innerBox.TopLeft.X + innerBox.Width - (node.TopLeft.X + node.Width)
				} else {
					gapSize = node.TopLeft.X - innerBox.TopLeft.X
				}
			} else {
				if forwards {
					gapSize = innerBox.TopLeft.Y + innerBox.Height - (node.TopLeft.Y + node.Height)
				} else {
					gapSize = node.TopLeft.Y - innerBox.TopLeft.Y
				}
			}

			padding := node.Graph.ContainerPadding(node.Container, true)
			delta := gapSize
			if isHorizontal {
				if forwards {
					delta -= padding.Right()
				} else {
					delta -= padding.Left()
				}
			} else {
				if forwards {
					delta -= padding.Bottom()
				} else {
					delta -= padding.Top()
				}
			}
			if !forwards {
				delta = -delta
			}
			if gapSize > largeGapThreshold*node.Graph.CellSize && delta != 0 {
				if txn == nil {
					var transactionErr error
					txn, transactionErr = node.Graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: true})
					if transactionErr != nil {
						return false, newEdgeLength, transactionErr
					}
				} else {
					txn.Clear()
					if err := txn.UpdateState(); err != nil {
						return false, newEdgeLength, err
					}
				}
				txn.AddOp(func() error {
					if isHorizontal {
						node.MoveWithChildren(delta, 0)
					} else {
						node.MoveWithChildren(0, delta)
					}
					return nil
				})
				rolledBack := false
				if err := txn.Commit(ctx); err != nil {
					if !layoutgraph.IsCandidateRejection(err) {
						return false, newEdgeLength, err
					}
					rolledBack = true
				} else {
					movedEdgeLength, err := placementcost.EdgeLength(ctx, node.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: false})
					if err != nil {
						txn.Rollback()
						return false, newEdgeLength, err
					}

					if geo.PrecisionCompare(movedEdgeLength, newEdgeLength, geo.PRECISION) >= 0 {
						txn.Rollback()
						rolledBack = true

					} else {
						newEdgeLength = movedEdgeLength
					}
				}
				if rolledBack {
					txn.Clear()
					// Alright so if moving to the side of the container obstructs something, you can move PADDING away from the next thing in that axis
					// E.g. can't move A all the way to the side, but can move close to B whereby it's still reducing distance
					//
					// ┌───────────────────────────────────────────────┐
					// │                                               │
					// │                                               │
					// │     ┌─────┬───────────────────────────────────┼────────────►
					// │     │     │                                   │
					// │     │ A   │                    ┌──────────────┼──────────►
					// │     │     │                    │              │
					// │     └─────┘                  ┌─┴───┐          │
					// │                              │     │          │
					// │                              │ B   │          │
					// │                              │     │          │
					// │                              └─────┘          │
					// │                                               │
					// │                                               │
					// │                                               │
					// └───────────────────────────────────────────────┘
					//
					leastDistance := math.Inf(1)
					for _, otherNode := range node.Graph.Containers[node.OwningContainer()] {
						if node == otherNode {
							continue
						}
						if isHorizontal {
							if forwards {
								x := otherNode.TopLeft.X - placementcost.IdealGapSize
								if x > node.TopLeft.X+node.Width {
									if x-(node.TopLeft.X+node.Width) < leastDistance {
										leastDistance = x - (node.TopLeft.X + node.Width)
									}
								}
							} else {
								x := otherNode.TopLeft.X + otherNode.Width + placementcost.IdealGapSize
								if x < node.TopLeft.X {
									if node.TopLeft.X-x < leastDistance {
										leastDistance = node.TopLeft.X - x
									}
								}
							}
						} else {
							if forwards {
								y := otherNode.TopLeft.Y - placementcost.IdealGapSize
								if y > node.TopLeft.Y+node.Height {
									if y-(node.TopLeft.Y+node.Height) < leastDistance {
										leastDistance = y - (node.TopLeft.Y + node.Height)
									}
								}
							} else {
								y := otherNode.TopLeft.Y + otherNode.Height + placementcost.IdealGapSize
								if y < node.TopLeft.Y {
									if node.TopLeft.Y-y < leastDistance {
										leastDistance = node.TopLeft.Y - y
									}
								}
							}
						}
					}
					if !math.IsInf(leastDistance, 1) {
						delta = leastDistance
						if !forwards {
							delta = -delta
						}
						txn.AddOp(func() error {
							if isHorizontal {
								node.MoveWithChildren(delta, 0)
							} else {
								node.MoveWithChildren(0, delta)
							}
							return nil
						})
						if err := txn.Commit(ctx); err != nil {
							if !layoutgraph.IsCandidateRejection(err) {
								return false, newEdgeLength, err
							}
						} else {
							movedEdgeLength, err := placementcost.EdgeLength(ctx, node.Graph, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: false})
							if err != nil {
								txn.Rollback()
								return false, newEdgeLength, err
							}
							if geo.PrecisionCompare(movedEdgeLength, newEdgeLength, geo.PRECISION) >= 0 {
								txn.Rollback()
							} else {
								newEdgeLength = movedEdgeLength
								txn.Clear()
								if err := txn.UpdateState(); err != nil {
									return false, newEdgeLength, err
								}
							}
						}
					}
				}
			}
			node = node.OwningContainer()
			if node.Container == nil {
				break
			}
		}
	}
	return newEdgeLength != oldEdgeLength, newEdgeLength, nil
}

type tightGapsKey struct{}

// WithTightGaps marks a layout as a tight-gap trial: gap normalization may
// then leave a pair closer than placementcost.IdealGapSize. The coordinator
// lays the selected seed out this way once and keeps the drawing only when
// the completed-layout score prefers it.
func WithTightGaps(ctx context.Context) context.Context {
	return context.WithValue(ctx, tightGapsKey{}, true)
}

// TightGapProbe records whether tight gap normalization could offer a different
// target anywhere in an ordinary seed attempt. Each attempt owns its probe.
type TightGapProbe struct {
	CanDiffer bool
}

// WithTightGapProbe observes an ordinary placement without changing its targets.
func WithTightGapProbe(ctx context.Context, probe *TightGapProbe) context.Context {
	if ctx.Value(tightGapsKey{}) == true {
		probe.CanDiffer = true
		return ctx
	}
	return context.WithValue(ctx, tightGapsKey{}, probe)
}

// smallestIdealGap is the first gap a tight-gap trial tries between a pair,
// and gapRungStep the step from there up to placementcost.IdealGapSize.
const (
	smallestIdealGap          = float64(layoutgraph.ConnectedNodeGap)
	gapRungStep               = 20
	maxLeafContainerGapGrowth = 2 * placementcost.IdealGapSize
)

// leafOnlyExternalContainer returns node's direct container when nearestAhead
// lies outside it and the container holds no nested containers. Pulling an
// outside connected set across an external cycle must not tear siblings inside
// such a container far apart.
func leafOnlyExternalContainer(node, nearestAhead *layoutgraph.Node) *layoutgraph.Node {
	c := node.OwningContainer()
	if c == nil || nearestAhead == nil || nearestAhead.IsDescendantOf(c) {
		return nil
	}
	children := node.Graph.Containers[c]
	if len(children) < 2 {
		return nil
	}
	for _, ch := range children {
		if ch.IsContainer() || len(node.Graph.Containers[ch]) > 0 {
			return nil
		}
		if cl := node.Graph.Clusters[ch]; cl != nil {
			for _, m := range cl.Nodes {
				if m.IsContainer() || len(node.Graph.Containers[m]) > 0 {
					return nil
				}
			}
		}
	}
	return c
}

func containerChildSpan(g *layoutgraph.Graph, container *layoutgraph.Node, isHorizontal bool) (float64, bool) {
	if container == nil {
		return 0, false
	}
	minCoord, maxCoord := math.Inf(1), math.Inf(-1)
	for _, ch := range g.Containers[container] {
		if ch.TopLeft == nil {
			continue
		}
		if isHorizontal {
			minCoord = math.Min(minCoord, ch.TopLeft.X)
			maxCoord = math.Max(maxCoord, ch.TopLeft.X+ch.Width)
		} else {
			minCoord = math.Min(minCoord, ch.TopLeft.Y)
			maxCoord = math.Max(maxCoord, ch.TopLeft.Y+ch.Height)
		}
	}
	if math.IsInf(minCoord, 1) || math.IsInf(maxCoord, -1) {
		return 0, false
	}
	return maxCoord - minCoord, true
}

// gapTargets lists the gaps gap normalization tries between a and b, smallest
// first and ending with the fixed target. moved is the set that would be
// translated to close the gap. Outside a tight-gap trial the fixed target is
// the only one.
//
// Inside a trial it is still the only one where a smaller gap is not safe to
// ask for:
//   - the move would separate nodes that are lined up (see splitsRow);
//   - the graph holds something the minimum-gap rule does not model (see
//     keepsFixedGap);
//   - a direction is written and the gap is not wider than the fixed target:
//     the ranks of a layered candidate are spaced on purpose, and the directed
//     pass weighs that candidate against the default drawing as it is.
//
// A pair joined by a labelled connection keeps the fixed target too (see
// crossingLabelRoom).
func gapTargets(ctx context.Context, g *layoutgraph.Graph, a, b *layoutgraph.Node, moved []*layoutgraph.Node, gapSize float64, isHorizontal bool) []float64 {
	fixed := []float64{placementcost.IdealGapSize}
	mode := ctx.Value(tightGapsKey{})
	probe, _ := mode.(*TightGapProbe)
	if (mode != true && (probe == nil || probe.CanDiffer)) || gapSize <= smallestIdealGap {
		return fixed
	}
	if gapSize <= placementcost.IdealGapSize && declaresDirection(g) {
		return fixed
	}
	if keepsFixedGap(g) || splitsRow(moved, isHorizontal) {
		return fixed
	}
	room := crossingLabelRoom(g, a, b, isHorizontal)
	var targets []float64
	for target := smallestIdealGap; target < placementcost.IdealGapSize; target += gapRungStep {
		if target < gapSize && target >= room {
			if probe != nil {
				probe.CanDiffer = true
				return fixed
			}
			targets = append(targets, target)
		}
	}
	return append(targets, placementcost.IdealGapSize)
}

// crossingLabelRoom is the room the connections between two nodes, or between
// anything inside them, need in the gap that separates the two along the given
// axis. It is infinite when one of them carries a label: the label shares the
// gap with bends and branches that the minimum dimensions do not count, so a
// labelled pair keeps the fixed target.
func crossingLabelRoom(g *layoutgraph.Graph, a, b *layoutgraph.Node, isHorizontal bool) float64 {
	within := func(n, ancestor *layoutgraph.Node) bool {
		return n == ancestor || n.IsDescendantOf(ancestor)
	}
	room := 0
	for _, e := range g.Edges {
		if e == nil || e.From == nil || e.To == nil {
			continue
		}
		if !(within(e.From, a) && within(e.To, b)) && !(within(e.From, b) && within(e.To, a)) {
			continue
		}
		if e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return math.Inf(1)
		}
		if isHorizontal {
			room = max(room, e.MinWidth)
		} else {
			room = max(room, e.MinHeight)
		}
	}
	return float64(room)
}

// splitsRow reports whether translating moved along the given axis would
// separate two nodes that share a neighbour and are lined up on that axis: the
// children of a fan, or the members of a rank. Gap normalization moves the
// nearest neighbour and what hangs off it, not its equidistant siblings.
func splitsRow(moved []*layoutgraph.Node, isHorizontal bool) bool {
	in := make(map[*layoutgraph.Node]struct{}, len(moved))
	for _, n := range moved {
		in[n] = struct{}{}
	}
	at := func(n *layoutgraph.Node) float64 {
		if isHorizontal {
			return n.TopLeft.X + n.Width/2
		}
		return n.TopLeft.Y + n.Height/2
	}
	other := func(e *layoutgraph.Edge, n *layoutgraph.Node) *layoutgraph.Node {
		if e.From == n {
			return e.To
		}
		return e.From
	}
	for _, m := range moved {
		if m.TopLeft == nil {
			continue
		}
		for _, e := range m.Edges {
			hub := other(e, m)
			if hub == nil || hub == m {
				continue
			}
			for _, e2 := range hub.Edges {
				sibling := other(e2, hub)
				if sibling == nil || sibling == m || sibling.TopLeft == nil {
					continue
				}
				if _, movesToo := in[sibling]; movesToo {
					continue
				}
				if math.Abs(at(m)-at(sibling)) <= 0.5 {
					return true
				}
			}
		}
	}
	return false
}

// keepsFixedGap reports whether a graph holds something the minimum-gap rule
// does not model: a node asked to sit near another, or a label or icon drawn
// outside its node that sticks out past the node's body along the side it
// sits on. The rule reserves room for an outside decoration on its own side
// only.
func keepsFixedGap(g *layoutgraph.Graph) bool {
	for _, n := range g.Nodes {
		if n == nil {
			continue
		}
		if len(n.Nears) > 0 {
			return true
		}
		if n.Label != nil && overhangsSideways(n, n.Label.Position, n.Label.Width, n.Label.Height) {
			return true
		}
		if n.HasIconDecoration() && n.Icon.Position.IsOutside() {
			size := math.Ceil(n.IconSize(n.Icon.Position))
			if overhangsSideways(n, n.Icon.Position, size, size) {
				return true
			}
		}
	}
	return false
}

func overhangsSideways(n *layoutgraph.Node, p label.Position, width, height float64) bool {
	if !p.IsOutside() || width <= 0 || height <= 0 {
		return false
	}
	body := geo.Box{TopLeft: &geo.Point{}, Width: n.Width, Height: n.Height}
	tl := p.GetPointOnBox(&body, label.PADDING, width, height)
	switch p {
	case label.OutsideLeftTop, label.OutsideLeftMiddle, label.OutsideLeftBottom,
		label.OutsideRightTop, label.OutsideRightMiddle, label.OutsideRightBottom:
		return tl.Y < 0 || tl.Y+height > n.Height
	}
	return tl.X < 0 || tl.X+width > n.Width
}

// declaresDirection reports whether a direction is written anywhere in the
// source, on a shape with nothing inside too. It ignores shape: hierarchy on
// purpose, unlike the nested-hierarchy check of the same name: the fixed
// target keeps the spacing that the directed pass weighs, and that pass runs
// only when a direction is written. It lays out only a diagram or container
// that carries one, though, so a direction on a shape with nothing inside
// gives it nothing to weigh, yet counts here as well.
func declaresDirection(g *layoutgraph.Graph) bool {
	for _, direction := range g.Directions {
		if direction != geo.NONE {
			return true
		}
	}
	return false
}
