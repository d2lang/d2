package hierarchy

import (
	"context"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

type junctionSpansKey struct{}

// WithJunctionSpans asks a layout trial to leave room for junctions between
// connections. Each pair of absolute D2 IDs places its second node at least
// one rank after its first when both belong to the same DAG. The constraints
// are local to ranking and never become connections in the layout graph.
func WithJunctionSpans(ctx context.Context, spans [][2]string) context.Context {
	if len(spans) == 0 {
		return ctx
	}
	return context.WithValue(ctx, junctionSpansKey{}, slices.Clone(spans))
}

func junctionSpans(ctx context.Context) [][2]string {
	spans, _ := ctx.Value(junctionSpansKey{}).([][2]string)
	return spans
}

// withJunctionSpans returns a private rank problem so the original is still
// available if the extra constraints make this component cyclic.
func (p *rankProblem) withJunctionSpans(spans [][2]string, guard *limits.OptimizationWorkGuard) (*rankProblem, error) {
	byID := make(map[string]int, len(p.nodes))
	for i, node := range p.nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if node.D2ID != nil {
			byID[*node.D2ID] = i
		}
	}

	// An authored edge in either direction takes precedence. Among competing
	// spans, take the first so repeats never change the objective.
	start := make([]int, len(p.nodes)+1)
	seen := make(map[[2]int]bool, len(p.edges))
	for _, edge := range p.edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		seen[[2]int{edge.from, edge.to}] = true
		start[edge.from+1]++
	}
	var extra []rankEdge
	for _, span := range spans {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		from, fromOK := byID[span[0]]
		to, toOK := byID[span[1]]
		if !fromOK || !toOK || from == to || seen[[2]int{from, to}] || seen[[2]int{to, from}] {
			continue
		}
		if len(p.edges)+len(extra) == limits.MaxEngineEdges {
			return p, nil
		}
		seen[[2]int{from, to}] = true
		start[from+1]++
		// One unit of weight keeps the gap short, like a single connection.
		extra = append(extra, rankEdge{from: from, to: to, minSpan: rankMinSpan, weight: 1})
	}
	if len(extra) == 0 {
		return p, nil
	}

	// Keep the original simplex pivot order, then pivot on spans in input
	// order. Group by source for the longest-path pass in linear time.
	for i := range p.nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		start[i+1] += start[i]
	}
	next := slices.Clone(start)
	edges := make([]rankEdge, len(p.edges)+len(extra))
	order := make([]int, 0, len(edges))
	add := func(edge rankEdge) {
		i := next[edge.from]
		next[edge.from]++
		edges[i] = edge
		order = append(order, i)
	}
	for _, i := range p.pivotOrder {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		add(p.edges[i])
	}
	for _, edge := range extra {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		add(edge)
	}
	return &rankProblem{nodeCount: p.nodeCount, nodes: p.nodes, edges: edges, outgoingStart: start, pivotOrder: order}, nil
}
