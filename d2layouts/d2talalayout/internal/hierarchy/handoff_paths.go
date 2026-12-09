package hierarchy

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

const lanePad = 36

type handoffSlot struct {
	n                  *layoutgraph.Node
	in, out            []*handoffSlot
	rank, pending, row int
	pitch, dy          float64
	group              int
}

func laneHead(n *layoutgraph.Node) float64 {
	if n.Label != nil {
		return n.Label.Height + 26
	}
	return lanePad
}

func laneGap(a, b *layoutgraph.Node) float64 {
	_, _, bottom, _ := a.OuterVisualMargins()
	top, _, _, _ := b.OuterVisualMargins()
	res := a.Height/2 + bottom + 40 + top + b.Height/2
	lca := a.NearestSharedAncestor(b)
	for p := a.Container; p != lca; p = p.Container {
		res += lanePad
	}
	for p := b.Container; p != lca; p = p.Container {
		res += laneHead(p)
	}
	return math.Ceil(res)
}

// Each fan of sibling endpoints occupies a symmetric band about its hub.
// When the endpoints belong to different frames, keep only the primary
// continuation on the same row. Let the frames constrain all other rows.
func fanOffset(peer *handoffSlot, peers []*handoffSlot) (float64, bool) {
	if len(peers) == 1 {
		return 0, true
	}
	var pitch float64
	for _, p := range peers {
		if p.n.Container != peers[0].n.Container {
			return 0, peer == peers[0]
		}
		pitch = max(pitch, p.pitch)
	}
	return (float64(slices.Index(peers, peer)) - float64(len(peers)-1)/2) * pitch, true
}

// PlaceHandoffPaths ranks leaves across frame boundaries. Each link between
// consecutive ranks imposes a relative offset on its ends. Merge consistent
// offsets into rigid rows, then separate those rows in declaration order.
func PlaceHandoffPaths(g *layoutgraph.Graph, order map[layoutgraph.EntityID]int) bool {
	if len(g.Nodes) > MaxGroupedHandoffItems || len(g.Edges) > MaxGroupedHandoffItems || !g.Direction(nil).IsHorizontal() {
		return false
	}
	var slots, queue []*handoffSlot
	nodes := make(map[*layoutgraph.Node]*handoffSlot)
	for _, n := range g.Nodes {
		if n.FixedTopLeft != nil || n.Sequence != nil || n.RigidSize || n.IsClass() || n.IsTable() || n.Icon != nil || n.Is3D || n.TopLeft == nil {
			return false
		}
		if n.IsContainer() {
			if n.DesiredWidth != nil || n.DesiredHeight != nil || n.IsMultiple || len(n.Edges) > 0 || (n.ShapeType() != "" && n.ShapeType() != shape.SQUARE_TYPE) {
				return false
			}
			if n.Label != nil {
				n.Label.Position = label.InsideTopCenter
				n.Label.FixPosition()
			}
			continue
		}
		if n.IsInvisible || len(n.Edges) == 0 {
			return false
		}
		top, _, bottom, _ := n.OuterVisualMargins()
		slot := &handoffSlot{n: n, pitch: math.Ceil(n.Height + top + bottom + 52)}
		slots = append(slots, slot)
		nodes[n] = slot
	}
	less := func(a, b *handoffSlot) int { return cmp.Compare(order[a.n.ID], order[b.n.ID]) }
	xsort.Func(slots, less)
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok || nodes[a] == nil || nodes[b] == nil || a == b || e.IsInvisible || e.IsCurve || e.HasTableColumn() || e.HasNestedAnchor() || e.IsNestedProxy ||
			e.MovingIcon.Footprint != 0 || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
			return false
		}
		u, v := nodes[a], nodes[b]
		if slices.Contains(u.out, v) {
			return false
		}
		u.out = append(u.out, v)
		v.in = append(v.in, u)
		v.pending++
	}
	interior := 0
	for _, u := range slots {
		if u.pending == 0 {
			queue = append(queue, u)
		}
		if len(u.in) > 0 && len(u.out) > 0 {
			interior++
		}
	}
	if interior < 2 {
		return false
	}
	cols := make([][]*handoffSlot, 0)
	for i := 0; i < len(queue); i++ {
		u := queue[i]
		for len(cols) <= u.rank {
			cols = append(cols, nil)
		}
		for _, v := range u.out {
			v.rank = max(v.rank, u.rank+1)
			v.pending--
			if v.pending == 0 {
				queue = append(queue, v)
			}
		}
	}
	if len(queue) != len(slots) || len(cols) < 3 {
		return false
	}
	for _, u := range slots {
		cols[u.rank] = append(cols[u.rank], u)
	}
	// Sweep once from input to output. Every successor block sees its
	// predecessor order even when its declarations are interleaved. A split
	// keeps source order among siblings. No inversion between unrelated
	// declarations can displace a straight continuation.
	for _, col := range cols {
		weight := func(n *handoffSlot) int {
			sum := 0
			for _, p := range n.in {
				sum += p.row
			}
			return sum
		}
		xsort.StableFunc(col, func(a, b *handoffSlot) int {
			return cmp.Compare(weight(a)*len(b.in), weight(b)*len(a.in))
		})
		for i, n := range col {
			n.row = i
		}
	}
	byRow := func(a, b *handoffSlot) int { return cmp.Compare(a.row, b.row) }
	// A one-to-one continuation carries its predecessor's pitch forward.
	// This lets e.g. a captioned source stay level with a smaller sibling
	// at the next fan-in.
	for _, u := range queue {
		xsort.Func(u.in, byRow)
		xsort.Func(u.out, byRow)
		for _, v := range u.out {
			if v.rank != u.rank+1 || len(v.in) > 1 && len(u.out) > 1 {
				return false
			}
			if len(v.in) == 1 && len(u.out) == 1 {
				v.pitch = max(u.pitch, v.pitch)
			}
		}
	}
	offsets := handoffRows(slots, cols)
	if offsets == nil {
		return false
	}
	placeHandoffColumns(g, nodes, cols, offsets)
	for _, e := range g.Edges {
		if !routeHandoff(g, e, nodes) {
			return false
		}
	}
	return true
}

