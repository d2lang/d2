package placementcost

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

const diamondCornerCongestionWeight = 0.75

func isDiamondLeaf(n *layoutgraph.Node) bool {
	return n != nil && n.TopLeft != nil && !n.IsContainer() && n.IsDiamond()
}

// diamondCardinalEdgeAdjustment models the 4-corner attachment geometry of a
// diamond when two nodes overlap on a cardinal axis. Unlike rectangles, a
// diamond cannot accept an arbitrary straight line through its sloped walls:
// only its centered Top/Bottom/Left/Right vertices are valid anchors.
func diamondCardinalEdgeAdjustment(
	edgeDir geo.Orientation,
	a, b *layoutgraph.Node,
	turnCost func() float64,
) (nodeVal, adjVal *geo.Point, extraCost float64, ok bool) {
	nv, av, extra, ok := diamondCardinalEdgeAdjustmentValues(edgeDir, a, b, turnCost)
	if !ok {
		return nil, nil, 0, false
	}
	return &nv, &av, extra, true
}

func diamondCardinalEdgeAdjustmentValues(
	edgeDir geo.Orientation,
	a, b *layoutgraph.Node,
	turnCost func() float64,
) (nodeVal, adjVal geo.Point, extraCost float64, ok bool) {
	aDiamond := isDiamondLeaf(a)
	bDiamond := isDiamondLeaf(b)
	if !aDiamond && !bDiamond {
		return geo.Point{}, geo.Point{}, 0, false
	}
	const faceInset = 5.0
	switch edgeDir {
	case geo.Top, geo.Bottom:
		aCX := a.TopLeft.X + a.Width/2
		bCX := b.TopLeft.X + b.Width/2
		var aY, bY float64
		if edgeDir == geo.Top {
			aY = a.TopLeft.Y + a.Height
			bY = b.TopLeft.Y
		} else {
			aY = a.TopLeft.Y
			bY = b.TopLeft.Y + b.Height
		}
		delta := math.Abs(aCX - bCX)
		if aDiamond && bDiamond {
			nodeVal = geo.Point{X: aCX, Y: aY}
			adjVal = geo.Point{X: bCX, Y: bY}
			if delta > layoutgraph.AxisAlignmentTolerance {
				extraCost = delta + turnCost()
			}
			return nodeVal, adjVal, extraCost, true
		}
		dCX := aCX
		other := b
		if bDiamond {
			dCX = bCX
			other = a
		}
		oLeft, oRight := other.TopLeft.X, other.TopLeft.X+other.Width
		if dCX >= oLeft+faceInset && dCX <= oRight-faceInset {
			nodeVal = geo.Point{X: dCX, Y: aY}
			adjVal = geo.Point{X: dCX, Y: bY}
			if delta > layoutgraph.AxisAlignmentTolerance {
				extraCost = 0.5 * delta
			}
			return nodeVal, adjVal, extraCost, true
		}
		oClamped := math.Max(oLeft, math.Min(oRight, dCX))
		if aDiamond {
			nodeVal = geo.Point{X: dCX, Y: aY}
			adjVal = geo.Point{X: oClamped, Y: bY}
		} else {
			nodeVal = geo.Point{X: oClamped, Y: aY}
			adjVal = geo.Point{X: dCX, Y: bY}
		}
		return nodeVal, adjVal, delta + turnCost(), true

	case geo.Left, geo.Right:
		aCY := a.TopLeft.Y + a.Height/2
		bCY := b.TopLeft.Y + b.Height/2
		var aX, bX float64
		if edgeDir == geo.Left {
			aX = a.TopLeft.X + a.Width
			bX = b.TopLeft.X
		} else {
			aX = a.TopLeft.X
			bX = b.TopLeft.X + b.Width
		}
		delta := math.Abs(aCY - bCY)
		if aDiamond && bDiamond {
			nodeVal = geo.Point{X: aX, Y: aCY}
			adjVal = geo.Point{X: bX, Y: bCY}
			if delta > layoutgraph.AxisAlignmentTolerance {
				extraCost = delta + turnCost()
			}
			return nodeVal, adjVal, extraCost, true
		}
		dCY := aCY
		other := b
		if bDiamond {
			dCY = bCY
			other = a
		}
		oTop, oBottom := other.TopLeft.Y, other.TopLeft.Y+other.Height
		if dCY >= oTop+faceInset && dCY <= oBottom-faceInset {
			nodeVal = geo.Point{X: aX, Y: dCY}
			adjVal = geo.Point{X: bX, Y: dCY}
			if delta > layoutgraph.AxisAlignmentTolerance {
				extraCost = 0.5 * delta
			}
			return nodeVal, adjVal, extraCost, true
		}
		oClamped := math.Max(oTop, math.Min(oBottom, dCY))
		if aDiamond {
			nodeVal = geo.Point{X: aX, Y: dCY}
			adjVal = geo.Point{X: bX, Y: oClamped}
		} else {
			nodeVal = geo.Point{X: aX, Y: oClamped}
			adjVal = geo.Point{X: bX, Y: dCY}
		}
		return nodeVal, adjVal, delta + turnCost(), true
	}
	return geo.Point{}, geo.Point{}, 0, false
}

