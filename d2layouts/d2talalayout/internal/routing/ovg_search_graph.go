package routing

import (
	"sync"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
	"github.com/d2lang/d2/lib/geo"
)

const (
	ovgNodeFlagPort      uint8 = 1 << 0
	ovgNodeFlagCenter    uint8 = 1 << 1
	ovgNodeFlagContainer uint8 = 1 << 2
	ovgNodeFlagNearPort  uint8 = 1 << 3
	ovgNodeFlagTunnel    uint8 = 1 << 4

	// 25 bits for toIdx (up to 33.5M nodes), 5 bits for target node flags,
	// 2 bits for edge axis orientation (horizontal / vertical).
	ovgAdjIdxMask   uint32 = 0x01ffffff
	ovgAdjFlagShift uint32 = 25
	ovgAdjFlagMask  uint32 = 0x1f
	ovgAdjFlagHoriz uint32 = 1 << 30
	ovgAdjFlagVert  uint32 = 1 << 31
)

// ovgSearchAdj is one directed adjacency entry in the flat CSR representation
// of an immutable OVG. Exactly 16 bytes (4 entries = all 4 grid neighbors per
// 64B cache line!) and pointer-free so Go allocates it in noscan memory.
type ovgSearchAdj struct {
	toIdxFlags uint32  // (vert<<31) | (horiz<<30) | (flags<<25) | toIdx
	edgeIdx    int32   // dense slot in ovg.Edges, or -1 if absent
	distance   float64 // precomputed edge.Distance
}

// ovgSearchNode packs all read-only per-node metadata accessed during Dijkstra
// into a single 32-byte pointer-free struct (4 nodes per 128B cache line) so
// popping a node pulls coordinates, CSR slice bounds, flags, and container ID
// in one cache-line load instead of four separate arrays.
type ovgSearchNode struct {
	x           float64
	y           float64
	adjStart    uint32
	adjEnd      uint32
	containerID uint16 // 0 = nil container, 1..len(containers)-1 = dense container index
	flags       uint8
	run         [2]uint16 // vertical and horizontal runs for the turn bound
}

// ovgSearchGraph is the compact, pointer-free CSR view of an OVG, built lazily
// once on the first Dijkstra search, shared read-only across all edges and
// route flavor workers, and pooled across OVGs.
type ovgSearchGraph struct {
	turnGraph
	nodes      []ovgSearchNode
	adjEdges   []ovgSearchAdj
	containers []*layoutgraph.Node // containers[0] == nil, cleared before returning to pool
	edgeCount  int
}

var ovgSearchGraphPool = typedpool.New(func() *ovgSearchGraph {
	return &ovgSearchGraph{}
})

var (
	hotSearchGraphMu   sync.Mutex
	hotSearchGraphFree []*ovgSearchGraph
)

func getOVGSearchGraph() *ovgSearchGraph {
	if maxHotSearchScratches > 0 {
		hotSearchGraphMu.Lock()
		if n := len(hotSearchGraphFree); n > 0 {
			sg := hotSearchGraphFree[n-1]
			hotSearchGraphFree[n-1] = nil
			hotSearchGraphFree = hotSearchGraphFree[:n-1]
			hotSearchGraphMu.Unlock()
			return sg
		}
		hotSearchGraphMu.Unlock()
	}
	return ovgSearchGraphPool.Get()
}

func putOVGSearchGraph(sg *ovgSearchGraph) {
	if sg == nil {
		return
	}
	clear(sg.containers)
	sg.containers = sg.containers[:0]
	if cap(sg.nodes) > maxPooledRouteSearchNodes || cap(sg.adjEdges) > maxPooledRouteSearchEdges*2 {
		return
	}
	if maxHotSearchScratches > 0 {
		hotSearchGraphMu.Lock()
		if len(hotSearchGraphFree) < maxHotSearchScratches {
			hotSearchGraphFree = append(hotSearchGraphFree, sg)
			hotSearchGraphMu.Unlock()
			return
		}
		hotSearchGraphMu.Unlock()
	}
	ovgSearchGraphPool.Put(sg)
}

