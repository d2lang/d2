package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/proximity"
)

// AxisPrescale bounds per-axis prescaling for a node whose actual routed face
// demand is known from a prior pass.
type AxisPrescale struct {
	Width        float64
	Height       float64
	KeepFontSize bool
}

type prescaleCapsContextKey struct{}

// WithPrescaleCaps attaches default prescale caps to ctx so nested layout
// trials inside a bar-prescaled candidate preserve flow-axis node sizing.
func WithPrescaleCaps(ctx context.Context, caps map[layoutgraph.EntityID]AxisPrescale) context.Context {
	if ctx == nil || len(caps) == 0 {
		return ctx
	}
	return context.WithValue(ctx, prescaleCapsContextKey{}, caps)
}

// PrescaleCapsFromContext returns any context-scoped prescale caps.
func PrescaleCapsFromContext(ctx context.Context) map[layoutgraph.EntityID]AxisPrescale {
	if ctx == nil {
		return nil
	}
	caps, _ := ctx.Value(prescaleCapsContextKey{}).(map[layoutgraph.EntityID]AxisPrescale)
	return caps
}

type keepShapeSizesKey struct{}

// KeepShapeSizes marks ctx so that the layouts run in it do not grow a shape
// past its own size: not to space out the ends of its connections, before
// placement (scaleBasedOnEdges), in a directed scope
// (hierarchy.DirectedScopeOptions.KeepLeafSizes), in a nested one or for a
// fan of matched branches (which the engine marks with
// hierarchy.KeepFaceSizes), in the trial that lengthens a shape for its
// parallel ports (engine.LayoutOptions.PortLengths), in the elastic stretch,
// in the trial that grows shapes to straighten parallel bands, or where a
// finished drawing gives them room on a face (the hierarchy visibility pass
// and routing.RefineSiblingFans), all of which a drawing whose connections
// are curved does not need; and not to match the other shapes of its
// cluster (grouping.KeepMemberSizes) or of its run of steps
// (grouping.AddSequences).
func KeepShapeSizes(ctx context.Context) context.Context {
	return grouping.KeepMemberSizes(context.WithValue(ctx, keepShapeSizesKey{}, true))
}

// KeepsShapeSizes reports whether ctx carries KeepShapeSizes.
func KeepsShapeSizes(ctx context.Context) bool {
	keep, _ := ctx.Value(keepShapeSizesKey{}).(bool)
	return keep
}

func Prescale(graph *layoutgraph.Graph) {
	PrescaleWithCaps(graph, nil)
}

// SquareShapes makes each shape that must be as wide as it is tall, such as a
// circle, as large on both axes as on its larger one.
func SquareShapes(graph *layoutgraph.Graph) {
	for _, node := range graph.Nodes {
		if !node.RigidSize && node.Shape.AspectRatio1() {
			size := math.Max(node.Width, node.Height)
			node.Width = size
			node.Height = size
		}
	}
}

func PrescaleWithCaps(graph *layoutgraph.Graph, caps map[layoutgraph.EntityID]AxisPrescale) {
	SquareShapes(graph)
	for _, node := range graph.Nodes {
		if node.RigidSize {
			continue
		}
		if capSize, ok := caps[node.ID]; ok {
			scaleBasedOnAxisCap(node, capSize)
		} else {
			scaleBasedOnEdges(node)
		}
	}
}

