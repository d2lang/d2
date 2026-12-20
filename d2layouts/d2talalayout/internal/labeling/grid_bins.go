package labeling

import (
	"math"
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
)

// A block in source order can cover the entire grid when connections
// are listed out of order. For local searches also index each obstacle
// by position. Append-only during greedy placement, including captions.
type labelBins struct {
	blocks, bounds []layoutgraph.RouteBounds
	levels         []map[[2]int][]int
	matches        []int
	blocksOnly     bool
}

const labelBinSize = 128

// Falling back to blocks keeps tile coordinates and their neighbors
// representable on 32-bit platforms, even at extreme zoom or offsets.
func binRange(b layoutgraph.RouteBounds) bool {
	const limit = 1 << 36
	return b.Left >= -limit && b.Right <= limit && b.Top >= -limit && b.Bottom <= limit &&
		b.Left <= b.Right && b.Top <= b.Bottom
}

func (idx *labelBins) addNode(n *layoutgraph.Node) {
	b := layoutgraph.NewRouteBounds()
	b.IncludeBox(n.Box)
	idx.add(b)
}

func (idx *labelBins) add(b layoutgraph.RouteBounds) {
	i := len(idx.bounds)
	idx.bounds = append(idx.bounds, b)
	block := nextLabelBlock(&idx.blocks, i)
	block.Left, block.Top = min(block.Left, b.Left), min(block.Top, b.Top)
	block.Right, block.Bottom = max(block.Right, b.Right), max(block.Bottom, b.Bottom)
	if idx.blocksOnly || b.Left > b.Right || b.Top > b.Bottom {
		return
	}
	if !binRange(b) {
		idx.blocksOnly = true
		return
	}

	// Store one entry, even for a long route. Choose the first scale
	// where its far corner is at most one tile away in either direction.
	for level, side := 0, float64(labelBinSize); ; level, side = level+1, side*2 {
		if level == len(idx.levels) {
			idx.levels = append(idx.levels, nil)
		}
		x, y := int(math.Floor(b.Left/side)), int(math.Floor(b.Top/side))
		if int(math.Floor(b.Right/side)) > x+1 || int(math.Floor(b.Bottom/side)) > y+1 {
			continue
		}
		if idx.levels[level] == nil {
			idx.levels[level] = make(map[[2]int][]int)
		}
		key := [2]int{x, y}
		idx.levels[level][key] = append(idx.levels[level][key], i)
		return
	}
}

// Check one extra tile on the left and above. Sort only the local hits
// back into source order before testing the actual boxes and segments.
func (idx *labelBins) query(box layoutgraph.RouteBounds, guard *labelPlacementWorkGuard) ([]int, error) {
	idx.matches = idx.matches[:0]
	for i, bins := range idx.levels {
		if bins == nil {
			continue
		}
		side := math.Ldexp(labelBinSize, i)
		x0, y0 := int(math.Floor(box.Left/side))-1, int(math.Floor(box.Top/side))-1
		x1, y1 := int(math.Floor(box.Right/side)), int(math.Floor(box.Bottom/side))
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				if err := guard.step(); err != nil {
					return nil, err
				}
				for _, j := range bins[[2]int{x, y}] {
					if err := guard.step(); err != nil {
						return nil, err
					}
					b := idx.bounds[j]
					if box.Left <= b.Right && box.Right >= b.Left && box.Top <= b.Bottom && box.Bottom >= b.Top {
						idx.matches = append(idx.matches, j)
					}
				}
			}
		}
	}
	if n := len(idx.matches); n > 1 {
		if err := guard.add(int64(n) * int64(bits.Len(uint(n-1)))); err != nil {
			return nil, err
		}
		xsort.Ordered(idx.matches)
	}
	return idx.matches, nil
}
