package engine

import (
	"context"
	"math"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/lib/geo"
)

// GeometryPolishCandidate clones an already-placed and routed layout and applies
// collision-checked structural geometry refinements:
//  1. Protruding external-only corner leaf tucking inside rectangular containers
//     (sliding a zero-internal-degree perimeter leaf inward into an open pocket
//     on the same wall and tightening the container + any overhanging bus bar).
//  2. Concave L-notch tucking for 4-child rectangular containers with an
//     L-shaped 3-node chain stacked above/below a single isolated sibling.
//
// When any structural move applies, it performs a clean reroute and relabel pass.
func GeometryPolishCandidate(
	ctx context.Context,
	incumbent *layoutgraph.Graph,
	measured *layoutgraph.Graph,
	directedMode bool,
) (*layoutgraph.Graph, error) {
	if incumbent == nil || measured == nil || incumbent.IsTweenSample ||
		len(incumbent.Nodes) > 45 || len(incumbent.Edges) > 65 || incumbent.HasFixedNode() {
		return incumbent, nil
	}
	hasEligibleContainer := false
	for _, n := range incumbent.Nodes {
		if n != nil && n.IsContainer() && n.Container == nil && len(incumbent.Containers[n]) >= 3 &&
			n.Shape != nil && n.Shape.IsRectangular() && !n.Shape.AspectRatio1() {
			hasEligibleContainer = true
			break
		}
	}
	if !hasEligibleContainer {
		return incumbent, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "GeometryPolishCandidate")
	if err != nil {
		return nil, err
	}
	g, err := cloneForElastic(ctx, incumbent)
	if err != nil {
		return nil, err
	}

	measuredByID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(measured.Nodes))
	for _, m := range measured.Nodes {
		if m != nil {
			measuredByID[m.ID] = m
		}
	}

	changed := false
	// Run protruding external leaf tuck BEFORE L-notch tuck so peer containers
	// reflect their tightened footprint when aligning L-notched containers.
	if ok, err := polishProtrudingExternalLeaves(g, measuredByID, guard); err != nil {
		return nil, err
	} else if ok {
		changed = true
	}
	if ok, err := polishConcaveLNotchContainers(g, guard); err != nil {
		return nil, err
	} else if ok {
		changed = true
	}
	if ok, err := polishSameContainerHorizontalSlivers(g, guard); err != nil {
		return nil, err
	} else if ok {
		changed = true
	}

	if !changed {
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		return incumbent, nil
	}

	if err := rerouteElasticGraph(ctx, g, directedMode); err != nil {
		return nil, err
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return g, nil
}

