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
)

const (
	maxSeeds                  = 16
	maxSeedEntries            = maxSeeds * 4
	defaultMaxSeedConcurrency = 5
)

// Options controls deterministic local layout attempts. The zero value uses
// the package defaults. Seeds stored on the D2 graph take precedence over
// Seeds. MaxConcurrency bounds simultaneous attempts; zero selects the package
// default.
type Options struct {
	// Seeds selects deterministic attempts. Nil uses the package defaults; an
	// explicitly empty slice is invalid. The default sequence enables an
	// automatic placement trial. A different sequence or an explicit
	// tala-seeds entry on the graph limits the search to configured seeds.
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

func (opts *Options) workers() int {
	if opts == nil || opts.MaxConcurrency == 0 {
		return defaultSeedConcurrency()
	}
	return opts.MaxConcurrency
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
	concurrency := opts.workers()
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
) localSeedAttempt {
	return runLocalSeedOptions(ctx, input, index, seed, false, nil)
}

func runLocalSeedOptions(
	ctx context.Context,
	input seedInput,
	index int,
	seed int64,
	capturePreGap bool,
	check func(context.Context, *layoutgraph.Graph) error,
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
	trialCtx = engine.WrapFastContext(trialCtx)
	opts := engine.LayoutOptions{Seed: seed, CheckPlacement: check}
	var replay gapReplay
	if capturePreGap && !layoutgraph.HasTransactionWorkGuard(ctx) {
		// An anchor finishes every initial seed. Other trials wait for seed
		// selection before spending a worker on an alternative spacing.
		var ahead *anchorGapReplay
		if seedsRunConcurrently && check == nil {
			if spare, _ := ctx.Value(anchorSpareKey{}).(*atomic.Int32); spare != nil {
				ahead = &anchorGapReplay{spare: spare}
				defer ahead.work.Wait()
			}
		}
		opts.PreGapCheckpoint = func(cp *engine.PreGapCheckpoint) { replay = ahead.start(ctx, cp) }
		opts.KeepPreGap = func() bool { return tightProbe.CanDiffer }
	}
	laidOut, err := runSeedWithOptions(trialCtx, input, opts)
	if err != nil {
		attempt.err = err
		return attempt
	}
	attempt.result, attempt.err = evaluateSeedResult(ctx, input, laidOut)
	attempt.result.set(seedHorizontalSource, orientation.SourceEligible)
	attempt.result.set(seedDirectionEligible, orientation.DirectionEligible)
	attempt.result.set(seedStaggeredHerd, herds.Staggered)
	attempt.result.set(seedNoHerdHoles, !herds.CanClose)
	attempt.result.set(seedFixedGapTargets, !tightProbe.CanDiffer)
	attempt.result.set(seedKeywordOrderDiffers, keywordProbe.CanDiffer)
	attempt.result.resumeGaps = replay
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
		if attempt.err == errUnpromisingSeed {
			// Both reference attempts have already succeeded.
			return
		}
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
		return runLocalSeedOptions(ctx, input, index, seed, true, nil)
	})
}

