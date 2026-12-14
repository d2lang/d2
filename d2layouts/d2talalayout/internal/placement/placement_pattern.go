package placement

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"
	"github.com/d2lang/d2/lib/geo"
)

// Around each cell in a diamond we also try placing the box with that
// cell inside it. The rectangles overlap substantially. On an integer grid
// their first-visit order depends on just the radius, the rectangle spans
// and the offset of the first rounded rectangle corner from its center.
type patternKey struct {
	radius, width, height uint8
	left, top             uint8
}

type patternPoint struct{ x, y uint8 }
type placementPattern struct {
	key    patternKey
	points []patternPoint
}

// Each optimizer borrows a bounded, private table. Entries retain no graph
// data. A collision just rebuilds one pattern. Each axis spans at most 64
// cells, keeping a pattern within 4096 pairs of bytes.
type patternTable [64]placementPattern

var placementPatterns = typedpool.New(func() *patternTable { return new(patternTable) })

// Keep at most 64 KiB of offsets between optimizers, including on targets
// where the pool retains everything returned to it.
func (table *patternTable) release() {
	for i := range table {
		if cap(table[i].points) > 512 {
			table[i] = placementPattern{}
		}
	}
	placementPatterns.Put(table)
}

// Tag the diamond centers in the upper half of each coordinate table. A
// center and a box corner can round to the same cell with opposite signs
// of zero. Emit the exact coordinates of the first visit.
const centerIndex = 64

func (p *placementPattern) build(k patternKey) {
	p.key = k
	p.points = p.points[:0]
	var seen [64]uint64
	d := int(k.radius)
	for x := d; x >= -d; x-- {
		extent := min(d-x, d+x)
		for i := 0; i <= 2*extent; i++ {
			// Same order as generatePlacementPoints, 0, -1, +1, -2, +2, ...
			y := i / 2
			if i&1 != 0 {
				y = -y - 1
			}
			x0, y0 := x+d, y+d
			cx, cy := x0+int(k.left), y0+int(k.top)
			if seen[cx]&(1<<cy) == 0 {
				seen[cx] |= 1 << cy
				p.points = append(p.points, patternPoint{uint8(x0) + centerIndex, uint8(y0) + centerIndex})
			}
			for col := x0; col <= x0+int(k.width); col++ {
				for row := y0; row <= y0+int(k.height); row++ {
					if seen[col]&(1<<row) != 0 {
						continue
					}
					seen[col] |= 1 << row
					p.points = append(p.points, patternPoint{uint8(col), uint8(row)})
				}
			}
		}
	}
}

// Small whole pixels make all additions and multiplications here exact.
// With these bounds a non-half quotient is also far enough from a half
// that division cannot round it to one. At an exact half, math.Round
// breaks ties away from zero, so translation need not preserve the offset.
func patternPixel(v float64) bool { return math.Abs(v) <= 1<<25 && v == math.Trunc(v) }

func patternAxis(values *[128]float64, median, length, cell float64, d int) (span, offset uint8, ok bool) {
	if !patternPixel(median) || !patternPixel(length) || length < 0 {
		return 0, 0, false
	}
	a, b := median/cell, (median-length)/cell
	center, corner := math.Round(a), math.Round(b)
	count := int(length / cell)
	if math.Abs(a-center) == 0.5 || math.Abs(b-corner) == 0.5 || 2*d+count > 62 {
		return 0, 0, false
	}
	for i := 0; i <= 2*d; i++ {
		values[centerIndex+i] = roundToNearestCellSize(median+float64(i-d)*cell, cell)
	}
	for i := 0; i <= 2*d+count; i++ {
		values[i] = roundToNearestCellSize(median+(float64(i-d)*cell-length), cell)
	}
	return uint8(count), uint8(center - corner), true
}

func (optim *sizedOptimizer) patternPoints(node *layoutgraph.Node, median *geo.Point, dist float64, self bool, scratch *placementPointsScratch) (uint64, bool) {
	c := optim.cellSize
	// A long-distance tail also queries the set of generated cells. Otherwise
	// only the count of retained keys is read by the next search.
	if optim.fixedOrigin != nil || len(node.LongDistanceNeighborRequirements) > 0 || !patternPixel(c) || c <= 0 || c != node.Graph.CellSize || dist < 1 || dist > 31 || dist != math.Trunc(dist) {
		return 0, false
	}
	d := int(dist)
	w, h := node.Width, node.Height
	if !self {
		w, h = 0, 0
	}
	var xs, ys [128]float64
	width, left, ok := patternAxis(&xs, median.X, w, c, d)
	if !ok {
		return 0, false
	}
	height, top, ok := patternAxis(&ys, median.Y, h, c, d)
	if !ok {
		return 0, false
	}
	key := patternKey{uint8(d), width, height, left, top}
	if optim.patterns == nil {
		optim.patterns = placementPatterns.Get()
	}
	hash := key.radius*5 + width*13 + height*3 + left*4 + top*16
	p := &optim.patterns[hash%uint8(len(optim.patterns))]
	if p.key != key {
		p.build(key)
	}
	if cap(scratch.points) < len(p.points) {
		scratch.points = make([]geo.Point, len(p.points))
	}
	scratch.points = scratch.points[:len(p.points)]
	for i, v := range p.points {
		scratch.points[i] = geo.Point{X: xs[v.x], Y: ys[v.y]}
	}
	scratch.seenCount = len(p.points)

	// Count every original visit, including duplicates. There are 2d+1
	// columns, (d+1)^2 steps in the signed Y loop and 2d(d+1)+1 centers.
	visits := 1 + (int(width)+1)*(int(height)+1)
	if float64(width)*c == w && float64(height)*c == h {
		// iterPlacementsAroundPoint omits the exact center from the rectangle.
		visits--
	}
	return uint64(2*d + 1 + (d+1)*(d+1) + (1+2*d*(d+1))*visits), true
}
