package routing

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

type TunnelEntry struct {
	Node    *layoutgraph.Node
	OVGNode *OVGNode
}

func NewTunnelEntry(node *layoutgraph.Node, ovgNode *OVGNode) *TunnelEntry {
	// Tunnel endpoints are unrestricted ports. Register their owner when the
	// entry is created so every production port uses the same per-owner metadata
	// representation before OVG canonicalization.
	ovgNode.addPortMetadata(node, ovgPortMetadata{})
	return &TunnelEntry{Node: node, OVGNode: ovgNode}
}

type Tunnel struct {
	EntryA *TunnelEntry
	EntryB *TunnelEntry
}

func NewTunnel(entryA, entryB *TunnelEntry) *Tunnel {
	return &Tunnel{EntryA: entryA, EntryB: entryB}
}

type Range struct {
	start float64
	end   float64
}

func (r *Range) length() float64 {
	return r.end - r.start
}

func tunnelRangesBetween(g *layoutgraph.Graph, nodeA, nodeB *layoutgraph.Node, filterOutShortTunnels bool, guard *ovgBuildGuard) (ranges []*Range, visibleHorizontally bool, err error) {
	return tunnelRangesBetweenWithObstacles(g.Nodes, nodeA, nodeB, filterOutShortTunnels, guard)
}

func tunnelRangesBetweenWithObstacles(obstacles []*layoutgraph.Node, nodeA, nodeB *layoutgraph.Node, filterOutShortTunnels bool, guard *ovgBuildGuard) (ranges []*Range, visibleHorizontally bool, err error) {
	if err := guard.check(); err != nil {
		return nil, false, err
	}
	return tunnelRangesBetweenChecked(obstacles,
		nodeA,
		nodeB,
		filterOutShortTunnels,
		guard.step,
		guard.check,
		guard.isDescendantOf,
	)
}

func tunnelRangesBetweenGuarded(g *layoutgraph.Graph, nodeA, nodeB *layoutgraph.Node, filterOutShortTunnels bool, guard *routeWorkGuard) (ranges []*Range, visibleHorizontally bool, err error) {
	return tunnelRangesBetweenChecked(g.Nodes,
		nodeA,
		nodeB,
		filterOutShortTunnels,
		guard.step,
		guard.check,
		func(descendant, ancestor *layoutgraph.Node) (bool, error) {
			return isDescendantOfWithRouteGuard(descendant, ancestor, guard)
		},
	)
}

func isDescendantOfWithRouteGuard(descendant, ancestor *layoutgraph.Node, guard *routeWorkGuard) (bool, error) {
	for current := descendant; ; {
		if err := guard.step(); err != nil {
			return false, err
		}
		if ancestor == current {
			return true, nil
		}
		if current == nil {
			return false, nil
		}
		switch {
		case current.Container != nil:
			current = current.Container
		case current.Cluster != nil:
			current = current.Cluster.Vessel
		case current.Sequence != nil:
			current = current.Sequence.Vessel
		default:
			return ancestor == nil, nil
		}
	}
}

