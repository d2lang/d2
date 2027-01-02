package hierarchy

import (
	"cmp"
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// VisibilityBound constrains the separation of two positions in a
// bar-visibility drawing. It represents each box by its interval perpendicular
// to flow. A straight wire is possible wherever both endpoint faces contain
// its coordinate. Solve for the boxes AND the wires: aligning box centers
// first can needlessly rule out an entire face's worth of straight ports.
type VisibilityBound struct {
	From, To int
	Gap      float64 // position[To] >= position[From] + Gap
}

type visibilityNode struct {
	cross, depth, inset float64
	measured            *layoutgraph.Node
	level, order        int
	in, out             []int
}

func (n visibilityNode) flexibleWidth(horizontal bool) bool {
	if n.measured.Shape.AspectRatio1() || n.measured.RigidSize {
		return false
	}
	if horizontal {
		return n.measured.DesiredHeight == nil
	}
	return n.measured.DesiredWidth == nil
}

// A row contains real boxes and the zero-width lanes that pass between them.
// Each lane uses the same coordinate variable along its entire edge.
type visibilityItem struct {
	variable int
	center   float64
}

// Cross the intermediate rank where the previous orthogonal route crossed it.
// Keeping that left-to-right order gives the candidate an unobstructed embedding.
func visibilityCrossing(guard *limits.WorkGuard, route []*geo.Point, along float64, horizontal bool) (float64, bool, error) {
	for j := 1; j < len(route); j++ {
		if err := guard.Step(); err != nil {
			return 0, false, err
		}
		p, q := route[j-1], route[j]
		if horizontal {
			if p.Y == q.Y && p.X != q.X && min(p.X, q.X) <= along && along <= max(p.X, q.X) {
				return p.Y, true, nil
			}
		} else if p.X == q.X && p.Y != q.Y && min(p.Y, q.Y) <= along && along <= max(p.Y, q.Y) {
			return p.X, true, nil
		}
	}
	return 0, false, nil
}

// An interior lane's caption occupies space between neighboring wires. Outer
// captions can face away from the bundle. Keep a marker pitch at minimum.
func visibilityPitch(face []int, position int, edges []*layoutgraph.Edge, horizontal bool) float64 {
	if position <= 1 {
		return layoutgraph.MinArrowheadClearance
	}
	caption := edges[face[position-1]].Label
	if caption == nil {
		return layoutgraph.MinArrowheadClearance
	}
	width := caption.Width
	if horizontal {
		width = caption.Height
	}
	return max(layoutgraph.MinArrowheadClearance, math.Ceil(width)+2*label.PADDING+2)
}

// VisibilityCoordinates finds the minimum extent satisfying all separation
// constraints. Longest distances in the forward and reversed constraint
// graphs give the earliest and latest feasible coordinates in that extent.
// Their midpoint is feasible too, and centers unconstrained ports and boxes.
func VisibilityCoordinates(guard *limits.WorkGuard, count int, bounds []VisibilityBound) ([]float64, error) {
	extremum := func(reverse bool) ([]float64, error) {
		dist := make([]float64, count)
		for range count {
			if err := guard.Add(int64(len(bounds))); err != nil {
				return nil, err
			}
			changed := false
			for _, b := range bounds {
				a, z := b.From, b.To
				if reverse {
					a, z = z, a
				}
				if next := dist[a] + b.Gap; next > dist[z] {
					dist[z] = next
					changed = true
				}
			}
			if !changed {
				return dist, nil
			}
		}
		return nil, nil // positive cycle: this ordering cannot be drawn straight
	}
	low, err := extremum(false)
	if err != nil || low == nil || low[count-1] > limits.MaxGraphSize {
		return nil, err
	}
	high, err := extremum(true)
	if err != nil || high == nil {
		return nil, err
	}
	span := low[count-1]
	for i := range low {
		// Every bound is integral, so flooring both sides preserves it.
		low[i] = math.Floor((low[i] + span - high[i]) / 2)
	}
	return low, nil
}

// StraightVisibility places an entire flat hierarchy when the faces and
// ordering admit a zero-bend solution. Edges spanning several ranks reserve
// a clear interval on each intervening row. Containers, nonrectangular ports
// and endpoint decorations use the general router.
func StraightVisibility(ctx context.Context, g, measured *layoutgraph.Graph, corner map[layoutgraph.EntityID]float64) (*layoutgraph.Graph, error) {
	guard, err := limits.NewWorkGuard(ctx, "HierarchyVisibility", 2_000_000)
	if err != nil {
		return nil, err
	}
	if len(g.Nodes) == 0 || len(g.Edges) == 0 || g.Nodes[0].Hierarchy == nil {
		return g, nil
	}
	h := g.Nodes[0].Hierarchy
	if h.LevelCount <= 0 || h.LevelCount > len(g.Nodes) {
		return g, nil
	}
	horizontal := IsHorizontal(g.Nodes)
	dir := g.Direction(nil)
	reverse := dir == geo.Top || dir == geo.Left
	nodes := make([]visibilityNode, len(g.Nodes))
	index := make(map[*layoutgraph.Node]int, len(nodes))
	rows := make([][]visibilityItem, h.LevelCount)
	throughOrder := make([]map[int]int, h.LevelCount)
	rowCenter := make([]float64, h.LevelCount)
	depths := make([]float64, len(rows))
	byID := make(map[layoutgraph.EntityID]*layoutgraph.Node, len(measured.Nodes))
	for _, n := range measured.Nodes {
		byID[n.ID] = n
	}
	gaps := make([]float64, len(rows))
	var canImprove, canStraighten bool
	for i, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if n.Hierarchy != h || n.Container != nil || n.IsContainer() || n.FixedTopLeft != nil || len(n.Nears) != 0 || n.IsInvisible || n.Is3D || n.IsMultiple ||
			n.ShapeType() != shape.SQUARE_TYPE && n.ShapeType() != shape.REAL_SQUARE_TYPE ||
			n.Label != nil && n.Label.Position.IsOutside() || n.Icon != nil && n.Icon.Position.IsOutside() {
			return g, nil
		}
		m := byID[n.ID]
		if m == nil || m.Width < 2 || m.Height < 2 || n.Shape.AspectRatio1() && m.Width != m.Height {
			return g, nil
		}
		// The general prescaler reserves space on every side. In a visibility
		// drawing each terminal has an explicit coordinate on one face, so
		// start at the measured size and extend only a face that needs more room.
		canImprove = canImprove || m.Width < n.Width || m.Height < n.Height
		cross, depth := m.Width, m.Height
		if horizontal {
			cross, depth = depth, cross
		}
		level := n.HierarchyLevel()
		nodes[i] = visibilityNode{cross: cross, depth: depth, level: level, inset: corner[n.ID], measured: m}
		center := n.Center()
		transverse, along := center.X, center.Y
		if horizontal {
			transverse, along = center.Y, center.X
		}
		rowCenter[level] = along
		gaps[level] = layoutgraph.ConnectedNodeGap
		rows[level] = append(rows[level], visibilityItem{i, transverse})
		depths[level] = max(depths[level], depth)
		index[n] = i
	}
	for i, e := range g.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		a, b := index[e.From], index[e.To]
		if nodes[a].level > nodes[b].level {
			a, b = b, a
		}
		if nodes[b].level == nodes[a].level || e.IsCurve || e.IsInvisible || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return g, nil
		}
		for l := nodes[a].level + 1; l < nodes[b].level; l++ {
			cross, ok, err := visibilityCrossing(guard, e.Points, rowCenter[l], horizontal)
			if err != nil {
				return nil, err
			}
			if !ok {
				return g, nil
			}
			rows[l] = append(rows[l], visibilityItem{len(nodes) + i, cross})
			if throughOrder[l] == nil {
				throughOrder[l] = make(map[int]int)
			}
		}
		nodes[a].out = append(nodes[a].out, i)
		nodes[b].in = append(nodes[b].in, i)
		canStraighten = canStraighten || len(e.Points) > 2
		space := float64(layoutgraph.ConnectedNodeGap)
		if e.Label != nil {
			labelDepth := e.Label.Height
			if horizontal {
				labelDepth = e.Label.Width
			}
			space = max(space, math.Ceil(labelDepth)+2*layoutgraph.MinPortClearance)
		}
		gaps[nodes[a].level] = max(gaps[nodes[a].level], space)
	}
	if !canImprove && !canStraighten {
		return g, nil
	}
	nv := len(nodes) + len(g.Edges) + 2
	left, right := nv-2, nv-1
	// Try authored order first. The crossing-minimized incumbent order is
	// another feasible embedding when the declarations interleave branches.
	for pass := 0; pass < 3; pass++ {
		// Prefer a solution at the measured size in either available order.
		// Only the last attempt can add face length to eliminate bends.
		stretch := pass == 2
		if stretch && !canStraighten {
			break
		}
		enlarged := false
		var bounds []VisibilityBound
		for l, row := range rows {
			if pass >= 1 || throughOrder[l] != nil {
				xsort.SharedStableFunc(row, func(a, b visibilityItem) int { return cmp.Compare(a.center, b.center) })
			}
			for order, item := range row {
				if item.variable < len(nodes) {
					nodes[item.variable].order = order
				} else {
					throughOrder[l][item.variable] = order
				}
			}
		}
		var rowCenters []float64
		if stretch {
			rowCenters = compactVisibilityCenters(rows, nodes, horizontal)
		}
		for i := range nodes {
			n := &nodes[i]
			n.cross = n.measured.Width
			if horizontal {
				n.cross = n.measured.Height
			}
			maxStretched := n.cross + max(min(n.cross, n.depth), layoutgraph.MinFaceGrowthBudget)
			if err := guard.Add(int64(len(n.in) + len(n.out) + 1)); err != nil {
				return nil, err
			}
			for _, face := range [][]int{n.in, n.out} {
				neighbor := func(j int) int {
					e := g.Edges[j]
					other := index[e.From]
					if other == i {
						other = index[e.To]
					}
					level := nodes[other].level
					if level == n.level+1 || level == n.level-1 {
						return nodes[other].order
					}
					if level > n.level {
						return throughOrder[n.level+1][len(nodes)+j]
					}
					return throughOrder[n.level-1][len(nodes)+j]
				}
				xsort.StableFunc(face, func(a, b int) int { return cmp.Or(cmp.Compare(neighbor(a), neighbor(b)), cmp.Compare(a, b)) })
				if len(face) > 1 && n.flexibleWidth(horizontal) {
					isThrough := func(j int) bool {
						e := g.Edges[j]
						other := index[e.From]
						if other == i {
							other = index[e.To]
						}
						dl := nodes[other].level - n.level
						return dl > 1 || dl < -1
					}
					ends := 2 * max(layoutgraph.MinArrowheadClearance/2, math.Ceil(n.inset))
					needed := ends
					for p := 1; p < len(face); p++ {
						pitch := visibilityPitch(face, p, g.Edges, horizontal)
						if isThrough(face[p-1]) != isThrough(face[p]) {
							pitch = max(pitch, layoutgraph.MinArrowheadClearance/2+layoutgraph.NodeGap)
						}
						needed += pitch
					}
					n.cross = max(n.cross, needed)
					if stretch {
						span := singlePortSpan(n.level, face, g.Edges, index, nodes, rowCenters)
						// A stretched hub must reach both peer centers with the same
						// corner setback the final fan router uses.
						width := min(maxStretched, span+2*max(layoutgraph.FanCornerInset, math.Ceil(n.inset)))
						// One short side of extra face is the budget. Beyond that
						// a compact labeled box begins to read as a spanning bar.
						if span+ends <= maxStretched && width > n.cross {
							n.cross = width
							enlarged = true
						}
					}
				}
			}
			for _, face := range [][]int{n.in, n.out} {
				// A single port sits on the centerline. A shared face can
				// slide each port while keeping arrowheads apart.
				center := math.Floor(n.cross / 2)
				inset := min(center, max(layoutgraph.MinArrowheadClearance/2, math.Ceil(n.inset)))
				lo, hi := inset, math.Floor(n.cross)-inset
				if len(face) == 1 {
					lo, hi = center, center
				}
				for p, e := range face {
					v := len(nodes) + e
					bounds = append(bounds, VisibilityBound{i, v, lo}, VisibilityBound{v, i, -hi})
					if p > 0 {
						bounds = append(bounds, VisibilityBound{len(nodes) + face[p-1], v, visibilityPitch(face, p, g.Edges, horizontal)})
					}
				}
			}
		}
		for _, row := range rows {
			var prevWidth float64
			for order, item := range row {
				var width float64
				if item.variable < len(nodes) {
					width = math.Ceil(nodes[item.variable].cross)
				}
				bounds = append(bounds, VisibilityBound{left, item.variable, 0}, VisibilityBound{item.variable, right, width})
				if order > 0 {
					bounds = append(bounds, VisibilityBound{row[order-1].variable, item.variable, prevWidth + layoutgraph.NodeGap})
				}
				prevWidth = width
			}
		}
		if stretch && !enlarged {
			break
		}
		pos, err := VisibilityCoordinates(guard, nv, bounds)
		if err != nil {
			return nil, err
		}
		if pos == nil {
			continue
		}
		trial, err := layoutgraph.Clone(ctx, g)
		if err != nil {
			return nil, err
		}
		along := make([]float64, len(rows))
		for l := 1; l < len(rows); l++ {
			along[l] = along[l-1] + depths[l-1] + gaps[l-1]
		}
		end := len(along) - 1
		extent := along[end] + depths[end]
		if extent > limits.MaxGraphSize {
			return g, nil
		}
		point := func(c, d float64) *geo.Point {
			if reverse {
				d = extent - d
			}
			if horizontal {
				return geo.NewPoint(d, c)
			}
			return geo.NewPoint(c, d)
		}
		for i, n := range trial.Nodes {
			v := nodes[i]
			n.Width, n.Height = v.cross, v.depth
			if horizontal {
				n.Width, n.Height = v.depth, v.cross
			}
			if n.FontSize != nil && v.measured.FontSize != nil {
				*n.FontSize = *v.measured.FontSize
			}
			if n.Label != nil && v.measured.Label != nil {
				n.Label.Width, n.Label.Height = v.measured.Label.Width, v.measured.Label.Height
			}
			d := along[v.level] + math.Floor((depths[v.level]-v.depth)/2)
			if reverse {
				d += v.depth
			}
			n.TopLeft = point(pos[i], d)
		}
		for i, e := range trial.Edges {
			tip := func(n, neighbor *layoutgraph.Node) *geo.Point {
				v := nodes[index[n]]
				d := along[v.level] + math.Floor((depths[v.level]-v.depth)/2)
				if neighbor.HierarchyLevel() > v.level {
					d += v.depth
				}
				return point(pos[len(nodes)+i], d)
			}
			from, to := g.Edges[i].From, g.Edges[i].To
			e.Points = []*geo.Point{tip(from, to), tip(to, from)}
		}
		return trial, ctx.Err()
	}
	return g, ctx.Err()
}

