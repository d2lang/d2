package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/d2lang/d2/lib/label"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/lazyrand"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/packing"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/proximity"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/trees"
)

const maxGraphSize = limits.MaxGraphSize

// cachedDoneContext wraps a context that has a non-nil Done channel so hot
// inner-loop calls to ctx.Done() and ctx.Err() read the cached channel directly
// without traversing deep context.WithValue chains.
type cachedDoneContext struct {
	context.Context
	done <-chan struct{}
}

func (c *cachedDoneContext) Done() <-chan struct{} {
	return c.done
}

// WrapFastContext returns a context whose Done method avoids walking value
// wrappers when ctx already carries a cancellation channel.
func WrapFastContext(ctx context.Context) context.Context {
	if ctx == nil {
		return nil
	}
	if _, ok := ctx.(*cachedDoneContext); ok {
		return ctx
	}
	if done := ctx.Done(); done != nil {
		return &cachedDoneContext{Context: ctx, done: done}
	}
	return ctx
}

type nodeBoxBits struct {
	id         layoutgraph.EntityID
	hasTopLeft bool
	x, y       uint64
	w, h       uint64
}

// PreGapCheckpoint captures the exact pipeline state right before
// GapNormalization (stage 11) so a tight-gap trial on the same seed can skip
// stages 0..10 and short-circuit stages 12..36 whenever GapNormalization
// produces bit-identical geometry.
type PreGapCheckpoint struct {
	graph                  *layoutgraph.Graph
	source                 *layoutgraph.Graph
	options                LayoutOptions
	preGapTxUsed           int64
	usedDirectedSplitJoin  bool
	postGapBoxes           []nodeBoxBits
	postGapAlignAxesNeeded bool
	postGapCellSizeBits    uint64
	postGapRoutingCosts    layoutgraph.RoutingCostState
}

func captureGraphBoxesBits(g *layoutgraph.Graph) []nodeBoxBits {
	out := make([]nodeBoxBits, 0, len(g.Nodes))
	appendNode := func(n *layoutgraph.Node) {
		if n == nil {
			return
		}
		entry := nodeBoxBits{
			id: n.ID,
			w:  math.Float64bits(n.Width),
			h:  math.Float64bits(n.Height),
		}
		if n.TopLeft != nil {
			entry.hasTopLeft = true
			entry.x = math.Float64bits(n.TopLeft.X)
			entry.y = math.Float64bits(n.TopLeft.Y)
		}
		out = append(out, entry)
	}
	for _, n := range g.Nodes {
		appendNode(n)
	}
	for _, vessel := range g.ClusterOrder() {
		for _, n := range g.Clusters[vessel].Nodes {
			appendNode(n)
		}
	}
	for _, vessel := range g.SequenceOrder() {
		for _, n := range g.Sequences[vessel].Nodes {
			appendNode(n)
		}
	}
	return out
}

func graphBoxesBitsEqual(a, b []nodeBoxBits) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func routingCostsBitEqual(a, b layoutgraph.RoutingCostState) bool {
	return math.Float64bits(a.Turn) == math.Float64bits(b.Turn) &&
		math.Float64bits(a.Crossing) == math.Float64bits(b.Crossing) &&
		math.Float64bits(a.NonCenterPort) == math.Float64bits(b.NonCenterPort)
}

// LayoutOptions configures one deterministic layout attempt.
type LayoutOptions struct {
	// CheckPlacement may stop an initial seed after the first alignment.
	CheckPlacement           func(context.Context, *layoutgraph.Graph) error
	PortLengths              map[layoutgraph.EntityID]float64
	PrescaleCaps             map[layoutgraph.EntityID]placement.AxisPrescale
	Seed                     int64
	CompactHierarchySpacing  bool
	CompactHierarchyChannels bool
	LatestHierarchyRanks     bool
	ReorderHierarchyLayers   bool
	LoopClearance            bool
	skipDirectedSplitJoins   bool
	// PreGapCheckpoint, when non-nil, captures the exact pipeline state before
	// GapNormalization whenever KeepPreGap is nil or returns true after
	// GapNormalization completes. A nil value resets the caller before
	// each attempt, including a retry without directed split / joins.
	PreGapCheckpoint func(*PreGapCheckpoint)
	KeepPreGap       func() bool
}

