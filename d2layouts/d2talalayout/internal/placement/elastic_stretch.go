package placement

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// IsElasticStretchable reports whether n is an auto-sized leaf shape whose
// outline stretches gracefully to create extra routing surface area without
// distorting iconic silhouettes, aspect-locked shapes, or structured rows.
func IsElasticStretchable(n *layoutgraph.Node) bool {
	if n == nil || n.RigidSize || n.IsContainer() || n.FixedTopLeft != nil || n.IsTable() || n.IsClass() ||
		n.IsImage() || n.IsInvisible || n.Shape == nil || n.Shape.AspectRatio1() || n.Sequence != nil ||
		n.Is3D || n.IsMultiple {
		return false
	}
	if n.DesiredWidth != nil && n.DesiredHeight != nil {
		return false
	}
	switch n.ShapeType() {
	case "",
		shape.SQUARE_TYPE,
		shape.DOCUMENT_TYPE,
		shape.STORED_DATA_TYPE,
		shape.PACKAGE_TYPE,
		shape.STEP_TYPE,
		shape.PAGE_TYPE,
		shape.PARALLELOGRAM_TYPE,
		shape.CALLOUT_TYPE,
		shape.HEXAGON_TYPE,
		shape.OVAL_TYPE:
		return true
	default:
		return false
	}
}

// ElasticStretchBounds returns conservative aesthetic maximum dimensions for
// stretching a node beyond its measured size (origW, origH).
func ElasticStretchBounds(origW, origH float64) (maxW, maxH float64) {
	maxW = math.Max(origW, math.Min(origW*2.2, origW+160))
	maxH = math.Max(origH, math.Min(origH*2.4, origH+100))
	return math.Ceil(maxW), math.Ceil(maxH)
}

// ContainerInsideDecorationBoxes returns the painted interior label and icon
// boxes (expanded by label.PADDING) inside container so child expansions never
// invade container titles or interior icons, even on non-rectangular shapes
// like circles where containerPadding scales down.
func ContainerInsideDecorationBoxes(c *layoutgraph.Node) []*geo.Box {
	if c == nil || c.IsInvisible || c.TopLeft == nil || c.Shape == nil {
		return nil
	}
	pad := float64(label.PADDING)
	var boxes []*geo.Box
	if c.Label != nil && (c.Label.Width > 0 || c.Label.Height > 0) &&
		c.Label.Position != label.Unset && !c.Label.Position.IsOutside() {
		if tl := c.LabelTopLeft(c.Label.Position, c.Label.Width, c.Label.Height); tl != nil {
			boxes = append(boxes, geo.NewBox(
				geo.NewPoint(tl.X-pad, tl.Y-pad),
				c.Label.Width+2*pad,
				c.Label.Height+2*pad,
			))
		}
	}
	if c.Icon != nil && c.ShapeType() != shape.IMAGE_TYPE &&
		c.Icon.Position != label.Unset && !c.Icon.Position.IsOutside() {
		sz := float64(layoutgraph.MaxIconSize)
		if tl := c.IconTopLeft(c.Icon.Position, sz, sz); tl != nil {
			boxes = append(boxes, geo.NewBox(
				geo.NewPoint(tl.X-pad, tl.Y-pad),
				sz+2*pad,
				sz+2*pad,
			))
		}
	}
	return boxes
}

// ClampRoomsAgainstBox shrinks [roomL, roomR, roomT, roomB] so visual box
// [vx0, vy0, vx1, vy1] never gets closer than (gapX, gapY) to obstacle box obs.
func ClampRoomsAgainstBox(
	vx0, vy0, vx1, vy1 float64,
	obs *geo.Box,
	gapX, gapY float64,
	roomL, roomR, roomT, roomB *float64,
) {
	if obs == nil || obs.TopLeft == nil {
		return
	}
	ox0, oy0 := obs.TopLeft.X, obs.TopLeft.Y
	ox1, oy1 := ox0+obs.Width, oy0+obs.Height
	if vy1+gapY > oy0 && vy0-gapY < oy1 {
		if ox1 <= vx0 {
			*roomL = math.Min(*roomL, math.Max(0, vx0-ox1-gapX))
		} else if ox0 >= vx1 {
			*roomR = math.Min(*roomR, math.Max(0, ox0-vx1-gapX))
		} else {
			*roomL, *roomR = 0, 0
		}
	}
	if vx1+gapX > ox0 && vx0-gapX < ox1 {
		if oy1 <= vy0 {
			*roomT = math.Min(*roomT, math.Max(0, vy0-oy1-gapY))
		} else if oy0 >= vy1 {
			*roomB = math.Min(*roomB, math.Max(0, oy0-vy1-gapY))
		} else {
			*roomT, *roomB = 0, 0
		}
	}
}

