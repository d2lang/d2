package routing

import (
	"cmp"
	"math"
	"math/bits"
	"sort"

	"github.com/d2lang/d2/internal/xsort"
)

// Grid edges stay fixed as routes are added. Each coordinate has a sorted list
// of intervals. Prefix maxima let us skip intervals ending before the query,
// including on lines where long center-to-port edges overlap shorter grid edges.
type gridInterval struct {
	edge               *OVGEdge
	start, end, maxEnd float64
}

type gridLine struct {
	coordinate float64
	intervals  []gridInterval
}

type gridLines []gridLine

type ovgCrossingIndex struct {
	horizontal, vertical gridLines
	// Crossing counts per grid edge: by position in edges (the OVG's Edges when
	// the index was made) for edges at that position, else in crossedOther.
	// routeGen / markedGen deduplicate multiple segments of the same routed wire
	// touching the same grid edge (e.g., two colinear OVG steps meeting at a
	// vertex that splits one wire across an unsplit perpendicular grid edge).
	edges          []*OVGEdge
	crossedSlots   []uint16
	edgeFlags      []uint8 // optional router.edgeFlags to set routeEdgeCrossed bit
	crossedOther   map[*OVGEdge]uint16
	routeGen       uint32
	markedSlotsGen []uint32
	markedOtherGen map[*OVGEdge]uint32
}

func newCrossingIndexState(ovg *OVG, horizontal, vertical gridLines) *ovgCrossingIndex {
	return newCrossingIndexStateWithScratch(ovg, horizontal, vertical, nil)
}

func newCrossingIndexStateWithScratch(ovg *OVG, horizontal, vertical gridLines, scratch *routeSearchScratch) *ovgCrossingIndex {
	n := len(ovg.Edges)
	var crossed []uint16
	var marked []uint32
	if scratch != nil {
		crossed, marked = scratch.carveCrossingSlots(n)
	} else {
		crossed = make([]uint16, n)
		marked = make([]uint32, n)
	}
	return &ovgCrossingIndex{
		horizontal:     horizontal,
		vertical:       vertical,
		edges:          ovg.Edges,
		crossedSlots:   crossed,
		markedSlotsGen: marked,
	}
}

// beginRoute starts a new route registration so multiple OVG segments from one
// routed wire increment any given grid edge's crossing count at most once.
func (index *ovgCrossingIndex) beginRoute() {
	index.routeGen++
	if index.routeGen == 0 {
		clear(index.markedSlotsGen)
		clear(index.markedOtherGen)
		index.routeGen = 1
	}
}

func (index *ovgCrossingIndex) markCrossed(edge *OVGEdge) {
	if slot := ovgEdgeSlot(index.edges, edge); slot >= 0 {
		if index.routeGen != 0 {
			if index.markedSlotsGen[slot] == index.routeGen {
				return
			}
			index.markedSlotsGen[slot] = index.routeGen
		}
		if index.crossedSlots[slot] < math.MaxUint16 {
			index.crossedSlots[slot]++
		}
		if slot < len(index.edgeFlags) {
			index.edgeFlags[slot] |= routeEdgeCrossed
		}
		return
	}
	if index.routeGen != 0 {
		if index.markedOtherGen == nil {
			index.markedOtherGen = make(map[*OVGEdge]uint32)
		}
		if index.markedOtherGen[edge] == index.routeGen {
			return
		}
		index.markedOtherGen[edge] = index.routeGen
	}
	if index.crossedOther == nil {
		index.crossedOther = make(map[*OVGEdge]uint16)
	}
	if index.crossedOther[edge] < math.MaxUint16 {
		index.crossedOther[edge]++
	}
}

func (index *ovgCrossingIndex) crossingsFor(edge *OVGEdge) int {
	if slot := ovgEdgeSlot(index.edges, edge); slot >= 0 {
		return int(index.crossedSlots[slot])
	}
	return int(index.crossedOther[edge])
}

func (index *ovgCrossingIndex) isCrossed(edge *OVGEdge) bool {
	return index.crossingsFor(edge) > 0
}

func indexGridLines(lines map[float64][]*OVGEdge, vertical bool, guard *routeSearchWorkGuard) (gridLines, error) {
	if err := guard.reserveSort(len(lines)); err != nil {
		return nil, err
	}
	totalEdges := 0
	for _, edges := range lines {
		totalEdges += len(edges)
	}
	backing := make([]gridInterval, totalEdges)
	cursor := 0
	index := make(gridLines, 0, len(lines))
	for coordinate, edges := range lines {
		if err := guard.reserveSort(len(edges)); err != nil {
			return nil, err
		}
		intervals := backing[cursor : cursor+len(edges) : cursor+len(edges)]
		cursor += len(edges)
		for i, edge := range edges {
			if err := guard.step(); err != nil {
				return nil, err
			}
			a, b := edge.From.X, edge.To.X
			if vertical {
				a, b = edge.From.Y, edge.To.Y
			}
			intervals[i] = gridInterval{edge: edge, start: min(a, b), end: max(a, b)}
		}
		xsort.Func(intervals, func(a, b gridInterval) int { return cmp.Compare(a.start, b.start) })
		maxEnd := math.Inf(-1)
		for i := range intervals {
			if err := guard.step(); err != nil {
				return nil, err
			}
			maxEnd = max(maxEnd, intervals[i].end)
			intervals[i].maxEnd = maxEnd
		}
		index = append(index, gridLine{coordinate, intervals})
	}
	xsort.Func(index, func(a, b gridLine) int { return cmp.Compare(a.coordinate, b.coordinate) })
	return index, guard.check()
}

