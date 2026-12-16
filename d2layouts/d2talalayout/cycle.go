package d2talalayout

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
)

// Validate the entire tree before splitting it into placement graphs. Per-
// scope limits alone would let nested diagrams evade the board limits.
func layoutCycles(ctx context.Context, g *d2graph.Graph, opts *Options) error {
	visits, objects, err := collectD2ObjectVisits(ctx, g.Root)
	if err != nil {
		return err
	}
	if err := validateD2GraphStructure(g, visits, objects); err != nil {
		return err
	}
	if err := validateD2Objects(ctx, visits, false); err != nil {
		return err
	}
	if err := validateCycleEdges(ctx, g, objects); err != nil {
		return err
	}
	cycles, err := newCycleLayout(ctx, g)
	if err != nil {
		return err
	}
	layout := func(ctx context.Context, part *d2graph.Graph) error {
		return d2layouts.LayoutNested(ctx, part, d2layouts.NestedGraphInfo(part.Root), func(ctx context.Context, part *d2graph.Graph) error {
			return Layout(ctx, part, opts)
		}, RouteEdges)
	}

	// A scope restores positions before routing across its boundary.
	// Keep the original records and topology until every route succeeds.
	// Sequences may add mirrored actors or synthetic lifelines, and a
	// nested layout can prune edges from the projected graph.
	saved := saveJunctionBoard(g)
	nodes, edges := g.Objects, g.Edges
	committed := false
	defer func() {
		if !committed {
			g.Objects, g.Edges = nodes, edges
			saved.swap(g)
		}
	}()
	g.Edges = slices.Clone(edges)
	if slices.ContainsFunc(nodes, (*d2graph.Object).IsSequenceDiagram) {
		g.Objects = slices.Clone(nodes)
		for _, o := range nodes {
			if o.OuterSequenceDiagram() != nil || o.IsSequenceDiagram() {
				o.Children = maps.Clone(o.Children)
				o.ChildrenArray = slices.Clone(o.ChildrenArray)
			}
		}
	}
	if err := d2ports.LayoutWithCycles(ctx, g, layout, cycles); err != nil {
		return err
	}
	if err := clipProjectedArrows(ctx, g); err != nil {
		return err
	}
	if err := validateD2Objects(ctx, visits, true); err != nil {
		return err
	}
	for i := len(nodes); i < len(g.Objects); i++ {
		objects[g.Objects[i]] = struct{}{}
	}
	if err := validateD2Edges(ctx, g.Edges, objects); err != nil {
		return err
	}
	for _, e := range g.Edges {
		if len(e.Route) < 2 || e.IsCurve && (len(e.Route)-1)%3 != 0 {
			return fmt.Errorf("invalid cycle route for %s", e.AbsID())
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	committed = true
	return nil
}

func validateCycleEdges(ctx context.Context, g *d2graph.Graph, objects map[*d2graph.Object]struct{}) error {
	if len(g.Edges) > maxInputEdges {
		return fmt.Errorf("D2 edge count exceeds limit %d", maxInputEdges)
	}
	var hosts map[*d2graph.Edge]bool
	if g.HasEdgeEndpoints() {
		hosts = make(map[*d2graph.Edge]bool, len(g.Edges))
		for _, e := range g.Edges {
			if e != nil && !e.IsBranch() {
				hosts[e] = true
			}
		}
	}
	// An indexed endpoint lives in its host's scope, outside the shape
	// tree. Only admit these identities for the corresponding branch.
	for i, e := range g.Edges {
		if e == nil {
			continue
		}
		for j, o := range [2]*d2graph.Object{e.Src, e.Dst} {
			if o == nil {
				continue
			} // validateD2Edges supplies the diagnostic
			host := [2]*d2graph.Edge{e.SrcEdge, e.DstEdge}[j]
			if host == nil {
				if _, ok := objects[o]; !ok {
					return fmt.Errorf("D2 edge %d has an endpoint outside the object tree", i)
				}
				continue
			}
			_, inScope := objects[o.Parent]
			if !hosts[host] || o.Graph != g || o.Parent != g.Root && !inScope || o.Port != nil {
				return fmt.Errorf("D2 edge %d has an invalid indexed endpoint", i)
			}
		}
	}
	for _, e := range g.Edges {
		if e == nil {
			continue
		}
		if e.SrcEdge != nil {
			objects[e.Src] = struct{}{}
		}
		if e.DstEdge != nil {
			objects[e.Dst] = struct{}{}
		}
	}
	return validateD2Edges(ctx, g.Edges, objects)
}