func tunnelRangesBetweenChecked(obstacles []*layoutgraph.Node,
	nodeA, nodeB *layoutgraph.Node,
	filterOutShortTunnels bool,
	step func() error,
	check func() error,
	isDescendant func(*layoutgraph.Node, *layoutgraph.Node) (bool, error),
) (ranges []*Range, visibleHorizontally bool, err error) {
	if err := step(); err != nil {
		return nil, false, err
	}
	visibleHorizontally = nodeA.VisibilityGraphCandidate(true, false, true, nodeB, 0)
	var visibleVertically bool
	if !visibleHorizontally {
		if err := step(); err != nil {
			return nil, false, err
		}
		visibleVertically = nodeA.VisibilityGraphCandidate(false, false, true, nodeB, 0)
		if !visibleVertically {
			return nil, false, nil
		}
	}

	{
		var start, end float64
		if visibleHorizontally {
			start = math.Max(nodeA.TopLeft.Y, nodeB.TopLeft.Y)
			end = math.Min(nodeA.TopLeft.Y+nodeA.Height, nodeB.TopLeft.Y+nodeB.Height)
		} else {
			nodeARight := nodeA.TopLeft.X + nodeA.Width
			nodeBRight := nodeB.TopLeft.X + nodeB.Width

			// sequence nodes have shorter ranges along Top/Bottom (except last node in sequence)
			if nodeA.Sequence != nil && nodeA.Sequence.Last() != nodeA {
				nodeARight -= shape.StepWedgeWidth(nodeA.Width)
			}
			if nodeB.Sequence != nil && nodeB.Sequence.Last() != nodeB {
				nodeBRight -= shape.StepWedgeWidth(nodeB.Width)
			}

			start = math.Max(nodeA.TopLeft.X, nodeB.TopLeft.X)
			end = math.Min(nodeARight, nodeBRight)
		}
		if err := step(); err != nil {
			return nil, false, err
		}
		ranges = []*Range{{start: start, end: end}}
	}

	for _, otherN := range obstacles {
		if err := step(); err != nil {
			return nil, false, err
		}
		if otherN == nil || otherN == nodeA || otherN == nodeB || otherN.IsInvisible || otherN.TopLeft == nil {
			continue
		}
		otherBelowA, err := isDescendant(otherN, nodeA)
		if err != nil {
			return nil, false, err
		}
		aBelowOther, err := isDescendant(nodeA, otherN)
		if err != nil {
			return nil, false, err
		}
		otherBelowB, err := isDescendant(otherN, nodeB)
		if err != nil {
			return nil, false, err
		}
		bBelowOther, err := isDescendant(nodeB, otherN)
		if err != nil {
			return nil, false, err
		}
		if otherBelowA || aBelowOther || otherBelowB || bBelowOther {
			continue
		}

		// We're reusing a function that assumes order, so the different order matters
		if otherN.IsBlocked(nodeA, nodeB, true, visibleHorizontally) || otherN.IsBlocked(nodeB, nodeA, true, visibleHorizontally) {
			return nil, false, nil
		}
		// Skip ones not in between
		if visibleHorizontally {
			if !((nodeA.TopLeft.X < otherN.TopLeft.X && otherN.TopLeft.X < nodeB.TopLeft.X) ||
				(nodeB.TopLeft.X < otherN.TopLeft.X && otherN.TopLeft.X < nodeA.TopLeft.X)) {
				continue
			}
		} else {
			if !((nodeA.TopLeft.Y < otherN.TopLeft.Y && otherN.TopLeft.Y < nodeB.TopLeft.Y) ||
				(nodeB.TopLeft.Y < otherN.TopLeft.Y && otherN.TopLeft.Y < nodeA.TopLeft.Y)) {
				continue
			}
		}

		newRanges := make([]*Range, 0)
		// For every range, a partial obstruction can do one of the following
		// (a) delete it entirely (it obscures the whole range)
		// (b) split it into 2 (it obscures a middle subrange of a range)
		// (c) shorten it (it obscures a non-middle subrange)
		// (d) nothing (it doesn't overlap with any ranges)
		for _, r := range ranges {
			if err := step(); err != nil {
				return nil, false, err
			}
			if visibleHorizontally {
				// (a)
				if otherN.TopLeft.Y <= r.start && (otherN.TopLeft.Y+otherN.Height) >= r.end {
					continue
				}
				// (b)
				if otherN.TopLeft.Y > r.start && (otherN.TopLeft.Y+otherN.Height) < r.end {
					newRanges = append(newRanges,
						[]*Range{
							{start: r.start, end: otherN.TopLeft.Y},
							{start: otherN.TopLeft.Y + otherN.Height, end: r.end},
						}...)
					continue
				}
				// (c) obscures start
				if otherN.TopLeft.Y <= r.start && (otherN.TopLeft.Y+otherN.Height) < r.end && (otherN.TopLeft.Y+otherN.Height) > r.start {
					newRanges = append(newRanges, &Range{start: otherN.TopLeft.Y + otherN.Height, end: r.end})
					continue
				}
				// (c) obscures end
				if otherN.TopLeft.Y > r.start && (otherN.TopLeft.Y+otherN.Height) >= r.end && otherN.TopLeft.Y < r.end {
					newRanges = append(newRanges, &Range{start: r.start, end: otherN.TopLeft.Y})
					continue
				}

				// (d)
				newRanges = append(newRanges, r)
			} else {
				if otherN.TopLeft.X <= r.start && (otherN.TopLeft.X+otherN.Width) >= r.end {
					continue
				}
				if otherN.TopLeft.X > r.start && (otherN.TopLeft.X+otherN.Width) < r.end {
					newRanges = append(newRanges,
						[]*Range{
							{start: r.start, end: otherN.TopLeft.X},
							{start: otherN.TopLeft.X + otherN.Width, end: r.end},
						}...)
					continue
				}
				if otherN.TopLeft.X <= r.start && (otherN.TopLeft.X+otherN.Width) < r.end && (otherN.TopLeft.X+otherN.Width) > r.start {
					newRanges = append(newRanges, &Range{start: otherN.TopLeft.X + otherN.Width, end: r.end})
					continue
				}
				if otherN.TopLeft.X > r.start && (otherN.TopLeft.X+otherN.Width) >= r.end && otherN.TopLeft.X < r.end {
					newRanges = append(newRanges, &Range{start: r.start, end: otherN.TopLeft.X})
					continue
				}
				newRanges = append(newRanges, r)
			}
		}
		ranges = make([]*Range, 0)
		if err := check(); err != nil {
			return nil, false, err
		}
		// Filter out the ranges that are too short for even one tunnel
		for _, s := range newRanges {
			if err := step(); err != nil {
				return nil, false, err
			}
			if !filterOutShortTunnels || s.length() >= segmentSpacingBuffer {
				ranges = append(ranges, s)
			}
		}
	}

	return ranges, visibleHorizontally, nil
}

