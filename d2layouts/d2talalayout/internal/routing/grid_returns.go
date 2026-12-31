package routing

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

const (
	gridWireGap  = 6                   // centerline spacing between adjacent tracks
	gridFrameGap = detourClearance + 2 // clearance plus two half strokes
)

// A fixed-port turn cannot help a route that leaves a cell on the far
// side of its panel. Look for a clear return through the gap between two
// panels. Only automatic, unlabeled rectangles can take new ports here.
func gridReturn(g *layoutgraph.Graph, e *layoutgraph.Edge, labels []geo.Box, guard *routeWorkGuard) (geo.Route, error) {
	if !panelLink(e) || !canDetourGridEdge(e) || e.Label != nil || !ordinaryRectangle(e.From) || !ordinaryRectangle(e.To) ||
		shortcutBends(e.Points) < 3 || g.NodeToTree[e.From] != nil || g.NodeToTree[e.To] != nil {
		return nil, nil
	}
	first, last := e.Points[0], e.Points[len(e.Points)-1]
	limit := shortcutLength(e.Points) - layoutgraph.MinPortClearance
	if limit <= math.Abs(first.X-last.X)+math.Abs(first.Y-last.Y) {
		return nil, nil
	}
	if dx, dy := panelSeparation(e.From, e.To); min(dx, dy) < 2*fanMarkerPitch {
		return nil, nil
	}
	for _, keepArrival := range [...]bool{false, true} {
		if keepArrival && shortcutBends(e.Points) < 4 {
			break
		}
		for _, cell := range [...]*layoutgraph.Node{e.From, e.To} {
			for _, horizontal := range [...]bool{true, false} {
				path, err := gridReturnAcross(g, e, cell, horizontal, keepArrival, limit, labels, guard)
				if err != nil || path != nil {
					return path, err
				}
			}
		}
	}
	return nil, nil
}

// Work in coordinates along and across the gap. Leave one cell through
// the side, then enter the other on its face toward the gap. Try the
// midpoint first, leaving a lane beside each frame for a crowded gap.
func gridReturnAcross(g *layoutgraph.Graph, e *layoutgraph.Edge, a *layoutgraph.Node,
	horizontal, keepArrival bool, limit float64, labels []geo.Box, guard *routeWorkGuard,
) (geo.Route, error) {
	b := a.Adjacent(e)
	ac, bc := a.Center(), b.Center()
	u, v := channelCoordinate(ac, horizontal), channelCoordinate(bc, horizontal)
	m, n := channelCoordinate(ac, !horizontal), channelCoordinate(bc, !horizontal)
	start, end := panelFaces(a.Container, b.Container, !horizontal, m < n)
	if (end-start)*(n-m) <= 0 || math.Abs(end-start) < 2*fanMarkerPitch {
		return nil, nil
	}
	outside, inside := corridorSideRange(b, horizontal)
	if inside-outside < 2*fanMarkerPitch {
		return nil, nil
	}
	if u < v {
		outside, inside = inside, outside
	}
	exit, _ := panelFaces(a, b, horizontal, u < v)
	_, entry := panelFaces(a, b, !horizontal, m < n)
	wall, _ := panelFaces(a.Container, b.Container, horizontal, u < v)
	step := math.Copysign(fanMarkerPitch, n-m)
	var tip *geo.Point
	ports := []float64{panelPort(v, outside), panelPort(v, inside), v}
	if keepArrival {
		// When the facing side is occupied, preserve the existing
		// side attachment and turn just beyond the panel instead.
		var lead *geo.Point
		tip, lead = fanEndpoint(e, b)
		if channelCoordinate(tip, horizontal) != outside || channelCoordinate(tip, !horizontal) != channelCoordinate(lead, !horizontal) {
			return nil, nil
		}
		_, outer := panelFaces(a.Container, b.Container, horizontal, u > v)
		ports = []float64{outer + math.Copysign(gridWireGap, v-u)}
	}
	// A surrounding frame can have a nearer usable lane than
	// the midpoint of the two panel margins.
	rim := start
	if frame := a.Container.Container; frame != nil && frame != b.Container && !b.IsDescendantOf(frame) {
		rim, _ = panelFaces(frame, b, !horizontal, m < n)
		if (rim-end)*(start-rim) <= 0 {
			rim = start
		}
	}
	xy := func(x, y float64) *geo.Point { return panelXY(x, y, horizontal) }
	// Try the panel margin first. A marker may need the last clear
	// track inside the frame, or a neighboring wire may occupy the
	// outside track. Scan outward up to one ordinary channel plus a gap.
	inset := math.Copysign(gridWireGap, v-u)
	turns := [3 + int(segmentSpacingBuffer)/gridWireGap]float64{
		(exit + wall) / 2, wall + inset, wall - math.Copysign(gridFrameGap, v-u),
	}
	for i := 3; i < len(turns); i++ {
		turns[i] = wall + float64(i-1)*inset
	}
	lanes := [...]float64{
		(start + end) / 2, start + step, end - step,
		(3*start + end) / 4, (start + 3*end) / 4,
		start + math.Copysign(gridWireGap, step), rim + math.Copysign(gridFrameGap, step),
	}
	for _, turn := range turns {
		for _, port := range ports {
			if (port-turn)*(turn-exit) <= 0 {
				continue
			}
			for _, lane := range lanes {
				if (lane-start)*(end-lane) <= 0 {
					continue
				}
				if err := guard.step(); err != nil {
					return nil, err
				}
				path := geo.Route{xy(exit, m), xy(turn, m), xy(turn, lane), xy(port, lane), xy(port, entry)}
				if keepArrival {
					path[4] = xy(port, channelCoordinate(tip, !horizontal))
					path = append(path, tip)
				}
				if e.From != a {
					slices.Reverse(path)
				}
				if shortcutLength(path) >= limit || !gridEndsFit(e, path) || !shortcutOrthogonal(path) {
					continue
				}
				ok, err := gridReturnClear(g, e, path, labels, guard)
				if err != nil {
					return nil, err
				}
				if ok {
					return path, nil
				}
			}
		}
	}
	return nil, nil
}

func gridReturnClear(g *layoutgraph.Graph, e *layoutgraph.Edge, path geo.Route, labels []geo.Box, guard *routeWorkGuard) (bool, error) {
	shortcut := gridShortcut{edge: e, points: path, kind: gridMovedPorts}
	if ok, err := gridShortcutClear(g, shortcut, guard.limit, guard); err != nil || !ok {
		return false, err
	}
	// New tips must leave enough face space for an adjacent marker,
	// even if the shafts by themselves would fit side by side.
	p := panelPlan{guard: guard, remaining: guard.limit - guard.used}
	for i, n := range [...]*layoutgraph.Node{e.From, e.To} {
		if tip, _ := p.gridTipConflict(n, e, path[(len(path)-1)*i], fanMarkerPitch/2); tip != nil || p.err != nil || p.remaining == 0 {
			return false, p.err
		}
	}
	if ok, err := gridMarkersClear(e, path[0], path[1], path[len(path)-1], path[len(path)-2], g.Nodes, nil, &routeLabelBoxes{boxes: labels}, guard); err != nil || !ok {
		return false, err
	}
	return shortcutPathClear(g, e, path, labels, false, true, guard)
}
