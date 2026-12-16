package d2lib

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/xsort"
)

// A single source may have many large boards. Bound the total geometry copied
// into render targets before allocating it, including the points of routes.
const maxBoardSampleElements = 1_000_000

type boardTransitionPlan struct {
	board        *d2target.Diagram
	tweenFrom    *d2target.Diagram // Authored predecessor of a numeric tween.
	tweenGraph   *d2graph.Graph    // Preserves which caption anchors were set in D2 source.
	tweenPlanned bool              // True when LayoutTweens already planned the transition lanes.
	emptyAfter   *d2target.Diagram // An explicitly emptied board is drawable after this board.
	motion       *gridMotion
	ink          *boardInk
	labels       *endpointLabelTransfers
	opacity      *boardOpacity
	from         *d2target.Diagram // logical predecessor required for structural effects
	reveal       *boardReveal
	outline      *boardOutline
	transfer     *boardTransfer
	sqlRows      *sqlRowReveal
	sequence     *sequenceTrace
	bounds       []int
	cost         int // Geometry elements per sample.
}

// Plan motion for related boards, then distribute the available samples across
// the document. Steps are cumulative. A scenario compares two alternatives
// only when its parent or a sibling is actually on screen.
func sampleBoardTransitions(ctx context.Context, root *d2target.Diagram, graph *d2graph.Graph, duration, boardLimit int, sketch, tala bool) error {
	return sampleBoardTransitionsWithPlanned(ctx, root, graph, duration, boardLimit, sketch, tala, nil)
}

func sampleBoardTransitionsWithPlanned(ctx context.Context, root *d2target.Diagram, graph *d2graph.Graph, duration, boardLimit int, sketch, tala bool, tweenPlanned map[*d2target.Diagram]bool) error {
	plans := make(map[*d2target.Diagram]boardTransitionPlan)
	var last *d2target.Diagram
	var visit func(*d2target.Diagram, *d2graph.Graph) error
	visit = func(board *d2target.Diagram, g *d2graph.Graph) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// An empty grid can gain a visible slot when a step fills it.
		prev, prevGraph := board, g
		for i, step := range board.Steps {
			planRelatedBoard(plans, prev, step, prevGraph, g.Steps[i], sketch, tala, tweenPlanned[step])
			prev, prevGraph = step, g.Steps[i]
		}
		if last != nil && plans[board].emptyAfter == last {
			board.IsFolderOnly = false
		}
		if !board.IsFolderOnly {
			last = board
		}
		for i, child := range board.Layers {
			if err := visit(child, g.Layers[i]); err != nil {
				return err
			}
		}
		prev, prevGraph = board, g
		iconSources := make([]*d2graph.Graph, len(board.Scenarios))
		prevAligned := true // The parent is the coordinate frame of its scenarios.
		for i, scenario := range board.Scenarios {
			child := g.Scenarios[i]
			alignedToParent := scenario.LayoutContinuity
			if last == prev {
				scenario.LayoutContinuity = alignedToParent && prevAligned
				if len(prev.Shapes) == 0 {
					// An animated deletion can make an authored empty board
					// visible after the compiler selected its paint samples.
					scenario.TweenFrames, scenario.TweenDurationMS = nil, 0
					child.TweenFrames, child.TweenDurationMS = nil, 0
				}
				if !scenario.IsFolderOnly || len(scenario.Shapes)+len(scenario.Layers)+len(scenario.Scenarios)+len(scenario.Steps) == 0 {
					planRelatedBoard(plans, prev, scenario, prevGraph, child, sketch, tala, tweenPlanned[scenario])
					iconSources[i] = prevGraph
				}
			} else {
				// A nested board or layer interrupts this incoming comparison.
				scenario.TweenFrames, scenario.TweenDurationMS, scenario.LayoutContinuity = nil, 0, false
				child.TweenFrames, child.TweenDurationMS = nil, 0
			}
			if err := visit(scenario, child); err != nil {
				return err
			}
			if !scenario.IsFolderOnly {
				prev, prevGraph, prevAligned = scenario, child, alignedToParent
			}
		}
		for i, step := range board.Steps {
			if err := visit(step, g.Steps[i]); err != nil {
				return err
			}
		}
		// Stream origins are playback metadata. Add them after testing the
		// geometry and paint of every sibling and descendant for changes.
		for i, source := range iconSources {
			if source != nil {
				matchBoardIconStreams(source, g.Scenarios[i], board.Scenarios[i], true)
			}
		}
		return nil
	}
	if err := visit(root, graph); err != nil {
		return err
	}
	return samplePlannedTransitions(ctx, root, duration, boardLimit, sketch, false, plans)
}

