package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func junctionDirection(scope *d2graph.Object) string {
	for ; scope != nil; scope = scope.Parent {
		if dir := scope.Direction.Value; dir != "" {
			return dir
		}
	}
	return ""
}

func horizontalJunctions(scope *d2graph.Object) bool {
	dir := junctionDirection(scope)
	return dir == "left" || dir == "right"
}

// Keep authored positioning, special layouts and sized containers in
// the general solver. An ordinary frame must wrap the whole host scope.
func plainJunctionObject(o, scope *d2graph.Object) bool {
	if o.Port != nil || o.Layout != nil || o.Top != nil || o.Left != nil || o.NearKey != nil || o.ELKLayerConstraint != "" ||
		o.HasIcon() || o.Is3D() || o.IsMultiple() || o.Attributes.LabelPosition != nil || o.HasOutsideBottomLabel() {
		return false
	}
	return !o.IsContainer() || scope.IsDescendantOf(o) && (o.Shape.Value == "" || o.Shape.Value == d2target.ShapeRectangle) && o.WidthAttr == nil && o.HeightAttr == nil
}

func junctionEndLabels(e *d2graph.Edge) bool {
	return e.SrcArrowhead != nil && e.SrcArrowhead.Label.Value != "" ||
		e.DstArrowhead != nil && e.DstArrowhead.Label.Value != ""
}

// When a single path is enclosed by ordinary frames, a branch may run
// straight through one or more of their walls. Only remove a frame from
// placement if every object at its level is accounted for by that path.
func canPlaceJunctionRows(g *d2graph.Graph, leaves []junctionLeaf) bool {
	h := leaves[0].host
	scope := h.Src.Parent
	if g.Root.Layout != nil || g.Root.Shape.Value != "" {
		return false
	}
	outside := 0
	for _, o := range g.Objects {
		if !plainJunctionObject(o, scope) {
			return false
		}
		if o.Parent != scope && !o.IsContainer() {
			outside++
		}
	}
	ordinary := 0
	for _, e := range g.Edges {
		if e.SrcTableColumnIndex != nil || e.DstTableColumnIndex != nil || e.HasIcon() || junctionEndLabels(e) || e.Attributes.LabelPosition != nil {
			return false
		}
		if e.IsBranch() {
			continue
		}
		ordinary++
		if e.Src.Parent != scope || e.Dst.Parent != scope {
			return false
		}
	}
	if ordinary+len(leaves) != len(g.Edges) {
		return false
	}
	for _, l := range leaves {
		if l.node.Parent != scope {
			outside--
		}
		if !scope.IsDescendantOf(l.node.Parent) {
			return false
		}
	}
	return outside == 0
}

func pairedJunctionHosts(g *d2graph.Graph, leaves []junctionLeaf) bool {
	h := leaves[0].host
	if len(g.Objects) != 2+len(leaves)+int(h.Src.Parent.Level()) || len(g.Edges) != 2+len(leaves) {
		return false
	}
	for _, e := range g.Edges {
		if !e.IsBranch() && !(e.Src == h.Src && e.Dst == h.Dst || e.Src == h.Dst && e.Dst == h.Src) {
			return false
		}
	}
	return true
}

func junctionCaptionSpan(e *d2graph.Edge, horizontal bool) float64 {
	if e.Label.Value == "" {
		return 0
	}
	var c d2target.Connection
	c.LabelWidth, c.LabelHeight, c.Language = e.LabelDimensions.Width, e.LabelDimensions.Height, e.Language
	_, _, w, h := c.LabelFillBounds(0, 0)
	if horizontal {
		return w
	}
	return h
}

