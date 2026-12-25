package d2lib

import (
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/animation"
	"github.com/d2lang/d2/lib/geo"
)

// A grid is laid out at each authored endpoint. Plan the transition using full
// D2 IDs so a reorder, a label edit, and a new occupant of a slot stay distinct.
type gridMotion struct {
	items                    map[string]*gridMotionItem
	removed                  []d2target.Shape
	paintOrder               map[string]int
	hasEnter, hasExit, moves bool
	edges                    *gridMotionEdges
	bands                    map[string]gridBand
	passes                   map[string]gridPass
	folds                    map[string]*gridFold
	foldStart, foldEnd       float64
	details                  map[string]gridFoldDetail
	handoffs                 *gridHandoffs
}

type gridMotionItem struct {
	from, to *d2target.Shape
	// A whole entering or leaving subtree scales around its outermost new
	// cell, following the nearest surviving parent as the grid rearranges.
	pivot  *d2target.Shape
	parent *gridMotionItem
}

type gridNode struct {
	shape                                  *d2target.Shape
	parent                                 *gridNode
	children                               []*gridNode
	inGrid, gridCell, isGrid, containsGrid bool
}

func gridNodes(board *d2target.Diagram, graph *d2graph.Graph) map[string]*gridNode {
	if graph == nil || graph.Root == nil || board == nil {
		return nil
	}
	hasGrid := graph.Root.IsGridDiagram()
	for _, obj := range graph.Objects {
		if obj.IsGridDiagram() {
			hasGrid = true
			break
		}
	}
	if !hasGrid {
		return nil
	}
	nodes := gridShapeNodes(board)
	var walk func(obj *d2graph.Object, parent *gridNode, prefix string, inGrid bool)
	walk = func(obj *d2graph.Object, parent *gridNode, prefix string, inGrid bool) {
		for _, child := range obj.ChildrenArray {
			id := prefix + child.ID
			node := nodes[id]
			if node == nil {
				continue
			}
			node.parent = parent
			node.isGrid = child.IsGridDiagram()
			// Constant-near objects are laid out separately from the root grid.
			detached := obj == graph.Root && child.IsConstantNear()
			node.gridCell = obj.IsGridDiagram() && !detached
			if parent != nil {
				parent.children = append(parent.children, node)
			}
			node.inGrid = node.isGrid || (inGrid && !detached)
			walk(child, node, id+".", node.inGrid)
			if parent != nil && (node.isGrid || node.containsGrid) {
				parent.containsGrid = true
			}
		}
	}
	walk(graph.Root, nil, "", graph.Root.IsGridDiagram())
	return nodes
}

func newGridMotion(from, to *d2target.Diagram, fromGraph, toGraph *d2graph.Graph) *gridMotion {
	if from == nil || to == nil {
		return nil
	}
	old, next := gridNodes(from, fromGraph), gridNodes(to, toGraph)
	if old == nil && next == nil {
		return nil
	}
	// A step can turn the first grid on or the last grid off. Its existing
	// shapes still have identities on the side with no grid.
	if old == nil {
		old = gridShapeNodes(from)
	}
	if next == nil {
		next = gridShapeNodes(to)
	}
	m := &gridMotion{items: make(map[string]*gridMotionItem)}
	for i := range to.Shapes {
		id := to.Shapes[i].ID
		a, b := old[id], next[id]
		if !b.inGrid && (a == nil || !a.inGrid) {
			continue
		}
		item := &gridMotionItem{to: b.shape}
		if a == nil {
			m.hasEnter = true
		} else {
			item.from = a.shape
			if !sameSlot(a.shape, b.shape) {
				m.moves = true
			} else if len(to.TweenFrames) == 0 {
				// A paint sample can reflow an intermediate label and displace
				// a stationary neighbor. Pin it only when paint frames exist.
				continue
			}
		}
		m.items[id] = item
	}
	for i := range from.Shapes {
		s := &from.Shapes[i]
		if next[s.ID] == nil && old[s.ID].inGrid {
			m.items[s.ID] = &gridMotionItem{from: s}
			m.removed = append(m.removed, *s)
			m.hasExit = true
		}
	}
	if !m.moves && !m.hasEnter && !m.hasExit && !m.paintReflowsSlots(from, to, next) {
		return nil
	}
	m.bands = planGridBands(old, next)
	m.addGridSurroundings(old, next)
	m.planGridFolds(old, next)
	m.handoffs = detectGridHandoffs(old, next)
	// During a pure reorder, retain the original stacking order while cells
	// cross. The renderer still applies explicit z-indices and container depth.
	if m.moves && !m.hasEnter && !m.hasExit && len(from.Shapes) == len(to.Shapes) &&
		!slices.EqualFunc(from.Shapes, to.Shapes, func(a, b d2target.Shape) bool { return a.ID == b.ID }) {
		m.paintOrder = make(map[string]int, len(from.Shapes))
		for i, s := range from.Shapes {
			if next[s.ID] == nil { // An unrelated edit also changed membership.
				m.paintOrder = nil
				break
			}
			m.paintOrder[s.ID] = i
		}
	}
	for id, item := range m.items {
		switch {
		case item.from == nil:
			item.bubbleOrigin(next[id], old, m.items)
		case item.to == nil:
			item.bubbleOrigin(old[id], next, m.items)
		}
	}
	moving := make(map[string]bool, len(m.items))
	for id := range m.items {
		moving[id] = true
	}
	m.edges = newGridMotionEdges(from, to, fromGraph, toGraph, moving)
	m.edges.handoffs = m.handoffs
	m.planPasses(old, next, from, to)
	return m
}

