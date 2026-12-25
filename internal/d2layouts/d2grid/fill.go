package d2grid

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// Named grids are measured bottom-up, then receive their final space
// top-down. Keep the original slots so that gutters added by routing,
// outside labels and fitted shapes survive the second pass.
type gridFrame struct {
	insets                  geo.Spacing
	cells                   []measuredCell
	innerWidth, innerHeight float64
	extraWidth, extraHeight float64
	lanes                   map[*d2graph.Edge]clearanceLane
}

type slotBounds struct {
	width, height  float64
	insetX, insetY float64
}

type nestedCell struct {
	placement *Placement
	edges     []*d2graph.Edge
}

// CanFill reports whether a parent can still change this grid's track sizes.
func (p *Placement) CanFill() bool {
	return p != nil && p.gd.frame != nil
}

// Attach retains a child layout until this grid receives its final size.
// Internal routes of ordinary diagrams move rigidly with their contents.
func (p *Placement) Attach(cell *d2graph.Object, child *Placement, edges []*d2graph.Edge) {
	if p.children == nil {
		p.children = make(map[*d2graph.Object]nestedCell)
	}
	p.children[cell] = nestedCell{child, edges}
}

// Fill distributes the available space once, even through a stack of nested
// frames. Route affected connections together, after all endpoints have moved.
func (p *Placement) Fill(ctx context.Context, g *d2graph.Graph, container *d2graph.Object) error {
	if !p.CanFill() {
		return nil
	}
	if ports := portLayout(ctx); ports != nil && ports.Frame == container {
		ports.placement = p
		return nil
	}
	return p.fillFrame(ctx, g, g.Root, container)
}

// The parent's placeholder may sit anywhere on the board and still
// have a centered label. Check local captions against the nested root,
// which has the actual title position. Only its final size comes from
// the parent. PositionNested will later translate the entire panel.
func (p *Placement) fillFrame(ctx context.Context, g *d2graph.Graph, root, owner *d2graph.Object) error {
	var dx, dy float64
	if root.Width != owner.Width || root.Height != owner.Height {
		before := root.LayoutInnerBox()
		root.Width, root.Height = owner.Width, owner.Height
		after := root.LayoutInnerBox()
		dx, dy = after.TopLeft.X-before.TopLeft.X, after.TopLeft.Y-before.TopLeft.Y
	}
	var changed changedRoutes
	p.fill(root, dx, dy, &changed)
	if len(changed.edges) == 0 {
		return nil
	}
	if changed.lanes != nil {
		ctx = context.WithValue(ctx, clearanceKey{}, changed.lanes)
	}
	if changed.bars != nil {
		ctx = context.WithValue(ctx, barRoutesKey{}, changed.bars)
	}
	if err := p.router(ctx, g, changed.edges); err != nil {
		return err
	}
	for _, panel := range changed.panels {
		panel.grid.checkCaptions(panel.box)
		panel.grid.finishRoutes(panel.box)
	}
	return nil
}

type routedPanel struct {
	grid *Placement
	box  *d2graph.Object
}

type changedRoutes struct {
	panels []routedPanel
	edges  []*d2graph.Edge
	lanes  map[*d2graph.Edge]clearanceLane
	bars   map[*d2graph.Edge][2]geo.Point
}

func (r *changedRoutes) add(gd *gridDiagram, edges []*d2graph.Edge) {
	r.edges = append(r.edges, edges...)
	for e, lane := range gd.frame.lanes {
		if r.lanes == nil {
			r.lanes = make(map[*d2graph.Edge]clearanceLane)
		}
		r.lanes[e] = lane
	}
	for e, path := range gd.barRoutes(edges) {
		if r.bars == nil {
			r.bars = make(map[*d2graph.Edge][2]geo.Point)
		}
		r.bars[e] = path
	}
}

func moveEdges(edges []*d2graph.Edge, dx, dy float64) {
	if dx != 0 || dy != 0 {
		for _, e := range edges {
			e.Move(dx, dy)
		}
	}
}

