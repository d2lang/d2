package packing

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	targetAspectRatio       = 1.35
	landscapeFreeAspect     = 1.65
	portraitFreeAspect      = 1.25
	landscapeGentleSlope    = 0.05
	portraitGentleSlope     = 0.06
	landscapeExcessWeight   = 0.16
	portraitExcessWeight    = 0.20
	reorderedFootprintScale = 1.08
	alignedGridScale        = 0.97
	columnMajorScale        = 1.04
)

func scaleCandidateFootprint(footprint float64, reordered, aligned, columnMajor bool) float64 {
	if reordered {
		return footprint * reorderedFootprintScale
	}
	if aligned {
		return footprint * alignedGridScale
	}
	if columnMajor {
		return footprint * columnMajorScale
	}
	return footprint
}

// footprintScore evaluates the visual compactness of a bounding box (w, h).
// Area is always preserved as the primary factor while extreme aspect ratios
// outside a comfortable landscape band are smoothly penalized.
func footprintScore(w, h float64) float64 {
	if math.IsNaN(w) || math.IsNaN(h) || math.IsInf(w, 0) || math.IsInf(h, 0) || w < 0 || h < 0 {
		return math.Inf(1)
	}
	if w == 0 || h == 0 {
		return w + h
	}
	area := w * h
	ratio := w / h
	d := math.Log(ratio / targetAspectRatio)
	var penalty float64
	if d >= 0 {
		excess := math.Max(0, ratio-landscapeFreeAspect)
		penalty = landscapeGentleSlope*d + landscapeExcessWeight*excess*excess
	} else {
		inv := h / w
		excess := math.Max(0, inv-portraitFreeAspect)
		penalty = portraitGentleSlope*(-d) + portraitExcessWeight*excess*excess
	}
	return area * (1.0 + penalty)
}

type flowBandAxis uint8

const (
	flowBandNone flowBandAxis = iota
	flowBandHorizontalStage
	flowBandVerticalStage
)

// footprintScoreForFlow evaluates a container's outer footprint (w, h),
// orienting edgeless workflow stage containers transversely to their enclosing
// directed flow (wide horizontal bands in vertical flows, stacked vertical
// banks in horizontal flows) while preserving the default undirected scoring
// verbatim when flowBand is flowBandNone.
func footprintScoreForFlow(w, h float64, flowBand flowBandAxis) float64 {
	if flowBand == flowBandNone {
		return footprintScore(w, h)
	}
	if math.IsNaN(w) || math.IsNaN(h) || math.IsInf(w, 0) || math.IsInf(h, 0) || w < 0 || h < 0 {
		return math.Inf(1)
	}
	if w == 0 || h == 0 {
		return w + h
	}
	area := w * h
	ratio := w / h
	var target, freeLo, freeHi float64
	if flowBand == flowBandHorizontalStage {
		target, freeLo, freeHi = 3.5, 2.4, 5.5
	} else {
		target, freeLo, freeHi = 0.75, 0.40, 1.15
	}
	d := math.Log(ratio / target)
	var penalty float64
	if d >= 0 {
		excess := math.Max(0, ratio-freeHi)
		penalty = landscapeGentleSlope*d + landscapeExcessWeight*excess*excess
	} else {
		excess := math.Max(0, freeLo/ratio-1.0)
		penalty = portraitGentleSlope*(-d) + portraitExcessWeight*excess*excess
	}
	return area * (1.0 + penalty)
}

// Readability and an attainable authored frame take precedence over compactness.
// Keep these as independent criteria so coordinate magnitude cannot change
// their priority or hide differences between footprint scores.
type packingScore struct {
	decorationBodyOverlaps int
	decorationPairs        int
	excessArea             float64
	footprint              float64
}

func (s packingScore) compare(t packingScore) int {
	if c := cmp.Compare(s.decorationBodyOverlaps, t.decorationBodyOverlaps); c != 0 {
		return c
	}
	if c := cmp.Compare(s.decorationPairs, t.decorationPairs); c != 0 {
		return c
	}
	if c := cmp.Compare(s.excessArea, t.excessArea); c != 0 {
		return c
	}
	return cmp.Compare(s.footprint, t.footprint)
}

func (s packingScore) usable() bool {
	return s.footprint < math.Inf(1) && s.excessArea < math.Inf(1)
}

var worstPackingScore = packingScore{math.MaxInt, math.MaxInt, math.Inf(1), math.Inf(1)}

type packingFrame struct {
	useCanvasBounds       bool
	decoratedCanvas       bool
	horizontal            bool
	hasSingleDesiredAxis  bool
	desired, available    float64
	gridWidth, gridHeight float64
	flowBand              flowBandAxis
	container             *layoutgraph.Node
	containerPadding      layoutgraph.Spacing
	decorations           decorationComparisons
}

