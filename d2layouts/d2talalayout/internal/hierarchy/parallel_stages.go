package hierarchy

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// MayHaveParallelStages cheaply screens for two root terminals in addition
// to at least two top-level frames. All subsequent walks are linear
// in the number of nodes and edges, with at most two neighbors per frame.
func MayHaveParallelStages(g *layoutgraph.Graph) bool {
	// Containers includes the root itself.
	return len(g.Nodes) <= 128 && len(g.Edges) <= 256 && len(g.Containers) >= 3 &&
		len(g.Containers[nil]) == len(g.Containers)+1 && !g.IsTweenSample
}

// ParallelStageCandidate ranks the leaves of parallel chains together. A link
// from stage i to stage i+1 can run forward without placing its entire target
// frame after the source frame. This trial handles a single fork and join, with
// one vertical chain per frame. It works on a fresh copy of the measured input.
func ParallelStageCandidate(ctx context.Context, input *layoutgraph.Graph) (*layoutgraph.Graph, error) {
	if !MayHaveParallelStages(input) {
		return nil, nil
	}
	for _, n := range input.Nodes {
		if n.IsInvisible || n.FixedTopLeft != nil || n.Sequence != nil || n.RigidSize ||
			n.Icon != nil || n.Is3D || n.IsMultiple || n.ShapeType() != "" && n.ShapeType() != shape.SQUARE_TYPE ||
			n.IsContainer() && (n.Container != nil || n.DesiredWidth != nil || n.DesiredHeight != nil) {
			return nil, nil
		}
	}
	for _, e := range input.Edges {
		if !e.IsDirected() || e.IsInvisible || e.IsLoop() || e.IsCurve || e.Label != nil ||
			e.HasTableColumn() || e.HasNestedAnchor() || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.From.IsContainer() || e.To.IsContainer() {
			return nil, nil
		}
	}
	g, err := layoutgraph.Clone(ctx, input)
	if err != nil {
		return nil, err
	}
	plan := parallelStages{}
	if !plan.collect(g) || !plan.place(g) || !plan.route(g) {
		return nil, nil
	}
	return g, ctx.Err()
}

type parallelStages struct {
	source, sink *layoutgraph.Node
	order        []*layoutgraph.Node
	rank         map[*layoutgraph.Node]int
	heights      []float64
}

// collect follows the internal successor relation from the fork. Each
// traversal must exhaust its frame exactly at the join, so disconnected
// leaves, short paths and cycles cannot be mistaken for repeated stages.
func (plan *parallelStages) collect(g *layoutgraph.Graph) bool {
	type node = layoutgraph.Node
	var source, sink *node
	first, next := map[*node]*node{}, map[*node]*node{}
	last := map[*node]*node{}
	var links []*layoutgraph.Edge
	for _, e := range g.Edges {
		a, b, _ := e.DirectedEndpoints()
		switch {
		case a.Container == nil:
			if b.Container == nil || source != nil && source != a || first[b.Container] != nil {
				return false
			}
			source, first[b.Container] = a, b
		case b.Container == nil:
			if sink != nil && sink != b || last[a.Container] != nil {
				return false
			}
			sink, last[a.Container] = b, a
		case a.Container == b.Container:
			if next[a] != nil {
				return false
			}
			next[a] = b
		default:
			links = append(links, e)
		}
	}
	if source == nil || sink == nil || source == sink || len(links) == 0 {
		return false
	}
	rank := map[*node]int{}
	var heights []float64
	var frames []*node
	for _, f := range g.Containers[nil] {
		if f == source || f == sink {
			continue
		}
		n := len(g.Containers[f])
		if n < 2 || heights != nil && n != len(heights) {
			return false
		}
		if heights == nil {
			heights = make([]float64, n)
		}
		step := first[f]
		for i := range n {
			if step == nil || step.Container != f || i == n-1 && step != last[f] {
				return false
			}
			rank[step] = i
			heights[i] = max(heights[i], step.Height)
			step = next[step]
		}
		if step != nil {
			return false
		}
		frames = append(frames, f)
	}
	// Give each link a clear vertical track between neighboring frames.
	// The frame adjacency graph must be a union of paths. A cycle or fork
	// cannot be embedded in a row with every pair adjacent.
	adj := map[*node][]*node{}
	for _, e := range links {
		a, b, _ := e.DirectedEndpoints()
		if rank[b] != rank[a]+1 {
			return false
		}
		x, y := a.Container, b.Container
		if len(adj[x]) >= 2 || len(adj[y]) >= 2 || slices.Contains(adj[x], y) {
			return false
		}
		adj[x], adj[y] = append(adj[x], y), append(adj[y], x)
	}
	var order []*node
	taken := map[*node]bool{}
	for _, f := range frames {
		if len(adj[f]) > 1 || taken[f] {
			continue
		}
		for f != nil {
			order = append(order, f)
			taken[f] = true
			peers := adj[f]
			f = nil
			for _, p := range peers {
				if !taken[p] {
					f = p
				}
			}
		}
	}
	plan.source, plan.sink = source, sink
	plan.order, plan.rank, plan.heights = order, rank, heights
	return len(order) == len(frames)
}