// dx and dy are the translation of the frame's interior since injection.
// A rigid translation can keep every bend and label in an existing route.
func (p *Placement) fill(container *d2graph.Object, dx, dy float64, changed *changedRoutes) bool {
	gd := p.gd
	if !gd.linkedNames {
		// These names made way for the first routes. The final ones may
		// need a lane there and leave the usual place free.
		for o, pos := range gd.names {
			o.LabelPosition = new(pos.String())
		}
	}
	f := gd.frame
	inner := container.LayoutInnerBox()
	// Give flexible tracks the whole surplus in one pass, whether it
	// came from the title, an explicit minimum or a larger parent slot.
	// Undo the initial centering only to the extent the tracks can grow.
	width := max(0, inner.Width-f.innerWidth) + f.extraWidth
	height := max(0, inner.Height-f.innerHeight) + f.extraHeight
	x, shiftX := gd.growth(width, gd.columns, gd.widths, gd.sharedWidth, true)
	y, shiftY := gd.growth(height, gd.rows, gd.heights, gd.sharedHeight, false)
	shiftX -= f.extraWidth / 2
	shiftY -= f.extraHeight / 2
	dx, dy = dx+shiftX, dy+shiftY
	resized := x != nil || y != nil
	if !resized && dx == 0 && dy == 0 && len(p.children) == 0 {
		p.checkCaptions(container)
		p.finishRoutes(container)
		return false
	}
	// The track boundaries must be sampled before the cells move.
	adjust := resized && len(p.direct) != 0 && !p.shiftStripLinks(x, y, dx, dy)
	var stretch *routeStretch
	if adjust {
		stretch = p.measureRoutes(x, y, dx, dy)
	}
	nestedChanged := false
	for i, o := range gd.objects {
		child, nested := p.children[o]
		var old geo.Point
		if nested && resized {
			// Rectangles share their top-left point with the inner box.
			// Save its coordinates before moving the enclosing cell.
			old = *o.LayoutInnerBox().TopLeft
		}
		mx, my := dx, dy
		if resized {
			a := gd.area(i)
			var dw, dh float64
			if x != nil {
				mx += x[a.Column]
				dw = x[a.Column+a.Columns] - x[a.Column]
			}
			if y != nil {
				my += y[a.Row]
				dh = y[a.Row+a.Rows] - y[a.Row]
			}
			if f.cells == nil {
				o.Width += dw
				o.Height += dh
			} else {
				slot := gd.slots[i]
				before := *o.Box
				left, top := f.cells[i].place(o, slot.width+dw, slot.height+dh)
				if stretch != nil && f.cells[i].margin == (geo.Spacing{}) && (slot.insetX > 0 || slot.insetY > 0) {
					tx, ty := mx+left-slot.insetX, my+top-slot.insetY
					w, h := o.Width, o.Height
					stretch.keepLanes(o, before, slot, tx, ty, p.direct)
					left += (w - o.Width) / 2
					top += (h - o.Height) / 2
				}
				mx += left - slot.insetX
				my += top - slot.insetY
				gd.slots[i] = slotBounds{slot.width + dw, slot.height + dh, left, top}
			}
		}
		o.TopLeft.X += mx
		o.TopLeft.Y += my
		if !nested {
			continue
		}
		if resized {
			inner := o.LayoutInnerBox()
			mx, my = inner.TopLeft.X-old.X, inner.TopLeft.Y-old.Y
		}
		if child.placement != nil {
			if child.placement.fill(o, mx, my, changed) {
				nestedChanged = true
			}
		} else {
			for _, c := range o.ChildrenArray {
				c.MoveWithDescendants(mx, my)
			}
			moveEdges(child.edges, mx, my)
		}
	}
	prior := len(changed.edges)
	if !resized {
		moveEdges(p.direct, dx, dy)
	} else if adjust {
		if stretch == nil {
			// The router needs the final bar positions, after moving all cells.
			changed.add(gd, p.direct)
		} else {
			if p.moveTips && gd.linkedNames {
				stretch.orderTurns(p.direct)
			}
			for _, e := range p.direct {
				if !stretch.apply(e) {
					changed.edges = append(changed.edges, e)
				}
			}
		}
	}
	// Only inspect the final routes. If one has to be routed again,
	// the previous panel coordinates are no longer comparable.
	if stretch != nil && p.moveTips && len(p.direct) > 1 && len(changed.edges) == prior {
		plan := loopPlan{frame: container, objects: gd.objects, edges: p.direct, final: true, inner: container.LayoutInnerBox()}
		if plan.bounded() {
			plan.freeStraight(p.direct)
			// A moved turn or crossing can free a lane for an earlier tip.
			moved := plan.separateTips(p.direct)
			if plan.separateCrossings() || moved {
				plan.separateTips(p.direct)
			}
		}
	}
	if len(changed.edges) == prior {
		p.checkCaptions(container)
		p.finishRoutes(container)
	} else if p.canCheckCaptions() {
		// A stretched loop can be replaced by the router. Check captions
		// in small, self-contained panels only once the new path exists.
		changed.panels = append(changed.panels, routedPanel{p, container})
	}
	if resized || nestedChanged {
		changed.edges = append(changed.edges, p.cross...)
	} else {
		moveEdges(p.cross, dx, dy)
	}
	return resized || nestedChanged || shiftX != 0 || shiftY != 0
}

