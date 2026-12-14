package placementcost

import (
	"context"
	"math"
	"math/bits"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
	"github.com/d2lang/d2/lib/geo"
)

// symmetryFrame holds the buffers of one nodeSymmetry level. They replace a
// pooled bool slice, a pooled node slice with a membership map, a second
// pooled bool slice and an allocated child slice per call.
type symmetryFrame struct {
	used     []bool
	children []*layoutgraph.Node
	deduped  []*layoutgraph.Node
	matched  []bool
	// set mirrors children ∪ deduped once they hold more than
	// symmetrySetThreshold nodes; below that a linear scan is cheaper.
	set   map[*layoutgraph.Node]struct{}
	setOn bool
	// High-water lengths and map use since the workspace was last put back:
	// only these entries can hold node references, so only they are cleared.
	childrenHigh, dedupedHigh int
	setUsed                   bool
}

const maxPooledSymmetryFrameEntries = 4096

// maxPooledSymmetryWorkspaceEntries bounds a pooled workspace as a whole.
const maxPooledSymmetryWorkspaceEntries = 4 * maxPooledSymmetryFrameEntries

// symmetrySetThreshold is a variable only so tests can force either
// membership representation; both give identical answers.
var symmetrySetThreshold = 32

// symmetryWorkspace is a stack of frames for one top-level symmetry
// evaluation (the recursion over container children and neighbors).
type symmetryWorkspace struct {
	frames []*symmetryFrame
	depth  int
	// memoOn enables memo: neighbor symmetry (checkNeighbors false) already
	// computed in the same EdgeLength evaluation. See memoNodeSymmetry.
	memoOn   bool
	memoUsed bool
	memo     map[*layoutgraph.Node]float64
}

var symmetryWorkspacePool = typedpool.New(func() *symmetryWorkspace { return new(symmetryWorkspace) })

func getSymmetryWorkspace() *symmetryWorkspace {
	ws := symmetryWorkspacePool.Get()
	ws.depth = 0
	return ws
}

// retainable reports whether the workspace is small enough to pool: the
// frames' buffers and the memo together within
// maxPooledSymmetryWorkspaceEntries (the frame count follows the symmetry
// recursion's depth, so per-frame bounds alone do not bound it). TinyGo's
// sync.Pool (d2's wasm build) never frees what it holds.
func (ws *symmetryWorkspace) retainable() bool {
	total := len(ws.memo)
	for _, f := range ws.frames {
		total += cap(f.used) + cap(f.children) + cap(f.deduped) + cap(f.matched) + len(f.set)
	}
	return total <= maxPooledSymmetryWorkspaceEntries
}

func putSymmetryWorkspace(ws *symmetryWorkspace) {
	if !ws.retainable() {
		return
	}
	for _, f := range ws.frames {
		if cap(f.children) > maxPooledSymmetryFrameEntries {
			f.children = nil
		} else {
			clear(f.children[:f.childrenHigh])
			f.children = f.children[:0]
		}
		if cap(f.deduped) > maxPooledSymmetryFrameEntries {
			f.deduped = nil
		} else {
			clear(f.deduped[:f.dedupedHigh])
			f.deduped = f.deduped[:0]
		}
		f.childrenHigh, f.dedupedHigh = 0, 0
		if cap(f.used) > maxPooledSymmetryFrameEntries {
			f.used = nil
		}
		if cap(f.matched) > maxPooledSymmetryFrameEntries {
			f.matched = nil
		}
		if f.setUsed {
			if len(f.set) > maxPooledSymmetryFrameEntries {
				f.set = nil
			} else {
				clear(f.set)
			}
			f.setUsed = false
		}
		f.setOn = false
	}
	ws.depth = 0
	if ws.memoUsed {
		if len(ws.memo) > maxPooledSymmetryFrameEntries {
			ws.memo = nil
		} else {
			clear(ws.memo)
		}
		ws.memoUsed = false
	}
	ws.memoOn = false
	symmetryWorkspacePool.Put(ws)
}

func clearedBools(values []bool, length int) []bool {
	if cap(values) < length {
		return make([]bool, length)
	}
	values = values[:length]
	clear(values)
	return values
}

func (ws *symmetryWorkspace) push(abductions int) *symmetryFrame {
	if ws.depth == len(ws.frames) {
		ws.frames = append(ws.frames, new(symmetryFrame))
	}
	f := ws.frames[ws.depth]
	ws.depth++
	f.used = clearedBools(f.used, abductions)
	f.children = f.children[:0]
	f.deduped = f.deduped[:0]
	if f.setOn {
		clear(f.set)
		f.setOn = false
	}
	return f
}

func (ws *symmetryWorkspace) pop() {
	ws.depth--
}

// added reports whether node is in children ∪ deduped, the set the original
// code kept in its "added" map.
func (f *symmetryFrame) added(node *layoutgraph.Node) bool {
	if f.setOn {
		_, ok := f.set[node]
		return ok
	}
	for _, child := range f.children {
		if child == node {
			return true
		}
	}
	for _, adjacent := range f.deduped {
		if adjacent == node {
			return true
		}
	}
	return false
}