func isDiamondNode(n *layoutgraph.Node) bool {
	return n.IsDiamond()
}

// diamondCornerAxisCoord returns the exact OVG port coordinate of a diamond's
// corner along the tunnel axis (Y for horizontal tunnels, X for vertical
// tunnels), matching addPorts rounding.
func diamondCornerAxisCoord(n *layoutgraph.Node, visibleHorizontally bool) float64 {
	if visibleHorizontally {
		return n.TopLeft.Y + math.Round(n.Height*0.5)
	}
	return n.TopLeft.X + math.Round(n.Width*0.5)
}

func openTunnelBounds(nodeA, nodeB *layoutgraph.Node, visibleHorizontally bool) (float64, float64) {
	if visibleHorizontally {
		aLo, aHi := layoutgraph.OpenSideRange(nodeA.TopLeft.Y, nodeA.TopLeft.Y+nodeA.Height)
		bLo, bHi := layoutgraph.OpenSideRange(nodeB.TopLeft.Y, nodeB.TopLeft.Y+nodeB.Height)
		return math.Max(aLo, bLo), math.Min(aHi, bHi)
	}
	nodeARight := nodeA.TopLeft.X + nodeA.Width
	nodeBRight := nodeB.TopLeft.X + nodeB.Width
	if nodeA.Sequence != nil && nodeA.Sequence.Last() != nodeA {
		nodeARight -= shape.StepWedgeWidth(nodeA.Width)
	}
	if nodeB.Sequence != nil && nodeB.Sequence.Last() != nodeB {
		nodeBRight -= shape.StepWedgeWidth(nodeB.Width)
	}
	aLo, aHi := layoutgraph.OpenSideRange(nodeA.TopLeft.X, nodeARight)
	bLo, bHi := layoutgraph.OpenSideRange(nodeB.TopLeft.X, nodeBRight)
	return math.Max(aLo, bLo), math.Min(aHi, bHi)
}

