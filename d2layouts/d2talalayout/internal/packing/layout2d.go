package packing

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

const (
	maxDPItems       = 64
	maxMaxRectsItems = 64
	maxSkylineItems  = 256
	maxFreeRects     = 128
)

// packItem describes one rigid movable component for 2D layout generation.
type packItem struct {
	index       int
	width       float64
	height      float64
	gapX        float64
	gapY        float64
	topOverhang float64
}

// alignRowBodyTops shifts items with smaller topOverhang downward within their
// row band so sibling bodies align cleanly beneath any neighbor's outside/border
// top label without expanding rowH or encroaching on the next row's gapY.
func alignRowBodyTops(pos []geo.Point, rowItems []packItem, rowH float64, guard *limits.WorkGuard) error {
	if guard != nil {
		if err := guard.Add(int64(len(rowItems))); err != nil {
			return err
		}
	}
	if !(rowH > 0) || math.IsInf(rowH, 0) {
		return nil
	}
	maxTopOver := 0.0
	for _, it := range rowItems {
		if it.topOverhang > maxTopOver && !math.IsInf(it.topOverhang, 0) {
			maxTopOver = it.topOverhang
		}
	}
	if !(maxTopOver > 0) {
		return nil
	}
	for _, it := range rowItems {
		over := it.topOverhang
		if !(over > 0) || math.IsInf(over, 0) {
			over = 0
		}
		shift := maxTopOver - over
		if !(shift > 0) || math.IsInf(shift, 0) {
			continue
		}
		slack := rowH - it.height
		if !(slack > 0) || math.IsInf(slack, 0) {
			continue
		}
		if shift > slack {
			shift = slack
		}
		// Floor guarantees delta <= slack = rowH - it.height so aligned items
		// never extend past rowH or violate gapY against the following row.
		delta := math.Floor(shift)
		if delta > 0 {
			pos[it.index].Y += delta
		}
	}
	return nil
}

// packCandidateLayout holds one complete non-overlapping 2D placement of all
// packItems, indexed by packItem.index, normalized so its bounding box starts
// at (0, 0).
type packCandidateLayout struct {
	positions   []geo.Point
	width       float64
	height      float64
	reordered   bool
	aligned     bool
	columnMajor bool
	excessArea  float64
	footprint   float64
}

func (c packCandidateLayout) effectiveFootprint() float64 {
	return scaleCandidateFootprint(c.footprint, c.reordered, c.aligned, c.columnMajor)
}

func (c packCandidateLayout) compare(other packCandidateLayout) int {
	if d := cmp.Compare(c.excessArea, other.excessArea); d != 0 {
		return d
	}
	if d := cmp.Compare(c.effectiveFootprint(), other.effectiveFootprint()); d != 0 {
		return d
	}
	if c.reordered != other.reordered {
		if !c.reordered {
			return -1
		}
		return 1
	}
	return cmp.Compare(c.footprint, other.footprint)
}