func scaleBasedOnAxisCap(node *layoutgraph.Node, capSize AxisPrescale) {
	if node.RigidSize {
		return
	}
	if node.FixedTopLeft != nil || (node.DesiredWidth != nil && node.DesiredHeight != nil) || node.IsTable() || node.IsClass() || len(node.Edges) == 0 || node.Shape.AspectRatio1() {
		scaleBasedOnEdges(node)
		return
	}
	origW, origH := node.Width, node.Height
	xRatio, yRatio := 1.0, 1.0
	if node.DesiredWidth == nil && origW > 0 && capSize.Width > origW {
		xRatio = capSize.Width / origW
		node.Width = capSize.Width
	}
	if node.DesiredHeight == nil && origH > 0 && capSize.Height > origH {
		yRatio = capSize.Height / origH
		node.Height = capSize.Height
	}
	if node.FontSize == nil || capSize.KeepFontSize {
		return
	}
	minRatio := math.Min(xRatio, yRatio)
	if minRatio <= 1.0+1e-9 {
		return
	}
	bestRatio := 1.0
	fontSize := *node.FontSize
	closestDistance := math.Inf(1)
	for _, size := range talaFontSizes() {
		fontRatio := float64(size) / float64(*node.FontSize)
		distance := math.Abs(fontRatio - minRatio)
		if distance < closestDistance {
			fontSize = size
			closestDistance = distance
			bestRatio = fontRatio
		}
	}
	if bestRatio > minRatio {
		scale := bestRatio / minRatio
		node.Width = math.Ceil(node.Width * scale)
		node.Height = math.Ceil(node.Height * scale)
	}
	*node.FontSize = fontSize
	if node.Label != nil {
		node.Label.Width = math.Ceil(node.Label.Width * bestRatio)
		node.Label.Height = math.Ceil(node.Label.Height * bestRatio)
	}
}

// SyncPrescaledFont updates an automatic font size and measured label box on
// node to match its current dimensions relative to orig (its unprescaled size).
func SyncPrescaledFont(node, orig *layoutgraph.Node) {
	if node == nil || orig == nil || node.FontSize == nil || orig.FontSize == nil {
		return
	}
	if orig.Width <= 0 || orig.Height <= 0 {
		return
	}
	minRatio := math.Min(node.Width/orig.Width, node.Height/orig.Height)
	if minRatio <= 1.0+1e-9 {
		*node.FontSize = *orig.FontSize
		if node.Label != nil && orig.Label != nil {
			node.Label.Width = orig.Label.Width
			node.Label.Height = orig.Label.Height
		}
		return
	}
	bestRatio := 1.0
	fontSize := *orig.FontSize
	closestDistance := math.Inf(1)
	for _, size := range talaFontSizes() {
		fontRatio := float64(size) / float64(*orig.FontSize)
		distance := math.Abs(fontRatio - minRatio)
		if distance < closestDistance {
			fontSize = size
			closestDistance = distance
			bestRatio = fontRatio
		}
	}
	*node.FontSize = fontSize
	if node.Label != nil && orig.Label != nil {
		node.Label.Width = math.Ceil(orig.Label.Width * bestRatio)
		node.Label.Height = math.Ceil(orig.Label.Height * bestRatio)
	}
}

// ReservePortLengths applies measured demand on the unconstrained side of
// ordinary rectangles. The normal prescale pass preserves their font size.
func ReservePortLengths(graph *layoutgraph.Graph, lengths map[layoutgraph.EntityID]float64) {
	for _, n := range graph.Nodes {
		if n.RigidSize {
			continue
		}
		length, ok := lengths[n.ID]
		if !ok {
			continue
		}
		if n.DesiredHeight != nil && n.DesiredWidth == nil {
			n.Width = math.Max(n.Width, length)
		} else if n.DesiredWidth != nil && n.DesiredHeight == nil {
			n.Height = math.Max(n.Height, length)
		}
	}
}

func nodeEdgesPerSide(node *layoutgraph.Node) (edgesPerSide, flowFace int) {
	edgeCounts := make(map[*layoutgraph.Node]int, len(node.Edges))
	inDeg, outDeg, undirDeg := 0, 0, 0
	for _, e := range node.Edges {
		if adj := node.Adjacent(e); adj != node {
			edgeCounts[adj]++
		}
		if e == nil || e.IsInvisible || e.IsLoop() {
			continue
		}
		if f, t, directed := e.DirectedEndpoints(); directed {
			if f == node {
				outDeg++
			} else if t == node {
				inDeg++
			}
		} else {
			undirDeg++
		}
	}
	totalEdges, maxAdj := 0, 0
	for _, c := range edgeCounts {
		totalEdges += c
		maxAdj = max(maxAdj, c)
	}
	edgesPerSide = maxAdj
	if sides := min(4, len(edgeCounts)); sides > 0 {
		edgesPerSide = max(edgesPerSide, (totalEdges+sides-1)/sides)
	}
	return edgesPerSide, max(inDeg+(undirDeg+1)/2, outDeg+undirDeg/2)
}

