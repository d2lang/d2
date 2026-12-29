package d2grid

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Each repair pass compares links with cells and other links. Bound
// that work across the whole panel, so a sparse grid gets the same
// checks as a smaller, busier one. Always consider every obstacle.
// Limit even a single scan, since a detour can try many ports.
func (gd *gridDiagram) canInspectRoutes(links int) bool {
	return canInspectRoutePairs(len(gd.objects), links)
}

func canInspectRoutePairs(objects, links int) bool {
	const maxPairs = 1 << 15 // 128 links against 128 links and 128 cells
	const maxObstacles = 1 << 10
	// Divide first to avoid overflow on 32-bit targets.
	return links > 0 && objects <= min(maxObstacles, maxPairs/links)-links
}

// Only adjust automatic links. Port projections and cross-grid routes
// can reserve space outside this set of cells.
func (gd *gridDiagram) canMoveTips(ctx context.Context, g *d2graph.Graph, direct []*d2graph.Edge) bool {
	// One link may still need a different opening. Keep the existing
	// placement of an isolated link beside an outside name.
	if len(direct) == 1 && gd.linkedNames {
		return false
	}
	if !gd.canInspectRoutes(len(direct)) || len(direct) != len(g.Edges) || portLayout(ctx) != nil {
		return false
	}
	for _, e := range direct {
		if !automaticGridRoute(e) || e.Attributes.LabelPosition != nil || e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil {
			return false
		}
	}
	return true
}

// A loop needs space outside its owner, even on a grid with no gutter.
// Measure the routed loops first, then route the remaining links between
// the final cell positions with the loop paths already in place.
func (gd *gridDiagram) routeCells(ctx context.Context, g *d2graph.Graph, direct []*d2graph.Edge, router d2graph.RouteEdges) error {
	var loops []*d2graph.Edge
	for _, e := range direct {
		if e.Src == e.Dst {
			loops = append(loops, e)
		}
	}
	if len(loops) == 0 || len(gd.objects) == 1 {
		return router(gd.withBarRoutes(ctx, direct), g, direct)
	}

	adjust := gd.canMoveTips(ctx, g, direct)

	// A standalone router requires a complete route for each unselected
	// edge in its graph. The ordinary links have no routes yet.
	routeLoops := func() error {
		edges := g.Edges
		defer func() { g.Edges = edges }()
		g.Edges = loops
		return router(ctx, g, loops)
	}
	if err := routeLoops(); err != nil {
		return err
	}
	space := func(padding float64) error {
		if gd.mapped == nil {
			gd.spaceLoops(loops, padding)
		} else if gd.spaceMapLoops(g.Root.GridMap, loops, padding) {
			// Widening a gutter can resize another loop's spanning owner.
			return routeLoops()
		}
		return nil
	}
	if err := space(label.PADDING); err != nil {
		return err
	}
	var links []*d2graph.Edge
	for _, e := range direct {
		if e.Src != e.Dst {
			links = append(links, e)
		}
	}
	if len(links) == 0 {
		return nil
	}
	if err := router(ctx, g, links); err != nil {
		return err
	}
	if !adjust {
		return nil
	}
	plan := loopPlan{objects: gd.objects, edges: direct}
	if !plan.bounded() {
		return nil
	}
	// A wide retry label can reach the arrow on the opposite side
	// of a tight gutter. Only in that case allow a second pass with
	// room for the entire marker between the label and the cell.
	if plan.maskedArrow(loops, links) {
		for _, e := range links {
			e.Route, e.LabelPosition, e.LabelPercentage = nil, nil, nil
		}
		reach, _ := d2target.DefaultArrowhead.Dimensions(links[0].StrokeWidth())
		if err := space(reach + 2); err != nil {
			return err
		}
		if err := router(ctx, g, links); err != nil {
			return err
		}
		plan.captions = nil
		if !plan.bounded() {
			return nil
		}
	}
	plan.separateTips(loops)
	if gd.mapped != nil {
		plan.freeStraight(links)
	}
	return nil
}

func (gd *gridDiagram) spaceLoops(loops []*d2graph.Edge, padding float64) {
	margins := make(map[*d2graph.Object]geo.Spacing, len(gd.objects))
	for _, o := range gd.objects {
		margins[o] = o.GetMargin()
	}
	// A loop can extend past one or two sides of a cell. Leave a
	// little room around its stroke and any painted label, as in
	// spaceMapLoops. Other sides keep their requested gap.
	clearance := func(overhang float64) float64 {
		if overhang > 0 {
			return math.Ceil(overhang + padding)
		}
		return 0
	}
	for _, e := range loops {
		x1, y1, x2, y2 := routeBounds(e)
		o := e.Src
		m := margins[o]
		m.Left, m.Right = max(m.Left, clearance(o.TopLeft.X-x1)), max(m.Right, clearance(x2-o.TopLeft.X-o.Width))
		m.Top, m.Bottom = max(m.Top, clearance(o.TopLeft.Y-y1)), max(m.Bottom, clearance(y2-o.TopLeft.Y-o.Height))
		margins[o] = m
	}
	tracks := gd.tracks
	if tracks == nil {
		// Fixed grids are stored in declaration order.
		stride := gd.rows
		if gd.rowDirected {
			stride = gd.columns
		}
		for remaining := gd.objects; len(remaining) != 0; {
			n := min(stride, len(remaining))
			tracks = append(tracks, remaining[:n])
			remaining = remaining[n:]
		}
	}
	// Within a fixed grid the cells at each index share a single column
	// (or row). In a dynamic grid each track spaces its own sequence.
	offsets := make(map[*d2graph.Object]geo.Point, len(gd.objects))
	spaceTracks := func(groups [][]*d2graph.Object, horizontal bool) float64 {
		far, shift := math.Inf(-1), 0.
		for _, group := range groups {
			near, end := math.Inf(1), math.Inf(-1)
			for _, o := range group {
				m := margins[o]
				a, b := o.TopLeft.Y-m.Top, o.TopLeft.Y+o.Height+m.Bottom
				if horizontal {
					a, b = o.TopLeft.X-m.Left, o.TopLeft.X+o.Width+m.Right
				}
				near, end = min(near, a), max(end, b)
			}
			shift = max(shift, far-near)
			far = end + shift
			for _, o := range group {
				d := offsets[o]
				if horizontal {
					d.X = shift
				} else {
					d.Y = shift
				}
				offsets[o] = d
			}
		}
		return shift
	}
	across := spaceTracks(tracks, !gd.rowDirected)
	var along float64
	if gd.tracks == nil {
		n := len(tracks[0])
		byIndex := make([][]*d2graph.Object, n)
		for _, track := range tracks {
			for i, o := range track {
				byIndex[i] = append(byIndex[i], o)
			}
		}
		along = spaceTracks(byIndex, gd.rowDirected)
	} else {
		for _, track := range tracks {
			cells := make([][]*d2graph.Object, len(track))
			for i := range track {
				cells[i] = track[i : i+1]
			}
			along = max(along, spaceTracks(cells, gd.rowDirected))
		}
	}
	if gd.rowDirected {
		gd.width += along
		gd.height += across
	} else {
		gd.width += across
		gd.height += along
	}
	for _, o := range gd.objects {
		d := offsets[o]
		o.MoveWithDescendants(d.X, d.Y)
	}
	for _, e := range loops {
		d := offsets[e.Src]
		e.Move(d.X, d.Y)
	}
}