// Solve equality constraints first. The bounded relaxation below then
// moves a whole equivalence class together to fit all of its columns.
func handoffRows(slots []*handoffSlot, cols [][]*handoffSlot) []float64 {
	groups := 0
	for _, start := range slots {
		if start.group != 0 {
			continue
		}
		groups++
		start.group = groups
		todo := []*handoffSlot{start}
		for j := 0; j < len(todo); j++ {
			u := todo[j]
			for _, peers := range [][]*handoffSlot{u.in, u.out} {
				for _, v := range peers {
					back := v.out
					if u.rank < v.rank {
						back = v.in
					}
					a, ok := fanOffset(v, peers)
					b, ok2 := fanOffset(u, back)
					if !ok || !ok2 {
						continue
					}
					y := u.dy + a - b
					if v.group != 0 {
						if v.group != groups || v.dy != y {
							return nil
						}
						continue
					}
					v.group = groups
					v.dy = y
					todo = append(todo, v)
				}
			}
		}
	}
	// Each adjacent pair imposes a minimum distance between the two
	// groups. Compute the full frame and label clearances only once.
	type gap struct {
		a, b  int
		delta float64
	}
	var gaps []gap
	for _, col := range cols {
		for i := 1; i < len(col); i++ {
			a, b := col[i-1], col[i]
			gaps = append(gaps, gap{a.group, b.group, a.dy + laneGap(a.n, b.n) - b.dy})
		}
	}
	offsets := make([]float64, groups+1)
	for pass := 0; pass <= groups; pass++ {
		moved := false
		for _, g := range gaps {
			if y := offsets[g.a] + g.delta; y > offsets[g.b] {
				// A positive cycle means the column orders disagree.
				if g.a == g.b || pass == groups {
					return nil
				}
				offsets[g.b] = y
				moved = true
			}
		}
		if !moved {
			break
		}
	}
	return offsets
}

// Allocate horizontal space for the caption and every frame crossed,
// then measure the enclosing frames from the inside out.
func placeHandoffColumns(g *layoutgraph.Graph, nodes map[*layoutgraph.Node]*handoffSlot, cols [][]*handoffSlot, offsets []float64) {
	x := make([]float64, len(cols))
	for _, e := range g.Edges {
		a, b, _ := e.DirectedEndpoints()
		lca := a.NearestSharedAncestor(b)
		dx := (a.Width+b.Width)/2 + 2*lanePad
		if e.Label != nil {
			dx += e.Label.Width + 32
		}
		for n := a.Container; n != lca; n = n.Container {
			dx += lanePad
		}
		for n := b.Container; n != lca; n = n.Container {
			dx += lanePad
		}
		x[nodes[b].rank] = max(x[nodes[b].rank], dx)
	}
	for i, col := range cols {
		if i > 0 {
			x[i] += x[i-1]
		}
		for _, u := range col {
			cx := x[i]
			if g.Direction(nil) == geo.Left {
				cx = -cx
			}
			n := u.n
			n.TopLeft = geo.NewPoint(math.Round(cx-n.Width/2), math.Round(offsets[u.group]+u.dy-n.Height/2))
		}
	}
	var wrap func(*layoutgraph.Node)
	wrap = func(n *layoutgraph.Node) {
		left, top, right, bottom := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, kid := range g.Containers[n] {
			if kid.IsContainer() {
				wrap(kid)
			}
			t, r, b, l := kid.OuterVisualMargins()
			left = min(left, kid.TopLeft.X-l)
			right = max(right, kid.TopLeft.X+kid.Width+r)
			top = min(top, kid.TopLeft.Y-t)
			bottom = max(bottom, kid.TopLeft.Y+kid.Height+b)
		}
		n.TopLeft = geo.NewPoint(left-lanePad, top-laneHead(n))
		n.Width = right - left + 2*lanePad
		n.Height = bottom - top + laneHead(n) + lanePad
		if n.Label != nil && n.Width < n.Label.Width+40 {
			extra := n.Label.Width + 40 - n.Width
			n.TopLeft.X -= math.Floor(extra / 2)
			n.Width += extra
		}
	}
	for _, n := range g.Containers[nil] {
		if n.IsContainer() {
			wrap(n)
		}
	}
}

