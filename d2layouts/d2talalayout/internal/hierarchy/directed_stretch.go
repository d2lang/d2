package hierarchy

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

const (
	directedPortPitch       = 34.0
	directedMinPortPitch    = 18.0
	directedPortCornerInset = 20.0
	directedMaxPortSpan     = 760.0
	directedMaxFacePorts    = 24
)

type directedLeafSize struct {
	width           float64
	height          float64
	restoreFontSize bool
	fontSize        int
	restoreLabel    bool
	labelWidth      float64
	labelHeight     float64
	maxFaceLoad     int
}

// IsStretchableDirectedLeaf reports whether a leaf node in an explicitly
// directed scope is eligible for transverse port-capacity / alignment stretching.
func IsStretchableDirectedLeaf(
	n, measured *layoutgraph.Node,
	parent *layoutgraph.Node,
	horizontal bool,
	authoredNears, fixedSize map[layoutgraph.EntityID]bool,
) bool {
	if measured == nil || n == nil || n.IsContainer() || n.FixedTopLeft != nil || n.RigidSize || measured.RigidSize || authoredNears[n.ID] || fixedSize[n.ID] {
		return false
	}
	if n.IsInvisible || n.IsTable() || n.IsClass() || n.Is3D || n.IsMultiple || n.Icon != nil || n.Shape.AspectRatio1() || len(n.LoopOffsets) > 0 {
		return false
	}
	st := n.ShapeType()
	if st != "" && st != shape.SQUARE_TYPE {
		return false
	}
	if n.Label != nil && n.Label.Position.IsOutside() {
		return false
	}
	if measured.Width < 2 || measured.Height < 2 {
		return false
	}
	if horizontal && measured.DesiredHeight != nil || !horizontal && measured.DesiredWidth != nil {
		return false
	}
	// Skip leaves with edges escaping upward out of parent. Cross-container
	// edges to/from descendants of sibling containers in parent stay eligible
	// because directed_face_ports.go resolves sibling container blocks.
	for _, e := range n.Edges {
		if e.IsInvisible || e.IsLoop() {
			continue
		}
		if (e.From == n && e.SourceArrowheadLabel != nil) || (e.To == n && e.TargetArrowheadLabel != nil) {
			return false
		}
		adj := n.Adjacent(e)
		if adj == nil {
			return false
		}
		adjBlock := ancestorInScope(adj, parent)
		if adjBlock == nil || adjBlock == n {
			return false
		}
	}
	return true
}

func (p *directedScopePlacer) canStretchDirectedLeaf(n *layoutgraph.Node, parent *layoutgraph.Node, horizontal bool) (*layoutgraph.Node, bool) {
	if p.measured == nil || n == nil || n.Graph != p.g {
		return nil, false
	}
	m := p.measured[n.ID]
	if !IsStretchableDirectedLeaf(n, m, parent, horizontal, p.authoredNears, p.opts.FixedSize) {
		return nil, false
	}
	return m, true
}

func directedEdgeSemanticEndpoints(e *layoutgraph.Edge) (from, to *layoutgraph.Node) {
	if e == nil {
		return nil, nil
	}
	if f, t, ok := e.DirectedEndpoints(); ok {
		return f, t
	}
	return e.From, e.To
}

