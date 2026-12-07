package routing

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

type TreeEdgePath struct {
	SourcePortNode            *OVGNode
	TargetPortNode            *OVGNode
	SourceMidpoint            *geo.Point
	TargetMidpoint            *geo.Point
	SourceOrientationToTarget geo.Orientation
}

type treeParentFaceKey struct {
	parent      *layoutgraph.Node
	orientation geo.Orientation
}

type treePortAssignment struct {
	port      *OVGNode
	midOffset float64 // signed shift along orientation normal for staggered bend corridors
}

// treeFacePlan precomputes symmetric, spatially-ordered parent ports (and
// optional bend corridor offsets) whenever sibling tree branches exiting the
// same parent face have incompatible styles, moving icons, or parent arrowheads.
type treeFacePlan struct {
	assignments   map[*layoutgraph.Tree]treePortAssignment
	overflowFaces map[treeParentFaceKey]bool // faces with more incompatible groups than face ports
}

func buildTreeFacePlan(g *layoutgraph.Graph, portNodes map[*layoutgraph.Node][]*OVGNode) *treeFacePlan {
	plan := &treeFacePlan{
		assignments:   make(map[*layoutgraph.Tree]treePortAssignment),
		overflowFaces: make(map[treeParentFaceKey]bool),
	}
	if g == nil || len(g.NodeToTree) == 0 {
		return plan
	}
	byFace := make(map[treeParentFaceKey][]*layoutgraph.Tree)
	var faceKeys []treeParentFaceKey
	for _, node := range g.Nodes {
		tr, ok := g.NodeToTree[node]
		if !ok || tr == nil || tr.SentinelEdge == nil {
			continue
		}
		parent := tr.SentinelNode()
		if parent == nil {
			continue
		}
		key := treeParentFaceKey{parent: parent, orientation: tr.Orientation}
		if _, exists := byFace[key]; !exists {
			faceKeys = append(faceKeys, key)
		}
		byFace[key] = append(byFace[key], tr)
	}

	for _, key := range faceKeys {
		siblings := byFace[key]
		if len(siblings) < 2 {
			continue
		}
		mismatch := false
		for _, tr := range siblings[1:] {
			if !treeEdgesShareParentStem(key.parent, siblings[0].SentinelEdge, tr.SentinelEdge) {
				mismatch = true
				break
			}
		}
		if !mismatch {
			continue
		}
		horizontal := key.orientation == geo.Left || key.orientation == geo.Right
		transverse := func(p *geo.Point) float64 {
			if horizontal {
				return p.Y
			}
			return p.X
		}
		// Sort siblings in spatial order along the parent's face so assigned
		// ports never cross each other.
		xsort.Func(siblings, func(a, b *layoutgraph.Tree) int {
			if c := cmp.Compare(transverse(a.Node.Center()), transverse(b.Node.Center())); c != 0 {
				return c
			}
			return cmp.Compare(a.SentinelEdge.IDValue(), b.SentinelEdge.IDValue())
		})

		// Partition into contiguous style/arrowhead-compatible groups so
		// identical adjacent branches can still share a clean trunk while
		// differently-styled branches get distinct symmetric ports.
		var groups [][]*layoutgraph.Tree
		for _, tr := range siblings {
			if len(groups) > 0 {
				last := groups[len(groups)-1]
				if treeEdgesShareParentStem(key.parent, last[0].SentinelEdge, tr.SentinelEdge) {
					groups[len(groups)-1] = append(last, tr)
					continue
				}
			}
			groups = append(groups, []*layoutgraph.Tree{tr})
		}

		// Collect and sort available ports on this face along the transverse axis.
		indices := key.parent.Shape.PortIndices(key.orientation)
		ports := make([]*OVGNode, 0, len(indices))
		for _, idx := range indices {
			if idx >= 0 && idx < len(portNodes[key.parent]) {
				ports = append(ports, portNodes[key.parent][idx])
			}
		}
		xsort.Func(ports, func(a, b *OVGNode) int {
			return cmp.Compare(transverse(a.Point), transverse(b.Point))
		})
		if len(ports) < len(groups) {
			plan.overflowFaces[key] = true
			continue
		}

		// Map group i in [0..G-1] symmetrically across [0..P-1].
		groupPorts := make([]*OVGNode, len(groups))
		groupChildBounds := make([][2]float64, len(groups))
		for i, grp := range groups {
			pIdx := int(math.Round(float64(i) * float64(len(ports)-1) / float64(len(groups)-1)))
			port := ports[pIdx]
			groupPorts[i] = port
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, tr := range grp {
				c := transverse(tr.Node.Center())
				lo = min(lo, c)
				hi = max(hi, c)
			}
			groupChildBounds[i] = [2]float64{lo, hi}
		}

		// When a group's child range reaches past another group's port along
		// the transverse axis, their vertical/horizontal bend spines would
		// overlap or cross at a shared midpoint corridor. Place the reaching
		// group strictly farther toward the children so the outer group turns
		// away on the parent side with zero crossings and zero collinear overlap.
		const overlapMargin = 4.0
		deeper := make([][]int, len(groups)) // deeper[a] lists groups b that a must sit farther toward children than
		for i := 0; i < len(groups); i++ {
			portI := transverse(groupPorts[i].Point)
			for j := i + 1; j < len(groups); j++ {
				portJ := transverse(groupPorts[j].Point)
				// Siblings are sorted along the transverse axis so
				// groupChildBounds[i][1] <= groupChildBounds[j][0] and portI < portJ;
				// at most one of these two reach-across cases can hold.
				if groupChildBounds[i][1] >= portJ-overlapMargin {
					deeper[i] = append(deeper[i], j)
				} else if groupChildBounds[j][0] <= portI+overlapMargin {
					deeper[j] = append(deeper[j], i)
				}
			}
		}
		depths := make([]int, len(groups))
		maxDepth := 0
		for range groups {
			updated := false
			for a, below := range deeper {
				for _, b := range below {
					if depths[a] <= depths[b] {
						depths[a] = depths[b] + 1
						maxDepth = max(maxDepth, depths[a])
						updated = true
					}
				}
			}
			if !updated {
				break
			}
		}
		offsets := make([]float64, len(groups))
		if maxDepth > 0 {
			const maxSpread = 16.0
			// Positive offset shifts toward children for Right/Bottom, and
			// negative offset shifts toward children for Left/Top.
			dirSign := 1.0
			if key.orientation == geo.Left || key.orientation == geo.Top {
				dirSign = -1.0
			}
			step := min(12.0, maxSpread*2/float64(maxDepth))
			base := -step * float64(maxDepth) / 2
			for i := range groups {
				offsets[i] = dirSign * math.Round(base+float64(depths[i])*step)
			}
		}

		for i, grp := range groups {
			for _, tr := range grp {
				plan.assignments[tr] = treePortAssignment{port: groupPorts[i], midOffset: offsets[i]}
			}
		}
	}
	return plan
}

