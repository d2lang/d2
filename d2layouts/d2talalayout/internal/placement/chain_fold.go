package placement

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// foldElongatedChainWithIsolated checks whether an undirected container holds
// an elongated 1D 3-node chain alongside a single isolated sibling (for example
// `ROM -> Core 2 -- Core 0` plus `Core 1`), which would otherwise pack into a
// wide mostly-empty rectangle. When one end of the chain is an undirected leaf
// edge, folding that leaf 90 degrees beneath its hub opens a clean 2x2 notch
// that the isolated sibling fills with zero overlaps, zero added bends, and a
// substantially smaller, more balanced container footprint.
func foldElongatedChainWithIsolated(
	g *layoutgraph.Graph,
	root *layoutgraph.Node,
	subgraphs []*layoutgraph.Graph,
	localObstacles []geo.Box,
) []*layoutgraph.Graph {
	if root == nil || root.FixedTopLeft != nil || root.Hierarchy != nil || len(localObstacles) != 0 {
		return subgraphs
	}
	if g == nil || g.Direction(root) != geo.NONE || len(subgraphs) != 2 {
		return subgraphs
	}

	var chain, isoGraph *layoutgraph.Graph
	if len(subgraphs[0].Nodes) == 3 && len(subgraphs[1].Nodes) == 1 {
		chain, isoGraph = subgraphs[0], subgraphs[1]
	} else if len(subgraphs[1].Nodes) == 3 && len(subgraphs[0].Nodes) == 1 {
		chain, isoGraph = subgraphs[1], subgraphs[0]
	} else {
		return subgraphs
	}
	if len(chain.Edges) != 2 || len(isoGraph.Edges) != 0 {
		return subgraphs
	}
	iso := isoGraph.Nodes[0]
	if !isFoldablePlainLeaf(g, iso) {
		return subgraphs
	}
	for _, n := range chain.Nodes {
		if !isFoldablePlainLeaf(g, n) {
			return subgraphs
		}
	}

	// Verify chain is currently laid out as an elongated single horizontal row.
	cMinX, cMinY := math.Inf(1), math.Inf(1)
	cMaxX, cMaxY := math.Inf(-1), math.Inf(-1)
	for _, n := range chain.Nodes {
		cMinX = math.Min(cMinX, n.TopLeft.X)
		cMinY = math.Min(cMinY, n.TopLeft.Y)
		cMaxX = math.Max(cMaxX, n.TopLeft.X+n.Width)
		cMaxY = math.Max(cMaxY, n.TopLeft.Y+n.Height)
	}
	chainW := cMaxX - cMinX
	chainH := cMaxY - cMinY
	if chainH <= 0 || chainW < 3.0*chainH {
		return subgraphs
	}
	// Require all 3 chain nodes to share the same horizontal band.
	for _, n := range chain.Nodes {
		if n.TopLeft.Y+n.Height < cMinY+chainH*0.2 || n.TopLeft.Y > cMaxY-chainH*0.2 {
			return subgraphs
		}
	}

	// Identify the degree-2 hub and its two degree-1 leaves.
	deg := make(map[*layoutgraph.Node]int, 3)
	for _, e := range chain.Edges {
		if e == nil || e.IsLoop() || e.From == nil || e.To == nil || e.Label != nil {
			return subgraphs
		}
		deg[e.From]++
		deg[e.To]++
	}
	var hub *layoutgraph.Node
	var leaves []*layoutgraph.Node
	for _, n := range chain.Nodes {
		switch deg[n] {
		case 2:
			hub = n
		case 1:
			leaves = append(leaves, n)
		default:
			return subgraphs
		}
	}
	if hub == nil || len(leaves) != 2 {
		return subgraphs
	}

	// Pick an undirected leaf edge to fold vertically beneath (or above) hub.
	var foldLeaf, keepLeaf *layoutgraph.Node
	for i, lf := range leaves {
		var edge *layoutgraph.Edge
		for _, e := range chain.Edges {
			if (e.From == lf && e.To == hub) || (e.To == lf && e.From == hub) {
				edge = e
				break
			}
		}
		if edge == nil || edge.IsDirected() || lf.BoundaryWalls != 0 {
			continue
		}
		// Prefer folding the wider leaf (maximizes width reduction).
		if foldLeaf == nil || lf.Width > foldLeaf.Width {
			foldLeaf = lf
			keepLeaf = leaves[1-i]
		}
	}
	if foldLeaf == nil || keepLeaf == nil {
		return subgraphs
	}

	// Preserve directed reading order on the remaining horizontal edge (keepLeaf -- hub).
	keepOnLeft := true
	for _, e := range chain.Edges {
		if (e.From == keepLeaf && e.To == hub) || (e.To == keepLeaf && e.From == hub) {
			if sf, st, directed := e.DirectedEndpoints(); directed {
				keepOnLeft = sf == keepLeaf && st == hub
			} else {
				keepOnLeft = keepLeaf.TopLeft.X < hub.TopLeft.X
			}
		}
	}

	const hGap = 40.0
	const edgeGap = 60.0
	const vGap = 40.0

	// Flat stacked estimate if left unfolded.
	flatW := math.Max(chainW, iso.Width)
	flatH := chainH + 20.0 + iso.Height
	flatArea := flatW * flatH

	// Determine whether iso prefers top wall or bottom wall (default bottom).
	isoOnTop := iso.BoundaryWalls == layoutgraph.WallTop

	colRightW := math.Max(hub.Width, foldLeaf.Width)
	colLeftW := math.Max(iso.Width, keepLeaf.Width+(edgeGap-hGap))
	foldedW := colLeftW + hGap + colRightW
	topRowH := math.Max(keepLeaf.Height, hub.Height)
	botRowH := math.Max(iso.Height, foldLeaf.Height)
	if isoOnTop {
		topRowH = math.Max(iso.Height, foldLeaf.Height)
		botRowH = math.Max(keepLeaf.Height, hub.Height)
	}
	foldedH := topRowH + vGap + botRowH
	foldedArea := foldedW * foldedH

	if foldedW >= flatW*0.85 || foldedArea >= flatArea*0.90 {
		return subgraphs
	}

	// Place coordinates cleanly in local (0, 0) frame.
	var hubX, foldX, keepX, isoX float64
	if keepOnLeft {
		rightColX := colLeftW + hGap
		hubX = rightColX + math.Round((colRightW-hub.Width)/2)
		foldX = rightColX + math.Round((colRightW-foldLeaf.Width)/2)
		keepX = math.Max(0, hubX-edgeGap-keepLeaf.Width)
		isoX = math.Max(0, rightColX-hGap-iso.Width)
	} else {
		leftColX := 0.0
		hubX = leftColX + math.Round((colRightW-hub.Width)/2)
		foldX = leftColX + math.Round((colRightW-foldLeaf.Width)/2)
		keepX = colRightW + edgeGap
		isoX = colRightW + hGap
	}

	var hubY, keepY, foldY, isoY float64
	if isoOnTop {
		isoY = math.Round((topRowH - iso.Height) / 2)
		foldY = math.Round((topRowH - foldLeaf.Height) / 2)
		hubY = topRowH + vGap + math.Round((botRowH-hub.Height)/2)
		keepY = topRowH + vGap + math.Round((botRowH-keepLeaf.Height)/2)
	} else {
		keepY = math.Round((topRowH - keepLeaf.Height) / 2)
		hubY = math.Round((topRowH - hub.Height) / 2)
		isoY = topRowH + vGap + math.Round((botRowH-iso.Height)/2)
		foldY = topRowH + vGap + math.Round((botRowH-foldLeaf.Height)/2)
	}

	// Verify zero overlaps among all 4 boxes.
	boxes := [4]geo.Box{
		{TopLeft: geo.NewPoint(keepX, keepY), Width: keepLeaf.Width, Height: keepLeaf.Height},
		{TopLeft: geo.NewPoint(hubX, hubY), Width: hub.Width, Height: hub.Height},
		{TopLeft: geo.NewPoint(foldX, foldY), Width: foldLeaf.Width, Height: foldLeaf.Height},
		{TopLeft: geo.NewPoint(isoX, isoY), Width: iso.Width, Height: iso.Height},
	}
	for i := 0; i < 4; i++ {
		for j := i + 1; j < 4; j++ {
			a, b := boxes[i], boxes[j]
			if a.TopLeft.X < b.TopLeft.X+b.Width+layoutgraph.NodeGap-1 &&
				a.TopLeft.X+a.Width+layoutgraph.NodeGap-1 > b.TopLeft.X &&
				a.TopLeft.Y < b.TopLeft.Y+b.Height+layoutgraph.NodeGap-1 &&
				a.TopLeft.Y+a.Height+layoutgraph.NodeGap-1 > b.TopLeft.Y {
				return subgraphs
			}
		}
	}

	// Apply folded positions and merge into one combined subgraph.
	keepLeaf.TopLeft = geo.NewPoint(keepX, keepY)
	hub.TopLeft = geo.NewPoint(hubX, hubY)
	foldLeaf.TopLeft = geo.NewPoint(foldX, foldY)
	iso.TopLeft = geo.NewPoint(isoX, isoY)

	merged := layoutgraph.NewGraph()
	merged.CopyEntitiesFrom(g)
	for _, n := range []*layoutgraph.Node{keepLeaf, hub, foldLeaf, iso} {
		merged.AddNodeUnchecked(n)
		n.Graph = merged
	}
	for _, e := range chain.Edges {
		merged.AddEdge(e)
	}
	return []*layoutgraph.Graph{merged}
}

func isFoldablePlainLeaf(g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	if n == nil || n.TopLeft == nil || n.FixedTopLeft != nil || n.IsContainer() || n.IsInvisible {
		return false
	}
	if n.Hierarchy != nil || n.Sequence != nil || n.Cluster != nil || n.IsClusterVessel() || n.IsTable() || n.IsClass() {
		return false
	}
	if g.NodeToTree != nil && g.NodeToTree[n] != nil {
		return false
	}
	if g.IsTreeSentinel(n) || g.IsSequenceVessel(n) {
		return false
	}
	if len(n.Nears) > 0 {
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
