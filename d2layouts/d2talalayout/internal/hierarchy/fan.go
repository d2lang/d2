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
	if len(g.Nodes) > maxAutomaticWorkflowNodes || len(g.Edges) > maxAutomaticWorkflowEdges || g.Direction(nil) != geo.NONE {
		return false
	}
	for _, n := range g.Nodes {
		if n.IsContainer() && (n.ForceHierarchy || n.Hierarchy != nil || g.Direction(n) != geo.NONE) {
			return false
		}
	}
	for _, hub := range g.Nodes {
		peers := len(g.Containers[hub.Container]) - 1
		if peers < 2 || hub.IsContainer() || len(hub.Edges) < peers {
			continue
		}
		if staggeredFan(g, hub, peers) {
			return true
		}
	}
	return false
}

func staggeredFan(g *layoutgraph.Graph, hub *layoutgraph.Node, peers int) bool {
	// A repeated arm exposes the same geometry to its hub, regardless
	// of the nodes' names or the order in which edges were written.
	type branch struct {
		w, h, dx, dy     float64
		children, degree int
		outgoing         bool
	}
	var match branch
	var origin *geo.Point
	var offRow, offColumn bool
	seen := make(map[*layoutgraph.Node]bool, peers)
	for _, e := range hub.Edges {
		end := hub.Adjacent(e)
		frame := end.Container
		if frame == nil || frame.Container != hub.Container {
			continue // e.g. the upstream connection into the hub
		}
		from, _, directed := e.DirectedEndpoints()
		if !directed || seen[frame] || end.IsContainer() || end.TopLeft == nil || frame.TopLeft == nil {
			return false
		}
		seen[frame] = true
		b := branch{
			w: frame.Width, h: frame.Height,
			dx: end.TopLeft.X - frame.TopLeft.X, dy: end.TopLeft.Y - frame.TopLeft.Y,
			children: len(g.Containers[frame]), degree: len(end.Edges),
			outgoing: from == hub,
		}
		if origin == nil {
			match, origin = b, frame.TopLeft
		} else if b != match {
			return false
		}
		offRow = offRow || frame.TopLeft.Y != origin.Y
		offColumn = offColumn || frame.TopLeft.X != origin.X
	}
	if len(seen) != peers || !offRow || !offColumn {
		return false
	}
	// A connection between arms gives them an order of their own.
	for _, e := range g.Edges {
		if e.From != hub && e.To != hub && e.From.NearestSharedAncestor(e.To) == hub.Container {
			return false
		}
	}
	return true
}
