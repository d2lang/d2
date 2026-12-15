package sequencediagram

import "sort"

// verticalIndex skips runs entirely above or below a caption. Keep source
// order: overlapping deliveries and nested spans need not be ordered by
// their top or bottom coordinate. Prefix maxima and suffix minima are
// monotone even when an earlier delivery arrives later.
type verticalIndex []struct {
	bottom, top float64
}

func indexIntervals(n int, interval func(i int) (top, bottom float64)) verticalIndex {
	index := make(verticalIndex, n)
	for i := range index {
		index[i].top, index[i].bottom = interval(i)
		if i > 0 {
			index[i].bottom = max(index[i].bottom, index[i-1].bottom)
		}
	}
	for i := n - 2; i >= 0; i-- {
		index[i].top = min(index[i].top, index[i+1].top)
	}
	return index
}

// window returns a half-open range of possible overlaps. Callers still
// test each candidate against the actual painted geometry.
func (index verticalIndex) window(top, bottom float64) (int, int) {
	start := sort.Search(len(index), func(i int) bool { return index[i].bottom > top })
	end := sort.Search(len(index), func(i int) bool { return index[i].top >= bottom })
	return start, max(start, end)
}

// A label can move while a run is being packed. Expand only the affected
// prefixes and suffixes. Keeping the old extent, too, is conservative.
func (index verticalIndex) include(i int, top, bottom float64) {
	for j := i; j < len(index) && bottom > index[j].bottom; j++ {
		index[j].bottom = bottom
	}
	for j := i; j >= 0 && top < index[j].top; j-- {
		index[j].top = top
	}
}
