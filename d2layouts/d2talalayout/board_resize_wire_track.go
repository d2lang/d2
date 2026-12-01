package d2talalayout

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Project the two held sets of lanes onto the entire transition. Starting
// each projection at its held route lets a temporary detour disappear as
// soon as the moving obstacle clears; it cannot accumulate extra elbows.
func routeResizeSequence(ctx context.Context, start, end *d2graph.Graph, plans []map[*d2graph.Object]*geo.Box) bool {
	frames := end.TweenFrames
	if len(frames) < 2 {
		return true
	}
	first, last := resizeObjectIndex(start), resizeObjectIndex(end)
	anchorHalf := func(i int) bool { return i*2 < len(frames) }
	anchors := func(i int) map[string]*d2graph.Object {
		if anchorHalf(i) {
			return first
		}
		return last
	}
	entry, exit := resizeWirePoses(start), resizeWirePoses(end)
	forward, backward := make([]map[string]resizeWirePose, len(frames)+1), make([]map[string]resizeWirePose, len(frames)+1)
	forward[0], backward[0], forward[len(frames)], backward[len(frames)] = entry, entry, exit, exit
	if entry == nil || exit == nil {
		return false
	}
	from, to := newResizeReference(ctx, start), newResizeReference(ctx, end)
	if from == nil || to == nil {
		return false
	}
	solver := newResizeSolver(ctx, start)
	if solver == nil {
		return false
	}
	nodeLabels := make([]map[string]*string, len(frames))
	nodeIcons := make([]map[string]*string, len(frames))
	fwdDetours := make(map[layoutgraph.EntityID]*resizeEdgeSnapshot)
	bwdDetours := make(map[layoutgraph.EntityID]*resizeEdgeSnapshot)

	// Check whether start and end already share identical carried corridors on
	// every edge so frames that need no backward deviation can skip the second solve.
	for i := 1; i < len(frames); i++ {
		if ctx.Err() != nil {
			return false
		}
		// At 60 fps, cubic ease-in-out and settle margins frequently produce
		// consecutive samples with identical box geometry and visibility.
		if i > 1 && anchorHalf(i) == anchorHalf(i-1) && sameResizeFrameGeometry(frames[i-1], plans[i-1], frames[i], plans[i]) {
			forward[i] = clonePosesWithOpacity(forward[i-1], frames[i])
			backward[i] = clonePosesWithOpacity(backward[i-1], frames[i])
			nodeLabels[i], nodeIcons[i] = nodeLabels[i-1], nodeIcons[i-1]
			continue
		}
		var ok bool
		forward[i], nodeLabels[i], nodeIcons[i], ok = solver.solve(ctx, from, frames[i], plans[i], anchors(i), fwdDetours)
		if !ok {
			return false
		}
		if carriedMatchesForward(solver, to, forward[i]) {
			backward[i] = forward[i]
			continue
		}
		backward[i], _, _, ok = solver.solve(ctx, to, frames[i], plans[i], anchors(i), bwdDetours)
		if !ok {
			return false
		}
	}

	// Parallel and reciprocal connections share the router's port assignments.
	// Change them together so one wire cannot occupy the other's lane.
	groups := make(map[[2]string][]string)
	for _, wire := range start.Edges {
		src, dst := wire.Src.AbsID(), wire.Dst.AbsID()
		g := [2]string{min(src, dst), max(src, dst)}
		groups[g] = append(groups[g], wire.AbsID())
	}
	cuts := make(map[[2]string]int, len(groups))
	for g, ids := range groups {
		if ctx.Err() != nil {
			return false
		}
		cuts[g] = resizeWireCut(ids, forward, backward)
	}

	// Assemble each sample's winning poses. Whenever a frame mixes forward
	// groups and backward groups whose routes differ, re-check caption clearance
	// on that hybrid combination so no wire passes through another group's label.
	for i := 1; i < len(frames); i++ {
		if ctx.Err() != nil {
			return false
		}
		selected := make(map[string]resizeWirePose, len(start.Edges))
		usedForward, usedBackward := false, false
		for g, ids := range groups {
			useFwd := i < cuts[g]
			for _, id := range ids {
				fp, bp := forward[i][id], backward[i][id]
				if useFwd {
					selected[id] = fp
					if !sameResizePoints(fp.route, bp.route) {
						usedForward = true
					}
				} else {
					selected[id] = bp
					if !sameResizePoints(fp.route, bp.route) {
						usedBackward = true
					}
				}
			}
		}
		if usedForward && usedBackward {
			if !solver.repairHybridLabels(ctx, from.baseline, from, frames[i], plans[i], anchors(i), selected) {
				return false
			}
		}
		applyResizeSample(frames[i], plans[i], nodeLabels[i], nodeIcons[i], selected)
	}
	return true
}

