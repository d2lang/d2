package routing

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// A straight route can cross a title when there is no room to bend
// between the header and the first row. Try the adjacent gutter instead,
// turning directly onto the side of the cell. Keep the title in its slot.
func tryTitleApproach(g *layoutgraph.Graph, e *layoutgraph.Edge, labels *routeLabelBoxes, guard *routeWorkGuard) error {
	if e.IsCurve || e.KeepExplicit || e.Points[0].X != e.Points[1].X ||
		!ordinaryRectangle(e.From) || !ordinaryRectangle(e.To) || e.From.Container == e.To.Container {
		return nil
	}
	above, cell := e.From, e.To
	reverse := e.Points[0].Y > e.Points[1].Y
	if reverse {
		above, cell = cell, above
	}
	title, ok := nodeLabelObstacleBox(cell.Container)
	if !ok || !cell.Container.GridFrame || !segmentIntersectsBox(e.Points[0], e.Points[1], &title) {
		return nil
	}
	// Walk from each edge of the title toward the corresponding gutter.
	// Use the narrower of the two clear approaches first.
	x0, x1 := cell.TopLeft.X, cell.TopLeft.X+cell.Width
	y := math.Round(cell.TopLeft.Y + cell.Height/2)
	y0 := above.TopLeft.Y + above.Height
	if y-y0 < layoutgraph.MinPortClearance {
		return nil
	}
	type lane struct{ x, tip float64 }
	left := lane{math.Min(x0-layoutgraph.MinPortClearance, math.Floor(title.TopLeft.X)-1), x0}
	right := lane{math.Max(x1+layoutgraph.MinPortClearance, math.Ceil(title.TopLeft.X+title.Width)+1), x1}
	if right.x-x1 < x0-left.x {
		left, right = right, left
	}
	frame := cell.Container
	cx := math.Round(above.TopLeft.X + above.Width/2)
	mid := math.Round((frame.TopLeft.Y + y0) / 2)
	tip := math.Round((x0 + x1) / 2)
	for i, path := range []lane{left, right,
		{frame.TopLeft.X - layoutgraph.MinPortClearance, tip},
		{frame.TopLeft.X + frame.Width + layoutgraph.MinPortClearance, tip},
	} {
		x := path.x
		var points []*geo.Point
		if x >= above.TopLeft.X+layoutgraph.MinPortClearance && x <= above.TopLeft.X+above.Width-layoutgraph.MinPortClearance {
			points = append(points, geo.NewPoint(x, y0))
		} else if mid-y0 >= layoutgraph.MinArrowheadClearance && math.Abs(cx-x) >= layoutgraph.MinPortClearance {
			// A fitted source may be narrower than the title.
			points = append(points, geo.NewPoint(cx, y0), geo.NewPoint(cx, mid), geo.NewPoint(x, mid))
		} else {
			// With no space for a bend between panels, leave from the side.
			sx, sy := above.TopLeft.X, math.Round(above.TopLeft.Y+above.Height/2)
			if x > cx {
				sx += above.Width
			}
			if math.Abs(sx-x) < layoutgraph.MinPortClearance || (x-sx)*(sx-cx) <= 0 {
				continue
			}
			points = append(points, geo.NewPoint(sx, sy), geo.NewPoint(x, sy))
		}
		if i < 2 {
			points = append(points, geo.NewPoint(x, y), geo.NewPoint(path.tip, y))
		} else {
			// A title spanning both gutters may only leave the far side
			// accessible. A lower row will block this candidate.
			bottom := frame.TopLeft.Y + frame.Height + layoutgraph.MinPortClearance
			points = append(points, geo.NewPoint(x, bottom), geo.NewPoint(tip, bottom), geo.NewPoint(tip, cell.TopLeft.Y+cell.Height))
		}
		if reverse {
			slices.Reverse(points)
		}
		trial := *e
		trial.Points = points
		clear, err := changedRouteIsClear(g, &trial, e.Points, false, guard)
		if err != nil {
			return err
		}
		if !clear {
			continue
		}
		for i := 1; i < len(points); i++ {
			hits, err := labels.segmentLabelHitCount(points[i-1], points[i], e, 0, false, guard)
			if err != nil {
				return err
			}
			if hits > 0 {
				clear = false
				break
			}
			for _, other := range g.Edges {
				if other == e || other.IsInvisible {
					continue
				}
				if err := guard.add(uint64(len(other.Points) + 1)); err != nil {
					return err
				}
				for j := 1; j < len(other.Points); j++ {
					if shortcutSegmentsMeet(points[i-1], points[i], other.Points[j-1], other.Points[j]) {
						clear = false
						break
					}
				}
			}
		}
		if clear {
			e.Points = points
			return nil
		}
	}
	return nil
}
