package routing

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

type OVGNode struct {
	*geo.Point                   // 8 bytes
	Edges      []*OVGEdge        // 24 bytes
	Container  *layoutgraph.Node // 8 bytes
	// Fast inline slot for the single-owner port case (>99.9% of ports);
	// portOwnersByNode is allocated only when >= 2 graph nodes share a port.
	portOwner        *layoutgraph.Node
	portOwnersByNode map[*layoutgraph.Node]ovgPortMetadata
	// Fast inline slots for up to 2 near-port owners (e.g. corridor between
	// two shapes); IsNearPort is allocated only on >= 3 near-port owners.
	nearPort0     *layoutgraph.Node
	nearPort1     *layoutgraph.Node
	IsNearPort    map[*layoutgraph.Node]struct{}
	Index         int
	portMeta      ovgPortMetadata
	nearPortCount uint8 // 0, 1, 2 inline; 3 = spilled to IsNearPort map
	IsNodeCenter  bool
	IsTunnel      bool
}

type ovgPortMetadata struct {
	directions   portDirectionSet
	isCenterPort bool
}

// A rounded OVG coordinate can represent more than one side of the same node.
// A 1x1 square, for example, has top and left snap points at the same point.
// Keep every valid role instead of letting the last side overwrite the first.
type portDirectionSet uint16

func newPortDirectionSet(direction geo.Orientation) portDirectionSet {
	if direction < geo.TopLeft || direction > geo.NONE {
		return 0
	}
	return 1 << uint(direction)
}

func (directions portDirectionSet) has(direction geo.Orientation) bool {
	return directions&newPortDirectionSet(direction) != 0
}

// allowsStep checks the direction from a port to its neighbor. A rounded
// port can stand for multiple sides. Overlapping endpoints only constrain
// the axis. Unspecified and non-cardinal directions are unrestricted.
func (d portDirectionSet) allowsStep(x, y, nextX, nextY float64, overlap bool) bool {
	const vertical = 1<<geo.Top | 1<<geo.Bottom
	const horizontal = 1<<geo.Left | 1<<geo.Right
	const cardinal = vertical | horizontal
	const valid = (1 << (geo.NONE + 1)) - (1 << geo.TopLeft)
	if d == 0 || d&(valid&^cardinal) != 0 {
		return true
	}
	if overlap {
		return nextY != y && d&vertical != 0 || nextX != x && d&horizontal != 0
	}
	return nextY < y && d.has(geo.Top) || nextY > y && d.has(geo.Bottom) ||
		nextX < x && d.has(geo.Left) || nextX > x && d.has(geo.Right)
}

// any reports whether predicate accepts at least one represented direction.
// Empty metadata is unrestricted and therefore behaves like NONE.
func (directions portDirectionSet) any(predicate func(geo.Orientation) bool) bool {
	if directions == 0 {
		return predicate(geo.NONE)
	}
	for direction := geo.TopLeft; direction <= geo.NONE; direction++ {
		if directions.has(direction) && predicate(direction) {
			return true
		}
	}
	return false
}

func (directions portDirectionSet) transformed(transform func(geo.Orientation) geo.Orientation) portDirectionSet {
	var transformed portDirectionSet
	directions.any(func(direction geo.Orientation) bool {
		transformed |= newPortDirectionSet(transform(direction))
		return false
	})
	return transformed
}

func NewOVGNode(p *geo.Point) *OVGNode {
	// Edges grows lazily. A large share of candidate visibility nodes are
	// rejected before connection, so eagerly allocating four slots here creates
	// substantial garbage without helping surviving nodes.
	return &OVGNode{Point: p}
}

func (n *OVGNode) addNearPort(owner *layoutgraph.Node) {
	switch n.nearPortCount {
	case 0:
		if n.IsNearPort != nil {
			n.IsNearPort[owner] = struct{}{}
			return
		}
		n.nearPort0 = owner
		n.nearPortCount = 1
	case 1:
		if n.nearPort0 == owner {
			return
		}
		n.nearPort1 = owner
		n.nearPortCount = 2
	case 2:
		if n.nearPort0 == owner || n.nearPort1 == owner {
			return
		}
		m := make(map[*layoutgraph.Node]struct{}, 4)
		m[n.nearPort0] = struct{}{}
		m[n.nearPort1] = struct{}{}
		m[owner] = struct{}{}
		n.IsNearPort = m
		n.nearPortCount = 3
	default:
		n.IsNearPort[owner] = struct{}{}
	}
}