func (f *symmetryFrame) addChild(node *layoutgraph.Node) {
	f.children = append(f.children, node)
	f.childrenHigh = max(f.childrenHigh, len(f.children))
	f.noteAdded(node)
}

func (f *symmetryFrame) addAdjacent(node *layoutgraph.Node) {
	f.deduped = append(f.deduped, node)
	f.dedupedHigh = max(f.dedupedHigh, len(f.deduped))
	f.noteAdded(node)
}

func (f *symmetryFrame) noteAdded(node *layoutgraph.Node) {
	if f.setOn {
		f.set[node] = struct{}{}
		return
	}
	if len(f.children)+len(f.deduped) <= symmetrySetThreshold {
		return
	}
	if f.set == nil {
		f.set = make(map[*layoutgraph.Node]struct{}, 2*symmetrySetThreshold)
	}
	for _, child := range f.children {
		f.set[child] = struct{}{}
	}
	for _, adjacent := range f.deduped {
		f.set[adjacent] = struct{}{}
	}
	f.setOn = true
	f.setUsed = true
}

// NodesSymmetry sums local symmetry scores for nodes in order.
func NodesSymmetry(ctx context.Context, nodes layoutgraph.Nodes, edgeAbductions []*layoutgraph.EdgeAbduction) (float64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}
	p.symmetry = getSymmetryWorkspace()
	defer putSymmetryWorkspace(p.symmetry)
	sum := 0.0
	for i, node := range nodes {
		if err := p.at(i); err != nil {
			return 0, err
		}
		symmetry, err := pollNodeSymmetry(&p, node, edgeAbductions, true)
		if err != nil {
			return 0, err
		}
		sum += symmetry
	}
	if err := p.check(); err != nil {
		return 0, err
	}
	return sum, nil
}

// SymmetryEdges belongs to one optimizer with fixed topology. Resolve
// protruding children and distinct neighbors once, in the original order.
// Distances, proximity cutoffs, matching and obstruction all stay live.
type SymmetryEdges map[*layoutgraph.Node]*symmetryNeighbors

type symmetryNeighbors struct {
	edges              []*layoutgraph.EdgeAbduction
	children, adjacent []*layoutgraph.Node
	ready              bool
}

func (index SymmetryEdges) entry(node *layoutgraph.Node) *symmetryNeighbors {
	n := index[node]
	if n == nil {
		n = &symmetryNeighbors{}
		index[node] = n
	}
	return n
}

func IndexSymmetryEdges(ctx context.Context, edges []*layoutgraph.EdgeAbduction) (SymmetryEdges, error) {
	if ctx.Done() == nil {
		return nil, nil
	}
	index := make(SymmetryEdges)
	for i, edge := range edges {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if edge == nil {
			return nil, nil
		}
		owners := [...]*layoutgraph.Node{edge.CurrentFrom, edge.CurrentTo, edge.OriginallyFrom, edge.OriginallyTo}
		for j, owner := range owners {
			if owner != nil && !slices.Contains(owners[:j], owner) {
				entry := index.entry(owner)
				entry.edges = append(entry.edges, edge)
			}
		}
	}
	return index, nil
}

// NodeSymmetry evaluates a node and the neighboring symmetry it contributes to.
func NodeSymmetry(ctx context.Context, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction) (float64, error) {
	return SymmetryEdges(nil).Score(ctx, node, edgeAbductions)
}

// Score reads the current positions, including those of descendants moved by
// the optimizer. Use a nil index while temporarily changing the topology.
func (index SymmetryEdges) Score(ctx context.Context, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction) (float64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}
	p.symmetryEdges = index
	p.symmetry = getSymmetryWorkspace()
	defer putSymmetryWorkspace(p.symmetry)
	return nodeSymmetryPolled(&p, node, edgeAbductions, true)
}

// memoNodeSymmetry is pollNodeSymmetry, reusing a neighbor symmetry
// (checkNeighbors false) computed earlier in the same EdgeLength evaluation
// when the workspace memoizes. nodeSymmetry is a deterministic function of the
// graph, the abductions and its arguments, none of which change during that
// evaluation, so the reused value is the value the call would compute. The
// memo is only enabled for contexts with a Done channel, which cannot observe
// the skipped polling points (see scoringPoll).
func memoNodeSymmetry(p *scoringPoll, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction, checkNeighbors bool) (float64, error) {
	if p.sess != nil {
		return p.sess.symmetry(p, node, edgeAbductions, checkNeighbors)
	}
	ws := p.symmetry
	if checkNeighbors || !ws.memoOn {
		return pollNodeSymmetry(p, node, edgeAbductions, checkNeighbors)
	}
	if value, ok := ws.memo[node]; ok {
		return value, nil
	}
	value, err := pollNodeSymmetry(p, node, edgeAbductions, false)
	if err != nil {
		return 0, err
	}
	if ws.memo == nil {
		ws.memo = make(map[*layoutgraph.Node]float64)
	}
	ws.memo[node] = value
	ws.memoUsed = true
	return value, nil
}

