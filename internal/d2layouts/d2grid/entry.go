package d2grid

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/talapaint"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// PlaceHeadings makes room for links that were absent when each cell
// was laid out. Only move automatic titles blocking an entry from above.
func (p *Placement) PlaceHeadings(g *d2graph.Graph, cross []*d2graph.Edge) {
	if !p.gd.canInspectRoutes(len(g.Edges)) {
		return
	}
	type span struct {
		left, right, row  float64
		wrapped, centered bool
	}
	targets := make(map[cellPair]span)
	var fixed []geo.Box
	for _, e := range cross {
		if talapaint.InvisibleEdge(e) {
			continue
		}
		above, child := e.Src, e.Dst
		if above.Parent != g.Root {
			above, child = child, above
		}
		frame := child.Parent
		if above.Parent != g.Root || frame == nil || frame.Parent != g.Root || above.TopLeft.Y+above.Height > frame.TopLeft.Y ||
			!movableTopHeading(frame) || frame.IsSequenceDiagram() {
			continue
		}
		key := cellPair{above, frame}
		x := child.Center().X
		s, ok := targets[key]
		if !ok {
			s = span{left: x, right: x, row: child.TopLeft.Y}
		}
		s.left, s.right = min(s.left, x), max(s.right, x)
		s.wrapped = s.wrapped || s.row != child.TopLeft.Y
		if child.TopLeft.Y < s.row {
			s.row, s.centered = child.TopLeft.Y, false
		}
		if child.TopLeft.Y == s.row && math.Abs(x-above.Center().X) <= 1 {
			s.centered = true
		}
		targets[key] = s
		// A compact frame may have just enough space for a title.
		// Keep the new position clear of the children's arrowheads.
		src, dst := e.Arrowheads()
		if child == e.Src {
			dst = src
		}
		if dst != d2target.NoArrowhead {
			tip := geo.NewPoint(x, child.TopLeft.Y)
			fixed = append(fixed, markerBox(e, child, dst, tip, geo.NewPoint(x, tip.Y-1)))
		}
	}
	// One source above a row can use a single centered stem, even
	// when its children extend beyond its face. Independent sources
	// need separate openings, and can leave the middle clear.
	entries := make(map[*d2graph.Object][]float64)
	for pair, s := range targets {
		// With multiple rows, only open the center for a child in
		// the first row. Aiming through a gap can draw the lower
		// branches between the children and back up from below.
		if s.wrapped && !s.centered {
			continue
		}
		above, frame := pair.a, pair.b
		x := max(s.left, min(above.Center().X, s.right))
		if x >= above.TopLeft.X && x <= above.TopLeft.X+above.Width {
			entries[frame] = append(entries[frame], x)
		}
	}
	if len(entries) == 0 {
		return
	}
	// Include previously routed arrows, captions and icons in the
	// occupied area. The cross-cell links have no routes yet.
	for _, e := range g.Edges {
		if len(e.Route) >= 2 {
			fixed = append(fixed, routeBox(e))
		}
	}
	for frame, lanes := range entries {
		moveHeading(frame, lanes, fixed)
	}
}

func routeBox(e *d2graph.Edge) geo.Box {
	l, t, r, b := routeBounds(e)
	return geo.Box{TopLeft: geo.NewPoint(l, t), Width: r - l, Height: b - t}
}

// ClearEndpointHeadings handles links into deeper grids. The side and
// position of a label at the arrowhead are known only after routing.
func ClearEndpointHeadings(g *d2graph.Graph, links []*d2graph.Edge) {
	hasText := func(e *d2graph.Edge) bool {
		return e.SrcArrowhead != nil && e.SrcArrowhead.Label.Value != "" || e.DstArrowhead != nil && e.DstArrowhead.Label.Value != ""
	}
	if !canInspectRoutePairs(len(g.Objects), len(g.Edges)) || !slices.ContainsFunc(links, hasText) {
		return
	}
	plan := loopPlan{edges: g.Edges}
	if !plan.bounded() {
		return
	}
	var text []geo.Box
	var c d2target.Connection
	for _, e := range links {
		if !hasText(e) || talapaint.InvisibleEdge(e) {
			continue
		}
		exportRoute(&c, e)
		for end, l := range [...]*d2target.Text{c.SrcLabel, c.DstLabel} {
			if l != nil && l.Label != "" {
				text = append(text, geo.Box{TopLeft: c.GetArrowheadLabelPosition(end == 1), Width: float64(l.LabelWidth), Height: float64(l.LabelHeight)})
			}
		}
	}
	if len(text) == 0 {
		return
	}
	var fixed []geo.Box
	for _, frame := range g.Objects {
		if !frame.IsGridDiagram() || !movableTopHeading(frame) {
			continue
		}
		b := panelHeading(frame)
		if b.TopLeft == nil || !slices.ContainsFunc(text, b.Overlaps) {
			continue
		}
		if fixed == nil {
			fixed = append(captionObstacles(nil, g.Edges, nil, len(text)), text...)
			for _, e := range g.Edges {
				// Keep complete decorated routes clear. For the crossing
				// itself, leave the empty space beside its last turn usable.
				if e.Label.Value != "" || e.HasIcon() || hasText(e) && !slices.Contains(links, e) {
					fixed = append(fixed, routeBox(e))
					continue
				}
				// Leave two pixels beyond the stroke when choosing
				// between the two ends of a title band.
				pad := e.StrokeWidth()/2 + 2
				for i, q := range e.Route[1:] {
					fixed = append(fixed, loopStrip(e.Route[i], q, pad))
				}
			}
		}
		moveHeading(frame, nil, fixed)
	}
}

// ClearTapEntry keeps a single vertical tap on an inner wire free of
// an automatic grid title. The caller has ruled out other connections.
func ClearTapEntry(frame *d2graph.Object, x float64) {
	if movableTopHeading(frame) {
		moveHeading(frame, []float64{x}, nil)
	}
}

func moveHeading(frame *d2graph.Object, lanes []float64, fixed []geo.Box) {
	b := panelHeading(frame)
	blocksEntry := func(x float64) bool {
		return x >= b.TopLeft.X-label.PADDING && x <= b.TopLeft.X+b.Width+label.PADDING
	}
	if b.TopLeft == nil || len(lanes) != 0 && !slices.ContainsFunc(lanes, blocksEntry) {
		return
	}
	// Keep the title in the measured band, above every child
	// (including its outside decorations).
	bottom := b.TopLeft.Y + b.Height + label.PADDING
	if slices.ContainsFunc(frame.ChildrenArray, func(child *d2graph.Object) bool {
		return child.TopLeft.Y-child.GetMargin().Top < bottom
	}) {
		return
	}
	for _, pos := range [...]label.Position{label.InsideTopLeft, label.InsideTopRight} {
		b.TopLeft = pos.GetPointOnBox(frame.Box, label.PADDING, b.Width, b.Height)
		if !slices.ContainsFunc(lanes, blocksEntry) && !slices.ContainsFunc(fixed, b.Overlaps) {
			frame.LabelPosition = new(pos.String())
			break
		}
	}
}