// generatePackLayouts runs a multi-strategy portfolio of fast 2D diagram
// packing algorithms (single row, single column, aligned grids, DP balanced
// shelves, skyline width/height sweeps, MaxRects-BSSF, and stable largest-first
// variants) and returns the top distinct layouts in ascending score order.
func generatePackLayouts(
	items []packItem,
	frame packingFrame,
	maxW, maxH float64,
	maxReturned int,
	guard *limits.WorkGuard,
) ([]packCandidateLayout, error) {
	n := len(items)
	if n == 0 {
		return nil, guard.Finish()
	}
	if n == 1 {
		w, h := items[0].width, items[0].height
		if math.IsNaN(w) || math.IsNaN(h) || math.IsInf(w, 0) || math.IsInf(h, 0) || w < 0 || h < 0 || w > maxW+1e-9 || h > maxH+1e-9 {
			return nil, guard.Finish()
		}
		ex, fp := frame.scoreDimensions(w, h)
		if math.IsNaN(ex) || math.IsInf(ex, 0) || math.IsNaN(fp) || math.IsInf(fp, 0) {
			return nil, guard.Finish()
		}
		return []packCandidateLayout{{
			positions:  []geo.Point{{X: 0, Y: 0}},
			width:      w,
			height:     h,
			excessArea: ex,
			footprint:  fp,
		}}, guard.Finish()
	}

	var best []packCandidateLayout
	consider := func(positions []geo.Point, w, h float64, reordered, aligned, columnMajor bool) error {
		if len(positions) != n || w > maxW+1e-9 || h > maxH+1e-9 {
			return nil
		}
		ex, fp := frame.scoreDimensions(w, h)
		if math.IsNaN(ex) || math.IsInf(ex, 0) || math.IsNaN(fp) || math.IsInf(fp, 0) {
			return nil
		}
		cand := packCandidateLayout{
			positions:   positions,
			width:       w,
			height:      h,
			reordered:   reordered,
			aligned:     aligned,
			columnMajor: columnMajor,
			excessArea:  ex,
			footprint:   fp,
		}
		// Deduplicate identical placements.
		for i := range best {
			if err := guard.Step(); err != nil {
				return err
			}
			if sameLayoutPositions(best[i].positions, cand.positions) {
				if cand.compare(best[i]) < 0 {
					best[i] = cand
				}
				return nil
			}
		}
		best = append(best, cand)
		// Keep the candidate pool bounded so memory stays tiny.
		if maxReturned > 0 && len(best) > maxReturned*3 {
			xsort.StableFunc(best, func(a, b packCandidateLayout) int {
				return a.compare(b)
			})
			best = best[:maxReturned]
		}
		return nil
	}

	// Strategy 1 & 2: Single row and single column in exact declaration order.
	rowPos, sumRowW, rowH, err := packSingleRow(items, guard)
	if err != nil {
		return nil, err
	}
	if err := consider(rowPos, sumRowW, rowH, false, true, false); err != nil {
		return nil, err
	}
	colPos, colW, sumColH, err := packSingleColumn(items, guard)
	if err != nil {
		return nil, err
	}
	if err := consider(colPos, colW, sumColH, false, true, false); err != nil {
		return nil, err
	}

	// Strategy 2b: Column-aligned ordered grids (C columns x R rows) in declaration order.
	// Keeps both row tops and column left edges cleanly aligned across peer items.
	maxCols := min(n-1, 12)
	for cols := 2; cols <= maxCols; cols++ {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		pos, w, h, err := packAlignedGrid(items, cols, guard)
		if err != nil {
			return nil, err
		}
		if err := consider(pos, w, h, false, true, false); err != nil {
			return nil, err
		}
	}

	widths := candidateStripWidths(items, frame, maxW, sumRowW)
	heights := candidateStripHeights(items, frame, maxH, sumColH)

	// Strategy 3: Balanced row-shelf partitioning in declaration order.
	for _, capW := range widths {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		pos, w, h, ok, err := packBalancedRowShelves(items, capW, guard)
		if err != nil {
			return nil, err
		}
		if ok {
			if err := consider(pos, w, h, false, false, false); err != nil {
				return nil, err
			}
		}
	}

	// Strategy 4: Balanced column-shelf partitioning in declaration order.
	// For uniform-height horizontal stage bands inside vertical directed flows,
	// stick to single-row, aligned-grid, and balanced row-shelf strategies so
	// items always keep strict left-to-right reading order without column-major
	// stagger or skyline/MaxRects out-of-order backfilling.
	uniformHorizontalStage := frame.flowBand == flowBandHorizontalStage && hasUniformItemHeight(items)
	if !uniformHorizontalStage {
		for _, capH := range heights {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			pos, w, h, ok, err := packBalancedColumnShelves(items, capH, guard)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := consider(pos, w, h, false, false, true); err != nil {
					return nil, err
				}
			}
		}
	}

	// Strategy 5 & 6: Skyline width and height sweeps in declaration order.
	// Guarded by maxSkylineItems so very large graphs (thousands of items)
	// stay O(N) via shelves and aligned grids without exhausting WorkGuard.
	if n <= maxSkylineItems && !uniformHorizontalStage {
		for _, capW := range widths {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			pos, w, h, ok, err := packSkyline(items, capW, false, guard)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := consider(pos, w, h, false, false, false); err != nil {
					return nil, err
				}
			}
		}

		for _, capH := range heights {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			pos, w, h, ok, err := packSkyline(items, capH, true, guard)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := consider(pos, w, h, false, false, true); err != nil {
					return nil, err
				}
			}
		}
	}

	// Strategy 7: MaxRects-BSSF in declaration order for moderate N.
	if n <= maxMaxRectsItems && !uniformHorizontalStage {
		mrWidths := thinCaps(widths, 10)
		for _, capW := range mrWidths {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			pos, w, h, ok, err := packMaxRectsBSSF(items, capW, guard)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := consider(pos, w, h, false, false, false); err != nil {
					return nil, err
				}
			}
		}
	}

	// Strategy 8: Stable largest-first variants (only when items are not all
	// identical size, and evaluated with reorderedFootprintScale margin).
	if n <= maxSkylineItems && !uniformHorizontalStage {
		perms, err := buildStableSortedPermutations(items, guard)
		if err != nil {
			return nil, err
		}
		for _, perm := range perms {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			permWidths := thinCaps(candidateStripWidths(perm, frame, maxW, sumRowW), 14)
			for _, capW := range permWidths {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				pos, w, h, ok, err := packSkyline(perm, capW, false, guard)
				if err != nil {
					return nil, err
				}
				if ok {
					if err := consider(pos, w, h, true, false, false); err != nil {
						return nil, err
					}
				}
			}
			if n <= maxMaxRectsItems {
				mrWidths := thinCaps(permWidths, 8)
				for _, capW := range mrWidths {
					if err := guard.Step(); err != nil {
						return nil, err
					}
					pos, w, h, ok, err := packMaxRectsBSSF(perm, capW, guard)
					if err != nil {
						return nil, err
					}
					if ok {
						if err := consider(pos, w, h, true, false, false); err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}

	xsort.StableFunc(best, func(a, b packCandidateLayout) int {
		return a.compare(b)
	})
	if maxReturned > 0 && len(best) > maxReturned {
		best = best[:maxReturned]
	}
	return best, guard.Finish()
}

func sameLayoutPositions(a, b []geo.Point) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i].X-b[i].X) > 1e-6 || math.Abs(a[i].Y-b[i].Y) > 1e-6 {
			return false
		}
	}
	return true
}