// When a single row gets wider, both faces of each interior gap move
// together. Keep straight routes in those gaps, including their labels.
// If any link needs rerouting, leave the entire group to the router.
func (p *Placement) shiftStripLinks(x, y []float64, dx, dy float64) bool {
	gd := p.gd
	if gd.mapped != nil || gd.frame.cells != nil || len(p.children) != 0 || len(p.cross) != 0 {
		return false
	}
	horizontal := gd.rows == 1 && x != nil && y == nil
	if !horizontal && !(gd.columns == 1 && y != nil && x == nil) {
		return false
	}
	index := make(map[*d2graph.Object]int, len(gd.objects))
	for i, o := range gd.objects {
		index[o] = i
	}
	for _, e := range p.direct {
		i, j := index[e.Src], index[e.Dst]
		if len(e.Route) != 2 || e.IsCurve || i+1 != j && j+1 != i {
			return false
		}
		a, b := e.Route[0], e.Route[1]
		if horizontal && a.Y != b.Y || !horizontal && a.X != b.X {
			return false
		}
	}
	for _, e := range p.direct {
		boundary := max(index[e.Src], index[e.Dst])
		if horizontal {
			e.Move(dx+x[boundary], dy)
		} else {
			e.Move(dx, dy+y[boundary])
		}
	}
	return true
}

// growth gives the displacement of each boundary. Auto shares the surplus
// between tracks with a flexible cell. Explicit proportions apply to the
// final total, so enlarging a nested grid does not compound rounding errors.
func (gd *gridDiagram) growth(extra float64, n int, policy d2graph.GridTracks, shared float64, horizontal bool) ([]float64, float64) {
	if extra < 1 || len(policy) == 1 && policy[0] == 0 {
		return nil, extra / 2
	}
	offsets := make([]float64, n+1)
	if len(policy) == 0 {
		for i, o := range gd.objects {
			if horizontal {
				if o.WidthAttr != nil || o.GridSizing != nil && o.GridSizing.FitWidth {
					continue
				}
			} else if o.HeightAttr != nil || o.GridSizing != nil && o.GridSizing.FitHeight {
				continue
			}
			start, length, _ := gd.span(i, horizontal)
			for j := start + 1; j <= start+length; j++ {
				offsets[j] = 1
			}
		}
	} else {
		for i := range n {
			offsets[i+1] = float64(policy[min(i, len(policy)-1)])
		}
	}
	for i := 1; i <= n; i++ {
		offsets[i] += offsets[i-1]
	}
	total := offsets[n]
	if total == 0 {
		return nil, extra / 2
	}
	pixels := math.Floor(extra)
	for i, weight := range offsets {
		offsets[i] = math.Round((shared+pixels)*weight/total) - math.Round(shared*weight/total)
	}
	return offsets, (extra - pixels) / 2
}
