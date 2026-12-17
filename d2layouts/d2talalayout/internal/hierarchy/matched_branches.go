package hierarchy

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/lazyrand"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

type matchedBranch struct {
	nodes []*layoutgraph.Node
	width float64
}

type matchedBranches struct {
	fork, join *layoutgraph.Node
	lanes      []matchedBranch
}

// HasMatchedBranches recognizes a fan that crosses a frame boundary as a
// matching. Each branch visits the same ranks, but its leaves can differ in
// size and appear in a different order in every rank.
func HasMatchedBranches(g *layoutgraph.Graph) bool {
	return detectMatchedBranches(g) != nil
}

func detectMatchedBranches(g *layoutgraph.Graph) *matchedBranches {
	if g.IsTweenSample || len(g.Containers[nil]) != 2 || len(g.Nodes) > 128 || len(g.Edges) > 256 ||
		(g.Direction(nil) != geo.NONE && g.Direction(nil) != geo.Bottom) {
		return nil
	}
	for _, n := range g.Nodes {
		if n.TopLeft == nil || n.FixedTopLeft != nil || n.RigidSize || n.Sequence != nil ||
			n.IsInvisible || n.Is3D || n.IsMultiple || n.Icon != nil || n.IsClusterVessel() ||
			g.IsSequenceVessel(n) || g.Direction(n) != geo.NONE ||
			(n.ShapeType() != "" && n.ShapeType() != shape.SQUARE_TYPE) {
			return nil
		}
		if n.IsContainer() {
			if n.Container != nil || n.DesiredWidth != nil || n.DesiredHeight != nil {
				return nil
			}
		} else if n.Container == nil || (n.Label != nil && n.Label.Position.IsOutside()) {
			return nil
		}
	}
	in := make(map[*layoutgraph.Node]int)
	out := make(map[*layoutgraph.Node][]*layoutgraph.Edge)
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok || a == b || a.IsContainer() || b.IsContainer() || e.IsInvisible || e.IsCurve ||
			e.KeepExplicit || e.IsNestedProxy || e.HasTableColumn() || e.HasNestedAnchor() ||
			e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			(e.Label != nil && (a.Container == b.Container || e.Label.PositionFixed())) {
			return nil
		}
		out[a] = append(out[a], e)
		in[b]++
	}
	var m matchedBranches
	for _, n := range g.Nodes {
		if n.IsContainer() {
			continue
		}
		switch {
		case in[n] == 0 && len(out[n]) >= 2 && m.fork == nil:
			m.fork = n
		case in[n] >= 2 && len(out[n]) == 0 && m.join == nil:
			m.join = n
		case in[n] != 1 || len(out[n]) != 1:
			return nil
		}
	}
	if m.fork == nil || m.join == nil || m.fork.Container == m.join.Container || len(out[m.fork]) > 24 {
		return nil
	}

	// Walk the fork's outgoing edges in stable order. Count every leaf once
	// to exclude disconnected cycles, and match rank depths on both sides.
	seen := make(map[*layoutgraph.Node]bool)
	split := 0
	for _, e := range out[m.fork] {
		var lane matchedBranch
		before := 0
		for {
			a, b, _ := e.DirectedEndpoints()
			if b == m.join {
				break
			}
			if seen[b] {
				return nil
			}
			seen[b] = true
			if a.Container != b.Container {
				if before != 0 || a == m.fork {
					return nil
				}
				before = len(lane.nodes)
				if e.Label != nil {
					lane.width = max(lane.width, e.Label.Width)
				}
			}
			lane.nodes = append(lane.nodes, b)
			lane.width = max(lane.width, b.Width)
			e = out[b][0]
		}
		if before == 0 || (len(m.lanes) != 0 && (before != split || len(lane.nodes) != len(m.lanes[0].nodes))) {
			return nil
		}
		split = before
		m.lanes = append(m.lanes, lane)
	}
	if len(seen)+4 != len(g.Nodes) { // two frames and two hubs
		return nil
	}
	return &m
}

