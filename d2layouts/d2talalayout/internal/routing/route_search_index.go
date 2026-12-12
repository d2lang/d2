package routing

import (
	"github.com/d2lang/d2/lib/geo"
)

// The route search looks up, per relaxed OVG edge, the routes through the
// edge's endpoints (keyed by point) and whether the edge is near, crossed by
// or overlapped by a route (keyed by edge). These lookups dominated the search
// as map accesses. The structures below answer the same questions from
// slices: edges by their position in the OVG's Edges, points by a class shared
// by all OVG nodes at the same point (the same equality a geo.Point map key
// uses). Anything without a position or class falls back to the maps, so
// every answer, and the order of every route list, is the map's.

// ovgEdgeSlot is edge's position in edges, or -1 when it is not there (edges
// built outside OVG.Connect, or added after edges was taken).
func ovgEdgeSlot(edges []*OVGEdge, edge *OVGEdge) int {
	if i := int(edge.index); i < len(edges) && edges[i] == edge {
		return i
	}
	return -1
}

// ovgPointClasses numbers the distinct points of an OVG's nodes. Two nodes
// share a class exactly when their points are equal map keys.
//
// When every OVG node has node.Index == i and its point resolves in
// ovg.OccupiedPoints to an active node in ovg.Nodes (the standard case for
// every built OVG, even when tunnels or centers coincide at a point), direct
// mode indexes classSlot directly by node.Index without allocating nodeClass
// or classOf. Duplicate nodes sharing a point are linked in the small peers
// map so addRouteAtPoint mirrors the first slot assignment to every peer.
type ovgPointClasses struct {
	ovg       *OVG
	nodes     []*OVGNode
	nodeClass []int32
	classOf   map[geo.Point]int32
	peers     map[int32][]int32
	count     int
	direct    bool
}

func newOVGPointClasses(ovg *OVG) *ovgPointClasses {
	nodes := ovg.Nodes
	if len(ovg.OccupiedPoints) > 0 || len(nodes) == 0 {
		direct := true
		var peers map[int32][]int32
		for i, node := range nodes {
			if node == nil || node.Point == nil || node.Index != i {
				direct = false
				break
			}
			occ, ok := ovg.OccupiedPoints[*node.Point]
			if !ok || occ == nil {
				direct = false
				break
			}
			if occ != node {
				j := occ.Index
				if j < 0 || j >= len(nodes) || nodes[j] != occ {
					direct = false
					break
				}
				if peers == nil {
					peers = make(map[int32][]int32)
				}
				peers[int32(j)] = append(peers[int32(j)], int32(i))
			}
		}
		if direct {
			return &ovgPointClasses{
				ovg:    ovg,
				nodes:  nodes,
				peers:  peers,
				count:  len(nodes),
				direct: true,
			}
		}
	}
	classes := &ovgPointClasses{
		ovg:       ovg,
		nodes:     nodes,
		nodeClass: make([]int32, len(nodes)),
		classOf:   make(map[geo.Point]int32, len(nodes)),
	}
	for i, node := range nodes {
		class, ok := classes.classOf[*node.Point]
		if !ok {
			class = int32(len(classes.classOf))
			classes.classOf[*node.Point] = class
		}
		classes.nodeClass[i] = class
	}
	classes.count = len(classes.classOf)
	return classes
}

func (classes *ovgPointClasses) numClasses() int {
	if classes == nil {
		return 0
	}
	return classes.count
}

// pointClassesFor returns the point classes of ovg, shared by the routers of
// one OVG when shared is not nil. They are read-only once built.
func pointClassesFor(ovg *OVG, shared *ovgRouterShared) *ovgPointClasses {
	if shared != nil && shared.classes != nil && shared.classes.ovg == ovg && len(shared.classes.nodes) == len(ovg.Nodes) {
		return shared.classes
	}
	classes := newOVGPointClasses(ovg)
	if shared != nil {
		shared.classes = classes
	}
	return classes
}

// classOfPoint is the class of point, or -1 when no OVG node is there.
func (classes *ovgPointClasses) classOfPoint(point geo.Point) int32 {
	if classes == nil {
		return -1
	}
	if classes.direct {
		if node, ok := classes.ovg.OccupiedPoints[point]; ok && node != nil {
			if i := node.Index; i >= 0 && i < len(classes.nodes) && classes.nodes[i] == node {
				return int32(i)
			}
		}
		return -1
	}
	if class, ok := classes.classOf[point]; ok {
		return class
	}
	return -1
}

