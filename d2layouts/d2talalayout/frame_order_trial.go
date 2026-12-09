package d2talalayout

import (
	"cmp"
	"context"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/internal/xsort"
)

// frameOrderTrial changes the order in which placement encounters siblings.
// The original graph retains its declaration order and rendering bindings.
func frameOrderTrial(ctx context.Context, input seedInput, best seedResult) (seedInput, bool, error) {
	g := input.graph
	if len(g.Containers) < 3 {
		return seedInput{}, false, nil
	}
	for _, n := range g.Nodes {
		if n.ForceHierarchy || n.RigidSize || n.IsSequenceStep() {
			return seedInput{}, false, nil
		}
	}
	interFrame := 0
	for _, e := range g.Edges {
		if !e.IsInvisible && e.From != e.To && (e.From.Container != e.To.Container || e.From.IsContainer() || e.To.IsContainer()) {
			interFrame++
		}
	}
	if interFrame < 2 {
		return seedInput{}, false, nil
	}
	// An expensive seed tournament needs a reason to revisit the placement.
	// Check the input topology before inspecting any pairs of routed edges.
	// A fan of banks can waste space even when every connection is straight.
	var hasBank bool
	for p := range g.Containers {
		if bankFan(g, p) {
			hasBank = true
			break
		}
	}
	if !hasBank {
		ok, err := quality.FrameOrderCongestion(ctx, best.graph)
		if err != nil || !ok {
			return seedInput{}, false, err
		}
	}
	trial, err := layoutgraph.Clone(ctx, g)
	if err != nil {
		return seedInput{}, false, err
	}

	// At a fan through several peer frames, try packing the largest banks
	// first. Individual items stay in declaration order throughout the fan.
	changed := false
	if hasBank {
		for p, kids := range trial.Containers {
			if !bankFan(trial, p) {
				continue
			}
			before := slices.Clone(kids)
			xsort.StableFunc(kids, func(a, b *layoutgraph.Node) int {
				return cmp.Compare(len(trial.Containers[b]), len(trial.Containers[a]))
			})
			changed = changed || !slices.Equal(before, kids)
		}
	} else {
		var visit func(*layoutgraph.Node)
		visit = func(p *layoutgraph.Node) {
			kids := trial.Containers[p]
			if len(kids) >= 2 && orderByExternalNeighbors(trial, p) {
				changed = true
			}
			for _, k := range kids {
				if k.IsContainer() {
					visit(k)
				}
			}
		}
		visit(nil)
	}
	if !changed {
		return seedInput{}, false, nil
	}
	trial.Nodes = trial.Nodes[:0]
	walkFrameOrder(trial, nil, func(n *layoutgraph.Node) { trial.Nodes = append(trial.Nodes, n) })
	trial.MarkSharedInput()
	return seedInput{graph: trial, bindings: input.bindings}, true, ctx.Err()
}

// bankFan recognizes one endpoint branching into at least three sibling
// containers. Requiring leaf-only banks leaves nested service maps to the
// external-neighbor order.
func bankFan(g *layoutgraph.Graph, p *layoutgraph.Node) bool {
	kids := g.Containers[p]
	if len(kids) < 3 {
		return false
	}
	for _, k := range kids {
		if !k.IsContainer() {
			return false
		}
		for _, item := range g.Containers[k] {
			if item.IsContainer() {
				return false
			}
		}
	}
	for _, k := range kids {
		for _, n := range g.Containers[k] {
			var banks []*layoutgraph.Node
			for _, e := range n.Edges {
				b := n.Adjacent(e).Container
				if !e.IsInvisible && b != nil && b != k && b.Container == p && !slices.Contains(banks, b) {
					banks = append(banks, b)
					if len(banks) == 3 && independentBanks(g, p, k) {
						return true
					}
				}
			}
		}
	}
	return false
}

// A bank fan has one central frame. Links between two of its satellite
// frames make their order a routing decision rather than an inventory sort.
func independentBanks(g *layoutgraph.Graph, parent, hub *layoutgraph.Node) bool {
	for _, e := range g.Edges {
		a, b := e.From.Container, e.To.Container
		if e.IsInvisible || a == nil || b == nil || a == b {
			continue
		}
		if a.Container == parent && b.Container == parent && a != hub && b != hub {
			return false
		}
	}
	return true
}