func isSentinelEdgeSource(tree *layoutgraph.Tree) bool {
	return tree != nil && tree.SentinelEdge != nil && tree.SentinelEdge.From == tree.Node
}

// edgesCanShareStem reports whether two edges have compatible visual paint
// styles and endpoint markers to share a collinear stem segment without hiding
// one edge's color, stroke, animation, moving icon, or arrowhead behind another.
func edgesCanShareStem(a, b *layoutgraph.Edge) bool {
	if a == nil || b == nil {
		return false
	}
	if a.MovingIcon.Footprint != 0 || b.MovingIcon.Footprint != 0 {
		return false
	}
	if !a.EquivalentStyles(b) {
		return false
	}
	return a.SourceArrowhead == b.SourceArrowhead && a.TargetArrowhead == b.TargetArrowhead
}

func parentEndpointArrowhead(parent *layoutgraph.Node, e *layoutgraph.Edge) layoutgraph.Arrowhead {
	if e.From == parent {
		return e.SourceArrowhead
	}
	return e.TargetArrowhead
}

// treeEdgesShareParentStem reports whether two tree sentinel edges attached to
// the same parent node can visually share a merged trunk port and stem.
func treeEdgesShareParentStem(parent *layoutgraph.Node, a, b *layoutgraph.Edge) bool {
	if a == nil || b == nil {
		return false
	}
	if a.MovingIcon.Footprint != 0 || b.MovingIcon.Footprint != 0 {
		return false
	}
	if !a.EquivalentStyles(b) {
		return false
	}
	return parentEndpointArrowhead(parent, a) == parentEndpointArrowhead(parent, b)
}