// ElasticStretchCorridors expands stretchable non-hierarchy, non-tree leaves
// strictly inside existing obstacle-, container-padding-, label-, icon-, and
// self-loop-free space to:
//  1. Widen faces predicted to carry >= 2 edges based on relative neighbor positions.
//  2. Bridge near-miss facing overlaps (< 44px) so OVG can create 0-bend straight tunnels.
//
// When measured is non-nil, ElasticStretchBounds and oval aspect checks use
// the original measured node dimensions so growth does not compound on top of
// Stage-1 prescaling. It returns true if at least one node changed size.
func ElasticStretchCorridors(g, measured *layoutgraph.Graph) bool {
	if g == nil || len(g.Nodes) == 0 {
		return false
	}
	const (
		minGap        = layoutgraph.NodeGap
		tunnelOverlap = 44.0 // > OVG segmentSpacingBuffer (40px)
		maxAlignReach = 48.0
		portPitch     = 32.0
	)

	var measuredByID map[layoutgraph.EntityID]*layoutgraph.Node
	if measured != nil {
		measuredByID = make(map[layoutgraph.EntityID]*layoutgraph.Node, len(measured.Nodes))
		for _, m := range measured.Nodes {
			if m != nil {
				measuredByID[m.ID] = m
			}
		}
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
			cur[0] = math.Max(cur[0], e.Label.Width+24)
			cur[1] = math.Max(cur[1], e.Label.Height+24)
			edgeLabelDim[p] = cur
		}
	}

	origSize := func(n *layoutgraph.Node) (float64, float64) {
		if orig := measuredByID[n.ID]; orig != nil && orig.Width > 0 && orig.Height > 0 {
			return orig.Width, orig.Height
		}
		return n.Width, n.Height
	}

	clearRooms := func(n *layoutgraph.Node) (roomL, roomR, roomT, roomB float64) {
		origW, origH := origSize(n)
		maxW, maxH := ElasticStretchBounds(origW, origH)
		roomL, roomR = math.Max(0, maxW-n.Width), math.Max(0, maxW-n.Width)
		roomT, roomB = math.Max(0, maxH-n.Height), math.Max(0, maxH-n.Height)
		if n.DesiredWidth != nil {
			roomL, roomR = 0, 0
		}
		if n.DesiredHeight != nil {
			roomT, roomB = 0, 0
		}
		if n.LoopOffsets != nil {
			if n.LoopOffsets[geo.Left] > 0 {
				roomL = 0
			}
			if n.LoopOffsets[geo.Right] > 0 {
				roomR = 0
			}
			if n.LoopOffsets[geo.Top] > 0 {
				roomT = 0
			}
			if n.LoopOffsets[geo.Bottom] > 0 {
				roomB = 0
			}
		}

		nT, nR, nB, nL := n.OuterVisualMargins()
		x0, y0 := n.TopLeft.X, n.TopLeft.Y
		x1, y1 := x0+n.Width, y0+n.Height
		vx0, vy0 := x0-nL, y0-nT
		vx1, vy1 := x1+nR, y1+nB

		// Stay strictly inside enclosing container's reserved interior padding
		// and clear of its painted interior title/icon boxes.
		if n.Container != nil && n.Container.TopLeft != nil && n.Container.Shape != nil {
			inner := n.Container.Shape.GetInnerBox()
			padT, padR, padB, padL := g.ContainerInteriorPadding(n.Container)
			roomL = math.Min(roomL, math.Max(0, vx0-(inner.TopLeft.X+padL)))
			roomR = math.Min(roomR, math.Max(0, (inner.TopLeft.X+inner.Width-padR)-vx1))
			roomT = math.Min(roomT, math.Max(0, vy0-(inner.TopLeft.Y+padT)))
			roomB = math.Min(roomB, math.Max(0, (inner.TopLeft.Y+inner.Height-padB)-vy1))
			for _, dec := range ContainerInsideDecorationBoxes(n.Container) {
				ClampRoomsAgainstBox(vx0, vy0, vx1, vy1, dec, 0, 0, &roomL, &roomR, &roomT, &roomB)
			}
		}

		for _, other := range g.Nodes {
			if other == nil || other == n || other.TopLeft == nil || other.IsInvisible {
				continue
			}
			if n.IsDescendantOf(other) || other.IsDescendantOf(n) {
				continue
			}
			oT, oR, oB, oL := other.OuterVisualMargins()
			obs := geo.NewBox(
				geo.NewPoint(other.TopLeft.X-oL, other.TopLeft.Y-oT),
				other.Width+oL+oR,
				other.Height+oT+oB,
			)
			gapX, gapY := float64(minGap), float64(minGap)
			if ld, ok := edgeLabelDim[nodePair{n, other}]; ok {
				gapX = math.Max(gapX, ld[0])
				gapY = math.Max(gapY, ld[1])
			}
			ClampRoomsAgainstBox(vx0, vy0, vx1, vy1, obs, gapX, gapY, &roomL, &roomR, &roomT, &roomB)
		}
		return math.Max(0, math.Floor(roomL)), math.Max(0, math.Floor(roomR)),
			math.Max(0, math.Floor(roomT)), math.Max(0, math.Floor(roomB))
	}

	changed := false
	for _, n := range g.Nodes {
		if !IsElasticStretchable(n) || n.TopLeft == nil || len(n.Edges) == 0 || n.Hierarchy != nil {
			continue
		}
		if (g.NodeToTree != nil && g.NodeToTree[n] != nil) || g.IsTreeSentinel(n) {
			continue
		}
		roomL, roomR, roomT, roomB := clearRooms(n)
		if roomL+roomR < 2 && roomT+roomB < 2 {
			continue
		}
		origW, origH := origSize(n)
		maxW, maxH := ElasticStretchBounds(origW, origH)
		x0, y0 := n.TopLeft.X, n.TopLeft.Y
		x1, y1 := x0+n.Width, y0+n.Height
		cx, cy := (x0+x1)/2, (y0+y1)/2

		var faceCount [4]int // 0=top, 1=bottom, 2=left, 3=right
		wantExtendL, wantExtendR := 0.0, 0.0
		wantExtendT, wantExtendB := 0.0, 0.0

		for _, e := range n.Edges {
			if e.IsInvisible || e.IsLoop() {
				continue
			}
			peer := n.Adjacent(e)
			if peer == nil || peer == n || peer.TopLeft == nil || peer.IsDescendantOf(n) || n.IsDescendantOf(peer) {
				continue
			}
			px0, py0 := peer.TopLeft.X, peer.TopLeft.Y
			px1, py1 := px0+peer.Width, py0+peer.Height
			pcx, pcy := (px0+px1)/2, (py0+py1)/2

			vertSep := py1 <= y0 || py0 >= y1
			horizSep := px1 <= x0 || px0 >= x1
			var vertical bool
			if vertSep && !horizSep {
				vertical = true
			} else if horizSep && !vertSep {
				vertical = false
			} else {
				vertical = math.Abs(pcy-cy) >= math.Abs(pcx-cx)
			}

			if vertical {
				if pcy < cy {
					faceCount[0]++
				} else {
					faceCount[1]++
				}
				ov := math.Min(x1, px1) - math.Max(x0, px0)
				if ov < tunnelOverlap && ov > -maxAlignReach {
					need := tunnelOverlap - ov
					if pcx < cx && px0 < x0 {
						ext := math.Min(need, x0-px0)
						if ext > 0 && ext <= maxAlignReach {
							wantExtendL = math.Max(wantExtendL, ext)
						}
					} else if pcx > cx && px1 > x1 {
						ext := math.Min(need, px1-x1)
						if ext > 0 && ext <= maxAlignReach {
							wantExtendR = math.Max(wantExtendR, ext)
						}
					}
				}
			} else {
				if pcx < cx {
					faceCount[2]++
				} else {
					faceCount[3]++
				}
				ov := math.Min(y1, py1) - math.Max(y0, py0)
				if ov < tunnelOverlap && ov > -maxAlignReach {
					need := tunnelOverlap - ov
					if pcy < cy && py0 < y0 {
						ext := math.Min(need, y0-py0)
						if ext > 0 && ext <= maxAlignReach {
							wantExtendT = math.Max(wantExtendT, ext)
						}
					} else if pcy > cy && py1 > y1 {
						ext := math.Min(need, py1-y1)
						if ext > 0 && ext <= maxAlignReach {
							wantExtendB = math.Max(wantExtendB, ext)
						}
					}
				}
			}
		}

		tbLoad := max(faceCount[0], faceCount[1])
		lrLoad := max(faceCount[2], faceCount[3])
		if tbLoad >= 2 && n.DesiredWidth == nil {
			targetW := math.Min(maxW, float64(tbLoad+1)*portPitch)
			if extra := targetW - n.Width; extra > 0 {
				half := math.Ceil(extra / 2)
				wantExtendL = math.Max(wantExtendL, half)
				wantExtendR = math.Max(wantExtendR, extra-half)
			}
		}
		if lrLoad >= 2 && n.DesiredHeight == nil {
			targetH := math.Min(maxH, float64(lrLoad+1)*portPitch)
			if extra := targetH - n.Height; extra > 0 {
				half := math.Ceil(extra / 2)
				wantExtendT = math.Max(wantExtendT, half)
				wantExtendB = math.Max(wantExtendB, extra-half)
			}
		}

		extL := math.Min(wantExtendL, roomL)
		extR := math.Min(wantExtendR, roomR)
		if tbLoad >= 2 {
			reqW := wantExtendL + wantExtendR
			if rem := reqW - (extL + extR); rem > 0 {
				addR := math.Min(rem, math.Max(0, roomR-extR))
				extR += addR
				rem -= addR
				extL += math.Min(rem, math.Max(0, roomL-extL))
			}
		}
		if extL+extR > 0 && n.Width+extL+extR > maxW {
			scale := math.Max(0, maxW-n.Width) / (extL + extR)
			extL = math.Floor(extL * scale)
			extR = math.Floor(extR * scale)
		}

		extT := math.Min(wantExtendT, roomT)
		extB := math.Min(wantExtendB, roomB)
		if lrLoad >= 2 {
			reqH := wantExtendT + wantExtendB
			if rem := reqH - (extT + extB); rem > 0 {
				addB := math.Min(rem, math.Max(0, roomB-extB))
				extB += addB
				rem -= addB
				extT += math.Min(rem, math.Max(0, roomT-extT))
			}
		}
		if extT+extB > 0 && n.Height+extT+extB > maxH {
			scale := math.Max(0, maxH-n.Height) / (extT + extB)
			extT = math.Floor(extT * scale)
			extB = math.Floor(extB * scale)
		}

		if n.ShapeType() == shape.OVAL_TYPE && origW >= origH && n.Height+extT+extB > n.Width+extL+extR {
			avail := (n.Width + extL + extR) - n.Height
			if avail <= 0 {
				extT, extB = 0, 0
			} else if extT+extB > avail {
				s := avail / (extT + extB)
				extT, extB = math.Floor(extT*s), math.Floor(extB*s)
			}
		}

		extL, extR, extT, extB = math.Round(extL), math.Round(extR), math.Round(extT), math.Round(extB)
		if extL == 0 && extR == 0 && extT == 0 && extB == 0 {
			continue
		}

		nT, nR, nB, nL := n.OuterVisualMargins()
		candBox := geo.NewBox(
			geo.NewPoint(x0-extL, y0-extT),
			n.Width+extL+extR,
			n.Height+extT+extB,
		)
		vx0, vy0 := candBox.TopLeft.X-nL, candBox.TopLeft.Y-nT
		vx1, vy1 := candBox.TopLeft.X+candBox.Width+nR, candBox.TopLeft.Y+candBox.Height+nB

		ok := true
		if n.Container != nil {
			for _, dec := range ContainerInsideDecorationBoxes(n.Container) {
				if vx0 < dec.TopLeft.X+dec.Width && vx1 > dec.TopLeft.X &&
					vy0 < dec.TopLeft.Y+dec.Height && vy1 > dec.TopLeft.Y {
					ok = false
					break
				}
			}
		}
		for _, other := range g.Nodes {
			if !ok {
				break
			}
			if other == nil || other == n || other.TopLeft == nil || other.IsInvisible || n.IsDescendantOf(other) || other.IsDescendantOf(n) {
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
			if vx0-gapX < ox1 && vx1+gapX > ox0 && vy0-gapY < oy1 && vy1+gapY > oy0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		n.TopLeft = candBox.TopLeft
		n.Width = candBox.Width
		n.Height = candBox.Height
		changed = true
	}
	return changed
}