// pollNodeSymmetry is nodeSymmetry within an evaluation that already polls.
func pollNodeSymmetry(p *scoringPoll, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction, checkNeighbors bool) (float64, error) {
	if err := p.check(); err != nil {
		return 0, err
	}
	return nodeSymmetryPolled(p, node, edgeAbductions, checkNeighbors)
}

// nodeSymmetryPolled evaluates node's symmetry in a new workspace frame. The
// frame is popped without defer (the evaluation has too many returns for an
// open-coded defer): a panic leaves the depth raised, which only selects
// which pooled, cleared-on-push frames later levels use, and every workspace
// is reset when it is put back.
func nodeSymmetryPolled(p *scoringPoll, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction, checkNeighbors bool) (float64, error) {
	local := edgeAbductions
	var neighbors *symmetryNeighbors
	if p.symmetryEdges != nil && p.done != nil {
		neighbors = p.symmetryEdges.entry(node)
		local = neighbors.edges
		if neighbors.ready {
			// Without a child or a possible pair, a neighbor contributes zero.
			if !checkNeighbors && len(neighbors.children) == 0 && len(neighbors.adjacent) < 2 {
				return 0, nil
			}
			local = nil
		}
	}
	frame := p.symmetry.push(len(local))
	value, err := nodeSymmetryInFrame(p, frame, node, edgeAbductions, local, neighbors, checkNeighbors)
	p.symmetry.pop()
	return value, err
}

func nodeSymmetryInFrame(p *scoringPoll, frame *symmetryFrame, node *layoutgraph.Node, edgeAbductions, local []*layoutgraph.EdgeAbduction, neighbors *symmetryNeighbors, checkNeighbors bool) (float64, error) {
	score := 0.0
	maxScore := 0

	usedEdgeAbductions := frame.used
	cached := neighbors != nil && neighbors.ready

	// We consider container children with protruding edges like neighbors for symmetry, their score matters for the container score
	if node.IsContainer() {
		// In placement, boundary edges identify the protruding children.
		if !cached && edgeAbductions == nil {
			for i, child := range node.Graph.Containers[node] {
				if err := p.at(i); err != nil {
					return 0, err
				}
				for j, e := range child.Edges {
					if err := p.at(j); err != nil {
						return 0, err
					}
					adj := child.Adjacent(e)
					// We only want to consider symmetry of child nodes with protrutions
					if !adj.Container.IsDescendantOf(node) {
						frame.addChild(child)
						break
					}
				}
			}
		} else if !cached {
			for i, edgeAbduction := range local {
				if err := p.at(i); err != nil {
					return 0, err
				}
				if usedEdgeAbductions[i] {
					continue
				}
				if edgeAbduction.CurrentFrom == node {
					if edgeAbduction.OriginallyFrom != nil {
						usedEdgeAbductions[i] = true
						if frame.added(edgeAbduction.OriginallyFrom) {
							continue
						}
						frame.addChild(edgeAbduction.OriginallyFrom)
					}
				}
				if edgeAbduction.CurrentTo == node {
					if edgeAbduction.OriginallyTo != nil {
						usedEdgeAbductions[i] = true
						if frame.added(edgeAbduction.OriginallyTo) {
							continue
						}
						frame.addChild(edgeAbduction.OriginallyTo)
					}
				}
			}
		}

		children := frame.children
		if cached {
			children = neighbors.children
		}
		for i, nodeReplacement := range children {
			if err := p.at(i); err != nil {
				return 0, err
			}
			symmetry, err := memoNodeSymmetry(p, nodeReplacement, edgeAbductions, checkNeighbors)
			if err != nil {
				return 0, err
			}
			score += symmetry
			maxScore++
		}
	}

	var adjacent []*layoutgraph.Node
	if cached {
		adjacent = neighbors.adjacent
	} else {
		if err := resolveSymmetryNeighbors(p, frame, node, local); err != nil {
			return 0, err
		}
		adjacent = frame.deduped
		if neighbors != nil {
			neighbors.children = slices.Clone(frame.children)
			neighbors.adjacent = slices.Clone(frame.deduped)
			neighbors.ready = true
		}
	}

	dedupedAdjacentNodes := frame.deduped[:0]
	for _, adj := range adjacent {
		if err := p.at(len(dedupedAdjacentNodes)); err != nil {
			return 0, err
		}
		if node.DistanceTo(adj, true) <= 1200 {
			dedupedAdjacentNodes = append(dedupedAdjacentNodes, adj)
		}
	}
	frame.deduped = dedupedAdjacentNodes
	frame.dedupedHigh = max(frame.dedupedHigh, len(frame.deduped))
	frame.matched = clearedBools(frame.matched, len(dedupedAdjacentNodes))
	matched := frame.matched
	s, err := symmetryScoreInto(p, node, dedupedAdjacentNodes, matched)
	if err != nil {
		return 0, err
	}
	score += s
	maxScore += len(dedupedAdjacentNodes)

	// Node A may not have symmetry itself, but we still don't want it to move because it contributes to B's symmetry
	// So we check neighbors, see that B is symmetrical, which makes A also symmetrical
	// ┌──┐   ┌──┐   ┌──┐
	// │A │◄──┤B ├──►│C │
	// └──┘   └──┘   └──┘
	if checkNeighbors {
		for i, adjacentNode := range dedupedAdjacentNodes {
			if err := p.at(i); err != nil {
				return 0, err
			}
			if matched[i] {
				continue
			}
			adjNodeSymm, err := memoNodeSymmetry(p, adjacentNode, edgeAbductions, false)
			if err != nil {
				return 0, err
			}
			score += adjNodeSymm
		}
	}

	// No adjacent nodes, not a container of a child with protruding edges
	if maxScore == 0 {
		return 0.0, nil
	}
	if err := p.check(); err != nil {
		return 0, err
	}
	return score / float64(maxScore), nil
}