// A single turning column fits one arm above and one below a straight
// continuation. Turn beyond the outermost intervening frame of the hub,
// so each branch crosses its walls once, perpendicular to their sides.
func routeHandoff(g *layoutgraph.Graph, e *layoutgraph.Edge, nodes map[*layoutgraph.Node]*handoffSlot) bool {
	a, b, _ := e.DirectedEndpoints()
	u, v := nodes[a], nodes[b]
	if len(u.out) > 3 || len(v.in) > 3 {
		return false
	}
	left, right := a, b
	if a.TopLeft.X > b.TopLeft.X {
		left, right = b, a
	}
	from := geo.NewPoint(left.TopLeft.X+left.Width, math.Round(left.Center().Y))
	to := geo.NewPoint(right.TopLeft.X, math.Round(right.Center().Y))
	points := []*geo.Point{from, to}
	if math.Abs(from.Y-to.Y) <= 1 {
		to.Y = from.Y
	} else {
		hub, arm, peers := u, v, u.out
		if len(v.in) > 1 {
			hub, arm, peers = v, u, v.in
		}
		at, other := from, to
		sign := 1.
		if hub.n == right {
			at, other = to, from
			sign = -1
		}
		if len(peers) < 2 {
			return false
		}
		slot := float64(slices.Index(peers, arm)) - float64(len(peers)-1)/2
		room := (hub.n.Height - 40) / float64(len(peers)-1)
		if slices.ContainsFunc(peers, func(p *handoffSlot) bool { return p.n.Container != peers[0].n.Container }) {
			// fanOffset aligns the first arm. A second consecutive turn
			// below it would share the first turn's vertical segment.
			if len(peers) > 2 {
				return false
			}
			slot = float64(slices.Index(peers, arm))
			room /= 2
		}
		if room < layoutgraph.MinPortClearance {
			return false
		}
		at.Y += math.Round(slot * min(lanePad, room))
		if math.Abs(at.Y-other.Y) < 30 || math.Abs(at.Y-hub.n.Center().Y) > hub.n.Height/2-18 {
			return false
		}
		// Titles and wider siblings can push a wall past the port. Keep
		// the turning column between the visible frames on both sides,
		// including frames in other rows spanned by the vertical leg.
		lo, hi := from.X+lanePad, to.X-lanePad
		lca := a.NearestSharedAncestor(b)
		const pad = layoutgraph.MinRouteNodeClearance
		leftX, rightX := left.Center().X, right.Center().X
		for frame := range g.Containers {
			if frame == nil || frame == lca || frame.TopLeft.Y >= max(from.Y, to.Y)+pad ||
				frame.TopLeft.Y+frame.Height <= min(from.Y, to.Y)-pad {
				continue
			}
			x0, x1 := frame.TopLeft.X, frame.TopLeft.X+frame.Width
			if x0 <= leftX && x1 < rightX {
				lo = max(lo, x1+pad)
			}
			if x1 >= rightX && x0 > leftX {
				hi = min(hi, x0-pad)
			}
		}
		if hi < lo {
			return false
		}
		bnd := hub.n
		for bnd.Container != lca {
			bnd = bnd.Container
		}
		x := bnd.TopLeft.X
		if sign > 0 {
			x += bnd.Width
		}
		x = min(hi, max(lo, x+sign*(lanePad+2)))
		points = []*geo.Point{from, geo.NewPoint(x, from.Y), geo.NewPoint(x, to.Y), to}
	}
	if e.From != left {
		slices.Reverse(points)
	}
	e.Points = points
	if e.Label != nil {
		if e.Label.PositionFixed() {
			return false
		}
		e.Label.Position = label.Unset
		e.LabelPercentage = 0
	}
	return true
}