// KeywordFlowAxisCaps returns flow-axis-only prescale caps for rectangular
// leaves inside shape: hierarchy scopes:
//   - prevents scaleBasedOnEdges from inflating multi-edge hubs symmetrically
//     into oversized squares with enlarged fonts, keeping their measured
//     flow-axis size and font size;
//   - widens narrow multi-port leaves on the cross-flow axis so >=2 ports on
//     a flow face sit cleanly separated (~26px pitch) instead of crowding.
func KeywordFlowAxisCaps(g *layoutgraph.Graph) map[layoutgraph.EntityID]AxisPrescale {
	if g == nil {
		return nil
	}
	var caps map[layoutgraph.EntityID]AxisPrescale
	for _, node := range g.Nodes {
		if node == nil || node.RigidSize || node.FixedTopLeft != nil ||
			node.DesiredWidth != nil || node.DesiredHeight != nil ||
			node.IsContainer() || node.IsTable() || node.IsClass() || node.IsImage() ||
			node.IsInvisible || node.Shape.AspectRatio1() || !node.Shape.IsRectangular() ||
			len(node.Edges) < 2 || !g.HasHierarchyKeyword(node.Container) {
			continue
		}
		edgesPerSide, flowFace := nodeEdgesPerSide(node)
		wouldInflate := edgesPerSide > 1 && float64(edgesPerSide+1)*placementcost.SideEdgeSpacing >= math.Min(node.Width, node.Height)
		ports := max(edgesPerSide, flowFace)
		if !wouldInflate && ports < 2 {
			continue
		}
		needSpan := math.Min(limits.MaxGraphSize, float64(min(ports, 24)-1)*26.0+38.0)
		horiz := g.Direction(node.Container).IsHorizontal()
		origCross := node.Width
		if horiz {
			origCross = node.Height
		}
		if !wouldInflate && origCross >= needSpan-1.0 {
			continue
		}
		w, h := math.Max(node.Width, needSpan), node.Height
		if horiz {
			w, h = node.Width, math.Max(node.Height, needSpan)
		}
		if caps == nil {
			caps = make(map[layoutgraph.EntityID]AxisPrescale)
		}
		caps[node.ID] = AxisPrescale{Width: w, Height: h, KeepFontSize: true}
	}
	return caps
}

func scaleBasedOnEdges(node *layoutgraph.Node) {
	if node.RigidSize || node.FixedTopLeft != nil || node.DesiredWidth != nil || node.DesiredHeight != nil || node.IsTable() || node.IsClass() || len(node.Edges) == 0 {
		return
	}
	edgesPerSide, _ := nodeEdgesPerSide(node)
	if edgesPerSide == 1 {
		return
	}
	minLength := float64(edgesPerSide+1) * placementcost.SideEdgeSpacing
	if minLength < math.Min(node.Width, node.Height) {
		return
	}
	xRatio, yRatio := 1.0, 1.0
	if node.Shape.AspectRatio1() {
		if node.Width < minLength {
			xRatio = minLength / node.Width
			yRatio = minLength / node.Height
			node.Width, node.Height = minLength, minLength
		}
	} else {
		if node.Width < minLength {
			xRatio = minLength / node.Width
			node.Width = minLength
		}
		if node.Height < minLength {
			yRatio = minLength / node.Height
			node.Height = minLength
		}
	}
	if node.FontSize == nil {
		return
	}
	minRatio := math.Min(xRatio, yRatio)
	bestRatio := 1.0
	fontSize := *node.FontSize
	closestDistance := math.Inf(1)
	for _, size := range talaFontSizes() {
		fontRatio := float64(size) / float64(*node.FontSize)
		distance := math.Abs(fontRatio - minRatio)
		if distance < closestDistance {
			fontSize = size
			closestDistance = distance
			bestRatio = fontRatio
		}
	}
	if bestRatio > minRatio {
		minLength = math.Ceil(minLength * bestRatio / minRatio)
		if node.Width < minLength {
			node.Width = minLength
		}
		if node.Height < minLength {
			node.Height = minLength
		}
	}
	*node.FontSize = fontSize
	if node.Label != nil {
		node.Label.Width = math.Ceil(node.Label.Width * bestRatio)
		node.Label.Height = math.Ceil(node.Label.Height * bestRatio)
	}
}