func resolveSymmetryNeighbors(p *scoringPoll, frame *symmetryFrame, node *layoutgraph.Node, local []*layoutgraph.EdgeAbduction) error {
	usedEdgeAbductions := frame.used
	// If a node has multiple edges to node A on one side, and only 1 edge to node B on another symmetric side, count that as symmetrical
	//   ┌───────────┐
	//   ▼           │
	// ┌──┐        ┌─┴┐       ┌──┐
	// │  │◄───────┤  ├──────►│  │
	// └──┘        └──┘       └──┘
	for edgeIndex, e := range node.Edges {
		if err := p.at(edgeIndex); err != nil {
			return err
		}
		adjacentNode := node.Adjacent(e)
		adjacentNodeReplacement := adjacentNode

		// Let's say A and A's container are both connected to B
		// ┌──────────┐
		// │          │
		// │   ┌───┐  │  ┌───┐
		// │   │ A ├──┼─►│B  │
		// │   └───┘  │  └───┘
		// │          │    ▲
		// └──────┬───┘    │
		//        │        │
		//        └────────┘
		// We've already considered A's symmetry above, so we should only count B as an adjacent node if it's not connected to a child
		isConnectedToChild := false
		if node.IsContainer() {
			for i, edgeAbduction := range local {
				if err := p.at(i); err != nil {
					return err
				}
				if (edgeAbduction.CurrentFrom == node) && (edgeAbduction.CurrentTo == adjacentNode) {
					if edgeAbduction.OriginallyFrom != nil {
						isConnectedToChild = true
						break
					}
				}
				if (edgeAbduction.CurrentFrom == adjacentNode) && (edgeAbduction.CurrentTo == node) {
					if edgeAbduction.OriginallyTo != nil {
						usedEdgeAbductions[i] = true
						isConnectedToChild = true
						break
					}
				}
			}
		}
		if isConnectedToChild {
			continue
		}

		// If we're considering symmetry for node B in the above diagram, we'll want to resolve to adjacent node to A, not container for A
		for i, edgeAbduction := range local {
			if err := p.at(i); err != nil {
				return err
			}
			if usedEdgeAbductions[i] {
				continue
			}
			// For symmetry, use cluster vessels
			if edgeAbduction.CurrentFrom != nil && edgeAbduction.CurrentFrom.IsClusterVessel() {
				continue
			}
			if edgeAbduction.CurrentTo != nil && edgeAbduction.CurrentTo.IsClusterVessel() {
				continue
			}
			if node.Graph.IsSequenceVessel(edgeAbduction.CurrentFrom) || node.Graph.IsSequenceVessel(edgeAbduction.CurrentTo) {
				continue
			}
			if (edgeAbduction.CurrentFrom == node) && (edgeAbduction.CurrentTo == adjacentNode) {
				usedEdgeAbductions[i] = true
				if edgeAbduction.OriginallyTo != nil {
					adjacentNodeReplacement = edgeAbduction.OriginallyTo
				}
				break
			}
			if (edgeAbduction.CurrentFrom == adjacentNode) && (edgeAbduction.CurrentTo == node) {
				usedEdgeAbductions[i] = true
				if edgeAbduction.OriginallyFrom != nil {
					adjacentNodeReplacement = edgeAbduction.OriginallyFrom
				}
				break
			}
		}

		// For clusters within containers, the Originally is pointed to the cluster node still
		//              ┌─────────┐
		//              │         │
		//              │         │
		//              │  ┌─┐    │
		// ┌──┐     ┌───┼─►│ │    │
		// │  ├─────┤   │  └─┘    │
		// └──┘     │   │         │
		//          │   │  ┌─┐    │
		//          └───┼─►│ │    │
		//              │  └─┘    │
		//              │         │
		//              └─────────┘
		if adjacentNodeReplacement.Cluster.IsActive() {
			adjacentNodeReplacement = adjacentNodeReplacement.Cluster.Vessel
		} else if adjacentNodeReplacement.Sequence.IsActive() {
			adjacentNodeReplacement = adjacentNodeReplacement.Sequence.Vessel
		}

		if frame.added(adjacentNodeReplacement) {
			continue
		}

		frame.addAdjacent(adjacentNodeReplacement)
	}

	// When we're resolving symmetry for children during node placement, all their edges were abducted to their containers, so here we find those
	for i, edgeAbduction := range local {
		if err := p.at(i); err != nil {
			return err
		}
		var connectedNode *layoutgraph.Node
		if edgeAbduction.OriginallyFrom == node {
			// When the adjacent node is also a container
			if edgeAbduction.OriginallyTo != nil &&
				edgeAbduction.CurrentTo != nil &&
				!edgeAbduction.CurrentTo.IsClusterVessel() &&
				!node.Graph.IsSequenceVessel(edgeAbduction.CurrentTo) {
				connectedNode = edgeAbduction.OriginallyTo
			} else {
				connectedNode = edgeAbduction.CurrentTo
			}
		}
		if edgeAbduction.OriginallyTo == node {
			if edgeAbduction.OriginallyFrom != nil &&
				edgeAbduction.CurrentFrom != nil &&
				!edgeAbduction.CurrentFrom.IsClusterVessel() &&
				!node.Graph.IsSequenceVessel(edgeAbduction.CurrentFrom) {
				connectedNode = edgeAbduction.OriginallyFrom
			} else {
				connectedNode = edgeAbduction.CurrentFrom
			}
		}
		if connectedNode != nil {
			if frame.added(connectedNode) {
				continue
			}

			frame.addAdjacent(connectedNode)
		}
	}

	return nil
}

