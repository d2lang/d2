package quality

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// Score keeps readability separate from the size and proportions of the drawing.
// Diagnostic geometry from Inspect is deliberately absent from this ordering.
type Score struct{ Penalty, Area, Skew float64 }

// Evaluate measures the drawing bounds once for both area and skew.
func Evaluate(ctx context.Context, graph *layoutgraph.Graph) (Score, error) {
	score, _, err := evaluateWithLimit(ctx, graph, maxEvaluationWorkUnits)
	return score, err
}

// Compare uses the same bounded tie-breaker as the seed-result comparator.
func (score Score) Compare(other Score) int {
	if comparison := compareNumber(score.Penalty, other.Penalty, false); comparison != 0 {
		return comparison
	}
	return compareNumber(layoutgraph.BalancedArea(score.Area, score.Skew), layoutgraph.BalancedArea(other.Area, other.Skew), true)
}

func compareNumber(left, right float64, nonnegative bool) int {
	leftValid := finite(left) && (!nonnegative || left >= 0)
	rightValid := finite(right) && (!nonnegative || right >= 0)
	if leftValid && !rightValid {
		return -1
	}
	if !leftValid && rightValid {
		return 1
	}
	if !leftValid {
		return 0
	}
	return cmp.Compare(left, right)
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