// CompactOuterPeripheralGaps clones a routed layout and applies two zero-reroute
// refinements:
//  1. Rigidly sliding non-hierarchy root-level peripheral nodes or containers
//     inward along straight 0-bend unlabelled edges when their outer margin
//     exceeds a balanced target gap.
//  2. Snapping slightly off-axis rectangular sibling leaves (2..28 px) onto
//     their straight-edge peer's exact horizontal baseline.
func CompactOuterPeripheralGaps(
	ctx context.Context,
	incumbent *layoutgraph.Graph,
) (*layoutgraph.Graph, error) {
	if incumbent == nil || incumbent.IsTweenSample ||
		len(incumbent.Nodes) > 120 || len(incumbent.Edges) > 180 || incumbent.HasFixedNode() {
		return incumbent, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "CompactOuterPeripheralGaps")
	if err != nil {
		return nil, err
	}
	g, err := cloneForElastic(ctx, incumbent)
	if err != nil {
		return nil, err
	}

	changed := false
	// Skip root peripheral gap sliding on explicitly directed root layouts so
	// authored rank spacing (and animated board continuity) stays intact.
	var roots []*layoutgraph.Node
	if g.Direction(nil) == geo.NONE {
		for _, n := range g.Nodes {
			if n != nil && n.Container == nil && n.TopLeft != nil && !n.IsInvisible &&
				n.FixedTopLeft == nil && n.Hierarchy == nil && n.Sequence == nil &&
				n.Cluster == nil && !n.IsClusterVessel() &&
				(g.NodeToTree == nil || g.NodeToTree[n] == nil) && !g.IsTreeSentinel(n) {
				roots = append(roots, n)
			}
		}
		sort.Slice(roots, func(i, j int) bool { return roots[i].ID < roots[j].ID })
	}

	for _, p := range roots {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if len(g.Containers[p]) == 0 && p.IsContainer() {
			continue
		}
		descSet := make(map[*layoutgraph.Node]bool)
		descSet[p] = true
		var descList []*layoutgraph.Node
		descList = append(descList, p)
		descLocked := false
		if p.IsContainer() {
			ds, err := g.AllDescendantNodesWithWorkGuard(p, false, guard)
			if err != nil {
				return nil, err
			}
			for _, d := range ds {
				if d == nil {
					continue
				}
				if d.FixedTopLeft != nil || d.Sequence != nil || d.Hierarchy != nil {
					descLocked = true
					break
				}
				descSet[d] = true
				descList = append(descList, d)
			}
		}
		if descLocked {
			continue
		}

		// Collect all visible edges crossing between descSet and outside.
		var crossEdges []*layoutgraph.Edge
		valid := true
		var dir geo.Orientation = geo.NONE // direction FROM p toward outside peer
		for _, e := range g.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if e == nil || e.IsInvisible || e.IsLoop() || e.From == nil || e.To == nil {
				continue
			}
			inFrom := descSet[e.From]
			inTo := descSet[e.To]
			if inFrom == inTo {
				continue
			}
			// Require straight 0-bend unlabelled orthogonal edge.
			if len(e.Points) != 2 || e.IsCurve || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
				valid = false
				break
			}
			pPt, extPt := e.Points[0], e.Points[1]
			if !inFrom {
				pPt, extPt = e.Points[1], e.Points[0]
			}
			dx := extPt.X - pPt.X
			dy := extPt.Y - pPt.Y
			var edgeDir geo.Orientation
			if math.Abs(dx) < 0.5 && math.Abs(dy) > 1.0 {
				if dy > 0 {
					edgeDir = geo.Bottom
				} else {
					edgeDir = geo.Top
				}
			} else if math.Abs(dy) < 0.5 && math.Abs(dx) > 1.0 {
				if dx > 0 {
					edgeDir = geo.Right
				} else {
					edgeDir = geo.Left
				}
			} else {
				valid = false
				break
			}
			if dir == geo.NONE {
				dir = edgeDir
			} else if dir != edgeDir {
				valid = false
				break
			}
			crossEdges = append(crossEdges, e)
		}
		if !valid || len(crossEdges) == 0 || dir == geo.NONE {
			continue
		}

		// Compute visual bounding box of p (including outside decorations/margins).
		pT, pR, pB, pL := p.OuterVisualMargins()
		px0, py0 := p.TopLeft.X-pL, p.TopLeft.Y-pT
		px1, py1 := p.TopLeft.X+p.Width+pR, p.TopLeft.Y+p.Height+pB

		// Target balanced gap along dir; give SQL tables, classes, outside-decorated
		// nodes, and double-ended arrows extra breathing room so arrowheads never crowd.
		targetGap := 64.0
		if p.IsTable() || p.IsClass() || pT > 0 || pR > 0 || pB > 0 || pL > 0 {
			targetGap = 80.0
		} else {
			for _, e := range crossEdges {
				if e.HasSourceArrow() && e.HasTargetArrow() {
					targetGap = 80.0
					break
				}
			}
		}

		// Compute minimum distance along dir to every external node AND every
		// non-incident edge segment whose transverse span overlaps p's sweep band.
		crossSet := make(map[*layoutgraph.Edge]bool, len(crossEdges))
		for _, e := range crossEdges {
			crossSet[e] = true
		}

		minGap := math.Inf(1)
		const sidePad = float64(layoutgraph.NodeGap)
		for _, other := range g.Nodes {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if other == nil || descSet[other] || other.TopLeft == nil || other.IsInvisible {
				continue
			}
			oT, oR, oB, oL := other.OuterVisualMargins()
			ox0, oy0 := other.TopLeft.X-oL, other.TopLeft.Y-oT
			ox1, oy1 := other.TopLeft.X+other.Width+oR, other.TopLeft.Y+other.Height+oB
			switch dir {
			case geo.Bottom:
				if px1+sidePad > ox0 && px0-sidePad < ox1 && oy0 >= py1-1 {
					minGap = math.Min(minGap, oy0-py1)
				}
			case geo.Top:
				if px1+sidePad > ox0 && px0-sidePad < ox1 && oy1 <= py0+1 {
					minGap = math.Min(minGap, py0-oy1)
				}
			case geo.Right:
				if py1+sidePad > oy0 && py0-sidePad < oy1 && ox0 >= px1-1 {
					minGap = math.Min(minGap, ox0-px1)
				}
			case geo.Left:
				if py1+sidePad > oy0 && py0-sidePad < oy1 && ox1 <= px0+1 {
					minGap = math.Min(minGap, px0-ox1)
				}
			}
		}

		// Also clamp against non-incident edge segments and edge labels in the sweep band.
		for _, e := range g.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if e == nil || e.IsInvisible || crossSet[e] || (descSet[e.From] && descSet[e.To]) {
				continue
			}
			segPadX, segPadY := sidePad, sidePad
			if e.Label != nil {
				segPadX = math.Max(segPadX, e.Label.Width/2+12)
				segPadY = math.Max(segPadY, e.Label.Height/2+12)
			}
			for i := 1; i < len(e.Points); i++ {
				a, b := e.Points[i-1], e.Points[i]
				sx0, sx1 := math.Min(a.X, b.X), math.Max(a.X, b.X)
				sy0, sy1 := math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
				switch dir {
				case geo.Bottom:
					if px1+segPadX > sx0 && px0-segPadX < sx1 && sy0 >= py1-1 {
						minGap = math.Min(minGap, sy0-py1-segPadY+sidePad)
					}
				case geo.Top:
					if px1+segPadX > sx0 && px0-segPadX < sx1 && sy1 <= py0+1 {
						minGap = math.Min(minGap, py0-sy1-segPadY+sidePad)
					}
				case geo.Right:
					if py1+segPadY > sy0 && py0-segPadY < sy1 && sx0 >= px1-1 {
						minGap = math.Min(minGap, sx0-px1-segPadX+sidePad)
					}
				case geo.Left:
					if py1+segPadY > sy0 && py0-segPadY < sy1 && sx1 <= px0+1 {
						minGap = math.Min(minGap, px0-sx1-segPadX+sidePad)
					}
				}
			}
		}

		// Also ensure every straight crossEdge stays at least targetGap long.
		for _, e := range crossEdges {
			segLen := math.Abs(e.Points[1].X-e.Points[0].X) + math.Abs(e.Points[1].Y-e.Points[0].Y)
			if maxShrink := segLen - targetGap; maxShrink < minGap-targetGap {
				minGap = targetGap + maxShrink
			}
		}

		if math.IsInf(minGap, 0) || minGap <= targetGap+40.0 {
			continue
		}
		shift := math.Floor(minGap - targetGap)
		if shift < 40.0 {
			continue
		}

		var dx, dy float64
		switch dir {
		case geo.Bottom:
			dy = shift
		case geo.Top:
			dy = -shift
		case geo.Right:
			dx = shift
		case geo.Left:
			dx = -shift
		}

		// Translate p and all descendants and internal edge routes.
		for _, d := range descList {
			if d.TopLeft != nil {
				d.TopLeft.X += dx
				d.TopLeft.Y += dy
			}
		}
		for _, e := range g.Edges {
			if e == nil || e.IsInvisible {
				continue
			}
			if descSet[e.From] && descSet[e.To] {
				for _, pt := range e.Points {
					if pt != nil {
						pt.X += dx
						pt.Y += dy
					}
				}
			} else if crossSet[e] {
				if descSet[e.From] {
					e.Points[0].X += dx
					e.Points[0].Y += dy
				} else {
					e.Points[1].X += dx
					e.Points[1].Y += dy
				}
			}
		}
		changed = true
	}

	// Zero-reroute straight-edge baseline micro-alignment alongside peripheral compaction.
	if ok, err := polishBaselineMicroAlignment(g, guard); err != nil {
		return nil, err
	} else if ok {
		changed = true
	}

	if !changed {
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		return incumbent, nil
	}

	// Normalize coordinates back to (0, 0) cleanly.
	placement.Normalize(g)
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return g, nil
}