// get the S-shaped path information for the tree node's sentinelEdge
func treeEdgePath(t *layoutgraph.Tree, portNodes map[*layoutgraph.Node][]*OVGNode, portEdges map[*OVGNode][]*layoutgraph.Edge, plan *treeFacePlan) TreeEdgePath {
	path, _ := treeEdgePathForBuild(t, portNodes, portEdges, plan, nil)
	return path
}

func treeEdgePathForBuild(t *layoutgraph.Tree, portNodes map[*layoutgraph.Node][]*OVGNode, portEdges map[*OVGNode][]*layoutgraph.Edge, plan *treeFacePlan, guard *ovgBuildGuard) (TreeEdgePath, error) {
	step := func() error {
		if guard == nil {
			return nil
		}
		return guard.step()
	}
	if err := step(); err != nil {
		return TreeEdgePath{}, err
	}
	parent := t.SentinelNode()
	child := t.Node

	parentPortIndex := parent.Shape.CenterPortIndex(t.Orientation)
	childPortIndex := child.Shape.CenterPortIndex(t.Orientation.GetOpposite())
	parentPortNode := portNodes[parent][parentPortIndex]
	childPortNode := portNodes[child][childPortIndex]
	midOffset := 0.0

	if plan != nil {
		if assigned, ok := plan.assignments[t]; ok && assigned.port != nil {
			parentPortNode = assigned.port
			midOffset = assigned.midOffset
		}
	}

	portCompatible := func(port *OVGNode) bool {
		for _, prev := range portEdges[port] {
			if !treeEdgesShareParentStem(parent, prev, t.SentinelEdge) {
				return false
			}
		}
		return true
	}

	if len(portEdges[parentPortNode]) > 0 && !portCompatible(parentPortNode) {
		var closestPort *OVGNode
		closestDistance := math.Inf(1)
		// Find a different port on the same face since styles or arrowheads differ.
		for _, portIndex := range parent.Shape.PortIndices(t.Orientation) {
			if err := step(); err != nil {
				return TreeEdgePath{}, err
			}
			port := portNodes[parent][portIndex]
			if port == parentPortNode {
				continue
			}
			if portCompatible(port) {
				distance := geo.EuclideanDistance(
					port.Point.X,
					port.Point.Y,
					childPortNode.X,
					childPortNode.Y,
				)
				if distance < closestDistance {
					closestPort = port
					closestDistance = distance
				}
			}
		}
		if closestPort != nil {
			parentPortNode = closestPort
		}
	}

	childPortNode, err := alignedPortNodeForBuild(t, parentPortNode, childPortNode, guard)
	if err != nil {
		return TreeEdgePath{}, err
	}
	// alignedPortNodeForBuild may synthesize a port so that a nearly aligned tree
	// edge stays straight. addTreeNodes canonicalizes that coordinate into the
	// OVG and records it in the child's port list. Resolve it here on subsequent
	// route lookups; otherwise child-as-source routing starts from a fresh node
	// with no OVG edges, and shared points lose their canonical owner metadata.
	for _, portNode := range portNodes[child] {
		if err := step(); err != nil {
			return TreeEdgePath{}, err
		}
		if nonNilEquals(portNode.Point, childPortNode.Point) {
			childPortNode = portNode
			break
		}
	}

	parentMidpoint, childMidpoint := treeEdgeMidpoints(parent, t.Orientation, parentPortNode.Point, childPortNode.Point, midOffset)

	// if we are the target, swap these around
	if isSentinelEdgeSource(t) {
		return TreeEdgePath{
			SourcePortNode:            childPortNode,
			TargetPortNode:            parentPortNode,
			SourceMidpoint:            childMidpoint,
			TargetMidpoint:            parentMidpoint,
			SourceOrientationToTarget: t.Orientation,
		}, nil
	} else {
		return TreeEdgePath{
			SourcePortNode:            parentPortNode,
			TargetPortNode:            childPortNode,
			SourceMidpoint:            parentMidpoint,
			TargetMidpoint:            childMidpoint,
			SourceOrientationToTarget: t.Orientation.GetOpposite(),
		}, nil
	}
}