// ovgRouterShared carries what the flavor routers of one OVG can share. The
// routers are built one after another from the same, unchanged OVG, so the
// grid lines of their crossing indexes are identical; they are read-only once
// built and can be read by the concurrent flavors.
type ovgRouterShared struct {
	ovg        *OVG
	edgeCount  int
	horizontal gridLines
	vertical   gridLines
	// units is what indexGridLines charges for building both line sets.
	units uint64
	// classes numbers the OVG's node points (see route_search_index.go).
	classes *ovgPointClasses
}

// routeSortUnits is the work routeSearchWorkGuard.reserveSort charges.
func routeSortUnits(length int) uint64 {
	if length < 2 {
		return 1
	}
	return uint64(length) * uint64(bits.Len(uint(length-1)))
}

// gridLinesUnits is the work indexGridLines charged for building lines.
func gridLinesUnits(lines gridLines) uint64 {
	units := routeSortUnits(len(lines))
	for _, line := range lines {
		units += routeSortUnits(len(line.intervals)) + 2*uint64(len(line.intervals))
	}
	return units
}

// newSharedOVGCrossingIndex is newOVGCrossingIndex for one of several routers
// of the same OVG. The first builds the grid lines as before; the others reuse
// them and are charged the same work in one addition, which fails exactly when
// the building steps would.
func newSharedOVGCrossingIndex(ovg *OVG, shared *ovgRouterShared, guard *routeSearchWorkGuard) (*ovgCrossingIndex, error) {
	return newSharedOVGCrossingIndexWithScratch(ovg, shared, nil, guard)
}

func newSharedOVGCrossingIndexWithScratch(ovg *OVG, shared *ovgRouterShared, scratch *routeSearchScratch, guard *routeSearchWorkGuard) (*ovgCrossingIndex, error) {
	if shared == nil {
		return newOVGCrossingIndexWithScratch(ovg, scratch, guard)
	}
	if shared.ovg != ovg || shared.edgeCount != len(ovg.Edges) {
		index, err := newOVGCrossingIndexWithScratch(ovg, scratch, guard)
		if err != nil {
			return nil, err
		}
		*shared = ovgRouterShared{
			ovg:        ovg,
			edgeCount:  len(ovg.Edges),
			horizontal: index.horizontal,
			vertical:   index.vertical,
			units:      gridLinesUnits(index.horizontal) + gridLinesUnits(index.vertical),
		}
		return index, nil
	}
	if err := guard.add(shared.units); err != nil {
		return nil, err
	}
	return newCrossingIndexStateWithScratch(ovg, shared.horizontal, shared.vertical, scratch), guard.check()
}

func newOVGCrossingIndex(ovg *OVG, guard *routeSearchWorkGuard) (*ovgCrossingIndex, error) {
	return newOVGCrossingIndexWithScratch(ovg, nil, guard)
}

func newOVGCrossingIndexWithScratch(ovg *OVG, scratch *routeSearchScratch, guard *routeSearchWorkGuard) (*ovgCrossingIndex, error) {
	h, err := indexGridLines(ovg.HorizontalEdges, false, guard)
	if err != nil {
		return nil, err
	}
	v, err := indexGridLines(ovg.VerticalEdges, true, guard)
	if err != nil {
		return nil, err
	}
	return newCrossingIndexStateWithScratch(ovg, h, v, scratch), nil
}

// visit reports all grid edges in the closed coordinate and interval ranges.
func (lines gridLines) visit(first, last, start, end float64, guard *routeSearchWorkGuard, match func(float64, gridInterval)) error {
	if err := guard.add(uint64(bits.Len(uint(len(lines))))); err != nil {
		return err
	}
	i := sort.Search(len(lines), func(i int) bool { return lines[i].coordinate >= first })
	for _, line := range lines[i:] {
		if err := guard.step(); err != nil {
			return err
		}
		if line.coordinate > last {
			break
		}
		intervals := line.intervals
		if err := guard.add(uint64(bits.Len(uint(len(intervals))))); err != nil {
			return err
		}
		j := sort.Search(len(intervals), func(j int) bool { return intervals[j].maxEnd >= start })
		for _, interval := range intervals[j:] {
			if err := guard.step(); err != nil {
				return err
			}
			if interval.start > end {
				break
			}
			if interval.end >= start {
				match(line.coordinate, interval)
			}
		}
	}
	return guard.check()
}

func (index *ovgCrossingIndex) add(segment *OVGEdge, guard *routeSearchWorkGuard) error {
	axis, a, b := segment.From.Y, segment.From.X, segment.To.X
	parallel, perpendicular := index.horizontal, index.vertical
	if segment.isVertical() {
		axis, a, b = segment.From.X, segment.From.Y, segment.To.Y
		parallel, perpendicular = perpendicular, parallel
	} else if !segment.isHorizontal() {
		return nil
	}
	start, end := min(a, b), max(a, b)
	err := parallel.visit(axis, axis, start, end, guard, func(_ float64, i gridInterval) {
		if start < i.end && i.start < end && !i.edge.sharePoints(*segment) {
			index.markCrossed(i.edge)
		}
	})
	if err != nil {
		return err
	}
	return perpendicular.visit(start, end, axis, axis, guard, func(_ float64, i gridInterval) {
		if !i.edge.sharePoints(*segment) {
			index.markCrossed(i.edge)
		}
	})
}