func packSingleRow(items []packItem, guard *limits.WorkGuard) ([]geo.Point, float64, float64, error) {
	pos := make([]geo.Point, len(items))
	x := 0.0
	totalW := 0.0
	maxH := 0.0
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		if i > 0 {
			x += math.Max(items[i-1].gapX, it.gapX)
		}
		px := math.Ceil(x)
		pos[it.index] = geo.Point{X: px, Y: 0}
		x = px + it.width
		if x > totalW {
			totalW = x
		}
		if it.height > maxH {
			maxH = it.height
		}
	}
	if err := alignRowBodyTops(pos, items, maxH, guard); err != nil {
		return nil, 0, 0, err
	}
	return pos, totalW, maxH, nil
}

func packSingleColumn(items []packItem, guard *limits.WorkGuard) ([]geo.Point, float64, float64, error) {
	pos := make([]geo.Point, len(items))
	y := 0.0
	maxW := 0.0
	totalH := 0.0
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		if i > 0 {
			y += math.Max(items[i-1].gapY, it.gapY)
		}
		py := math.Ceil(y)
		pos[it.index] = geo.Point{X: 0, Y: py}
		y = py + it.height
		if y > totalH {
			totalH = y
		}
		if it.width > maxW {
			maxW = it.width
		}
	}
	return pos, maxW, totalH, nil
}

// packAlignedGrid arranges items row-by-row in declaration order into a
// column-aligned grid of cols columns so both row tops and column left edges
// line up cleanly across peer components.
func packAlignedGrid(items []packItem, cols int, guard *limits.WorkGuard) ([]geo.Point, float64, float64, error) {
	n := len(items)
	rows := (n + cols - 1) / cols
	colW := make([]float64, cols)
	colGapX := make([]float64, cols)
	rowH := make([]float64, rows)
	rowGapY := make([]float64, rows)
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		r, c := i/cols, i%cols
		if it.width > colW[c] {
			colW[c] = it.width
		}
		if it.gapX > colGapX[c] {
			colGapX[c] = it.gapX
		}
		if it.height > rowH[r] {
			rowH[r] = it.height
		}
		if it.gapY > rowGapY[r] {
			rowGapY[r] = it.gapY
		}
	}
	colX := make([]float64, cols)
	for c := 1; c < cols; c++ {
		colX[c] = math.Ceil(colX[c-1] + colW[c-1] + math.Max(colGapX[c-1], colGapX[c]))
	}
	rowY := make([]float64, rows)
	for r := 1; r < rows; r++ {
		rowY[r] = math.Ceil(rowY[r-1] + rowH[r-1] + math.Max(rowGapY[r-1], rowGapY[r]))
	}
	pos := make([]geo.Point, n)
	totalW, totalH := 0.0, 0.0
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, err
		}
		r, c := i/cols, i%cols
		x, y := colX[c], rowY[r]
		pos[it.index] = geo.Point{X: x, Y: y}
		if x+it.width > totalW {
			totalW = x + it.width
		}
		if y+it.height > totalH {
			totalH = y + it.height
		}
	}
	for r := 0; r < rows; r++ {
		start := r * cols
		end := min(start+cols, n)
		if err := alignRowBodyTops(pos, items[start:end], rowH[r], guard); err != nil {
			return nil, 0, 0, err
		}
	}
	return pos, totalW, totalH, nil
}

// packBalancedRowShelves partitions ordered items into horizontal rows with
// each row width <= maxWidth. For N <= maxDPItems it uses dynamic programming
// to find the lowest-height, most evenly balanced row breaks.
func packBalancedRowShelves(items []packItem, maxWidth float64, guard *limits.WorkGuard) ([]geo.Point, float64, float64, bool, error) {
	n := len(items)
	for _, it := range items {
		if it.width > maxWidth+1e-9 {
			return nil, 0, 0, false, nil
		}
	}
	if n > maxDPItems {
		return packGreedyRowShelves(items, maxWidth, guard)
	}

	// dp[i] = best cost to pack items[i..n-1].
	dp := make([]float64, n+1)
	nextBreak := make([]int, n)
	for i := n - 1; i >= 0; i-- {
		dp[i] = math.Inf(1)
		rowW := 0.0
		rowH := 0.0
		rowGapY := 0.0
		for j := i; j < n; j++ {
			if err := guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			if j > i {
				rowW = math.Ceil(rowW + math.Max(items[j-1].gapX, items[j].gapX))
			}
			rowW += items[j].width
			if rowW > maxWidth+1e-9 {
				break
			}
			if items[j].height > rowH {
				rowH = items[j].height
			}
			if items[j].gapY > rowGapY {
				rowGapY = items[j].gapY
			}
			gapAfter := 0.0
			if j+1 < n {
				gapAfter = math.Max(rowGapY, items[j+1].gapY)
			}
			// Primary term: band height * strip width (= bounding area contribution).
			// Secondary term: mild squared-slack penalty so rows stay evenly balanced
			// (e.g. 3+2 instead of 4+1, 3+3 instead of 4+2). Weight non-last rows
			// slightly more so earlier rows fill naturally before the last row.
			slack := math.Max(0, maxWidth-rowW)
			slackWeight := 0.06
			if j+1 == n {
				slackWeight = 0.04
			}
			cost := (rowH+gapAfter)*maxWidth + slackWeight*slack*slack + dp[j+1]
			if cost < dp[i] {
				dp[i] = cost
				nextBreak[i] = j + 1
			}
		}
		if math.IsInf(dp[i], 1) {
			return nil, 0, 0, false, nil
		}
	}

	pos := make([]geo.Point, n)
	y := 0.0
	totalW, totalH := 0.0, 0.0
	prevRowGapY := 0.0
	for rowStart := 0; rowStart < n; {
		rowEnd := nextBreak[rowStart]
		if rowEnd <= rowStart {
			return nil, 0, 0, false, nil
		}
		rowGapY := 0.0
		for k := rowStart; k < rowEnd; k++ {
			if items[k].gapY > rowGapY {
				rowGapY = items[k].gapY
			}
		}
		if rowStart > 0 {
			y += math.Max(prevRowGapY, rowGapY)
		}
		py := math.Ceil(y)
		x := 0.0
		rowH := 0.0
		for k := rowStart; k < rowEnd; k++ {
			if err := guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			if k > rowStart {
				x += math.Max(items[k-1].gapX, items[k].gapX)
			}
			px := math.Ceil(x)
			pos[items[k].index] = geo.Point{X: px, Y: py}
			x = px + items[k].width
			if x > totalW {
				totalW = x
			}
			if items[k].height > rowH {
				rowH = items[k].height
			}
		}
		if err := alignRowBodyTops(pos, items[rowStart:rowEnd], rowH, guard); err != nil {
			return nil, 0, 0, false, err
		}
		y = py + rowH
		if y > totalH {
			totalH = y
		}
		prevRowGapY = rowGapY
		rowStart = rowEnd
	}
	return pos, totalW, totalH, true, nil
}