// Layout starts every configured seed locally and atomically applies the
// best complete result. A later seed can stop after placement when the
// first two layouts give strong evidence against it. The decision depends
// only on configured order and geometry, never on worker timing. The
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
	if graph.HasCycles() {
		return layoutCycles(ctx, graph, opts)
	}
	if graph.HasEdgeEndpoints() {
		return layoutJunctions(ctx, graph, opts)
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
	workCtx = placement.WithPlacementMemo(workCtx)
	workCtx = hierarchy.WithOrderMemo(workCtx)
	workCtx = hierarchy.WithWrittenOrder(workCtx, input.graph)
	// The regular layout challenges a dense drawing of a diagram that writes
	// orthogonal: false if the drawing has a flaw (challengeDense).
	var dense seedResult
	var denseFlaws drawnFlaws
	if denseResult, ok, err := tryDenseDirectedLayout(workCtx, graph, input, false); err != nil {
		if workCtx.Err() != nil {
			return err
		}
	} else if ok {
		if graph.Root.IsNonOrthogonalHierarchy() {
			denseResult, err = considerCurvePlacement(workCtx, graph, input, denseResult)
			if err != nil {
				return err
			}
			if regularMayChallenge(input.graph) {
				denseFlaws, err = measureResult(workCtx, graph, denseResult, writtenFlow(input.graph))
				if ctxErr := workCtx.Err(); ctxErr != nil {
					return ctxErr
				}
				if err == nil && denseFlaws.main()+denseFlaws.minor() > 0 {
					dense = denseResult
				}
			}
		}
		if dense.graph == nil {
			return applySeedResult(workCtx, graph, denseResult)
		}
	}
	// Once the dense layout has drawn the diagram, a failure of the regular
	// one leaves that drawing, unless the caller has stopped.
	orDense := func(err error) error {
		if dense.graph != nil && workCtx.Err() == nil {
			return applySeedResult(workCtx, graph, dense)
		}
		return err
	}
	// To challenge the dense drawing, the regular layout starts from its
	// first seed only: about half the work of the full search, and nearly
	// every drawing it would replace the dense one with. It does not grow a
	// shape past its own size (placement.KeepShapeSizes): not to space out
	// the ends of its connections, for which curved connections need no
	// room, nor to match the other shapes of its cluster or its run of
	// steps, which made its drawing taller or wider than it needs to be.
	if dense.graph != nil {
		seeds, concurrency = seeds[:1], 1
		workCtx = placement.KeepShapeSizes(workCtx)
	}
	var twoWayFlows atomic.Bool
	workCtx = hierarchy.WithTwoWayFlows(workCtx, &twoWayFlows)
	best, reserve, err := runLayoutSeeds(probeKeywordOrders(workCtx), graph, input, seeds, concurrency)
	if dense.graph != nil {
		err = noteChallenge(workCtx, err)
		if err == nil && !worthFinishing(workCtx, graph, input, best, denseFlaws) {
			return applySeedResult(workCtx, graph, dense)
		}
	}
	if err != nil {
		if dense.graph == nil && workCtx.Err() == nil && isOVGOrRouteLimitError(err) {
			if fallback, ok, fbErr := tryDenseDirectedLayout(workCtx, graph, input, true); fbErr == nil && ok {
				return applySeedResult(workCtx, graph, fallback)
			}
		}
		return orDense(err)
	}
	// layoutPlan caps the starting batch at the number of seeds. They
	// have all joined. Finishing can use the full configured allowance:
	// e.g. three interface trials alongside ordinary and automatic placement.
	concurrency = opts.workers()

	// A default search can spend one worker on a different placement while
	// the selected seeds finish. Keep the comparison independent of scheduling.
	plan := chooseAutomaticLayout(workCtx, graph, input, seeds, best)
	var trial seedResult
	if plan.seed != 0 && seedsRunConcurrently && concurrency > 1 {
		runParallelTasks(2, func(i int) {
			if i == 0 {
				err = finishConfigured(workCtx, graph, input, seeds, concurrency-1, &twoWayFlows, reserve, &best)
			} else {
				trial = plan.build(workCtx, graph, input)
			}
		})
	} else {
		err = finishConfigured(workCtx, graph, input, seeds, concurrency, &twoWayFlows, reserve, &best)
		if err == nil && plan.seed != 0 {
			trial = plan.build(workCtx, graph, input)
		}
	}
	if err != nil {
		return orDense(err)
	}
	if trial.graph != nil {
		best, err = selectAutomaticLayout(workCtx, graph, input, best, trial)
		if err != nil {
			return orDense(err)
		}
	}
	if dense.graph != nil {
		if best, err = challengeOrKeep(workCtx, graph, input, dense, denseFlaws, best); err != nil {
			return err
		}
		return applySeedResult(workCtx, graph, best)
	}
	applyNonOrthogonalHierarchyContainers(graph, input, best.graph)
	return applySeedResult(workCtx, graph, best)
}

// trialWorkersKey carries the workers still available for independent
// finishing passes. A parallel seed or replay occupies one worker itself.
type trialWorkersKey struct{}

// runParallelTrials reports whether it ran the batch. With one worker,
// callers keep their serial early exits and transaction accounting.
func runParallelTrials(ctx context.Context, n int, shared *layoutgraph.Graph, run func(int)) bool {
	workers, _ := ctx.Value(trialWorkersKey{}).(int)
	workers = min(workers, n)
	if !seedsRunConcurrently || workers < 1 || n < 2 || layoutgraph.HasTransactionWorkGuard(ctx) {
		return false
	}
	// A search can borrow workers released by its siblings. Borrow only
	// for this batch and never wait for another search to finish.
	spare, _ := ctx.Value(anchorSpareKey{}).(*atomic.Int32)
	if spare == nil && workers < n {
		spare, _ = ctx.Value(previewSpareKey{}).(*atomic.Int32)
	}
	if spare != nil {
		for available := spare.Load(); available > 0 && workers < n; available = spare.Load() {
			extra := min(available, int32(n-workers))
			if spare.CompareAndSwap(available, available-extra) {
				workers += int(extra)
				defer spare.Add(extra)
				break
			}
		}
	}
	if workers < 2 {
		return false
	}
	if shared != nil {
		shared.MarkSharedInput()
	}
	runParallelTasks(workers, func(i int) {
		for ; i < n; i += workers {
			run(i)
		}
	})
	return true
}