func (n *OVGNode) hasNearPort() bool {
	return n.nearPortCount > 0 || len(n.IsNearPort) > 0
}

func (n *OVGNode) isNearPortOf(owner *layoutgraph.Node) bool {
	switch n.nearPortCount {
	case 0:
		if n.IsNearPort == nil {
			return false
		}
		_, ok := n.IsNearPort[owner]
		return ok
	case 1:
		return n.nearPort0 == owner
	case 2:
		return n.nearPort0 == owner || n.nearPort1 == owner
	default:
		_, ok := n.IsNearPort[owner]
		return ok
	}
}

func (n *OVGNode) addPortMetadata(owner *layoutgraph.Node, added ovgPortMetadata) {
	if owner == nil {
		return
	}
	if n.portOwnersByNode == nil {
		if n.portOwner == nil {
			n.portOwner = owner
			n.portMeta = added
			return
		}
		if n.portOwner == owner {
			n.portMeta.directions |= added.directions
			n.portMeta.isCenterPort = n.portMeta.isCenterPort || added.isCenterPort
			return
		}
		n.portOwnersByNode = make(map[*layoutgraph.Node]ovgPortMetadata, 2)
		n.portOwnersByNode[n.portOwner] = n.portMeta
	}
	metadata := n.portOwnersByNode[owner]
	metadata.directions |= added.directions
	metadata.isCenterPort = metadata.isCenterPort || added.isCenterPort
	n.portOwnersByNode[owner] = metadata
}

func (n *OVGNode) addPortOwner(owner *layoutgraph.Node, direction geo.Orientation, isCenterPort bool) {
	n.addPortMetadata(owner, ovgPortMetadata{
		directions:   newPortDirectionSet(direction),
		isCenterPort: isCenterPort,
	})
}

func (n *OVGNode) setCenterPort(owner *layoutgraph.Node) {
	if owner == nil {
		return
	}
	if n.portOwnersByNode == nil {
		if n.portOwner == owner {
			n.portMeta.isCenterPort = true
		}
		return
	}
	metadata, ok := n.portOwnersByNode[owner]
	if !ok {
		return
	}
	metadata.isCenterPort = true
	n.portOwnersByNode[owner] = metadata
}

func (n *OVGNode) portMetadataFor(owner *layoutgraph.Node) (ovgPortMetadata, bool) {
	if n.portOwnersByNode == nil {
		if owner != nil && n.portOwner == owner {
			return n.portMeta, true
		}
		return ovgPortMetadata{}, false
	}
	metadata, ok := n.portOwnersByNode[owner]
	return metadata, ok
}

func (n *OVGNode) isPort() bool {
	return n.portOwner != nil || len(n.portOwnersByNode) > 0
}

func (n *OVGNode) isPortOf(owner *layoutgraph.Node) bool {
	if n.portOwnersByNode == nil {
		return owner != nil && n.portOwner == owner
	}
	_, ok := n.portOwnersByNode[owner]
	return ok
}

func (n *OVGNode) portDirectionsFor(owner *layoutgraph.Node) (portDirectionSet, bool) {
	metadata, ok := n.portMetadataFor(owner)
	return metadata.directions, ok
}

func (n *OVGNode) hasPortDirection(owner *layoutgraph.Node, direction geo.Orientation) bool {
	directions, ok := n.portDirectionsFor(owner)
	return ok && directions.has(direction)
}

func (n *OVGNode) portDirectionsForObstacle(owner *layoutgraph.Node) portDirectionSet {
	directions, _ := n.portDirectionsFor(owner)
	return directions
}