func packGreedyRowShelves(items []packItem, maxWidth float64, guard *limits.WorkGuard) ([]geo.Point, float64, float64, bool, error) {
	n := len(items)
	pos := make([]geo.Point, n)
	y := 0.0
	totalW, totalH := 0.0, 0.0
	prevRowGapY := 0.0

	for rowStart := 0; rowStart < n; {
		// Group the full row first so inter-row spacing uses the maximum gapY
		// across all items in the new row (preserving TableNodeGap even when a
		// table is not the first item in its row/column).
		rowEnd := rowStart + 1
		rowW := items[rowStart].width
		rowGapY := items[rowStart].gapY
		for rowEnd < n {
			if err := guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			candX := math.Ceil(rowW + math.Max(items[rowEnd-1].gapX, items[rowEnd].gapX))
			if candX+items[rowEnd].width > maxWidth+1e-9 {
				break
			}
			rowW = candX + items[rowEnd].width
			if items[rowEnd].gapY > rowGapY {
				rowGapY = items[rowEnd].gapY
			}
			rowEnd++
		}
		if rowStart > 0 {
			y += math.Max(prevRowGapY, rowGapY)
		}
		py := math.Ceil(y)
		x := 0.0
		rowH := 0.0
		for k := rowStart; k < rowEnd; k++ {
			if err := guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			if k > rowStart {
				x += math.Max(items[k-1].gapX, items[k].gapX)
			}
			px := math.Ceil(x)
			pos[items[k].index] = geo.Point{X: px, Y: py}
			x = px + items[k].width
			if x > totalW {
				totalW = x
			}
			if items[k].height > rowH {
				rowH = items[k].height
			}
		}
		if err := alignRowBodyTops(pos, items[rowStart:rowEnd], rowH, guard); err != nil {
			return nil, 0, 0, false, err
		}
		y = py + rowH
		if y > totalH {
			totalH = y
		}
		prevRowGapY = rowGapY
		rowStart = rowEnd
	}
	return pos, totalW, totalH, true, nil
}

// packBalancedColumnShelves is the column-major dual of packBalancedRowShelves,
// partitioning items top-to-bottom into columns of height <= maxHeight.
func packBalancedColumnShelves(items []packItem, maxHeight float64, guard *limits.WorkGuard) ([]geo.Point, float64, float64, bool, error) {
	transposed := make([]packItem, len(items))
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		transposed[i] = packItem{
			index:  it.index,
			width:  it.height,
			height: it.width,
			gapX:   it.gapY,
			gapY:   it.gapX,
		}
	}
	pos, h, w, ok, err := packBalancedRowShelves(transposed, maxHeight, guard)
	if err != nil || !ok {
		return nil, 0, 0, ok, err
	}
	for i := range pos {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		pos[i].X, pos[i].Y = pos[i].Y, pos[i].X
	}
	return pos, w, h, true, nil
}

type skylineSegment struct {
	x, width, y float64
}

