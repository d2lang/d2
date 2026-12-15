package hierarchy

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/lib/shape"
)

// Candidates identifies the graph nodes that may participate in hierarchy
// discovery. Existing hierarchy membership is derived state and deliberately
// does not disqualify a node, so repeated layouts can reconsider topology and
// edge-direction changes.
func Candidates(graph *layoutgraph.Graph) map[*layoutgraph.Node]struct{} {
	candidates := make(map[*layoutgraph.Node]struct{})
	for _, node := range graph.Nodes {
		if _, inTree := graph.NodeToTree[node]; inTree {
			continue
		}
		if graph.IsTreeSentinel(node) || node.Sequence != nil || node.FixedTopLeft != nil {
			continue
		}
		if isSimpleCandidate(graph, node) || isRankedRun(graph, node) {
			candidates[node] = struct{}{}
			continue
		}
		if node.IsContainer() && shapeCanBeContainer(node.Shape) && !node.Shape.AspectRatio1() && isEligibleContainer(graph, node) {
			candidates[node] = struct{}{}
		}
	}
	return candidates
}

func isSimpleCandidate(graph *layoutgraph.Graph, node *layoutgraph.Node) bool {
	if node.IsContainer() || graph.IsTreeSentinel(node) || node.IsClusterVessel() ||
		graph.IsSequenceVessel(node) || node.Cluster != nil {
		return false
	}
	if node.RigidSize && hasMultipleNestedAnchors(node) {
		return false
	}
	return true
}

// Where the source writes `shape: hierarchy`, a run of steps stays fused
// only when it can take one rank (see grouping.AddSequences), and then it is
// ranked like any shape.
func isRankedRun(graph *layoutgraph.Graph, node *layoutgraph.Node) bool {
	sequence := graph.Sequences[node]
	return sequence != nil && graph.HasHierarchyKeyword(sequence.Container)
}

func hasMultipleNestedAnchors(node *layoutgraph.Node) bool {
	var firstID string
	record := func(anchor layoutgraph.NestedAnchor) bool {
		if !anchor.Valid {
			return false
		}
		if firstID == "" {
			firstID = anchor.ID
			return false
		}
		return anchor.ID != firstID
	}
	for _, e := range node.Edges {
		if e == nil || !e.HasNestedAnchor() {
			continue
		}
		if e.From == node && record(e.FromAnchor) {
			return true
		}
		if e.To == node && record(e.ToAnchor) {
			return true
		}
	}
	return false
}

// Hierarchy containers grow only horizontally. These shapes can grow in one
// direction without distorting their visual meaning.
func shapeCanBeContainer(candidate *nodeshape.Shape) bool {
	switch candidate.GetType() {
	case "", shape.SQUARE_TYPE, shape.PACKAGE_TYPE, shape.STORED_DATA_TYPE, shape.QUEUE_TYPE, shape.STEP_TYPE:
		return true
	default:
		return false
	}
}

// A container can participate only when it has no internal edges and none of
// its descendants belongs to another specialized layout structure.
func isEligibleContainer(graph *layoutgraph.Graph, root *layoutgraph.Node) bool {
	// Discovery ranks every descendant of an eligible container. Leave
	// orthogonal interiors intact for the later rigid-block placements.
	if root.ForceOrthogonal {
		return false
	}
	for _, child := range graph.AllDescendantNodes(root, false) {
		if child.ForceOrthogonal || child.FixedTopLeft != nil {
			return false
		}
		if _, inTree := graph.NodeToTree[child]; inTree {
			return false
		}
		if graph.IsTreeSentinel(child) || child.Sequence != nil {
			return false
		}
		if !child.IsContainer() && !isSimpleCandidate(graph, child) && !isRankedRun(graph, child) {
			return false
		}
		for _, edge := range child.Edges {
			if !isHierarchyStructuralEdge(edge) {
				continue
			}
			if child.Adjacent(edge).IsDescendantOf(root) {
				return false
			}
		}
	}
	return true
}