func isPolishPlainLeaf(g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	if n == nil || n.TopLeft == nil || n.FixedTopLeft != nil || n.IsContainer() || n.IsInvisible {
		return false
	}
	if n.Hierarchy != nil || n.Sequence != nil || n.Cluster != nil || n.IsClusterVessel() || n.IsTable() || n.IsClass() {
		return false
	}
	if (g.NodeToTree != nil && g.NodeToTree[n] != nil) || g.IsTreeSentinel(n) || g.IsSequenceVessel(n) {
		return false
	}
	for _, off := range n.LoopOffsets {
		if off > 0 {
			return false
		}
	}
	if n.Label != nil && n.Label.Position.IsOutside() {
		return false
	}
	if n.HasIconDecoration() && n.Icon.Position.IsOutside() {
		return false
	}
	return true
}

func polishConcaveLNotchContainers(g *layoutgraph.Graph, guard *limits.WorkGuard) (bool, error) {
	changed := false
	for _, cont := range g.Nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if cont == nil || !cont.IsContainer() || cont.Container != nil || cont.TopLeft == nil ||
			cont.FixedTopLeft != nil || cont.DesiredWidth != nil || cont.DesiredHeight != nil ||
			cont.Hierarchy != nil || cont.Sequence != nil || cont.Shape == nil ||
			!cont.Shape.IsRectangular() || cont.Shape.AspectRatio1() || g.Direction(cont) != geo.NONE {
			continue
		}
		children := g.Containers[cont]
		if len(children) != 4 {
			continue
		}
		allPlain := true
		childSet := make(map[*layoutgraph.Node]bool, 4)
		for _, ch := range children {
			if !isPolishPlainLeaf(g, ch) {
				allPlain = false
				break
			}
			childSet[ch] = true
		}
		if !allPlain {
			continue
		}

		// Collect internal edges strictly inside cont.
		deg := make(map[*layoutgraph.Node]int, 4)
		var intEdges []*layoutgraph.Edge
		for _, e := range g.Edges {
			if e == nil || e.IsInvisible || e.IsLoop() || e.From == nil || e.To == nil {
				continue
			}
			if childSet[e.From] && childSet[e.To] {
				if e.Label != nil {
					allPlain = false
					break
				}
				deg[e.From]++
				deg[e.To]++
				intEdges = append(intEdges, e)
			}
		}
		if !allPlain || len(intEdges) != 2 {
			continue
		}

		var iso, hub *layoutgraph.Node
		var leaves []*layoutgraph.Node
		for _, ch := range children {
			switch deg[ch] {
			case 0:
				iso = ch
			case 2:
				hub = ch
			case 1:
				leaves = append(leaves, ch)
			default:
				allPlain = false
			}
		}
		if !allPlain || iso == nil || hub == nil || len(leaves) != 2 {
			continue
		}

		// Check if {leaves[0], hub, leaves[1]} forms an L-shape (one horizontal
		// leaf, one vertical leaf) while iso sits stacked on a separate 3rd row.
		hMidX, hMidY := hub.TopLeft.X+hub.Width/2, hub.TopLeft.Y+hub.Height/2
		var keepLeaf, foldLeaf *layoutgraph.Node
		for i, lf := range leaves {
			other := leaves[1-i]
			sameRow := math.Abs((lf.TopLeft.Y+lf.Height/2)-hMidY) <= math.Max(hub.Height, lf.Height)*0.5 &&
				(lf.TopLeft.X+lf.Width <= hub.TopLeft.X+1 || lf.TopLeft.X >= hub.TopLeft.X+hub.Width-1)
			sameCol := math.Abs((other.TopLeft.X+other.Width/2)-hMidX) <= math.Max(hub.Width, other.Width)*0.5 &&
				(other.TopLeft.Y+other.Height <= hub.TopLeft.Y+1 || other.TopLeft.Y >= hub.TopLeft.Y+hub.Height-1)
			if sameRow && sameCol {
				keepLeaf, foldLeaf = lf, other
				break
			}
		}
		if keepLeaf == nil || foldLeaf == nil {
			continue
		}

		chainNodes := []*layoutgraph.Node{keepLeaf, hub, foldLeaf}
		cMinX, cMinY := math.Inf(1), math.Inf(1)
		cMaxX, cMaxY := math.Inf(-1), math.Inf(-1)
		for _, cn := range chainNodes {
			cMinX = math.Min(cMinX, cn.TopLeft.X)
			cMinY = math.Min(cMinY, cn.TopLeft.Y)
			cMaxX = math.Max(cMaxX, cn.TopLeft.X+cn.Width)
			cMaxY = math.Max(cMaxY, cn.TopLeft.Y+cn.Height)
		}
		// Require iso to sit strictly outside the L-shape's 2 rows (vertically
		// stacked) or strictly outside its 2 columns (horizontally protruding).
		isoOutsideVert := iso.TopLeft.Y >= cMaxY-1 || iso.TopLeft.Y+iso.Height <= cMinY+1
		isoOutsideHoriz := iso.TopLeft.X >= cMaxX-1 || iso.TopLeft.X+iso.Width <= cMinX+1
		if !isoOutsideVert && !isoOutsideHoriz {
			continue
		}

		// Determine if iso has external edges below/above cont so we place iso on
		// the matching bottom/top row when the vertical edge is undirected.
		wantIsoBottom, wantIsoTop := false, false
		var extTargetX float64
		extTargetCount := 0
		var peerTopCont *layoutgraph.Node
		for _, e := range iso.Edges {
			if e == nil || e.IsInvisible || e.IsLoop() {
				continue
			}
			peer := iso.Adjacent(e)
			if peer == nil || peer.TopLeft == nil || childSet[peer] {
				continue
			}
			topAnc := peer
			for topAnc.Container != nil {
				topAnc = topAnc.Container
			}
			if peerTopCont == nil {
				peerTopCont = topAnc
			}
			if peer.TopLeft.Y >= cont.TopLeft.Y+cont.Height-1 {
				wantIsoBottom = true
			} else if peer.TopLeft.Y+peer.Height <= cont.TopLeft.Y+1 {
				wantIsoTop = true
			}
			if len(e.Points) >= 2 {
				extPt := e.Points[len(e.Points)-1]
				if e.To == iso {
					extPt = e.Points[0]
				}
				extTargetX += extPt.X
				extTargetCount++
			}
		}

		vertUndirected := true
		for _, e := range intEdges {
			if (e.From == foldLeaf && e.To == hub) || (e.To == foldLeaf && e.From == hub) {
				if e.IsDirected() {
					vertUndirected = false
				}
			}
		}

		// Snapshot original positions so we can roll back cleanly if collisions occur.
		origPos := make(map[*layoutgraph.Node]geo.Point, 4)
		for _, ch := range children {
			origPos[ch] = *ch.TopLeft
		}
		origContTL := *cont.TopLeft
		origContBox := cont.Box
		origContBox.TopLeft = &origContTL

		flipVert := vertUndirected &&
			((wantIsoBottom && !wantIsoTop && foldLeaf.TopLeft.Y < hub.TopLeft.Y) ||
				(wantIsoTop && !wantIsoBottom && foldLeaf.TopLeft.Y > hub.TopLeft.Y))
		if flipVert {
			midY := (cMinY + cMaxY) / 2
			for _, cn := range chainNodes {
				cn.TopLeft.Y = math.Round(2*midY - cn.TopLeft.Y - cn.Height)
			}
		}

		const hGap = 40.0
		notchOnLeft := keepLeaf.TopLeft.X < hub.TopLeft.X
		var isoX float64
		if notchOnLeft {
			isoX = foldLeaf.TopLeft.X - hGap - iso.Width
		} else {
			isoX = foldLeaf.TopLeft.X + foldLeaf.Width + hGap
		}
		isoY := foldLeaf.TopLeft.Y + math.Round((foldLeaf.Height-iso.Height)/2)

		// Verify zero overlaps among all 4 children.
		valid := true
		for _, cn := range chainNodes {
			if isoX < cn.TopLeft.X+cn.Width+layoutgraph.NodeGap-1 &&
				isoX+iso.Width+layoutgraph.NodeGap-1 > cn.TopLeft.X &&
				isoY < cn.TopLeft.Y+cn.Height+layoutgraph.NodeGap-1 &&
				isoY+iso.Height+layoutgraph.NodeGap-1 > cn.TopLeft.Y {
				valid = false
				break
			}
		}
		if valid {
			iso.TopLeft = geo.NewPoint(isoX, isoY)
			// Keep the container anchored cleanly: align iso horizontally over its
			// straight external port if one exists, otherwise keep container center.
			var shiftX float64
			if extTargetCount > 0 {
				targetX := extTargetX / float64(extTargetCount)
				isoLeft, isoRight := iso.TopLeft.X, iso.TopLeft.X+iso.Width
				pad := g.ContainerPadding(cont, false)
				newMinX, newMaxX := math.Inf(1), math.Inf(-1)
				for _, ch := range children {
					newMinX = math.Min(newMinX, ch.TopLeft.X)
					newMaxX = math.Max(newMaxX, ch.TopLeft.X+ch.Width)
				}
				minShift := targetX - (isoRight - 24)
				maxShift := targetX - (isoLeft + 24)
				desiredShift := math.Round((origContBox.TopLeft.X + origContBox.Width/2) - (newMinX+newMaxX)/2)
				if peerTopCont != nil && peerTopCont.IsContainer() && peerTopCont.TopLeft != nil {
					pLeft, pRight := peerTopCont.TopLeft.X, peerTopCont.TopLeft.X+peerTopCont.Width
					newContLeft := newMinX - pad.Left() + desiredShift
					newContRight := newMaxX + pad.Right() + desiredShift
					if newContRight > pRight {
						desiredShift -= (newContRight - pRight)
					} else if newContLeft < pLeft {
						desiredShift += (pLeft - newContLeft)
					}
				}
				shiftX = math.Round(math.Max(minShift, math.Min(maxShift, desiredShift)))
			}
			// Also shift vertically so bottom edge (when peer is below) stays aligned to old bottom edge.
			newMinY, newMaxY := math.Inf(1), math.Inf(-1)
			for _, ch := range children {
				newMinY = math.Min(newMinY, ch.TopLeft.Y)
				newMaxY = math.Max(newMaxY, ch.TopLeft.Y+ch.Height)
			}
			shiftY := 0.0
			if wantIsoBottom && !wantIsoTop {
				oldMaxY := origContBox.TopLeft.Y + origContBox.Height - g.ContainerPadding(cont, false).Bottom()
				shiftY = math.Round(oldMaxY - newMaxY)
			} else if wantIsoTop && !wantIsoBottom {
				oldMinY := origContBox.TopLeft.Y + g.ContainerPadding(cont, false).Top()
				shiftY = math.Round(oldMinY - newMinY)
			}
			for _, ch := range children {
				ch.TopLeft.X += shiftX
				ch.TopLeft.Y += shiftY
			}
			cont.WrapChildren()

			// Require strictly smaller area and meaningful reduction along the
			// protruding axis, plus zero collision against every external node.
			oldArea := origContBox.Width * origContBox.Height
			newArea := cont.Width * cont.Height
			shrunkAxis := (isoOutsideVert && cont.Height < origContBox.Height*0.86) ||
				(isoOutsideHoriz && cont.Width < origContBox.Width*0.86)
			if !shrunkAxis || newArea >= oldArea*0.99 || containerCollidesExternal(g, cont) {
				valid = false
			}
		}

		if !valid {
			for ch, pt := range origPos {
				*ch.TopLeft = pt
			}
			*cont.TopLeft = origContTL
			cont.Width = origContBox.Width
			cont.Height = origContBox.Height
			continue
		}
		changed = true
	}
	return changed, nil
}