// prepareDirectedLeafSizes runs before Brandes-Köpf placement. It sheds
// uniform square prescaler bloat back to natural measured dimensions (and
// natural font/label size) so Brandes-Köpf aligns every rank tightly without
// creating artificial block-width holes on neighbor ranks. Transverse face
// stretching happens after placement in alignStretchedLeaves.
func (p *directedScopePlacer) prepareDirectedLeafSizes(
	comp *layoutgraph.Graph,
	parent *layoutgraph.Node,
	byProxy map[*layoutgraph.Node]*compoundBlock,
	dir geo.Orientation,
	sized map[*compoundBlock]*directedLeafSize,
) {
	// Only shed prescaler bloat and prepare port-capacity stretching when
	// dynamic face ports will be enabled during routing; otherwise stripping
	// prescaling on a high-degree hub leaves it with 3 default snap points.
	// A layout that keeps the leaves' sizes neither sheds nor stretches them.
	if p.measured == nil || !p.opts.EnableFacePorts || p.opts.KeepLeafSizes {
		return
	}
	horizontal := dir.IsHorizontal()
	proxyByOriginal := make(map[*layoutgraph.Node]*layoutgraph.Node, len(byProxy))
	for pn, blk := range byProxy {
		if blk != nil && blk.original != nil {
			proxyByOriginal[blk.original] = pn
		}
	}
	for _, pn := range comp.Nodes {
		blk := byProxy[pn]
		if blk == nil {
			continue
		}
		orig := blk.original
		m, ok := p.canStretchDirectedLeaf(orig, parent, horizontal)
		if !ok {
			continue
		}
		level := pn.HierarchyLevel()
		seenIn := make(map[*layoutgraph.Node]bool)
		seenOut := make(map[*layoutgraph.Node]bool)
		seenSame := make(map[*layoutgraph.Node]bool)
		rawIn, rawOut := 0, 0
		for _, e := range orig.Edges {
			if e.IsInvisible || e.IsLoop() {
				continue
			}
			adj := orig.Adjacent(e)
			adjBlock := ancestorInScope(adj, parent)
			adjProxy := proxyByOriginal[adjBlock]
			if adjProxy == nil || adjProxy == pn || adjProxy.Hierarchy != pn.Hierarchy {
				continue
			}
			adjLvl := adjProxy.HierarchyLevel()
			if adjLvl == level {
				seenSame[adj] = true
				continue
			}
			// Match directed_face_ports.go: count forward-ranked edges only
			// (never back-edges), honoring semantic source-arrowhead direction.
			// Track distinct original peers (including distinct leaves inside
			// sibling containers) for multi-peer stretch eligibility, and raw
			// forward edge counts so parallel edges on a multi-peer hub stretch
			// wide enough for addDirectedFacePorts.
			semFrom, semTo := directedEdgeSemanticEndpoints(e)
			fromLvl, toLvl := level, adjLvl
			if semTo == orig {
				fromLvl, toLvl = adjLvl, level
			} else if semFrom != orig {
				continue
			}
			if fromLvl >= toLvl {
				continue
			}
			if adjLvl < level {
				seenIn[adj] = true
				rawIn++
			} else {
				seenOut[adj] = true
				rawOut++
			}
		}
		sameRank := len(seenSame)
		maxFace := max(len(seenIn), len(seenOut))
		natCross, natDepth := m.Width, m.Height
		if horizontal {
			natCross, natDepth = m.Height, m.Width
		}
		bloated := m.DesiredWidth == nil && m.DesiredHeight == nil &&
			(orig.Width > m.Width+0.5 || orig.Height > m.Height+0.5)
		if maxFace < 3 && sameRank < 2 {
			continue
		}
		portLoad := max(maxFace, max(rawIn, rawOut))
		if portLoad > directedMaxFacePorts {
			portLoad = directedMaxFacePorts
		}

		newDepth := natDepth
		if m.DesiredWidth == nil && m.DesiredHeight == nil && sameRank >= 2 {
			newDepth = math.Max(newDepth, math.Min(directedMaxPortSpan, math.Ceil(float64(sameRank)*28.0+16.0)))
		}
		newCross := natCross
		newW, newH := newCross, newDepth
		if horizontal {
			newW, newH = newDepth, newCross
		}
		info := &directedLeafSize{
			width:       newW,
			height:      newH,
			maxFaceLoad: portLoad,
		}
		if bloated {
			if orig.FontSize != nil && m.FontSize != nil && *orig.FontSize != *m.FontSize {
				info.restoreFontSize = true
				info.fontSize = *m.FontSize
			}
			if orig.Label != nil && m.Label != nil &&
				(orig.Label.Width != m.Label.Width || orig.Label.Height != m.Label.Height) {
				info.restoreLabel = true
				info.labelWidth = m.Label.Width
				info.labelHeight = m.Label.Height
			}
		}
		pn.Width, pn.Height = newW, newH
		sized[blk] = info
	}
}