func planRelatedBoard(plans map[*d2target.Diagram]boardTransitionPlan, prev, next *d2target.Diagram, prevGraph, nextGraph *d2graph.Graph, sketch, tala, planned bool) {
	var p boardTransitionPlan
	previousEmpty := plans[prev].emptyAfter != nil
	emptyLeaf := next.IsFolderOnly && len(next.Shapes) == 0 && len(next.Layers)+len(next.Scenarios)+len(next.Steps) == 0
	if motion, cost := planGridTransition(prev, next, prevGraph, nextGraph); motion != nil {
		prev.IsFolderOnly, next.IsFolderOnly = false, false
		p.motion, p.cost = motion, cost
	} else if (!prev.IsFolderOnly || previousEmpty) && (!next.IsFolderOnly || emptyLeaf) {
		p = planStructuralTransition(prev, next, prevGraph, nextGraph, sketch, tala)
		if emptyLeaf && (p.reveal != nil && p.reveal.departing || previousEmpty && sameBoardCanvas(prev, next)) {
			p.emptyAfter = prev
		}
	}
	// Sequence tracing owns the visibility of newly exposed messages.
	if !prev.IsFolderOnly && !next.IsFolderOnly && p.sequence == nil {
		p.opacity = planBoardOpacity(prev, next, prevGraph, nextGraph)
	}
	if !prev.IsFolderOnly && !next.IsFolderOnly {
		p.labels = planEndpointLabelTransfers(prev, next, prevGraph, nextGraph)
	}
	if len(next.TweenFrames) > 0 {
		p.tweenFrom, p.tweenGraph, p.tweenPlanned = prev, nextGraph, planned
	}
	if p.motion != nil || p.from != nil || p.emptyAfter != nil || p.opacity != nil || p.labels != nil || p.tweenFrom != nil {
		plans[next] = p
	}
}

func planStructuralTransition(prev, next *d2target.Diagram, prevGraph, nextGraph *d2graph.Graph, sketch, tala bool) boardTransitionPlan {
	var p boardTransitionPlan
	// Tables and sequence diagrams can prove their own anchors from the
	// rendered endpoints even when TALA did not continue the graph layout.
	if tala && !sketch {
		p.sequence = planSequenceTrace(prev, next, prevGraph, nextGraph)
	}
	if tala && p.sequence == nil && len(next.TweenFrames) == 0 {
		p.sqlRows = planSQLRowReveal(prev, next)
	}
	if len(next.TweenFrames) == 0 && p.sqlRows == nil && p.sequence == nil {
		switch {
		case len(prev.Shapes) > len(next.Shapes) || len(prev.Connections) > len(next.Connections):
			p.reveal = planStableLeafChange(next, prev, prevGraph, true)
		case tala && next.LayoutContinuity && len(prev.Shapes) > 0:
			p.transfer = newBoardTransfer(prev, next, prevGraph, nextGraph)
			if p.transfer == nil {
				p.reveal = planBoardReveal(prev, next, nextGraph)
				if !sketch {
					p.outline = planBoardOutline(prev, next, prevGraph, nextGraph)
				}
				if p.outline != nil && p.outline.needsReveal && p.reveal == nil {
					p.outline = nil
				}
			}
		default:
			if !nextGraph.Root.IsGridDiagram() && !nextGraph.Root.IsSequenceDiagram() {
				p.reveal = planStableLeafChange(prev, next, nextGraph, false)
			}
		}
	} else if tala && next.LayoutContinuity && len(next.TweenFrames) > 0 && p.sequence == nil {
		// The value sampler already carries the per-frame paint. A reveal can
		// draw over it when every sample uses the geometry of its endpoint.
		if reveal := planBoardReveal(prev, next, nextGraph); reveal != nil && revealTweenGeometryMatches(next) {
			p.reveal = reveal
		}
	}
	if p.reveal != nil || p.outline != nil || p.transfer != nil || p.sqlRows != nil || p.sequence != nil {
		p.from = prev
		p.cost = gridFrameElements(prev) + gridFrameElements(next)
	}
	return p
}