// On a horizontal host the text runs beside each vertical stem. Keep the
// wider of two neighboring labels clear of the other stem. On a vertical
// host, put interior and exterior leaves on opposite sides of the frame.
func (r *junctionRow) reserve(horizontal bool) {
	h := r.host
	r.margin = junctionEndMargin(h)
	row := r.leaves
	n := len(row)
	r.clearance = 14
	for _, l := range row {
		r.clearance = max(r.clearance, l.radius+5)
	}
	pad := max(0, r.margin+max(12, r.clearance-2)-min(row[0].pitch, row[n-1].pitch)/2)
	if horizontal {
		for i := 1; i < n; i++ {
			a, b := row[i-1], row[i]
			row[i].before = max(0, max(a.caption, b.caption)+22-(a.pitch+b.pitch)/2)
		}
		for _, l := range [2]junctionLeaf{row[0], row[n-1]} {
			pad = max(pad, l.caption+14-l.pitch/2)
		}
	} else {
		for _, l := range row {
			if l.node.Parent != h.Src.Parent {
				for i := range row {
					row[i].opposite = row[i].node.Parent == h.Src.Parent
				}
				break
			}
		}
	}
	if h.Label.Value != "" {
		// Leave 14 px clearance either side of the painted label plus
		// 2 px for rounding when the route is exported.
		gap := junctionCaptionSpan(h, horizontal) + 2*r.clearance + 2
		mid := n / 2
		space := row[mid].pitch / 2
		if mid == 0 {
			space += pad - r.margin
		} else {
			space += row[mid-1].pitch / 2
		}
		row[mid].before = max(row[mid].before, gap-space)
	}
	r.room += int64(math.Ceil(2 * pad))
	for _, l := range row {
		r.room += int64(math.Ceil(l.before))
	}
}

// Restrict the temporary port projection to an induced subgraph.
func projectJunctionScope(g *d2graph.Graph, scope *d2graph.Object, keep func(*d2graph.Object) bool) func() {
	root, objects, edges := g.Root, g.Objects, g.Edges
	parent, children, byName := scope.Parent, scope.ChildrenArray, scope.Children
	id, dir := scope.ID, scope.Direction.Value
	// Preserve absolute IDs when the frame becomes the local root.
	scope.ID = scope.AbsID()
	scope.Direction.Value = junctionDirection(scope)
	if scope.Direction.Value == "" {
		scope.Direction.Value = "down"
	}
	g.Root, scope.Parent = scope, nil
	scope.Children = make(map[string]*d2graph.Object, len(byName))
	g.Objects, scope.ChildrenArray, g.Edges = nil, nil, nil
	for k, o := range byName {
		if keep(o) {
			scope.Children[k] = o
		}
	}
	for _, o := range children {
		if keep(o) {
			scope.ChildrenArray = append(scope.ChildrenArray, o)
		}
	}
	for _, o := range objects {
		if o.Parent == scope && keep(o) {
			g.Objects = append(g.Objects, o)
		}
	}
	for _, e := range edges {
		if keep(e.Src) && keep(e.Dst) {
			g.Edges = append(g.Edges, e)
		}
	}
	return func() {
		g.Root, g.Objects, g.Edges = root, objects, edges
		scope.Parent, scope.ChildrenArray, scope.Children = parent, children, byName
		scope.ID, scope.Direction.Value = id, dir
	}
}

func junctionContentBounds(g *d2graph.Graph) finishRect {
	scope := g.Root
	inf := math.Inf(1)
	b := finishRect{inf, inf, -inf, -inf}
	for _, o := range g.Objects {
		if o.Parent != scope {
			continue
		}
		b = b.union(finishBox(o.TopLeft, o.Width, o.Height))
	}
	for _, e := range g.Edges {
		for _, p := range e.Route {
			b = b.union(finishBox(p, 0, 0))
		}
		if e.Label.Value == "" {
			continue
		}
		c := d2exporter.ToConnection(e, g.Theme)
		if c.HasLabel() {
			if pt := c.GetLabelTopLeft(); pt != nil {
				x, y, w, h := c.LabelFillBounds(pt.X, pt.Y)
				b = b.union(finishRect{x, y, x + w, y + h})
			}
		}
	}
	return b
}