// compactVisibilityCenters measures the smallest interval occupied by a row,
// including the clear lanes that pass through it. Single-port neighbors attach
// at their center, so their separation is a lower bound on the required face.
func compactVisibilityCenters(rows [][]visibilityItem, nodes []visibilityNode, horizontal bool) []float64 {
	centers := make([]float64, len(nodes))
	for _, row := range rows {
		pos := 0.
		for _, item := range row {
			if item.variable < len(nodes) {
				n := nodes[item.variable].measured
				width := n.Width
				if horizontal {
					width = n.Height
				}
				centers[item.variable] = pos + math.Floor(width/2)
				pos += math.Ceil(width)
			}
			pos += layoutgraph.NodeGap
		}
	}
	return centers
}

func singlePortSpan(level int, face []int, edges []*layoutgraph.Edge, index map[*layoutgraph.Node]int, nodes []visibilityNode, centers []float64) float64 {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, id := range face {
		e := edges[id]
		i := index[e.From]
		if nodes[i].level == level {
			i = index[e.To]
		}
		peer := nodes[i]
		if !(peer.level == level+1 && len(peer.in) == 1 || peer.level == level-1 && len(peer.out) == 1) {
			continue
		}
		lo = min(lo, centers[i])
		hi = max(hi, centers[i])
	}
	return max(0, hi-lo)
}