type pipelineStage struct {
	name string
	run  func(*pipeline, context.Context) error
}

type routingSnapshot struct {
	ovg   *routing.OVG
	graph *layoutgraph.Graph
}

func newRoutingSnapshot(ctx context.Context, ovg *routing.OVG, g *layoutgraph.Graph) (*routingSnapshot, error) {
	// Clone the OVG and graph at the same point in the routing pipeline so tests
	// and developer tooling can render a consistent snapshot.
	ovgCopy := routing.NewOVG(nil)
	ovgJSON, err := json.Marshal(ovg)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(ovgJSON, ovgCopy); err != nil {
		return nil, err
	}
	graphCopy, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return nil, err
	}
	return &routingSnapshot{
		ovg:   ovgCopy,
		graph: graphCopy,
	}, nil
}

type pipeline struct {
	graph               *layoutgraph.Graph
	seed                int64
	random              *rand.Rand
	hierarchyPlacement  hierarchy.Placement
	hierarchyDiscovery  hierarchy.Discovery
	retrySplitJoin      bool
	stages              []pipelineStage
	storeSnapshots      bool
	snapshots           []*routingSnapshot
	stageDurations      []time.Duration
	forceReroute        bool
	edgeRoutingComplete bool
	alignAxesNeeded     bool
	prescaleCaps        map[layoutgraph.EntityID]placement.AxisPrescale
	preGapSource        *layoutgraph.Graph
	preGapOptions       LayoutOptions
	preGapOut           func(*PreGapCheckpoint)
	keepPreGap          func() bool
}

// defaultPipelineStages is immutable after initialization. Tests that wrap or
// replace stages must first install a private stages override on their pipeline.
var defaultPipelineStages = [...]pipelineStage{
	{name: "Prescale", run: (*pipeline).prescaleStage},
	{name: "PreprocessSequences", run: (*pipeline).preprocessSequenceStage},
	{name: "Preprocess", run: (*pipeline).preprocessStage},
	{name: "PreprocessTrees", run: (*pipeline).preprocessTreesStage},
	{name: "PreprocessHierarchies", run: (*pipeline).preprocessHierarchies},
	{name: "PreprocessClusters", run: (*pipeline).preprocessClusters},
	{name: "PreprocessHubs", run: (*pipeline).preprocessHubs},
	{name: "NodePlacement", run: (*pipeline).nodePlacementStage},
	{name: "SwapStuff", run: (*pipeline).swapNodesStage},
	{name: "Transpose", run: (*pipeline).transposeStage},
	{name: "AlignAxes", run: (*pipeline).alignAxes},
	{name: "GapNormalization", run: (*pipeline).gapNormalizationStage},
	{name: "AlignAxes", run: (*pipeline).alignAxes},
	{name: "OptimizeClusters", run: (*pipeline).optimizeClustersStage},
	{name: "AlignAxes", run: (*pipeline).alignAxes},
	{name: "BalanceSymmetry", run: (*pipeline).balanceSymmetryStage},
	{name: "Equidistance", run: (*pipeline).equidistanceStage},
	{name: "AlignAxes", run: (*pipeline).alignAxes},
	{name: "BinPack", run: (*pipeline).binPack},
	{name: "CleanupStuff", run: (*pipeline).cleanupGroupsStage},
	{name: "Rescale", run: (*pipeline).rescaleStage},
	{name: "EdgeRouting", run: (*pipeline).edgeRoutingStage},
	{name: "Crosshatch", run: (*pipeline).crosshatchStage},
	{name: "Dejitter", run: (*pipeline).dejitterStage},
	{name: "EdgeRouting", run: (*pipeline).edgeRoutingStage},
	{name: "SimplifyEdgeRoutes", run: (*pipeline).simplifyEdgeRoutes},
	{name: "SwapEdgePorts", run: (*pipeline).swapEdgePorts},
	{name: "StraightEdgesFallback", run: (*pipeline).straightEdgesFallback},
	{name: "BalanceEdgeSegments", run: (*pipeline).balanceEdgeSegments},
	{name: "FixClusterEdgeBranching", run: (*pipeline).fixClusterEdgeBranching},
	{name: "TraceEdgesToShapeBorder", run: (*pipeline).traceEdgesToShapeBorder},
	{name: "ReorderDuplicates", run: (*pipeline).reorderDuplicates},
	// Second binpack doesn't try to avoid edges.
	{name: "BinPack", run: (*pipeline).binPack},
	{name: "PlaceLabels", run: (*pipeline).placeLabels},
	{name: "NudgeEdgeChannels", run: (*pipeline).nudgeEdgeChannels},
	{name: "ShortcutEdgeRoutes", run: (*pipeline).shortcutEdgeRoutes},
	{name: "Normalize", run: (*pipeline).normalizeStage},
}