// polishSameContainerHorizontalSlivers aligns a plain rectangular leaf onto a
// same-container peer's exact vertical midpoint when their horizontal edge is
// bent by a small vertical overlap sliver (0 < ovY < 40, |dy| <= 40) that
// prevents a straight horizontal tunnel without violating container or sibling
// clearances.
func polishSameContainerHorizontalSlivers(g *layoutgraph.Graph, guard *limits.WorkGuard) (bool, error) {
	const (
		minGap        = float64(layoutgraph.NodeGap)
		tunnelOverlap = 40.0
		maxShift      = 40.0
	)
	changed := false
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if !isPolishPlainLeaf(g, n) || n.Shape == nil || !n.Shape.IsRectangular() ||
			n.Container == nil || n.Container.TopLeft == nil || n.Container.Shape == nil {
			continue
		}
		// Find a bent horizontal sliver edge to a same-container rectangular peer.
		var targetDY float64
		found := false
		for _, e := range n.Edges {
			if e == nil || e.IsInvisible || e.IsLoop() || len(e.Points) < 3 || e.IsCurve ||
				e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
				continue
			}
			peer := n.Adjacent(e)
			if peer == nil || peer == n || peer.TopLeft == nil || peer.Container != n.Container ||
				peer.IsContainer() || peer.Shape == nil || !peer.Shape.IsRectangular() {
				continue
			}
			// Must be strictly separated horizontally, with a small vertical sliver overlap.
			if !(n.TopLeft.X+n.Width <= peer.TopLeft.X || peer.TopLeft.X+peer.Width <= n.TopLeft.X) {
				continue
			}
			ovY := math.Min(n.TopLeft.Y+n.Height, peer.TopLeft.Y+peer.Height) - math.Max(n.TopLeft.Y, peer.TopLeft.Y)
			if ovY <= 0 || ovY >= tunnelOverlap {
				continue
			}
			dy := math.Round((peer.TopLeft.Y + peer.Height/2) - (n.TopLeft.Y + n.Height/2))
			if dy == 0 || math.Abs(dy) > maxShift {
				continue
			}
			targetDY = dy
			found = true
			break
		}
		if !found {
			continue
		}
		// Never break an existing straight horizontal edge on n.
		breaksStraightH := false
		for _, e := range n.Edges {
			if e == nil || e.IsInvisible || e.IsLoop() || len(e.Points) != 2 || e.IsCurve {
				continue
			}
			if math.Abs(e.Points[0].Y-e.Points[1].Y) <= 0.5 && math.Abs(e.Points[0].X-e.Points[1].X) > 2.0 {
				breaksStraightH = true
				break
			}
		}
		if breaksStraightH {
			continue
		}
		candY0 := n.TopLeft.Y + targetDY
		candY1 := candY0 + n.Height
		inner := n.Container.Shape.GetInnerBox()
		padT, _, padB, _ := g.ContainerInteriorPadding(n.Container)
		if candY0 < inner.TopLeft.Y+padT-0.5 || candY1 > inner.TopLeft.Y+inner.Height-padB+0.5 {
			continue
		}
		clear := true
		for _, dec := range placement.ContainerInsideDecorationBoxes(n.Container) {
			if n.TopLeft.X < dec.TopLeft.X+dec.Width && n.TopLeft.X+n.Width > dec.TopLeft.X &&
				candY0 < dec.TopLeft.Y+dec.Height && candY1 > dec.TopLeft.Y {
				clear = false
				break
			}
		}
		if !clear {
			continue
		}
		nT, nR, nB, nL := n.OuterVisualMargins()
		nx0, ny0 := n.TopLeft.X-nL, candY0-nT
		nx1, ny1 := n.TopLeft.X+n.Width+nR, candY1+nB
		for _, sib := range g.Containers[n.Container] {
			if sib == nil || sib == n || sib.TopLeft == nil || sib.IsInvisible {
				continue
			}
			sT, sR, sB, sL := sib.OuterVisualMargins()
			sx0, sy0 := sib.TopLeft.X-sL, sib.TopLeft.Y-sT
			sx1, sy1 := sib.TopLeft.X+sib.Width+sR, sib.TopLeft.Y+sib.Height+sB
			if nx0-minGap < sx1 && nx1+minGap > sx0 && ny0-minGap < sy1 && ny1+minGap > sy0 {
				clear = false
				break
			}
		}
		if !clear {
			continue
		}
		n.TopLeft.Y = candY0
		changed = true
	}
	return changed, nil
}