func sameResizeFrameGeometry(a *d2graph.Graph, planA map[*d2graph.Object]*geo.Box, b *d2graph.Graph, planB map[*d2graph.Object]*geo.Box) bool {
	if len(a.Objects) != len(b.Objects) || len(a.Edges) != len(b.Edges) {
		return false
	}
	indexA := resizeObjectIndex(a)
	for _, ob := range b.Objects {
		oa := indexA[ob.AbsID()]
		if oa == nil || continuityHidden(oa.Style) != continuityHidden(ob.Style) {
			return false
		}
		ba, bb := planA[oa], planB[ob]
		if ba == nil || bb == nil || ba.Width != bb.Width || ba.Height != bb.Height || !ba.TopLeft.Equals(bb.TopLeft) {
			return false
		}
	}
	edgesA := continuityEdges(a)
	for _, eb := range b.Edges {
		ea := edgesA[eb.AbsID()]
		if ea == nil || continuityHidden(ea.Style) != continuityHidden(eb.Style) {
			return false
		}
	}
	return true
}

func clonePosesWithOpacity(src map[string]resizeWirePose, frame *d2graph.Graph) map[string]resizeWirePose {
	out := make(map[string]resizeWirePose, len(src))
	edges := continuityEdges(frame)
	for id, p := range src {
		p.opacity = 1
		if e := edges[id]; e != nil && e.Style.Opacity != nil {
			p.opacity, _ = strconv.ParseFloat(e.Style.Opacity.Value, 64)
		}
		out[id] = p
	}
	return out
}

// carriedMatchesForward reports whether carrying every wire from the destination
// reference produces the exact same routes and label anchors as the forward pass.
func carriedMatchesForward(solver *resizeSolver, to *resizeReference, fwd map[string]resizeWirePose) bool {
	for _, e := range solver.trial.Edges {
		old := to.lanes[e.ID]
		if old == nil || len(old.Points) < 2 {
			return false
		}
		route := resizeBoardWire(old, e)
		if route == nil {
			return false
		}
		absID := solver.absIDByEdgeID[e.ID]
		fp := fwd[absID]
		pts := make([]*geo.Point, 0, len(route))
		reversed := solver.reversedEdge[e.ID]
		for i := range route {
			idx := i
			if reversed {
				idx = len(route) - 1 - i
			}
			pt := route[idx]
			if len(pts) > 0 && pt.Equals(pts[len(pts)-1]) {
				continue
			}
			pts = append(pts, pt.Copy())
		}
		pts = distinctResizePoints(pts)
		if !sameResizePoints(pts, fp.route) {
			return false
		}
		if old.Label != nil {
			toEdge := to.edges[absID]
			if !sameOptString(toEdge.LabelPosition, fp.label) || !sameOptFloat(toEdge.LabelPercentage, fp.percentage) {
				return false
			}
		}
	}
	return true
}