// runTrialGroups divides the trial workers among independent candidates
// that may each start further trials. A worker serving several candidates
// in sequence always gives each of them a single slot.
func runTrialGroups(ctx context.Context, n int, run func(context.Context, int)) bool {
	workers, _ := ctx.Value(trialWorkersKey{}).(int)
	return runParallelTrials(ctx, n, nil, func(i int) {
		slots := workers / n
		if i < workers%n {
			slots++
		}
		run(context.WithValue(ctx, trialWorkersKey{}, max(1, slots)), i)
	})
}

func finishConfigured(workCtx context.Context, graph *d2graph.Graph, input seedInput, seeds []int64, concurrency int, twoWayFlows *atomic.Bool, reserve seedSketch, selected *seedResult) error {
	workCtx = context.WithValue(workCtx, trialWorkersKey{}, concurrency)
	best := *selected
	// Some geometry-only finishing passes replace the result without retaining
	// the seed. Keep the winning configured seed for other placements.
	placementSeed := best.seed
	var replay *localSeedAttempt
	var preElastic seedResult
	var anchors anchorPlan
	var err error
	finish := func(workCtx context.Context, concurrency int) error {
		// A change of keyword order forks the finishing path. Only the
		// ordinary path can use the same resize preview through both passes.
		var stretch *stretchPreview
		trimCtx := workCtx
		if seedsRunConcurrently && concurrency >= 2 && !best.has(seedKeywordOrderDiffers) && !layoutgraph.HasTransactionWorkGuard(workCtx) {
			stretch = new(stretchPreview)
			trimCtx = context.WithValue(workCtx, stretchPreviewKey{}, stretch)
		}
		var bars *barPreview
		replay, bars, err = finishWithBars(workCtx, trimCtx, graph, input, seeds, concurrency, &best, reserve)
		if err != nil {
			return err
		}
		trimmed := best.graph
		barCtx := workCtx
		if twoWayFlows.Load() {
			preTwoWay := best.graph
			best = considerTwoWayFlows(workCtx, graph, input, seeds, concurrency, best)
			if best.graph != preTwoWay {
				barCtx = hierarchy.WithTwoWayFlows(workCtx, nil)
				bars = nil
			}
		}
		best, err = considerKeywordFlowAxisBars(barCtx, graph, input, seeds, concurrency, placementSeed, best, supportsRouteRefinements(graph), bars)
		if err != nil {
			return err
		}
		elasticCtx := barCtx
		if best.has(seedElasticTightGaps) {
			elasticCtx = placement.WithTightGaps(elasticCtx)
		}
		if best.has(seedElasticHerdRows) {
			elasticCtx = placement.WithHerdRows(elasticCtx)
		}
		if best.has(seedElasticKeywordOrder) {
			elasticCtx = hierarchy.WithKeywordOrder(elasticCtx)
		}
		preElastic = best
		if best.graph != trimmed {
			// Flow selection can switch the layout context as well as the drawing.
			stretch = nil
		}
		best, err = stretchWithPreview(elasticCtx, graph, input, best, stretch)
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
		anchors, err = planInterfaceAnchors(workCtx, seeds, placementSeed, best)
		return err
	}
	var preview trialPreview
	preview.plan(workCtx, graph, input, seeds, concurrency, best)
	if err = preview.run(workCtx, graph, input, concurrency, &anchors, finish); err != nil {
		return err
	}
	preAnchored := best.graph
	best, err = considerInterfaceAnchors(workCtx, graph, input, best, anchors, preview.completed)
	if err != nil {
		return err
	}
	if best.graph != preAnchored {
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
		best, err = finishSpacing(workCtx, input, best, rankedScopes(input.graph))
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
	best, err = considerParallelStages(workCtx, graph, input, best)
	if err != nil {
		return err
	}
	best, err = considerLayoutAlternatives(workCtx, graph, input, seeds, concurrency, placementSeed, best, &preview)
	if err != nil {
		return err
	}
	best, err = considerReservedSeed(workCtx, graph, input, best, reserve, replay)
	if err != nil {
		return err
	}
	*selected = best
	return nil
}

// finishLayout runs every pass that follows the seeds on the selected result.
// Where the selected attempt found a keyworded scope that both sweeps order
// with fewer crossings, it runs them for both orders (finishKeywordOrders).
func finishLayout(workCtx context.Context, graph *d2graph.Graph, input seedInput, selected *seedResult) error {
	if selected.has(seedKeywordOrderDiffers) {
		return finishKeywordOrders(workCtx, graph, input, selected)
	}
	return finishPasses(workCtx, graph, input, selected)
}

// finishPasses runs the passes of finishLayout on one placement of the
// selected seed.
func finishPasses(workCtx context.Context, graph *d2graph.Graph, input seedInput, selected *seedResult) error {
	preTight := workCtx
	workCtx, best, err := considerTightGaps(workCtx, input, *selected)
	if err != nil {
		return err
	}
	tightGapsWon := workCtx != preTight
	preHerd := workCtx
	workCtx, best, err = considerHerdRows(workCtx, input, best)
	if err != nil {
		return err
	}
	herdRowsWon := workCtx != preHerd
	best, err = considerPlacementAxes(workCtx, input, best)
	if err != nil {
		return err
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
			result.seed = best.seed
			compound = result
		}
		return result, err
	})
	if err != nil {
		return err
	}
	refineRoutes := supportsRouteRefinements(graph)
	budget := hierarchyPlacementBudget(input.graph)
	var pending seedResult
	nestedDone := false
	if best.graph != ordinary.graph {
		structuralRefined = true
		selected := best
		best, err = refineSeedResult(workCtx, selected, func() (seedResult, error) {
			candidate, err := engine.PreserveCompoundRoutes(workCtx, ordinary.graph, selected.graph)
			if err != nil {
				return seedResult{}, err
			}
			result, err := evaluateSeedResult(workCtx, input, candidate)
			if err == nil {
				result.seed = selected.seed
			}
			return result, err
		})
		if err != nil {
			return err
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
			return err
		}
		if refineRoutes {
			best, err = considerFlexibleRanks(workCtx, input, best, &budget)
			if err != nil {
				return err
			}
			best, err = considerLoopClearance(workCtx, input, best)
			if err != nil {
				return err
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
				result, err := evaluateSeedResult(workCtx, input, candidate)
				if err == nil {
					result.seed = placed.seed
				}
				return result, err
			})
			if err != nil {
				return err
			}
			look := hierarchyPlacementBudget(input.graph)
			refined, err := considerNestedHierarchy(workCtx, graph, input, trial, &look)
			if err != nil {
				return err
			}
			if refined.graph != trial.graph {
				var accept bool
				if refined.score.compare(best.score) < 0 {
					accept, err = structuralTrialImproves(workCtx, best, refined)
					if err != nil {
						return err
					}
				} else if declaresDirection(refined.graph) && hasNestedContainer(refined.graph) {
					kept, err := judgeNestedPlacementMode(workCtx, best, refined, supportsNestedStyles(graph))
					if err != nil {
						return err
					}
					accept = kept.graph == refined.graph
				}
				if !accept {
					accept, err = prefersNestedDirection(workCtx, best, refined)
					if err != nil {
						return err
					}
				}
				if accept {
					best = refined
					structuralRefined = true
					nestedDone = true
					pending = seedResult{}
				}
			}
		}
	}
	preNested := best.graph
	if !nestedDone {
		best, err = considerNestedHierarchy(workCtx, graph, input, best, &budget)
		if err != nil {
			return err
		}
	}
	preBands := best.graph
	best, err = considerParallelBands(workCtx, graph, input, best)
	if err != nil {
		return err
	}
	if best.graph != ordinary.graph || best.graph != preNested || best.graph != preBands {
		structuralRefined = true
	}

	best, err = finishSelectedLayout(workCtx, graph, input, best, refineRoutes)
	if err != nil {
		return err
	}
	if pending.graph != nil {
		best, err = compareRepairedCompactLayout(workCtx, graph, input, best, pending)
		if err != nil {
			return err
		}
	}
	preDirected := best.graph
	best, err = considerDirectedScopes(workCtx, graph, input, best, refineRoutes)
	if err != nil {
		return err
	}
	best, err = considerStackedTreeLayers(workCtx, graph, input, best, refineRoutes)
	if err != nil {
		return err
	}
	best, err = considerHandoffPaths(workCtx, graph, input, best)
	if err != nil {
		return err
	}
	directedWon := best.graph != preDirected
	if directedWon {
		structuralRefined = true
	}
	allowRelayout := !structuralRefined && len(best.graph.Nodes) <= 45 && len(best.graph.Edges) <= 75
	best, err = considerPrescaleTrim(workCtx, graph, input, best, allowRelayout, directedWon, refineRoutes)
	if err != nil {
		return err
	}
	best, err = considerParallelLabelLanes(workCtx, graph, input, best)
	if err != nil {
		return err
	}
	best, err = considerPartLabelClearance(workCtx, input, best)
	if err != nil {
		return err
	}
	best.set(seedElasticAllowRelayout, allowRelayout)
	best.set(seedElasticDirected, directedWon)
	best.set(seedElasticRefineRoutes, refineRoutes)
	best.set(seedElasticTightGaps, tightGapsWon)
	best.set(seedElasticHerdRows, herdRowsWon)
	*selected = best
	return nil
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
	before, err := incumbent.inspectQuality(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return false, err
		}
		return false, nil
	}
	after, err := candidate.inspectQuality(ctx)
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
	return candidate, nil
}