// A stroke tween already has layouts measured at the sampled widths.
// Easing between the two held layouts again can put a growing marker
// inside a caption. Keep those measurements when the first sample matches
// the old slots and the step changes no membership, labels or arrowheads.
func (m *gridMotion) canUseStrokeFrames(board *d2target.Diagram) bool {
	if m == nil || m.hasEnter || m.hasExit || len(board.TweenFrames) < 2 {
		return false
	}
	if m.edges == nil || len(m.edges.pairs) == 0 || len(m.edges.removed) != 0 {
		return false
	}
	first, middle := board.TweenFrames[0], board.TweenFrames[len(board.TweenFrames)/2]
	if len(first.Shapes) != len(board.Shapes) || len(middle.Shapes) != len(board.Shapes) ||
		len(first.Connections) != len(board.Connections) || len(middle.Connections) != len(board.Connections) {
		return false
	}
	// A class change alone can switch the stroke without interpolating it.
	tween := func(a, x, b float64) bool { return a < x && x < b || b < x && x < a }
	measured := false
	for i := range first.Shapes {
		s, mid := &first.Shapes[i], &middle.Shapes[i]
		item := m.items[s.ID]
		if item == nil || item.from == nil || item.to == nil || mid.ID != s.ID {
			return false
		}
		if !sameSlot(item.from, s) || item.from.Label != item.to.Label || item.from.Type != item.to.Type {
			return false
		}
		measured = measured || tween(item.from.StrokeWidth, mid.StrokeWidth, item.to.StrokeWidth)
	}
	for i := range middle.Connections {
		e := &middle.Connections[i]
		pair := m.edges.pairs[e.ID]
		if pair == nil {
			return false
		}
		a, b := pair.before.edge, pair.after.edge
		if a == nil || b == nil || a.ID != b.ID || a.SrcArrow != b.SrcArrow || a.DstArrow != b.DstArrow || a.Label != b.Label {
			return false
		}
		measured = measured || tween(a.StrokeWidth, e.StrokeWidth, b.StrokeWidth)
	}
	return measured
}

// An intermediate counter or label can shrink briefly, even when both
// endpoint grids occupy identical slots. Keep those slots only if each
// sampled shape still fits, so a wider intermediate label can use its space.
func (m *gridMotion) paintReflowsSlots(from, to *d2target.Diagram, next map[string]*gridNode) bool {
	if len(to.TweenFrames) == 0 || len(from.Shapes) != len(to.Shapes) || len(from.Connections) != len(to.Connections) {
		return false
	}
	// Leave independent membership or layout edits to their own planner.
	for i := range from.Shapes {
		s := &from.Shapes[i]
		if n := next[s.ID]; n == nil || !sameSlot(s, n.shape) {
			return false
		}
	}
	for i := range from.Connections {
		if from.Connections[i].ID != to.Connections[i].ID {
			return false
		}
	}
	drift := false
	for _, frame := range to.TweenFrames {
		for i := range frame.Shapes {
			s := &frame.Shapes[i]
			item := m.items[s.ID]
			if item == nil {
				if n := next[s.ID]; n == nil || !sameSlot(s, n.shape) {
					return false
				}
				continue
			}
			if s.Width > item.to.Width || s.Height > item.to.Height {
				return false
			}
			if !sameSlot(s, item.to) {
				drift = true
			}
		}
	}
	return drift
}

