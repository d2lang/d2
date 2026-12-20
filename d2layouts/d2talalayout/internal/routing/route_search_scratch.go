package routing

import (
	"errors"
	"sync"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
	"github.com/d2lang/d2/lib/geo"
)

// OVG indices occupy at most 25 bits (ovgAdjIdxMask). Keep a tag on a
// tied predecessor without enlarging the state or changing its -1 sentinel.
const (
	tiedHop    int32 = 1 << 30 // traceback may depend on FIFO order
	tiedReturn int32 = 1 << 29 // expansion may depend on which reversal is forbidden
	viaReturn  int32 = 1 << 28 // optimistic path through a disputed reversal
	hopIndex   int32 = int32(ovgAdjIdxMask)
)

var errDistanceOrder = errors.New("traceback needs distance order")

// searchNodeState holds all per-OVG-node Dijkstra state in one 32-byte
// power-of-two pointer-free struct (two structs per 64B cache line, never
// splits a line, zero GC scanning, zero write barriers). Touch membership is
// tracked separately in an L1-resident bitset (1 bit per node).
type searchNodeState struct {
	verticalDistance   float64
	horizontalDistance float64
	verticalHop        int32 // OVGNode.Index with optional tags, -1 = nil
	horizontalHop      int32 // OVGNode.Index with optional tags, -1 = nil
	verticalEntry      int32 // searchPriorityQueue entryID, -1 = nil
	horizontalEntry    int32 // searchPriorityQueue entryID, -1 = nil
}

// maxPooledRouteSearchEdges bounds per-edge pooled slices (an orthogonal grid
// has roughly 2x edges per node, plus center-to-port edges).
const maxPooledRouteSearchEdges = maxPooledRouteSearchNodes * 4

const routeSliceSlabChunk = 512

// routeSearchScratch is the pooled storage of one flavor router: its flat
// pointer-free node state array + bitset, pointer-free priority queue,
// per-router dense edge/class index slices (all noscan), reusable route list
// storage, and reusable per-search port maps.
type routeSearchScratch struct {
	barriers         barrierScratch
	turns            turnScratch
	states           []searchNodeState
	touchedBits      []uint64
	queue            searchPriorityQueue
	occupiedEdges    []*layoutgraph.Edge
	overlappingEdges []*layoutgraph.Edge
	edgeFlags        []uint8
	classSlot        []int32
	overlapSlot      []int32
	crossedSlots     []uint16
	markedSlotsGen   []uint32
	classRoutes      [][]*Route
	overlapRoutes    [][]*Route
	routeSlab        []*Route
	routeSlabPos     int

	// Reusable per-search maps for usedPorts (cleared before each search and on release).
	sourcePortsUsed              map[geo.Point]bool
	targetPortsUsed              map[geo.Point]bool
	duplicateSourcePortsUsed     map[geo.Point]bool
	duplicateTargetPortsUsed     map[geo.Point]bool
	sharedClusterSourcePortsUsed map[geo.Point]bool
	sharedClusterTargetPortsUsed map[geo.Point]bool
}

var routeSearchScratchPool = typedpool.New(func() *routeSearchScratch {
	return &routeSearchScratch{}
})

// Small bounded free list on native targets so hot search scratches survive
// GC cycles instead of being dropped by sync.Pool every few milliseconds.
// Bounded tightly by maxHotSearchScratches (0 on wasm/tinygo).
var (
	hotScratchMu   sync.Mutex
	hotScratchFree []*routeSearchScratch
)

func getRouteSearchScratch() *routeSearchScratch {
	if maxHotSearchScratches > 0 {
		hotScratchMu.Lock()
		if n := len(hotScratchFree); n > 0 {
			s := hotScratchFree[n-1]
			hotScratchFree[n-1] = nil
			hotScratchFree = hotScratchFree[:n-1]
			hotScratchMu.Unlock()
			return s
		}
		hotScratchMu.Unlock()
	}
	return routeSearchScratchPool.Get()
}

func putRouteSearchScratch(scratch *routeSearchScratch) {
	if maxHotSearchScratches > 0 {
		hotScratchMu.Lock()
		if len(hotScratchFree) < maxHotSearchScratches {
			hotScratchFree = append(hotScratchFree, scratch)
			hotScratchMu.Unlock()
			return
		}
		hotScratchMu.Unlock()
	}
	routeSearchScratchPool.Put(scratch)
}