func tunnelCoordsInRange(r *Range, openLo, openHi, numEdgesToFit float64) []float64 {
	openStart := math.Max(r.start, openLo)
	openEnd := math.Min(r.end, openHi)
	if openStart > openEnd || numEdgesToFit <= 0 {
		return nil
	}
	numTunnelsFit := math.Min(math.Floor((r.end-r.start)/segmentSpacingBuffer), numEdgesToFit)
	if numTunnelsFit <= 0 {
		return nil
	}
	coords := make([]float64, 0, int(numTunnelsFit))
	allOpen := true
	for i := 1.0; i <= numTunnelsFit; i++ {
		val := math.Round(r.start + i*(r.end-r.start)/(numTunnelsFit+1))
		if val < openLo || val > openHi {
			allOpen = false
			break
		}
		coords = append(coords, val)
	}
	if allOpen {
		return coords
	}
	openSpan := openEnd - openStart
	if openSpan < segmentSpacingBuffer {
		return nil
	}
	openFit := math.Min(math.Floor(openSpan/segmentSpacingBuffer), numTunnelsFit)
	coords = coords[:0]
	for i := 1.0; i <= openFit; i++ {
		val := math.Round(openStart + i*openSpan/(openFit+1))
		if val >= openLo && val <= openHi {
			coords = append(coords, val)
		}
	}
	return coords
}

func buildTunnelsBetween(g *layoutgraph.Graph, nodeA, nodeB *layoutgraph.Node, guard *ovgBuildGuard) ([]*Tunnel, error) {
	return buildTunnelsBetweenWithObstacles(g.Nodes, nodeA, nodeB, guard)
}