func alignedPortNodeForBuild(tree *layoutgraph.Tree, parentPort, childPort *OVGNode, guard *ovgBuildGuard) (*OVGNode, error) {
	isWithinThreshold := func(a, b, t float64) bool {
		return math.Abs(a-b) <= t
	}
	parent := tree.SentinelNode()
	child := tree.Node
	if child.IsDiamond() {
		return childPort, nil
	}

	endOfNodeBuffer := 5.

	// in some cases, parent.center = (100.5, 100) and child.center = (100, 150)
	// however, this is just a rounding error and then we compare equality by upto 1 in difference
	nodesAreVerticallyAligned := isWithinThreshold(parent.Center().X, child.Center().X, treeChildAlignmentTolerance)
	portsAreVerticallyMisaligned := parentPort.X != childPort.X
	if tree.Orientation.IsVertical() && nodesAreVerticallyAligned && portsAreVerticallyMisaligned {
		openLo, openHi := layoutgraph.OpenSideRange(child.TopLeft.X, child.TopLeft.X+child.Width)
		lo := max(child.TopLeft.X+endOfNodeBuffer, openLo)
		hi := min(child.TopLeft.X+child.Width-endOfNodeBuffer, openHi)
		if lo < parentPort.X && parentPort.X < hi {
			if guard != nil {
				return guard.newDerivedNode(geo.NewPoint(parentPort.X, childPort.Y))
			}
			return NewOVGNode(geo.NewPoint(parentPort.X, childPort.Y)), nil
		}
	}

	nodesAreHorizontallyAligned := isWithinThreshold(parent.Center().Y, child.Center().Y, treeChildAlignmentTolerance)
	portsAreHorizontallyMisaligned := parentPort.Y != childPort.Y
	if tree.Orientation.IsHorizontal() && nodesAreHorizontallyAligned && portsAreHorizontallyMisaligned {
		openLo, openHi := layoutgraph.OpenSideRange(child.TopLeft.Y, child.TopLeft.Y+child.Height)
		lo := max(child.TopLeft.Y+endOfNodeBuffer, openLo)
		hi := min(child.TopLeft.Y+child.Height-endOfNodeBuffer, openHi)
		if lo < parentPort.Y && parentPort.Y < hi {
			if guard != nil {
				return guard.newDerivedNode(geo.NewPoint(childPort.X, parentPort.Y))
			}
			return NewOVGNode(geo.NewPoint(childPort.X, parentPort.Y)), nil
		}
	}

	return childPort, nil
}

// treeEdgeMidpoints computes the two bends in a tree edge's S-shaped route.
// The bend distance is relative to the parent, even when the child is farther
// away to accommodate an edge label.
func treeEdgeMidpoints(parent *layoutgraph.Node, treeOrientation geo.Orientation, parentPortPosition, childPortPosition *geo.Point, midOffset float64) (*geo.Point, *geo.Point) {
	parentMidpoint := new(geo.Point)
	childMidpoint := new(geo.Point)
	switch treeOrientation {
	case geo.Left:
		parentMidpoint.Y = parentPortPosition.Y
		childMidpoint.Y = childPortPosition.Y
		centerX := parent.TopLeft.X - layoutgraph.TreeParentSpacing/2 + midOffset
		parentMidpoint.X = centerX
		childMidpoint.X = centerX
	case geo.Right:
		parentMidpoint.Y = parentPortPosition.Y
		childMidpoint.Y = childPortPosition.Y
		centerX := parent.TopLeft.X + parent.Width + layoutgraph.TreeParentSpacing/2 + midOffset
		parentMidpoint.X = centerX
		childMidpoint.X = centerX
	case geo.Top:
		parentMidpoint.X = parentPortPosition.X
		childMidpoint.X = childPortPosition.X
		centerY := parent.TopLeft.Y - layoutgraph.TreeParentSpacing/2 + midOffset
		parentMidpoint.Y = centerY
		childMidpoint.Y = centerY
	case geo.Bottom:
		parentMidpoint.X = parentPortPosition.X
		childMidpoint.X = childPortPosition.X
		centerY := parent.TopLeft.Y + parent.Height + layoutgraph.TreeParentSpacing/2 + midOffset
		parentMidpoint.Y = centerY
		childMidpoint.Y = centerY
	}
	return parentMidpoint, childMidpoint
}
