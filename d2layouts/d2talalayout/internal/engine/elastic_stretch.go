package engine

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

// ElasticNodeExpansion specifies directional or symmetric growth targets for a
// single stretchable leaf node during in-place elastic stretching.
type ElasticNodeExpansion struct {
	ExtendLeft   float64
	ExtendRight  float64
	ExtendTop    float64
	ExtendBottom float64
	// MaxWidth and MaxHeight optionally raise ElasticStretchBounds for
	// structural bus-bar leaves (e.g. a shared memory/bus node catching >=3
	// same-side parallel drops) while preserving all collision checks.
	MaxWidth  float64
	MaxHeight float64
}

// cloneForElastic deep-clones incumbent while preserving caller-fixed label and
// icon positions, self-loop offsets and corner modes, and derived node spacing.
func cloneForElastic(ctx context.Context, incumbent *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	g, err := cloneGraphForPlacement(ctx, incumbent)
	if err != nil {
		return nil, err
	}
	needsLoopOffsets := false
	for _, e := range g.Edges {
		if e != nil && !e.IsInvisible && e.IsLoop() && e.From != nil && len(e.From.LoopOffsets) == 0 {
			needsLoopOffsets = true
			break
		}
	}
	if needsLoopOffsets {
		loops.ComputeOffsets(g)
	}
	g.ComputeNodeSpacing()
	return g, nil
}

