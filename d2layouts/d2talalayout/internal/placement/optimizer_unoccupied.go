package placement

import (
	"fmt"
	"math"
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// This file answers the sized optimizer's closest-unoccupied-distance search
// (findClosestUnoccupiedDistanceStepped, the reference) without stepping the
// guard for every ring, ring point, offset and scanned node.
//
// Nothing moves while one search runs, so whether a rounded point is
// occupied, and the units the stepped check of that point charges, are a pure
// function of the point. The walk below visits the same rings, ring points and
// offsets with the same float sequences and the same checked-set semantics as
// the stepped walk, answers each rounded point once from a scan table of the
// other nodes, adds up exactly the units the stepped walk charges, and the
// caller charges that total with one Add. OptimizationWorkGuard rejects a
// charge without changing its state, so on a rejection (or whenever the walk
// meets anything it does not model) the checked set is rolled back and the
// stepped walk runs from the identical state.

type optimizerCheckedSlot struct {
	x, y float64
	gen  uint32
}

// optimizerCheckedSet is the per-node set of raw ring offsets the
// closest-unoccupied search has examined. It has exactly the semantics of a
// map[geo.Point]struct{} keyed by the offsets: keys compare with == per
// component (so -0 equals +0), a key with a NaN component is never found and
// every insertion of one adds an entry. Keys are kept in insertion order so a
// search can be rolled back.
type optimizerCheckedSet struct {
	keys  []geo.Point
	slots []optimizerCheckedSlot
	used  int
	gen   uint32

	// Optional column-major dense 2D bitset active during counted searches for
	// exact dyadic (width, height, cellSize). Skipping 64 already-checked rows
	// per word avoids millions of hash probes on overlapping ring rectangles.
	gridActive          bool
	sameLattice         bool
	gridW, gridH, gridC float64
	qX, qY              int
	remX, remY          float64
	colStride           int
	innerBits           []uint64
	outerBits           []uint64
}

func (set *optimizerCheckedSet) len() int {
	return len(set.keys)
}

func (set *optimizerCheckedSet) reset() {
	set.keys = set.keys[:0]
	set.used = 0
	set.gridActive = false
	set.gen++
	if set.gen == 0 {
		clear(set.slots)
		set.gen = 1
	}
}

// enableGrid activates the 2D column-major bitset for exact dyadic geometry.
// Returns false (falling back to the open-addressed hash table) when geometry
// is non-dyadic, exceeds the L1-sized grid cap, or the set already holds
// keys from another configuration.
func (set *optimizerCheckedSet) enableGrid(w, h, c float64) bool {
	if c <= 0 || c != math.Trunc(c) || c > 1<<20 ||
		w < 0 || h < 0 || w >= 1<<24 || h >= 1<<24 ||
		w*16 != math.Trunc(w*16) || h*16 != math.Trunc(h*16) {
		if set.gridActive {
			set.materializeHash()
		}
		return false
	}
	if set.gridActive {
		if set.gridW == w && set.gridH == h && set.gridC == c {
			return true
		}
		set.materializeHash()
		return false
	}
	if len(set.keys) > 0 {
		return false
	}
	qX := int(math.Floor(w / c))
	qY := int(math.Floor(h / c))
	if qX < 0 || qY < 0 || qX > 256 || qY > 256 {
		return false
	}
	remX := w - float64(qX)*c
	remY := h - float64(qY)*c
	sameLattice := remX == 0 && remY == 0
	numCols := 201 + qX
	numRows := 201 + qY
	colStride := (numRows + 63) >> 6
	innerWords := numCols * colStride
	if cap(set.innerBits) < innerWords {
		set.innerBits = make([]uint64, innerWords)
	} else {
		set.innerBits = set.innerBits[:innerWords]
		clear(set.innerBits)
	}
	if !sameLattice {
		const outerWords = 201 * 4
		if cap(set.outerBits) < outerWords {
			set.outerBits = make([]uint64, outerWords)
		} else {
			set.outerBits = set.outerBits[:outerWords]
			clear(set.outerBits)
		}
	}
	set.gridActive = true
	set.sameLattice = sameLattice
	set.gridW, set.gridH, set.gridC = w, h, c
	set.qX, set.qY = qX, qY
	set.remX, set.remY = remX, remY
	set.colStride = colStride
	return true
}

func (set *optimizerCheckedSet) materializeHash() {
	set.gridActive = false
	set.used = 0
	for _, key := range set.keys {
		if key.X == key.X && key.Y == key.Y {
			set.used++
		}
	}
	if 2*set.used > len(set.slots) {
		set.rehash()
		return
	}
	set.gen++
	if set.gen == 0 {
		clear(set.slots)
		set.gen = 1
	}
	for _, key := range set.keys {
		if key.X == key.X && key.Y == key.Y {
			set.insertSlot(key.X, key.Y)
		}
	}
}

func (set *optimizerCheckedSet) has(x, y float64) bool {
	if set.gridActive {
		set.materializeHash()
	}
	if len(set.slots) == 0 || x != x || y != y {
		return false
	}
	gen := set.gen
	slots := set.slots
	mask := uint64(len(slots) - 1)
	for idx := optimizerOccupancyHash(x, y) & mask; ; idx = (idx + 1) & mask {
		s := &slots[idx]
		if s.gen != gen {
			return false
		}
		if s.x == x && s.y == y {
			return true
		}
	}
}

// testAndAdd checks whether (x, y) is already present; if absent and below
// limit, inserts it into the empty slot found during the same probe.
func (set *optimizerCheckedSet) testAndAdd(x, y float64, limit int) (existed bool, limitExceeded bool) {
	if set.gridActive {
		set.materializeHash()
	}
	if x != x || y != y {
		if len(set.keys) >= limit {
			return false, true
		}
		set.keys = append(set.keys, geo.Point{X: x, Y: y})
		return false, false
	}
	slots := set.slots
	if len(slots) > 0 {
		gen := set.gen
		mask := uint64(len(slots) - 1)
		for idx := optimizerOccupancyHash(x, y) & mask; ; idx = (idx + 1) & mask {
			s := &slots[idx]
			if s.gen != gen {
				if len(set.keys) >= limit {
					return false, true
				}
				set.keys = append(set.keys, geo.Point{X: x, Y: y})
				set.used++
				if 2*set.used <= len(slots) {
					*s = optimizerCheckedSlot{x: x, y: y, gen: gen}
					return false, false
				}
				set.rehash()
				return false, false
			}
			if s.x == x && s.y == y {
				return true, false
			}
		}
	}
	if len(set.keys) >= limit {
		return false, true
	}
	set.keys = append(set.keys, geo.Point{X: x, Y: y})
	set.used++
	set.rehash()
	return false, false
}

// add inserts a key that has() reported absent.
func (set *optimizerCheckedSet) add(x, y float64) {
	if set.gridActive {
		set.materializeHash()
	}
	set.keys = append(set.keys, geo.Point{X: x, Y: y})
	if x != x || y != y {
		// Never found again, but counted, like a NaN map key.
		return
	}
	set.used++
	if 2*set.used > len(set.slots) {
		set.rehash()
		return
	}
	set.insertSlot(x, y)
}

func (set *optimizerCheckedSet) insertSlot(x, y float64) {
	gen := set.gen
	slots := set.slots
	mask := uint64(len(slots) - 1)
	for idx := optimizerOccupancyHash(x, y) & mask; ; idx = (idx + 1) & mask {
		s := &slots[idx]
		if s.gen != gen {
			*s = optimizerCheckedSlot{x: x, y: y, gen: gen}
			return
		}
	}
}

func (set *optimizerCheckedSet) rehash() {
	if set.gen == 0 {
		set.gen = 1
	}
	size := 64
	for size < 4*set.used {
		size *= 2
	}
	if cap(set.slots) >= size {
		set.slots = set.slots[:size]
		set.gen++
		if set.gen == 0 {
			clear(set.slots)
			set.gen = 1
		}
	} else {
		set.slots = make([]optimizerCheckedSlot, size)
	}
	for _, key := range set.keys {
		if key.X == key.X && key.Y == key.Y {
			set.insertSlot(key.X, key.Y)
		}
	}
}

// truncate drops every key inserted after the first n.
func (set *optimizerCheckedSet) truncate(n int) {
	if n >= len(set.keys) {
		return
	}
	set.keys = set.keys[:n]
	set.materializeHash()
}

// optimizerScanBox holds the 32-byte broad-phase bounding box of one scan
// table entry (two boxes per 64B cache line, pointer-free). Self and unplaced
// entries store {+Inf, +Inf, -Inf, -Inf} so finite queries reject them in the
// same comparison without any kind branch.
type optimizerScanBox struct {
	left        float64
	top         float64
	reachRight  float64
	reachBottom float64
}

// optimizerScanEntry is one graph node's narrow-phase data as
// optimizerScanOverlap sees it while the scanned node is tried at other points.
type optimizerScanEntry struct {
	left, top     float64 // TopLeft
	right, bottom float64 // TopLeft.X+Width, TopLeft.Y+Height
	maxDelta      float64 // max DeltaTo across all orientations (exact gap when deltaMode == 1)
	kind          uint8
	deltaMode     uint8 // 0 = uninitialized, 1 = uniform (maxDelta), 2 = directional (delta[o])
	delta         [9]int
	node          *layoutgraph.Node
}

const (
	optimizerScanPlaced uint8 = iota
	optimizerScanSelf
	optimizerScanUnplaced
)

const (
	optimizerScanGridMinPlaced = 24
	optimizerScanGridMaxDim    = 24
)

// optimizerScanTable answers optimizerScanOverlap(node, point, exceptions)
// for one node with exceptions nil or []*Node{node}, for any point, while no
// graph node other than node moves and node's edges do not change.
type optimizerScanTable struct {
	bands           *scanBands
	bandsReady      bool
	node            *layoutgraph.Node
	width, height   float64
	maxSafeDelta    float64
	effMaxSafeDelta float64
	edgeUnits       uint64
	hot             []optimizerScanBox
	entries         []optimizerScanEntry
	selfIdx         int // >=0 single self index, -1 none, -2 multiple (use othersPrefix)
	othersPrefix    []uint32
	totalOthers     uint64

	// Uniform 2D spatial grid built for graphs with >= optimizerScanGridMinPlaced
	// finite placed nodes. Each cell's slice of indices is sorted in ascending
	// graph order so scanning a single cell returns the exact same first overlap,
	// units, and others count as scanning the entire table.
	gridActive  bool
	gridMinX    float64
	gridMinY    float64
	gridMaxX    float64
	gridMaxY    float64
	gridInvW    float64
	gridInvH    float64
	gridCols    int
	gridRows    int
	gridOffsets []uint32
	gridCounts  []uint32
	gridIndices []int32
}

func (table *optimizerScanTable) othersUpTo(index int) uint64 {
	if table.selfIdx >= 0 {
		if index < table.selfIdx {
			return uint64(index + 1)
		}
		return uint64(index)
	}
	if table.selfIdx == -1 {
		return uint64(index + 1)
	}
	return uint64(table.othersPrefix[index])
}

func (table *optimizerScanTable) build(node *layoutgraph.Node) bool {
	return table.buildWithMaxSafeDelta(node, node.Graph.MaxSafeDelta(), nil)
}

// buildWithMaxSafeDelta snapshots node.Graph.Nodes using a precomputed
// MaxSafeDelta bound. It reports false when a scan could stop with an error.
func (table *optimizerScanTable) buildWithMaxSafeDelta(node *layoutgraph.Node, maxSafeDelta float64, index *optimizerSpatialIndex) bool {
	table.bandsReady = false
	table.node = node
	table.width = node.Width
	table.height = node.Height
	table.maxSafeDelta = maxSafeDelta
	effMaxSafeDelta := table.maxSafeDelta
	if effMaxSafeDelta < 500.0 {
		effMaxSafeDelta = 500.0
	}
	table.effMaxSafeDelta = effMaxSafeDelta
	table.edgeUnits = uint64(len(node.Edges))
	nodes := node.Graph.Nodes
	n := len(nodes)
	if cap(table.entries) < n {
		table.entries = make([]optimizerScanEntry, n)
	} else {
		table.entries = table.entries[:n]
	}
	if cap(table.hot) < n {
		table.hot = make([]optimizerScanBox, n)
	} else {
		table.hot = table.hot[:n]
	}
	padX := table.width + effMaxSafeDelta
	padY := table.height + effMaxSafeDelta
	allFinite := (padX-padX)+(padY-padY) == 0 && (maxSafeDelta-maxSafeDelta) == 0
	placedCount := 0
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	selfIdx := -1
	selfCount := 0

	posInf := math.Inf(1)
	negInf := math.Inf(-1)
	for i, other := range nodes {
		entry := &table.entries[i]
		switch {
		case other == nil:
			table.entries = table.entries[:0]
			table.hot = table.hot[:0]
			table.gridActive = false
			return false
		case other == node:
			*entry = optimizerScanEntry{kind: optimizerScanSelf, node: other}
			table.hot[i] = optimizerScanBox{left: posInf, top: posInf, reachRight: negInf, reachBottom: negInf}
			selfCount++
			if selfCount == 1 {
				selfIdx = i
			} else {
				selfIdx = -2
			}
		case other.TopLeft == nil:
			*entry = optimizerScanEntry{kind: optimizerScanUnplaced, node: other}
			table.hot[i] = optimizerScanBox{left: posInf, top: posInf, reachRight: negInf, reachBottom: negInf}
		default:
			left := other.TopLeft.X
			top := other.TopLeft.Y
			right := left + other.Width
			bottom := top + other.Height
			reachRight := right + maxSafeDelta
			reachBottom := bottom + maxSafeDelta
			*entry = optimizerScanEntry{
				left:   left,
				top:    top,
				right:  right,
				bottom: bottom,
				kind:   optimizerScanPlaced,
				node:   other,
			}
			table.hot[i] = optimizerScanBox{
				left:        left,
				top:         top,
				reachRight:  reachRight,
				reachBottom: reachBottom,
			}
			placedCount++
			if allFinite {
				loX := left - padX
				loY := top - padY
				if (loX-loX)+(reachRight-reachRight)+(loY-loY)+(reachBottom-reachBottom) != 0 {
					allFinite = false
				} else {
					if loX < minX {
						minX = loX
					}
					if reachRight > maxX {
						maxX = reachRight
					}
					if loY < minY {
						minY = loY
					}
					if reachBottom > maxY {
						maxY = reachBottom
					}
				}
			}
		}
	}
	table.selfIdx = selfIdx
	table.totalOthers = uint64(n - selfCount)
	if selfIdx == -2 {
		if cap(table.othersPrefix) < n {
			table.othersPrefix = make([]uint32, n)
		} else {
			table.othersPrefix = table.othersPrefix[:n]
		}
		var count uint32
		for i := range table.entries {
			if table.entries[i].kind != optimizerScanSelf {
				count++
			}
			table.othersPrefix[i] = count
		}
	}

	table.gridActive = false
	if allFinite && index != nil && n >= 4 && n <= 64 && placedCount > 0 {
		if table.bands == nil {
			table.bands = scanBandPool.Get()
		}
		if table.bands.build(table, index, node.Graph.CellSize, minX, minY, maxX, maxY) {
			table.bandsReady = true
			return true
		}
	}
	if allFinite && placedCount >= optimizerScanGridMinPlaced {
		table.buildGrid(minX, minY, maxX, maxY, padX, padY)
	}
	return true
}

func (table *optimizerScanTable) buildGrid(minX, minY, maxX, maxY, padX, padY float64) {
	spanX := maxX - minX
	spanY := maxY - minY
	if (spanX-spanX)+(spanY-spanY) != 0 {
		return
	}
	marginX := math.Max(1.0, math.Max(math.Abs(minX), math.Abs(maxX))*1e-9)
	marginY := math.Max(1.0, math.Max(math.Abs(minY), math.Abs(maxY))*1e-9)
	gMinX := minX - marginX
	gMaxX := maxX + marginX
	gMinY := minY - marginY
	gMaxY := maxY + marginY
	cellBase := math.Max(table.effMaxSafeDelta, 1.0)
	cols := int((gMaxX-gMinX)/cellBase) + 1
	if cols < 1 {
		cols = 1
	} else if cols > optimizerScanGridMaxDim {
		cols = optimizerScanGridMaxDim
	}
	rows := int((gMaxY-gMinY)/cellBase) + 1
	if rows < 1 {
		rows = 1
	} else if rows > optimizerScanGridMaxDim {
		rows = optimizerScanGridMaxDim
	}
	cellW := (gMaxX - gMinX) / float64(cols)
	cellH := (gMaxY - gMinY) / float64(rows)
	if cellW <= 0 || cellH <= 0 {
		return
	}
	invW := 1.0 / cellW
	invH := 1.0 / cellH
	if (invW-invW)+(invH-invH) != 0 {
		return
	}
	numCells := cols * rows
	if cap(table.gridCounts) < numCells {
		table.gridCounts = make([]uint32, numCells)
	} else {
		table.gridCounts = table.gridCounts[:numCells]
		clear(table.gridCounts)
	}
	if cap(table.gridOffsets) < numCells+1 {
		table.gridOffsets = make([]uint32, numCells+1)
	} else {
		table.gridOffsets = table.gridOffsets[:numCells+1]
	}

	hot := table.hot
	entries := table.entries
	counts := table.gridCounts
	total := uint32(0)
	// Pass 1: count placed entries per cell.
	for i := range entries {
		if entries[i].kind != optimizerScanPlaced {
			continue
		}
		b := &hot[i]
		loX := b.left - padX - marginX
		hiX := b.reachRight + marginX
		loY := b.top - padY - marginY
		hiY := b.reachBottom + marginY
		cx0 := int((loX - gMinX) * invW)
		if cx0 < 0 {
			cx0 = 0
		} else if cx0 >= cols {
			cx0 = cols - 1
		}
		cx1 := int((hiX - gMinX) * invW)
		if cx1 < 0 {
			cx1 = 0
		} else if cx1 >= cols {
			cx1 = cols - 1
		}
		cy0 := int((loY - gMinY) * invH)
		if cy0 < 0 {
			cy0 = 0
		} else if cy0 >= rows {
			cy0 = rows - 1
		}
		cy1 := int((hiY - gMinY) * invH)
		if cy1 < 0 {
			cy1 = 0
		} else if cy1 >= rows {
			cy1 = rows - 1
		}
		for cy := cy0; cy <= cy1; cy++ {
			rowBase := cy * cols
			for cx := cx0; cx <= cx1; cx++ {
				counts[rowBase+cx]++
				total++
			}
		}
	}
	offsets := table.gridOffsets
	var pos uint32
	for c := 0; c < numCells; c++ {
		offsets[c] = pos
		pos += counts[c]
		counts[c] = offsets[c] // reuse counts as write cursor
	}
	offsets[numCells] = pos
	if cap(table.gridIndices) < int(total) {
		table.gridIndices = make([]int32, total)
	} else {
		table.gridIndices = table.gridIndices[:total]
	}
	indices := table.gridIndices
	// Pass 2: fill cell lists in strictly ascending graph index order.
	for i := range entries {
		if entries[i].kind != optimizerScanPlaced {
			continue
		}
		b := &hot[i]
		loX := b.left - padX - marginX
		hiX := b.reachRight + marginX
		loY := b.top - padY - marginY
		hiY := b.reachBottom + marginY
		cx0 := int((loX - gMinX) * invW)
		if cx0 < 0 {
			cx0 = 0
		} else if cx0 >= cols {
			cx0 = cols - 1
		}
		cx1 := int((hiX - gMinX) * invW)
		if cx1 < 0 {
			cx1 = 0
		} else if cx1 >= cols {
			cx1 = cols - 1
		}
		cy0 := int((loY - gMinY) * invH)
		if cy0 < 0 {
			cy0 = 0
		} else if cy0 >= rows {
			cy0 = rows - 1
		}
		cy1 := int((hiY - gMinY) * invH)
		if cy1 < 0 {
			cy1 = 0
		} else if cy1 >= rows {
			cy1 = rows - 1
		}
		idx32 := int32(i)
		for cy := cy0; cy <= cy1; cy++ {
			rowBase := cy * cols
			for cx := cx0; cx <= cx1; cx++ {
				cell := rowBase + cx
				indices[counts[cell]] = idx32
				counts[cell]++
			}
		}
	}
	table.gridMinX = gMinX
	table.gridMinY = gMinY
	table.gridMaxX = gMaxX
	table.gridMaxY = gMaxY
	table.gridInvW = invW
	table.gridInvH = invH
	table.gridCols = cols
	table.gridRows = rows
	table.gridActive = true
}

// orientation is layoutgraph's (*Node).orientationAtPoint(entry's node, point)
// for the table's node placed at (x, y), from the same expressions.
func (entry *optimizerScanEntry) orientation(x, y, right, bottom float64) geo.Orientation {
	if bottom < entry.top {
		if right < entry.left {
			return geo.TopLeft
		}
		if entry.right < x {
			return geo.TopRight
		}
		return geo.Top
	}
	if entry.bottom < y {
		if right < entry.left {
			return geo.BottomLeft
		}
		if entry.right < x {
			return geo.BottomRight
		}
		return geo.Bottom
	}
	if entry.right < x {
		return geo.Right
	}
	if right < entry.left {
		return geo.Left
	}
	return geo.NONE
}

// ensureDeltaProfile populates entry's spacing profile across all 9
// orientations in a single edge scan on first proximity hit.
func (table *optimizerScanTable) ensureDeltaProfile(entry *optimizerScanEntry) bool {
	deltas, maxD, uniform, err := table.node.DeltaToProfile(entry.node)
	if err != nil {
		return false
	}
	entry.maxDelta = float64(maxD)
	if uniform {
		entry.deltaMode = 1
	} else {
		entry.deltaMode = 2
		entry.delta = deltas
	}
	return true
}

// scan is optimizerScanOverlap(node, (x, y), nil): the answer, the units the
// stepped scan charges, and the number of visited entries other than node
// (with exceptions []*Node{node} the stepped scan charges one more unit for
// each of them). ok is false where the scan would stop with an error.
func (table *optimizerScanTable) scan(x, y float64) (overlaps bool, units, others uint64, ok bool) {
	effMaxSafeDelta := table.effMaxSafeDelta
	right := x + table.width
	bottom := y + table.height
	reachRight := right + effMaxSafeDelta
	reachBottom := bottom + effMaxSafeDelta

	hot := table.hot
	entries := table.entries
	edgeUnits := table.edgeUnits

	if table.gridActive && (x-x)+(y-y)+(reachRight-reachRight)+(reachBottom-reachBottom) == 0 {
		if x < table.gridMinX || x > table.gridMaxX || y < table.gridMinY || y > table.gridMaxY {
			return false, uint64(len(entries)), table.totalOthers, true
		}
		cx := int((x - table.gridMinX) * table.gridInvW)
		if cx < 0 {
			cx = 0
		} else if cx >= table.gridCols {
			cx = table.gridCols - 1
		}
		cy := int((y - table.gridMinY) * table.gridInvH)
		if cy < 0 {
			cy = 0
		} else if cy >= table.gridRows {
			cy = table.gridRows - 1
		}
		cell := cy*table.gridCols + cx
		start := table.gridOffsets[cell]
		end := table.gridOffsets[cell+1]
		indices := table.gridIndices
		var extraUnits uint64
		for p := start; p < end; p++ {
			i := int(indices[p])
			b := &hot[i]
			if x > b.reachRight || reachRight < b.left || y > b.reachBottom || reachBottom < b.top {
				continue
			}
			extraUnits += edgeUnits
			entry := &entries[i]
			if entry.deltaMode == 0 {
				if !table.ensureDeltaProfile(entry) {
					return false, uint64(i+1) + extraUnits, table.othersUpTo(i), false
				}
			}
			maxD := entry.maxDelta
			if !(x < entry.right+maxD && right+maxD > entry.left && y < entry.bottom+maxD && bottom+maxD > entry.top) {
				continue
			}
			if entry.deltaMode == 1 {
				return true, uint64(i+1) + extraUnits, table.othersUpTo(i), true
			}
			delta := float64(entry.delta[entry.orientation(x, y, right, bottom)])
			if x < entry.right+delta && right+delta > entry.left && y < entry.bottom+delta && bottom+delta > entry.top {
				return true, uint64(i+1) + extraUnits, table.othersUpTo(i), true
			}
		}
		return false, uint64(len(entries)) + extraUnits, table.totalOthers, true
	}

	// Fast compact 32B-per-entry SoA linear scan for small graphs or non-finite queries.
	var extraUnits uint64
	if (x-x)+(y-y)+(reachRight-reachRight)+(reachBottom-reachBottom) == 0 {
		for i := range hot {
			b := &hot[i]
			if x > b.reachRight || reachRight < b.left || y > b.reachBottom || reachBottom < b.top {
				continue
			}
			extraUnits += edgeUnits
			entry := &entries[i]
			if entry.deltaMode == 0 {
				if !table.ensureDeltaProfile(entry) {
					return false, uint64(i+1) + extraUnits, table.othersUpTo(i), false
				}
			}
			maxD := entry.maxDelta
			if !(x < entry.right+maxD && right+maxD > entry.left && y < entry.bottom+maxD && bottom+maxD > entry.top) {
				continue
			}
			if entry.deltaMode == 1 {
				return true, uint64(i+1) + extraUnits, table.othersUpTo(i), true
			}
			delta := float64(entry.delta[entry.orientation(x, y, right, bottom)])
			if x < entry.right+delta && right+delta > entry.left && y < entry.bottom+delta && bottom+delta > entry.top {
				return true, uint64(i+1) + extraUnits, table.othersUpTo(i), true
			}
		}
		return false, uint64(len(entries)) + extraUnits, table.totalOthers, true
	}

	// Non-finite query fallback (preserves exact NaN/Inf comparison semantics on kind).
	for i := range entries {
		entry := &entries[i]
		units++
		if entry.kind == optimizerScanSelf {
			continue
		}
		others++
		if entry.kind == optimizerScanUnplaced {
			continue
		}
		b := &hot[i]
		if x > b.reachRight || reachRight < b.left || y > b.reachBottom || reachBottom < b.top {
			continue
		}
		units += edgeUnits
		if entry.deltaMode == 0 {
			if !table.ensureDeltaProfile(entry) {
				return false, units, others, false
			}
		}
		maxD := entry.maxDelta
		if !(x < entry.right+maxD && right+maxD > entry.left && y < entry.bottom+maxD && bottom+maxD > entry.top) {
			continue
		}
		if entry.deltaMode == 1 {
			return true, units, others, true
		}
		delta := float64(entry.delta[entry.orientation(x, y, right, bottom)])
		if x < entry.right+delta && right+delta > entry.left && y < entry.bottom+delta && bottom+delta > entry.top {
			return true, units, others, true
		}
	}
	return false, units, others, true
}

// optimizerPointMemo maps a rounded point to whether it is occupied for the
// node being placed (another node's top-left is there, or the node placed
// there overlaps another node with spacing) and the units the stepped check
// charges: unitsExcepted with exceptions []*Node{node} (the closest-unoccupied
// search), units with nil exceptions (moveNodeToBest's canMove). Entries of
// earlier nodes are invalidated by a generation counter.
type optimizerPointMemo struct {
	slots      []optimizerPointMemoSlot
	used       int
	generation uint32
}

type optimizerPointMemoSlot struct {
	x, y          float64
	units         uint64
	unitsExcepted uint64
	generation    uint32
	occupant      int32 // graph index of the first node at the point, or -1
	occupied      bool
}

func (memo *optimizerPointMemo) reset() {
	memo.used = 0
	memo.generation++
	if memo.generation == 0 || len(memo.slots) == 0 {
		if len(memo.slots) == 0 {
			memo.slots = make([]optimizerPointMemoSlot, 256)
		} else {
			clear(memo.slots)
		}
		memo.generation = 1
	}
}

// slot returns the entry for (x, y) and whether it holds a value; an empty
// returned slot is where the value goes. x and y are finite.
func (memo *optimizerPointMemo) slot(x, y float64) (*optimizerPointMemoSlot, bool) {
	mask := uint64(len(memo.slots) - 1)
	for index := optimizerOccupancyHash(x, y) & mask; ; index = (index + 1) & mask {
		slot := &memo.slots[index]
		if slot.generation != memo.generation {
			return slot, false
		}
		if slot.x == x && slot.y == y {
			return slot, true
		}
	}
}

// store fills the empty slot returned by slot and returns the entry's
// (possibly new) address.
func (memo *optimizerPointMemo) store(slot *optimizerPointMemoSlot, x, y float64, answer optimizerPointAnswer) *optimizerPointMemoSlot {
	*slot = optimizerPointMemoSlot{x: x, y: y, units: answer.units, unitsExcepted: answer.unitsExcepted, generation: memo.generation, occupant: answer.occupant, occupied: answer.occupied}
	memo.used++
	if 2*memo.used <= len(memo.slots) {
		return slot
	}
	old := memo.slots
	generation := memo.generation
	memo.slots = make([]optimizerPointMemoSlot, 2*len(old))
	mask := uint64(len(memo.slots) - 1)
	var stored *optimizerPointMemoSlot
	for i := range old {
		entry := &old[i]
		if entry.generation != generation {
			continue
		}
		for index := optimizerOccupancyHash(entry.x, entry.y) & mask; ; index = (index + 1) & mask {
			if memo.slots[index].generation != generation {
				memo.slots[index] = *entry
				if entry == slot {
					stored = &memo.slots[index]
				}
				break
			}
		}
	}
	return stored
}

// optimizerUnoccupiedSearch holds the scan table and point memo of the node
// being placed, shared by its closest-unoccupied search and the
// moveNodeToBest that follows it, and the scratch of one counted search.
//
// The table and memo describe the graph as it was when prepare ran: they stay
// valid while no other node moves and node's edges do not change, which holds
// from the start of a closest-unoccupied search through the candidate
// generation and shuffle to the end of the following moveNodeToBest (that
// search moves only node itself, and only leaves use the memo). release ends
// that span.
type optimizerUnoccupiedSearch struct {
	optim    *sizedOptimizer
	node     *layoutgraph.Node
	prepared bool
	table    optimizerScanTable
	memo     optimizerPointMemo
	grid     optimizerPointGrid

	// One closest-unoccupied search.
	p              geo.Point
	minimizingSelf bool
	checked        *optimizerCheckedSet
	units          uint64
	rows           []optimizerLatticeValue // rounded Y of each offset row of one ring point
}

// optimizerLatticeValue is a rounded coordinate value = lattice*cellSize with
// lattice = math.Round(v/cellSize).
type optimizerLatticeValue struct {
	value, lattice float64
}

// optimizerPointGrid is a dense memo over a window of lattice cells: the
// rounded point (rx*cellSize, ry*cellSize) lives in cell (rx, ry) when that
// cell is inside the window, every other point in the hash memo. A point's
// place depends only on the point, so the two are one memo.
type optimizerPointGrid struct {
	baseX, baseY  int64
	width, height int64
	cells         []optimizerPointCell
	generation    uint32
}

type optimizerPointCell struct {
	units, unitsExcepted uint32
	generation           uint32
	occupant             int32
	occupied             bool
}

// optimizerPointAnswer is what a stepped check of a rounded point finds for
// the node being placed: whether it is occupied (a node's top-left is there,
// or the node placed there overlaps another with spacing), the units of
// indexedCanMove for a leaf (units) and of the search's check
// (unitsExcepted), and the graph index of the first node whose top-left is
// at the point (-1 for none), from which the full occupancy scan's units
// follow.
type optimizerPointAnswer struct {
	units, unitsExcepted uint64
	occupant             int32
	occupied             bool
}

const (
	optimizerGridRings    = 8
	optimizerGridMaxCells = 1 << 16
	// Lattice coordinates and rounded values below these bounds are exact
	// integers and exact products.
	optimizerLatticeLimit = 1 << 40
	optimizerValueLimit   = 1 << 52
)

// reset empties the memo and sets its window (width or height 0: no window).
func (grid *optimizerPointGrid) reset(baseX, baseY, width, height int64) {
	grid.generation++
	if grid.generation == 0 {
		clear(grid.cells)
		grid.generation = 1
	}
	if width <= 0 || height <= 0 || width > optimizerGridMaxCells || height > optimizerGridMaxCells || width*height > optimizerGridMaxCells {
		grid.width, grid.height = 0, 0
		return
	}
	grid.baseX, grid.baseY, grid.width, grid.height = baseX, baseY, width, height
	if need := int(width * height); cap(grid.cells) < need {
		grid.cells = make([]optimizerPointCell, need)
	} else {
		grid.cells = grid.cells[:need]
	}
}

// index returns the cell of lattice coordinates (rx, ry), or -1.
func (grid *optimizerPointGrid) index(rx, ry float64) int {
	if !(math.Abs(rx) <= optimizerLatticeLimit && math.Abs(ry) <= optimizerLatticeLimit) {
		return -1
	}
	dx := int64(rx) - grid.baseX
	dy := int64(ry) - grid.baseY
	if uint64(dx) >= uint64(grid.width) || uint64(dy) >= uint64(grid.height) {
		return -1
	}
	return int(dy*grid.width + dx)
}

// centerGrid sets the dense window around the median p: rings up to
// optimizerGridRings with the node's offsets.
func (search *optimizerUnoccupiedSearch) centerGrid(p geo.Point) {
	cellSize := search.optim.cellSize
	centerX := math.Round(p.X / cellSize)
	centerY := math.Round(p.Y / cellSize)
	spanX := math.Ceil(search.node.Width / cellSize)
	spanY := math.Ceil(search.node.Height / cellSize)
	if !(math.Abs(centerX) < optimizerLatticeLimit && math.Abs(centerY) < optimizerLatticeLimit && spanX >= 0 && spanY >= 0 &&
		spanX < optimizerGridMaxCells && spanY < optimizerGridMaxCells) {
		search.grid.reset(0, 0, 0, 0)
		return
	}
	search.grid.reset(
		int64(centerX)-optimizerGridRings-int64(spanX)-2,
		int64(centerY)-optimizerGridRings-int64(spanY)-2,
		2*optimizerGridRings+int64(spanX)+5,
		2*optimizerGridRings+int64(spanY)+5,
	)
}

// countedUnoccupiedUsable reports whether the counted checks model every
// branch the stepped checks can take for this optimizer state: the occupancy
// table is current and overlap checks use the full graph scan (graphs below
// the interval-tree threshold).
func (optim *sizedOptimizer) countedUnoccupiedUsable(node *layoutgraph.Node) bool {
	index := &optim.spatialIndex
	return index.graph == optim.g && node.Graph == optim.g && index.nodeCount == len(optim.g.Nodes) &&
		len(optim.g.Nodes) <= limits.MaxEngineNodes && index.occupancyUsable && !index.spatialUsable
}

// prepare snapshots the graph for node. It reports false when the counted
// checks cannot be used.
func (search *optimizerUnoccupiedSearch) prepare(optim *sizedOptimizer, node *layoutgraph.Node) bool {
	search.release()
	if !optim.countedUnoccupiedUsable(node) {
		return false
	}
	maxSafeDelta := optim.spatialIndex.maxSafeDelta
	if optim.scores.suspended {
		maxSafeDelta = node.Graph.MaxSafeDelta()
	}
	if !search.table.buildWithMaxSafeDelta(node, maxSafeDelta, &optim.spatialIndex) {
		return false
	}
	search.optim = optim
	search.node = node
	search.memo.reset()
	search.grid.reset(0, 0, 0, 0)
	search.prepared = true
	return true
}

// preparedFor reports whether the table and memo are those of node.
func (search *optimizerUnoccupiedSearch) preparedFor(optim *sizedOptimizer, node *layoutgraph.Node) bool {
	return search.prepared && search.optim == optim && search.node == node
}

func (search *optimizerUnoccupiedSearch) release() {
	search.prepared = false
	search.optim = nil
	search.node = nil
	search.checked = nil
	search.table.node = nil
	clear(search.table.entries)
}

// evaluate computes a finite rounded point's memo entry from the occupancy
// table and the scan table. ok is false where a stepped check would stop
// with an error.
func (search *optimizerUnoccupiedSearch) evaluate(pointX, pointY float64) (optimizerPointAnswer, bool) {
	// indexedIsOccupied: one unit, then the occupancy table.
	answer := optimizerPointAnswer{units: 1, unitsExcepted: 1, occupant: -1}
	occupant, occupied := search.optim.spatialIndex.occupancyLookup(pointX, pointY)
	if occupied {
		if occupant < 0 || occupant > math.MaxInt32 {
			return optimizerPointAnswer{}, false
		}
		answer.occupant = int32(occupant)
	} else {
		overlaps, scanUnits, others, ok := search.table.scan(pointX, pointY)
		if !ok {
			return optimizerPointAnswer{}, false
		}
		occupied = overlaps
		answer.units += scanUnits
		answer.unitsExcepted += scanUnits + others
	}
	answer.occupied = occupied
	return answer, true
}

// point returns the memo entry of the finite rounded point (pointX, pointY)
// with lattice coordinates (rx, ry) (NaN when unknown), computing it when
// absent.
func (search *optimizerUnoccupiedSearch) point(pointX, pointY, rx, ry float64) (optimizerPointAnswer, bool) {
	if search.table.bandsReady {
		if a, ok := search.table.bands.query(&search.table, pointX, pointY, rx, ry); ok {
			return a, true
		}
	}
	if index := search.grid.index(rx, ry); index >= 0 {
		cell := &search.grid.cells[index]
		if cell.generation == search.grid.generation {
			return optimizerPointAnswer{units: uint64(cell.units), unitsExcepted: uint64(cell.unitsExcepted), occupant: cell.occupant, occupied: cell.occupied}, true
		}
		answer, ok := search.evaluate(pointX, pointY)
		if ok && answer.units <= math.MaxUint32 && answer.unitsExcepted <= math.MaxUint32 {
			*cell = optimizerPointCell{units: uint32(answer.units), unitsExcepted: uint32(answer.unitsExcepted), generation: search.grid.generation, occupant: answer.occupant, occupied: answer.occupied}
		}
		return answer, ok
	}
	slot, found := search.memo.slot(pointX, pointY)
	if found {
		return optimizerPointAnswer{units: slot.units, unitsExcepted: slot.unitsExcepted, occupant: slot.occupant, occupied: slot.occupied}, true
	}
	answer, ok := search.evaluate(pointX, pointY)
	if ok {
		search.memo.store(slot, pointX, pointY, answer)
	}
	return answer, ok
}

// canMove is indexedCanMove(node, (x, y)) for the node away from (x, y) and
// from its position at prepare time: whether it can move there and the units
// the stepped check charges. For a node that moves with descendants
// (scanOccupancy) indexedCanMove scans the graph's nodes for an occupant one
// step each (up to the first one at the point, all of them when there is
// none) instead of asking the occupancy table for one unit; the node itself
// cannot be the occupant away from both positions. ok is false where the
// stepped check would take a path the counted check does not model.
func (search *optimizerUnoccupiedSearch) canMove(x, y float64, scanOccupancy bool) (canMove bool, units uint64, ok bool) {
	// A candidate is a rounded point lattice*cellSize; its lattice coordinate
	// is then exactly x/cellSize. Anything else uses the hash memo.
	cellSize := search.optim.cellSize
	rx, ry := x/cellSize, y/cellSize
	if rx != math.Trunc(rx) || ry != math.Trunc(ry) || math.Abs(x) >= optimizerValueLimit || math.Abs(y) >= optimizerValueLimit ||
		rx*cellSize != x || ry*cellSize != y {
		// The value bounds above already prove finiteness on the lattice.
		if !optimizerIndexFinite(x) || !optimizerIndexFinite(y) {
			return false, 0, false
		}
		rx = math.NaN()
	}
	answer, ok := search.point(x, y, rx, ry)
	if !ok {
		return false, 0, false
	}
	units = answer.units
	if scanOccupancy {
		if answer.occupant >= 0 {
			units = uint64(answer.occupant) + 1
		} else {
			units = uint64(len(search.table.entries)) + answer.units - 1
		}
	}
	return !answer.occupied, units, true
}

// round is roundToNearestCellSize(v, cellSize) with its lattice coordinate.
func (search *optimizerUnoccupiedSearch) round(v float64) optimizerLatticeValue {
	lattice := math.Round(v / search.optim.cellSize)
	value := lattice * search.optim.cellSize
	if !(math.Abs(value) < optimizerValueLimit) {
		// The product may be inexact: keep the value, use the hash memo.
		lattice = math.NaN()
	}
	return optimizerLatticeValue{value: value, lattice: lattice}
}

// pointOccupied is isPointOccupiedGuarded(x, y) without the guard; ok is
// false where the stepped check would take a path this search does not model.
func (search *optimizerUnoccupiedSearch) pointOccupied(x, y float64) (occupied bool, ok bool) {
	return search.roundedPointOccupied(search.round(search.p.X+x), search.round(search.p.Y+y))
}

func (search *optimizerUnoccupiedSearch) roundedPointOccupied(pointX, pointY optimizerLatticeValue) (occupied bool, ok bool) {
	optim := search.optim
	if optim.fixedOrigin != nil && (pointX.value < optim.fixedOrigin.X || pointY.value < optim.fixedOrigin.Y) {
		return true, true
	}
	if !optimizerIndexFinite(pointX.value) || !optimizerIndexFinite(pointY.value) {
		return false, false
	}
	answer, ok := search.point(pointX.value, pointY.value, pointX.lattice, pointY.lattice)
	if !ok {
		return false, false
	}
	search.units += answer.unitsExcepted
	return answer.occupied, true
}

// findUnoccupied is findUnoccupiedGuarded without the guard.
func (search *optimizerUnoccupiedSearch) findUnoccupied(x, y float64) (unoccupied bool, ok bool) {
	optim := search.optim
	search.units++
	skip := false
	if search.checked != nil {
		existed, limitExceeded := search.checked.testAndAdd(x, y, maxOptimizerPlacementCandidates)
		if limitExceeded {
			return false, false
		}
		skip = existed
	}
	if !skip {
		occupied, ok := search.pointOccupied(x, y)
		if !ok {
			return false, false
		}
		if !occupied {
			return true, true
		}
	}
	if !search.minimizingSelf {
		return false, true
	}
	cellSize := optim.cellSize
	// The offset rows (j) are the same for every column (i): round them once.
	rows := search.rows[:0]
	for j := y - search.node.Height; j <= y; j += cellSize {
		rows = append(rows, search.round(search.p.Y+j))
	}
	search.rows = rows
	for i := x - search.node.Width; i <= x; i += cellSize {
		pointX := search.round(search.p.X + i)
		row := 0
		for j := y - search.node.Height; j <= y; j += cellSize {
			pointY := rows[row]
			row++
			search.units++
			if i == x && j == y {
				continue
			}
			if search.checked != nil {
				existed, limitExceeded := search.checked.testAndAdd(i, j, maxOptimizerPlacementCandidates)
				if existed {
					continue
				}
				if limitExceeded {
					return false, false
				}
			}
			occupied, ok := search.roundedPointOccupied(pointX, pointY)
			if !ok {
				return false, false
			}
			if !occupied {
				return true, true
			}
		}
	}
	return false, true
}

// findUnoccupiedGrid is findUnoccupied accelerated with the 2D column-major
// checked bitset: already-checked rows are skipped 64 at a time per column
// word while keeping search.units and checked.keys bit-for-bit identical.
func (search *optimizerUnoccupiedSearch) findUnoccupiedGrid(mx, my int) (unoccupied bool, ok bool) {
	checked := search.checked
	c := checked.gridC
	x := float64(mx) * c
	y := float64(my) * c
	search.units++

	var existed bool
	if checked.sameLattice {
		col := mx + 100 + checked.qX
		rowBit := my + 100 + checked.qY
		wIdx := col*checked.colStride + (rowBit >> 6)
		bitMask := uint64(1) << (uint(rowBit) & 63)
		if checked.innerBits[wIdx]&bitMask != 0 {
			existed = true
		} else {
			if len(checked.keys) >= maxOptimizerPlacementCandidates {
				return false, false
			}
			checked.innerBits[wIdx] |= bitMask
			checked.keys = append(checked.keys, geo.Point{X: x, Y: y})
		}
	} else {
		oCol := mx + 100
		oRow := my + 100
		wIdx := oCol*4 + (oRow >> 6)
		bitMask := uint64(1) << (uint(oRow) & 63)
		if checked.outerBits[wIdx]&bitMask != 0 {
			existed = true
		} else {
			if len(checked.keys) >= maxOptimizerPlacementCandidates {
				return false, false
			}
			checked.outerBits[wIdx] |= bitMask
			checked.keys = append(checked.keys, geo.Point{X: x, Y: y})
		}
	}
	if !existed {
		occupied, ok := search.pointOccupied(x, y)
		if !ok {
			return false, false
		}
		if !occupied {
			return true, true
		}
	}
	if !search.minimizingSelf {
		return false, true
	}

	qX, qY := checked.qX, checked.qY
	remX, remY := checked.remX, checked.remY
	colStride := checked.colStride
	innerBits := checked.innerBits
	colBase := mx + 100
	baseBit := my + 100
	endBit := baseBit + qY
	wStart := baseBit >> 6
	wEnd := endBit >> 6

	rowsBuilt := false
	var rows []optimizerLatticeValue
	for k := 0; k <= qX; k++ {
		colOff := (colBase + k) * colStride
		colPtComputed := false
		var pointX optimizerLatticeValue
		var iVal float64
		for wIdx := wStart; wIdx <= wEnd; wIdx++ {
			lo := 0
			if wIdx == wStart {
				lo = baseBit & 63
			}
			hi := 63
			if wIdx == wEnd {
				hi = endBit & 63
			}
			mask := (^uint64(0) << uint(lo)) & (^uint64(0) >> uint(63-hi))
			unseen := mask & ^innerBits[colOff+wIdx]
			if unseen == 0 {
				search.units += uint64(hi - lo + 1)
				continue
			}
			if !rowsBuilt {
				rows = search.rows[:0]
				for l := 0; l <= qY; l++ {
					jVal := float64(my-qY+l)*c - remY
					rows = append(rows, search.round(search.p.Y+jVal))
				}
				search.rows = rows
				rowsBuilt = true
			}
			if !colPtComputed {
				iVal = float64(mx-qX+k)*c - remX
				pointX = search.round(search.p.X + iVal)
				colPtComputed = true
			}
			prevBit := lo
			for unseen != 0 {
				b := bits.TrailingZeros64(unseen)
				unseen &= unseen - 1
				search.units += uint64(b - prevBit + 1)
				prevBit = b + 1
				if len(checked.keys) >= maxOptimizerPlacementCandidates {
					return false, false
				}
				innerBits[colOff+wIdx] |= uint64(1) << uint(b)
				l := (wIdx<<6 + b) - baseBit
				jVal := float64(my-qY+l)*c - remY
				checked.keys = append(checked.keys, geo.Point{X: iVal, Y: jVal})
				occupied, ok := search.roundedPointOccupied(pointX, rows[l])
				if !ok {
					return false, false
				}
				if !occupied {
					return true, true
				}
			}
			search.units += uint64(hi + 1 - prevBit)
		}
	}
	return false, true
}

// run is findClosestUnoccupiedDistanceStepped's walk without the guard. found
// is false when no ring up to 100 has an unoccupied placement (the stepped
// search then fails after charging the same units).
func (search *optimizerUnoccupiedSearch) run() (distance float64, found bool, ok bool) {
	optim := search.optim
	p := search.p
	cellSize := optim.cellSize
	if search.checked != nil && search.checked.enableGrid(search.node.Width, search.node.Height, cellSize) {
		for curr := 0; curr <= 100; curr++ {
			search.units++
			mx := curr
			my := 0
			for mx >= -curr {
				search.units++
				x := float64(mx) * cellSize
				y := float64(my) * cellSize
				if my != 0 {
					candidateX := roundToNearestCellSize(p.X+x, cellSize)
					candidateY := roundToNearestCellSize(p.Y-y, cellSize)
					if optim.fixedOrigin == nil || (candidateX >= optim.fixedOrigin.X && candidateY >= optim.fixedOrigin.Y) {
						unoccupied, ok := search.findUnoccupiedGrid(mx, -my)
						if !ok {
							return 0, false, false
						}
						if unoccupied {
							return float64(curr), true, true
						}
					}
				}
				candidateX := roundToNearestCellSize(p.X+x, cellSize)
				candidateY := roundToNearestCellSize(p.Y+y, cellSize)
				if optim.fixedOrigin == nil || (candidateX >= optim.fixedOrigin.X && candidateY >= optim.fixedOrigin.Y) {
					unoccupied, ok := search.findUnoccupiedGrid(mx, my)
					if !ok {
						return 0, false, false
					}
					if unoccupied {
						return float64(curr), true, true
					}
				}
				if mx > 0 {
					my++
				} else {
					my--
				}
				mx--
			}
		}
		return 0, false, true
	}
	for curr := 0.0; curr <= 100.0; curr++ {
		search.units++
		currCell := curr * cellSize
		x := currCell
		y := 0.0
		for x >= -currCell {
			search.units++
			if y != 0 {
				candidateX := roundToNearestCellSize(p.X+x, cellSize)
				candidateY := roundToNearestCellSize(p.Y-y, cellSize)
				if optim.fixedOrigin == nil || (candidateX >= optim.fixedOrigin.X && candidateY >= optim.fixedOrigin.Y) {
					unoccupied, ok := search.findUnoccupied(x, -y)
					if !ok {
						return 0, false, false
					}
					if unoccupied {
						return curr, true, true
					}
				}
			}
			candidateX := roundToNearestCellSize(p.X+x, cellSize)
			candidateY := roundToNearestCellSize(p.Y+y, cellSize)
			if optim.fixedOrigin == nil || (candidateX >= optim.fixedOrigin.X && candidateY >= optim.fixedOrigin.Y) {
				unoccupied, ok := search.findUnoccupied(x, y)
				if !ok {
					return 0, false, false
				}
				if unoccupied {
					return curr, true, true
				}
			}
			if x > 0 {
				y += cellSize
			} else {
				y -= cellSize
			}
			x -= cellSize
		}
	}
	return 0, false, true
}

// findClosestUnoccupiedDistanceCounted runs the counted search and charges
// its units, or runs the stepped search when the counted one cannot be used or
// the guard rejects the total. Its result, error and the guard's state are
// those of findClosestUnoccupiedDistanceStepped.
//
// It leaves the scan table and point memo of node prepared for the
// moveNodeToBest that follows (see optimizerUnoccupiedSearch).
func (optim *sizedOptimizer) findClosestUnoccupiedDistanceCounted(node *layoutgraph.Node, p *geo.Point, minimizingSelf bool, checked *optimizerCheckedSet, guard *limits.OptimizationWorkGuard) (float64, error) {
	search := &optim.unoccupied
	if !search.prepare(optim, node) {
		return optim.findClosestUnoccupiedDistanceStepped(node, p, minimizingSelf, checked, guard)
	}
	search.p = *p
	search.minimizingSelf = minimizingSelf
	search.checked = checked
	search.units = 0
	search.centerGrid(*p)
	defer func() {
		search.checked = nil
	}()
	mark := 0
	if checked != nil {
		mark = checked.len()
	}
	stepped := func() (float64, error) {
		if checked != nil {
			checked.truncate(mark)
		}
		return optim.findClosestUnoccupiedDistanceStepped(node, p, minimizingSelf, checked, guard)
	}
	distance, found, ok := search.run()
	if !ok {
		return stepped()
	}
	var steppedDistance float64
	replayed, err := chargeOrReplay(guard, search.units, func() error {
		var replayErr error
		steppedDistance, replayErr = stepped()
		return replayErr
	})
	if replayed {
		return steppedDistance, err
	}
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, fmt.Errorf("could not find closest unoccupied distance for p=%v, node=%s", p, node.DebugID())
	}
	return distance, nil
}