func newPackingFrame(root *layoutgraph.Node, children layoutgraph.Nodes, edgeless bool, guard *limits.WorkGuard) (packingFrame, error) {
	frame := packingFrame{
		useCanvasBounds: root == nil,
		decoratedCanvas: root == nil && edgeless,
	}
	if root != nil && root.Graph != nil {
		frame.container = root
		frame.containerPadding = root.Graph.ContainerPadding(root, false)
	}
	// Fixed decorations are sufficient for comparing these positions only
	// while unplaced captions cannot compete for space around multiple tiles.
	if frame.decoratedCanvas {
		unplaced := 0
		for _, n := range children {
			if err := guard.Step(); err != nil {
				return packingFrame{}, err
			}
			if l := n.Label; l != nil && !l.PositionFixed() && (l.Width > n.Width || l.Height > n.Height) {
				unplaced++
				if unplaced > 1 || n.HasIconDecoration() && n.Icon.PositionFixed() && n.Icon.Position.IsOutside() {
					frame.decoratedCanvas = false
					break
				}
			}
		}
	}
	for _, child := range children {
		if err := guard.Step(); err != nil {
			return packingFrame{}, err
		}
		// The canvas is cropped to the visible tiles. Other components can
		// carry decorations or links that the footprint score cannot protect.
		if frame.useCanvasBounds && (!plainTile(child) || child.Label != nil &&
			(child.Label.Position.IsOutside() || child.Label.Width > child.Width || child.Label.Height > child.Height)) {
			frame.useCanvasBounds = false
		}
		hasFixedOutsideLabel := child.Label != nil && child.Label.PositionFixed() && child.Label.Position.IsOutside()
		hasFixedOutsideIcon := child.HasIconDecoration() && child.Icon.PositionFixed() && child.Icon.Position.IsOutside()
		if (hasFixedOutsideLabel || hasFixedOutsideIcon) && frame.canCompareDecorations(child) {
			group, err := frame.newDecorationGroup(children, root, guard)
			if err != nil {
				return packingFrame{}, err
			}
			frame.decorations = decorationComparisons{first: group, second: group}
			break
		}
	}
	validDesired := func(p *float64) bool {
		return p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) && *p > 0
	}
	hasW := root != nil && validDesired(root.DesiredWidth)
	hasH := root != nil && validDesired(root.DesiredHeight)
	if !hasW && !hasH {
		if root != nil && root.Graph != nil && root.Shape != nil && !root.Shape.AspectRatio1() &&
			root.Sequence == nil && !root.Graph.IsSequenceVessel(root) && !root.IsClusterVessel() &&
			len(children) >= 2 && root.Graph.Direction(root) == geo.NONE {
			band, err := directedStageFlowBand(root, guard)
			if err != nil {
				return packingFrame{}, err
			}
			if band != flowBandNone {
				disconnected, err := childrenAreDisconnectedLeaves(children, guard)
				if err != nil {
					return packingFrame{}, err
				}
				if disconnected {
					frame.flowBand = band
				}
			}
		}
		return frame, nil
	}
	both := hasW && hasH
	if !both {
		frame.hasSingleDesiredAxis = true
		frame.horizontal = hasW
		if frame.horizontal {
			frame.desired = *root.DesiredWidth
		} else {
			frame.desired = *root.DesiredHeight
		}
	}
	if root.Graph == nil {
		return frame, nil
	}
	padding := frame.containerPadding
	if both {
		width := *root.DesiredWidth - padding.Left() - padding.Right()
		height := *root.DesiredHeight - padding.Top() - padding.Bottom()
		if width > 0 && height > 0 {
			frame.gridWidth, frame.gridHeight = width, height
		}
		return frame, nil
	}
	available := frame.desired - padding.Top() - padding.Bottom()
	if frame.horizontal {
		available = frame.desired - padding.Left() - padding.Right()
	}
	if available > 0 {
		frame.available = available
	} else {
		frame.hasSingleDesiredAxis = false
	}
	return frame, nil
}