func (p *pipeline) stagePlan() []pipelineStage {
	if p.stages != nil {
		return p.stages
	}
	return defaultPipelineStages[:]
}

func (p *pipeline) enableStageTiming() {
	p.stageDurations = make([]time.Duration, len(p.stagePlan()))
}

func (p *pipeline) simplifyEdgeRoutes(ctx context.Context) error {
	return routing.SimplifyEdgeRoutes(ctx, p.graph)
}

func (p *pipeline) shortcutEdgeRoutes(ctx context.Context) error {
	return routing.ShortcutEdgeRoutes(ctx, p.graph)
}

// newPipeline initializes one deterministic layout pipeline.
func newPipeline(graph *layoutgraph.Graph, randSeed int64, storeSnapshots bool) *pipeline {
	return &pipeline{
		graph:              graph,
		seed:               randSeed,
		hierarchyPlacement: hierarchy.Placement{Random: lazyrand.New(randSeed)},
		random:             lazyrand.New(randSeed),
		storeSnapshots:     storeSnapshots,
		alignAxesNeeded:    true,
	}
}

// prescaleStage takes trivial time, so it does not poll the context itself.
func (p *pipeline) prescaleStage(ctx context.Context) error {
	if placement.KeepsShapeSizes(ctx) {
		placement.SquareShapes(p.graph)
		return nil
	}
	placement.PrescaleWithCaps(p.graph, p.prescaleCaps)
	return nil
}

func (p *pipeline) preprocessSequenceStage(ctx context.Context) error {
	if placement.KeepsShapeSizes(ctx) {
		// A sequence draws its run of steps at one height.
		return nil
	}
	return grouping.AddSequences(ctx, p.graph, p.random)
}

func (p *pipeline) preprocessHubs(ctx context.Context) error {
	return proximity.AddHubs(ctx, p.graph)
}

func (p *pipeline) preprocessClusters(ctx context.Context) error {
	return grouping.AddClusters(ctx, p.graph, p.seed, p.random)
}

func (p *pipeline) preprocessHierarchies(ctx context.Context) error {
	if err := p.hierarchyDiscovery.Assign(ctx, p.graph, nil, hierarchy.Candidates(p.graph)); err != nil {
		return err
	}

	if err := p.hierarchyPlacement.Place(ctx, p.graph, nil); err != nil {
		return err
	}

	hierarchy.RemoveIsolatedMemberships(p.graph)

	return nil
}

func (p *pipeline) preprocessStage(ctx context.Context) error {
	placement.Prepare(p.graph)
	return nil
}

func (p *pipeline) preprocessTreesStage(ctx context.Context) error {
	return trees.Preprocess(ctx, p.graph)
}

func (p *pipeline) gapNormalizationStage(ctx context.Context) error {
	changed, err := placement.NormalizeGaps(ctx, p.graph)
	p.alignAxesNeeded = changed
	return err
}

func (p *pipeline) nodePlacementStage(ctx context.Context) error {
	if err := placement.Place(ctx, p.graph, p.seed); err != nil {
		return err
	}
	// A split/join may still overflow later and retry with another
	// placement. Let that attempt reach its usual extent checks.
	if !p.hierarchyDiscovery.UsedDirectedSplitJoin && placement.UnchangedHerdTrial(ctx) {
		return fmt.Errorf("unchanged herd placement")
	}
	return nil
}

func (p *pipeline) optimizeClustersStage(ctx context.Context) error {
	p.graph.ComputeCellSize()
	var err error
	p.alignAxesNeeded, err = placement.OptimizeClusters(ctx, p.graph)
	return err
}

func (p *pipeline) balanceSymmetryStage(ctx context.Context) error {
	return placement.BalanceSymmetry(ctx, p.graph)
}

func (p *pipeline) binPack(ctx context.Context) error {
	return packing.Pack(ctx, p.graph, nil)
}