// alignStretchedLeaves runs after Brandes-Köpf placement in two clean passes:
//  1. Port-capacity stretching per rank: stretches nodes with maxFaceLoad >= 3
//     to fit all their forward ports cleanly on the facing side, separating any
//     crowded same-rank siblings via 1D minimum-separation projection without
//     disturbing neighbor ranks.
//  2. Tasteful alignment stretching: gently extends a hub within its remaining
//     clear same-rank envelope when doing so turns bent branches into straight
//     connections or symmetrically covers inner branches of a wide fan.
func (p *directedScopePlacer) alignStretchedLeaves(
	comp *layoutgraph.Graph,
	byProxy map[*layoutgraph.Node]*compoundBlock,
	dir geo.Orientation,
	sized map[*compoundBlock]*directedLeafSize,
) error {
	if len(sized) == 0 || len(comp.Nodes) < 2 {
		return nil
	}
	horizontal := dir.IsHorizontal()
	crossSpan := func(n *layoutgraph.Node) (float64, float64) {
		if horizontal {
			return n.TopLeft.Y, n.TopLeft.Y + n.Height
		}
		return n.TopLeft.X, n.TopLeft.X + n.Width
	}
	setCross := func(n *layoutgraph.Node, info *directedLeafSize, lo, span float64) {
		lo = math.Round(lo)
		span = math.Round(span)
		if horizontal {
			n.TopLeft.Y = lo
			n.Height = span
			if info != nil {
				info.height = span
			}
		} else {
			n.TopLeft.X = lo
			n.Width = span
			if info != nil {
				info.width = span
			}
		}
	}

	byLevel := make(map[int][]*layoutgraph.Node)
	levels := make([]int, 0)
	for _, pn := range comp.Nodes {
		if pn.TopLeft == nil {
			continue
		}
		lvl := pn.HierarchyLevel()
		if _, exists := byLevel[lvl]; !exists {
			levels = append(levels, lvl)
		}
		byLevel[lvl] = append(byLevel[lvl], pn)
	}
	xsort.Ordered(levels)

	for _, lvl := range levels {
		row := byLevel[lvl]
		xsort.Func(row, func(a, b *layoutgraph.Node) int {
			alo, _ := crossSpan(a)
			blo, _ := crossSpan(b)
			if d := cmp.Compare(alo, blo); d != 0 {
				return d
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}

	// Pass 1: Port-capacity stretching on each rank independently, with 1D
	// separation projection if multiple nodes on the same rank stretch.
	for _, lvl := range levels {
		if err := p.guard.Step(); err != nil {
			return err
		}
		row := byLevel[lvl]
		n := len(row)
		if n == 0 {
			continue
		}
		centers := make([]float64, n)
		spans := make([]float64, n)
		grew := false
		for i, pn := range row {
			if err := p.guard.Step(); err != nil {
				return err
			}
			lo, hi := crossSpan(pn)
			centers[i] = (lo + hi) / 2
			spans[i] = hi - lo
			blk := byProxy[pn]
			info := sized[blk]
			if info == nil || info.maxFaceLoad < 3 {
				continue
			}
			pitch := directedPortPitch
			if info.maxFaceLoad > 16 {
				pitch = math.Max(directedMinPortPitch, directedPortPitch-float64(info.maxFaceLoad-16)*0.8)
			}
			portNeed := math.Ceil(float64(info.maxFaceLoad-1)*pitch + 2*directedPortCornerInset)
			if portNeed > directedMaxPortSpan {
				portNeed = directedMaxPortSpan
			}
			if portNeed > spans[i]+0.5 {
				spans[i] = portNeed
				grew = true
			}
		}
		if !grew {
			continue
		}
		// Resolve any overlaps on this rank via exact 1D PAVA centering while
		// preserving existing corridor gaps (>= siblingSpacing) and weighting
		// unstretched containers more heavily so compound alignment stays intact.
		baseGap := siblingSpacing
		if p.opts.Compact {
			baseGap = math.Max(layoutgraph.NodeGap, 44.0)
		}
		if n > 1 {
			offsets := make([]float64, n)
			weights := make([]float64, n)
			for i, pn := range row {
				weights[i] = 1.0
				if blk := byProxy[pn]; blk != nil && blk.original.IsContainer() {
					weights[i] = 4.0
				}
				if i > 0 {
					_, prevHi := crossSpan(row[i-1])
					currLo, _ := crossSpan(pn)
					g := baseGap
					if currLo-prevHi >= siblingSpacing-1 {
						g = math.Max(g, siblingSpacing)
					}
					prevSide, currSide := geo.Right, geo.Left
					if horizontal {
						prevSide, currSide = geo.Bottom, geo.Top
					}
					if len(row[i-1].LoopOffsets) > 0 {
						g += math.Ceil(row[i-1].LoopOffsets[prevSide])
					}
					if len(pn.LoopOffsets) > 0 {
						g += math.Ceil(pn.LoopOffsets[currSide])
					}
					offsets[i] = offsets[i-1] + (spans[i-1]+spans[i])/2 + g
				}
			}
			projected := solveWeightedPAVA(centers, weights, offsets)
			for i, pn := range row {
				blk := byProxy[pn]
				setCross(pn, sized[blk], projected[i]-spans[i]/2, spans[i])
			}
		} else {
			blk := byProxy[row[0]]
			setCross(row[0], sized[blk], centers[0]-spans[0]/2, spans[0])
		}
	}

	// Recompute overall component bounds after Pass 1.
	compMin, compMax := math.Inf(1), math.Inf(-1)
	for _, pn := range comp.Nodes {
		if pn.TopLeft == nil {
			continue
		}
		lo, hi := crossSpan(pn)
		compMin = math.Min(compMin, lo)
		compMax = math.Max(compMax, hi)
	}
	if math.IsInf(compMin, 1) || math.IsInf(compMax, -1) {
		return nil
	}

	// Pass 2: Tasteful alignment stretching inside remaining clear space.
	proxyByOriginal := make(map[*layoutgraph.Node]*layoutgraph.Node, len(byProxy))
	for pn, blk := range byProxy {
		if blk != nil && blk.original != nil {
			proxyByOriginal[blk.original] = pn
		}
	}
	for _, lvl := range levels {
		row := byLevel[lvl]
		for idx, pn := range row {
			if err := p.guard.Step(); err != nil {
				return err
			}
			blk := byProxy[pn]
			if blk == nil {
				continue
			}
			info := sized[blk]
			if info == nil || info.maxFaceLoad < 3 {
				continue
			}
			curLo, curHi := crossSpan(pn)
			curSpan := curHi - curLo
			curMid := (curLo + curHi) / 2

			prevSide, currSide := geo.Right, geo.Left
			if horizontal {
				prevSide, currSide = geo.Bottom, geo.Top
			}
			freeLo, freeHi := compMin, compMax
			if idx > 0 {
				_, prevHi := crossSpan(row[idx-1])
				gap := siblingSpacing
				if len(row[idx-1].LoopOffsets) > 0 {
					gap += math.Ceil(row[idx-1].LoopOffsets[prevSide])
				}
				if len(pn.LoopOffsets) > 0 {
					gap += math.Ceil(pn.LoopOffsets[currSide])
				}
				freeLo = math.Max(freeLo, prevHi+gap)
			}
			if idx+1 < len(row) {
				nextLo, _ := crossSpan(row[idx+1])
				gap := siblingSpacing
				if len(pn.LoopOffsets) > 0 {
					gap += math.Ceil(pn.LoopOffsets[prevSide])
				}
				if len(row[idx+1].LoopOffsets) > 0 {
					gap += math.Ceil(row[idx+1].LoopOffsets[currSide])
				}
				freeHi = math.Min(freeHi, nextLo-gap)
			}
			if freeLo > curLo {
				freeLo = curLo
			}
			if freeHi < curHi {
				freeHi = curHi
			}

			var upPeers, downPeers []float64
			seenUp := make(map[*layoutgraph.Node]bool)
			seenDown := make(map[*layoutgraph.Node]bool)
			orig := blk.original
			for _, e := range orig.Edges {
				if e.IsInvisible || e.IsLoop() {
					continue
				}
				adj := orig.Adjacent(e)
				adjBlock := ancestorInScope(adj, orig.Container)
				adjProxy := proxyByOriginal[adjBlock]
				if adjProxy == nil || adjProxy == pn || adjProxy.Hierarchy != pn.Hierarchy || adjProxy.TopLeft == nil {
					continue
				}
				adjLvl := adjProxy.HierarchyLevel()
				semFrom, semTo := directedEdgeSemanticEndpoints(e)
				fromLvl, toLvl := lvl, adjLvl
				if semTo == orig {
					fromLvl, toLvl = adjLvl, lvl
				} else if semFrom != orig {
					continue
				}
				if fromLvl >= toLvl {
					continue
				}
				var aMid float64
				if adj != adjBlock && adj.TopLeft != nil && adjBlock.TopLeft != nil {
					if horizontal {
						aMid = adjProxy.TopLeft.Y + (adj.Center().Y - adjBlock.TopLeft.Y)
					} else {
						aMid = adjProxy.TopLeft.X + (adj.Center().X - adjBlock.TopLeft.X)
					}
				} else {
					aLo, aHi := crossSpan(adjProxy)
					aMid = (aLo + aHi) / 2
				}
				switch adjLvl {
				case lvl - 1:
					if !seenUp[adj] {
						seenUp[adj] = true
						upPeers = append(upPeers, aMid)
					}
				case lvl + 1:
					if !seenDown[adj] {
						seenDown[adj] = true
						downPeers = append(downPeers, aMid)
					}
				}
			}

			inset := directedPortCornerInset
			targetLo, targetHi := curLo, curHi
			// Keep alignment growth proportionate so multi-port hubs can cleanly
			// align without turning into oversized billboards.
			maxFullSpan := math.Max(curSpan, math.Min(480.0, curSpan*1.35))

			tryFace := func(peers []float64) {
				if len(peers) < 2 {
					return
				}
				countAligned := func(lo, hi float64) int {
					c := 0
					for _, pc := range peers {
						if pc >= lo+inset-0.5 && pc <= hi-inset+0.5 {
							c++
						}
					}
					return c
				}

				// Case A: span all adjacent-rank peers on this face for 0-bend alignment.
				pMin, pMax := math.Inf(1), math.Inf(-1)
				for _, pc := range peers {
					pMin = math.Min(pMin, pc)
					pMax = math.Max(pMax, pc)
				}
				reqLo := math.Min(targetLo, math.Floor(pMin-inset))
				reqHi := math.Max(targetHi, math.Ceil(pMax+inset))
				if reqLo >= freeLo && reqHi <= freeHi && reqHi-reqLo <= maxFullSpan {
					if countAligned(reqLo, reqHi) > countAligned(targetLo, targetHi) {
						targetLo, targetHi = reqLo, reqHi
						return
					}
				}

				// Case B: on a wider hub (4+ peers), symmetrically expand around
				// its center to align an inner subset cleanly.
				if len(peers) >= 4 {
					baseAligned := countAligned(targetLo, targetHi)
					bestLo, bestHi, bestCount := targetLo, targetHi, baseAligned
					for _, pc := range peers {
						r := math.Abs(pc - curMid)
						candLo := math.Floor(curMid - r - inset)
						candHi := math.Ceil(curMid + r + inset)
						if candLo > targetLo {
							candLo = targetLo
						}
						if candHi < targetHi {
							candHi = targetHi
						}
						if candLo < freeLo || candHi > freeHi || candHi-candLo > maxFullSpan {
							continue
						}
						cnt := countAligned(candLo, candHi)
						if cnt >= 2 && cnt > bestCount {
							bestLo, bestHi, bestCount = candLo, candHi, cnt
						}
					}
					if bestCount > baseAligned {
						targetLo, targetHi = bestLo, bestHi
					}
				}
			}

			tryFace(upPeers)
			tryFace(downPeers)

			if targetLo < curLo-0.5 || targetHi > curHi+0.5 {
				setCross(pn, info, targetLo, targetHi-targetLo)
			}
		}
	}
	return nil
}

// solveWeightedPAVA solves min sum_i weight_i * (x_i - target_i)^2 subject to
// x_i - x_{i-1} >= offsets[i] - offsets[i-1] via exact pool-adjacent-violators.
func solveWeightedPAVA(targets, weights, offsets []float64) []float64 {
	n := len(targets)
	type block struct {
		start, end int
		sumWT      float64
		sumW       float64
	}
	stack := make([]block, 0, n)
	for i := 0; i < n; i++ {
		w := weights[i]
		b := block{start: i, end: i, sumWT: w * (targets[i] - offsets[i]), sumW: w}
		for len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.sumWT/top.sumW <= b.sumWT/b.sumW {
				break
			}
			b.start = top.start
			b.sumWT += top.sumWT
			b.sumW += top.sumW
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, b)
	}
	out := make([]float64, n)
	for _, b := range stack {
		avg := b.sumWT / b.sumW
		for i := b.start; i <= b.end; i++ {
			out[i] = avg + offsets[i]
		}
	}
	return out
}