// directedStageFlowBand resolves the flow-stage packing axis for container root
// from the explicitly directed LCA scopes of root's visible non-loop external
// edges. Walking only via edge LCAs prevents an ancestor direction from
// bleeding through an intermediate undirected container whose edges stay local.
func directedStageFlowBand(root *layoutgraph.Node, guard *limits.WorkGuard) (flowBandAxis, error) {
	if root == nil || root.Graph == nil || len(root.Edges) == 0 || len(root.Graph.Directions) == 0 {
		return flowBandNone, nil
	}
	band := flowBandNone
	for _, e := range root.Edges {
		if err := guard.Step(); err != nil {
			return flowBandNone, err
		}
		if e == nil || e.IsInvisible || e.IsLoop() {
			continue
		}
		adj := root.Adjacent(e)
		if adj == nil || adj == root || adj.IsDescendantOf(root) {
			continue
		}
		lca := root.NearestSharedAncestor(adj)
		dir := root.Graph.Direction(lca)
		if dir == geo.NONE {
			continue
		}
		var edgeBand flowBandAxis
		switch dir {
		case geo.Top, geo.Bottom:
			edgeBand = flowBandHorizontalStage
		case geo.Left, geo.Right:
			edgeBand = flowBandVerticalStage
		default:
			continue
		}
		if band == flowBandNone {
			band = edgeBand
		} else if band != edgeBand {
			return flowBandNone, nil
		}
	}
	return band, nil
}

func childrenAreDisconnectedLeaves(children layoutgraph.Nodes, guard *limits.WorkGuard) (bool, error) {
	if len(children) < 2 {
		return false, nil
	}
	for _, c := range children {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if c == nil || c.IsContainer() || len(c.Edges) > 0 || len(c.Nears) > 0 || c.FixedTopLeft != nil {
			return false, nil
		}
	}
	return true, nil
}

// A frame's walls constrain label positions that are still automatic. Score
// its plain tiles here; the canvas can also compare icons and near groups.
func (frame packingFrame) canCompareDecorations(n *layoutgraph.Node) bool {
	return captionTile(n) && (frame.decoratedCanvas || n.Icon == nil && len(n.Nears) == 0)
}

func plainTile(n *layoutgraph.Node) bool {
	return n.Icon == nil && len(n.Nears) == 0 && captionTile(n)
}

// A fixed caption moves with its tile, including when the tile carries an
// icon or moves alongside a near peer in the same rigid component.
func captionTile(n *layoutgraph.Node) bool {
	return !n.IsContainer() && len(n.Edges) == 0 &&
		n.Hierarchy == nil && n.Cluster == nil && n.Sequence == nil && !n.IsInvisible &&
		!n.Is3D && !n.IsMultiple && n.Shape.IsRectangular()
}

// scoreDimensions computes the frame's excess area and footprint for a content
// bounding box of size (width, height), without examining node decorations.
func (frame packingFrame) scoreDimensions(width, height float64) (excessArea, footprint float64) {
	if math.IsNaN(width) || math.IsNaN(height) || math.IsInf(width, 0) || math.IsInf(height, 0) || width < 0 || height < 0 {
		return math.Inf(1), math.Inf(1)
	}
	if frame.gridWidth > 0 && frame.gridHeight > 0 {
		gridArea := frame.gridWidth * frame.gridHeight
		coveredArea := math.Max(width, frame.gridWidth) * math.Max(height, frame.gridHeight)
		excessArea = coveredArea - gridArea
		if math.IsNaN(excessArea) || math.IsInf(excessArea, 0) {
			return math.Inf(1), math.Inf(1)
		}
		return excessArea, footprintScore(width, height)
	}
	if frame.hasSingleDesiredAxis {
		target := frame.available
		if target <= 0 {
			target = frame.desired
		}
		if frame.horizontal {
			if frame.available > 0 && width > frame.available {
				excessArea = (width - frame.available) * math.Max(height, 1)
			}
			effW := math.Max(width, target)
			shortfall := math.Max(0, target-width)
			// Respect the authored width without fighting it via aspect ratio,
			// favoring arrangements that utilize the requested axis cleanly.
			footprint = effW*height + 0.05*shortfall*shortfall
			return excessArea, footprint
		}
		if frame.available > 0 && height > frame.available {
			excessArea = (height - frame.available) * math.Max(width, 1)
		}
		effH := math.Max(height, target)
		shortfall := math.Max(0, target-height)
		footprint = width*effH + 0.05*shortfall*shortfall
		return excessArea, footprint
	}
	if frame.container != nil && frame.container.Shape != nil {
		fitW, fitH := frame.container.FittedDimensions(width, height, frame.containerPadding)
		// Score the true outer container footprint (incorporating padding,
		// inside container label width, and square/circle shape constraints)
		// with a tiny raw-content tie-breaker.
		return 0, footprintScoreForFlow(fitW, fitH, frame.flowBand) + 1e-4*width*height
	}
	return 0, footprintScore(width, height)
}

func (frame packingFrame) score(nodes layoutgraph.Nodes, guard *limits.WorkGuard) (packingScore, error) {
	bounds := packFixedBoundingBox
	if frame.useCanvasBounds {
		bounds = packBoundingBox
	}
	topLeft, bottomRight, err := bounds(nodes, guard)
	if err != nil {
		return packingScore{}, err
	}
	return frame.scoreBounds(topLeft, bottomRight, guard)
}

