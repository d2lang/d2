package d2talalayout

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strconv"
	"sync/atomic"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

const (
	maxSeeds                  = 16
	maxSeedEntries            = maxSeeds * 4
	defaultMaxSeedConcurrency = 4
)

// Options controls deterministic local layout attempts. The zero value uses
// the package defaults. Seeds stored on the D2 graph take precedence over
// Seeds. MaxConcurrency bounds simultaneous attempts; zero selects the package
// default.
type Options struct {
	// Seeds selects deterministic attempts. Nil uses the package defaults; an
	// explicitly empty slice is invalid.
	Seeds []int64 `json:"tala-seeds"`

	// MaxConcurrency bounds simultaneous attempts. Zero uses the package default.
	MaxConcurrency int `json:"-"`
}

// DefaultOptions returns an independent copy of the package defaults.
func DefaultOptions() Options {
	return Options{
		Seeds:          []int64{1, 2, 3},
		MaxConcurrency: defaultSeedConcurrency(),
	}
}

// DefaultLayout lays out graph with fresh default options. Like all D2 layout
// functions, it mutates graph and must not run concurrently against the same
// graph.
func DefaultLayout(ctx context.Context, graph *d2graph.Graph) error {
	return Layout(ctx, graph, nil)
}

type localSeedAttempt struct {
	index  int
	seed   int64
	result seedResult
	err    error
}

func defaultSeedConcurrency() int {
	return min(runtime.GOMAXPROCS(0), defaultMaxSeedConcurrency)
}

func normalizeSeeds(seeds []int64) ([]int64, error) {
	if len(seeds) == 0 {
		return nil, fmt.Errorf("tala requires at least one seed")
	}
	if len(seeds) > maxSeedEntries {
		return nil, fmt.Errorf("tala accepts at most %d seed entries", maxSeedEntries)
	}

	capacity := min(len(seeds), maxSeeds)
	unique := make([]int64, 0, capacity)
	seen := make(map[int64]struct{}, capacity)
	for _, seed := range seeds {
		if _, ok := seen[seed]; ok {
			continue
		}
		seen[seed] = struct{}{}
		unique = append(unique, seed)
		if len(unique) > maxSeeds {
			return nil, fmt.Errorf("tala supports at most %d unique seeds", maxSeeds)
		}
	}
	return unique, nil
}

func seedsFromData(raw any) ([]int64, error) {
	v := reflect.ValueOf(raw)
	if !v.IsValid() || (v.Kind() != reflect.Array && v.Kind() != reflect.Slice) {
		return nil, fmt.Errorf("tala-seeds must be a list of signed 64-bit integers")
	}
	if v.Len() > maxSeedEntries {
		return nil, fmt.Errorf("tala accepts at most %d seed entries", maxSeedEntries)
	}

	seeds := make([]int64, 0, min(v.Len(), maxSeeds))
	for i := 0; i < v.Len(); i++ {
		rawSeed := v.Index(i).Interface()
		seed, err := strconv.ParseInt(fmt.Sprint(rawSeed), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid tala seed at index %d (%v): must be a signed 64-bit integer", i, rawSeed)
		}
		seeds = append(seeds, seed)
	}
	return seeds, nil
}

func layoutPlan(graph *d2graph.Graph, opts *Options) ([]int64, int, error) {
	defaults := DefaultOptions()
	if opts == nil {
		opts = &defaults
	}

	seeds := opts.Seeds
	if seeds == nil {
		seeds = defaults.Seeds
	}
	if graph.Data != nil {
		if raw, ok := graph.Data["tala-seeds"]; ok {
			var err error
			seeds, err = seedsFromData(raw)
			if err != nil {
				return nil, 0, err
			}
		}
	}

	seeds, err := normalizeSeeds(seeds)
	if err != nil {
		return nil, 0, err
	}
	concurrency := opts.MaxConcurrency
	if concurrency == 0 {
		concurrency = defaults.MaxConcurrency
	}
	if concurrency < 0 || concurrency > maxSeeds {
		return nil, 0, fmt.Errorf("tala MaxConcurrency must be between 1 and %d, or zero for the default", maxSeeds)
	}
	if concurrency > len(seeds) {
		concurrency = len(seeds)
	}
	return seeds, concurrency, nil
}