// classOfNode is classOfPoint(*node.Point) without the map when node is the
// OVG node at its Index.
func (classes *ovgPointClasses) classOfNode(node *OVGNode) int32 {
	if classes == nil {
		return -1
	}
	if i := node.Index; i >= 0 && i < len(classes.nodes) && classes.nodes[i] == node {
		if classes.direct {
			return int32(i)
		}
		return classes.nodeClass[i]
	}
	return classes.classOfPoint(*node.Point)
}

// routesAtClass returns the routes recorded at a point class (nil if none).
func (router *ovgEdgeRouter) routesAtClass(class int32) []*Route {
	if slot := router.classSlot[class]; slot != 0 {
		return router.classRoutes[slot-1]
	}
	return nil
}

// routesAtNode is the former pointToRoute[*node.Point].
func (router *ovgEdgeRouter) routesAtNode(node *OVGNode) []*Route {
	if class := router.classes.classOfNode(node); class >= 0 {
		return router.routesAtClass(class)
	}
	return router.pointToRoute[*node.Point]
}

// addRouteAtPoint is the former pointToRoute[point] = append(..., route).
func (router *ovgEdgeRouter) addRouteAtPoint(point geo.Point, route *Route) {
	class := router.classes.classOfPoint(point)
	if class < 0 {
		if router.pointToRoute == nil {
			router.pointToRoute = make(map[geo.Point][]*Route)
		}
		router.pointToRoute[point] = append(router.pointToRoute[point], route)
		return
	}
	slot := router.classSlot[class]
	if slot == 0 {
		router.classRoutes = append(router.classRoutes, append(router.allocRouteSlice(), route))
		slot = int32(len(router.classRoutes))
		router.classSlot[class] = slot
		if router.classes.peers != nil {
			for _, peer := range router.classes.peers[class] {
				router.classSlot[peer] = slot
			}
		}
		return
	}
	router.classRoutes[slot-1] = append(router.classRoutes[slot-1], route)
}

const (
	routeEdgeNearby     uint8 = 1
	routeEdgeOverlapped uint8 = 2
	routeEdgeCrossed    uint8 = 4
)

func (router *ovgEdgeRouter) edgeSlot(edge *OVGEdge) int {
	if router.crossings == nil {
		return -1
	}
	return ovgEdgeSlot(router.crossings.edges, edge)
}

// markNearbyEdge is the former hasNearbyEdge[edge] = struct{}{}.
func (router *ovgEdgeRouter) markNearbyEdge(edge *OVGEdge) {
	if slot := router.edgeSlot(edge); slot >= 0 {
		router.edgeFlags[slot] |= routeEdgeNearby
		return
	}
	if router.hasNearbyEdge == nil {
		router.hasNearbyEdge = make(map[*OVGEdge]struct{})
	}
	router.hasNearbyEdge[edge] = struct{}{}
}

// isNearbyEdge is the former hasNearbyEdge[edge] membership test.
func (router *ovgEdgeRouter) isNearbyEdge(edge *OVGEdge) bool {
	if slot := router.edgeSlot(edge); slot >= 0 {
		return router.edgeFlags[slot]&routeEdgeNearby != 0
	}
	_, ok := router.hasNearbyEdge[edge]
	return ok
}

// addOverlappingRoute appends route to the edge's dense overlap slice when
// slot-indexed, falling back to overlappingRoutes only for edges outside the
// OVG edge array or routers without overlapSlot initialized.
func (router *ovgEdgeRouter) addOverlappingRoute(edge *OVGEdge, route *Route) {
	if slot := router.edgeSlot(edge); slot >= 0 {
		router.edgeFlags[slot] |= routeEdgeOverlapped
		if slot < len(router.overlapSlot) {
			idx := router.overlapSlot[slot]
			if idx == 0 {
				router.overlapRoutes = append(router.overlapRoutes, append(router.allocRouteSlice(), route))
				router.overlapSlot[slot] = int32(len(router.overlapRoutes))
				return
			}
			router.overlapRoutes[idx-1] = append(router.overlapRoutes[idx-1], route)
			return
		}
	}
	if router.overlappingRoutes == nil {
		router.overlappingRoutes = make(map[*OVGEdge][]*Route)
	}
	router.overlappingRoutes[edge] = append(router.overlappingRoutes[edge], route)
}

// overlappingRoutesOf is the former overlappingRoutes[edge].
func (router *ovgEdgeRouter) overlappingRoutesOf(edge *OVGEdge) []*Route {
	if slot := router.edgeSlot(edge); slot >= 0 {
		if router.edgeFlags[slot]&routeEdgeOverlapped == 0 {
			return nil
		}
		if slot < len(router.overlapSlot) {
			if idx := router.overlapSlot[slot]; idx != 0 {
				return router.overlapRoutes[idx-1]
			}
			return nil
		}
	}
	return router.overlappingRoutes[edge]
}