func (n *OVGNode) setPortDirections(owner *layoutgraph.Node, directions portDirectionSet) {
	if owner == nil {
		return
	}
	if n.portOwnersByNode == nil {
		if n.portOwner == owner {
			n.portMeta.directions = directions
		}
		return
	}
	metadata, ok := n.portOwnersByNode[owner]
	if !ok {
		return
	}
	metadata.directions = directions
	n.portOwnersByNode[owner] = metadata
}

func (n *OVGNode) isCenterPortOf(owner *layoutgraph.Node) bool {
	metadata, ok := n.portMetadataFor(owner)
	return ok && metadata.isCenterPort
}

func (n *OVGNode) portOwnerCount() int {
	if n.portOwnersByNode != nil {
		return len(n.portOwnersByNode)
	}
	if n.portOwner != nil {
		return 1
	}
	return 0
}

func (n *OVGNode) forEachPortOwner(fn func(owner *layoutgraph.Node, metadata ovgPortMetadata) bool) {
	if n.portOwnersByNode == nil {
		if n.portOwner != nil {
			fn(n.portOwner, n.portMeta)
		}
		return
	}
	for owner, metadata := range n.portOwnersByNode {
		if !fn(owner, metadata) {
			return
		}
	}
}

func (n *OVGNode) isTablePort() (table bool) {
	n.forEachPortOwner(func(owner *layoutgraph.Node, _ ovgPortMetadata) bool {
		table = owner.IsTable()
		return !table
	})
	return table
}

func (n *OVGNode) portOwners() map[*layoutgraph.Node]ovgPortMetadata {
	if n.portOwnersByNode != nil {
		return n.portOwnersByNode
	}
	if n.portOwner == nil {
		return nil
	}
	return map[*layoutgraph.Node]ovgPortMetadata{n.portOwner: n.portMeta}
}

func (n *OVGNode) sharesPortOwner(other *OVGNode) bool {
	if n == nil || other == nil {
		return false
	}
	if n.portOwner == nil && len(n.portOwnersByNode) == 0 {
		return false
	}
	if other.portOwner == nil && len(other.portOwnersByNode) == 0 {
		return false
	}
	if n.portOwnersByNode == nil {
		return other.isPortOf(n.portOwner)
	}
	if other.portOwnersByNode == nil {
		_, ok := n.portOwnersByNode[other.portOwner]
		return ok
	}
	for owner := range n.portOwnersByNode {
		if _, ok := other.portOwnersByNode[owner]; ok {
			return true
		}
	}
	return false
}

func (node *OVGNode) addEdge(e *OVGEdge) {
	if node.Edges == nil {
		// Most nodes get two to four edges; start there instead of growing
		// through capacities 1 and 2. Only addEdge appends to Edges (OVG
		// Connect gives a node its first four slots from a chunk).
		node.Edges = make([]*OVGEdge, 0, 4)
	}
	node.Edges = append(node.Edges, e)
}

func (n *OVGNode) adjacent(e *OVGEdge) *OVGNode {
	if n == e.From {
		return e.To
	}
	return e.From
}

func (n *OVGNode) Adjacent(edge *OVGEdge) *OVGNode { return n.adjacent(edge) }

func (nodeA *OVGNode) distanceToBoundary(nodeB *layoutgraph.Node) float64 {
	x1 := nodeA.Point.X
	y1 := nodeA.Point.Y

	x2 := nodeB.TopLeft.X
	y2 := nodeB.TopLeft.Y
	x2b := nodeB.TopLeft.X + nodeB.Width
	y2b := nodeB.TopLeft.Y + nodeB.Height

	left := x2b < x1
	right := x1 < x2
	top := y2b < y1
	bottom := y1 < y2

	if top && left {
		return geo.EuclideanDistance(x1, y1, x2b, y2b)
	} else if left && bottom {
		return geo.EuclideanDistance(x1, y1, x2b, y2)
	} else if bottom && right {
		return geo.EuclideanDistance(x1, y1, x2, y2)
	} else if right && top {
		return geo.EuclideanDistance(x1, y1, x2, y2b)
	} else if left {
		return x1 - x2b
	} else if right {
		return x2 - x1
	} else if bottom {
		return y2 - y1
	} else if top {
		return y1 - y2b
	} else {
		return 0
	}
}