// packSkyline packs items into a strip of width capSpan (or height capSpan
// when transpose is true) using the Skyline Bottom-Left / Min-Waste algorithm.
func packSkyline(items []packItem, capSpan float64, transpose bool, guard *limits.WorkGuard) ([]geo.Point, float64, float64, bool, error) {
	n := len(items)
	baseGapX, baseGapY := uniformOrBaseGaps(items)
	if transpose {
		baseGapX, baseGapY = baseGapY, baseGapX
	}

	type slotItem struct {
		origIndex int
		w, h      float64
		extraX    float64
		extraY    float64
	}
	slots := make([]slotItem, n)
	maxSlotW := 0.0
	maxEx := 0.0
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		w, h, gx, gy := it.width, it.height, it.gapX, it.gapY
		if transpose {
			w, h, gx, gy = h, w, gy, gx
		}
		ex := math.Max(0, gx-baseGapX)
		ey := math.Max(0, gy-baseGapY)
		slotW := math.Ceil(w + 2*ex)
		slotH := math.Ceil(h + 2*ey)
		if slotW > maxSlotW {
			maxSlotW = slotW
		}
		if ex > maxEx {
			maxEx = ex
		}
		slots[i] = slotItem{
			origIndex: it.index,
			w:         slotW,
			h:         slotH,
			extraX:    math.Ceil(ex),
			extraY:    math.Ceil(ey),
		}
	}
	// Account for outer extra margins so a strip cap based on raw widths still
	// accommodates mixed-gap items (e.g. tables alongside ordinary nodes).
	stripCap := capSpan + 2*math.Ceil(maxEx)
	if maxSlotW > stripCap+1e-9 {
		return nil, 0, 0, false, nil
	}

	// Skyline coordinates include trailing baseGapX/baseGapY on placed items, so
	// allow stripCap + baseGapX total width in skyline space.
	baseGapXCeil := math.Ceil(baseGapX)
	baseGapYCeil := math.Ceil(baseGapY)
	skyLimit := stripCap + baseGapXCeil
	var initial [16]skylineSegment
	skyline := initial[:1]
	skyline[0].width = skyLimit
	rawPos := make([]geo.Point, n)

	for _, slot := range slots {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		needW := slot.w + baseGapXCeil
		needH := slot.h + baseGapYCeil

		bestY := math.Inf(1)
		bestWaste := math.Inf(1)
		bestX := math.Inf(1)
		bestIdx := -1

		for i := range skyline {
			if err := guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			x := skyline[i].x
			if x+slot.w > stripCap+1e-9 {
				break
			}
			spanEnd := math.Min(x+needW, skyLimit)
			y, waste, ok, err := skylineFitAt(skyline, i, x, spanEnd, guard)
			if err != nil {
				return nil, 0, 0, false, err
			}
			if !ok {
				continue
			}
			// Lowest Y first; break ties by minimum wasted area underneath, then leftmost X.
			if y < bestY-1e-9 ||
				(math.Abs(y-bestY) <= 1e-9 && waste < bestWaste-1e-9) ||
				(math.Abs(y-bestY) <= 1e-9 && math.Abs(waste-bestWaste) <= 1e-9 && x < bestX-1e-9) {
				bestY = y
				bestWaste = waste
				bestX = x
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			return nil, 0, 0, false, nil
		}

		rawPos[slot.origIndex] = geo.Point{
			X: bestX + slot.extraX,
			Y: bestY + slot.extraY,
		}
		spanEnd := math.Min(bestX+needW, skyLimit)
		var err error
		skyline, err = insertSkylineSegment(skyline, bestIdx, bestX, spanEnd, bestY+needH, guard)
		if err != nil {
			return nil, 0, 0, false, err
		}
	}

	return normalizePositions(items, rawPos, transpose, guard)
}

func skylineFitAt(skyline []skylineSegment, startIdx int, startX, endX float64, guard *limits.WorkGuard) (y, waste float64, ok bool, err error) {
	maxY := skyline[startIdx].y
	for j := startIdx; j < len(skyline); j++ {
		if err := guard.Step(); err != nil {
			return 0, 0, false, err
		}
		seg := skyline[j]
		if seg.x >= endX-1e-9 {
			break
		}
		if seg.y > maxY {
			maxY = seg.y
		}
	}
	wasted := 0.0
	covered := startX
	for j := startIdx; j < len(skyline); j++ {
		seg := skyline[j]
		if seg.x >= endX-1e-9 {
			break
		}
		segRight := math.Min(seg.x+seg.width, endX)
		segLeft := math.Max(seg.x, startX)
		if segRight > segLeft {
			wasted += (maxY - seg.y) * (segRight - segLeft)
			covered = segRight
		}
	}
	if covered < endX-1e-6 {
		return 0, 0, false, nil
	}
	return maxY, wasted, true, nil
}

func insertSkylineSegment(skyline []skylineSegment, startIdx int, startX, endX, newY float64, guard *limits.WorkGuard) ([]skylineSegment, error) {
	if err := guard.Add(int64(len(skyline)) + 1); err != nil {
		return nil, err
	}
	inserted := skylineSegment{x: startX, width: endX - startX, y: newY}
	// Make room for one segment. From here on, each old segment
	// contributes at most one survivor, so neither pass can overwrite
	// an unread segment.
	skyline = slices.Insert(skyline, startIdx, inserted)
	out := skyline[:startIdx+1]
	for _, seg := range skyline[startIdx+1:] {
		segEnd := seg.x + seg.width
		if segEnd <= endX+1e-9 {
			continue
		}
		if seg.x < endX-1e-9 {
			seg.x, seg.width = endX, segEnd-endX
		}
		out = append(out, seg)
	}
	merged := out[:0]
	for _, seg := range out {
		if seg.width <= 1e-9 {
			continue
		}
		if len(merged) > 0 && math.Abs(merged[len(merged)-1].y-seg.y) <= 1e-9 {
			merged[len(merged)-1].width += seg.width
		} else {
			merged = append(merged, seg)
		}
	}
	return merged, nil
}

type freeRect struct {
	x, y, w, h float64
}

