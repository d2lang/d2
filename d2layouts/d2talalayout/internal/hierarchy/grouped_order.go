package hierarchy

import (
	"context"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
)

// Larger panels use alternating barycenter sweeps. Sorting only siblings
// keeps every subtree contiguous; accepting strict improvements keeps the
// best available order and makes the declaration-order tie break stable.
func sweepGroupedHandoffLeaves(ctx context.Context, leaves [2][]*layoutgraph.Node, links [][2]int) (map[*layoutgraph.Node]int, error) {
	var rows [2][]int
	var roots [2]*layoutgraph.Node
	children := make(map[*layoutgraph.Node][]*layoutgraph.Node)
	indices := make(map[*layoutgraph.Node]int)
	seen := make(map[*layoutgraph.Node]bool)
	for side, group := range leaves {
		for i, leaf := range group {
			indices[leaf] = i
			for n := leaf; n != nil && !seen[n]; n = n.Container {
				seen[n] = true
				if n.Container == nil {
					roots[side] = n
				} else {
					children[n.Container] = append(children[n.Container], n)
				}
			}
		}
	}
	type center struct{ sum, count int }
	order := func(side int, centers map[*layoutgraph.Node]center) []int {
		ranks := make([]int, len(leaves[side]))
		at := 0
		var walk func(*layoutgraph.Node)
		walk = func(n *layoutgraph.Node) {
			if len(children[n]) == 0 {
				ranks[indices[n]] = at
				at++
				return
			}
			cs := children[n]
			if centers != nil {
				cs = slices.Clone(cs)
				xsort.StableFunc(cs, func(a, b *layoutgraph.Node) int {
					x, y := centers[a], centers[b]
					return x.sum*y.count - y.sum*x.count
				})
			}
			for _, child := range cs {
				walk(child)
			}
		}
		walk(roots[side])
		return ranks
	}
	for side := range rows {
		rows[side] = order(side, nil)
	}
	best := groupedOrderCost(rows[0], rows[1], links)
	for range 8 {
		changed := false
		for side := range rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			centers := make(map[*layoutgraph.Node]center)
			for _, pair := range links {
				for n := leaves[side][pair[side]]; n != nil; n = n.Container {
					c := centers[n]
					c.sum += rows[1-side][pair[1-side]]
					c.count++
					centers[n] = c
				}
			}
			trial := rows
			trial[side] = order(side, centers)
			cost := groupedOrderCost(trial[0], trial[1], links)
			if slices.Compare(cost[:], best[:]) < 0 {
				rows, best, changed = trial, cost, true
			}
		}
		if !changed {
			break
		}
	}
	return groupedRank(leaves, rows), nil
}

func groupedOrderCost(a, b []int, links [][2]int) [2]int {
	var cost [2]int
	for i, p := range links {
		for _, q := range links[:i] {
			if (a[p[0]]-a[q[0]])*(b[p[1]]-b[q[1]]) < 0 {
				cost[0]++
			}
		}
		// Rank centers on a common normalized scale break crossing-count ties.
		delta := (2*a[p[0]]+1)*len(b) - (2*b[p[1]]+1)*len(a)
		cost[1] += max(delta, -delta)
	}
	return cost
}

func groupedRank(leaves [2][]*layoutgraph.Node, rows [2][]int) map[*layoutgraph.Node]int {
	rank := map[*layoutgraph.Node]int{}
	for side, group := range leaves {
		for i, leaf := range group {
			for n := leaf; n != nil; n = n.Container {
				if r, ok := rank[n]; !ok || rows[side][i] < r {
					rank[n] = rows[side][i]
				}
			}
		}
	}
	return rank
}