// StretchElasticCandidate clones an already-placed and routed layout, applies
// collision-checked elastic node expansions in place (including 1D
// container-local sibling shifts when tightly packed siblings block growth and
// external clearance permits), keeps natural font sizes, refits touched
// containers bottom-up, and performs a clean reroute and relabel pass.
func StretchElasticCandidate(
	ctx context.Context,
	incumbent *layoutgraph.Graph,
	measured *layoutgraph.Graph,
	expansions map[layoutgraph.EntityID]ElasticNodeExpansion,
	directedMode bool,
) (*layoutgraph.Graph, error) {
	if incumbent == nil || measured == nil || len(expansions) == 0 {
		return incumbent, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "StretchElasticCandidate")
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

	const minGap = layoutgraph.NodeGap
	changed := false
	touchedContainers := make(map[*layoutgraph.Node]bool)

	canGrowContainer := func(c *layoutgraph.Node, dir geo.Orientation) bool {
		if c == nil || c.TopLeft == nil || c.Container != nil || c.FixedTopLeft != nil ||
			c.Shape == nil || !c.Shape.IsRectangular() || c.Shape.AspectRatio1() {
			return false
		}
		if (dir == geo.Left || dir == geo.Right) && c.DesiredWidth != nil {
			return false
		}
		if (dir == geo.Top || dir == geo.Bottom) && c.DesiredHeight != nil {
			return false
		}
		for _, child := range g.Containers[c] {
			if child != nil && child.FixedTopLeft != nil {
				return false
			}
		}
		return true
	}

	type contDir struct {
		c   *layoutgraph.Node
		dir geo.Orientation
	}
	outwardBudget := make(map[contDir]float64)
	getOutwardBudget := func(c *layoutgraph.Node, dir geo.Orientation) (float64, error) {
		if !canGrowContainer(c, dir) {
			return 0, nil
		}
		key := contDir{c: c, dir: dir}
		if rem, ok := outwardBudget[key]; ok {
			return rem, nil
		}
		cx0, cy0 := c.TopLeft.X, c.TopLeft.Y
		cx1, cy1 := cx0+c.Width, cy0+c.Height
		cT, cR, cB, cL := c.OuterVisualMargins()
		vx0, vy0 := cx0-cL, cy0-cT
		vx1, vy1 := cx1+cR, cy1+cB
		room := 96.0
		for _, other := range g.Nodes {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if other == nil || other == c || other.TopLeft == nil || other.IsInvisible ||
				other.IsDescendantOf(c) || c.IsDescendantOf(other) {
				continue
			}
			oT, oR, oB, oL := other.OuterVisualMargins()
			ox0, oy0 := other.TopLeft.X-oL, other.TopLeft.Y-oT
			ox1, oy1 := other.TopLeft.X+other.Width+oR, other.TopLeft.Y+other.Height+oB
			switch dir {
			case geo.Bottom:
				if vx1+minGap > ox0 && vx0-minGap < ox1 && oy0 >= vy1 {
					room = math.Min(room, math.Max(0, oy0-vy1-minGap))
				}
			case geo.Top:
				if vx1+minGap > ox0 && vx0-minGap < ox1 && oy1 <= vy0 {
					room = math.Min(room, math.Max(0, vy0-oy1-minGap))
				}
			case geo.Right:
				if vy1+minGap > oy0 && vy0-minGap < oy1 && ox0 >= vx1 {
					room = math.Min(room, math.Max(0, ox0-vx1-minGap))
				}
			case geo.Left:
				if vy1+minGap > oy0 && vy0-minGap < oy1 && ox1 <= vx0 {
					room = math.Min(room, math.Max(0, vx0-ox1-minGap))
				}
			}
		}
		room = math.Max(0, math.Floor(room))
		outwardBudget[key] = room
		return room, nil
	}

	type nodePair struct{ a, b *layoutgraph.Node }
	edgeLabelDim := make(map[nodePair][2]float64)
	for _, e := range g.Edges {
		if e == nil || e.IsInvisible || e.IsLoop() || e.Label == nil || (e.Label.Width == 0 && e.Label.Height == 0) {
			continue
		}
		if e.From == nil || e.To == nil {
			continue
		}
		for _, p := range []nodePair{{e.From, e.To}, {e.To, e.From}} {
			cur := edgeLabelDim[p]
			cur[0] = math.Max(cur[0], e.Label.Width+20)
			cur[1] = math.Max(cur[1], e.Label.Height+20)
			edgeLabelDim[p] = cur
		}
	}

	isPushableSibling := func(sib *layoutgraph.Node) bool {
		return sib != nil && sib.TopLeft != nil && sib.FixedTopLeft == nil && !sib.IsContainer() &&
			sib.Hierarchy == nil && sib.Sequence == nil &&
			(g.NodeToTree == nil || g.NodeToTree[sib] == nil) && !g.IsTreeSentinel(sib)
	}

	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		exp, ok := expansions[n.ID]
		if !ok || n.TopLeft == nil || !placement.IsElasticStretchable(n) || n.Hierarchy != nil {
			continue
		}
		if (g.NodeToTree != nil && g.NodeToTree[n] != nil) || g.IsTreeSentinel(n) {
			continue
		}
		orig := measuredByID[n.ID]
		if orig == nil {
			continue
		}
		maxW, maxH := placement.ElasticStretchBounds(orig.Width, orig.Height)
		if exp.MaxWidth > maxW {
			maxW = exp.MaxWidth
		}
		if exp.MaxHeight > maxH {
			maxH = exp.MaxHeight
		}
		x0, y0 := n.TopLeft.X, n.TopLeft.Y
		x1, y1 := x0+n.Width, y0+n.Height
		nT, nR, nB, nL := n.OuterVisualMargins()
		vx0, vy0 := x0-nL, y0-nT
		vx1, vy1 := x1+nR, y1+nB

		roomL, roomR := math.Max(0, maxW-n.Width), math.Max(0, maxW-n.Width)
		roomT, roomB := math.Max(0, maxH-n.Height), math.Max(0, maxH-n.Height)
		if n.DesiredWidth != nil {
			roomL, roomR = 0, 0
		}
		if n.DesiredHeight != nil {
			roomT, roomB = 0, 0
		}
		loopL := n.LoopOffsets != nil && n.LoopOffsets[geo.Left] > 0
		loopR := n.LoopOffsets != nil && n.LoopOffsets[geo.Right] > 0
		loopT := n.LoopOffsets != nil && n.LoopOffsets[geo.Top] > 0
		loopB := n.LoopOffsets != nil && n.LoopOffsets[geo.Bottom] > 0
		if loopL {
			roomL = 0
		}
		if loopR {
			roomR = 0
		}
		if loopT {
			roomT = 0
		}
		if loopB {
			roomB = 0
		}

		// Bound expansion inside n.Container by interior slack plus any remaining
		// safe outward container growth budget.
		intL, intR, intT, intB := roomL, roomR, roomT, roomB
		var budL, budR, budT, budB float64
		if n.Container != nil && n.Container.TopLeft != nil && n.Container.Shape != nil {
			inner := n.Container.Shape.GetInnerBox()
			padT, padR, padB, padL := g.ContainerInteriorPadding(n.Container)
			intL = math.Max(0, vx0-(inner.TopLeft.X+padL))
			intR = math.Max(0, (inner.TopLeft.X+inner.Width-padR)-vx1)
			intT = math.Max(0, vy0-(inner.TopLeft.Y+padT))
			intB = math.Max(0, (inner.TopLeft.Y+inner.Height-padB)-vy1)
			for _, dec := range placement.ContainerInsideDecorationBoxes(n.Container) {
				placement.ClampRoomsAgainstBox(vx0, vy0, vx1, vy1, dec, 0, 0, &intL, &intR, &intT, &intB)
			}
			if budL, err = getOutwardBudget(n.Container, geo.Left); err != nil {
				return nil, err
			}
			if budR, err = getOutwardBudget(n.Container, geo.Right); err != nil {
				return nil, err
			}
			if budT, err = getOutwardBudget(n.Container, geo.Top); err != nil {
				return nil, err
			}
			if budB, err = getOutwardBudget(n.Container, geo.Bottom); err != nil {
				return nil, err
			}
			roomL = math.Min(roomL, intL+budL)
			roomR = math.Min(roomR, intR+budR)
			roomT = math.Min(roomT, intT+budT)
			roomB = math.Min(roomB, intB+budB)
		}

		for _, other := range g.Nodes {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if other == nil || other == n || other.TopLeft == nil || other.IsInvisible ||
				n.IsDescendantOf(other) || other.IsDescendantOf(n) {
				continue
			}
			oT, oR, oB, oL := other.OuterVisualMargins()
			obs := geo.NewBox(
				geo.NewPoint(other.TopLeft.X-oL, other.TopLeft.Y-oT),
				other.Width+oL+oR,
				other.Height+oT+oB,
			)
			gapX, gapY := float64(minGap), float64(minGap)
			if ld, has := edgeLabelDim[nodePair{n, other}]; has {
				gapX = math.Max(gapX, ld[0])
				gapY = math.Max(gapY, ld[1])
			}
			placement.ClampRoomsAgainstBox(vx0, vy0, vx1, vy1, obs, gapX, gapY, &roomL, &roomR, &roomT, &roomB)
		}

		initRoomL, initRoomR, initRoomT, initRoomB := roomL, roomR, roomT, roomB

		// Plan tentative 1D container-local sibling pushes without mutating positions yet.
		// Shifts are trimmed later to the exact excess growth actually consumed.
		var belowSibs, aboveSibs, rightSibs, leftSibs []*layoutgraph.Node
		var availPushB, availPushT, availPushR, availPushL float64

		reqH := math.Min(exp.ExtendTop+exp.ExtendBottom, math.Max(0, maxH-n.Height))
		if n.Container != nil && reqH > roomT+roomB+2 && n.DesiredHeight == nil {
			if !loopB && budB >= 4 {
				canPush, hasBlocker := true, false
				for _, sib := range g.Containers[n.Container] {
					if sib == nil || sib == n || sib.TopLeft == nil {
						continue
					}
					if sib.TopLeft.Y >= y1-1 {
						if !isPushableSibling(sib) {
							canPush = false
							break
						}
						_, sR, _, sL := sib.OuterVisualMargins()
						if sib.TopLeft.X+sib.Width+sR+minGap > vx0 && sib.TopLeft.X-sL-minGap < vx1 {
							hasBlocker = true
						}
						belowSibs = append(belowSibs, sib)
					}
				}
				if canPush && hasBlocker {
					availPushB = math.Min(math.Ceil(reqH-(roomT+roomB)), budB)
					roomB += availPushB
				} else {
					belowSibs = nil
				}
			}
			if !loopT && reqH > roomT+roomB+2 && budT >= 4 {
				canPush, hasBlocker := true, false
				for _, sib := range g.Containers[n.Container] {
					if sib == nil || sib == n || sib.TopLeft == nil {
						continue
					}
					if sib.TopLeft.Y+sib.Height <= y0+1 {
						if !isPushableSibling(sib) {
							canPush = false
							break
						}
						_, sR, _, sL := sib.OuterVisualMargins()
						if sib.TopLeft.X+sib.Width+sR+minGap > vx0 && sib.TopLeft.X-sL-minGap < vx1 {
							hasBlocker = true
						}
						aboveSibs = append(aboveSibs, sib)
					}
				}
				if canPush && hasBlocker {
					availPushT = math.Min(math.Ceil(reqH-(roomT+roomB)), budT)
					roomT += availPushT
				} else {
					aboveSibs = nil
				}
			}
		}

		reqW := math.Min(exp.ExtendLeft+exp.ExtendRight, math.Max(0, maxW-n.Width))
		if n.Container != nil && reqW > roomL+roomR+2 && n.DesiredWidth == nil {
			if !loopR && budR >= 4 {
				canPush, hasBlocker := true, false
				for _, sib := range g.Containers[n.Container] {
					if sib == nil || sib == n || sib.TopLeft == nil {
						continue
					}
					if sib.TopLeft.X >= x1-1 {
						if !isPushableSibling(sib) {
							canPush = false
							break
						}
						sT, _, sB, _ := sib.OuterVisualMargins()
						if sib.TopLeft.Y+sib.Height+sB+minGap > vy0 && sib.TopLeft.Y-sT-minGap < vy1 {
							hasBlocker = true
						}
						rightSibs = append(rightSibs, sib)
					}
				}
				if canPush && hasBlocker {
					availPushR = math.Min(math.Ceil(reqW-(roomL+roomR)), budR)
					roomR += availPushR
				} else {
					rightSibs = nil
				}
			}
			if !loopL && reqW > roomL+roomR+2 && budL >= 4 {
				canPush, hasBlocker := true, false
				for _, sib := range g.Containers[n.Container] {
					if sib == nil || sib == n || sib.TopLeft == nil {
						continue
					}
					if sib.TopLeft.X+sib.Width <= x0+1 {
						if !isPushableSibling(sib) {
							canPush = false
							break
						}
						sT, _, sB, _ := sib.OuterVisualMargins()
						if sib.TopLeft.Y+sib.Height+sB+minGap > vy0 && sib.TopLeft.Y-sT-minGap < vy1 {
							hasBlocker = true
						}
						leftSibs = append(leftSibs, sib)
					}
				}
				if canPush && hasBlocker {
					availPushL = math.Min(math.Ceil(reqW-(roomL+roomR)), budL)
					roomL += availPushL
				} else {
					leftSibs = nil
				}
			}
		}

		// Allocate requested growth, spilling to the opposite side if one side is blocked.
		el := math.Min(exp.ExtendLeft, math.Max(0, roomL))
		er := math.Min(exp.ExtendRight, math.Max(0, roomR))
		if rem := (exp.ExtendLeft + exp.ExtendRight) - (el + er); rem > 0 {
			addR := math.Min(rem, math.Max(0, roomR-er))
			er += addR
			rem -= addR
			addL := math.Min(rem, math.Max(0, roomL-el))
			el += addL
		}
		if el+er > 0 && n.Width+el+er > maxW {
			avail := math.Max(0, maxW-n.Width)
			s := avail / (el + er)
			el, er = math.Floor(el*s), math.Floor(er*s)
		}

		et := math.Min(exp.ExtendTop, math.Max(0, roomT))
		eb := math.Min(exp.ExtendBottom, math.Max(0, roomB))
		if rem := (exp.ExtendTop + exp.ExtendBottom) - (et + eb); rem > 0 {
			addB := math.Min(rem, math.Max(0, roomB-eb))
			eb += addB
			rem -= addB
			addT := math.Min(rem, math.Max(0, roomT-et))
			et += addT
		}
		if et+eb > 0 && n.Height+et+eb > maxH {
			avail := math.Max(0, maxH-n.Height)
			s := avail / (et + eb)
			et, eb = math.Floor(et*s), math.Floor(eb*s)
		}

		if n.ShapeType() == shape.OVAL_TYPE && orig.Width >= orig.Height && n.Height+et+eb > n.Width+el+er {
			avail := (n.Width + el + er) - n.Height
			if avail <= 0 {
				et, eb = 0, 0
			} else if et+eb > avail {
				s := avail / (et + eb)
				et, eb = math.Floor(et*s), math.Floor(eb*s)
			}
		}

		el, er, et, eb = math.Round(el), math.Round(er), math.Round(et), math.Round(eb)
		if el+er < 1 && et+eb < 1 {
			continue
		}

		// Apply only the exact sibling shift consumed beyond initial free room.
		type sibShift struct {
			node   *layoutgraph.Node
			dx, dy float64
		}
		var shifts []sibShift
		applyShifts := func(sibs []*layoutgraph.Node, dx, dy float64) {
			if dx == 0 && dy == 0 {
				return
			}
			for _, sib := range sibs {
				sib.TopLeft.X += dx
				sib.TopLeft.Y += dy
				shifts = append(shifts, sibShift{node: sib, dx: dx, dy: dy})
			}
		}
		usedPushB := math.Min(availPushB, math.Max(0, eb-initRoomB))
		usedPushT := math.Min(availPushT, math.Max(0, et-initRoomT))
		usedPushR := math.Min(availPushR, math.Max(0, er-initRoomR))
		usedPushL := math.Min(availPushL, math.Max(0, el-initRoomL))
		applyShifts(belowSibs, 0, usedPushB)
		applyShifts(aboveSibs, 0, -usedPushT)
		applyShifts(rightSibs, usedPushR, 0)
		applyShifts(leftSibs, -usedPushL, 0)

		rollbackShifts := func() {
			for i := len(shifts) - 1; i >= 0; i-- {
				shifts[i].node.TopLeft.X -= shifts[i].dx
				shifts[i].node.TopLeft.Y -= shifts[i].dy
			}
		}

		candBox := geo.NewBox(
			geo.NewPoint(x0-el, y0-et),
			n.Width+el+er,
			n.Height+et+eb,
		)
		cvx0, cvy0 := candBox.TopLeft.X-nL, candBox.TopLeft.Y-nT
		cvx1, cvy1 := candBox.TopLeft.X+candBox.Width+nR, candBox.TopLeft.Y+candBox.Height+nB

		// Full 2D visual-margin + labeled-edge + container-decoration clearance check
		// for candBox and any shifted siblings.
		clear := true
		if n.Container != nil && (!canGrowContainer(n.Container, geo.Top) || !canGrowContainer(n.Container, geo.Left)) {
			for _, dec := range placement.ContainerInsideDecorationBoxes(n.Container) {
				if cvx0 < dec.TopLeft.X+dec.Width && cvx1 > dec.TopLeft.X &&
					cvy0 < dec.TopLeft.Y+dec.Height && cvy1 > dec.TopLeft.Y {
					clear = false
					break
				}
			}
		}
		for _, other := range g.Nodes {
			if !clear {
				break
			}
			if err := guard.Step(); err != nil {
				rollbackShifts()
				return nil, err
			}
			if other == nil || other == n || other.TopLeft == nil || other.IsInvisible ||
				n.IsDescendantOf(other) || other.IsDescendantOf(n) {
				continue
			}
			oT, oR, oB, oL := other.OuterVisualMargins()
			ox0, oy0 := other.TopLeft.X-oL, other.TopLeft.Y-oT
			ox1, oy1 := other.TopLeft.X+other.Width+oR, other.TopLeft.Y+other.Height+oB
			gapX, gapY := float64(minGap), float64(minGap)
			if ld, has := edgeLabelDim[nodePair{n, other}]; has {
				gapX = math.Max(gapX, ld[0])
				gapY = math.Max(gapY, ld[1])
			}
			if cvx0-gapX < ox1 && cvx1+gapX > ox0 && cvy0-gapY < oy1 && cvy1+gapY > oy0 {
				clear = false
				break
			}
		}
		if clear && len(shifts) > 0 {
			for _, sh := range shifts {
				s := sh.node
				sT, sR, sB, sL := s.OuterVisualMargins()
				sx0, sy0 := s.TopLeft.X-sL, s.TopLeft.Y-sT
				sx1, sy1 := s.TopLeft.X+s.Width+sR, s.TopLeft.Y+s.Height+sB
				for _, other := range g.Nodes {
					if err := guard.Step(); err != nil {
						rollbackShifts()
						return nil, err
					}
					if other == nil || other == s || other == n || other.TopLeft == nil || other.IsInvisible ||
						s.IsDescendantOf(other) || other.IsDescendantOf(s) {
						continue
					}
					oT, oR, oB, oL := other.OuterVisualMargins()
					ox0, oy0 := other.TopLeft.X-oL, other.TopLeft.Y-oT
					ox1, oy1 := other.TopLeft.X+other.Width+oR, other.TopLeft.Y+other.Height+oB
					gapX, gapY := float64(minGap), float64(minGap)
					if ld, has := edgeLabelDim[nodePair{s, other}]; has {
						gapX = math.Max(gapX, ld[0])
						gapY = math.Max(gapY, ld[1])
					}
					if sx0-gapX < ox1 && sx1+gapX > ox0 && sy0-gapY < oy1 && sy1+gapY > oy0 {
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
			rollbackShifts()
			continue
		}

		n.TopLeft = candBox.TopLeft
		n.Width = candBox.Width
		n.Height = candBox.Height
		// Preserve natural font size: elastic stretch adds routing surface area, not giant text.
		if n.FontSize != nil && orig.FontSize != nil {
			*n.FontSize = *orig.FontSize
			if n.Label != nil && orig.Label != nil {
				n.Label.Width = orig.Label.Width
				n.Label.Height = orig.Label.Height
				n.UpdateSpacing()
			}
		}
		changed = true

		if n.Container != nil {
			outL := math.Max(usedPushL, math.Max(0, el-intL))
			outR := math.Max(usedPushR, math.Max(0, er-intR))
			outT := math.Max(usedPushT, math.Max(0, et-intT))
			outB := math.Max(usedPushB, math.Max(0, eb-intB))
			if outL > 0 {
				outwardBudget[contDir{n.Container, geo.Left}] = math.Max(0, budL-outL)
			}
			if outR > 0 {
				outwardBudget[contDir{n.Container, geo.Right}] = math.Max(0, budR-outR)
			}
			if outT > 0 {
				outwardBudget[contDir{n.Container, geo.Top}] = math.Max(0, budT-outT)
			}
			if outB > 0 {
				outwardBudget[contDir{n.Container, geo.Bottom}] = math.Max(0, budB-outB)
			}
			if outL > 0 || outR > 0 || outT > 0 || outB > 0 {
				for anc := n.Container; anc != nil; anc = anc.Container {
					if anc.FixedTopLeft == nil {
						touchedContainers[anc] = true
					}
				}
			}
		}
	}
	if !changed {
		if err := guard.Finish(); err != nil {
			return nil, err
		}
		return incumbent, nil
	}

	if len(touchedContainers) > 0 {
		containers, err := g.ContainerRDFSOrder(nil, guard)
		if err != nil {
			return nil, err
		}
		for _, c := range containers {
			if c != nil && c.IsContainer() && touchedContainers[c] && c.FixedTopLeft == nil {
				c.WrapChildren()
			}
		}
		// Guard against 2D corner collisions or multi-side WrapChildren expansion
		// encroaching within NodeGap of external nodes.
		for _, c := range containers {
			if c == nil || !touchedContainers[c] || c.TopLeft == nil {
				continue
			}
			cT, cR, cB, cL := c.OuterVisualMargins()
			cx0, cy0 := c.TopLeft.X-cL, c.TopLeft.Y-cT
			cx1, cy1 := c.TopLeft.X+c.Width+cR, c.TopLeft.Y+c.Height+cB
			for _, other := range g.Nodes {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				if other == nil || other == c || other.TopLeft == nil || other.IsInvisible ||
					other.IsDescendantOf(c) || c.IsDescendantOf(other) {
					continue
				}
				oT, oR, oB, oL := other.OuterVisualMargins()
				ox0, oy0 := other.TopLeft.X-oL, other.TopLeft.Y-oT
				ox1, oy1 := other.TopLeft.X+other.Width+oR, other.TopLeft.Y+other.Height+oB
				if cx0-minGap < ox1 && cx1+minGap > ox0 && cy0-minGap < oy1 && cy1+minGap > oy0 {
					if err := guard.Finish(); err != nil {
						return nil, err
					}
					return incumbent, nil
				}
			}
		}
	}

	if err := rerouteElasticGraph(ctx, g, directedMode); err != nil {
		return nil, err
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return g, nil
}

// CorridorStretchCandidate clones an already-placed layout, applies label-safe
// corridor-only elastic stretching (never shifting siblings or invading
// container label/icon padding), and performs a clean reroute and relabel pass.
func CorridorStretchCandidate(
	ctx context.Context,
	incumbent *layoutgraph.Graph,
	measured *layoutgraph.Graph,
	directedMode bool,
) (*layoutgraph.Graph, error) {
	if incumbent == nil {
		return incumbent, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "CorridorStretchCandidate")
	if err != nil {
		return nil, err
	}
	g, err := cloneForElastic(ctx, incumbent)
	if err != nil {
		return nil, err
	}
	if !placement.ElasticStretchCorridors(g, measured) {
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

// MultiPortRerouteCandidate clones an already-placed layout without stretching
// any nodes and reroutes it (typically with routing.WithElasticMultiPorts(ctx))
// to test whether additional OVG ports alone resolve routing stress.
func MultiPortRerouteCandidate(
	ctx context.Context,
	incumbent *layoutgraph.Graph,
	directedMode bool,
) (*layoutgraph.Graph, error) {
	if incumbent == nil {
		return incumbent, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "MultiPortRerouteCandidate")
	if err != nil {
		return nil, err
	}
	g, err := cloneForElastic(ctx, incumbent)
	if err != nil {
		return nil, err
	}
	if err := rerouteElasticGraph(ctx, g, directedMode); err != nil {
		return nil, err
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return g, nil
}

func rerouteElasticGraph(ctx context.Context, g *layoutgraph.Graph, directedMode bool) error {
	p := newPipeline(g, 0, false)
	p.resetFullLayoutRouteState()
	g.ComputeCellSize()
	// Spacing was already initialized in cloneForElastic; do not re-call
	// ComputeNodeSpacing because Node.UpdateSpacing accumulates 3D/Multiple offsets.
	g.ResetTurnCost()
	g.ResetPlacementCosts()

	routeCtx := ctx
	if directedMode {
		routeCtx = routing.WithDirectedFlowOrder(routeCtx)
		if len(g.Edges) <= len(g.Nodes) || (len(g.Edges) <= 25 && len(g.Edges)*5 <= len(g.Nodes)*7) {
			routeCtx = routing.WithDirectedCrossingTurnFloor(routeCtx, 3.5)
		}
		if len(g.Edges) <= 45 {
			routeCtx = routing.WithMultiFlavorHierarchy(routeCtx)
		}
		if enableDirectedFacePorts(g) {
			routeCtx = routing.WithDirectedFacePorts(routeCtx)
		}
	}

	var stages []func(context.Context) error
	if directedMode || len(g.Directions) > 0 {
		stages = []func(context.Context) error{
			p.rescaleStage,
			p.edgeRoutingStage,
			p.simplifyEdgeRoutes,
			p.swapEdgePorts,
			p.balanceEdgeSegments,
			p.fixClusterEdgeBranching,
			p.traceEdgesToShapeBorder,
			p.reorderDuplicates,
			p.placeLabels,
			p.nudgeEdgeChannels,
			p.shortcutEdgeRoutes,
			p.placeLabels,
			p.normalizeStage,
		}
	} else {
		stages = []func(context.Context) error{
			p.rescaleStage,
			p.edgeRoutingStage,
			p.crosshatchStage,
			p.dejitterStage,
			p.edgeRoutingStage,
			p.simplifyEdgeRoutes,
			p.swapEdgePorts,
			p.straightEdgesFallback,
			p.balanceEdgeSegments,
			p.fixClusterEdgeBranching,
			p.traceEdgesToShapeBorder,
			p.reorderDuplicates,
			p.placeLabels,
			p.nudgeEdgeChannels,
			p.shortcutEdgeRoutes,
			p.normalizeStage,
		}
	}
	for _, stage := range stages {
		if err := routeCtx.Err(); err != nil {
			return err
		}
		if err := stage(routeCtx); err != nil {
			return err
		}
	}
	return nil
}