func walkFrameOrder(g *layoutgraph.Graph, parent *layoutgraph.Node, visit func(*layoutgraph.Node)) {
	for _, child := range g.Containers[parent] {
		visit(child)
		walkFrameOrder(g, child, visit)
	}
}

func orderByExternalNeighbors(g *layoutgraph.Graph, parent *layoutgraph.Node) bool {
	kids := g.Containers[parent]
	index := make(map[*layoutgraph.Node]int, len(kids))
	for i, k := range kids {
		index[k] = i
		walkFrameOrder(g, k, func(n *layoutgraph.Node) { index[n] = i })
	}

	// Recompute preorder after the parent moved. Ordinals give all children
	// the same outside coordinate system before geometric placement exists.
	rank := make(map[*layoutgraph.Node]int, len(g.Nodes))
	walkFrameOrder(g, nil, func(n *layoutgraph.Node) { rank[n] = len(rank) })
	score := make([]float64, len(kids))
	external := make([]int, len(kids))
	neighbors := make([][]int, len(kids))
	netFlow := make([]int, len(kids))
	hasOutside := false
	for _, e := range g.Edges {
		if e.IsInvisible || e.From == e.To {
			continue
		}
		a, inA := index[e.From]
		b, inB := index[e.To]
		switch {
		case inA && inB && a != b:
			neighbors[a] = append(neighbors[a], b)
			neighbors[b] = append(neighbors[b], a)
			netFlow[a]--
			netFlow[b]++
		case inA && !inB:
			score[a] += float64(rank[e.To])
			external[a]++
			hasOutside = true
		case inB && !inA:
			score[b] += float64(rank[e.From])
			external[b]++
			hasOutside = true
		}
	}
	if parent == nil {
		// Root siblings have no outside neighbors. Put predominantly outgoing
		// subtrees first, independent of how many connections a subtree has.
		for i := range score {
			score[i] = float64(netFlow[i]) / float64(max(1, len(neighbors[i])))
		}
	} else {
		if !hasOutside {
			return false
		}
		for i, k := range kids {
			// A weak source-order anchor keeps ties close to the declaration.
			const anchor = .15
			score[i] = (score[i] + anchor*float64(rank[k])) / (float64(external[i]) + anchor)
		}
		// Propagate outside positions to children reached only through their
		// siblings. Each sweep reads the previous sweep's coordinates.
		next := slices.Clone(score)
		for range 6 {
			for i, adjacent := range neighbors {
				if external[i] != 0 || len(adjacent) == 0 {
					continue
				}
				sum := 0.
				for _, j := range adjacent {
					sum += score[j]
				}
				next[i] = sum / float64(len(adjacent))
			}
			next, score = score, next
		}
	}
	before := slices.Clone(kids)
	xsort.StableFunc(kids, func(a, b *layoutgraph.Node) int { return cmp.Compare(score[index[a]], score[index[b]]) })
	return !slices.Equal(before, kids)
}

// restoreFrameOrder aligns the routed trial's records with the incumbent for
// refinements that compare records by slot. Routes, boxes and IDs stay intact.
func restoreFrameOrder(original *layoutgraph.Graph, trial *layoutgraph.Graph) {
	nodeOrder := make(map[layoutgraph.EntityID]int, len(original.Nodes))
	for i, n := range original.Nodes {
		nodeOrder[n.ID] = i
	}
	xsort.StableFunc(trial.Nodes, func(a, b *layoutgraph.Node) int { return cmp.Compare(nodeOrder[a.ID], nodeOrder[b.ID]) })

	childOrder := make(map[layoutgraph.EntityID]int, len(original.Nodes))
	for _, kids := range original.Containers {
		for i, k := range kids {
			childOrder[k.ID] = i
		}
	}
	for _, kids := range trial.Containers {
		xsort.StableFunc(kids, func(a, b *layoutgraph.Node) int { return cmp.Compare(childOrder[a.ID], childOrder[b.ID]) })
	}
	edgeOrder := make(map[layoutgraph.EntityID]int, len(original.Edges))
	for i, e := range original.Edges {
		edgeOrder[e.ID] = i
	}
	xsort.StableFunc(trial.Edges, func(a, b *layoutgraph.Edge) int { return cmp.Compare(edgeOrder[a.ID], edgeOrder[b.ID]) })
}
