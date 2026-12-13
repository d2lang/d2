package d2talalayout

import (
	"cmp"
	"context"
	"fmt"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

// layoutScore is the stable ordering value for a completed layout attempt.
// Hard geometric defects (shape overlaps and route obstructions through shapes)
// rank strictly ahead of soft penalty (crossings, bends, diagonals, and label
// overlaps). Area with a bounded skew adjustment breaks exact penalty ties.
type layoutScore struct {
	hardDefects int64
	penalty     float64
	area        float64
	skew        float64
}

// compareBeforeArea compares hard defects and soft penalty without breaking
// ties by area.
func (score layoutScore) compareBeforeArea(other layoutScore) int {
	leftFinite := isFiniteResultNumber(score.penalty)
	rightFinite := isFiniteResultNumber(other.penalty)
	if leftFinite != rightFinite {
		if leftFinite {
			return -1
		}
		return 1
	}
	if !leftFinite {
		return 0
	}
	if comparison := cmp.Compare(score.hardDefects, other.hardDefects); comparison != 0 {
		return comparison
	}
	// Approximate equality is not transitive, so using a tolerance here can
	// make the selected seed depend on the order that workers finish.
	return cmp.Compare(score.penalty, other.penalty)
}

// compare reports whether score sorts before, with, or after other. It returns
// -1 when score is better, 0 when both scores are equivalent, and 1 when score
// is worse.
func (score layoutScore) compare(other layoutScore) int {
	if comparison := score.compareBeforeArea(other); comparison != 0 {
		return comparison
	}
	return compareArea(layoutgraph.BalancedArea(score.area, score.skew), layoutgraph.BalancedArea(other.area, other.skew))
}

func compareArea(left, right float64) int {
	leftValid := isFiniteResultNumber(left) && left >= 0
	rightValid := isFiniteResultNumber(right) && right >= 0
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

// seedResult is a successfully validated and scored local layout attempt.
type seedResult struct {
	fixedGapTargets      bool
	horizontalSource     bool
	directionEligible    bool
	staggeredHerd        bool
	noHerdHoles          bool
	keywordOrderDiffers  bool
	centeredBranches     bool
	elasticAllowRelayout bool
	elasticDirected      bool
	elasticRefineRoutes  bool
	elasticTightGaps     bool
	elasticHerdRows      bool
	elasticKeywordOrder  bool
	hasMetrics           bool
	hierarchyOptions     *engine.LayoutOptions
	seed                 int64
	bindings             translation
	graph                *layoutgraph.Graph
	sequenceEdges        map[layoutgraph.EntityID]struct{}
	score                layoutScore
	metrics              quality.Metrics
	resumeGaps           gapReplay
}

// Most candidates have no hierarchy flags. Keep the optional settings
// immutable and return a value copy before changing the next trial.
func (r *seedResult) hierarchyTrialOptions() engine.LayoutOptions {
	if r.hierarchyOptions == nil {
		return engine.LayoutOptions{}
	}
	return *r.hierarchyOptions
}

// inspectQuality returns cached quality.Metrics when available for r.graph
// without re-running quality.Inspect.
func (r seedResult) inspectQuality(ctx context.Context) (quality.Metrics, error) {
	if err := ctx.Err(); err != nil {
		return quality.Metrics{}, err
	}
	if r.hasMetrics {
		return r.metrics, nil
	}
	return quality.Inspect(ctx, r.graph)
}

// evaluateSeedResult validates a completed local attempt against its immutable
// input and computes its ordering score.
func evaluateSeedResult(ctx context.Context, input seedInput, graph *layoutgraph.Graph) (seedResult, error) {
	if err := ctx.Err(); err != nil {
		return seedResult{}, err
	}
	if input.graph == nil {
		return seedResult{}, fmt.Errorf("TALA seed input is empty")
	}
	if graph == nil {
		return seedResult{}, fmt.Errorf("TALA seed result is empty")
	}
	if err := validateCompletedGraph(ctx, graph); err != nil {
		return seedResult{}, fmt.Errorf("validate TALA seed result: %w", err)
	}
	sequenceEdges, err := validateLayoutResultTopology(ctx, input.graph, graph)
	if err != nil {
		return seedResult{}, fmt.Errorf("validate TALA seed result topology: %w", err)
	}
	if err := validateLayoutResultMetadata(ctx, input.graph, graph, sequenceEdges); err != nil {
		return seedResult{}, fmt.Errorf("validate TALA seed result metadata: %w", err)
	}
	score, err := quality.Evaluate(ctx, graph)
	penalty := score.Penalty
	if err != nil {
		return seedResult{}, err
	}
	if !isFiniteResultNumber(penalty) {
		return seedResult{}, fmt.Errorf("TALA seed result has a non-finite score")
	}
	// Include anchor-to-anchor crossings involving nested proxy edges. Two
	// proxy edges sharing a rigid host cannot cross on host-level routes (they
	// share an endpoint), while distinct-host proxy edges that cross both
	// host-to-host and anchor-to-anchor appropriately pay an extra penalty so
	// seeds without anchor crossings win.
	if anchorCrossings, err := placementcost.NestedAnchorCrossings(ctx, graph); err != nil {
		return seedResult{}, err
	} else if anchorCrossings > 0 {
		penalty += float64(anchorCrossings)
	}
	metrics, err := quality.Inspect(ctx, graph)
	if err != nil {
		return seedResult{}, err
	}
	hardDefects := metrics.NodeOverlaps + metrics.RouteObstructions
	return seedResult{
		hasMetrics:    true,
		bindings:      input.bindings,
		graph:         graph,
		sequenceEdges: sequenceEdges,
		score:         layoutScore{hardDefects: hardDefects, penalty: penalty, area: score.Area, skew: score.Skew},
		metrics:       metrics,
	}, nil
}