func polishProtrudingExternalLeaves(
	g *layoutgraph.Graph,
	measuredByID map[layoutgraph.EntityID]*layoutgraph.Node,
	guard *limits.WorkGuard,
) (bool, error) {
	changed := false
	const minGap = float64(layoutgraph.NodeGap)
	const routeClear = 18.0

	for _, cont := range g.Nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if cont == nil || !cont.IsContainer() || cont.Container != nil || cont.TopLeft == nil ||
			cont.FixedTopLeft != nil || cont.DesiredWidth != nil ||
			cont.Hierarchy != nil || cont.Sequence != nil || cont.Shape == nil ||
			!cont.Shape.IsRectangular() || cont.Shape.AspectRatio1() {
			continue
		}
		children := g.Containers[cont]
		if len(children) < 3 {
			continue
		}
		childSet := make(map[*layoutgraph.Node]bool, len(children))
		for _, ch := range children {
			if ch != nil {
				childSet[ch] = true
			}
		}

		// Find plain children with 0 internal edges and strictly straight vertical external edges.
		for _, n := range children {
			if err := guard.Step(); err != nil {
				return false, err
			}
			if !isPolishPlainLeaf(g, n) {
				continue
			}
			hasInternal := false
			var extPeer *layoutgraph.Node
			allVertBelow, allVertAbove := true, true
			extCount := 0
			for _, e := range n.Edges {
				if e == nil || e.IsInvisible || e.IsLoop() {
					continue
				}
				peer := n.Adjacent(e)
				if peer == nil || peer.TopLeft == nil {
					continue
				}
				if childSet[peer] || peer.IsDescendantOf(cont) {
					hasInternal = true
					break
				}
				if len(e.Points) != 2 || math.Abs(e.Points[0].X-e.Points[1].X) > 1.0 || e.Label != nil {
					allVertBelow, allVertAbove = false, false
					break
				}
				extCount++
				if extPeer == nil {
					extPeer = peer
				} else if extPeer != peer {
					allVertBelow, allVertAbove = false, false
					break
				}
				if peer.TopLeft.Y < cont.TopLeft.Y+cont.Height-1 {
					allVertBelow = false
				}
				if peer.TopLeft.Y+peer.Height > cont.TopLeft.Y+1 {
					allVertAbove = false
				}
			}
			if hasInternal || extCount == 0 || extPeer == nil || (!allVertBelow && !allVertAbove) {
				continue
			}

			// Compute horizontal span of all OTHER children inside cont.
			otherMinX, otherMaxX := math.Inf(1), math.Inf(-1)
			for _, sib := range children {
				if sib == nil || sib == n || sib.TopLeft == nil || sib.IsInvisible {
					continue
				}
				otherMinX = math.Min(otherMinX, sib.TopLeft.X)
				otherMaxX = math.Max(otherMaxX, sib.TopLeft.X+sib.Width)
			}
			if math.IsInf(otherMinX, 0) {
				continue
			}
			protrudesRight := (n.TopLeft.X + n.Width) > otherMaxX+40.0
			protrudesLeft := n.TopLeft.X < otherMinX-40.0
			if !protrudesRight && !protrudesLeft {
				continue
			}

			// Search candidate X inside [otherMinX, otherMaxX - n.Width] keeping
			// horizontal overlap >= 40px with extPeer so the external edge stays straight vertical.
			loX := math.Max(otherMinX, extPeer.TopLeft.X+16-n.Width/2)
			hiX := math.Min(otherMaxX-n.Width, extPeer.TopLeft.X+extPeer.Width-16-n.Width/2)
			if hiX < loX {
				continue
			}

			// Collect non-incident edge segments intersecting n's Y band (or between n and extPeer).
			checkY0 := n.TopLeft.Y - minGap
			checkY1 := n.TopLeft.Y + n.Height + minGap
			if allVertBelow {
				checkY1 = math.Max(checkY1, extPeer.TopLeft.Y)
			} else {
				checkY0 = math.Min(checkY0, extPeer.TopLeft.Y+extPeer.Height)
			}

			isClearAt := func(candX float64) bool {
				cx0, cx1 := candX, candX+n.Width
				cy0, cy1 := n.TopLeft.Y, n.TopLeft.Y+n.Height
				for _, sib := range children {
					if sib == nil || sib == n || sib.TopLeft == nil || sib.IsInvisible {
						continue
					}
					sT, sR, sB, sL := sib.OuterVisualMargins()
					sx0, sy0 := sib.TopLeft.X-sL, sib.TopLeft.Y-sT
					sx1, sy1 := sib.TopLeft.X+sib.Width+sR, sib.TopLeft.Y+sib.Height+sB
					if cx0-minGap < sx1 && cx1+minGap > sx0 && cy0-minGap < sy1 && cy1+minGap > sy0 {
						return false
					}
				}
				// Ensure candX does not overlap any existing non-incident edge segment
				// crossing n's body or vertical shaft to extPeer.
				for _, e := range g.Edges {
					if e == nil || e.IsInvisible || e.From == n || e.To == n {
						continue
					}
					for i := 1; i < len(e.Points); i++ {
						a, b := e.Points[i-1], e.Points[i]
						ex0, ex1 := math.Min(a.X, b.X), math.Max(a.X, b.X)
						ey0, ey1 := math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
						// Check direct body overlap with segment.
						if cx0-routeClear < ex1 && cx1+routeClear > ex0 && cy0-routeClear < ey1 && cy1+routeClear > ey0 {
							return false
						}
						// Check vertical shaft at center of n toward extPeer.
						midX := (cx0 + cx1) / 2
						if midX-routeClear < ex1 && midX+routeClear > ex0 && checkY0 < ey1 && checkY1 > ey0 {
							return false
						}
					}
				}
				return true
			}

			// Candidate X values: prefer staying close to n's original side while
			// fitting strictly inside [loX, hiX].
			var cands []float64
			if protrudesRight {
				for x := math.Floor(hiX); x >= loX; x -= 12 {
					cands = append(cands, x)
				}
				if len(cands) == 0 || cands[len(cands)-1] > loX {
					cands = append(cands, math.Round(loX))
				}
			} else {
				for x := math.Ceil(loX); x <= hiX; x += 12 {
					cands = append(cands, x)
				}
				if len(cands) == 0 || cands[len(cands)-1] < hiX {
					cands = append(cands, math.Round(hiX))
				}
			}
			chosenX := math.NaN()
			for _, cx := range cands {
				if cx < loX-0.5 || cx > hiX+0.5 {
					continue
				}
				if isClearAt(cx) {
					chosenX = cx
					break
				}
			}
			if math.IsNaN(chosenX) {
				continue
			}

			origX := n.TopLeft.X
			origContTL := *cont.TopLeft
			origContBox := cont.Box
			origContBox.TopLeft = &origContTL
			n.TopLeft.X = chosenX
			cont.WrapChildren()
			if cont.Width >= origContBox.Width-30.0 || containerCollidesExternal(g, cont) {
				n.TopLeft.X = origX
				*cont.TopLeft = origContTL
				cont.Width = origContBox.Width
				cont.Height = origContBox.Height
				continue
			}

			// If extPeer was bus-stretched solely to reach n's old protruding side,
			// trim extPeer's overhanging tail back cleanly without dropping below its natural width.
			if origExt := measuredByID[extPeer.ID]; origExt != nil && !extPeer.IsContainer() &&
				extPeer.FixedTopLeft == nil && extPeer.DesiredWidth == nil && !extPeer.RigidSize && !origExt.RigidSize &&
				extPeer.Shape != nil && extPeer.Shape.IsRectangular() && !extPeer.Shape.AspectRatio1() &&
				extPeer.Width > origExt.Width+20 {
				minNeedX, maxNeedX := math.Inf(1), math.Inf(-1)
				for _, e := range extPeer.Edges {
					if e == nil || e.IsInvisible || e.IsLoop() || len(e.Points) < 2 {
						continue
					}
					peer := extPeer.Adjacent(e)
					if peer == n {
						mid := n.TopLeft.X + n.Width/2
						minNeedX = math.Min(minNeedX, mid)
						maxNeedX = math.Max(maxNeedX, mid)
					} else {
						pt := e.Points[0]
						if e.From == extPeer {
							pt = e.Points[len(e.Points)-1]
						}
						minNeedX = math.Min(minNeedX, pt.X)
						maxNeedX = math.Max(maxNeedX, pt.X)
					}
				}
				if !math.IsInf(minNeedX, 0) {
					const pad = 28.0
					newL := math.Max(extPeer.TopLeft.X, minNeedX-pad)
					newR := math.Min(extPeer.TopLeft.X+extPeer.Width, maxNeedX+pad)
					if newR-newL < origExt.Width {
						mid := (newL + newR) / 2
						newL = mid - origExt.Width/2
						newR = mid + origExt.Width/2
					}
					if newR-newL < extPeer.Width-16 && newL >= extPeer.TopLeft.X-1 && newR <= extPeer.TopLeft.X+extPeer.Width+1 {
						extPeer.TopLeft.X = math.Round(newL)
						extPeer.Width = math.Round(newR - newL)
					}
				}
			}

			changed = true
			break // re-evaluate one container tuck cleanly per pass
		}
	}
	return changed, nil
}