func (frame packingFrame) scoreBounds(topLeft, bottomRight geo.Point, guard *limits.WorkGuard) (packingScore, error) {
	var err error
	width := bottomRight.X - topLeft.X
	height := bottomRight.Y - topLeft.Y
	excessArea, footprint := frame.scoreDimensions(width, height)
	score := packingScore{
		excessArea: excessArea,
		footprint:  footprint,
	}
	score.decorationBodyOverlaps, err = frame.decorations.count(guard)
	if err != nil {
		return packingScore{}, err
	}
	score.decorationPairs, err = frame.decorations.decorationOverlapCount(guard)
	if err != nil {
		return packingScore{}, err
	}
	return score, guard.Finish()
}

type decorationGroup struct {
	bodies      layoutgraph.Nodes
	decorations []packedDecoration
}

// Measured captions and icons keep their offsets during rigid packing trials.
type packedDecoration struct {
	owner         *layoutgraph.Node
	offset        geo.Point
	width, height float64
}

func (c packedDecoration) box() geo.Box {
	return geo.Box{TopLeft: &geo.Point{X: c.owner.TopLeft.X + c.offset.X, Y: c.owner.TopLeft.Y + c.offset.Y}, Width: c.width, Height: c.height}
}

func (frame packingFrame) newDecorationGroup(nodes layoutgraph.Nodes, root *layoutgraph.Node, guard *limits.WorkGuard) (decorationGroup, error) {
	var group decorationGroup
	for _, n := range nodes {
		if err := guard.Step(); err != nil {
			return decorationGroup{}, err
		}
		if n.Container != root || !frame.canCompareDecorations(n) {
			continue
		}
		group.bodies = append(group.bodies, n)
		add := func(position label.Position, width, height float64) {
			p := n.LabelTopLeft(position, width, height)
			group.decorations = append(group.decorations, packedDecoration{n, geo.Point{X: p.X - n.TopLeft.X, Y: p.Y - n.TopLeft.Y}, width, height})
		}
		if n.Label != nil && n.Label.PositionFixed() && n.Label.Position.IsOutside() {
			add(n.Label.Position, n.Label.Width, n.Label.Height)
		}
		if n.HasIconDecoration() && n.Icon.PositionFixed() && n.Icon.Position.IsOutside() {
			size := math.Ceil(n.IconSize(n.Icon.Position))
			add(n.Icon.Position, size, size)
		}
	}
	return group, nil
}

type decorationComparisons struct {
	first, second decorationGroup
	split         bool
}

// Already packed bodies keep their relative positions. When comparing
// translations, only intersections between the moving and stationary sets can
// change. The incumbent/final comparison counts all intersections once.
func (frame packingFrame) forCandidates(packed, moving layoutgraph.Nodes, root *layoutgraph.Node, guard *limits.WorkGuard) (packingFrame, error) {
	if len(frame.decorations.first.decorations) == 0 {
		return frame, nil
	}
	stationary, err := frame.newDecorationGroup(packed, root, guard)
	if err != nil {
		return packingFrame{}, err
	}
	translated, err := frame.newDecorationGroup(moving, root, guard)
	if err != nil {
		return packingFrame{}, err
	}
	frame.decorations = decorationComparisons{first: stationary, second: translated, split: true}
	return frame, nil
}

func (pairs decorationComparisons) count(guard *limits.WorkGuard) (int, error) {
	count, err := countDecorationBodyOverlaps(pairs.first.decorations, pairs.second.bodies, guard)
	if err != nil || !pairs.split {
		return count, err
	}
	other, err := countDecorationBodyOverlaps(pairs.second.decorations, pairs.first.bodies, guard)
	return count + other, err
}

func countDecorationBodyOverlaps(decorations []packedDecoration, bodies layoutgraph.Nodes, guard *limits.WorkGuard) (int, error) {
	count := 0
	for _, owner := range decorations {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		caption := owner.box()
		for _, body := range bodies {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if body == owner.owner {
				continue
			}
			if caption.Overlaps(body.Box) {
				count++
			}
		}
	}
	return count, nil
}

// Compare the two measured exterior rectangles once per pair. During a trial
// pairs on the same stationary or moving component cannot change.
func (pairs decorationComparisons) decorationOverlapCount(guard *limits.WorkGuard) (int, error) {
	hits := 0
	for i, a := range pairs.first.decorations {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		caption := a.box()
		others := pairs.second.decorations
		if !pairs.split {
			others = others[i+1:]
		}
		for _, b := range others {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if a.owner != b.owner && caption.Overlaps(b.box()) {
				hits++
			}
		}
	}
	return hits, nil
}
