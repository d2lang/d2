package sequencediagram

import "math"

// All constraints point right. The earliest legal center for every actor
// gives the narrowest diagram. A long message can leave the actors between
// its endpoints free to move without increasing that width.
func laneCenters(left, right []float64, incoming [][]laneConstraint, gap, step float64, balance bool) []float64 {
	n := len(left)
	centers := make([]float64, n)
	centers[0] = left[0]
	distance := func(i int) float64 {
		return max(right[i-1]+left[i]+gap, step)
	}
	earliest := func(i int) float64 {
		x := centers[i-1] + distance(i)
		for _, c := range incoming[i] {
			x = max(x, centers[c.from]+c.distance)
		}
		return x
	}
	for i := 1; i < n; i++ {
		centers[i] = earliest(i)
	}
	if !balance || n < 3 {
		return centers
	}

	// Solve backwards with both outer actors fixed to get the latest
	// possible center of each interior actor, including nonadjacent bounds.
	latest := make([]float64, n)
	for i := 1; i < n-1; i++ {
		latest[i] = math.Inf(1)
	}
	latest[n-1] = centers[n-1]
	for i := n - 1; i > 1; i-- {
		latest[i-1] = min(latest[i-1], latest[i]-distance(i))
		for _, c := range incoming[i] {
			latest[c.from] = min(latest[c.from], latest[i]-c.distance)
		}
	}

	// Between fixed actors, share the extra width evenly. Recheck each
	// lower bound against the centers already chosen: a message can cross
	// a fixed actor and constrain two otherwise independent runs.
	for start, end := 0, 1; end < n; end++ {
		if latest[end]-centers[end] > 1e-6 {
			continue
		}
		for i := start + 1; i < end; i++ {
			want := centers[i] + math.Round((latest[i]-centers[i])*float64(i-start)/float64(end-start))
			centers[i] = max(earliest(i), min(latest[i], want))
		}
		start = end
	}
	return centers
}