// Rebuild the frames from the inside out. A leaf outside the next wall
// keeps its position along the flow, so each tap still has a clear run.
func fitJunctionScopes(scope, parent *d2graph.Object, b finishRect, rows []junctionRow, horizontal bool) {
	const pad = 32
	// An outward stem may carry a large marker on its inner end.
	// Keep that marker inside the first wall with 8 px to spare.
	for _, r := range rows {
		for _, l := range r.leaves {
			if l.node.Parent == scope || l.tapDepth <= pad-8 {
				continue
			}
			pt := l.node.Center()
			extra := l.tapDepth + 8 - pad - l.stem
			if r.side < 0 {
				extra = -extra
			}
			if horizontal {
				pt.Y += extra
			} else {
				pt.X += extra
			}
			b = b.union(finishBox(pt, 0, 0))
		}
	}
	for ; parent != nil; scope, parent = parent, parent.Parent {
		top := max(pad, float64(scope.LabelDimensions.Height)+24)
		width := max(b[2]-b[0]+2*pad, float64(scope.LabelDimensions.Width)+2*pad)
		left := (b[0] + b[2] - width) / 2
		position := label.InsideTopCenter
		// Two outward lanes may need both walls. Leave the title to
		// the left of the first branch that crosses the top wall.
		if horizontal && scope.HasLabel() {
			for _, r := range rows {
				if r.side >= 0 {
					continue
				}
				for _, l := range r.leaves {
					if parent.IsDescendantOf(l.node.Parent) {
						position = label.InsideTopLeft
						extra := max(0, left+float64(scope.LabelDimensions.Width)+pad-l.node.Center().X)
						left -= extra
						width += extra
					}
				}
			}
		}
		scope.Box = geo.NewBox(geo.NewPoint(left, b[1]-top), width, b[3]-b[1]+top+pad)
		if scope.HasLabel() {
			scope.LabelPosition = new(position.String())
		}
		b = finishBox(scope.TopLeft, scope.Width, scope.Height)
		for _, r := range rows {
			for _, l := range r.leaves {
				o := l.node
				if o.Parent != parent {
					continue
				}
				if r.side < 0 && horizontal {
					o.TopLeft.Y = scope.TopLeft.Y - l.stem - o.Height/2
				} else if r.side < 0 {
					o.TopLeft.X = scope.TopLeft.X - l.stem - o.Width/2
				} else if horizontal {
					o.TopLeft.Y = scope.TopLeft.Y + scope.Height + l.stem - o.Height/2
				} else {
					o.TopLeft.X = scope.TopLeft.X + scope.Width + l.stem - o.Width/2
				}
				b = b.union(finishBox(o.TopLeft, o.Width, o.Height))
			}
		}
	}
}

func junctionEndMargin(h *d2graph.Edge) float64 {
	a, b := h.Arrowheads()
	width := h.StrokeWidth()
	x, _ := a.InkDimensions(width)
	y, _ := b.InkDimensions(width)
	c := d2target.Connection{StrokeWidth: width, SrcArrow: a, DstArrow: b}
	in := c.EndpointInsets(h.EndpointStrokeWidths())
	return math.Ceil(max(x+in[0], y+in[1]))
}

// Rounding two differently sized shapes can put their contacts a pixel
// apart. With no other incident edges, translate the destination and its
// traced contact together instead of splitting an otherwise usable run.
func straightenJunctionHost(h *d2graph.Edge, horizontal bool) {
	if h.IsCurve || len(h.Route) != 4 {
		return
	}
	a, b, c, d := h.Route[0], h.Route[1], h.Route[2], h.Route[3]
	dx, dy := b.X-c.X, b.Y-c.Y
	if math.Abs(dx)+math.Abs(dy) > 1 {
		return
	}
	if horizontal {
		if dx != 0 || a.Y != b.Y || c.Y != d.Y || (b.X-a.X)*(d.X-c.X) <= 0 {
			return
		}
	} else if dy != 0 || a.X != b.X || c.X != d.X || (b.Y-a.Y)*(d.Y-c.Y) <= 0 {
		return
	}
	h.Dst.TopLeft = geo.NewPoint(h.Dst.TopLeft.X+dx, h.Dst.TopLeft.Y+dy)
	h.Route = []*geo.Point{a, geo.NewPoint(d.X+dx, d.Y+dy)}
}