func polishBaselineMicroAlignment(g *layoutgraph.Graph, guard *limits.WorkGuard) (bool, error) {
	changed := false
	const minGap = float64(layoutgraph.NodeGap)

	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if !isPolishPlainLeaf(g, n) || n.Shape == nil || !n.Shape.IsRectangular() ||
			n.Container == nil || n.Container.TopLeft == nil || n.Container.Shape == nil {
			continue
		}
		var targetDY float64
		found := false
		alreadyAlignedH := false
		allStraight := true
		var horizEdges, vertEdges []*layoutgraph.Edge
		for _, e := range n.Edges {
			if e == nil || e.IsInvisible || e.IsLoop() {
				continue
			}
			if len(e.Points) != 2 || e.IsCurve || e.Label != nil || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
				allStraight = false
				break
			}
			peer := n.Adjacent(e)
			if peer == nil || peer.TopLeft == nil {
				allStraight = false
				break
			}
			if math.Abs(e.Points[0].Y-e.Points[1].Y) <= 0.5 && math.Abs(e.Points[0].X-e.Points[1].X) > 2.0 {
				horizEdges = append(horizEdges, e)
				if peer.Container == n.Container {
					dy := (peer.TopLeft.Y + peer.Height/2) - (n.TopLeft.Y + n.Height/2)
					if math.Abs(dy) < 2.0 {
						alreadyAlignedH = true
					} else if math.Abs(dy) <= 28.0 && !found {
						targetDY = math.Round(dy)
						found = true
					}
				}
			} else if math.Abs(e.Points[0].X-e.Points[1].X) <= 0.5 && math.Abs(e.Points[0].Y-e.Points[1].Y) > 2.0 {
				vertEdges = append(vertEdges, e)
			} else {
				allStraight = false
				break
			}
		}
		if !allStraight || !found || alreadyAlignedH || targetDY == 0 || len(horizEdges) != 1 {
			continue
		}
		hEdge := horizEdges[0]
		hPeer := n.Adjacent(hEdge)
		if hPeer == nil || hPeer.TopLeft == nil || hPeer.Shape == nil || !hPeer.Shape.IsRectangular() {
			continue
		}
		newHY := math.Round(hPeer.TopLeft.Y + hPeer.Height/2)
		if newHY < hPeer.TopLeft.Y+10 || newHY > hPeer.TopLeft.Y+hPeer.Height-10 {
			continue
		}

		candY0 := n.TopLeft.Y + targetDY
		candY1 := candY0 + n.Height
		inner := n.Container.Shape.GetInnerBox()
		padT, _, padB, _ := g.ContainerInteriorPadding(n.Container)
		if candY0 < inner.TopLeft.Y+padT-0.5 || candY1 > inner.TopLeft.Y+inner.Height-padB+0.5 {
			continue
		}
		clear := true
		for _, dec := range placement.ContainerInsideDecorationBoxes(n.Container) {
			if n.TopLeft.X < dec.TopLeft.X+dec.Width && n.TopLeft.X+n.Width > dec.TopLeft.X &&
				candY0 < dec.TopLeft.Y+dec.Height && candY1 > dec.TopLeft.Y {
				clear = false
				break
			}
		}
		if !clear {
			continue
		}
		hMinX := math.Min(hEdge.Points[0].X, hEdge.Points[1].X)
		hMaxX := math.Max(hEdge.Points[0].X, hEdge.Points[1].X)
		for _, sib := range g.Containers[n.Container] {
			if sib == nil || sib == n || sib.TopLeft == nil || sib.IsInvisible {
				continue
			}
			sT, sR, sB, sL := sib.OuterVisualMargins()
			sx0, sy0 := sib.TopLeft.X-sL, sib.TopLeft.Y-sT
			sx1, sy1 := sib.TopLeft.X+sib.Width+sR, sib.TopLeft.Y+sib.Height+sB
			if n.TopLeft.X-minGap < sx1 && n.TopLeft.X+n.Width+minGap > sx0 && candY0-minGap < sy1 && candY1+minGap > sy0 {
				clear = false
				break
			}
			if sib != hPeer && hMinX < sx1 && hMaxX > sx0 && newHY-10 < sy1 && newHY+10 > sy0 {
				clear = false
				break
			}
		}
		if clear {
			for _, e := range vertEdges {
				peer := n.Adjacent(e)
				if peer == nil || peer.TopLeft == nil {
					clear = false
					break
				}
				if peer.TopLeft.Y+peer.Height <= n.TopLeft.Y+1 && candY0 < peer.TopLeft.Y+peer.Height+minGap {
					clear = false
					break
				}
				if peer.TopLeft.Y >= n.TopLeft.Y+n.Height-1 && candY1 > peer.TopLeft.Y-minGap {
					clear = false
					break
				}
			}
		}
		if clear {
			for _, e := range g.Edges {
				if e == nil || e.IsInvisible || e.From == n || e.To == n {
					continue
				}
				for i := 1; i < len(e.Points); i++ {
					a, b := e.Points[i-1], e.Points[i]
					ex0, ex1 := math.Min(a.X, b.X), math.Max(a.X, b.X)
					ey0, ey1 := math.Min(a.Y, b.Y), math.Max(a.Y, b.Y)
					if n.TopLeft.X-12 < ex1 && n.TopLeft.X+n.Width+12 > ex0 && candY0-12 < ey1 && candY1+12 > ey0 {
						clear = false
						break
					}
					if hMinX < ex1 && hMaxX > ex0 && newHY-10 < ey1 && newHY+10 > ey0 {
						clear = false
						break
					}
				}
				if !clear {
					break
				}
			}
		}
		if !clear {
			continue
		}
		n.TopLeft.Y = candY0
		hEdge.Points[0].Y = newHY
		hEdge.Points[1].Y = newHY
		for _, e := range vertEdges {
			if e.From == n {
				e.Points[0].Y += targetDY
			} else {
				e.Points[1].Y += targetDY
			}
		}
		changed = true
	}
	return changed, nil
}

func containerCollidesExternal(g *layoutgraph.Graph, cont *layoutgraph.Node) bool {
	const minGap = float64(layoutgraph.NodeGap)
	cT, cR, cB, cL := cont.OuterVisualMargins()
	cx0, cy0 := cont.TopLeft.X-cL, cont.TopLeft.Y-cT
	cx1, cy1 := cont.TopLeft.X+cont.Width+cR, cont.TopLeft.Y+cont.Height+cB
	for _, other := range g.Nodes {
		if other == nil || other == cont || other.TopLeft == nil || other.IsInvisible ||
			other.IsDescendantOf(cont) || cont.IsDescendantOf(other) {
			continue
		}
		oT, oR, oB, oL := other.OuterVisualMargins()
		ox0, oy0 := other.TopLeft.X-oL, other.TopLeft.Y-oT
		ox1, oy1 := other.TopLeft.X+other.Width+oR, other.TopLeft.Y+other.Height+oB
		if cx0-minGap < ox1 && cx1+minGap > ox0 && cy0-minGap < oy1 && cy1+minGap > oy0 {
			return true
		}
	}
	return false
}