func (p *pipeline) swapNodesStage(ctx context.Context) error {
	return placement.Swap(ctx, p.graph)
}

func (p *pipeline) transposeStage(ctx context.Context) error {
	return placement.TransposeAll(ctx, p.graph)
}

func (p *pipeline) cleanupGroupsStage(ctx context.Context) error {
	grouping.Cleanup(p.graph)
	return nil
}

func (p *pipeline) rescaleStage(ctx context.Context) error {
	p.graph.ComputeCellSize()
	placement.Pad(p.graph)
	return nil
}

func (p *pipeline) edgeRoutingStage(ctx context.Context) error {
	return p.runGraphRouting(ctx, nil)
}

type routingSnapshotObserver struct {
	pipeline *pipeline
	ctx      context.Context
	started  bool
}

func (observer *routingSnapshotObserver) SubgraphRouted(ovg *routing.OVG) error {
	if !observer.started {
		observer.pipeline.snapshots = nil
		observer.started = true
	}
	snapshot, err := newRoutingSnapshot(observer.ctx, ovg, observer.pipeline.graph)
	if err != nil {
		return fmt.Errorf("copy edge-routing snapshot: %w", err)
	}
	observer.pipeline.snapshots = append(observer.pipeline.snapshots, snapshot)
	return nil
}

func (p *pipeline) RoutingCompleted() {
	p.edgeRoutingComplete = true
}

func (p *pipeline) SubgraphRouted(_ *routing.OVG) error {
	p.snapshots = nil
	return nil
}

func (p *pipeline) routeObserver(ctx context.Context) routing.SubgraphRouteObserver {
	if !p.storeSnapshots {
		return p
	}
	return &routingSnapshotObserver{pipeline: p, ctx: ctx}
}

func (p *pipeline) runGraphRouting(ctx context.Context, workLimit *uint64) (err error) {
	if p == nil || p.graph == nil {
		return fmt.Errorf("TALA EdgeRouting requires a graph")
	}
	originalSnapshots := p.snapshots
	originalRoutingComplete := p.edgeRoutingComplete
	succeeded := false
	defer func() {
		if recovered := recover(); recovered != nil {
			p.snapshots = originalSnapshots
			p.edgeRoutingComplete = originalRoutingComplete
			panic(recovered)
		}
		if !succeeded {
			p.snapshots = originalSnapshots
			p.edgeRoutingComplete = originalRoutingComplete
		}
	}()

	options := routing.GraphRouteOptions{
		ForceReroute:              p.forceReroute,
		RoutesPreviouslyCompleted: p.edgeRoutingComplete,
		Observer:                  p.routeObserver(ctx),
		CompletionObserver:        p,
		RecycleOVG:                !p.storeSnapshots,
	}
	var routingComplete bool
	if workLimit == nil {
		routingComplete, err = routing.RouteGraph(ctx, p.graph, options)
	} else {
		routingComplete, err = routing.RouteGraphWithWorkLimit(ctx, p.graph, options, *workLimit)
	}
	if err != nil {
		return err
	}
	p.edgeRoutingComplete = routingComplete
	succeeded = true
	return nil
}

// straightEdgesFallback replaces expensive orthogonal routes with suitable
// straight routes after the normal routing attempts have completed.
func (p *pipeline) straightEdgesFallback(ctx context.Context) error {
	return routing.StraightEdgesFallback(ctx, p.graph)
}

func (p *pipeline) traceEdgesToShapeBorder(ctx context.Context) error {
	return routing.TraceEdgesToShapeBorder(ctx, p.graph)
}

func (p *pipeline) balanceEdgeSegments(ctx context.Context) error {
	return routing.BalanceEdgeSegments(ctx, p.graph)
}

func (p *pipeline) nudgeEdgeChannels(ctx context.Context) error {
	return routing.NudgeEdgeChannels(ctx, p.graph)
}

func (p *pipeline) fixClusterEdgeBranching(ctx context.Context) error {
	return routing.FixClusterEdgeBranching(ctx, p.graph)
}

func (p *pipeline) dejitterStage(ctx context.Context) error {
	var err error
	p.forceReroute, err = placement.Dejitter(ctx, p.graph)
	if err != nil {
		return err
	}

	// TODO account for nearby nodes and cascading nested-container expansion
	// before expanding containers at this stage.

	return nil
}