func buildTunnelsBetweenWithObstacles(obstacles []*layoutgraph.Node, nodeA, nodeB *layoutgraph.Node, guard *ovgBuildGuard) ([]*Tunnel, error) {
	if err := guard.check(); err != nil {
		return nil, err
	}
	aDiamond := isDiamondNode(nodeA)
	bDiamond := isDiamondNode(nodeB)
	if aDiamond && bDiamond {
		// Two diamonds only share a straight corner-to-corner line when their
		// corners are already collinear, which connectNodes handles directly.
		return nil, nil
	}
	if (aDiamond || bDiamond) && (nodeA.IsTable() || nodeB.IsTable()) {
		return nil, nil
	}
	aBelowB, err := guard.isDescendantOf(nodeA, nodeB)
	if err != nil {
		return nil, err
	}
	bBelowA, err := guard.isDescendantOf(nodeB, nodeA)
	if err != nil {
		return nil, err
	}
	if aBelowB || bBelowA {
		return nil, nil
	}
	// A single external connection can use the entire face of a narrow
	// grid cell. Keep enough room for a marker on either side of center.
	var narrowFace float64
	if (nodeA.GridCell || nodeB.GridCell) && nodeA.Container != nodeB.Container &&
		!aDiamond && !bDiamond && !nodeA.IsTable() && !nodeB.IsTable() && !nodeA.IsContainer() && !nodeB.IsContainer() {
		facing := nodeA.Orientation(nodeB)
		a, b := maxSideLength(nodeA, facing), maxSideLength(nodeB, facing)
		face := min(a, b)
		// The narrow end itself must be a cell. A link from a grid into
		// an ordinary container still needs to clear that container's title.
		cellFace := a == face && nodeA.GridCell && nodeA.Container != nil ||
			b == face && nodeB.GridCell && nodeB.Container != nil
		if cellFace && face >= 2*layoutgraph.FanCornerInset && face < segmentSpacingBuffer {
			narrowFace = face
		}
	}
	ranges, visibleHorizontally, err := tunnelRangesBetweenWithObstacles(obstacles, nodeA, nodeB, narrowFace == 0, guard)
	if err != nil {
		return nil, err
	}
	if ranges == nil {
		return nil, nil
	}

	numEdgesToFit := 0.0
	for _, otherE := range nodeA.Edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if nodeA.Adjacent(otherE) == nodeB {
			numEdgesToFit++
		}
	}

	openLo, openHi := openTunnelBounds(nodeA, nodeB, visibleHorizontally)
	if openLo > openHi {
		return nil, nil
	}

	tunnels := make([]*Tunnel, 0)
	if aDiamond || bDiamond {
		diamond := nodeA
		if bDiamond {
			diamond = nodeB
		}
		val := diamondCornerAxisCoord(diamond, visibleHorizontally)
		const endOfNodeBuffer = 5.0
		for _, r := range ranges {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if val < r.start+endOfNodeBuffer || val > r.end-endOfNodeBuffer || val < openLo || val > openHi {
				continue
			}
			var ptA, ptB *geo.Point
			if visibleHorizontally {
				ptA = geo.NewPoint(0, val)
				ptB = geo.NewPoint(0, val)
			} else {
				ptA = geo.NewPoint(val, 0)
				ptB = geo.NewPoint(val, 0)
			}
			nodeAEntry, err := guard.newDerivedNode(ptA)
			if err != nil {
				return nil, err
			}
			nodeBEntry, err := guard.newDerivedNode(ptB)
			if err != nil {
				return nil, err
			}
			if err := guard.step(); err != nil {
				return nil, err
			}
			tunnel := NewTunnel(NewTunnelEntry(nodeA, nodeAEntry), NewTunnelEntry(nodeB, nodeBEntry))
			if visibleHorizontally {
				if nodeA.TopLeft.X > nodeB.TopLeft.X {
					tunnel.EntryA.OVGNode.Point.X = nodeA.TopLeft.X
					tunnel.EntryB.OVGNode.Point.X = nodeB.TopLeft.X + nodeB.Width
				} else {
					tunnel.EntryA.OVGNode.Point.X = nodeA.TopLeft.X + nodeA.Width
					tunnel.EntryB.OVGNode.Point.X = nodeB.TopLeft.X
				}
			} else {
				if nodeA.TopLeft.Y > nodeB.TopLeft.Y {
					tunnel.EntryA.OVGNode.Point.Y = nodeA.TopLeft.Y
					tunnel.EntryB.OVGNode.Point.Y = nodeB.TopLeft.Y + nodeB.Height
				} else {
					tunnel.EntryA.OVGNode.Point.Y = nodeA.TopLeft.Y + nodeA.Height
					tunnel.EntryB.OVGNode.Point.Y = nodeB.TopLeft.Y
				}
			}
			tunnels = append(tunnels, tunnel)
			break
		}
		return tunnels, nil
	}
	for _, r := range ranges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		coords := tunnelCoordsInRange(r, openLo, openHi, numEdgesToFit)
		// A clipped range or a partial overlap still needs normal spacing.
		if narrowFace > 0 && numEdgesToFit == 1 && r.length() >= narrowFace {
			mid := math.Round((r.start + r.end) / 2)
			if mid >= openLo && mid <= openHi {
				coords = []float64{mid}
			}
		}
		if visibleHorizontally {
			for _, val := range coords {
				if err := guard.step(); err != nil {
					return nil, err
				}
				nodeAEntry, err := guard.newDerivedNode(geo.NewPoint(0, val))
				if err != nil {
					return nil, err
				}
				nodeBEntry, err := guard.newDerivedNode(geo.NewPoint(0, val))
				if err != nil {
					return nil, err
				}
				if err := guard.step(); err != nil {
					return nil, err
				}
				tunnel := NewTunnel(NewTunnelEntry(nodeA, nodeAEntry), NewTunnelEntry(nodeB, nodeBEntry))
				if nodeA.TopLeft.X > nodeB.TopLeft.X {
					tunnel.EntryA.OVGNode.Point.X = nodeA.TopLeft.X
					tunnel.EntryB.OVGNode.Point.X = nodeB.TopLeft.X + nodeB.Width
				} else {
					tunnel.EntryA.OVGNode.Point.X = nodeA.TopLeft.X + nodeA.Width
					tunnel.EntryB.OVGNode.Point.X = nodeB.TopLeft.X
				}
				tunnels = append(tunnels, tunnel)
				numEdgesToFit--
			}
		} else {
			for _, val := range coords {
				if err := guard.step(); err != nil {
					return nil, err
				}
				nodeAEntry, err := guard.newDerivedNode(geo.NewPoint(val, 0))
				if err != nil {
					return nil, err
				}
				nodeBEntry, err := guard.newDerivedNode(geo.NewPoint(val, 0))
				if err != nil {
					return nil, err
				}
				if err := guard.step(); err != nil {
					return nil, err
				}
				tunnel := NewTunnel(NewTunnelEntry(nodeA, nodeAEntry), NewTunnelEntry(nodeB, nodeBEntry))
				if nodeA.TopLeft.Y > nodeB.TopLeft.Y {
					tunnel.EntryA.OVGNode.Point.Y = nodeA.TopLeft.Y
					tunnel.EntryB.OVGNode.Point.Y = nodeB.TopLeft.Y + nodeB.Height
				} else {
					tunnel.EntryA.OVGNode.Point.Y = nodeA.TopLeft.Y + nodeA.Height
					tunnel.EntryB.OVGNode.Point.Y = nodeB.TopLeft.Y
				}
				tunnels = append(tunnels, tunnel)
				numEdgesToFit--
			}
		}
	}
	return tunnels, nil
}