// The root label stores the board name and is never painted on the canvas.
func sameBoardCanvas(prev, next *d2target.Diagram) bool {
	root := prev.Root
	root.Label = next.Root.Label
	return sameSurvivingShape(&root, &next.Root) && reflect.DeepEqual(prev.Legend, next.Legend) &&
		reflect.DeepEqual(prev.FontFamily, next.FontFamily) && reflect.DeepEqual(prev.MonoFontFamily, next.MonoFontFamily)
}

// PrepareSketchTransitions adds pencil samples to a compiled diagram when a
// caller enables sketch at render time. It modifies the supplied board tree.
func PrepareSketchTransitions(ctx context.Context, root *d2target.Diagram, duration int64) error {
	if duration < 0 || duration > d2target.MaxTweenDurationMS {
		return fmt.Errorf("unsupported animation duration %d", duration)
	}
	if duration == 0 {
		return nil
	}
	if err := d2target.ValidateRenderTarget(root); err != nil {
		return err
	}
	return samplePlannedTransitions(ctx, root, int(duration), d2target.MaxRenderTargetBoards, true, true, nil)
}

func samplePlannedTransitions(ctx context.Context, root *d2target.Diagram, duration, boardLimit int, sketch, pencilOnly bool, boardPlans map[*d2target.Diagram]boardTransitionPlan) error {
	var plans []boardTransitionPlan
	available := boardLimit
	routeBudget, captionBudget := maxBoardSampleElements, maxBoardSampleElements
	var previous *d2target.Diagram
	var walk func(*d2target.Diagram) error
	walk = func(board *d2target.Diagram) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		available -= 1 + len(board.TweenFrames)
		if !board.IsFolderOnly {
			p := boardPlans[board]
			if p.tweenFrom != nil {
				// An independent nested board can interrupt playback. Its
				// routes do not belong to this tween, even if edge IDs match.
				from := p.tweenFrom
				if from != previous {
					from = nil
				}
				measured := from != nil && p.motion.canUseStrokeFrames(board)
				if measured {
					// These samples still share a viewport in raster playback.
					board.GridMotion = true
					p.motion = nil
					p.cost = 0
				}
				if err := stabilizeTweenRoutes(ctx, from, board, &routeBudget, p.tweenPlanned || measured); err != nil {
					return err
				}
				if err := stabilizeTweenCaptions(ctx, from, board, p.tweenGraph, &captionBudget); err != nil {
					return err
				}
				if p.tweenPlanned {
					if err := stabilizeTweenEdgeCaptions(ctx, board, p.tweenGraph, &captionBudget); err != nil {
						return err
					}
				}
			}
			if p.from != nil && p.from != previous {
				// A nested board can interrupt cumulative step playback.
				// Only draw a structural transition from the board on screen.
				p = boardTransitionPlan{}
			}
			if p.opacity != nil && p.opacity.from != previous {
				// A matching ID in an intervening independent board may
				// describe a different object and a different starting opacity.
				p.opacity = nil
			}
			if p.labels != nil && p.labels.from != previous {
				p.labels = nil
			}
			p.ink = planBoardInk(previous, board, sketch, pencilOnly)
			if p.motion != nil || p.ink != nil || p.opacity != nil || p.labels != nil || p.from != nil {
				p.board = board
				count := len(board.TweenFrames)
				if p.from != nil || p.ink != nil || p.opacity != nil || p.labels != nil {
					count = d2target.TweenFrameCount(duration)
				}
				if p.motion != nil {
					p.bounds = p.motion.sampleBoundaries(duration, count)
				} else {
					p.cost = max(p.cost, gridFrameElements(board))
					for _, frame := range board.TweenFrames {
						p.cost = max(p.cost, gridFrameElements(frame))
					}
					p.bounds = inkBoundaries(board, duration, count)
				}
				if p.labels != nil {
					p.cost = max(p.cost, gridFrameElements(p.labels.from))
					// Each flight copies its endpoint text and stores a sampled point.
					for _, change := range p.labels.after {
						if change.toSource != nil {
							p.cost += 2
						}
						if change.toTarget != nil {
							p.cost += 2
						}
					}
				}
				plans = append(plans, p)
				available += len(board.TweenFrames)
			}
			previous = board
		}
		for _, children := range [][]*d2target.Diagram{board.Layers, board.Scenarios, board.Steps} {
			for _, child := range children {
				if err := walk(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return err
	}
	if len(plans) == 0 {
		return nil
	}
	if available < len(plans) {
		return fmt.Errorf("animation needs at least one sample per transition within the limit of %d total boards", boardLimit)
	}
	if err := fitBoardSamples(plans, available, maxBoardSampleElements); err != nil {
		return err
	}
	for i := range plans {
		if err := plans[i].sample(ctx, duration); err != nil {
			return err
		}
		plans[i] = boardTransitionPlan{}
	}
	return nil
}

// Keep both the pencil schedule and the timing of any precompiled grid moves.
// If their union exceeds the per-board budget, reserve half the sample slots
// for pencil strokes across the duration and spread the rest over grid events.
func inkBoundaries(board *d2target.Diagram, duration, count int) []int {
	uniform := make([]int, count+1)
	for i := range uniform {
		uniform[i] = int(int64(i) * int64(duration) / int64(count))
	}
	if len(board.TweenFrameEndsMS) == 0 {
		return uniform
	}

	bounds := slices.Clone(uniform)
	for _, end := range board.TweenFrameEndsMS {
		if end < duration {
			bounds = append(bounds, end)
		}
	}
	xsort.Ordered(bounds)
	bounds = slices.Compact(bounds)
	if len(bounds) <= d2target.MaxTweenFrames+1 {
		return bounds
	}

	anchors := make([]int, 0, d2target.MaxTweenFrames+1)
	for i, ms := range uniform {
		if i%2 == 0 || i == count {
			anchors = append(anchors, ms)
		}
	}
	addWithinBudget := func(times []int) {
		var missing []int
		for _, ms := range times {
			if _, exists := slices.BinarySearch(anchors, ms); ms < duration && !exists {
				missing = append(missing, ms)
			}
		}
		keep := min(len(missing), d2target.MaxTweenFrames+1-len(anchors))
		for i := 0; i < keep; i++ {
			anchors = append(anchors, missing[i*len(missing)/keep])
		}
		xsort.Ordered(anchors)
	}
	addWithinBudget(board.TweenFrameEndsMS)
	addWithinBudget(uniform)
	return anchors
}

// Reserve one starting sample per transition. Share the remaining slots in
// proportion to the desired schedules, accounting for the geometry each
// sample copies before allocating frames.
func fitBoardSamples(plans []boardTransitionPlan, available, geometryLimit int) error {
	extraNeeded := 0
	geometryLeft := int64(geometryLimit)
	var extraGeometry int64
	for _, p := range plans {
		extra := len(p.bounds) - 2
		extraNeeded += extra
		geometryLeft -= int64(p.cost)
		extraGeometry += int64(extra) * int64(p.cost)
	}
	if geometryLeft < 0 {
		return fmt.Errorf("animation exceeds the limit of %d sampled geometry elements", geometryLimit)
	}
	extraAvailable := min(extraNeeded, available-len(plans))
	var remainder int64
	for i := range plans {
		p := &plans[i]
		wanted := len(p.bounds) - 1
		count := wanted
		if extraAvailable < extraNeeded {
			share := int64(wanted-1)*int64(extraAvailable) + remainder
			count = 1 + int(share/int64(extraNeeded))
			remainder = share % int64(extraNeeded)
		}
		if geometryLeft < extraGeometry {
			count = min(count, 1+int(int64(wanted-1)*geometryLeft/extraGeometry))
		}
		geometryLeft -= int64(count-1) * int64(p.cost)
		extraGeometry -= int64(wanted-1) * int64(p.cost)
		// Thin the existing nonuniform schedule so quick pops still receive
		// more samples per second than the rest of a long step.
		if count < wanted {
			for i := 1; i <= count; i++ {
				p.bounds[i] = p.bounds[i*wanted/count]
			}
			p.bounds = p.bounds[:count+1]
		}
	}
	return nil
}

func planGridTransition(prev, next *d2target.Diagram, prevGraph, nextGraph *d2graph.Graph) (*gridMotion, int) {
	// A folder contributes no playback slot. An explicitly empty grid, or a
	// step removing the last cell, does have an observable animation state.
	if prev.IsFolderOnly && (len(prev.Shapes) != 0 || !prevGraph.Root.IsGridDiagram()) {
		return nil, 0
	}
	if next.IsFolderOnly && len(next.Shapes) != 0 {
		return nil, 0
	}
	motion := newGridMotion(prev, next, prevGraph, nextGraph)
	if motion == nil {
		return nil, 0
	}
	cost := gridFrameElements(prev) + gridFrameElements(next)
	if motion.handoffs != nil {
		cost += 3 * len(motion.handoffs.pairs)
	}
	return motion, cost
}

func (p boardTransitionPlan) sample(ctx context.Context, duration int) error {
	frames := make([]*d2target.Diagram, len(p.bounds)-1)
	ends := p.bounds[1:]
	uniform := len(p.board.TweenFrameEndsMS) == 0 && p.bounds[0] == 0
	if uniform {
		for i, end := range ends {
			if end != int(int64(i+1)*int64(duration)/int64(len(frames))) {
				uniform = false
				break
			}
		}
	}
	for i, ms := range p.bounds[:len(frames)] {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Reuse intermediate paint and variable values when the same board
		// also has an authored property tween.
		base := p.board
		if len(base.TweenFrames) != 0 {
			// Uniform style sample j starts at floor(j*duration/n).
			var j int
			if len(base.TweenFrameEndsMS) > 0 {
				j = sort.SearchInts(base.TweenFrameEndsMS, ms+1)
			} else {
				j = int((int64(ms+1)*int64(len(base.TweenFrames)) - 1) / int64(base.TweenDurationMS))
			}
			if j < len(base.TweenFrames) {
				base = base.TweenFrames[j]
			}
		}
		progress := float64(ms) / float64(duration)
		elapsed := float64(ms)
		if uniform {
			progress = float64(i) / float64(len(frames))
			elapsed = float64(i) * float64(duration) / float64(len(frames))
		}
		first := p.from
		if first == nil && p.labels != nil {
			first = p.labels.from
		}
		if first != nil && ms == 0 {
			// The first visible frame is exactly the board being left.
			frame := *first
			frame.Steps, frame.Layers, frame.Scenarios, frame.TweenFrames = nil, nil, nil, nil
			frame.TweenDurationMS, frame.TweenFrameEndsMS, frame.GridMotion = 0, nil, false
			frame.Shapes = slices.Clone(frame.Shapes)
			frame.Connections = slices.Clone(frame.Connections)
			frames[i] = &frame
			continue
		}
		if p.opacity != nil {
			base = p.opacity.sample(base, progress)
		}
		if p.motion != nil {
			frames[i] = p.motion.sample(base, elapsed, duration)
		} else if p.transfer != nil {
			frames[i] = p.transfer.sample(base, progress)
		} else {
			if p.reveal != nil && p.reveal.departing {
				// Departing bodies and their full routes belong to the board on screen.
				base = p.from
			}
			sample := *base
			sample.Layers, sample.Scenarios, sample.Steps, sample.TweenFrames = nil, nil, nil, nil
			sample.TweenDurationMS, sample.TweenFrameEndsMS, sample.GridMotion = 0, nil, false
			if p.from != nil || p.ink != nil && len(p.ink.shapes) != 0 {
				sample.Shapes = slices.Clone(base.Shapes)
			}
			frames[i] = &sample
			if p.reveal != nil {
				p.reveal.apply(&sample, progress)
			}
			if p.outline != nil {
				p.outline.apply(&sample, progress)
			}
			if p.sqlRows != nil {
				p.sqlRows.apply(&sample, progress)
			}
			if p.sequence != nil {
				p.sequence.apply(&sample, progress)
			}
		}
		if p.labels != nil {
			outgoing := p.reveal != nil && p.reveal.departing || p.transfer != nil && progress < transferDepart
			p.labels.apply(frames[i], progress, outgoing)
		}
		if p.ink != nil {
			// Grid motion may share an unchanged edge slice with its authored endpoint.
			if len(p.ink.edges) > 0 {
				frames[i].Connections = slices.Clone(frames[i].Connections)
			}
			p.ink.apply(frames[i], progress)
		}
	}
	p.board.TweenFrames, p.board.TweenDurationMS, p.board.GridMotion = frames, duration, p.motion != nil || p.board.GridMotion
	// Preserve explicit clocks and sparse grid events. Leave generated
	// uniform times implicit so SVG and video can use sub-millisecond timing.
	if !uniform {
		p.board.TweenFrameEndsMS = ends
	}
	// A structural plan also proves the two authored boards share world
	// coordinates. Keep that camera when a raster export fits its frames.
	p.board.LayoutContinuity = p.board.LayoutContinuity || p.from != nil
	return nil
}

func gridFrameElements(d *d2target.Diagram) int {
	n := len(d.Shapes) + len(d.Connections)
	for i := range d.Shapes {
		n += len(d.Shapes[i].Columns)
	}
	for i := range d.Connections {
		n += len(d.Connections[i].Route)
	}
	return n
}

// Sample quick membership changes about every display frame, even on long steps.
// Reserve the remaining frame budget for full-step paint and position changes.
func (m *gridMotion) sampleBoundaries(duration, paintCount int) []int {
	enterStart, enterEnd, exitEnd := m.popWindows(duration)
	endMS := duration
	if !m.moves && paintCount == 0 {
		// Once a pure pop settles, return playback to the board so its own
		// independent animations can continue during the remaining hold.
		endMS = max(enterEnd, exitEnd)
	}
	// Preserve the fast label roll and each synchronized band pop on long steps.
	windows := [][2]int{{0, exitEnd}, {enterStart, enterEnd}}
	if m.handoffs != nil {
		end := min(gridHandoffMS, duration)
		endMS = max(endMS, end)
		windows = append(windows, [2]int{0, end})
	}
	var seenBands [3]bool
	for _, band := range m.bands {
		if !seenBands[band] {
			start, end := band.window(duration)
			windows = append(windows, [2]int{start, end})
			seenBands[band] = true
		}
	}
	events := []int{0, endMS}
	for _, w := range windows {
		events = append(events, w[0], w[1])
	}
	xsort.Ordered(events)
	events = slices.Compact(events)
	// Boundaries use whole milliseconds, so a single 60 Hz interval can
	// span 17 ms. Allow that rounding when subdividing existing intervals.
	gapFrames := func(gap, extraMS int) int {
		return 1 + (gap-1)*d2target.TweenFPS/(1000+extraMS*d2target.TweenFPS)
	}
	var times []int
	for i, start := range events[:len(events)-1] {
		end := events[i+1]
		count := 1
		for _, w := range windows {
			if start >= w[0] && start < w[1] {
				count = gapFrames(end-start, 0)
				break
			}
		}
		for j := 0; j < count; j++ {
			times = append(times, start+j*(end-start)/count)
		}
	}

	// Retain the original paint boundaries where possible. On long transitions
	// spread the available samples over the entire paint tween.
	count := min(paintCount, d2target.MaxTweenFrames-len(times))
	for j := 0; j < count; j++ {
		paintIndex := j * paintCount / count
		times = append(times, paintIndex*duration/paintCount)
	}
	xsort.Ordered(times)
	times = slices.Compact(times)
	if !m.moves {
		return append(times, endMS)
	}

	// Subdivide the remaining gaps evenly. Increase spacing only when needed
	// to stay within the existing per-transition limit.
	anchors := append(times, duration)
	frameCount := func(extraMS int) int {
		n := 0
		for i, t := range times {
			n += gapFrames(anchors[i+1]-t, extraMS)
		}
		return n
	}
	extraMS := 0
	if frameCount(0) > d2target.MaxTweenFrames {
		extraMS = sort.Search(duration, func(extra int) bool {
			return frameCount(extra) <= d2target.MaxTweenFrames
		})
	}
	samples := make([]int, 0, frameCount(extraMS)+1)
	for i, start := range times {
		gap := anchors[i+1] - start
		n := gapFrames(gap, extraMS)
		for j := 0; j < n; j++ {
			samples = append(samples, start+j*gap/n)
		}
	}
	return append(samples, duration)
}