func (p *pipeline) equidistanceStage(ctx context.Context) error {
	p.graph.ComputeCellSize()
	var err error
	p.alignAxesNeeded, err = placement.Equidistance(ctx, p.graph)
	return err
}

func (p *pipeline) alignAxes(ctx context.Context) error {
	if !p.alignAxesNeeded {
		return nil
	}
	p.alignAxesNeeded = false
	if err := placement.Align(ctx, p.graph); err != nil {
		return err
	}
	return placement.CloseHerdRowHoles(ctx, p.graph)
}

func (p *pipeline) normalizeStage(ctx context.Context) error {
	placement.Normalize(p.graph)
	return nil
}

func (p *pipeline) reorderDuplicates(ctx context.Context) error {
	return routing.ReorderDuplicates(ctx, p.graph)
}

func (p *pipeline) placeLabels(ctx context.Context) error {
	return labeling.Place(ctx, p.graph)
}

func (p *pipeline) swapEdgePorts(ctx context.Context) error {
	return routing.SwapAllEdgePorts(ctx, p.graph)
}

func (p *pipeline) crosshatchStage(ctx context.Context) error {
	return routing.Crosshatch(ctx, p.graph)
}

func (p *pipeline) resetFullLayoutRouteState() {
	for _, edge := range p.graph.Edges {
		if edge == nil {
			continue
		}
		edge.Points = nil
		if edge.Label == nil || !edge.Label.PositionFixed() {
			edge.LabelPercentage = 0
			if edge.Label != nil && edge.Label.Position.IsUnlocked() {
				edge.Label.Position = label.Unset
			}
		}
		edge.IsCurve = false
	}
	p.graph.ResetPlacementCosts()
}

// runAllStages executes the layout stages in order against the pipeline graph.
func (p *pipeline) runAllStages(ctx context.Context) error {
	return p.runStagesFrom(ctx, 0, nil)
}

const gapNormalizationStageIndex = 11

func (p *pipeline) runStagesFrom(ctx context.Context, startStage int, resumeCheck *PreGapCheckpoint) error {
	if ctx == context.Background() || ctx == context.TODO() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
	}
	ctx, txGuard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "AutolayoutTransactions")
	if err != nil {
		return err
	}
	ctx = WrapFastContext(ctx)
	stages := p.stagePlan()
	timed := p.stageDurations != nil
	if timed && len(p.stageDurations) != len(stages) {
		p.stageDurations = make([]time.Duration, len(stages))
	}
	var pendingPreGap *PreGapCheckpoint
	for stageIndex := startStage; stageIndex < len(stages); stageIndex++ {
		stage := &stages[stageIndex]
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%s: %w", stage.name, err)
		}
		if stageIndex == 0 {
			grouping.ResetClusters(p.graph)
			// A full layout owns geometry, routing, and route-derived presentation.
			// An incoming route cannot remain authoritative once node placement, obstacle
			// sizing, and padding may change its coordinate space. Invalidate its
			// auto-placed label and cost state too, while retaining explicit locked
			// label positions. None of that stale state should influence the first,
			// pre-routing BinPack or the new route search.
			p.resetFullLayoutRouteState()
		}
		if stageIndex == gapNormalizationStageIndex && p.preGapOptions.CheckPlacement != nil {
			if err := p.preGapOptions.CheckPlacement(ctx, p.graph); err != nil {
				return err
			}
			p.preGapOptions.CheckPlacement = nil
		}
		if stageIndex == gapNormalizationStageIndex && p.preGapOut != nil && p.stages == nil {
			if cloned, cloneErr := layoutgraph.ClonePipelineState(ctx, p.graph); cloneErr == nil {
				pendingPreGap = &PreGapCheckpoint{
					graph:                 cloned,
					source:                p.preGapSource,
					options:               p.preGapOptions,
					preGapTxUsed:          txGuard.Used(),
					usedDirectedSplitJoin: p.hierarchyDiscovery.UsedDirectedSplitJoin,
				}
			}
		}
		var start time.Time
		if timed {
			start = time.Now()
		}
		if err := stage.run(p, ctx); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%s: %w", stage.name, err)
		}
		if timed {
			p.stageDurations[stageIndex] = time.Since(start)
		}

		// Only check overflow if nodes have been placed
		tl, br := p.graph.BoundingBox()
		if tl != nil && br != nil {
			width := br.X - tl.X
			height := br.Y - tl.Y
			if (width > maxGraphSize) || (height > maxGraphSize) {
				p.retrySplitJoin = p.hierarchyDiscovery.UsedDirectedSplitJoin
				return invariant.Errorf("Dimensions w:%v, h:%v reached after stage %v", width, height, stage.name)
			}
		}

		if stageIndex == gapNormalizationStageIndex {
			if pendingPreGap != nil {
				if p.keepPreGap == nil || p.keepPreGap() {
					pendingPreGap.options.PreGapCheckpoint = nil
					pendingPreGap.options.KeepPreGap = nil
					pendingPreGap.postGapBoxes = captureGraphBoxesBits(p.graph)
					pendingPreGap.postGapAlignAxesNeeded = p.alignAxesNeeded
					pendingPreGap.postGapCellSizeBits = math.Float64bits(p.graph.CellSize)
					pendingPreGap.postGapRoutingCosts = p.graph.RoutingCosts()
					p.preGapOut(pendingPreGap)
				}
				pendingPreGap = nil
			}
			if resumeCheck != nil {
				if p.alignAxesNeeded == resumeCheck.postGapAlignAxesNeeded &&
					math.Float64bits(p.graph.CellSize) == resumeCheck.postGapCellSizeBits &&
					routingCostsBitEqual(p.graph.RoutingCosts(), resumeCheck.postGapRoutingCosts) &&
					graphBoxesBitsEqual(captureGraphBoxesBits(p.graph), resumeCheck.postGapBoxes) {
					return errPreGapIdentical
				}
			}
		}
	}
	return nil
}

