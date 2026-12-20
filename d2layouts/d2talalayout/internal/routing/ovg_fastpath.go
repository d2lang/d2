package routing

import (
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/d2lang/d2/lib/geo"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// OVG construction charges one guard step per elementary operation, which
// makes the guard calls themselves a large part of the build. The loops in
// this file evaluate the pure predicates of one candidate without calling
// the guard, count the steps the stepped loops (kept in ovg_stepped_test.go
// as the tests' reference) charge for that candidate, and charge them with
// stepN before any mutation. TALA's entry points give routing a context with
// a Done channel, where a poll has no effect other than noticing a
// cancellation.

// stepN charges n units exactly as n consecutive step calls would: the same
// work count, the same stage-aggregate charges (pending while it has room,
// added with the boundary step otherwise), a reserveWork(1) at every unit
// that step would send there (limit, polling stride, aggregate room), and on
// failure the same error with the same counts left behind.
func (guard *ovgBuildGuard) stepN(n uint64) error {
	for n > 0 {
		if guard.done != nil && guard.work < guard.limits.work {
			// Units that take step's fast path: within the work limit, below
			// the next multiple of the polling stride, and (with a stage
			// aggregate) within its remaining room.
			k := n
			if remaining := guard.limits.work - guard.work; k > remaining {
				k = remaining
			}
			if toStride := routeStageContextCheckStride - 1 - guard.work%routeStageContextCheckStride; k > toStride {
				k = toStride
			}
			if guard.aggregate != nil {
				if guard.stage != nil && guard.pending == 0 {
					guard.syncStageRoom() // a batch starts: see ovgBuildGuard.stage
				}
				switch {
				case guard.stage == nil || guard.pending >= guard.room:
					k = 0
				case k > guard.room-guard.pending:
					k = guard.room - guard.pending
				}
			}
			if k > 0 {
				guard.work += k
				if guard.aggregate != nil {
					guard.pending += k
				}
				n -= k
				continue
			}
		}
		if err := guard.step(); err != nil {
			return err
		}
		n--
	}
	return nil
}

// coordinateWithinCounted is hasCoordinateWithin without the guard: the same
// lower-bound search and result, plus the number of steps it charges (one per
// iteration).
func coordinateWithinCounted(sortedValues []float64, coordinate, distance float64) (bool, uint64) {
	low, high := 0, len(sortedValues)
	threshold := coordinate - distance
	var units uint64
	for low < high {
		units++
		mid := int(uint(low+high) >> 1)
		if sortedValues[mid] < threshold {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return low < len(sortedValues) && sortedValues[low] <= coordinate+distance, units
}

// ovgSegmentBox is the box segmentIntersectsBox (Node.PassesThrough) derives
// from a node, so that its bounding-box rejection, which decides most tests,
// runs without the call. A node without a position or with a NaN boundary
// never intersects a segment.
type ovgSegmentBox struct {
	left, right, top, bottom float64
	never                    bool
}

func newOVGSegmentBox(node *layoutgraph.Node) ovgSegmentBox {
	if node.TopLeft == nil {
		return ovgSegmentBox{never: true}
	}
	left, right := node.TopLeft.X, node.TopLeft.X+node.Width
	if left > right {
		left, right = right, left
	}
	top, bottom := node.TopLeft.Y, node.TopLeft.Y+node.Height
	if top > bottom {
		top, bottom = bottom, top
	}
	if left != left || right != right || top != top || bottom != bottom {
		return ovgSegmentBox{never: true}
	}
	return ovgSegmentBox{left: left, right: right, top: top, bottom: bottom}
}

func newOVGSegmentBoxes(nodes []*layoutgraph.Node) []ovgSegmentBox {
	boxes := make([]ovgSegmentBox, len(nodes))
	for i, node := range nodes {
		boxes[i] = newOVGSegmentBox(node)
	}
	return boxes
}

// passesThrough is node.PassesThrough(p1, p2) for the node the box was made
// from (non-nil points): false when the box rejects the segment exactly as
// segmentIntersectsBox's first tests do, else the full test.
func (box *ovgSegmentBox) passesThrough(node *layoutgraph.Node, p1, p2 *geo.Point) bool {
	if box.never {
		return false
	}
	if (p1.X < box.left && p2.X < box.left) || (p1.X > box.right && p2.X > box.right) ||
		(p1.Y < box.top && p2.Y < box.top) || (p1.Y > box.bottom && p2.Y > box.bottom) {
		return false
	}
	return node.PassesThrough(p1, p2)
}

type ovgPortViewPort struct {
	point     *geo.Point
	x, y      float64
	hBlockers []*layoutgraph.Node
	vBlockers []*layoutgraph.Node
	hBoxes    []ovgSegmentBox
	vBoxes    []ovgSegmentBox
}

type ovgPortViewOwner struct {
	node      *layoutgraph.Node
	left      float64
	right     float64
	top       float64
	bottom    float64
	invisible bool
	sequence  *layoutgraph.Sequence
	ports     []ovgPortViewPort
}

// ovgPortView resolves, once per index, the map lookups that
// hasUnobstructedLineToPorts makes per candidate: each owner's ports (in
// ovg.Ports order) with the blockers of both port axes, and the owner fields
// the predicate reads. Valid while neither the ports nor the graph geometry
// change, which holds during one intersection or edge-node sweep.
type ovgPortView struct {
	owners []ovgPortViewOwner
}

func newOVGPortView(ovg *OVG, index *ovgPortIndex) *ovgPortView {
	view := &ovgPortView{owners: make([]ovgPortViewOwner, len(index.owners))}
	total := 0
	for _, owner := range index.owners {
		total += len(ovg.Ports[owner])
	}
	portStore := make([]ovgPortViewPort, 0, total)
	// Precompute all horizontal and vertical blocker boxes into one contiguous
	// backing slice per orientation so every line shares its box slice without
	// allocating one slice per unique port coordinate.
	hBoxes := make(map[float64][]ovgSegmentBox, len(index.horizontalBlockers))
	vBoxes := make(map[float64][]ovgSegmentBox, len(index.verticalBlockers))
	totalH := 0
	for _, blockers := range index.horizontalBlockers {
		totalH += len(blockers)
	}
	hBoxStore := make([]ovgSegmentBox, 0, totalH)
	for coord, blockers := range index.horizontalBlockers {
		start := len(hBoxStore)
		for _, node := range blockers {
			hBoxStore = append(hBoxStore, newOVGSegmentBox(node))
		}
		hBoxes[coord] = hBoxStore[start:len(hBoxStore):len(hBoxStore)]
	}
	totalV := 0
	for _, blockers := range index.verticalBlockers {
		totalV += len(blockers)
	}
	vBoxStore := make([]ovgSegmentBox, 0, totalV)
	for coord, blockers := range index.verticalBlockers {
		start := len(vBoxStore)
		for _, node := range blockers {
			vBoxStore = append(vBoxStore, newOVGSegmentBox(node))
		}
		vBoxes[coord] = vBoxStore[start:len(vBoxStore):len(vBoxStore)]
	}
	for i, owner := range index.owners {
		ports := ovg.Ports[owner]
		start := len(portStore)
		for _, port := range ports {
			portStore = append(portStore, ovgPortViewPort{
				point:     port.Point,
				x:         port.X,
				y:         port.Y,
				hBlockers: index.horizontalBlockers[port.Y],
				vBlockers: index.verticalBlockers[port.X],
				hBoxes:    hBoxes[port.Y],
				vBoxes:    vBoxes[port.X],
			})
		}
		view.owners[i] = ovgPortViewOwner{
			node:      owner,
			left:      owner.TopLeft.X,
			right:     owner.TopLeft.X + owner.Width,
			top:       owner.TopLeft.Y,
			bottom:    owner.TopLeft.Y + owner.Height,
			invisible: owner.IsInvisible,
			sequence:  owner.Sequence,
			ports:     portStore[start:len(portStore):len(portStore)],
		}
	}
	return view
}

// unobstructedCounted is hasUnobstructedLineToPorts for a point whose aligned
// owner lists are byX and byY, without the guard: the same owner merge, port
// order, filters, blocker order and early exits, plus the number of steps the
// guarded version charges. Its polls (check) are not counted; they charge
// nothing.
func (view *ovgPortView) unobstructedCounted(point *geo.Point, byX, byY []int, numNodes int) (bool, uint64) {
	var units uint64
	distinctPortNodeCount := 0
	hasAlignedPort := len(byX) > 0 || len(byY) > 0
	px, py := point.X, point.Y
	for {
		// ovgAlignedOwners.next
		units++
		if len(byX) == 0 && len(byY) == 0 {
			break
		}
		var ownerIndex int
		if len(byY) == 0 || len(byX) > 0 && byX[0] < byY[0] {
			ownerIndex = byX[0]
		} else {
			ownerIndex = byY[0]
		}
		for len(byX) > 0 && byX[0] == ownerIndex {
			units++
			byX = byX[1:]
		}
		for len(byY) > 0 && byY[0] == ownerIndex {
			units++
			byY = byY[1:]
		}

		owner := &view.owners[ownerIndex]
		for k := range owner.ports {
			port := &owner.ports[k]
			units++
			if port.x != px && port.y != py {
				continue
			}
			if port.x == px && ((port.x == owner.left) || (port.x == owner.right)) {
				continue
			}
			if port.y == py && ((port.y == owner.top) || (port.y == owner.bottom)) {
				continue
			}
			hasDirectLineToThisPort := true
			blockers, boxes := port.hBlockers, port.hBoxes
			if port.x == px {
				blockers, boxes = port.vBlockers, port.vBoxes
			}
			for b, otherGNode := range blockers {
				units++
				if owner.node == otherGNode {
					continue
				}
				if owner.invisible || otherGNode.IsInvisible {
					continue
				}
				if owner.sequence != nil && otherGNode.Sequence != nil && owner.sequence == otherGNode.Sequence {
					continue
				}
				if boxes[b].passesThrough(otherGNode, port.point, point) {
					hasDirectLineToThisPort = false
					break
				}
			}
			if hasDirectLineToThisPort {
				distinctPortNodeCount++
				if distinctPortNodeCount == numNodes {
					return true, units
				}
				break
			}
		}
	}
	return !hasAlignedPort, units
}

// ovgCandidateRow and ovgCandidateColumn hold the port-index entries of one
// intersection row (y) and column (x).
type ovgCandidateRow struct {
	xs     []float64
	owners []int
}

type ovgCandidateColumn struct {
	x         float64
	ys        []float64
	owners    []int
	nearNodes []*layoutgraph.Node
}

// evaluateIntersectionCandidate evaluates tooClose, pointNear and
// hasUnobstructedLineToPorts for the candidate (column.x, py) in the stepped
// order with the same early exits, without the guard: it returns whether the
// candidate is added and the steps the stepped loop charges for it before
// adding it. It only reads the indexes, the port view and the graph.
func evaluateIntersectionCandidate(column *ovgCandidateColumn, row *ovgCandidateRow, py float64, view *ovgPortView) (bool, uint64) {
	px := column.x
	// portIndex.tooClose
	tooClose, units := coordinateWithinCounted(row.xs, px, layoutgraph.MinPortClearance)
	if !tooClose {
		var more uint64
		tooClose, more = coordinateWithinCounted(column.ys, py, layoutgraph.MinPortClearance)
		units += more
	}
	if tooClose {
		return false, units
	}
	// The candidate inspection step, then proximityIndex.pointNear.
	units += 2
	candidatePoint := geo.Point{X: px, Y: py}
	for _, node := range column.nearNodes {
		units++
		if node.IsPointNear(&candidatePoint) {
			return false, units
		}
	}
	unobstructed, more := view.unobstructedCounted(&candidatePoint, column.owners, row.owners, 2)
	return unobstructed, units + more
}

// ovgParallelCandidateThreshold is the number of intersection candidates from
// which their evaluation is spread over goroutines (see
// addIntersectionCandidates). Tests lower it.
var ovgParallelCandidateThreshold = 20_000

// addIntersectionCandidates is the candidate loop of addIntersections:
// addIntersectionCandidatesStepped with counted steps. Per candidate it
// evaluates tooClose, pointNear and hasUnobstructedLineToPorts in the same
// order with the same early exits, charges the steps they charge with one
// stepN (before the candidate is added, which is the first mutation), and
// adds the node through the same guard.addNode.
//
// The evaluations are pure (they read the port index, the port view and the
// graph, none of which the loop changes), so for large sweeps they run first,
// column by column on several goroutines, into a table; the charges and
// additions then run on this goroutine in candidate order, exactly as in the
// sequential loop. A panic in an evaluation discards the table and reruns the
// sequential loop, which panics where the stepped loop would.
func (ovg *OVG) addIntersectionCandidates(xOrder, yOrder []float64, portIndex *ovgPortIndex, proximityIndex *ovgPointProximityIndex, guard *ovgBuildGuard) error {
	view := ovg.buildPortView
	if view == nil || ovg.buildPortIndex != portIndex {
		view = newOVGPortView(ovg, portIndex)
	}
	rows := make([]ovgCandidateRow, len(yOrder))
	for j, py := range yOrder {
		rows[j] = ovgCandidateRow{xs: portIndex.xByY[py], owners: portIndex.ownersByY[py]}
	}
	columns := make([]ovgCandidateColumn, len(xOrder))
	for i, px := range xOrder {
		columns[i] = ovgCandidateColumn{
			x:         px,
			ys:        portIndex.yByX[px],
			owners:    portIndex.ownersByX[px],
			nearNodes: proximityIndex.byX[px],
		}
	}
	workers := min(runtime.GOMAXPROCS(0), 8, len(xOrder))
	if workers > 1 && len(xOrder)*len(yOrder) >= ovgParallelCandidateThreshold {
		if results, ok := evaluateIntersectionCandidatesParallel(columns, rows, yOrder, view, workers); ok {
			ovg.reserveNodes(countAddedCandidates(results))
			for i := range columns {
				for j, py := range yOrder {
					result := results[i*len(yOrder)+j]
					if err := guard.stepN(result >> 1); err != nil {
						return err
					}
					if result&1 != 0 {
						if _, err := guard.addNode(ovg, ovg.newSlabNode(columns[i].x, py)); err != nil {
							return err
						}
					}
				}
			}
			return guard.check()
		}
	}
	for i := range columns {
		column := &columns[i]
		for j, py := range yOrder {
			add, units := evaluateIntersectionCandidate(column, &rows[j], py, view)
			if err := guard.stepN(units); err != nil {
				return err
			}
			if add {
				if _, err := guard.addNode(ovg, ovg.newSlabNode(column.x, py)); err != nil {
					return err
				}
			}
		}
	}
	return guard.check()
}

// countAddedCandidates is how many candidates of an evaluated table are
// added (low bit set).
func countAddedCandidates(results []uint64) int {
	added := 0
	for _, result := range results {
		added += int(result & 1)
	}
	return added
}

// reserveNodes grows both the node slice and the coordinate index when
// the slice runs out of space. A reused OVG may already have room for both.
func (ovg *OVG) reserveNodes(added int) {
	if added <= cap(ovg.Nodes)-len(ovg.Nodes) {
		return
	}
	ovg.Nodes = slices.Grow(ovg.Nodes, added)
	grown := make(map[geo.Point]*OVGNode, len(ovg.OccupiedPoints)+added)
	for point, node := range ovg.OccupiedPoints {
		grown[point] = node
	}
	ovg.OccupiedPoints = grown
}

// evaluateIntersectionCandidatesParallel evaluates every candidate into a
// table indexed column-major (units<<1 | added), with workers goroutines
// claiming columns. ok is false if an evaluation panicked.
func evaluateIntersectionCandidatesParallel(columns []ovgCandidateColumn, rows []ovgCandidateRow, yOrder []float64, view *ovgPortView, workers int) (results []uint64, ok bool) {
	results = make([]uint64, len(columns)*len(yOrder))
	var next atomic.Int64
	var panicked atomic.Bool
	runWorker := func() {
		defer func() {
			if recover() != nil {
				panicked.Store(true)
			}
		}()
		for {
			i := int(next.Add(1)) - 1
			if i >= len(columns) || panicked.Load() {
				return
			}
			column := &columns[i]
			out := results[i*len(yOrder) : (i+1)*len(yOrder)]
			for j, py := range yOrder {
				add, units := evaluateIntersectionCandidate(column, &rows[j], py, view)
				out[j] = units << 1
				if add {
					out[j] |= 1
				}
			}
		}
	}
	var wg sync.WaitGroup
	for range workers - 1 {
		wg.Go(runWorker)
	}
	runWorker()
	wg.Wait()
	return results, !panicked.Load()
}

// isDescendantOfCounted is ovgBuildGuard.isDescendantOf without the guard,
// plus its step count.
func isDescendantOfCounted(descendant, ancestor *layoutgraph.Node) (bool, uint64) {
	var units uint64
	for current := descendant; ; {
		units++
		if ancestor == current {
			return true, units
		}
		if current == nil {
			return false, units
		}
		switch {
		case current.Container != nil:
			current = current.Container
		case current.Cluster != nil:
			current = current.Cluster.Vessel
		case current.Sequence != nil:
			current = current.Sequence.Vessel
		default:
			return ancestor == nil, units
		}
	}
}

// ovgNearScan answers ovgBuildGuard.pointNearGraphNode without the guard,
// with its step count. A point outside the union of the near boxes of all
// non-container nodes is near none of them, so the scan would visit every
// node: the answer is false and the count len(nodes) without visiting them.
// Boxes that cannot contain any point (NaN or inverted) stay out of the
// union; a node without a position disables the shortcut so the scan fails
// where the stepped scan does.
type ovgNearScan struct {
	blocks                 []layoutgraph.RouteBounds
	nodes                  []*layoutgraph.Node
	bounded                bool
	minX, maxX, minY, maxY float64
}

func newOVGNearScan(nodes []*layoutgraph.Node) ovgNearScan {
	scan := ovgNearScan{nodes: nodes, bounded: true}
	first := true
	for _, node := range nodes {
		if node.IsContainer() || node.IsInvisible {
			continue
		}
		if node.TopLeft == nil {
			scan.bounded = false
			return scan
		}
		left := node.TopLeft.X - layoutgraph.MinRouteNodeClearance
		right := node.TopLeft.X + node.Width + layoutgraph.MinRouteNodeClearance
		top := node.TopLeft.Y - layoutgraph.MinRouteNodeClearance
		bottom := node.TopLeft.Y + node.Height + layoutgraph.MinRouteNodeClearance
		if !(left <= right && top <= bottom) {
			continue
		}
		if first {
			scan.minX, scan.maxX, scan.minY, scan.maxY = left, right, top, bottom
			first = false
			continue
		}
		if left < scan.minX {
			scan.minX = left
		}
		if right > scan.maxX {
			scan.maxX = right
		}
		if top < scan.minY {
			scan.minY = top
		}
		if bottom > scan.maxY {
			scan.maxY = bottom
		}
	}
	if first {
		// No node can be near any point.
		scan.minX, scan.maxX, scan.minY, scan.maxY = 1, 0, 1, 0
	}
	return scan
}

func (scan *ovgNearScan) indexGrid(guard *ovgBuildGuard) error {
	if !largeGrid(scan.nodes) || !scan.bounded {
		return nil
	}
	var err error
	scan.blocks, err = gridBlocks(len(scan.nodes), guard.step, func(i int, b *layoutgraph.RouteBounds) {
		n := scan.nodes[i]
		if n.IsContainer() || n.IsInvisible {
			return
		}
		const gap = layoutgraph.MinRouteNodeClearance
		b.Left, b.Right = min(b.Left, n.TopLeft.X-gap), max(b.Right, n.TopLeft.X+n.Width+gap)
		b.Top, b.Bottom = min(b.Top, n.TopLeft.Y-gap), max(b.Bottom, n.TopLeft.Y+n.Height+gap)
	})
	return err
}

func (scan *ovgNearScan) nearCounted(point *geo.Point) (bool, uint64) {
	if scan.bounded && !(scan.minX <= point.X && point.X <= scan.maxX && scan.minY <= point.Y && point.Y <= scan.maxY) {
		if len(scan.blocks) > 0 {
			return false, 1
		}
		return false, uint64(len(scan.nodes))
	}
	var units uint64
	for i := 0; i < len(scan.nodes); i++ {
		if i%gridBlockSize == 0 && len(scan.blocks) > 0 {
			units++
			b := &scan.blocks[i/gridBlockSize]
			if point.X < b.Left || point.X > b.Right || point.Y < b.Top || point.Y > b.Bottom {
				i += gridBlockSize - 1
				continue
			}
		}
		node := scan.nodes[i]
		units++
		// It is valid for visibility nodes to lie on container boundaries or inside invisible spacers.
		if node.IsContainer() || node.IsInvisible {
			continue
		}
		if node.IsPointNear(point) {
			return true, units
		}
	}
	return false, units
}

// A box that misses a port's column or row cannot block a ray along it.
// Keep possible blockers in graph order, including containers. A nil slice
// means the caller must do the full scan, an empty slice rules out all boxes.
type boundaryLines struct {
	vertical, horizontal map[float64][]int
}

func gridBoundaryLines(nodes []*layoutgraph.Node, ports [][]*OVGNode, boxes []ovgSegmentBox, guard *ovgBuildGuard) (boundaryLines, error) {
	var lines boundaryLines
	if !largeGrid(nodes) {
		return lines, nil
	}
	lines.vertical = make(map[float64][]int)
	lines.horizontal = make(map[float64][]int)
	// Bound storage for irregular or highly overlapping diagrams. Build the
	// index in graph order so the cutoff is independent of map iteration.
	remaining := 32 * len(nodes)
	for _, list := range ports {
		if err := guard.step(); err != nil {
			return lines, err
		}
		for _, port := range list {
			if err := guard.step(); err != nil {
				return lines, err
			}
			for axis, coord := range [2]float64{port.X, port.Y} {
				index := lines.vertical
				if axis == 1 {
					index = lines.horizontal
				}
				if _, ok := index[coord]; ok {
					continue
				}
				if err := guard.stepN(uint64(len(boxes))); err != nil {
					return lines, err
				}
				ids := []int{}
				for i, box := range boxes {
					lo, hi := box.left, box.right
					if axis == 1 {
						lo, hi = box.top, box.bottom
					}
					if !box.never && lo <= coord && coord <= hi {
						ids = append(ids, i)
					}
				}
				remaining -= len(ids) + 1
				if remaining < 0 {
					return lines, nil
				}
				index[coord] = ids
			}
		}
	}
	return lines, nil
}

// rayBlockedCounted is addPortConnectionNodesAtBoundariesStepped's rectangle
// scan for the segment p1 (a port of owner) to p2 without the guard: remaining
// rectangles in order, passesThroughAllowingPorts' port exemption and its
// per-port steps, the container exception with isDescendantOf's steps, and the
// first blocking rectangle ends the scan. allowsPort depends only on the
// direction and the segment, so it is computed once.
func rayBlockedCounted(owner *layoutgraph.Node, p1, p2 *geo.Point, direction geo.Orientation, rects []*layoutgraph.Node, rectPorts [][]*OVGNode, rectBoxes []ovgSegmentBox, candidates []int) (bool, uint64) {
	allowsPort := false
	switch direction {
	case geo.Top:
		allowsPort = p1.X == p2.X && p1.Y > p2.Y
	case geo.Bottom:
		allowsPort = p1.X == p2.X && p1.Y < p2.Y
	case geo.Left:
		allowsPort = p1.Y == p2.Y && p1.X > p2.X
	case geo.Right:
		allowsPort = p1.Y == p2.Y && p1.X < p2.X
	}
	var units uint64
	n := len(rects)
	if candidates != nil {
		n = len(candidates)
	}
	for i := 0; i < n; i++ {
		k := i
		if candidates != nil {
			k = candidates[i]
		}
		rectangle := rects[k]
		units++
		if rectangle.IsInvisible {
			continue
		}
		exempt := false
		if ports := rectPorts[k]; len(ports) > 0 && allowsPort {
			for _, port := range ports {
				units++
				if nonNilEquals(port.Point, p1) || nonNilEquals(port.Point, p2) {
					exempt = true
					break
				}
			}
		}
		if exempt || !rectBoxes[k].passesThrough(rectangle, p1, p2) {
			continue
		}
		// We make exception for container
		if rectangle.IsContainer() {
			descendant, more := isDescendantOfCounted(owner, rectangle)
			units += more
			if descendant {
				continue
			}
		}
		return true, units
	}
	return false, units
}

// The boundary layers extend the same axial ray. If the first layer
// already lies strictly outside all rectangles and ports, extending it
// can neither add a blocker nor change an endpoint exemption. Index by
// owner and port order because the owner map can iterate differently
// from layer to layer. Each entry stores twice the work plus the hit bit.
func (ovg *OVG) boundaryRays(tl, br *geo.Point, boxes []ovgSegmentBox) map[*layoutgraph.Node][][4]uint64 {
	const maxPorts = 4096
	if len(boxes) < 5 || len(boxes) > maxPorts || len(ovg.Ports) > maxPorts || tl == nil || br == nil {
		return nil
	}
	left, top, right, bottom := tl.X-ovgPadding, tl.Y-ovgPadding, br.X+ovgPadding, br.Y+ovgPadding
	// For a segment spanning a box, clipping divides the two distances
	// by the ray length. Keep those quotients separated by much more than
	// a rounding error on every layer. Otherwise a very thin box could
	// become a single-point tangency on a longer ray.
	span := max(1, br.X+ovgPadding*extraInterestingPointLayers-(tl.X-ovgPadding*extraInterestingPointLayers),
		br.Y+ovgPadding*extraInterestingPointLayers-(tl.Y-ovgPadding*extraInterestingPointLayers))
	if !(span < math.MaxFloat64) {
		return nil
	}
	margin := span * 0x1p-44
	for _, b := range boxes {
		if !b.never && !(left < b.left && b.right < right && top < b.top && b.bottom < bottom && b.right-b.left >= margin && b.bottom-b.top >= margin) {
			return nil
		}
	}
	n := 0
	for _, ports := range ovg.Ports {
		if len(ports) > maxPorts-n {
			return nil
		}
		for _, p := range ports {
			if p == nil || p.Point == nil || !(left < p.X && p.X < right && top < p.Y && p.Y < bottom) {
				return nil
			}
		}
		n += len(ports)
	}
	store := make([][4]uint64, n)
	byOwner := make(map[*layoutgraph.Node][][4]uint64, len(ovg.Ports))
	for owner, ports := range ovg.Ports {
		byOwner[owner] = store[:len(ports):len(ports)]
		store = store[len(ports):]
	}
	return byOwner
}

// addPortConnectionNodesAtBoundaries tries, for each port node, to add nodes
// at the graph boundaries that make a direct connection to it:
// addPortConnectionNodesAtBoundariesStepped with counted steps. It visits the
// same layers, owners (map order, as before), ports, directions and boundary
// points; per boundary point the pure rectangle scan and near check are
// evaluated without the guard and their steps charged with one stepN before
// the point is added.
func (ovg *OVG) addPortConnectionNodesAtBoundaries(g *layoutgraph.Graph, tl, br *geo.Point, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	rects := ovg.NodesInsideBoundingBox
	rectPorts := make([][]*OVGNode, len(rects))
	for k, rectangle := range rects {
		rectPorts[k] = ovg.Ports[rectangle]
	}
	rectBoxes := newOVGSegmentBoxes(rects)
	near := newOVGNearScan(g.Nodes)
	if err := near.indexGrid(guard); err != nil {
		return err
	}
	rays := ovg.boundaryRays(tl, br, rectBoxes)
	lines, err := gridBoundaryLines(rects, rectPorts, rectBoxes, guard)
	if err != nil {
		return err
	}
	var seenPorts []*OVGNode
	// Don't count containers for children obstruction
	// Pad boundaries with points to allow edges to reach around
	for i := 0.0; i < extraInterestingPointLayers; i++ {
		if err := guard.step(); err != nil {
			return err
		}
		for node, ports := range ovg.Ports {
			if err := guard.step(); err != nil {
				return err
			}
			added := false
			seenPorts = seenPorts[:0]
			cached := rays[node]
			for index, portNode := range ports {
				if err := guard.step(); err != nil {
					return err
				}
				if slices.Contains(seenPorts, portNode) {
					continue
				}
				seenPorts = append(seenPorts, portNode)
				portDirections, _ := portNode.portDirectionsFor(node)
				// A merged port with multiple directions can have different
				// exemptions on the same ray. Leave those scans independent.
				reuse := cached != nil && portDirections&(portDirections-1) == 0
				// portDirectionSet.any: NONE for an empty set, else every
				// member in increasing order.
				for d := geo.TopLeft; d <= geo.NONE; d++ {
					if portDirections == 0 {
						if d != geo.NONE {
							continue
						}
					} else if !portDirections.has(d) {
						continue
					}
					portDirection := d
					if err := guard.step(); err != nil {
						return err
					}
					boundaryPoints := [4]geo.Point{
						{X: portNode.Point.X, Y: tl.Y - (ovgPadding * (i + 1))},
						{X: portNode.Point.X, Y: br.Y + (ovgPadding * (i + 1))},
						{X: tl.X - (ovgPadding * (i + 1)), Y: portNode.Point.Y},
						{X: br.X + (ovgPadding * (i + 1)), Y: portNode.Point.Y},
					}
					for b := range boundaryPoints {
						boundaryPoint := &boundaryPoints[b]
						var blocked bool
						var units uint64
						if reuse && i > 0 {
							saved := cached[index][b]
							blocked, units = saved&1 != 0, saved>>1
						} else {
							var ids []int
							if b < 2 {
								ids = lines.vertical[portNode.X]
							} else {
								ids = lines.horizontal[portNode.Y]
							}
							blocked, units = rayBlockedCounted(node, portNode.Point, boundaryPoint, portDirection, rects, rectPorts, rectBoxes, ids)

							if reuse {
								cached[index][b] = units << 1
								if blocked {
									cached[index][b]++
								}
							}
						}
						units++ // the boundary point's own step
						if blocked {
							if err := guard.stepN(units); err != nil {
								return err
							}
							continue
						}
						nearNode, more := near.nearCounted(boundaryPoint)
						if err := guard.stepN(units + more); err != nil {
							return err
						}
						if !nearNode {
							if _, err := guard.addCoords(ovg, boundaryPoint.X, boundaryPoint.Y); err != nil {
								return err
							}
							added = true
						}
					}
				}
			}
			if !added {
				if err := ovg.createPortsConnectionsToBoundaries(node, ports, tl, br, guard); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// passesThroughAllowingPortsCounted is ovgBuildGuard.passesThroughAllowingPorts
// without the guard, plus its step count (one per port compared); box is the
// node's segment box.
func passesThroughAllowingPortsCounted(node *layoutgraph.Node, box *ovgSegmentBox, p1, p2 *geo.Point, direction geo.Orientation, ports []*OVGNode) (bool, uint64) {
	if len(ports) == 0 {
		return box.passesThrough(node, p1, p2), 0
	}
	allowsPort := false
	switch direction {
	case geo.Top:
		allowsPort = p1.X == p2.X && p1.Y > p2.Y
	case geo.Bottom:
		allowsPort = p1.X == p2.X && p1.Y < p2.Y
	case geo.Left:
		allowsPort = p1.Y == p2.Y && p1.X > p2.X
	case geo.Right:
		allowsPort = p1.Y == p2.Y && p1.X < p2.X
	}
	var units uint64
	if allowsPort {
		for _, port := range ports {
			units++
			if nonNilEquals(port.Point, p1) || nonNilEquals(port.Point, p2) {
				return false, units
			}
		}
	}
	return box.passesThrough(node, p1, p2), units
}

// segmentPassesThroughCounted is connectNodesOnSameLineStepped's passesThrough
// closure: whether the segment from -> to passes through rectangle for every
// direction in which from is a port of it (portDirectionSet.any order, NONE
// for none), stopping at the first that does not; plus its step count.
func segmentPassesThroughCounted(from, to *OVGNode, rectangle *layoutgraph.Node, box *ovgSegmentBox, ports []*OVGNode) (bool, uint64) {
	directions := from.portDirectionsForObstacle(rectangle)
	var units uint64
	if directions == 0 {
		passes, more := passesThroughAllowingPortsCounted(rectangle, box, from.Point, to.Point, geo.NONE, ports)
		return passes, more
	}
	for direction := geo.TopLeft; direction <= geo.NONE; direction++ {
		if !directions.has(direction) {
			continue
		}
		passes, more := passesThroughAllowingPortsCounted(rectangle, box, from.Point, to.Point, direction, ports)
		units += more
		if !passes {
			return false, units
		}
	}
	return true, units
}

// isMisdirectedPortPairCounted is OVG.isMisdirectedPortPair without the guard,
// plus its step count. Like the stepped version it iterates the owner maps,
// so the count of a pair with several owners depends on map order, as before.
func isMisdirectedPortPairCounted(first, second *OVGNode, isHorizontal bool) (bool, uint64) {
	if !first.isPort() || !second.isPort() {
		return false, 0
	}
	var units uint64
	if first.portOwnersByNode == nil && second.portOwnersByNode == nil {
		firstOwner, firstMetadata := first.portOwner, first.portMeta
		secondOwner, secondMetadata := second.portOwner, second.portMeta
		units = 2
		if firstOwner == secondOwner {
			return false, units
		}
		correctDirections := firstMetadata.directions.has(geo.Bottom) && secondMetadata.directions.has(geo.Top)
		if isHorizontal {
			correctDirections = firstMetadata.directions.has(geo.Right) && secondMetadata.directions.has(geo.Left)
		}
		firstBelowSecond, more := isDescendantOfCounted(firstOwner, secondOwner)
		units += more
		secondBelowFirst, more := isDescendantOfCounted(secondOwner, firstOwner)
		units += more
		if correctDirections || firstBelowSecond || secondBelowFirst {
			return false, units
		}
		return true, units
	}
	misdirected := true
	first.forEachPortOwner(func(firstOwner *layoutgraph.Node, firstMetadata ovgPortMetadata) bool {
		units++
		second.forEachPortOwner(func(secondOwner *layoutgraph.Node, secondMetadata ovgPortMetadata) bool {
			units++
			if firstOwner == secondOwner {
				misdirected = false
				return false
			}
			correctDirections := firstMetadata.directions.has(geo.Bottom) && secondMetadata.directions.has(geo.Top)
			if isHorizontal {
				correctDirections = firstMetadata.directions.has(geo.Right) && secondMetadata.directions.has(geo.Left)
			}
			firstBelowSecond, more := isDescendantOfCounted(firstOwner, secondOwner)
			units += more
			secondBelowFirst, more := isDescendantOfCounted(secondOwner, firstOwner)
			units += more
			if correctDirections || firstBelowSecond || secondBelowFirst {
				misdirected = false
				return false
			}
			return true
		})
		return misdirected
	})
	return misdirected, units
}

type ovgLineRect struct {
	node  *layoutgraph.Node
	ports []*OVGNode
	box   ovgSegmentBox
}

// ovgLineView holds, for one connectNodes call, the bounding-box nodes with
// their port lists and whether they are fixed overlaps, so each line scans
// them without map lookups.
type ovgLineView struct {
	rects []ovgLineRect
	fixed []bool
	// candidates is a line's scratch: pointers into rects, so that sorting
	// them runs the sort already instantiated for pointers.
	candidates []*ovgLineRect
}

func newOVGLineView(ovg *OVG, fixedOverlaps map[*layoutgraph.Node]struct{}) *ovgLineView {
	view := &ovgLineView{
		rects: make([]ovgLineRect, len(ovg.NodesInsideBoundingBox)),
		fixed: make([]bool, len(ovg.NodesInsideBoundingBox)),
	}
	for k, node := range ovg.NodesInsideBoundingBox {
		view.rects[k] = ovgLineRect{node: node, ports: ovg.Ports[node], box: newOVGSegmentBox(node)}
		_, view.fixed[k] = fixedOverlaps[node]
	}
	return view
}

// connectNodesOnSameLine connects consecutive nodes of one horizontal or
// vertical line (see connectNodes): connectNodesOnSameLineStepped with
// counted steps. It uses the same candidate rectangles (graph order, then
// the same sort.Slice call, which yields the same permutation for the same
// keys) and the same node sort, and per pair evaluates the misdirection test
// and rectangle scan without the guard, their steps charged with one stepN
// before the pair is connected.
func (ovg *OVG) connectNodesOnSameLine(nodes []*OVGNode, linePosition float64, isHorizontal bool, view *ovgLineView, edgeSlab *[]*OVGEdge, guard *ovgBuildGuard) error {
	if err := guard.check(); err != nil {
		return err
	}
	candidates := view.candidates[:0]
	for k := range view.rects {
		if view.fixed[k] || view.rects[k].node.IsInvisible {
			continue
		}
		node := view.rects[k].node
		if isHorizontal && node.TopLeft.Y <= linePosition && node.TopLeft.Y+node.Height >= linePosition {
			candidates = append(candidates, &view.rects[k])
		} else if !isHorizontal && node.TopLeft.X <= linePosition && node.TopLeft.X+node.Width >= linePosition {
			candidates = append(candidates, &view.rects[k])
		}
	}
	view.candidates = candidates
	if err := guard.stepN(uint64(len(view.rects))); err != nil {
		return err
	}
	if err := guard.reserveSortWork(len(candidates)); err != nil {
		return err
	}
	// The sort's comparisons and swaps depend only on the comparison
	// results, so sorting pointers yields the permutation sorting the
	// rectangles themselves would.
	if isHorizontal {
		sortSliceExact(candidates, func(a, b *ovgLineRect) bool { return a.node.TopLeft.X < b.node.TopLeft.X })
	} else {
		sortSliceExact(candidates, func(a, b *ovgLineRect) bool { return a.node.TopLeft.Y < b.node.TopLeft.Y })
	}

	if err := guard.reserveSortWork(len(nodes)); err != nil {
		return err
	}
	if isHorizontal {
		sortSliceExact(nodes, func(a, b *OVGNode) bool { return a.X < b.X })
	} else {
		sortSliceExact(nodes, func(a, b *OVGNode) bool { return a.Y < b.Y })
	}

	startIntersectionSearchAt := 0
	linePreallocated := false
	for i := 0; i < len(nodes)-1; i++ {
		node := nodes[i]
		closest := nodes[i+1]
		misdirected, units := isMisdirectedPortPairCounted(node, closest, isHorizontal)
		units++ // the pair's own step
		if misdirected {
			if err := guard.stepN(units); err != nil {
				return err
			}
			continue
		}

		shouldConnect := true
		for j := startIntersectionSearchAt; j < len(candidates); j++ {
			units++
			rectangle := candidates[j].node
			if (isHorizontal && rectangle.TopLeft.X > closest.X) || (!isHorizontal && rectangle.TopLeft.Y > closest.Y) {
				// here, rectangle is after closest to the right or to the bottom
				// since intersectCandidates is sorted, no other nodes will intersect, so we can skip the test
				break
			}
			c1, more := segmentPassesThroughCounted(node, closest, rectangle, &candidates[j].box, candidates[j].ports)
			units += more
			c2, more := segmentPassesThroughCounted(closest, node, rectangle, &candidates[j].box, candidates[j].ports)
			units += more
			if c1 && c2 {
				if rectangle.Sequence != nil {
					// sequences will have top and bottom ports overlapped by previous sequence nodes, but this overlap shouldn't prevent a connection with that port
					if !isHorizontal {
						if rectangle.TopLeft.Y == closest.Y || rectangle.TopLeft.Y+rectangle.Height == node.Y {
							continue
						}
					}
				}
				// Passing through a container is okay if at least one of the nodes is within the container
				if rectangle.IsContainer() && (rectangle.ContainsPointOnBox(node.Point) || rectangle.ContainsPointOnBox(closest.Point)) {
					continue
				}
				shouldConnect = false
				break
			}
			// this node didn't intersect with the current OVG, so we don't need to
			// check any other nodes prior to it for the next OVG nodes
			// (the loop is on top of sorted nodes)
			startIntersectionSearchAt = j
		}
		if err := guard.stepN(units); err != nil {
			return err
		}

		if shouldConnect {
			if !linePreallocated && edgeSlab != nil {
				linePreallocated = true
				need := len(nodes) - 1 - i
				if need > 0 {
					var lineMap map[float64][]*OVGEdge
					if isHorizontal {
						lineMap = ovg.HorizontalEdges
					} else {
						lineMap = ovg.VerticalEdges
					}
					existing := lineMap[linePosition]
					if len(existing) == 0 && len(*edgeSlab) >= need {
						lineMap[linePosition] = (*edgeSlab)[:0:need]
						*edgeSlab = (*edgeSlab)[need:]
					} else if cap(existing)-len(existing) < need {
						lineMap[linePosition] = slices.Grow(existing, need)
					}
				}
			}
			if _, err := guard.connect(ovg, node, closest); err != nil {
				return err
			}
		}
	}
	return nil
}
