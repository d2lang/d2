package routing

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// A track has the same start and end in every occupied row or column.
// Prove that property from the placed boxes. A spanning cell, an inset
// or a free-positioned obstacle can invalidate the shortcut.
type gridAxis struct {
	starts []float64
	ends   map[float64]float64
}

func (axis *gridAxis) add(start, end float64) bool {
	if axis.ends == nil {
		axis.ends = make(map[float64]float64)
	}
	if old, ok := axis.ends[start]; ok {
		return old == end
	}
	axis.starts = append(axis.starts, start)
	axis.ends[start] = end
	return true
}

// Each key identifies one clear gap between consecutive tracks.
func (axis *gridAxis) gaps(guard *routeWorkGuard) (map[float64]float64, error) {
	if err := guard.reserveSort(len(axis.starts)); err != nil {
		return nil, err
	}
	xsort.Ordered(axis.starts)
	next := make(map[float64]float64, len(axis.starts))
	for i := 1; i < len(axis.starts); i++ {
		if err := guard.step(); err != nil {
			return nil, err
		}
		prev, start := axis.starts[i-1], axis.starts[i]
		end := axis.ends[prev]
		if end > start {
			return nil, nil
		}
		if end < start {
			next[end] = start
		}
	}
	return next, nil
}

// Between immediate neighbors a line stays inside one row or one
// column and crosses only their common gap. No perpendicular line
// can enter that strip. Check the entire selection before changing a
// route so mixed diagrams still go through the visibility graph.
func tryAdjacentGridRoutes(g *layoutgraph.Graph, edges []*layoutgraph.Edge, guard *routeWorkGuard) (bool, error) {
	if len(edges) == 0 || len(edges) != len(g.Edges) || !edges[0].From.GridCell || edges[0].From.Container != nil || !edges[0].To.GridCell {
		return false, nil
	}
	var x, y gridAxis
	occupied := make(map[geo.Point]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		if err := guard.step(); err != nil {
			return false, err
		}
		if !n.GridCell || n.IsContainer() || n.Container != nil || g.NodeToTree[n] != nil || !plainPanelBox(n) || !interiorGridLabel(n) {
			return false, nil
		}
		p := *n.TopLeft
		if occupied[p] || !x.add(p.X, p.X+n.Width) || !y.add(p.Y, p.Y+n.Height) {
			return false, nil
		}
		occupied[p] = true
	}
	cols, err := x.gaps(guard)
	if err != nil || cols == nil {
		return false, err
	}
	rows, err := y.gaps(guard)
	if err != nil || rows == nil {
		return false, err
	}

	type laneGroup struct{ count, used int }
	groups := make(map[unorderedNodePair]laneGroup, len(edges))
	for _, e := range edges {
		if err := guard.step(); err != nil {
			return false, err
		}
		if !automaticGridLink(e) || !canDetourGridEdge(e) {
			return false, nil
		}
		a, b := e.From, e.To
		h := a.TopLeft.Y == b.TopLeft.Y
		gaps := cols
		if !h {
			if a.TopLeft.X != b.TopLeft.X {
				return false, nil
			}
			gaps = rows
		}
		u, v := panelFaces(a, b, h, channelCoordinate(a.TopLeft, h) < channelCoordinate(b.TopLeft, h))
		lo, hi := min(u, v), max(u, v)
		if next, ok := gaps[lo]; !ok || next != hi {
			return false, nil
		}
		src, _ := e.MarkerSize(e.SourceArrowhead)
		dst, _ := e.MarkerSize(e.TargetArrowhead)
		key := adjacentPair(a, b)
		group := groups[key]
		group.count++
		first, last := corridorSideRange(a, !h)
		if group.count > maxParallelGridLinks || last-first < fanMarkerPitch*float64(group.count) || hi-lo < max(fanMarkerPitch, src+dst+2) {
			return false, nil
		}
		groups[key] = group
	}
	if err := guard.add(uint64(len(edges))); err != nil {
		return false, err
	}
	for i, e := range edges {
		if uint64(i)%routeStageContextCheckStride == 0 {
			if err := guard.check(); err != nil {
				return false, err
			}
		}
		a, b := e.From, e.To
		key := adjacentPair(a, b)
		group := groups[key]
		h := a.TopLeft.Y == b.TopLeft.Y
		u, v := panelFaces(a, b, h, channelCoordinate(a.TopLeft, h) < channelCoordinate(b.TopLeft, h))
		first, last := corridorSideRange(a, !h)
		pos := gridLane(first, last, h, group.used, group.count)
		e.Points = []*geo.Point{panelXY(u, pos, h), panelXY(v, pos, h)}
		group.used++
		groups[key] = group
	}
	return true, guard.finish()
}

// Order by screen position so requests and replies use one set of lanes.
func adjacentPair(a, b *layoutgraph.Node) unorderedNodePair {
	if a.TopLeft.X > b.TopLeft.X || a.TopLeft.Y > b.TopLeft.Y {
		return unorderedNodePair{b, a}
	}
	return unorderedNodePair{a, b}
}
