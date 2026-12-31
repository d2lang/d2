package gridspacing

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

type TurnMode uint8

const (
	// FirstLocal keeps the original track order before channel balancing.
	// Equally short tracks can leave very different approaches for taps.
	FirstLocal TurnMode = iota
	Shortest
	// Simplify also removes bends without saving distance.
	Simplify
)

// ShorterTurn looks for a clear reduction in an orthogonal route.
// Keep the axes at both ends of the replaced span. The caller checks
// attachment directions, obstacles and contacts in its own drawing.
// A nil result means there is no clear improvement.
func ShorterTurn(path geo.Route, mode TurnMode, clear func(trial geo.Route, first, last int) (bool, error)) (geo.Route, error) {
	// Bound the quadratic scan on winding routes. A change removes at
	// least two turns, so looking for another one must terminate.
	if len(path) > 32 {
		return nil, nil
	}
	var best geo.Route
	var saved, changed float64
	for i := 0; i+4 < len(path); i++ {
		a := path[i]
		horizontal := a.Y == path[i+1].Y
		var length float64
		for j := i + 1; j < len(path) && (mode != FirstLocal || j <= i+4); j++ {
			prev, b := path[j-1], path[j]
			length += math.Abs(b.X-prev.X) + math.Abs(b.Y-prev.Y)
			if j < i+4 || horizontal == (b.Y == prev.Y) {
				continue
			}
			gain := length - math.Abs(a.X-b.X) - math.Abs(a.Y-b.Y)
			if gain < saved || mode != Simplify && gain <= .001 {
				continue
			}
			bend := geo.Point{X: a.X, Y: b.Y}
			if horizontal {
				bend.X, bend.Y = b.X, a.Y
			}
			// Prefer fewer bends, then the smallest affected stretch
			// when several spans remove the same reversal.
			size := len(path) - (j - i) + 2
			if bend == *a || bend == *b {
				size--
			}
			if best != nil && gain == saved && (size > len(best) || size == len(best) && length >= changed) {
				continue
			}
			trial := make(geo.Route, 0, size)
			trial = append(trial, path[:i+1]...)
			if bend != *a && bend != *b {
				trial = append(trial, &bend)
			}
			trial = append(trial, path[j:]...)
			ok, err := clear(trial, i, j)
			if err != nil {
				return nil, err
			}
			if ok {
				if mode == FirstLocal {
					return trial, nil
				}
				best, saved, changed = trial, gain, length
			}
		}
	}
	return best, nil
}
