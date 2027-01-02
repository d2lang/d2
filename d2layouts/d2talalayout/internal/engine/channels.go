package engine

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy/channels"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/lazyrand"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// LayoutChannels places a private explicit hierarchy. Preserve the
// engine's step groups and loop margins, then finish just the edges
// whose endpoints changed when the groups were expanded.
func LayoutChannels(ctx context.Context, g *layoutgraph.Graph, seed int64) (bool, error) {
	loopCount, steps := 0, false
	for _, e := range g.Edges {
		if e.IsLoop() {
			loopCount++
			continue
		}
		if e.From.IsSequenceStep() && e.To.IsSequenceStep() && e.From.Container == e.To.Container &&
			(!g.HasHierarchyKeyword(e.From.Container) || g.Direction(e.From.Container) == geo.Right) {
			steps = true
		}
	}
	if steps {
		if err := grouping.AddSequences(ctx, g, lazyrand.New(seed)); err != nil {
			return false, err
		}
	}
	var sideLoops map[*layoutgraph.Node]*loops.SideLoops
	if loopCount > 0 {
		if err := loops.EnableSeparateCorners(ctx, g); err != nil {
			return false, err
		}
		sideLoops = make(map[*layoutgraph.Node]*loops.SideLoops)
		for _, n := range g.Nodes {
			if e := loops.ReserveSide(n); e != nil {
				sideLoops[n] = e
			} else {
				loops.UpdateOffsets(n)
			}
		}
	}
	if ok, err := channels.Layout(ctx, g); err != nil || !ok {
		return false, err
	}
	if steps {
		grouping.Cleanup(g)
		for _, n := range g.Nodes {
			if n.Sequence != nil && n.Label != nil && n.Label.Position == label.Unset {
				n.Label.Position = label.InsideMiddleCenter
			}
		}
	}
	if loopCount > 0 {
		// Each loop tries at most one side and four corners against
		// every box and route. Charge all the trials before starting.
		var guard limits.WorkGuard
		if err := guard.Init(ctx, "hierarchical feedback", limits.MaxEngineWorkUnits); err != nil {
			return false, err
		}
		work := int64(len(g.Nodes) + len(g.Edges) + 6*loopCount)
		for _, e := range g.Edges {
			work += int64(len(e.Points))
		}
		if err := guard.Add(5 * int64(loopCount) * work); err != nil {
			return false, err
		}
		touched := func(e *layoutgraph.Edge) int {
			if channels.HitsAnnotation(e) {
				return 1 + 2*len(g.Edges)
			}
			return hierarchy.TouchedConnections(g, e)
		}
		for _, n := range g.Nodes {
			if n.LoopOffsets == nil {
				continue
			}
			// A connection at this host also checks its sibling loops'
			// arrow labels before keeping its route.
			degree := int64(len(n.Edges))
			if err := guard.Add(degree * degree); err != nil {
				return false, err
			}
			if e := sideLoops[n]; e != nil {
				if e.Route(n, g.Nodes, touched) {
					continue
				}
				loops.UpdateOffsets(n)
			}
			for _, e := range loops.RouteAvoidingObstacles(n, g.Nodes, touched) {
				if e.Label != nil && !e.Label.PositionFixed() {
					e.Label.Position = label.InsideMiddleCenter
					e.LabelPercentage = .5
				}
			}
		}
	}
	var connectors []*layoutgraph.Edge
	for _, e := range g.Edges {
		if !e.IsLoop() && (len(e.Points) < 2 || e.From.Sequence != nil || e.To.Sequence != nil || channels.HitsAnnotation(e)) {
			connectors = append(connectors, e)
		}
	}
	connectors, err := channels.Connect(ctx, g, connectors)
	if err != nil {
		return false, err
	}
	if len(connectors) > 0 {
		// Include inherited hierarchies when importing existing routes.
		keyword := g.RootHierarchyKeyword
		g.RootHierarchyKeyword = true
		err := routing.RouteEdges(ctx, g, connectors)
		g.RootHierarchyKeyword = keyword
		if err != nil {
			return false, err
		}
	}
	if err := channels.Repair(ctx, g); err != nil {
		return false, err
	}
	// Keep the same size ceiling as the general engine, including
	// connectors, annotations, and loops outside the rank envelopes.
	tl, br := g.BoundingBox()
	return tl != nil && br != nil && br.X-tl.X <= limits.MaxGraphSize && br.Y-tl.Y <= limits.MaxGraphSize, nil
}