// talaFontSizes returns the adapter-supported layout font scale by value so
// callers cannot mutate shared engine state.
func talaFontSizes() [7]int {
	return [7]int{13, 14, 16, 20, 24, 28, 32}
}

func Prepare(graph *layoutgraph.Graph) {
	loops.ComputeOffsets(graph)
	labeling.Initialize(graph)
	graph.ComputeNodeSpacing()
}

type normalizeGapsRollback struct {
	graph        *layoutgraph.Graph
	txn          *layoutgraph.Transaction
	graphState   *layoutgraph.GraphState
	cellSize     float64
	routingCosts layoutgraph.RoutingCostState
}

func (rollback *normalizeGapsRollback) restore() {
	layoutgraph.RestoreGraphState(rollback.graph, rollback.graphState)
	rollback.graph.CellSize = rollback.cellSize
	if !rollback.txn.RestorePlacementCosts() {
		rollback.graph.RestoreRoutingCosts(rollback.routingCosts)
	}
}

func Place(ctx context.Context, graph *layoutgraph.Graph, seed int64) error {
	if graph == nil {
		return invariant.New("Place requires a graph")
	}
	priorCommonUncleSiblings := graph.CommonUncleSiblings
	var ownership layoutgraph.NodeGraphOwnershipSnapshot
	complete := false
	defer func() {
		if complete {
			// Successful placement does not retain transient proximity hints.
			graph.CommonUncleSiblings = nil
			return
		}
		ownership.Restore()
		graph.CommonUncleSiblings = priorCommonUncleSiblings
	}()

	graph.CommonUncleSiblings = proximity.CommonUncleSiblings(graph)
	ownership, err := layoutgraph.SnapshotNodeGraphOwnership(ctx, graph)
	if err != nil {
		return err
	}
	ctx, err = orientationContext(ctx, graph)
	if err != nil {
		return err
	}
	if err := placeNodes(ctx, graph, nil, seed, nil, nil); err != nil {
		return err
	}
	nodes := make([]*layoutgraph.Node, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes = append(nodes, node)
		nodes = append(nodes, graph.AllDescendantNodes(node, true)...)
	}
	for _, node := range nodes {
		node.Graph = graph
	}
	graph.ComputeCellSize()
	graph.ResetTurnCost()
	complete = true
	return nil
}

func NormalizeGaps(ctx context.Context, graph *layoutgraph.Graph) (bool, error) {
	return normalizeGaps(ctx, graph, true)
}

// normalizeGaps is NormalizeGaps; replayNoops false runs every no-op
// transaction for real, which tests use as the reference.
func normalizeGaps(ctx context.Context, graph *layoutgraph.Graph, replayNoops bool) (bool, error) {
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "GapNormalizationTransactions")
	if err != nil {
		return false, err
	}
	txn, err := graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: true})
	if err != nil {
		return false, err
	}
	defer txn.Release()
	rollback := normalizeGapsRollback{
		graph:        graph,
		txn:          txn,
		graphState:   txn.PreservePriorGraphState(),
		cellSize:     graph.CellSize,
		routingCosts: graph.RoutingCosts(),
	}
	complete := false
	defer func() {
		if !complete {
			rollback.restore()
		}
	}()
	// Every pass below uses txn and nothing else changes the graph between
	// passes, so the no-op replay state carries over (see gapNoopReplay).
	noops := &gapNoopReplay{guard: guard, disabled: !replayNoops}
	bidirectional := func(nodes layoutgraph.Nodes, axis layoutAxis) (bool, error) {
		forward, err := gapNormalization(ctx, nodes, txn, graph, gapNormalizationOptions{
			axis:      axis,
			direction: forwardDirection,
			costTxn:   txn,
			noops:     noops,
		})
		if err != nil {
			return false, err
		}
		backward, err := gapNormalization(ctx, nodes, txn, graph, gapNormalizationOptions{
			axis:      axis,
			direction: backwardDirection,
			costTxn:   txn,
			noops:     noops,
		})
		return forward || backward, err
	}
	changed := false
	containers, err := graph.ContainerRDFSOrder(nil, guard)
	if err != nil {
		return false, err
	}
	for _, container := range containers {
		nodes := layoutgraph.Nodes(graph.AllDescendantNodes(container, false))
		for _, axis := range []layoutAxis{horizontalAxis, verticalAxis} {
			current, err := bidirectional(nodes, axis)
			if err != nil {
				return false, err
			}
			changed = changed || current
		}
	}
	for _, axis := range []layoutAxis{horizontalAxis, verticalAxis} {
		current, err := bidirectional(layoutgraph.Nodes(graph.Nodes), axis)
		if err != nil {
			return false, err
		}
		changed = changed || current
	}
	graph.ResetTurnCost()
	graph.SyncSequences()
	graph.SyncClusters()
	if err := guard.Finish(); err != nil {
		return false, err
	}
	complete = true
	return changed, nil
}