/*
*
// This is ideal. Symmetrical through the center
// ┌──┐   ┌──┐   ┌──┐
// │  │◄──┤  ├──►│  │
// └──┘   └──┘   └──┘
//
// But this is not bad and should still be rewarded
//
//	  ┌──┐
//	┌─┤  ├─┐
//	│ └──┘ │
//	│      │
// ┌▼┐    ┌▼─┐
// │ │    │  │
// └─┘    └──┘
// So we give it a small score
*/
// symmetryScoreInto writes match state into caller-owned storage so the
// optimizer can score symmetry without allocating.
func symmetryScoreInto(p *scoringPoll, node *layoutgraph.Node, neigh []*layoutgraph.Node, matchedSlice []bool) (float64, error) {
	if err := p.check(); err != nil {
		return 0, err
	}
	n := len(neigh)
	if n < 2 {
		return 0, nil
	}
	matchedSlice = matchedSlice[:n]
	clear(matchedSlice)

	score := 0.0

	ownSiblings := node.Graph.Containers[node.Container]
	var otherSiblings []*layoutgraph.Node
	axisX := node.TopLeft.X + node.Width/2
	axisY := node.TopLeft.Y + node.Height/2

	for i, n1 := range neigh {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if matchedSlice[i] {
			continue
		}
		if n1.Container != node.Container {
			otherSiblings = node.Graph.Containers[n1.Container]
		} else {
			otherSiblings = nil
		}

		bestIdx := -1
		best := 0.0
		area1 := n1.Area()

		// When two nodes are considered mirrored for the sake of symmetry, we only want ones under the same container
		// This just doesn't look aesthetically symmetrical, even if it is (in a larger graph at least)
		//                    ┌──────────┐
		//                    │          │
		// ┌──┐        ┌─-┐   │   ┌──┐   │
		// │  │◄───────┤  ├───┼──►│  │   │
		// └──┘        └──┘   │   └──┘   │
		//                    │          │
		//                    └──────────┘
		for j := i + 1; j < n; j++ {
			if err := p.at(j - i - 1); err != nil {
				return 0, err
			}
			if matchedSlice[j] {
				continue
			}
			n2 := neigh[j]
			if n1.Container != n2.Container {
				continue
			}
			// When nodes vary by a lot in size, it also doesn't come off as symmetrical
			area2 := n2.Area()
			if area1 > 2*area2 || area2 > 2*area1 {
				continue
			}

			ms := math.Inf(-1)
			// The two nodes can be symmetrical across the x or y axis
			if isMirrored(n1, n2, true, axisX) {
				if node.OverlapsAlongDimension(n1, true, true) &&
					node.OverlapsAlongDimension(n2, true, true) {
					ms = 2
				} else {
					ms = 0.5
				}
			} else if isMirrored(n1, n2, false, axisY) {
				if node.OverlapsAlongDimension(n1, false, true) &&
					node.OverlapsAlongDimension(n2, false, true) {
					ms = 2
				} else {
					ms = 0.5
				}
			}
			// skip obstruction search if the nodes aren't aligned
			if ms < 0 {
				continue
			}

			// We only want to count mirrored objects when they have no obstructions from node to it
			// This won't look symmetrical
			//             ┌─────────┐
			//             │         │
			// ┌───┐     ┌─┴┐  ┌─┐  ┌▼─┐
			// │   ◄─────┤  │  │ │  │  │
			// └───┘     └──┘  │ │  └──┘
			//                 └─┘
			if p.sess != nil {
				p.sess.recordSymmetryScan(node, n1, n2)
			}
			isObstructed, err := obstructed(p, node, n1, n2, ownSiblings, otherSiblings)
			if err != nil {
				return 0, err
			}
			if isObstructed {
				continue
			}

			if ms > best {
				best, bestIdx = ms, j
				if ms == 2 {
					break
				}
			}
		}

		if bestIdx != -1 {
			matchedSlice[i], matchedSlice[bestIdx] = true, true
			score += best
		}
	}

	if err := p.check(); err != nil {
		return 0, err
	}
	return score, nil
}

