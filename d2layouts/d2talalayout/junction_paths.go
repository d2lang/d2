package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// A branch can feed an independent path, for example an auditor writing
// to storage. Place that path as a unit only when it has a single point
// of contact with the rest of the board. Keep its own flow direction.
type junctionPath struct {
	nodes  []*d2graph.Object
	wires  []*d2graph.Edge
	center geo.Point
	offset float64
}

func junctionPathRows(g *d2graph.Graph, leaves []junctionLeaf) []junctionRow {
	var local [maxBranchesForRefinement]*d2graph.Object
	joins := local[:0]
	for _, e := range g.Edges {
		if e.IsBranch() {
			if len(joins) == cap(joins) || e.SrcEdge != nil && e.DstEdge != nil {
				return nil
			}
			if e.SrcEdge != nil {
				joins = append(joins, e.Dst)
			} else {
				joins = append(joins, e.Src)
			}
		}
	}
	if len(leaves) == len(joins) {
		return nil
	}
	adjacent := map[*d2graph.Object][]*d2graph.Edge{}
	reserved := map[*d2graph.Object]bool{}
	for _, e := range g.Edges {
		if !e.IsBranch() {
			adjacent[e.Src] = append(adjacent[e.Src], e)
			adjacent[e.Dst] = append(adjacent[e.Dst], e)
		} else {
			for _, h := range [2]*d2graph.Edge{e.SrcEdge, e.DstEdge} {
				if h != nil {
					reserved[h.Src], reserved[h.Dst] = true, true
				}
			}
		}
	}
	for _, o := range joins {
		if reserved[o] {
			return nil
		}
		reserved[o] = true
	}
	paths := map[*d2graph.Object]*junctionPath{}
	removed := map[*d2graph.Object]bool{}
	for _, start := range joins {
		if len(adjacent[start]) == 0 {
			continue
		}
		path := &junctionPath{nodes: []*d2graph.Object{start}}
		var last *d2graph.Edge
		for at := start; ; {
			var next *d2graph.Edge
			for _, e := range adjacent[at] {
				if e == last {
					continue
				}
				if next != nil {
					return nil
				}
				next = e
			}
			if next == nil {
				break
			}
			o := next.Dst
			if at == o {
				o = next.Src
			}
			if reserved[o] || o.Parent != start.Parent || o.IsContainer() || o.Layout != nil || o.Top != nil || o.Left != nil || o.NearKey != nil {
				return nil
			}
			reserved[o], removed[o] = true, true
			path.nodes = append(path.nodes, o)
			last, at = next, o
		}
		paths[start] = path
	}
	if len(paths) == 0 {
		return nil
	}
	main := &d2graph.Graph{Root: g.Root}
	for _, o := range g.Objects {
		if !removed[o] {
			main.Objects = append(main.Objects, o)
		}
	}
	for _, e := range g.Edges {
		if !removed[e.Src] && !removed[e.Dst] {
			main.Edges = append(main.Edges, e)
		}
	}
	leaves = freeJunctionLeaves(main)
	if len(leaves) != len(joins) || !isJunctionChain(main, leaves) || !canPlaceJunctionRows(main, leaves) {
		return nil
	}
	for i := range leaves {
		leaves[i].path = paths[leaves[i].node]
	}
	return junctionRows(leaves, junctionDirect)
}

// Measure the actual path, including captions, before spacing its host.
// Keep the contact at the original node, not the middle of the entire path.
func (l *junctionLeaf) measurePath(ctx context.Context, g *d2graph.Graph, byID map[string]*d2graph.Object, horizontal bool) error {
	p := l.path
	selected := map[*d2graph.Object]bool{}
	for i, o := range p.nodes {
		node := byID[o.AbsID()]
		if node == nil {
			return errJunctionSpace
		}
		selected[node] = true
		p.nodes[i] = node
	}
	defer projectJunctionScope(g, l.node.Parent, func(o *d2graph.Object) bool { return selected[o] })()
	tracks := planJunctionTracks(g, map[string]int64{})
	if tracks == nil {
		return errJunctionSpace
	}
	if err := tracks.place(ctx, g); err != nil {
		return err
	}
	p.wires = g.Edges
	b := junctionContentBounds(g)
	c := l.node.Center()
	width, height := b[2]-b[0], b[3]-b[1]
	p.center = geo.Point{X: b[0] + width/2, Y: b[1] + height/2}
	// Center the footprint across the branch, with only the actual
	// measured extent along the flow. Preserve both endpoint margins.
	node := *l.node
	node.Box = geo.NewBox(&geo.Point{}, width, height)
	delta, span, depth, original := c.Y-p.center.Y, height, width, l.node.Width
	if horizontal {
		delta, span, depth, original = c.X-p.center.X, width, height, l.node.Height
	}
	p.offset = delta
	l.pitch = math.Ceil(max(l.pitch+2*math.Abs(delta), span+30))
	l.stem += (depth - original) / 2
	if l.opposite && !horizontal {
		l.stem = max(l.stem, float64(l.host.LabelDimensions.Width)+18+depth/2)
	}
	l.node = &node
	return nil
}

func (l *junctionLeaf) movePath() {
	from, to := l.path.center, l.node.Center()
	for _, o := range l.path.nodes {
		o.MoveWithDescendants(to.X-from.X, to.Y-from.Y)
	}
	for _, e := range l.path.wires {
		e.Move(to.X-from.X, to.Y-from.Y)
	}
}
