package channels

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Opposing ranks expose their ports on different sides of a frame.
// Once the inner drawings are fixed, give the most tangled connections
// another chance to leave via a free side.
func Repair(ctx context.Context, g *layoutgraph.Graph) error {
	if len(g.Edges) > 64 {
		return nil
	}
	split := false
	dir := g.Direction(nil)
	for _, n := range g.Nodes {
		if n.IsContainer() && g.Direction(n) != geo.NONE && g.Direction(n) != dir {
			split = true
			break
		}
	}
	if !split {
		return nil
	}
	var guard limits.WorkGuard
	if err := guard.Init(ctx, "hierarchical turns", limits.MaxEngineWorkUnits); err != nil {
		return err
	}
	// The repair is optional. A pair of long, already routed
	// polylines can have many more segments than there are edges.
	var points int64
	for _, e := range g.Edges {
		points += int64(len(e.Points))
	}
	if points > 1024 {
		return nil
	}
	if err := guard.Add(3 * points * points); err != nil {
		return err
	}
	count := func(e *layoutgraph.Edge) int {
		x := 0
		for _, f := range g.Edges {
			if f == e || f.IsInvisible || len(f.Points) < 2 {
				continue
			}
			for i, b := range e.Points[1:] {
				u := segmentBox(*e.Points[i], *b)
				for j, d := range f.Points[1:] {
					if u.crosses(segmentBox(*f.Points[j], *d)) {
						x++
					}
				}
			}
		}
		return x
	}
	type trial struct {
		edge      *layoutgraph.Edge
		crossings int
	}
	var choices []trial
	for _, e := range g.Edges {
		if e.IsInvisible || e.From.Container == e.To.Container || len(e.Points) < 2 || e.HasTableColumn() || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil || e.IsCurve || e.MovingIcon.Footprint != 0 {
			continue
		}
		if x := count(e); x > 0 || len(e.Points) > 3 {
			choices = append(choices, trial{e, x})
		}
	}
	xsort.StableFunc(choices, func(a, b trial) int {
		if b.crossings == a.crossings {
			return len(b.edge.Points) - len(a.edge.Points)
		}
		return b.crossings - a.crossings
	})
	var scene connectorScene
	for _, t := range choices[:min(14, len(choices))] {
		e := t.edge
		before := count(e)
		if before == 0 && len(e.Points) < 4 {
			continue
		}
		path, pct := e.Points, e.LabelPercentage
		var pos label.Position
		if e.Label != nil {
			pos = e.Label.Position
		}
		goal := uncross
		if before == 0 {
			goal = straighten
		}
		missed, err := scene.route(g, []*layoutgraph.Edge{e}, &guard, goal)
		if err != nil {
			return err
		}
		after := count(e)
		newLength, oldLength := geo.Route(e.Points).Length(), geo.Route(path).Length()
		if len(missed) != 0 || after > before || after == before && (len(e.Points) >= len(path) || newLength > 1.1*oldLength+20) || newLength > 1.55*oldLength+120 {
			e.Points, e.LabelPercentage = path, pct
			if e.Label != nil {
				e.Label.Position = pos
			}
		}
	}
	return guard.Finish()
}