// obstructed reports whether a sibling in sib1 or sib2 blocks the straight
// line from center's center to a's or b's.
//
// Every test before PassesThrough only skips a sibling and has no side
// effects, so their order does not matter; bounds.excludes is written out
// inline (the same operations on the same values). The centers are the
// points Center() returns, computed where the first PassesThrough needs them
// (b's where the second does) and kept for the rest of the scan: nothing
// moves during it.
func obstructed(p *scoringPoll, center, a, b *layoutgraph.Node, sib1, sib2 []*layoutgraph.Node) (bool, error) {
	// Only the segments from the center to the two neighbor centers
	// matter. A box outside their combined bounds fails both segments'
	// first separating-axis check, even if it touches a neighbor's box.
	state := obstructedCenters{
		cx: center.TopLeft.X + center.Width/2, cy: center.TopLeft.Y + center.Height/2,
		ax: a.TopLeft.X + a.Width/2, ay: a.TopLeft.Y + a.Height/2,
		bx: b.TopLeft.X + b.Width/2, by: b.TopLeft.Y + b.Height/2,
	}
	bounds := obstructionBounds{
		left: min(state.cx, state.ax, state.bx), top: min(state.cy, state.ay, state.by),
		right: max(state.cx, state.ax, state.bx), bottom: max(state.cy, state.ay, state.by),
	}
	const limit = math.MaxFloat64 / 8
	bounds.usable = bounds.left >= -limit && bounds.right <= limit && bounds.top >= -limit && bounds.bottom <= limit
	isObstructed, err := obstructedBySiblings(p, center, a, b, bounds.usable, bounds.left, bounds.top, bounds.right, bounds.bottom, &state, sib1)
	if err != nil || isObstructed {
		return isObstructed, err
	}
	if len(sib2) == 0 {
		return false, nil
	}
	return obstructedBySiblings(p, center, a, b, bounds.usable, bounds.left, bounds.top, bounds.right, bounds.bottom, &state, sib2)
}

type obstructedCenters struct {
	cx, cy, ax, ay, bx, by float64
}

func obstructedBySiblings(p *scoringPoll, center, a, b *layoutgraph.Node, boundsUsable bool, boundsLeft, boundsTop, boundsRight, boundsBottom float64, state *obstructedCenters, sibs []*layoutgraph.Node) (bool, error) {
	for i, s := range sibs {
		// p.at(i) for i >= 0.
		if i&(scoringCancellationCheckInterval-1) == 0 {
			if err := p.check(); err != nil {
				return false, err
			}
		}
		if s == nil || s.TopLeft == nil {
			continue
		}
		x, y := s.TopLeft.X, s.TopLeft.Y
		right, bottom := x+s.Width, y+s.Height
		// bounds.excludes(s)
		if boundsUsable {
			if (x-x)+(y-y)+(right-right)+(bottom-bottom) == 0 &&
				((x < boundsLeft && right < boundsLeft) ||
					(x > boundsRight && right > boundsRight) ||
					(y < boundsTop && bottom < boundsTop) ||
					(y > boundsBottom && bottom > boundsBottom)) {
				continue
			}
		}
		if s.Graph != center.Graph || s == center || s == a || s == b {
			continue
		}
		if center.IsDescendantOf(s) || a.IsDescendantOf(s) || b.IsDescendantOf(s) {
			continue
		}
		if s.IsDescendantOf(center) || s.IsDescendantOf(a) || s.IsDescendantOf(b) {
			continue
		}
		left, r := x, right
		if left > r {
			left, r = r, left
		}
		top, bot := y, bottom
		if top > bot {
			top, bot = bot, top
		}
		if layoutgraph.SegmentIntersectsBoxBounds(state.cx, state.cy, state.ax, state.ay, left, top, r, bot) {
			return true, nil
		}
		if layoutgraph.SegmentIntersectsBoxBounds(state.cx, state.cy, state.bx, state.by, left, top, r, bot) {
			return true, nil
		}
	}
	return false, nil
}