func runLocalSeed(
	ctx context.Context,
	input seedInput,
	index int,
	seed int64,
) (attempt localSeedAttempt) {
	attempt.index = index
	attempt.seed = seed
	defer func() {
		if recover() != nil {
			attempt.result = seedResult{}
			attempt.err = fmt.Errorf("TALA seed layout failed due to an internal invariant")
		}
	}()

	orientation := placement.OrientationTrial{}
	var herds placement.HerdRowsProbe
	trialCtx := placement.WithHerdRowsProbe(placement.WithOrientationTrial(ctx, &orientation), &herds)
	var tightProbe placement.TightGapProbe
	trialCtx = placement.WithTightGapProbe(trialCtx, &tightProbe)
	var keywordProbe hierarchy.KeywordOrderProbe
	if probesKeywordOrders(ctx) {
		trialCtx = hierarchy.WithKeywordOrderProbe(trialCtx, &keywordProbe)
	}
	laidOut, err := runSeed(trialCtx, input, seed)
	if err != nil {
		attempt.err = err
		return attempt
	}
	attempt.result, attempt.err = evaluateSeedResult(ctx, input, laidOut)
	attempt.result.horizontalSource = orientation.SourceEligible
	attempt.result.directionEligible = orientation.DirectionEligible
	attempt.result.staggeredHerd = herds.Staggered
	attempt.result.fixedGapTargets = !tightProbe.CanDiffer
	attempt.result.keywordOrderDiffers = keywordProbe.CanDiffer
	return attempt
}

type localSeedFunc func(index int, seed int64) localSeedAttempt

func coordinateLocalSeeds(ctx context.Context, seeds []int64, concurrency int, run localSeedFunc) (seedResult, error) {
	if len(seeds) == 0 {
		return seedResult{}, fmt.Errorf("tala requires at least one seed")
	}
	if concurrency < 1 {
		return seedResult{}, fmt.Errorf("tala seed concurrency must be positive")
	}
	if concurrency > len(seeds) {
		concurrency = len(seeds)
	}

	bestIndex := -1
	var best seedResult
	attemptErrors := make([]error, len(seeds))
	attemptSeeds(seeds, concurrency, run, func(attempt localSeedAttempt) {
		if attempt.err != nil {
			attemptErrors[attempt.index] = fmt.Errorf("seed %d: %w", attempt.seed, attempt.err)
			return
		}
		comparison := 0
		if bestIndex >= 0 {
			comparison = attempt.result.score.compare(best.score)
		}
		if bestIndex < 0 || comparison < 0 || (comparison == 0 && attempt.index > bestIndex) {
			bestIndex = attempt.index
			best = attempt.result
			best.seed = attempt.seed
		}
	})

	if err := ctx.Err(); err != nil {
		return seedResult{}, fmt.Errorf("tala layout stopped before all seeds completed: %w", err)
	}

	if bestIndex < 0 {
		joined := errors.Join(attemptErrors...)
		if joined == nil {
			return seedResult{}, fmt.Errorf("no TALA seed produced a layout")
		}
		return seedResult{}, fmt.Errorf("all TALA seed attempts failed: %w", joined)
	}
	return best, nil
}

func runLocalSeeds(ctx context.Context, input seedInput, seeds []int64, concurrency int) (seedResult, error) {
	return coordinateLocalSeeds(ctx, seeds, concurrency, func(index int, seed int64) localSeedAttempt {
		return runLocalSeed(ctx, input, index, seed)
	})
}