// A reflow can resize containers enclosing a grid and displace their neighbors.
func (m *gridMotion) addGridSurroundings(old, next map[string]*gridNode) {
	// External shapes follow the grid clock, including the earlier slide
	// during a band insertion when all the changing cells share that timing.
	layoutBand := gridBandNone
	for id, item := range m.items {
		if item.from != nil && item.to != nil && sameSlot(item.from, item.to) {
			continue
		}
		band := m.bands[id]
		if band == gridBandNone || (layoutBand != gridBandNone && layoutBand != band) {
			layoutBand = gridBandNone
			break
		}
		layoutBand = band
	}
	for id, b := range next {
		a := old[id]
		if a == nil || b.inGrid || a.inGrid || sameSlot(a.shape, b.shape) {
			continue
		}
		if !a.containsGrid && !b.containsGrid && (a.shape.Width != b.shape.Width || a.shape.Height != b.shape.Height) {
			continue
		}
		m.items[id] = &gridMotionItem{from: a.shape, to: b.shape}
		m.moves = true
		if layoutBand != gridBandNone {
			m.bands[id] = layoutBand
		}
	}
}

func gridShapeNodes(board *d2target.Diagram) map[string]*gridNode {
	nodes := make(map[string]*gridNode, len(board.Shapes))
	for i := range board.Shapes {
		s := &board.Shapes[i]
		nodes[s.ID] = &gridNode{shape: s}
	}
	return nodes
}

func (item *gridMotionItem) bubbleOrigin(n *gridNode, other map[string]*gridNode, items map[string]*gridMotionItem) {
	for n.parent != nil && n.parent.inGrid && other[n.parent.shape.ID] == nil {
		n = n.parent
	}
	item.pivot = n.shape
	if n.parent != nil {
		item.parent = items[n.parent.shape.ID]
	}
}

const gridPopMS = 360

// popWindows gives membership changes their own short gestures within the step.
// A shuffle can take the full configured duration while a cell stays settled.
func (m *gridMotion) popWindows(durationMS int) (enterStart, enterEnd, exitEnd int) {
	if m.hasExit {
		exitEnd = min(gridPopMS, durationMS)
		if m.hasEnter {
			exitEnd = min(exitEnd, (durationMS+1)/2)
		}
	}
	if m.hasEnter {
		switch {
		case m.moves:
			// Let the old occupants move out of the incoming cells.
			enterStart = durationMS / 2
		case m.hasExit:
			// A direct replacement overlaps only the tail of the exit.
			enterStart = 3 * exitEnd / 4
		}
		enterEnd = min(durationMS, enterStart+gridPopMS)
	}
	return enterStart, enterEnd, exitEnd
}