// packMaxRectsBSSF implements Maximal Rectangles with Best Short Side Fit
// inside a strip of width capWidth (and unbounded height).
func packMaxRectsBSSF(items []packItem, capWidth float64, guard *limits.WorkGuard) ([]geo.Point, float64, float64, bool, error) {
	n := len(items)
	baseGapX, baseGapY := uniformOrBaseGaps(items)
	baseGapXCeil := math.Ceil(baseGapX)
	baseGapYCeil := math.Ceil(baseGapY)

	type slotItem struct {
		origIndex int
		w, h      float64
		extraX    float64
		extraY    float64
	}
	slots := make([]slotItem, n)
	totalH := 0.0
	maxEx := 0.0
	maxSlotW := 0.0
	for i, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		ex := math.Ceil(math.Max(0, it.gapX-baseGapX))
		ey := math.Ceil(math.Max(0, it.gapY-baseGapY))
		sw := math.Ceil(it.width + 2*ex)
		sh := math.Ceil(it.height + 2*ey)
		if ex > maxEx {
			maxEx = ex
		}
		if sw > maxSlotW {
			maxSlotW = sw
		}
		totalH += sh + baseGapYCeil
		slots[i] = slotItem{origIndex: it.index, w: sw, h: sh, extraX: ex, extraY: ey}
	}
	effCap := capWidth + 2*maxEx
	if maxSlotW > effCap+1e-9 {
		return nil, 0, 0, false, nil
	}

	binW := effCap + baseGapXCeil
	binH := totalH + baseGapYCeil
	// Splitting reads the current list. Once complete, pruning can
	// write the survivors back into that storage in the original order.
	var initial [16]freeRect
	var work [16]freeRect
	freeRects := initial[:1]
	freeRects[0] = freeRect{w: binW, h: binH}
	scratch := work[:0]
	rawPos := make([]geo.Point, n)

	for _, slot := range slots {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		needW := slot.w + baseGapXCeil
		needH := slot.h + baseGapYCeil

		bestShort := math.Inf(1)
		bestLong := math.Inf(1)
		bestY := math.Inf(1)
		bestX := math.Inf(1)
		found := false

		for _, fr := range freeRects {
			if err := guard.Step(); err != nil {
				return nil, 0, 0, false, err
			}
			if fr.w+1e-9 < needW || fr.h+1e-9 < needH {
				continue
			}
			if fr.x+slot.w > effCap+1e-9 {
				continue
			}
			remW := fr.w - needW
			remH := fr.h - needH
			shortSide := math.Min(remW, remH)
			longSide := math.Max(remW, remH)
			// Prioritize lowest Y strongly so tall unbounded strips stay compact,
			// then Best Short Side Fit, then leftmost X.
			better := !found ||
				fr.y < bestY-1e-9 ||
				(math.Abs(fr.y-bestY) <= 1e-9 && shortSide < bestShort-1e-9) ||
				(math.Abs(fr.y-bestY) <= 1e-9 && math.Abs(shortSide-bestShort) <= 1e-9 && longSide < bestLong-1e-9) ||
				(math.Abs(fr.y-bestY) <= 1e-9 && math.Abs(shortSide-bestShort) <= 1e-9 && math.Abs(longSide-bestLong) <= 1e-9 && fr.x < bestX-1e-9)
			if better {
				found = true
				bestShort = shortSide
				bestLong = longSide
				bestX = fr.x
				bestY = fr.y
			}
		}
		if !found {
			return nil, 0, 0, false, nil
		}

		placed := freeRect{x: bestX, y: bestY, w: needW, h: needH}
		rawPos[slot.origIndex] = geo.Point{X: bestX + slot.extraX, Y: bestY + slot.extraY}

		if err := guard.Add(int64(len(freeRects))); err != nil {
			return nil, 0, 0, false, err
		}
		nextFree := scratch[:0]
		for _, fr := range freeRects {
			if !rectsOverlap(fr, placed) {
				nextFree = append(nextFree, fr)
				continue
			}
			if placed.x > fr.x+1e-9 {
				nextFree = append(nextFree, freeRect{x: fr.x, y: fr.y, w: placed.x - fr.x, h: fr.h})
			}
			if placed.x+placed.w < fr.x+fr.w-1e-9 {
				nextFree = append(nextFree, freeRect{x: placed.x + placed.w, y: fr.y, w: fr.x + fr.w - (placed.x + placed.w), h: fr.h})
			}
			if placed.y > fr.y+1e-9 {
				nextFree = append(nextFree, freeRect{x: fr.x, y: fr.y, w: fr.w, h: placed.y - fr.y})
			}
			if placed.y+placed.h < fr.y+fr.h-1e-9 {
				nextFree = append(nextFree, freeRect{x: fr.x, y: placed.y + placed.h, w: fr.w, h: fr.y + fr.h - (placed.y + placed.h)})
			}
		}
		var err error
		scratch = nextFree
		freeRects, err = pruneContainedRects(freeRects[:0], nextFree, guard)
		if err != nil {
			return nil, 0, 0, false, err
		}
		if len(freeRects) > maxFreeRects {
			// Always preserve the full-width bottom-most open free rectangle so
			// later items can still expand downward cleanly.
			tailIdx := -1
			for i, fr := range freeRects {
				if fr.w >= binW-1e-6 && fr.y+fr.h >= binH-1e-6 {
					if tailIdx < 0 || fr.y < freeRects[tailIdx].y {
						tailIdx = i
					}
				}
			}
			var tailRect freeRect
			hasTail := tailIdx >= 0
			if hasTail {
				tailRect = freeRects[tailIdx]
			}
			xsort.StableFunc(freeRects, func(a, b freeRect) int {
				if d := cmp.Compare(a.y, b.y); d != 0 {
					return d
				}
				return cmp.Compare(b.w*b.h, a.w*a.h)
			})
			freeRects = freeRects[:maxFreeRects]
			if hasTail {
				present := false
				for _, fr := range freeRects {
					if fr == tailRect {
						present = true
						break
					}
				}
				if !present {
					freeRects[len(freeRects)-1] = tailRect
				}
			}
		}
	}

	return normalizePositions(items, rawPos, false, guard)
}

