package hierarchy

import (
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// HasStaggeredFan admits a nested placement trial for a fork or join that
// spans matching sibling frames. Each scope may have just two ranks, too
// few for ordinary hierarchy discovery, even in a deep branching tree.
// Only try the alternative when the frames share neither a row nor a column.
// The completed drawing still has to pass the nested placement comparison.
func HasStaggeredFan(g *layoutgraph.Graph) bool {
	return staggeredEntries(g) != nil
}

func staggeredEntries(g *layoutgraph.Graph) []*layoutgraph.Node {
	if len(g.Nodes) > maxAutomaticWorkflowNodes || len(g.Edges) > maxAutomaticWorkflowEdges || g.Direction(nil) != geo.NONE {
		return nil
	}
	for _, n := range g.Nodes {
		if n.IsContainer() && (n.ForceHierarchy || n.Hierarchy != nil || g.Direction(n) != geo.NONE) {
			return nil
		}
	}
	for _, hub := range g.Nodes {
		peers := len(g.Containers[hub.Container]) - 1
		if peers < 2 || hub.IsContainer() || len(hub.Edges) < peers {
			continue
		}
		if entries := staggeredFan(g, hub, peers); entries != nil {
			return entries
		}
	}
	return nil
}

func staggeredFan(g *layoutgraph.Graph, hub *layoutgraph.Node, peers int) []*layoutgraph.Node {
	// Match the role of each branch at the fork or join. Frame sizes
	// and entry offsets depend on label metrics and the very placement
	// we are trying to improve.
	type branch struct {
		children, degree int
		outgoing         bool
	}
	var match branch
	var origin *geo.Point
	var offRow, offColumn bool
	entries := make([]*layoutgraph.Node, 0, peers)
	seen := make(map[*layoutgraph.Node]bool, peers)
	for _, e := range hub.Edges {
		end := hub.Adjacent(e)
		frame := end.Container
		if frame == nil || frame.Container != hub.Container {
			continue // e.g. the upstream connection into the hub
		}
		from, _, directed := e.DirectedEndpoints()
		if !directed || seen[frame] || end.IsContainer() || end.TopLeft == nil || frame.TopLeft == nil {
			return nil
		}
		seen[frame] = true
		entries = append(entries, end)
		b := branch{
			children: len(g.Containers[frame]), degree: len(end.Edges),
			outgoing: from == hub,
		}
		if origin == nil {
			match, origin = b, frame.TopLeft
		} else if b != match {
			return nil
		}
		offRow = offRow || frame.TopLeft.Y != origin.Y
		offColumn = offColumn || frame.TopLeft.X != origin.X
	}
	if len(seen) != peers || !offRow || !offColumn {
		return nil
	}
	// A connection between arms gives them an order of their own.
	for _, e := range g.Edges {
		if e.From != hub && e.To != hub && e.From.NearestSharedAncestor(e.To) == hub.Container {
			return nil
		}
	}
	return entries
}

// Matching degrees can hide different branch depths or internal directions.
// Only accept a trial that actually lines up the hub-facing nodes. Allow
// half a pixel for the centers of odd and even dimensions on the same row.
func entriesAligned(entries []*layoutgraph.Node) bool {
	c := entries[0].Center()
	left, right, top, bottom := c.X, c.X, c.Y, c.Y
	for _, entry := range entries[1:] {
		c = entry.Center()
		left, right = min(left, c.X), max(right, c.X)
		top, bottom = min(top, c.Y), max(bottom, c.Y)
	}
	return right-left <= 0.5 || bottom-top <= 0.5
}