func (plan *parallelStages) place(g *layoutgraph.Graph) bool {
	source, sink, order := plan.source, plan.sink, plan.order
	heights, rank := plan.heights, plan.rank
	// The centered fan must leave both a marker pitch and the open-side
	// margin at each corner. Never stretch an authored dimension to fit it.
	span := float64(len(order)/2-1) * layoutgraph.FanCornerInset
	need := max(span+2*layoutgraph.FanCornerInset, math.Ceil(span/(1-2*layoutgraph.SidePortMarginFraction)))
	for _, hub := range []*layoutgraph.Node{source, sink} {
		if need > hub.Height {
			if hub.DesiredHeight != nil || need-hub.Height > layoutgraph.MinFaceGrowthBudget {
				return false
			}
			hub.Height = need
		}
	}

	// Center the incoming wire in each column. Reserve room for a title to
	// its left and share the same row centers even when leaf heights differ.
	const pad = layoutgraph.MinPortClearance + label.PADDING
	rows := make([]float64, len(heights))
	top := pad
	for _, f := range order {
		if f.Label != nil {
			f.Label.Position = label.InsideTopLeft
			top = max(top, f.Label.Height+3*label.PADDING)
		}
	}
	for i, h := range heights {
		rows[i] = top + h/2
		top += h + layoutgraph.ConnectedNodeGap
	}
	// The padding between a frame wall and its edge row is part of
	// the gap between connected nodes.
	const hubGap = layoutgraph.ConnectedNodeGap - pad
	y := source.Height + hubGap
	x := 0.
	for _, f := range order {
		width := 0.
		for _, step := range g.Containers[f] {
			width = max(width, step.Width+2*pad)
		}
		if f.Label != nil {
			width = max(width, 2*(f.Label.Width+pad))
		}
		f.Width, f.Height = width, top-layoutgraph.ConnectedNodeGap+pad
		f.TopLeft = geo.NewPoint(x, y)
		for _, step := range g.Containers[f] {
			step.TopLeft = geo.NewPoint(x+(width-step.Width)/2, y+rows[rank[step]]-step.Height/2)
		}
		x += width + 2*layoutgraph.NodeGap
	}
	mid := len(order) / 2
	center := order[mid].Center().X
	if len(order)%2 == 0 {
		center = (center + order[mid-1].Center().X) / 2
	}
	source.TopLeft = geo.NewPoint(center-source.Width/2, 0)
	sink.TopLeft = geo.NewPoint(center-sink.Width/2, y+order[0].Height+hubGap)
	for _, n := range g.Nodes {
		if !n.IsContainer() && n.Label != nil {
			n.Label.Position = label.InsideMiddleCenter
		}
	}

	return true
}

// Chain links use top and bottom faces. Cross-links use side faces, so
// a node receiving both has distinct arrowheads.
func (plan *parallelStages) route(g *layoutgraph.Graph) bool {
	source, sink, order := plan.source, plan.sink, plan.order
	mid := len(order) / 2
	cols := map[*layoutgraph.Node]int{}
	for i, f := range order {
		cols[f] = i
	}
	for _, e := range g.Edges {
		a, b, _ := e.DirectedEndpoints()
		p, q := a.Center(), b.Center()
		switch {
		case a == source || b == sink:
			// Each side of the hub gets separate ports. The longest branches
			// run on the outside so they pass the nearer ones without crossing.
			hub, leaf, u, v, sign := a, b, p, q, 1.
			if b == sink {
				hub, leaf, u, v, sign = b, a, q, p, -1.
			}
			v.Y -= sign * leaf.Height / 2
			if u.X == v.X {
				u.Y += sign * hub.Height / 2
				e.Points = []*geo.Point{p, q}
			} else {
				col := cols[leaf.Container]
				delta := (float64(min(col, len(order)-1-col)) - float64(mid-1)/2) * layoutgraph.FanCornerInset
				if math.Abs(v.X-u.X) < hub.Width/2+layoutgraph.MinPortClearance {
					return false
				}
				u.X += math.Copysign(hub.Width/2, v.X-u.X)
				u.Y += sign * delta
				e.Points = []*geo.Point{p, geo.NewPoint(v.X, u.Y), q}
			}
		case a.Container == b.Container:
			p.Y += a.Height / 2
			q.Y -= b.Height / 2
			e.Points = []*geo.Point{p, q}
		default:
			left, right := a.Container, b.Container
			if p.X > q.X {
				left, right = right, left
			}
			track := (left.TopLeft.X + left.Width + right.TopLeft.X) / 2
			p.X += math.Copysign(a.Width/2, track-p.X)
			q.X += math.Copysign(b.Width/2, track-q.X)
			e.Points = []*geo.Point{p, geo.NewPoint(track, p.Y), geo.NewPoint(track, q.Y), q}
		}
		if e.From != a {
			slices.Reverse(e.Points)
		}
	}
	return true
}