func rectsOverlap(a, b freeRect) bool {
	return a.x < b.x+b.w-1e-9 && a.x+a.w > b.x+1e-9 &&
		a.y < b.y+b.h-1e-9 && a.y+a.h > b.y+1e-9
}

func rectContains(outer, inner freeRect) bool {
	return outer.x <= inner.x+1e-9 && outer.y <= inner.y+1e-9 &&
		outer.x+outer.w >= inner.x+inner.w-1e-9 &&
		outer.y+outer.h >= inner.y+inner.h-1e-9
}

func pruneContainedRects(kept, rects []freeRect, guard *limits.WorkGuard) ([]freeRect, error) {
	for i := range rects {
		if err := guard.Add(int64(len(rects))); err != nil {
			return nil, err
		}
		contained := false
		for j := range rects {
			if i == j {
				continue
			}
			if rectContains(rects[j], rects[i]) {
				if !rectContains(rects[i], rects[j]) || j < i {
					contained = true
					break
				}
			}
		}
		if !contained {
			kept = append(kept, rects[i])
		}
	}
	return kept, nil
}

func uniformOrBaseGaps(items []packItem) (float64, float64) {
	if len(items) == 0 {
		return subgraphPadding, subgraphPadding
	}
	minX, minY := items[0].gapX, items[0].gapY
	for _, it := range items[1:] {
		if it.gapX < minX {
			minX = it.gapX
		}
		if it.gapY < minY {
			minY = it.gapY
		}
	}
	return minX, minY
}

// Skyline and MaxRects pass their private positions in index order.
// The items are a permutation, so each slot is read and written once.
func normalizePositions(items []packItem, pos []geo.Point, transpose bool, guard *limits.WorkGuard) ([]geo.Point, float64, float64, bool, error) {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, it := range items {
		if err := guard.Step(); err != nil {
			return nil, 0, 0, false, err
		}
		p := pos[it.index]
		if transpose {
			p.X, p.Y = p.Y, p.X
		}
		p.X = math.Ceil(p.X)
		p.Y = math.Ceil(p.Y)
		pos[it.index] = p
		if p.X < minX {
			minX = p.X
		}
		if p.Y < minY {
			minY = p.Y
		}
		if p.X+it.width > maxX {
			maxX = p.X + it.width
		}
		if p.Y+it.height > maxY {
			maxY = p.Y + it.height
		}
	}
	for i := range pos {
		pos[i].X -= minX
		pos[i].Y -= minY
	}
	return pos, maxX - minX, maxY - minY, true, nil
}

func candidateStripWidths(items []packItem, frame packingFrame, maxW, singleRowW float64) []float64 {
	n := len(items)
	maxItemW := 0.0
	totalArea := 0.0
	for _, it := range items {
		if it.width > maxItemW {
			maxItemW = it.width
		}
		totalArea += (it.width + it.gapX) * (it.height + it.gapY)
	}

	var caps []float64
	add := func(w float64) {
		if math.IsNaN(w) || math.IsInf(w, 0) {
			return
		}
		ceiled := math.Ceil(w)
		if maxW < math.Inf(1) && ceiled > maxW {
			if w <= maxW {
				ceiled = maxW
			} else {
				return
			}
		}
		if ceiled < maxItemW-1e-9 {
			return
		}
		// Skip widths >= singleRowW since Strategy 1 (packSingleRow) already
		// covers the single-row case in O(N).
		if ceiled >= singleRowW-1e-9 {
			return
		}
		caps = append(caps, ceiled)
	}

	add(maxItemW)
	if frame.gridWidth > 0 {
		add(frame.gridWidth)
	}
	if frame.hasSingleDesiredAxis && frame.horizontal && frame.available > 0 {
		add(frame.available)
	}
	if maxW < math.Inf(1) {
		add(maxW)
	}

	// Geometric targets across balanced portrait-to-landscape aspect ratios.
	for _, ratio := range [...]float64{0.55, 0.75, 1.0, 1.25, 1.5, 1.85, 2.3, 3.0, 4.0} {
		add(math.Sqrt(totalArea * ratio))
	}
	if frame.flowBand == flowBandHorizontalStage {
		for _, ratio := range [...]float64{5.0, 6.0} {
			add(math.Sqrt(totalArea * ratio))
		}
	}

	// Exact prefix row widths so uniform/near-uniform grids hit zero-slack widths.
	prefixW := 0.0
	lastW := items[n-1].width
	lastGap := items[n-1].gapX
	for i := 0; i < n-1; i++ {
		if i > 0 {
			prefixW = math.Ceil(prefixW + math.Max(items[i-1].gapX, items[i].gapX))
		}
		prefixW += items[i].width
		// Always include early prefixes and exact balanced splits around N/2, N/3, N/4.
		if i < 10 || i == (n-1)/2-1 || i == (n-1)/2 || i == n/3-1 || i == n/3 || i == n/4-1 {
			add(prefixW)
			// Also try fitting a trailing taller item cleanly alongside balanced rows
			// (e.g. two rows of 6 pairs + 1 tall triple in crow_foot_arrowhead).
			if i == (n-1)/2-1 || i == (n-1)/2 || i == n/3-1 {
				add(math.Ceil(prefixW+math.Max(items[i].gapX, lastGap)) + lastW)
			}
		}
	}

	return dedupeSortedCaps(caps, 28)
}