type columnCrossingScratch struct {
	edgeToAbduction map[*layoutgraph.Edge]*layoutgraph.EdgeAbduction
	abductionInput  int
	segments        []layoutgraph.CrossingSegment
}

const maxPooledColumnCrossingEntries = 4096

var columnCrossingScratchPool = typedpool.New(func() *columnCrossingScratch {
	return new(columnCrossingScratch)
})

func putColumnCrossingScratch(scratch *columnCrossingScratch) {
	if scratch.abductionInput > maxPooledColumnCrossingEntries ||
		len(scratch.edgeToAbduction) > maxPooledColumnCrossingEntries ||
		cap(scratch.segments) > maxPooledColumnCrossingEntries {
		return
	}
	clear(scratch.edgeToAbduction)
	scratch.abductionInput = 0
	scratch.segments = scratch.segments[:0]
	columnCrossingScratchPool.Put(scratch)
}

// ColumnCrossingCost scores crossings between labeled table-column edges.
func ColumnCrossingCost(ctx context.Context, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction) (float64, error) {
	p := newScoringPoll(ctx)
	if err := p.entry(); err != nil {
		return 0, err
	}
	if !node.IsTable() {
		return 0, nil
	}

	scratch := columnCrossingScratchPool.Get()
	defer putColumnCrossingScratch(scratch)
	clear(scratch.edgeToAbduction)
	scratch.abductionInput = len(edgeAbductions)
	scratch.segments = scratch.segments[:0]
	if len(edgeAbductions) > 0 && scratch.edgeToAbduction == nil {
		scratch.edgeToAbduction = make(map[*layoutgraph.Edge]*layoutgraph.EdgeAbduction, min(len(edgeAbductions), maxPooledColumnCrossingEntries))
	}
	for i, abduction := range edgeAbductions {
		if err := p.at(i); err != nil {
			return 0, err
		}
		scratch.edgeToAbduction[abduction.Edge] = abduction
	}

	for i, e := range node.Edges {
		if err := p.at(i); err != nil {
			return 0, err
		}
		var fromPort, toPort geo.Point
		var hasFromPort, hasToPort bool
		var toNode *layoutgraph.Node
		if abduction, exists := scratch.edgeToAbduction[e]; exists {
			fromPort, toPort, hasFromPort, hasToPort, _ = e.FacingTablePortValues(abduction.OriginallyFrom, abduction.OriginallyTo)
			toNode = abduction.OriginallyTo
		} else {
			fromPort, toPort, hasFromPort, hasToPort, _ = e.FacingTablePortValues(nil, nil)
			toNode = e.To
		}

		if !hasFromPort || !hasToPort {
			continue
		}
		if toNode == node {
			fromPort, toPort = toPort, fromPort
		}
		scratch.segments = append(scratch.segments, layoutgraph.CrossingSegment{Start: fromPort, End: toPort})
	}

	crossings, err := layoutgraph.CountSegmentCrossingsContext(ctx, scratch.segments)
	if err != nil {
		return 0, err
	}
	verticalCrossings, err := countVerticalTableColumnCrossings(&p, node, scratch.edgeToAbduction)
	if err != nil {
		return 0, err
	}
	crossings += verticalCrossings
	return layoutgraph.CrossingCostWeight * float64(crossings) * node.Graph.CellSize, nil
}