func Align(ctx context.Context, graph *layoutgraph.Graph) error {
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "AlignAxesTransactions")
	if err != nil {
		return err
	}
	if graph.CellSize == 0 {
		graph.ComputeCellSize()
	}
	txn, err := graph.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: true})
	if err != nil {
		return err
	}
	defer txn.Release()
	var groups alignmentGroups
	for range 100 {
		changed, err := alignAxes(ctx, graph, txn, &groups)
		if err != nil {
			return err
		}
		if !changed {
			break
		}
	}
	if err := alignStackedPeerContainers(ctx, graph, txn); err != nil {
		return err
	}
	return alignUnroutableSlivers(ctx, graph, txn)
}

func Swap(ctx context.Context, graph *layoutgraph.Graph) error {
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "SwapStuffTransactions")
	if err != nil {
		return err
	}
	graph.ComputeCellSize()
	for range 4 {
		changed, err := swapOptimize(ctx, layoutgraph.Nodes(graph.Nodes), graph)
		if err != nil {
			return err
		}
		if !changed {
			break
		}
	}
	return direct(ctx, graph, graph.Nodes, nil, directOptions{checkEdgeLength: true})
}

func TransposeAll(ctx context.Context, graph *layoutgraph.Graph) error {
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "TransposeStageTransactions")
	if err != nil {
		return err
	}
	graph.ComputeCellSize()
	for _, node := range graph.Nodes {
		if _, err := transpose(ctx, graph, node, nil); err != nil {
			return err
		}
	}
	return balancePair(ctx, graph)
}

func Normalize(graph *layoutgraph.Graph) {
	minX, minY := math.Inf(1), math.Inf(1)
	if graph.HasFixedNode() {
		minX, minY = placementPadding, placementPadding
	} else {
		for _, node := range graph.Nodes {
			minX = math.Min(minX, node.TopLeft.X)
			minY = math.Min(minY, node.TopLeft.Y)
		}
		for _, edge := range graph.Edges {
			for _, point := range edge.Points {
				minX = math.Min(minX, math.Floor(point.X))
				minY = math.Min(minY, math.Floor(point.Y))
			}
			if edge.Label != nil {
				topLeft := edge.LabelTopLeft(edge.Label.Position, edge.Label.Width, edge.Label.Height)
				minX = math.Min(minX, math.Floor(topLeft.X))
				minY = math.Min(minY, math.Floor(topLeft.Y))
			}
		}
	}
	for _, node := range graph.Nodes {
		node.TopLeft.X -= minX
		node.TopLeft.Y -= minY
	}
	for _, edge := range graph.Edges {
		for _, point := range edge.Points {
			point.X -= minX
			point.Y -= minY
		}
	}
}

func Pad(graph *layoutgraph.Graph) {
	for _, node := range graph.Nodes {
		node.TopLeft.X += placementPadding
		node.TopLeft.Y += placementPadding
	}
}
