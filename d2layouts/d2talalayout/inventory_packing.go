package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2target"
)

// Pack lists of unconnected leaves, even when the frame itself has edges.
// The exterior reroute is optional; acceptance compares the complete drawing.
func inventoryPackingCandidate(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	g := input.graph
	var groups []engine.Inventory
	var connected map[*d2graph.Object]bool
	for _, obj := range source.Objects {
		if len(obj.ChildrenArray) < 3 {
			continue
		}
		packable := true
		for frame := obj; frame != nil && frame != source.Root; frame = frame.Parent {
			if frame.IsHierarchical() || frame.Direction.Value != "" || frame.Shape.Value != "" && frame.Shape.Value != d2target.ShapeRectangle ||
				frame.WidthAttr != nil || frame.HeightAttr != nil || frame.Icon != nil || frame.Attributes.LabelPosition != nil ||
				frame.Is3D() || frame.IsMultiple() {
				packable = false
				break
			}
		}
		if !packable {
			continue
		}
		if connected == nil {
			connected = make(map[*d2graph.Object]bool, 2*len(source.Edges))
			for _, e := range source.Edges {
				connected[e.Src], connected[e.Dst] = true, true
			}
		}
		group := engine.Inventory{Frame: input.bindings.objectIDs[obj]}
		for _, leaf := range obj.ChildrenArray {
			if connected[leaf] || leaf.IsContainer() || leaf.Direction.Value != "" || leaf.Attributes.LabelPosition != nil {
				break
			}
			group.Leaves = append(group.Leaves, input.bindings.objectIDs[leaf])
		}
		if len(group.Leaves) == len(obj.ChildrenArray) {
			groups = append(groups, group)
		}
	}
	if len(groups) == 0 {
		return best, nil
	}
	for _, n := range g.Nodes {
		if n.RigidSize || len(n.Nears) > 0 {
			return best, nil
		}
	}
	candidate, err := engine.PackInventories(ctx, best.graph, groups)
	if err != nil || candidate == best.graph {
		return best, err
	}
	return evaluateSeedResult(ctx, input, candidate)
}