func (m *gridMotion) sample(base *d2target.Diagram, elapsedMS float64, durationMS int) *d2target.Diagram {
	result := *base
	result.Layers, result.Scenarios, result.Steps, result.TweenFrames = nil, nil, nil, nil
	result.TweenDurationMS = 0
	result.TweenFrameEndsMS = nil
	result.Shapes = make([]d2target.Shape, 0, len(base.Shapes)+len(m.removed))
	fraction := elapsedMS / float64(durationMS)
	layoutPhase := fraction
	if len(m.folds) != 0 {
		layoutPhase = gridPhase(fraction, m.foldStart, m.foldEnd)
	}
	travel := animation.EaseInOut(layoutPhase)
	enterStart, enterEnd, exitEnd := m.popWindows(durationMS)
	// A connection alone can enter or leave during a shuffle. In that case
	// its fade follows the step clock alongside the moving endpoints.
	enterScale, exitScale := 1., 1.
	enterOpacity, exitOpacity := animation.EaseInOut(layoutPhase), animation.EaseInOut(1-fraction)
	if m.hasEnter {
		enterScale, enterOpacity = gridPop(gridPhase(elapsedMS, float64(enterStart), float64(enterEnd)))
	}
	if m.hasExit {
		exitScale, exitOpacity = gridPop(1 - gridPhase(elapsedMS, 0, float64(exitEnd)))
	}
	// Every cell in an opening or closing band shares the same clock.
	var bands [gridBandClose + 1]struct{ travel, scale, opacity float64 }
	if len(m.bands) != 0 {
		for band := gridBandOpen; band <= gridBandClose; band++ {
			s := &bands[band]
			s.travel, s.scale, s.opacity = band.sample(elapsedMS, durationMS)
		}
	}
	// Edges involving a membership change follow that cell's visibility.
	var visibility map[string]float64
	if len(m.edges.pairs) != 0 {
		visibility = make(map[string]float64)
	}
	member := func(shape d2target.Shape, item *gridMotionItem, scale, alpha float64) (d2target.Shape, bool) {
		id := shape.ID
		if _, passing := m.passes[id]; passing {
			v := fraction
			if item.to != nil {
				v = 1 - v
			}
			scale = 1 - gridEase(min(1, v/gridPassGather))
			if scale <= 0 {
				return shape, false
			}
			scalePassCell(&shape, gridEdgeCenter(&shape), scale, gridEase(scale), fraction)
			return shape, true
		}
		if detail, ok := m.details[id]; ok {
			shape, alpha = detail.sample(shape, fraction, travel)
		} else {
			position := travel
			if band := m.bands[id]; band != gridBandNone {
				scale, alpha = bands[band].scale, bands[band].opacity
			}
			if parent := item.parent; parent != nil && parent.to != nil && m.folds[parent.to.ID] == nil {
				if band := m.bands[parent.to.ID]; band != gridBandNone {
					position = bands[band].travel
				}
			}
			if alpha > 0 {
				shape = item.bubble(shape, scale, alpha, position)
			}
		}
		if visibility != nil {
			visibility[id] = alpha
		}
		return shape, alpha > 0
	}
	for _, shape := range base.Shapes {
		item := m.items[shape.ID]
		switch {
		case item == nil:
		case item.from == nil:
			var visible bool
			shape, visible = member(shape, item, enterScale, enterOpacity)
			if !visible {
				continue
			}
		case item.to != nil:
			if pass, ok := m.passes[shape.ID]; ok {
				pass.sample(item, &shape, fraction)
				break
			}
			position := travel
			if fold := m.folds[shape.ID]; fold != nil {
				fold.caption(&shape, travel)
			} else if band := m.bands[shape.ID]; band != gridBandNone {
				position = bands[band].travel
			}
			pos := item.position(position)
			// Fold captions and their clipping windows use absolute integer anchors.
			if m.folds[shape.ID] != nil {
				shape.Pos = d2target.Point{X: int(math.Round(pos.X)), Y: int(math.Round(pos.Y))}
				shape.MotionOffset = nil
			} else {
				setMotionPosition(&shape, pos.X, pos.Y, position > 0 && position < 1 && item.from.RenderedPosition() != item.to.RenderedPosition())
			}
			shape.Width = gridLerpInt(item.from.Width, item.to.Width, position)
			shape.Height = gridLerpInt(item.from.Height, item.to.Height, position)
		default:
			continue
		}
		result.Shapes = append(result.Shapes, shape)
	}
	for _, s := range m.removed {
		if shape, visible := member(s, m.items[s.ID], exitScale, exitOpacity); visible {
			result.Shapes = append(result.Shapes, shape)
		}
	}
	if m.paintOrder != nil && fraction < 1 {
		sort.SliceStable(result.Shapes, func(i, j int) bool {
			return m.paintOrder[result.Shapes[i].ID] < m.paintOrder[result.Shapes[j].ID]
		})
	}
	result.Shapes = m.handoffs.apply(result.Shapes, elapsedMS, durationMS)
	if m.handoffs != nil && visibility != nil {
		t := animation.EaseInOut(gridPhase(elapsedMS, 0, float64(min(gridHandoffMS, durationMS))))
		for _, pair := range m.handoffs.pairs {
			visibility[pair.from.ID] = 1 - t
			visibility[pair.to.ID] = t
		}
	}
	result.Connections = m.edges.sample(base.Connections, result.Shapes, travel, enterOpacity, exitOpacity, visibility)
	result.Connections = m.handoffs.bindEdges(result.Connections, elapsedMS, durationMS)
	return &result
}

// Interpolate in diagram coordinates. A nested item's two positions already
// include its parent's motion, so the same straight path works at any depth.
func (item *gridMotionItem) position(t float64) geo.Point {
	a, b := item.from.RenderedPosition(), item.to.RenderedPosition()
	return geo.Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
}

