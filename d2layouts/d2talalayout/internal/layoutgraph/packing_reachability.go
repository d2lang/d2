package layoutgraph

import (
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
)

// PackingReachability indexes the ancestry checks shared by the walks
// of one Pack. Packing can change geometry, but leaves graph order and
// ancestry alone. Edges, nears and the caller's predicate stay live.
type PackingReachability struct {
	graph      *Graph
	entries    map[*Node]*packingRelatives
	totalDepth int64
}

type packingRelatives struct {
	position int
	depth    int64    // steps to nil, including the node and the final nil
	related  []uint64 // one bit per graph position, for ancestors and descendants
}

// NewPackingReachability returns nil for graphs where a scan is cheap or
// the index would be large. Bound both the work and the storage of building
// the index independently of the traversal budget.
func NewPackingReachability(g *Graph) *PackingReachability {
	if len(g.Nodes) < 16 || len(g.Nodes) > 1024 || len(g.Containers) <= 1 {
		return nil
	}
	idx := &PackingReachability{graph: g, entries: make(map[*Node]*packingRelatives, len(g.Nodes))}
	entries := make([]packingRelatives, len(g.Nodes))
	// One bounded allocation for every relation. Scanning set bits from
	// low to high reproduces graph order even when parents follow children.
	words := (len(g.Nodes) + 63) / 64
	matrix := make([]uint64, len(g.Nodes)*words)
	for i, n := range g.Nodes {
		if n == nil || idx.entries[n] != nil {
			return nil
		}
		entries[i].position = i
		entries[i].related = matrix[i*words : (i+1)*words]
		idx.entries[n] = &entries[i]
	}
	for i, n := range g.Nodes {
		entry := &entries[i]
		entry.depth = 2
		for p := ancestryParent(n); p != nil; p = ancestryParent(p) {
			if entry.depth >= 32 {
				return nil
			}
			entry.depth++
			if ancestor := idx.entries[p]; ancestor != nil {
				ancestor.related[i>>6] |= 1 << (uint(i) & 63)
				j := ancestor.position
				entry.related[j>>6] |= 1 << (uint(j) & 63)
			}
		}
		idx.totalDepth += entry.depth
	}
	return idx
}

// Reachable follows the ordinary traversal, excluding the packing root.
// A nil index and nodes belonging to a different graph use the full scan.
func (idx *PackingReachability) Reachable(node, root *Node, includeNears bool, visit func(*Node) bool, guard *limits.WorkGuard) ([]*Node, error) {
	if visit == nil {
		visit = func(*Node) bool { return true }
	}
	var walk packingWalk
	if idx != nil && idx.graph == node.Graph {
		walk = packingWalk{idx, guard, int64(len(idx.graph.Nodes)), idx.totalDepth}
	}
	return node.walkReachable(visit, true, includeNears, false, map[*Node]struct{}{root: {}}, guard, walk)
}

type packingWalk struct {
	index            *PackingReachability
	guard            *limits.WorkGuard
	unseen, depthSum int64
}

func (w *packingWalk) visit(n *Node) {
	if w.index != nil {
		if entry := w.index.entries[n]; entry != nil {
			w.unseen--
			w.depthSum -= entry.depth
		}
	}
}

// The reference scan takes one step per graph node. For an unseen,
// unrelated node both ancestry walks reach nil. Start with that sum for
// all unseen nodes and subtract the steps saved by each earlier match.
// Some members of a cluster or sequence may be outside g.Nodes. For
// those current nodes, leave the scan to the ordinary traversal.
func (w *packingWalk) enqueueRelatives(curr *Node, seen map[*Node]bool, queue func(*Node)) (bool, error) {
	entry := w.index.entries[curr]
	if entry == nil {
		return false, nil
	}
	nodes := w.index.graph.Nodes
	units := int64(len(nodes)) + entry.depth*w.unseen + w.depthSum
	for block, word := range entry.related {
		for ; word != 0; word &= word - 1 {
			i := 64*block + bits.TrailingZeros64(word)
			other := nodes[i]
			if seen[other] {
				continue
			}
			depth := w.index.entries[other].depth
			if depth < entry.depth {
				// The first walk stops at other. The second walk is skipped.
				units -= 2*depth - 1
			} else {
				// Only the second walk stops early, at curr.
				units -= entry.depth - 1
			}
			queue(other)
		}
	}
	return true, w.guard.Add(units)
}