// A request and its reply share a span, as do two calls in the same
// direction. Place the terminals once and give each lane its exposed side.
// Retain the original edge order, markers and endpoint orientation.
func placeJunctionLanes(ctx context.Context, g *d2graph.Graph, rows []junctionRow, horizontal bool) error {
	a, b := g.Edges[0], g.Edges[1]
	var length int64
	var span float64
	for _, e := range g.Edges {
		if e.Language != "" || continuityHidden(e.Style) || e.Style.Stroke != nil && e.Style.Stroke.Value == "transparent" {
			return errJunctionSpace
		}
		x, y := e.Arrowheads()
		_, u := x.Dimensions(e.StrokeWidth())
		_, v := y.Dimensions(e.StrokeWidth())
		span += max(u, v, e.StrokeWidth()) / 2
		length = max(length, int64(math.Ceil(junctionCaptionSpan(e, horizontal)+2*junctionEndMargin(e)+24)))
	}
	if len(rows) == 2 && len(rows[0].leaves) == 1 && len(rows[1].leaves) == 1 {
		// A common offset keeps the two branches on the same axis.
		before := max(rows[0].leaves[0].before, rows[1].leaves[0].before)
		for i := range rows {
			r := &rows[i]
			r.room += int64(math.Ceil(before - r.leaves[0].before))
			r.leaves[0].before = before
		}
	}
	for _, r := range rows {
		length = max(length, r.room)
	}
	original := g.Edges
	defer func() { g.Edges = original }()
	g.Edges = original[:1]
	tracks := planJunctionTracks(g, map[string]int64{a.AbsID(): length})
	if tracks == nil {
		return errJunctionSpace
	}
	if err := tracks.place(ctx, g); err != nil {
		return err
	}
	if len(a.Route) != 2 {
		return errJunctionSpace
	}
	b.Route = []*geo.Point{a.Route[0].Copy(), a.Route[1].Copy()}
	if b.Src != a.Src {
		b.Route[0], b.Route[1] = b.Route[1], b.Route[0]
	}
	// Prefer the bottom wall for an external observer, away from the title.
	if horizontal {
		for _, r := range rows {
			if r.host != a {
				continue
			}
			for _, l := range r.leaves {
				if l.node.Parent != g.Root {
					a, b = b, a
					break
				}
			}
		}
	}
	gap := max(20, span+4)
	lo, hi := -math.MaxFloat64, math.MaxFloat64
	for _, o := range g.Objects {
		if o.Style.BorderRadius != nil {
			return errJunctionSpace
		}
		start, width := o.TopLeft.X, o.Width
		if horizontal {
			start, width = o.TopLeft.Y, o.Height
		}
		lo, hi = max(lo, start+6), min(hi, start+width-6)
	}
	if hi-lo < gap {
		return errJunctionSpace
	}
	for i, e := range [2]*d2graph.Edge{a, b} {
		v := (lo+hi)/2 + (float64(i)-.5)*gap
		for _, pt := range e.Route {
			if horizontal {
				pt.Y = v
			} else {
				pt.X = v
			}
		}
		if e.Label.Value != "" {
			pos := label.OutsideTopCenter
			src, dst := e.Route[0], e.Route[1]
			if (horizontal && src.X > dst.X || !horizontal && src.Y < dst.Y) != (i == 1) {
				pos = label.OutsideBottomCenter
			}
			e.LabelPosition, e.LabelPercentage = new(pos.String()), nil
		}
	}
	for i := range rows {
		r := &rows[i]
		r.side = 1
		if r.host == a {
			r.side = -1
		}
		for j := range r.leaves {
			l := &r.leaves[j]
			l.opposite = false
			if !horizontal {
				l.stem = max(l.stem, float64(r.host.LabelDimensions.Width)+18+l.node.Width/2)
			}
		}
	}
	return nil
}