func (item *gridMotionItem) bubble(s d2target.Shape, scale, opacity, travel float64) d2target.Shape {
	// A concurrent numeric tween can produce a separately laid-out paint
	// sample. Grow around the incoming board's slot even when that sample
	// places a neighbor at a different width. Removed cells already come
	// from the outgoing board.
	if item.to != nil {
		s.Pos, s.MotionOffset, s.Width, s.Height = item.to.Pos, item.to.MotionOffset, item.to.Width, item.to.Height
	}
	p := item.pivot
	pivot, origin := p.RenderedPosition(), s.RenderedPosition()
	cx, cy := pivot.X+float64(p.Width)/2, pivot.Y+float64(p.Height)/2
	x := cx + (origin.X-cx)*scale
	y := cy + (origin.Y-cy)*scale
	if parent := item.parent; parent != nil && parent.from != nil && parent.to != nil {
		rest := parent.from
		if item.to != nil {
			rest = parent.to
		}
		offset, pos := rest.RenderedPosition(), parent.position(travel)
		x += pos.X - offset.X
		y += pos.Y - offset.Y
		// A port stays on the border while its shape changes size.
		if s.PortMarker != "" && p.ID == s.ID {
			w := gridLerpInt(parent.from.Width, parent.to.Width, travel)
			h := gridLerpInt(parent.from.Height, parent.to.Height, travel)
			x += (cx - offset.X) * float64(w-rest.Width) / float64(rest.Width)
			y += (cy - offset.Y) * float64(h-rest.Height) / float64(rest.Height)
		}
	}
	scaleMotionInPlace(&s, scale, opacity)
	setMotionPosition(&s, x, y, x != origin.X || y != origin.Y)
	return s
}

// Keep the integer layout anchor and the exact painted location together.
func setMotionPosition(s *d2target.Shape, x, y float64, moving bool) {
	rx, ry := math.Round(x), math.Round(y)
	s.Pos = d2target.Point{X: int(rx), Y: int(ry)}
	s.MotionOffset = nil
	if moving || x != rx || y != ry {
		s.MotionOffset = geo.NewPoint(x-rx, y-ry)
	}
}

// Scale the body, text and decorations together at a sampled top-left point.
func scaleMotionShape(s d2target.Shape, x, y, scale, opacity float64) d2target.Shape {
	s.Pos = d2target.Point{X: int(math.Round(x)), Y: int(math.Round(y))}
	scaleMotionInPlace(&s, scale, opacity)
	return s
}

// Scale a sampled copy in place. The caller controls its position.
func scaleMotionInPlace(s *d2target.Shape, scale, opacity float64) {
	scaled := func(v int) int {
		if v == 0 {
			return 0
		}
		return max(1, int(math.Round(float64(v)*scale)))
	}
	s.Width, s.Height = scaled(s.Width), scaled(s.Height)
	s.FontSize, s.LabelWidth, s.LabelHeight = scaled(s.FontSize), scaled(s.LabelWidth), scaled(s.LabelHeight)
	if s.Language == "latex" && scale != 1 {
		s.MotionScale = scale
	}
	if scale != 1 {
		s.StrokeWidth *= scale
	}
	s.BorderRadius, s.IconBorderRadius = scaled(s.BorderRadius), scaled(s.IconBorderRadius)
	if len(s.Columns) > 0 && scale != 1 {
		s.Columns = slices.Clone(s.Columns)
		for i := range s.Columns {
			c := &s.Columns[i]
			c.Name.LabelWidth, c.Type.LabelWidth = scaled(c.Name.LabelWidth), scaled(c.Type.LabelWidth)
		}
	}
	s.Opacity *= opacity
}

// Grow around the slot center on entry and retrace the gesture on exit.
// Complete the fade halfway through growth so the final approach is visible.
func gridPop(visible float64) (scale, opacity float64) {
	return .35 + .65*animation.EaseInOut(visible), animation.EaseInOut(min(1, 2*visible))
}

func gridLerpInt(a, b int, t float64) int {
	return int(math.Round(float64(a) + (float64(b)-float64(a))*t))
}

func gridPhase(t, start, end float64) float64 { return max(0, min(1, (t-start)/(end-start))) }
func gridEase(t float64) float64              { return t * t * (3 - 2*t) }
