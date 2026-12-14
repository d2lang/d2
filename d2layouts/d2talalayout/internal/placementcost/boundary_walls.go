package placementcost

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// boundaryWallCost scores both:
//  1. node's own exposure to its assigned cross-container walls (wall pull,
//     corridor visibility, and avoiding being trapped behind sibling edges), and
//  2. whether node's candidate position seals off any sibling's wall corridor
//     (so unanchored neighbors like SATA IF or SEEPROM avoid blocking a
//     through-bridge like Memory & I/O Bridge).
//
// It is active only when WallBounds.Active is set during an interface-anchored
// Pass-2 placement trial.
func boundaryWallCost(node *layoutgraph.Node, includeSizes bool, graphTurnCost func() float64, scratch *corridorScratch) float64 {
	if node == nil || node.TopLeft == nil || node.Graph == nil || !node.Graph.WallBounds.Active {
		return 0
	}
	siblings := node.Graph.Nodes
	if len(siblings) < 2 {
		return 0
	}

	cost := 0.0
	if node.BoundaryWalls != 0 {
		cost += selfBoundaryWallCost(node, siblings, includeSizes, graphTurnCost, scratch)
	}
	if includeSizes {
		// Penalize node if its position blocks any wall-anchored sibling's corridor
		// OR if one of node's incident edges cuts directly across a wall-anchored
		// sibling's exit path.
		tc := graphTurnCost()
		for _, other := range siblings {
			if other == nil || other == node || other.BoundaryWalls == 0 || other.TopLeft == nil || other.IsInvisible {
				continue
			}
			cost += siblingCorridorPenalty(other, siblings, tc, scratch)
		}
	}
	return cost
}