func sameOptString(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func sameOptFloat(a, b *float64) bool {
	return a == b || a != nil && b != nil && *a == *b
}

type resizeWirePose struct {
	route      []*geo.Point
	label      *string
	percentage *float64
	landmarks  [11]geo.Point
	tangents   [2]geo.Vector
	opacity    float64
}

func buildResizeWirePose(e *d2graph.Edge, route []*geo.Point, lblPos *string, lblPct *float64) (resizeWirePose, bool) {
	r := geo.Route(route)
	p := resizeWirePose{route: route, label: lblPos, percentage: lblPct, opacity: 1}
	if e.Style.Opacity != nil {
		p.opacity, _ = strconv.ParseFloat(e.Style.Opacity.Value, 64)
	}
	for i := 1; i < len(r); i++ {
		if r[i].Equals(r[i-1]) {
			r = slices.CompactFunc(slices.Clone(r), func(a, b *geo.Point) bool { return a.Equals(b) })
			break
		}
	}
	if len(r) < 2 {
		return resizeWirePose{}, false
	}
	length := r.Length()
	for i := 0; i < 10; i++ {
		a, _ := r.GetPointAtDistance(float64(i) * length / 9)
		p.landmarks[i] = *a
	}
	p.landmarks[10] = p.landmarks[5]
	if lblPos != nil && e.Label.Value != "" {
		fraction := 0.
		if lblPct != nil {
			fraction = *lblPct
		}
		caption, _ := label.FromString(*lblPos).GetPointOnRoute(r, 2, fraction, float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))
		if caption != nil {
			p.landmarks[10] = *caption
		}
	}
	n := len(r)
	p.tangents = [2]geo.Vector{r[0].VectorTo(r[1]).Unit(), r[n-2].VectorTo(r[n-1]).Unit()}
	return p, true
}

func resizeWirePoses(g *d2graph.Graph) map[string]resizeWirePose {
	poses := make(map[string]resizeWirePose, len(g.Edges))
	for _, e := range g.Edges {
		p, ok := buildResizeWirePose(e, e.Route, e.LabelPosition, e.LabelPercentage)
		if !ok {
			return nil
		}
		poses[e.AbsID()] = p
	}
	return poses
}

func resizeWireJump(a, b resizeWirePose) float64 {
	weight := min(a.opacity, b.opacity)
	if weight <= 0 {
		return 0
	}
	largest := 0.
	for i, q := range a.landmarks {
		p := b.landmarks[i]
		largest = max(largest, math.Hypot(p.X-q.X, p.Y-q.Y))
	}
	// Changing the angle of a tip is visible even on a short final run.
	for i, t := range a.tangents {
		u := b.tangents[i]
		largest += 32 * (1 - min(1, t[0]*u[0]+t[1]*u[1]))
	}
	return weight * largest * largest
}

func resizeWireCut(ids []string, f, b []map[string]resizeWirePose) int {
	jump := func(a, b map[string]resizeWirePose) float64 {
		sum := 0.
		for _, id := range ids {
			sum += resizeWireJump(a[id], b[id])
		}
		return sum
	}
	last := len(f) - 1
	// Near a held board, keep its still-clear corridor. A small
	// preference avoids paying two intermediate jumps simply to divide
	// one necessary switch between substantially different port faces.
	preference := func(i int) float64 {
		return 0.15 * jump(f[i], b[i]) * float64(last-2*i) / float64(last)
	}
	right := 0.
	for i := 1; i < last; i++ {
		right += max(0., preference(i))
	}
	for i := 2; i <= last; i++ {
		right += jump(b[i-1], b[i])
	}
	left, best, cut := 0., math.Inf(1), 1
	for i := 1; i <= last; i++ {
		cost := left + jump(f[i-1], b[i]) + right
		if cost < best || cost == best && math.Abs(float64(i*2-last)) < math.Abs(float64(cut*2-last)) {
			best, cut = cost, i
		}
		if i < last {
			left += jump(f[i-1], f[i]) + max(0., -preference(i))
			right -= jump(b[i], b[i+1]) + max(0., preference(i))
		}
	}
	return cut
}