var errPreGapIdentical = fmt.Errorf("pre-gap checkpoint unchanged after GapNormalization")

// Resume resumes a layout from a PreGapCheckpoint captured right
// before GapNormalization. It consumes cp.graph. If GapNormalization leaves
// every node box, cell size, routing cost, and alignAxesNeeded flag bit-for-bit
// identical to the ordinary pass, it returns (nil, true, nil) so the caller can
// skip stages 12..36 completely.
func (cp *PreGapCheckpoint) Resume(ctx context.Context) (*layoutgraph.Graph, bool, error) {
	if ctx == nil {
		return nil, false, fmt.Errorf("TALA Autolayout requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, fmt.Errorf("Autolayout: %w", err)
	}
	if cp == nil || cp.graph == nil {
		return nil, false, fmt.Errorf("TALA Autolayout requires a pre-gap checkpoint")
	}
	workCtx := ctx
	cancelWork := func() {}
	if ctx.Done() == nil {
		workCtx, cancelWork = context.WithCancel(ctx)
	}
	defer cancelWork()
	workCtx = WrapFastContext(workCtx)
	workCtx, txGuard, err := layoutgraph.EnsureTransactionWorkGuard(workCtx, "AutolayoutTransactions")
	if err != nil {
		return nil, false, err
	}
	if cp.preGapTxUsed > 0 {
		if err := txGuard.Add(cp.preGapTxUsed); err != nil {
			return nil, false, err
		}
	}
	workCtx = WrapFastContext(workCtx)

	workspace := cp.graph
	cp.graph = nil

	p := newPipeline(workspace, cp.options.Seed, false)
	p.hierarchyDiscovery.UsedDirectedSplitJoin = cp.usedDirectedSplitJoin
	p.alignAxesNeeded = false
	err = p.runStagesFrom(workCtx, gapNormalizationStageIndex, cp)
	if err == errPreGapIdentical {
		return nil, true, nil
	}
	if err != nil {
		if p.retrySplitJoin && !cp.options.skipDirectedSplitJoins && !cp.options.CompactHierarchySpacing && cp.source != nil {
			retryOpts := cp.options
			retryOpts.skipDirectedSplitJoins = true
			g, retryErr := Layout(ctx, cp.source, retryOpts)
			return g, false, retryErr
		}
		return nil, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, false, fmt.Errorf("Autolayout: %w", err)
	}
	return workspace, false, nil
}

// Layout returns one complete deterministic layout in a new graph. Input is
// validated and remains unchanged, so callers may safely reuse it for other
// layout attempts.
func Layout(ctx context.Context, graph *layoutgraph.Graph, options LayoutOptions) (*layoutgraph.Graph, error) {
	if ctx == nil {
		return nil, fmt.Errorf("TALA Autolayout requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("Autolayout: %w", err)
	}
	if graph == nil {
		return nil, fmt.Errorf("TALA Autolayout requires a graph")
	}
	// Container fitting, alignment, edge labels and later packing can all enlarge
	// an automatically ranked split and rejoin beyond its discovery estimate.
	// Retry the same seed with its ordinary placement only on an actual extent
	// failure. A requested hierarchy and every other error keep their semantics.
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "AutolayoutTransactions")
	if err != nil {
		return nil, err
	}
	for {
		workspace, err := layoutgraph.Clone(ctx, graph)
		if err != nil {
			if contextErr := ctx.Err(); contextErr != nil {
				return nil, fmt.Errorf("Autolayout: %w", contextErr)
			}
			return nil, err
		}
		if options.PreGapCheckpoint != nil {
			options.PreGapCheckpoint(nil)
		}
		attempt, err := runLayoutWithSource(ctx, workspace, graph, options, pipelineInstrumentation{}, false)
		if err != nil {
			if attempt != nil && attempt.retrySplitJoin && !options.skipDirectedSplitJoins && !options.CompactHierarchySpacing {
				options.skipDirectedSplitJoins = true
				options.CheckPlacement = nil
				continue
			}
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("Autolayout: %w", err)
		}
		return workspace, nil
	}
}

type pipelineInstrumentation struct {
	storeSnapshots        bool
	measureStageDurations bool
}

func runLayout(ctx context.Context, graph *layoutgraph.Graph, options LayoutOptions, instrumentation pipelineInstrumentation, validate bool) (*pipeline, error) {
	return runLayoutWithSource(ctx, graph, nil, options, instrumentation, validate)
}

func runLayoutWithSource(ctx context.Context, graph, source *layoutgraph.Graph, options LayoutOptions, instrumentation pipelineInstrumentation, validate bool) (*pipeline, error) {
	if ctx == nil {
		return nil, fmt.Errorf("TALA Autolayout requires a context")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("Autolayout: %w", err)
	}
	if graph == nil {
		return nil, fmt.Errorf("TALA Autolayout requires a graph")
	}
	if validate {
		if err := layoutgraph.Validate(ctx, "Autolayout", graph); err != nil {
			return nil, err
		}
	}
	if len(graph.Nodes) == 0 {
		return nil, nil
	}
	workCtx := ctx
	cancelWork := func() {}
	if ctx.Done() == nil {
		workCtx, cancelWork = context.WithCancel(ctx)
	}
	defer cancelWork()
	workCtx = WrapFastContext(workCtx)
	if len(options.PortLengths) > 0 {
		placement.ReservePortLengths(graph, options.PortLengths)
	}
	pipeline := newPipeline(graph, options.Seed, instrumentation.storeSnapshots)
	pipeline.preGapSource = source
	pipeline.preGapOptions = options
	pipeline.preGapOut = options.PreGapCheckpoint
	pipeline.keepPreGap = options.KeepPreGap
	pipeline.prescaleCaps = options.PrescaleCaps
	if pipeline.prescaleCaps == nil {
		pipeline.prescaleCaps = placement.PrescaleCapsFromContext(ctx)
	}
	if options.LoopClearance {
		if err := loops.EnableSeparateCorners(workCtx, graph); err != nil {
			return nil, err
		}
		pipeline.hierarchyPlacement.ClearLoopRanks = true
	}
	pipeline.hierarchyPlacement.CompactSpacing = options.CompactHierarchySpacing
	pipeline.hierarchyPlacement.CompactChannels = options.CompactHierarchyChannels
	pipeline.hierarchyDiscovery.LatestRanks = options.LatestHierarchyRanks
	pipeline.hierarchyPlacement.ReorderLayers = options.ReorderHierarchyLayers || options.LatestHierarchyRanks
	pipeline.hierarchyPlacement.SweepFromBottom = options.ReorderHierarchyLayers
	pipeline.hierarchyDiscovery.SkipDirectedSplitJoins = options.skipDirectedSplitJoins
	if instrumentation.measureStageDurations {
		pipeline.enableStageTiming()
	}
	return pipeline, pipeline.runAllStages(workCtx)
}