// Layout runs every configured seed locally, selects the best complete result
// deterministically, and then atomically applies it to graph. It never selects
// a result from only a timing-dependent subset of the configured seeds. The
// caller must not mutate graph concurrently.
func Layout(ctx context.Context, graph *d2graph.Graph, opts *Options) (err error) {
	defer recoverAsError("layout", &err)

	if ctx == nil {
		return fmt.Errorf("TALA layout requires a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if graph == nil || graph.Root == nil {
		return fmt.Errorf("tala requires a D2 graph with a root object")
	}
	seeds, concurrency, err := layoutPlan(graph, opts)
	if err != nil {
		return err
	}
	input, err := newSeedInput(ctx, graph)
	if err != nil {
		return err
	}
	if placePinnedSample(graph, input) {
		return applySeedResult(ctx, graph, seedResult{graph: input.graph, bindings: input.bindings})
	}
	// Logging and request metadata commonly wrap Background with values, leaving
	// Done nil. Give the CPU-heavy engine phase a real cancellation channel so
	// its hot work guards can poll that channel without repeatedly traversing
	// every value wrapper. Values and parent cancellation semantics are retained.
	workCtx := ctx
	cancelWork := func() {}
	if ctx.Done() == nil {
		workCtx, cancelWork = context.WithCancel(ctx)
	}
	defer cancelWork()
	workCtx = hierarchy.WithWrittenOrder(workCtx, input.graph)
	if denseResult, ok, err := tryDenseDirectedLayout(workCtx, graph, input, false); err != nil {
		if workCtx.Err() != nil {
			return err
		}
	} else if ok {
		return applySeedResult(workCtx, graph, denseResult)
	}
	var twoWayFlows atomic.Bool
	workCtx = hierarchy.WithTwoWayFlows(workCtx, &twoWayFlows)
	best, err := runLocalSeeds(probeKeywordOrders(workCtx), input, seeds, concurrency)
	if err != nil {
		if workCtx.Err() == nil && isOVGOrRouteLimitError(err) {
			if fallback, ok, fbErr := tryDenseDirectedLayout(workCtx, graph, input, true); fbErr == nil && ok {
				return applySeedResult(workCtx, graph, fallback)
			}
		}
		return err
	}
	// Some geometry-only finishing passes replace the result without retaining
	// the seed. Keep the winning configured seed for other placements.
	placementSeed := best.seed
	ranks, err := finishLayout(workCtx, graph, input, &best)
	if err != nil {
		return err
	}
	// The passes below must keep the ranks of the drawing they refine. A pass
	// that lays the drawing out again and keeps the new one keeps its ranks.
	twoWayWon := false
	if twoWayFlows.Load() {
		preTwoWay := best.graph
		best, ranks = considerTwoWayFlows(workCtx, graph, input, seeds, concurrency, best, ranks)
		twoWayWon = best.graph != preTwoWay
	}
	workCtx = hierarchy.WithRanks(workCtx, ranks)
	elasticCtx := workCtx
	if twoWayWon {
		elasticCtx = hierarchy.WithTwoWayFlows(workCtx, nil)
	}
	if best.elasticTightGaps {
		elasticCtx = placement.WithTightGaps(elasticCtx)
	}
	if best.elasticHerdRows {
		elasticCtx = placement.WithHerdRows(elasticCtx)
	}
	preElastic := best
	best, err = considerElasticStretch(elasticCtx, graph, input, best)
	if err != nil {
		return err
	}
	if best.graph != preElastic.graph {
		best, err = considerParallelLabelLanes(elasticCtx, graph, input, best)
		if err != nil {
			return err
		}
		best, err = considerPartLabelClearance(elasticCtx, input, best)
		if err != nil {
			return err
		}
	}
	preAnchored := best.graph
	best, ranks, err = considerInterfaceAnchors(workCtx, graph, input, seeds, best, ranks)
	if err != nil {
		return err
	}
	if best.graph != preAnchored {
		workCtx = hierarchy.WithRanks(workCtx, ranks)
		best, err = considerParallelLabelLanes(workCtx, graph, input, best)
		if err != nil {
			return err
		}
		best, err = considerPartLabelClearance(workCtx, input, best)
		if err != nil {
			return err
		}
	}
	best, err = considerGeometryPolish(workCtx, input, best)
	if err != nil {
		return err
	}
	best = considerDenseQualityFallback(workCtx, graph, input, best)
	if canFinishSpacing(graph) {
		best, err = finishSpacing(workCtx, input, best)
		if err != nil {
			return err
		}
	}
	best, err = considerSightlines(workCtx, graph, input, best, preElastic)
	if err != nil {
		return err
	}
	best, err = considerPathLanes(workCtx, graph, input, best)
	if err != nil {
		return err
	}
	best, err = considerLayoutAlternatives(workCtx, graph, input, seeds, concurrency, placementSeed, best)
	if err != nil {
		return err
	}
	applyNonOrthogonalHierarchyContainers(graph, input, best)
	return applySeedResult(workCtx, graph, best)
}

// finishLayout runs every pass that follows the seeds on the selected result.
// Where the selected attempt found a keyworded scope that both sweeps order
// with fewer crossings, it runs them for both orders (finishKeywordOrders).
// It returns the connections that the bound scopes of the result rank, nil
// when it has none (see hierarchy.WithRanks).
func finishLayout(workCtx context.Context, graph *d2graph.Graph, input seedInput, selected *seedResult) (*hierarchy.Ranks, error) {
	if selected.keywordOrderDiffers {
		return finishKeywordOrders(workCtx, graph, input, selected)
	}
	return finishPasses(workCtx, graph, input, selected)
}

// finishPasses runs the passes of finishLayout on one placement of the
// selected seed, and returns the ranks of its bound scopes.
func finishPasses(workCtx context.Context, graph *d2graph.Graph, input seedInput, selected *seedResult) (*hierarchy.Ranks, error) {
	// The passes before the nested placement work on a drawing that does not
	// hold the ranks of the bound scopes yet.
	workCtx = hierarchy.WithRanks(workCtx, nil)
	preTight := workCtx
	workCtx, best, err := considerTightGaps(workCtx, input, *selected)
	if err != nil {
		return nil, err
	}
	tightGapsWon := workCtx != preTight
	preHerd := workCtx
	workCtx, best, err = considerHerdRows(workCtx, input, best)
	if err != nil {
		return nil, err
	}
	herdRowsWon := workCtx != preHerd
	best, err = considerPlacementAxes(workCtx, input, best)
	if err != nil {
		return nil, err
	}
	ordinary := best
	structuralRefined := input.graph.IsRootHierarchy
	// The rigid-container trial as placed, kept even when it loses.
	var compound seedResult
	best, err = considerStructuralCandidate(workCtx, best, func() (seedResult, error) {
		candidate, err := engine.CompoundCandidate(workCtx, best.graph)
		if err != nil {
			return seedResult{}, err
		}
		if candidate == best.graph {
			return best, nil
		}
		result, err := evaluateSeedResult(workCtx, input, candidate)
		if err == nil {
			compound = result
		}
		return result, err
	})
	if err != nil {
		return nil, err
	}
	refineRoutes := supportsRouteRefinements(graph)
	budget := hierarchyPlacementBudget(input.graph)
	var pending seedResult
	nestedDone := false
	var ranks *hierarchy.Ranks
	if best.graph != ordinary.graph {
		structuralRefined = true
		selected := best
		best, err = refineSeedResult(workCtx, selected, func() (seedResult, error) {
			candidate, err := engine.PreserveCompoundRoutes(workCtx, ordinary.graph, selected.graph)
			if err != nil {
				return seedResult{}, err
			}
			return evaluateSeedResult(workCtx, input, candidate)
		})
		if err != nil {
			return nil, err
		}
	} else {
		// A fresh compact trial cannot reproduce a selected rigid-container
		// arrangement and its preserved interior routes.
		var alternative *seedResult
		if refineRoutes {
			alternative = &pending
		}
		best, err = considerCompactHierarchy(workCtx, input, best, alternative, &budget)
		if err != nil {
			return nil, err
		}
		if refineRoutes {
			best, err = considerFlexibleRanks(workCtx, input, best, &budget)
			if err != nil {
				return nil, err
			}
			best, err = considerLoopClearance(workCtx, input, best)
			if err != nil {
				return nil, err
			}
		}
		if compound.graph != nil {
			// The rigid-container trial lost as placed. The nested refinement
			// runs only on a drawing that already has a hierarchy, so the trial
			// never got it. Finish the trial the way a winning one is finished
			// and compare that with the selection.
			placed := compound
			trial, err := refineSeedResult(workCtx, placed, func() (seedResult, error) {
				candidate, err := engine.PreserveCompoundRoutes(workCtx, ordinary.graph, placed.graph)
				if err != nil {
					return seedResult{}, err
				}
				return evaluateSeedResult(workCtx, input, candidate)
			})
			if err != nil {
				return nil, err
			}
			look := hierarchyPlacementBudget(input.graph)
			refined, trialRanks, err := considerHierarchyPlacement(workCtx, graph, input, trial, &look)
			if err != nil {
				return nil, err
			}
			if refined.graph != trial.graph {
				var accept bool
				if refined.score.compare(best.score) < 0 {
					accept, err = structuralTrialImproves(workCtx, best, refined)
					if err != nil {
						return nil, err
					}
				} else if declaresDirection(refined.graph) && hasNestedContainer(refined.graph) {
					kept, err := judgeNestedPlacement(workCtx, best, refined)
					if err != nil {
						return nil, err
					}
					accept = kept.graph == refined.graph
				}
				if !accept {
					accept, err = prefersNestedDirection(workCtx, best, refined)
					if err != nil {
						return nil, err
					}
				}
				if accept {
					best = refined
					structuralRefined = true
					nestedDone = true
					pending = seedResult{}
					ranks = trialRanks
				}
			}
		}
	}
	preNested := best.graph
	// The nested trial starts from the same drawing when it runs below in
	// place of the bound placement.
	unbound, unboundPending := best, pending
	if !nestedDone {
		best, ranks, err = considerHierarchyPlacement(workCtx, graph, input, best, &budget)
		if err != nil {
			return nil, err
		}
		if ranks != nil {
			// The compact layout deferred above leaves the bound scopes unranked.
			pending = seedResult{}
		}
	}
	// finish runs the passes that follow the nested placement on best, which
	// keep the ranks it has, if any.
	finish := func(best, pending seedResult, ranks *hierarchy.Ranks) (seedResult, error) {
		workCtx, structuralRefined := workCtx, structuralRefined
		if ranks != nil {
			workCtx = hierarchy.WithRanks(workCtx, ranks)
		}
		preBands := best.graph
		best, err := considerParallelBands(workCtx, graph, input, best)
		if err != nil {
			return best, err
		}
		if best.graph != ordinary.graph || best.graph != preNested || best.graph != preBands {
			structuralRefined = true
		}

		best, err = finishSelectedLayout(workCtx, graph, input, best, refineRoutes)
		if err != nil {
			return best, err
		}
		if pending.graph != nil {
			best, err = compareRepairedCompactLayout(workCtx, graph, input, best, pending)
			if err != nil {
				return best, err
			}
		}
		preDirected := best.graph
		best, err = considerDirectedScopes(workCtx, graph, input, best, refineRoutes)
		if err != nil {
			return best, err
		}
		best, err = considerStackedTreeLayers(workCtx, graph, input, best, refineRoutes)
		if err != nil {
			return best, err
		}
		best, err = considerHandoffPaths(workCtx, graph, input, best)
		if err != nil {
			return best, err
		}
		directedWon := best.graph != preDirected
		if directedWon {
			structuralRefined = true
		}
		allowRelayout := !structuralRefined && len(best.graph.Nodes) <= 45 && len(best.graph.Edges) <= 75
		best, err = considerPrescaleTrim(workCtx, graph, input, best, allowRelayout, directedWon, refineRoutes)
		if err != nil {
			return best, err
		}
		best, err = considerParallelLabelLanes(workCtx, graph, input, best)
		if err != nil {
			return best, err
		}
		best, err = considerPartLabelClearance(workCtx, input, best)
		if err != nil {
			return best, err
		}
		best.elasticAllowRelayout = allowRelayout
		best.elasticDirected = directedWon
		best.elasticRefineRoutes = refineRoutes
		best.elasticTightGaps = tightGapsWon
		best.elasticHerdRows = herdRowsWon
		return best, nil
	}
	best, err = finish(best, pending, ranks)
	if err != nil {
		return nil, err
	}
	if !nestedDone && ranks != nil && workCtx.Value(boundDrawingKey{}) == nil {
		best, err = considerNestedTrialInstead(workCtx, graph, input, unbound, best, ranks, &budget, func(nested seedResult) (seedResult, error) {
			return finish(nested, unboundPending, nil)
		})
		if err != nil {
			return nil, err
		}
	}
	*selected = best
	return ranks, nil
}

// boundDrawingKey, in a context, keeps the finished bound drawing where the
// nested trial's would win (considerNestedTrialInstead). The tests of the
// bound placement lay out under it, so that they check the bound drawing
// itself.
type boundDrawingKey struct{}

// considerNestedTrialInstead lays out the drawing that the bound placement
// started from with the nested trial instead (considerNestedHierarchy),
// finishes it, and keeps it in place of the finished bound drawing when it
// holds what the keyword asks of the bound scopes (hierarchy.Ranks.Holds),
// turns no more of their connections on a cycle backward, draws no more
// routes as the straight lines left where routing fails
// (countRouteDiagonals), and the nested trial's judge takes it
// (judgeNestedPlacement). The bound placement ranks the scopes as the
// keyword asks, but the trial it replaces often keeps the rule too, and then
// whichever draws better may be the keyword's drawing. The arrows of a cycle
// cannot all run forward; the bound placement turns as few of them as it
// can, and a drawing that turns more breaks the rule further. The judge does
// not count the routes that fail; the bound placement keeps room for routes,
// beside tables for one, where the trial may not. Ties keep the bound
// drawing. A kept drawing holds the ranks, so the passes after keep them in
// it as in the bound one.
//
// The nested drawing is laid out from the same drawing and finished by the
// same passes as the bound one, but without the ranks and with the compact
// layout deferred for it; finish runs those passes.
func considerNestedTrialInstead(ctx context.Context, source *d2graph.Graph, input seedInput, unbound, bound seedResult, ranks *hierarchy.Ranks, budget *hierarchyTrialBudget, finish func(seedResult) (seedResult, error)) (seedResult, error) {
	// Like other optional strategies, a trial that fails leaves the bound
	// drawing in place.
	nested, err := considerNestedHierarchy(ctx, source, input, unbound, budget)
	if err != nil {
		return bound, ctx.Err()
	}
	nested, err = finish(nested)
	if err != nil {
		return bound, ctx.Err()
	}
	if !ranks.Holds(nested.graph) || ranks.AllBackward(nested.graph) > ranks.AllBackward(bound.graph) ||
		countRouteDiagonals(nested.graph) > countRouteDiagonals(bound.graph) {
		return bound, nil
	}
	kept, err := judgeNestedPlacement(ctx, bound, nested)
	if err != nil || kept.graph != nested.graph {
		return bound, err
	}
	return nested, nil
}

// Optional strategies may reject a geometry or exhaust their own search. They
// must not invalidate a complete ordinary result. Caller cancellation remains
// an error; a timing-dependent subset of candidates is never selected.
func considerSeedCandidate(ctx context.Context, incumbent seedResult, build func() (seedResult, error)) (seedResult, error) {
	candidate, err := refineSeedResult(ctx, incumbent, build)
	if err != nil {
		return incumbent, err
	}
	if candidate.score.compare(incumbent.score) < 0 {
		return candidate, nil
	}
	return incumbent, nil
}

// structuralTrialMaxAreaRatio bounds how much a structural post-seed trial
// (herd-row alignment or rigid-container compound placement) may inflate total
// canvas area when it does not eliminate any hard readability defect.
const structuralTrialMaxAreaRatio = 1.35

func considerStructuralCandidate(ctx context.Context, incumbent seedResult, build func() (seedResult, error)) (seedResult, error) {
	candidate, err := refineSeedResult(ctx, incumbent, build)
	if err != nil {
		return incumbent, err
	}
	if candidate.graph == incumbent.graph || candidate.score.compare(incumbent.score) >= 0 {
		return incumbent, nil
	}
	ok, err := structuralTrialImproves(ctx, incumbent, candidate)
	if err != nil {
		return incumbent, err
	}
	if ok {
		return candidate, nil
	}
	return incumbent, nil
}

// structuralTrialImproves verifies that a lower-penalty structural candidate
// does not introduce new hard readability regressions (hidden terminals, node
// overlaps, route obstructions, or text occlusions) or inflate canvas area
// beyond structuralTrialMaxAreaRatio without resolving a hard defect.
func structuralTrialImproves(ctx context.Context, incumbent, candidate seedResult) (bool, error) {
	if incumbent.graph == nil || candidate.graph == nil {
		return false, nil
	}
	before, err := quality.Inspect(ctx, incumbent.graph)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return false, err
		}
		return false, nil
	}
	after, err := quality.Inspect(ctx, candidate.graph)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return false, err
		}
		return false, nil
	}
	if !isFiniteResultNumber(candidate.score.area) {
		return false, nil
	}
	if after.HiddenTerminals > before.HiddenTerminals ||
		after.NodeOverlaps > before.NodeOverlaps ||
		after.RouteObstructions > before.RouteObstructions ||
		after.TextOcclusions > before.TextOcclusions {
		return false, nil
	}
	beforeHard := before.HiddenTerminals + before.NodeOverlaps + before.RouteObstructions + before.TextOcclusions
	afterHard := after.HiddenTerminals + after.NodeOverlaps + after.RouteObstructions + after.TextOcclusions
	if afterHard >= beforeHard && isFiniteResultNumber(incumbent.score.area) && incumbent.score.area > 0 &&
		candidate.score.area > incumbent.score.area*structuralTrialMaxAreaRatio {
		return false, nil
	}
	return true, nil
}