func selfBoundaryWallCost(node *layoutgraph.Node, siblings []*layoutgraph.Node, includeSizes bool, graphTurnCost func() float64, scratch *corridorScratch) float64 {
	mask := node.BoundaryWalls
	otherMinX, otherMinY := math.Inf(1), math.Inf(1)
	otherMaxX, otherMaxY := math.Inf(-1), math.Inf(-1)
	hasOther := false

	// Also track bounds of siblings NOT sharing the same wall so multiple
	// same-wall nodes (e.g. DRAM + EDRAM on WallBottom) stay compactly attached
	// to the interior instead of ratcheting each other outward into empty void.
	intMinX, intMinY := math.Inf(1), math.Inf(1)
	intMaxX, intMaxY := math.Inf(-1), math.Inf(-1)
	hasInt := false

	hasTop, hasBot := mask.Has(layoutgraph.WallTop), mask.Has(layoutgraph.WallBottom)
	hasLeft, hasRight := mask.Has(layoutgraph.WallLeft), mask.Has(layoutgraph.WallRight)

	for _, s := range siblings {
		if s == nil || s == node || s.TopLeft == nil || s.IsInvisible {
			continue
		}
		hasOther = true
		sx0, sy0 := s.TopLeft.X, s.TopLeft.Y
		sx1, sy1 := sx0, sy0
		if includeSizes {
			sx1 += s.Width
			sy1 += s.Height
		}
		if sx0 < otherMinX {
			otherMinX = sx0
		}
		if sy0 < otherMinY {
			otherMinY = sy0
		}
		if sx1 > otherMaxX {
			otherMaxX = sx1
		}
		if sy1 > otherMaxY {
			otherMaxY = sy1
		}
		if s.BoundaryWalls&mask == 0 {
			hasInt = true
			if sx0 < intMinX {
				intMinX = sx0
			}
			if sy0 < intMinY {
				intMinY = sy0
			}
			if sx1 > intMaxX {
				intMaxX = sx1
			}
			if sy1 > intMaxY {
				intMaxY = sy1
			}
		}
	}
	if !hasOther {
		return 0
	}

	if !includeSizes {
		cost := 0.0
		nx, ny := node.TopLeft.X, node.TopLeft.Y
		if hasTop && !hasBot {
			if d := ny - otherMinY; d > 0 {
				cost += 0.75 * d
			}
		} else if hasBot && !hasTop {
			if d := otherMaxY - ny; d > 0 {
				cost += 0.75 * d
			}
		}
		if hasLeft && !hasRight {
			if d := nx - otherMinX; d > 0 {
				cost += 0.75 * d
			}
		} else if hasRight && !hasLeft {
			if d := otherMaxX - nx; d > 0 {
				cost += 0.75 * d
			}
		}
		return cost
	}

	tc := graphTurnCost()
	cost := 0.0
	nx0, ny0 := node.TopLeft.X, node.TopLeft.Y
	nx1, ny1 := nx0+node.Width, ny0+node.Height

	// Compactness penalty if a single-wall node drifts far away from the
	// interior siblings (prevents 200px+ vertical slack above bottom-wall rows).
	const compactSlack = 80.0
	if hasInt {
		if hasBot && !hasTop {
			if gap := ny0 - intMaxY; gap > compactSlack {
				cost += 1.5 * (gap - compactSlack)
			}
		} else if hasTop && !hasBot {
			if gap := intMinY - ny1; gap > compactSlack {
				cost += 1.5 * (gap - compactSlack)
			}
		}
		if hasRight && !hasLeft {
			if gap := nx0 - intMaxX; gap > compactSlack {
				cost += 1.5 * (gap - compactSlack)
			}
		} else if hasLeft && !hasRight {
			if gap := intMinX - nx1; gap > compactSlack {
				cost += 1.5 * (gap - compactSlack)
			}
		}
	}

	addWallPull := func(wall geo.Orientation, shortfall, overshoot float64) {
		if node.HerdAssignment != nil && node.HerdAssignment.Orientation == wall {
			return
		}
		if shortfall > 0 {
			cost += shortfall
		} else if overshoot > 0 {
			cost += 0.5 * overshoot
		}
	}
	if hasTop && !hasBot {
		addWallPull(geo.Top, ny0-otherMinY, otherMinY-ny0)
	} else if hasBot && !hasTop {
		addWallPull(geo.Bottom, otherMaxY-ny1, ny1-otherMaxY)
	}
	if hasLeft && !hasRight {
		addWallPull(geo.Left, nx0-otherMinX, otherMinX-nx0)
	} else if hasRight && !hasLeft {
		addWallPull(geo.Right, otherMaxX-nx1, nx1-otherMaxX)
	}

	cost += siblingCorridorPenalty(node, siblings, tc, scratch)
	return cost
}

type corridorInterval struct{ a, b float64 }

// Each edge scorer visits many positions. Reuse the common case and
// let any overflow go at the end of the face that needed it.
type corridorScratch [16]corridorInterval