// countVerticalTableColumnCrossings returns the topological minimum number of
// crossings forced at a table hub by column edges whose peer table sits
// directly above or below the hub. Because SQL table column ports exist only on
// the left and right faces, routing upward from row c must pass every distinct
// left-side or right-side column attached above row c (and symmetrically below
// row c when routing downward). Distinct columns are counted because edges to
// the same column share a single port stem.
func countVerticalTableColumnCrossings(p *scoringPoll, node *layoutgraph.Node, edgeToAbduction map[*layoutgraph.Edge]*layoutgraph.EdgeAbduction) (int64, error) {
	if node == nil || !node.IsTable() || node.TopLeft == nil {
		return 0, nil
	}
	type colEdgeSide struct {
		col int
		dir geo.Orientation
	}
	var sides []colEdgeSide
	hasVertical := false
	for i, e := range node.Edges {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if !e.IsBetweenTableColumns() {
			continue
		}
		from, to := e.From, e.To
		if abduction, exists := edgeToAbduction[e]; exists {
			if abduction.OriginallyFrom != nil {
				from = abduction.OriginallyFrom
			}
			if abduction.OriginallyTo != nil {
				to = abduction.OriginallyTo
			}
		}
		var col int
		var other *layoutgraph.Node
		switch {
		case from == node && e.FromTableColumnIndex != nil:
			col, other = *e.FromTableColumnIndex, to
		case to == node && e.ToTableColumnIndex != nil:
			col, other = *e.ToTableColumnIndex, from
		default:
			continue
		}
		if other == nil || other == node || other.TopLeft == nil {
			continue
		}
		dir := other.Orientation(node)
		if dir == geo.Top || dir == geo.Bottom {
			hasVertical = true
		}
		sides = append(sides, colEdgeSide{col: col, dir: dir})
	}
	if !hasVertical || len(sides) < 3 {
		return 0, nil
	}
	var forced int64
	for i, s := range sides {
		if err := p.at(i); err != nil {
			return 0, err
		}
		if s.dir != geo.Top && s.dir != geo.Bottom {
			continue
		}
		var leftMask, rightMask uint64
		var leftExtra, rightExtra map[int]struct{}
		addBlock := func(mask *uint64, extra *map[int]struct{}, col int) {
			if col >= 0 && col < 64 {
				*mask |= 1 << uint(col)
				return
			}
			if *extra == nil {
				*extra = make(map[int]struct{})
			}
			(*extra)[col] = struct{}{}
		}
		for j, o := range sides {
			if err := p.at(j); err != nil {
				return 0, err
			}
			if i == j {
				continue
			}
			isLeft := o.dir == geo.Left || o.dir == geo.TopLeft || o.dir == geo.BottomLeft
			isRight := o.dir == geo.Right || o.dir == geo.TopRight || o.dir == geo.BottomRight
			if s.dir == geo.Top && o.col < s.col {
				if isLeft {
					addBlock(&leftMask, &leftExtra, o.col)
				} else if isRight {
					addBlock(&rightMask, &rightExtra, o.col)
				}
			} else if s.dir == geo.Bottom && o.col > s.col {
				if isLeft {
					addBlock(&leftMask, &leftExtra, o.col)
				} else if isRight {
					addBlock(&rightMask, &rightExtra, o.col)
				}
			}
		}
		leftBlock := bits.OnesCount64(leftMask) + len(leftExtra)
		rightBlock := bits.OnesCount64(rightMask) + len(rightExtra)
		forced += int64(min(leftBlock, rightBlock))
	}
	return forced, nil
}

// isMirrored checks if nodeA is mirrored to nodeB along the given axis line
// isXAxis = true means they are mirrored along a vertical line
func isMirrored(nodeA, nodeB *layoutgraph.Node, isXAxis bool, axisVal float64) bool {
	nodeAtlX := nodeA.TopLeft.X
	nodeAtlY := nodeA.TopLeft.Y
	nodeAbrX := nodeA.TopLeft.X + nodeA.Width
	nodeAbrY := nodeA.TopLeft.Y + nodeA.Height

	nodeBtlX := nodeB.TopLeft.X
	nodeBtlY := nodeB.TopLeft.Y
	nodeBbrX := nodeB.TopLeft.X + nodeB.Width
	nodeBbrY := nodeB.TopLeft.Y + nodeB.Height

	symmetryTolerance := symmetryToleranceBand * nodeA.Graph.CellSize
	if isXAxis {
		if nodeA.TopLeft.X == nodeB.TopLeft.X {
			return false
		}

		// The left edge of node A should be on other side of axisVal from right edge of node B
		if nodeA.TopLeft.X > nodeB.TopLeft.X {
			// Axis val must be in between
			if !((axisVal > nodeBbrX) && (axisVal < nodeAtlX)) {
				return false
			}
			// Their distances from the axis line should be roughly equal
			if math.Abs((nodeAtlX-axisVal)-(axisVal-nodeBbrX)) > symmetryTolerance {
				return false
			}
		} else if nodeA.TopLeft.X < nodeB.TopLeft.X {
			if !((axisVal > nodeAbrX) && (axisVal < nodeBtlX)) {
				return false
			}
			if math.Abs((nodeBtlX-axisVal)-(axisVal-nodeAbrX)) > symmetryTolerance {
				return false
			}
		}

		// Centers match
		return math.Abs(((nodeAtlY+nodeAbrY)/2.0)-((nodeBtlY+nodeBbrY)/2.0)) <= symmetryTolerance
	}
	if nodeA.TopLeft.Y == nodeB.TopLeft.Y {
		return false
	}
	if nodeA.TopLeft.Y > nodeB.TopLeft.Y {
		if !((axisVal > nodeBbrY) && (axisVal < nodeAtlY)) {
			return false
		}
		if math.Abs((nodeAtlY-axisVal)-(axisVal-nodeBbrY)) > symmetryTolerance {
			return false
		}
	} else if nodeA.TopLeft.Y < nodeB.TopLeft.Y {
		if !((axisVal > nodeAbrY) && (axisVal < nodeBtlY)) {
			return false
		}
		if math.Abs((nodeBtlY-axisVal)-(axisVal-nodeAbrY)) > symmetryTolerance {
			return false
		}
	}

	// Centers match
	return math.Abs(((nodeAtlX+nodeAbrX)/2.0)-((nodeBtlX+nodeBbrX)/2.0)) <= symmetryTolerance
}