func candidateStripHeights(items []packItem, frame packingFrame, maxH, singleColH float64) []float64 {
	n := len(items)
	maxItemH := 0.0
	totalArea := 0.0
	for _, it := range items {
		if it.height > maxItemH {
			maxItemH = it.height
		}
		totalArea += (it.width + it.gapX) * (it.height + it.gapY)
	}

	var caps []float64
	add := func(h float64) {
		if math.IsNaN(h) || math.IsInf(h, 0) {
			return
		}
		ceiled := math.Ceil(h)
		if maxH < math.Inf(1) && ceiled > maxH {
			if h <= maxH {
				ceiled = maxH
			} else {
				return
			}
		}
		if ceiled < maxItemH-1e-9 {
			return
		}
		// Skip heights >= singleColH since Strategy 2 (packSingleColumn) already
		// covers the single-column case in O(N).
		if ceiled >= singleColH-1e-9 {
			return
		}
		caps = append(caps, ceiled)
	}

	add(maxItemH)
	if frame.gridHeight > 0 {
		add(frame.gridHeight)
	}
	if frame.hasSingleDesiredAxis && !frame.horizontal && frame.available > 0 {
		add(frame.available)
	}
	if maxH < math.Inf(1) {
		add(maxH)
	}

	for _, ratio := range [...]float64{0.45, 0.65, 0.85, 1.0, 1.25, 1.6, 2.1} {
		add(math.Sqrt(totalArea * ratio))
	}

	prefixH := 0.0
	for i := 0; i < n-1 && i < 8; i++ {
		if i > 0 {
			prefixH = math.Ceil(prefixH + math.Max(items[i-1].gapY, items[i].gapY))
		}
		prefixH += items[i].height
		add(prefixH)
	}

	return dedupeSortedCaps(caps, 18)
}

func dedupeSortedCaps(caps []float64, limit int) []float64 {
	if len(caps) == 0 {
		return nil
	}
	xsort.Ordered(caps)
	out := caps[:0]
	for _, v := range caps {
		if len(out) == 0 || v-out[len(out)-1] >= 1.0 {
			out = append(out, v)
		}
	}
	return thinCaps(out, limit)
}

func thinCaps(caps []float64, limit int) []float64 {
	if limit <= 0 || len(caps) <= limit {
		return caps
	}
	if limit == 1 {
		return caps[:1]
	}
	out := make([]float64, 0, limit)
	for i := 0; i < limit; i++ {
		idx := i * (len(caps) - 1) / (limit - 1)
		out = append(out, caps[idx])
	}
	return out
}

func buildStableSortedPermutations(items []packItem, guard *limits.WorkGuard) ([][]packItem, error) {
	sameOrder := func(a, b []packItem) bool {
		for i := range a {
			if a[i].index != b[i].index {
				return false
			}
		}
		return true
	}
	// If all items have identical dimensions, reordering cannot improve anything.
	allEqual := true
	for _, it := range items[1:] {
		if math.Abs(it.width-items[0].width) > 1e-6 || math.Abs(it.height-items[0].height) > 1e-6 {
			allEqual = false
			break
		}
	}
	if allEqual {
		return nil, nil
	}

	comparators := []func(a, b packItem) int{
		// Area descending, max side descending, declaration order ascending.
		func(a, b packItem) int {
			if d := cmp.Compare(b.width*b.height, a.width*a.height); d != 0 {
				return d
			}
			if d := cmp.Compare(math.Max(b.width, b.height), math.Max(a.width, a.height)); d != 0 {
				return d
			}
			return cmp.Compare(a.index, b.index)
		},
		// Height descending (classic NFDH/FFDH shelf heuristic).
		func(a, b packItem) int {
			if d := cmp.Compare(b.height, a.height); d != 0 {
				return d
			}
			if d := cmp.Compare(b.width, a.width); d != 0 {
				return d
			}
			return cmp.Compare(a.index, b.index)
		},
		// Width descending.
		func(a, b packItem) int {
			if d := cmp.Compare(b.width, a.width); d != 0 {
				return d
			}
			if d := cmp.Compare(b.height, a.height); d != 0 {
				return d
			}
			return cmp.Compare(a.index, b.index)
		},
	}

	var perms [][]packItem
	for _, cmpFn := range comparators {
		if err := guard.Add(int64(len(items))); err != nil {
			return nil, err
		}
		p := make([]packItem, len(items))
		copy(p, items)
		xsort.StableFunc(p, cmpFn)
		if sameOrder(p, items) {
			continue
		}
		dup := false
		for _, prev := range perms {
			if sameOrder(p, prev) {
				dup = true
				break
			}
		}
		if !dup {
			perms = append(perms, p)
		}
	}
	return perms, nil
}

func hasUniformItemHeight(items []packItem) bool {
	if len(items) < 2 {
		return false
	}
	minH, maxH := math.Inf(1), 0.0
	for _, it := range items {
		if it.height <= 0 || math.IsNaN(it.height) || math.IsInf(it.height, 0) {
			return false
		}
		if it.height < minH {
			minH = it.height
		}
		if it.height > maxH {
			maxH = it.height
		}
	}
	return maxH <= minH*1.15
}