// diamondCornerQuadrant maps a neighbor's center relative to a diamond onto
// one of the diamond's four corner sectors (0=Top, 1=Left, 2=Bottom, 3=Right),
// scaled by the diamond's half-axes so sector boundaries follow its sloped edges.
func diamondCornerQuadrant(d, nbr *layoutgraph.Node) int {
	dx := (nbr.TopLeft.X + nbr.Width/2) - (d.TopLeft.X + d.Width/2)
	dy := (nbr.TopLeft.Y + nbr.Height/2) - (d.TopLeft.Y + d.Height/2)
	if dx == 0 && dy == 0 {
		return -1
	}
	rx := math.Max(d.Width/2, 1)
	ry := math.Max(d.Height/2, 1)
	if math.Abs(dx)/rx >= math.Abs(dy)/ry {
		if dx >= 0 {
			return 3
		}
		return 1
	}
	if dy >= 0 {
		return 2
	}
	return 0
}

// diamondCornerCongestionCost penalizes placing multiple same-container
// neighbors in the same corner quadrant of a small-degree diamond, encouraging
// placement to distribute decision branches across distinct corners.
func diamondCornerCongestionCost(node *layoutgraph.Node, s *edgeScratch) float64 {
	if node == nil || s == nil || node.TopLeft == nil || len(node.Edges) == 0 ||
		len(s.nRepl) < len(node.Edges) || len(s.aRepl) < len(node.Edges) ||
		node.Cluster != nil || node.Sequence != nil || node.HerdAssignment != nil ||
		node.IsContainer() {
		return 0
	}
	excess := 0
	if isDiamondLeaf(node) && len(node.Edges) >= 2 && len(node.Edges) <= 8 {
		var seen [8]*layoutgraph.Node
		seenCount := 0
		var counts [4]int
		for i, e := range node.Edges {
			if e.IsInvisible || e.From == e.To || e.HasTableColumn() || s.nRepl[i] != node {
				continue
			}
			adj := s.aRepl[i]
			if adj == nil || adj.TopLeft == nil || adj.Container != node.Container {
				continue
			}
			dup := false
			for j := 0; j < seenCount; j++ {
				if seen[j] == adj {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			seen[seenCount] = adj
			seenCount++
			if q := diamondCornerQuadrant(node, adj); q >= 0 {
				counts[q]++
			}
		}
		for _, c := range counts {
			if c > 1 {
				excess += c - 1
			}
		}
	}

	// Also let a moving neighbor feel congestion on an adjacent diamond so
	// placing branches around an already-placed diamond spreads them across
	// unoccupied corners.
	var seenDiamonds [8]*layoutgraph.Node
	seenDiamondCount := 0
	for i, e := range node.Edges {
		if e.IsInvisible || e.From == e.To || e.HasTableColumn() || s.nRepl[i] != node {
			continue
		}
		d := s.aRepl[i]
		if !isDiamondLeaf(d) || d.Container != node.Container ||
			d.Cluster != nil || d.Sequence != nil || d.HerdAssignment != nil ||
			len(d.Edges) < 2 || len(d.Edges) > 8 {
			continue
		}
		dupDiamond := false
		for j := 0; j < seenDiamondCount; j++ {
			if seenDiamonds[j] == d {
				dupDiamond = true
				break
			}
		}
		if dupDiamond {
			continue
		}
		if seenDiamondCount >= len(seenDiamonds) {
			break
		}
		seenDiamonds[seenDiamondCount] = d
		seenDiamondCount++
		myQ := diamondCornerQuadrant(d, node)
		if myQ < 0 {
			continue
		}
		var seenOther [8]*layoutgraph.Node
		seenOtherCount := 0
		for _, de := range d.Edges {
			if de.IsInvisible || de.From == de.To || de.HasTableColumn() {
				continue
			}
			other := d.Adjacent(de)
			if other == nil || other == node || other == d || other.TopLeft == nil || other.Container != d.Container {
				continue
			}
			dup := false
			for j := 0; j < seenOtherCount; j++ {
				if seenOther[j] == other {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			seenOther[seenOtherCount] = other
			seenOtherCount++
			if diamondCornerQuadrant(d, other) == myQ {
				excess++
			}
		}
	}

	if excess == 0 {
		return 0
	}
	return node.Graph.TurnCost() * diamondCornerCongestionWeight * float64(excess)
}