func siblingCorridorPenalty(node *layoutgraph.Node, siblings []*layoutgraph.Node, tc float64, scratch *corridorScratch) float64 {
	mask := node.BoundaryWalls
	if mask == 0 || node.TopLeft == nil {
		return 0
	}
	nx0, ny0 := node.TopLeft.X, node.TopLeft.Y
	nx1, ny1 := nx0+node.Width, ny0+node.Height
	cx, cy := (nx0+nx1)/2, (ny0+ny1)/2
	cost := 0.0

	for _, wall := range [...]layoutgraph.WallMask{layoutgraph.WallTop, layoutgraph.WallBottom, layoutgraph.WallLeft, layoutgraph.WallRight} {
		if !mask.Has(wall) {
			continue
		}
		horizontalFace := wall == layoutgraph.WallTop || wall == layoutgraph.WallBottom
		var faceStart, faceEnd float64
		if horizontalFace {
			faceStart, faceEnd = nx0, nx1
		} else {
			faceStart, faceEnd = ny0, ny1
		}
		faceLen := faceEnd - faceStart
		if faceLen <= 1 {
			continue
		}
		blocked := scratch[:0]
		for _, s := range siblings {
			if s == nil || s == node || s.TopLeft == nil || s.IsInvisible {
				continue
			}
			sx0, sy0 := s.TopLeft.X, s.TopLeft.Y
			sx1, sy1 := sx0+s.Width, sy0+s.Height
			var inFront bool
			var lo, hi float64
			switch wall {
			case layoutgraph.WallTop:
				inFront = sy1 <= ny0+1
				lo, hi = sx0, sx1
			case layoutgraph.WallBottom:
				inFront = sy0 >= ny1-1
				lo, hi = sx0, sx1
			case layoutgraph.WallLeft:
				inFront = sx1 <= nx0+1
				lo, hi = sy0, sy1
			case layoutgraph.WallRight:
				inFront = sx0 >= nx1-1
				lo, hi = sy0, sy1
			}
			if !inFront || hi <= faceStart || lo >= faceEnd {
				continue
			}
			if lo < faceStart {
				lo = faceStart
			}
			if hi > faceEnd {
				hi = faceEnd
			}
			blocked = append(blocked, corridorInterval{lo, hi})
		}
		if len(blocked) > 0 {
			if len(blocked) <= len(scratch) {
				for i := 1; i < len(blocked); i++ {
					v := blocked[i]
					j := i - 1
					for j >= 0 && v.a < blocked[j].a {
						blocked[j+1] = blocked[j]
						j--
					}
					blocked[j+1] = v
				}
			} else {
				xsort.Func(blocked, func(x, y corridorInterval) int { return cmp.Compare(x.a, y.a) })
			}
			maxOpen := 0.0
			cur := faceStart
			for _, b := range blocked {
				if b.a > cur {
					if gap := b.a - cur; gap > maxOpen {
						maxOpen = gap
					}
				}
				if b.b > cur {
					cur = b.b
				}
			}
			if faceEnd > cur {
				if gap := faceEnd - cur; gap > maxOpen {
					maxOpen = gap
				}
			}
			const minCorridor = 24.0
			if maxOpen < minCorridor {
				cost += 2.5 * tc
			} else if want := math.Min(48.0, 0.35*faceLen); maxOpen < want {
				cost += 0.75 * tc * (1.0 - maxOpen/want)
			}
		}

		// Check if any internal edge between two other siblings cuts across node's
		// straight exit corridor to wall.
		for _, e := range node.Graph.Edges {
			if e == nil || e.IsInvisible || e.From == nil || e.To == nil {
				continue
			}
			if e.From == node || e.To == node || e.From.TopLeft == nil || e.To.TopLeft == nil {
				continue
			}
			ax, ay := e.From.TopLeft.X+e.From.Width/2, e.From.TopLeft.Y+e.From.Height/2
			bx, by := e.To.TopLeft.X+e.To.Width/2, e.To.TopLeft.Y+e.To.Height/2
			if horizontalFace {
				if math.Abs(bx-ax) <= math.Abs(by-ay) {
					continue
				}
				loX, hiX := math.Min(ax, bx), math.Max(ax, bx)
				if cx <= loX || cx >= hiX {
					continue
				}
				edgeY := ay + (by-ay)*(cx-ax)/(bx-ax)
				if (wall == layoutgraph.WallBottom && edgeY > ny1) || (wall == layoutgraph.WallTop && edgeY < ny0) {
					cost += 2.0 * tc
					break
				}
			} else {
				if math.Abs(by-ay) <= math.Abs(bx-ax) {
					continue
				}
				loY, hiY := math.Min(ay, by), math.Max(ay, by)
				if cy <= loY || cy >= hiY {
					continue
				}
				edgeX := ax + (bx-ax)*(cy-ay)/(by-ay)
				if (wall == layoutgraph.WallRight && edgeX > nx1) || (wall == layoutgraph.WallLeft && edgeX < nx0) {
					cost += 2.0 * tc
					break
				}
			}
		}
	}

	return cost
}