// retainable reports whether the scratch is small enough to pool.
func (scratch *routeSearchScratch) retainable() bool {
	if cap(scratch.barriers.points) > maxPooledRouteSearchNodes {
		return false
	}
	for _, bucket := range scratch.barriers.buckets {
		if cap(bucket) > maxPooledRouteSearchNodes {
			return false
		}
	}
	return cap(scratch.states) <= maxPooledRouteSearchNodes &&
		scratch.queue.storage() <= maxPooledRouteSearchNodes &&
		cap(scratch.classSlot) <= maxPooledRouteSearchNodes &&
		cap(scratch.classRoutes) <= maxPooledRouteSearchNodes &&
		cap(scratch.edgeFlags) <= maxPooledRouteSearchEdges &&
		cap(scratch.overlapSlot) <= maxPooledRouteSearchEdges &&
		cap(scratch.overlapRoutes) <= maxPooledRouteSearchEdges &&
		cap(scratch.crossedSlots) <= maxPooledRouteSearchEdges &&
		cap(scratch.markedSlotsGen) <= maxPooledRouteSearchEdges
}

// searchScratch returns the router's scratch, taking one from the pool on
// first use.
func (router *ovgEdgeRouter) searchScratch() *routeSearchScratch {
	if router.scratch == nil {
		router.scratch = getRouteSearchScratch()
	}
	return router.scratch
}

// allocRouteSlice returns a zero-length, capacity-2 []*Route carved from the
// scratch slab so common 1-2 route point/overlap lists do not allocate per key.
func (router *ovgEdgeRouter) allocRouteSlice() []*Route {
	scratch := router.scratch
	if scratch == nil {
		return make([]*Route, 0, 2)
	}
	if scratch.routeSlabPos+2 > len(scratch.routeSlab) {
		scratch.routeSlab = make([]*Route, routeSliceSlabChunk)
		scratch.routeSlabPos = 0
	}
	pos := scratch.routeSlabPos
	scratch.routeSlabPos = pos + 2
	return scratch.routeSlab[pos : pos : pos+2]
}

func (scratch *routeSearchScratch) borrowUsedPortMaps() (
	sourcePortsUsed map[geo.Point]bool,
	targetPortsUsed map[geo.Point]bool,
	duplicateSourcePortsUsed map[geo.Point]bool,
	duplicateTargetPortsUsed map[geo.Point]bool,
	sharedClusterSourcePortsUsed map[geo.Point]bool,
	sharedClusterTargetPortsUsed map[geo.Point]bool,
) {
	if scratch.sourcePortsUsed == nil {
		scratch.sourcePortsUsed = make(map[geo.Point]bool, 8)
		scratch.targetPortsUsed = make(map[geo.Point]bool, 8)
		scratch.duplicateSourcePortsUsed = make(map[geo.Point]bool, 4)
		scratch.duplicateTargetPortsUsed = make(map[geo.Point]bool, 4)
		scratch.sharedClusterSourcePortsUsed = make(map[geo.Point]bool, 4)
		scratch.sharedClusterTargetPortsUsed = make(map[geo.Point]bool, 4)
	} else {
		clear(scratch.sourcePortsUsed)
		clear(scratch.targetPortsUsed)
		clear(scratch.duplicateSourcePortsUsed)
		clear(scratch.duplicateTargetPortsUsed)
		clear(scratch.sharedClusterSourcePortsUsed)
		clear(scratch.sharedClusterTargetPortsUsed)
	}
	return scratch.sourcePortsUsed,
		scratch.targetPortsUsed,
		scratch.duplicateSourcePortsUsed,
		scratch.duplicateTargetPortsUsed,
		scratch.sharedClusterSourcePortsUsed,
		scratch.sharedClusterTargetPortsUsed
}

func (scratch *routeSearchScratch) carveCrossingSlots(edgeCount int) ([]uint16, []uint32) {
	if cap(scratch.crossedSlots) < edgeCount {
		scratch.crossedSlots = make([]uint16, edgeCount)
	} else {
		scratch.crossedSlots = scratch.crossedSlots[:edgeCount]
		clear(scratch.crossedSlots)
	}
	if cap(scratch.markedSlotsGen) < edgeCount {
		scratch.markedSlotsGen = make([]uint32, edgeCount)
	} else {
		scratch.markedSlotsGen = scratch.markedSlotsGen[:edgeCount]
		clear(scratch.markedSlotsGen)
	}
	return scratch.crossedSlots, scratch.markedSlotsGen
}