// A routing refinement preserves the selected placement. Its enclosure checks
// retain already-valid interior paths; the completed-layout score does
// not measure their shared fan structure. Validation still runs before apply.
func refineSeedResult(ctx context.Context, incumbent seedResult, build func() (seedResult, error)) (selected seedResult, err error) {
	selected = incumbent
	defer func() {
		if recover() != nil {
			selected, err = incumbent, nil
		}
		if contextErr := ctx.Err(); contextErr != nil {
			err = contextErr
		}
	}()
	candidate, candidateErr := build()
	if candidateErr != nil {
		if errors.Is(candidateErr, context.Canceled) || errors.Is(candidateErr, context.DeadlineExceeded) {
			return incumbent, candidateErr
		}
		return incumbent, nil
	}
	if breaksRanks(ctx, incumbent.graph, candidate.graph) {
		return incumbent, nil
	}
	return candidate, nil
}

// considerHierarchyPlacement ranks the scopes that shape: hierarchy asks to
// rank and the incumbent left unranked, whatever the incumbent scored
// (placeBoundScopes), and returns the drawing with the connections it ranks.
// The keyword is a rule there, so this is their placement, not a trial. When
// there are no such scopes, the drawing is too large for the placement
// (boundPlacementFits), or ranking them fails, the incumbent takes the nested
// trial instead (considerNestedHierarchy), as on a drawing whose keywords bind
// no scope, and no connection counts as ranked.
func considerHierarchyPlacement(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, budget *hierarchyTrialBudget) (seedResult, *hierarchy.Ranks, error) {
	if ranks := boundRanks(incumbent.graph); ranks != nil && boundPlacementFits(incumbent.graph) {
		placed, err := placeBoundScopes(ctx, source, input, incumbent)
		if err != nil || placed.graph != incumbent.graph {
			return placed, ranks, err
		}
	}
	best, err := considerNestedHierarchy(ctx, source, input, incumbent, budget)
	return best, nil, err
}

// boundPlacementFits reports whether g is small enough for the bound
// placement. Its sifting and the routing of its drawing grow with the measure
// hierarchyPlacementBudget uses, shapes squared times connections. At the
// engine's limit of 128 shapes and 256 connections one placement takes seconds
// on a core, and its drawing mostly fails the router's limits after them. The
// bound is that measure for the largest diagram the layout alternatives try,
// 100 shapes and 120 connections.
func boundPlacementFits(g *layoutgraph.Graph) bool {
	nodes, edges := int64(len(g.Nodes)), int64(len(g.Edges))
	return nodes*nodes*edges <= 100*100*120
}

// breaksRanks reports whether candidate draws more of the connections that the
// bound scopes rank backward than incumbent does (see hierarchy.WithRanks).
// Ranking those scopes is their placement, so no refinement may undo it.
func breaksRanks(ctx context.Context, incumbent, candidate *layoutgraph.Graph) bool {
	ranks := hierarchy.RanksFrom(ctx)
	return ranks != nil && incumbent != nil && candidate != nil && candidate != incumbent &&
		ranks.Backward(candidate) > ranks.Backward(incumbent)
}
