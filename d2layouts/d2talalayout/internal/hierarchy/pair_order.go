package hierarchy

import (
	"cmp"
	"context"
)

// Single-rank sifting can settle in a local minimum where moving either of
// two parallel edges alone introduces a crossing. Exchange their endpoints
// together when doing so strictly reduces the crossing count over all three
// affected rank boundaries. Long connections participate via their dummies.
func untangleAdjacentLevels(ctx context.Context, levels map[int][]*placementNode) error {
	const budget = 200_000
	work := 0
	for {
		changed := false
		for level := 0; level+1 < len(levels); level++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			upper, lower := levels[level], levels[level+1]
			if len(upper) < 2 || len(lower) < 2 {
				continue
			}
			best, ui, li := 0, -1, -1
			var deltas [2][]int
			for side, row := range [2][]*placementNode{upper, lower} {
				deltas[side] = make([]int, len(row)-1)
				for i := range deltas[side] {
					a, b := row[i], row[i+1]
					if len(a.children) != 0 || len(b.children) != 0 {
						continue
					}
					cost := int64(len(a.aboves))*int64(len(b.aboves)) + int64(len(a.belows))*int64(len(b.belows)) + 1
					if cost > int64(budget-work) {
						return ctx.Err()
					}
					work += int(cost)
					delta := swapCrossingDelta(a.aboves, b.aboves) + swapCrossingDelta(a.belows, b.belows)
					deltas[side][i] = delta
					// A joint move can unlock an ordinary one on the next sweep.
					if delta < best {
						best, ui, li = delta, -1, -1
						if side == 0 {
							ui = i
						} else {
							li = i
						}
					}
				}
			}
			for i, a := range upper[:len(upper)-1] {
				b := upper[i+1]
				if len(a.children) != 0 || len(b.children) != 0 {
					continue
				}
				for j, c := range lower[:len(lower)-1] {
					work++
					if work >= budget {
						return ctx.Err()
					}
					d := lower[j+1]
					if len(c.children) != 0 || len(d.children) != 0 {
						continue
					}
					_, ac := a.belows[c]
					_, bd := b.belows[d]
					_, ad := a.belows[d]
					_, bc := b.belows[c]
					if !ac || !bd || ad && bc {
						continue
					}
					// Both single-rank deltas count the new crossing between
					// a-c and b-d. Exchanging both ends keeps them parallel.
					delta := deltas[0][i] + deltas[1][j] - 2
					if delta < best {
						best, ui, li = delta, i, j
					}
				}
			}
			if best < 0 {
				if ui >= 0 {
					upper[ui], upper[ui+1] = upper[ui+1], upper[ui]
					computeLevelRanks(upper)
				}
				if li >= 0 {
					lower[li], lower[li+1] = lower[li+1], lower[li]
					computeLevelRanks(lower)
				}
				changed = true
			}
		}
		if !changed {
			return ctx.Err()
		}
	}
}

func swapCrossingDelta(left, right map[*placementNode]struct{}) int {
	delta := 0
	for a := range left {
		for b := range right {
			delta += cmp.Compare(b.rank, a.rank)
		}
	}
	return delta
}