// PlaceMatchedBranches shares one transverse coordinate system across both
// frames. Contracting the frames first loses the identity of each branch.
// Keep ordinary nested placement for ranks, headers and port clearance.
// The caller must have ruled out authored nears. For wide fans, also
// construct the routes while the lane order is available.
func PlaceMatchedBranches(ctx context.Context, g *layoutgraph.Graph, headers map[*layoutgraph.Node]bool) (placed, routed bool, err error) {
	guard, err := limits.NewWorkGuard(ctx, "Matched branches", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, false, err
	}
	m := detectMatchedBranches(g)
	if m == nil {
		return false, false, nil
	}
	p := nestedPlacement{g: g, guard: guard, random: lazyrand.New(0), headers: headers}
	ok, err := p.rebuild(ctx, nil, geo.Bottom)
	if !ok || err != nil {
		return false, false, err
	}
	var x float64
	for _, lane := range m.lanes {
		for _, n := range lane.nodes {
			n.TopLeft.X = x + (lane.width-n.Width)/2
		}
		x += lane.width + layoutgraph.NodeGap
	}
	width := x - layoutgraph.NodeGap
	for _, hub := range []*layoutgraph.Node{m.fork, m.join} {
		hub.TopLeft.X = (width - hub.Width) / 2
		f := hub.Container
		padding := g.ContainerPadding(f, true)
		f.Width = max(f.Width, width+padding.Left()+padding.Right())
		f.TopLeft.X = (width - f.Width) / 2
	}
	keep, _ := ctx.Value(keepFaceSizesKey{}).(bool)
	routed = m.routeFans(g, keep)
	return true, routed, guard.Finish()
}

// routeFans assigns a distinct port per lane on the two facing hub edges.
// With four or more lanes on each side of the center the ordinary router
// can run out of side ports and hide a terminal. Reserve only the width of
// the fan and a strip for its bends, keeping hub heights unchanged. With
// keep (KeepFaceSizes), it leaves a fan wider than a hub to that router.
func (m *matchedBranches) routeFans(g *layoutgraph.Graph, keep bool) bool {
	n := len(m.lanes)
	if n < 8 {
		return false
	}
	const (
		pitch = layoutgraph.MinPortClearance
		step  = 12.0
		inset = 24.0
	)
	// For unequal lanes, the middle of the frame need not be between the
	// two middle lanes. Center there so each half fans out monotonically.
	mid := (m.lanes[(n-1)/2].nodes[0].Center().X + m.lanes[n/2].nodes[0].Center().X) / 2
	hubs := []*layoutgraph.Node{m.fork, m.join}
	// Keep the outer ports inside the open side range even on very wide hubs.
	portsWidth := pitch * float64(n-1)
	span := max(portsWidth+2*pitch, math.Ceil(portsWidth/(1-2*layoutgraph.SidePortMarginFraction)))
	for _, hub := range hubs {
		f := hub.Container
		half := max(hub.Width, span) / 2
		if hub.DesiredWidth != nil || keep && hub.Width < span || mid-half < f.TopLeft.X+layoutgraph.NodeGap ||
			mid+half > f.TopLeft.X+f.Width-layoutgraph.NodeGap {
			return false
		}
	}
	ports := make(map[*layoutgraph.Node]int, 2*n)
	top, bottom := m.join.TopLeft.Y, m.fork.TopLeft.Y
	for i, lane := range m.lanes {
		a, b := lane.nodes[0], lane.nodes[len(lane.nodes)-1]
		top = min(top, a.TopLeft.Y)
		bottom = max(bottom, b.TopLeft.Y+b.Height)
		ports[a], ports[b] = i, i
	}
	// Move only the hub and its outer frame wall. The interior ranks and
	// the gap between frames retain their measured label clearance.
	gap := 2*inset + step*float64(n/2-1)
	for _, hub := range hubs {
		hub.Width = max(hub.Width, span)
		hub.TopLeft.X = mid - hub.Width/2
		f := hub.Container
		if hub == m.fork {
			extra := max(0.0, gap-(top-hub.TopLeft.Y-hub.Height))
			hub.TopLeft.Y -= extra
			f.TopLeft.Y -= extra
			f.Height += extra
		} else {
			extra := max(0.0, gap-(hub.TopLeft.Y-bottom))
			hub.TopLeft.Y += extra
			f.Height += extra
		}
	}
	// The outermost elbows turn nearest the hub. Each more central path
	// turns one track farther out, clearing the preceding vertical leg.
	for _, e := range g.Edges {
		a, b, _ := e.DirectedEndpoints()
		start := geo.NewPoint(a.Center().X, a.TopLeft.Y+a.Height)
		end := geo.NewPoint(b.Center().X, b.TopLeft.Y)
		var turn float64
		if a == m.fork || b == m.join {
			i := ports[b]
			if b == m.join {
				i = ports[a]
			}
			x := mid + (float64(i)-float64(n-1)/2)*pitch
			d := inset + step*float64(min(i, n-1-i))
			if a == m.fork {
				start.X, turn = x, start.Y+d
			} else {
				end.X, turn = x, end.Y-d
			}
		} else {
			// Remove any floating-point drift between aligned centers.
			end.X = start.X
		}
		if a != e.From {
			start, end = end, start
		}
		if start.X == end.X {
			e.Points = geo.Route{start, end}
		} else {
			e.Points = geo.Route{start, geo.NewPoint(start.X, turn), geo.NewPoint(end.X, turn), end}
		}
	}
	return true
}