func buildTunnels(g *layoutgraph.Graph, guard *ovgBuildGuard) ([]*Tunnel, error) {
	return buildTunnelsWithObstacles(g, g.Nodes, guard)
}

func buildTunnelsWithObstacles(g *layoutgraph.Graph, obstacles []*layoutgraph.Node, guard *ovgBuildGuard) ([]*Tunnel, error) {
	if err := guard.check(); err != nil {
		return nil, err
	}
	out := make([]*Tunnel, 0)
	specialNodes := map[*layoutgraph.Node]struct{}{}
	for _, c := range g.Clusters {
		if err := guard.step(); err != nil {
			return nil, err
		}
		for _, cn := range c.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			specialNodes[cn] = struct{}{}
		}
	}
	for n := range g.NodeToTree {
		if err := guard.step(); err != nil {
			return nil, err
		}
		specialNodes[n] = struct{}{}
	}

	searched := make(map[*layoutgraph.Node]map[*layoutgraph.Node]bool)
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if _, ok := specialNodes[n]; ok {
			continue
		}
		if n.IsTable() {
			// no tunnels for tables
			continue
		}
		if _, ok := searched[n]; !ok {
			searched[n] = make(map[*layoutgraph.Node]bool)
		}
		for _, e := range n.Edges {
			if err := guard.step(); err != nil {
				return nil, err
			}
			adj := n.Adjacent(e)
			if adj == n || (adj.IsTable() && tableHasColumnEdge(adj)) {
				continue
			}
			if _, ok := specialNodes[adj]; ok {
				continue
			}
			if _, ok := searched[adj]; !ok {
				searched[adj] = make(map[*layoutgraph.Node]bool)
			}
			if _, ok := searched[n][adj]; ok {
				continue
			}
			searched[n][adj] = true
			searched[adj][n] = true

			tunnels, err := buildTunnelsBetweenWithObstacles(obstacles, n, adj, guard)
			if err != nil {
				return nil, err
			}
			out = append(out, tunnels...)
		}
	}

	return out, nil
}

func tableHasColumnEdge(n *layoutgraph.Node) bool {
	if n == nil || !n.IsTable() {
		return false
	}
	for _, e := range n.Edges {
		if e != nil && e.HasTableColumn() {
			return true
		}
	}
	return false
}