func buildOVGSearchGraph(g *OVG, pooled bool) *ovgSearchGraph {
	nodes := g.Nodes
	v := len(nodes)
	edges := g.Edges
	totalAdj := 0
	for _, n := range nodes {
		totalAdj += len(n.Edges)
	}
	var sg *ovgSearchGraph
	if pooled {
		sg = getOVGSearchGraph()
	} else {
		sg = &ovgSearchGraph{}
	}
	if cap(sg.nodes) < v {
		sg.nodes = make([]ovgSearchNode, v)
	} else {
		sg.nodes = sg.nodes[:v]
	}
	if cap(sg.adjEdges) < totalAdj {
		sg.adjEdges = make([]ovgSearchAdj, totalAdj)
	} else {
		sg.adjEdges = sg.adjEdges[:totalAdj]
	}
	sg.edgeCount = len(edges)
	containers := sg.containers[:0]
	containers = append(containers, nil) // ID 0 == nil container
	var containerMap map[*layoutgraph.Node]uint16
	var lastContainer *layoutgraph.Node
	var lastCID uint16

	sgNodes := sg.nodes
	for i, n := range nodes {
		var flags uint8
		if n.isPort() {
			flags |= ovgNodeFlagPort
		}
		if n.IsNodeCenter {
			flags |= ovgNodeFlagCenter
		}
		var cid uint16
		if c := n.Container; c != nil {
			flags |= ovgNodeFlagContainer
			if c == lastContainer {
				cid = lastCID
			} else if containerMap != nil {
				if id, ok := containerMap[c]; ok {
					cid = id
				} else if len(containers) < 65535 {
					cid = uint16(len(containers))
					containers = append(containers, c)
					containerMap[c] = cid
				} else {
					cid = 65535
				}
				lastContainer, lastCID = c, cid
			} else {
				found := false
				for idx := 1; idx < len(containers); idx++ {
					if containers[idx] == c {
						cid = uint16(idx)
						found = true
						break
					}
				}
				if !found {
					cid = uint16(len(containers))
					containers = append(containers, c)
					if len(containers) > 16 {
						containerMap = make(map[*layoutgraph.Node]uint16, 32)
						for idx := 1; idx < len(containers); idx++ {
							containerMap[containers[idx]] = uint16(idx)
						}
					}
				}
				lastContainer, lastCID = c, cid
			}
		}
		if n.hasNearPort() {
			flags |= ovgNodeFlagNearPort
		}
		if n.IsTunnel {
			flags |= ovgNodeFlagTunnel
		}
		sgNodes[i] = ovgSearchNode{
			x:           n.Point.X,
			y:           n.Point.Y,
			containerID: cid,
			flags:       flags,
		}
	}
	sg.containers = containers
	cursor := uint32(0)
	for i, n := range nodes {
		sn := &sgNodes[i]
		sn.adjStart = cursor
		nx, ny := sn.x, sn.y
		for _, e := range n.Edges {
			adj := n.adjacent(e)
			adjIdx := adj.Index
			var adjFlags uint8
			var ax, ay float64
			if adjIdx >= 0 && adjIdx < v {
				an := &sgNodes[adjIdx]
				adjFlags = an.flags
				ax, ay = an.x, an.y
			} else {
				ax, ay = adj.Point.X, adj.Point.Y
				if adj.isPort() {
					adjFlags |= ovgNodeFlagPort
				}
				if adj.IsNodeCenter {
					adjFlags |= ovgNodeFlagCenter
				}
				if adj.Container != nil {
					adjFlags |= ovgNodeFlagContainer
				}
				if adj.hasNearPort() {
					adjFlags |= ovgNodeFlagNearPort
				}
				if adj.IsTunnel {
					adjFlags |= ovgNodeFlagTunnel
				}
			}
			packed := (uint32(adjFlags) << ovgAdjFlagShift) | (uint32(adjIdx) & ovgAdjIdxMask)
			if ay == ny {
				packed |= ovgAdjFlagHoriz
			}
			if ax == nx {
				packed |= ovgAdjFlagVert
			}
			eIdx := int32(-1)
			if idx := int(e.index); idx >= 0 && idx < len(edges) && edges[idx] == e {
				eIdx = int32(idx)
			}
			sg.adjEdges[cursor] = ovgSearchAdj{
				toIdxFlags: packed,
				edgeIdx:    eIdx,
				distance:   e.Distance,
			}
			cursor++
		}
		sn.adjEnd = cursor
	}
	sg.ends = sg.ends[:0]
	if g.immutable {
		sg.buildRuns()
	}
	return sg
}

// getSearchGraph returns the CSR search view for g, caching it once when g is
// an immutable built OVG (and rebuilding for synthetic mutable test OVGs).
func (g *OVG) getSearchGraph() *ovgSearchGraph {
	if g.immutable {
		g.searchGraphOnce.Do(func() {
			g.searchGraph = buildOVGSearchGraph(g, true)
		})
		return g.searchGraph
	}
	return buildOVGSearchGraph(g, false)
}

// releaseSearchGraph returns the cached CSR view to the pool after all flavor
// workers have finished routing on g.
func (g *OVG) releaseSearchGraph() {
	if g == nil || g.searchGraph == nil {
		return
	}
	sg := g.searchGraph
	g.searchGraph = nil
	g.searchGraphOnce = sync.Once{}
	putOVGSearchGraph(sg)
}

// pointWithinBoxClearance reports whether the Euclidean distance from (px, py)
// to the axis-aligned box [x1, x2] x [y1, y2] is <= clearance, matching
// OVGNode.distanceToBoundary(node) <= clearance bit-for-bit.
func pointWithinBoxClearance(px, py, x1, y1, x2, y2, clearance float64) bool {
	if px-x2 > clearance || x1-px > clearance || py-y2 > clearance || y1-py > clearance {
		return false
	}
	left := x2 < px
	right := px < x1
	top := y2 < py
	bottom := py < y1
	var dist float64
	if top && left {
		dist = geo.EuclideanDistance(px, py, x2, y2)
	} else if left && bottom {
		dist = geo.EuclideanDistance(px, py, x2, y1)
	} else if bottom && right {
		dist = geo.EuclideanDistance(px, py, x1, y1)
	} else if right && top {
		dist = geo.EuclideanDistance(px, py, x1, y2)
	} else if left {
		dist = px - x2
	} else if right {
		dist = x1 - px
	} else if bottom {
		dist = y1 - py
	} else if top {
		dist = py - y2
	}
	return dist <= clearance
}
