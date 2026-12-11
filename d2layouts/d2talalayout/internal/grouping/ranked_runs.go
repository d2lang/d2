package grouping

import (
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// unrankedRuns reports, by first step, the runs that a scope whose source
// writes `shape: hierarchy` must leave as separate steps, since every one-way
// connection there that is not on a cycle must run forward. A fused row runs
// right, so it keeps its transitions forward only where the ranks run right
// too, down being the default. There the row takes one rank, so it must not
// close a cycle through such a connection, as a path that leaves the run and
// enters it again would, or two runs that feed each other. Runs are taken in
// order, each kept only if it fits with those before it.
func unrankedRuns(graph *layoutgraph.Graph, scope *layoutgraph.Node, runs [][]*layoutgraph.Node, guard *limits.WorkGuard) (map[*layoutgraph.Node]bool, error) {
	if !graph.HasHierarchyKeyword(scope) {
		return nil, nil
	}
	unranked := make(map[*layoutgraph.Node]bool, len(runs))
	if graph.Direction(scope) != geo.Right {
		for _, run := range runs {
			unranked[run[0]] = true
		}
		return unranked, nil
	}
	children := graph.Containers[scope]
	block := make(map[*layoutgraph.Node]int, len(children))
	for i, child := range children {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		block[child] = i
	}
	blockOf := func(n *layoutgraph.Node) (int, error) {
		for ; n != nil; n = n.Container {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if i, ok := block[n]; ok {
				return i, nil
			}
		}
		return -1, nil
	}
	var links [][2]int
	for _, e := range graph.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		from, to, directed := e.DirectedEndpoints()
		if !directed || from == to {
			continue
		}
		a, err := blockOf(from)
		if err != nil {
			return nil, err
		}
		b, err := blockOf(to)
		if err != nil {
			return nil, err
		}
		if a >= 0 && b >= 0 && a != b {
			links = append(links, [2]int{a, b})
		}
	}
	// A run remembered from an earlier layout no longer has its transitions.
	for _, run := range runs {
		for i := 1; i < len(run); i++ {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if run[i-1].ConnectionTo(run[i]) == nil {
				links = append(links, [2]int{block[run[i-1]], block[run[i]]})
			}
		}
	}

	merged := make([]int, len(children))
	for i := range merged {
		merged[i] = i
	}
	separate, err := blockComponents(merged, links, guard)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		trial := slices.Clone(merged)
		for _, step := range run {
			trial[block[step]] = block[run[0]]
		}
		joined, err := blockComponents(trial, links, guard)
		if err != nil {
			return nil, err
		}
		forward := true
		for _, link := range links {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			a, b := trial[link[0]], trial[link[1]]
			if a != b && joined[a] == joined[b] && separate[link[0]] != separate[link[1]] {
				forward = false
				break
			}
		}
		if forward {
			merged = trial
		} else {
			unranked[run[0]] = true
		}
	}
	return unranked, nil
}

// blockComponents labels the strongly connected components of the links
// after replacing each block with its representative. Only representatives
// receive a label.
func blockComponents(representative []int, links [][2]int, guard *limits.WorkGuard) ([]int, error) {
	n := len(representative)
	next := make([][]int, n)
	for _, link := range links {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		a, b := representative[link[0]], representative[link[1]]
		if a != b {
			next[a] = append(next[a], b)
		}
	}
	// Iterative Tarjan: order[v] is the visit order plus one, zero before a visit.
	order := make([]int, n)
	low := make([]int, n)
	component := make([]int, n)
	onStack := make([]bool, n)
	var stack []int
	type frame struct{ v, edge int }
	var calls []frame
	visited, components := 0, 0
	for start := range n {
		if representative[start] != start || order[start] != 0 {
			continue
		}
		visited++
		order[start], low[start] = visited, visited
		stack = append(stack, start)
		onStack[start] = true
		calls = append(calls, frame{start, 0})
		for len(calls) > 0 {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			top := &calls[len(calls)-1]
			v := top.v
			if top.edge < len(next[v]) {
				w := next[v][top.edge]
				top.edge++
				if order[w] == 0 {
					visited++
					order[w], low[w] = visited, visited
					stack = append(stack, w)
					onStack[w] = true
					calls = append(calls, frame{w, 0})
				} else if onStack[w] {
					low[v] = min(low[v], order[w])
				}
				continue
			}
			calls = calls[:len(calls)-1]
			if len(calls) > 0 {
				parent := calls[len(calls)-1].v
				low[parent] = min(low[parent], low[v])
			}
			if low[v] == order[v] {
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					component[w] = components
					if w == v {
						break
					}
				}
				components++
			}
		}
	}
	return component, nil
}