func (scratch *routeSearchScratch) carveRouterSlots(edgeCount, classCount int) ([]uint8, []int32, []int32) {
	if cap(scratch.edgeFlags) < edgeCount {
		scratch.edgeFlags = make([]uint8, edgeCount)
	} else {
		scratch.edgeFlags = scratch.edgeFlags[:edgeCount]
		clear(scratch.edgeFlags)
	}
	if cap(scratch.overlapSlot) < edgeCount {
		scratch.overlapSlot = make([]int32, edgeCount)
	} else {
		scratch.overlapSlot = scratch.overlapSlot[:edgeCount]
		clear(scratch.overlapSlot)
	}
	if cap(scratch.classSlot) < classCount {
		scratch.classSlot = make([]int32, classCount)
	} else {
		scratch.classSlot = scratch.classSlot[:classCount]
		clear(scratch.classSlot)
	}
	scratch.classRoutes = scratch.classRoutes[:0]
	scratch.overlapRoutes = scratch.overlapRoutes[:0]
	scratch.routeSlabPos = 0
	return scratch.edgeFlags, scratch.overlapSlot, scratch.classSlot
}

// carveSearchState gives the router a 32B-aligned pointer-free state slice and
// cleared L1-resident touched bitset of nodeCount entries.
func (router *ovgEdgeRouter) carveSearchState(nodeCount int) {
	scratch := router.searchScratch()
	if cap(scratch.states) < nodeCount {
		scratch.states = make([]searchNodeState, nodeCount)
	} else {
		scratch.states = scratch.states[:nodeCount]
	}
	words := (nodeCount + 63) >> 6
	if cap(scratch.touchedBits) < words {
		scratch.touchedBits = make([]uint64, words)
	} else {
		scratch.touchedBits = scratch.touchedBits[:words]
		clear(scratch.touchedBits)
	}
	scratch.queue.ensureCap(min(nodeCount, 256))
	router.states = scratch.states
	router.touchedBits = scratch.touchedBits
	router.touchedCount = 0
}

// resetSearchState clears the compact touched bitset (1 bit per node).
func (router *ovgEdgeRouter) resetSearchState() {
	clear(router.touchedBits)
	router.touchedCount = 0
}

// releaseSearchScratch returns the router's scratch to the pool. The router
// must not search afterwards. Routing calls release their routers only after
// every flavor worker has returned normally.
func (router *ovgEdgeRouter) releaseSearchScratch() {
	scratch := router.scratch
	if scratch == nil {
		return
	}
	clear(scratch.occupiedEdges[:cap(scratch.occupiedEdges)])
	scratch.occupiedEdges = scratch.occupiedEdges[:0]
	clear(scratch.overlappingEdges[:cap(scratch.overlappingEdges)])
	scratch.overlappingEdges = scratch.overlappingEdges[:0]
	if len(router.classRoutes) > 0 {
		clear(router.classRoutes)
	}
	scratch.classRoutes = router.classRoutes[:0]
	if len(router.overlapRoutes) > 0 {
		clear(router.overlapRoutes)
	}
	scratch.overlapRoutes = router.overlapRoutes[:0]
	if scratch.routeSlabPos > 0 {
		clear(scratch.routeSlab[:scratch.routeSlabPos])
		scratch.routeSlabPos = 0
	}
	clear(scratch.sourcePortsUsed)
	clear(scratch.targetPortsUsed)
	clear(scratch.duplicateSourcePortsUsed)
	clear(scratch.duplicateTargetPortsUsed)
	clear(scratch.sharedClusterSourcePortsUsed)
	clear(scratch.sharedClusterTargetPortsUsed)
	scratch.queue.reset()
	router.scratch = nil
	router.states = nil
	router.touchedBits = nil
	router.touchedCount = 0
	router.edgeFlags = nil
	router.classSlot = nil
	router.overlapSlot = nil
	router.classRoutes = nil
	router.overlapRoutes = nil
	if router.crossings != nil {
		router.crossings.crossedSlots = nil
		router.crossings.markedSlotsGen = nil
		router.crossings.edgeFlags = nil
	}
	if scratch.retainable() {
		putRouteSearchScratch(scratch)
	}
}

// releaseRouterScratch releases every router's search scratch.
func releaseRouterScratch(routers []*ovgEdgeRouter) {
	for _, router := range routers {
		router.releaseSearchScratch()
	}
}
