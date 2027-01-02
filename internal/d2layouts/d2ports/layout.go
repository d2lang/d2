// Package d2ports lays out named connection points on shape boundaries.
package d2ports

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2grid"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// NeedsProjection reports whether the layout engine needs a shape-only
// view of the graph before we can attach the real connection endpoints.
func NeedsProjection(g *d2graph.Graph) bool {
	if g.HasEdgeEndpoints() || g != nil && g.Root.IsCycle() {
		return true
	}
	if g != nil {
		for _, o := range g.Objects {
			if o.Port != nil || o.IsCycle() {
				return true
			}
		}
	}
	return false
}

// Each owner exposes one fixed-size node to the surrounding layout. Its
// contents are an independent layout, with space reserved for the interface.
// Keep these projections separate from the semantic graph. In particular,
// references, edge indices and endpoint identities must survive layout.
type scope struct {
	graph   *d2graph.Graph
	owner   *d2graph.Object
	depth   int
	objects map[string]*d2graph.Object
	edges   map[string]*d2graph.Edge
	bounds  *geo.Box
	inset   geo.Point
	grid    *d2grid.PortLayout
}

type projectionScopeKey struct{}

// PlacementOnly reports whether restoration discards every requested path.
// A branch projects onto one end of its host for ranking. It gets a new
// route to the actual tap only after all nested contents have been restored.
func PlacementOnly(ctx context.Context, g *d2graph.Graph, edges []*d2graph.Edge) bool {
	s, _ := ctx.Value(projectionScopeKey{}).(*scope)
	if s == nil || g != s.graph {
		return false
	}
	// Only edges recorded in s.edges are copied back. Missing keys
	// are temporary wires between owners that get routed separately.
	for _, e := range edges {
		if e == nil {
			return false
		}
		if orig := s.edges[e.AbsID()]; orig != nil && !orig.IsBranch() {
			return false
		}
	}
	return true
}

func (s *scope) gridLayout() *d2grid.PortLayout {
	if s.grid == nil {
		s.grid = &d2grid.PortLayout{}
	}
	return s.grid
}

type plan struct {
	scopes    []*scope
	at        map[*d2graph.Object]*scope
	proxy     map[*d2graph.Object]*d2graph.Object
	owners    map[*d2graph.Object]*host
	pins      map[*d2graph.Object]*pin
	wires     []*d2graph.Edge
	curves    map[*d2graph.Edge][]*geo.Point
	branches  []*d2graph.Edge
	guide     BranchGuide
	ranked    bool // Preserve clear sockets and tap runs on explicitly ranked TALA boards.
	junctions bool // TALA can reserve marker space on tapped boards.
	refine    bool // TALA can adjust the port placement and try direct routes.
	solePeer  map[*d2graph.Object]*d2graph.Object
}

func Layout(ctx context.Context, g *d2graph.Graph, engine string, layout d2graph.LayoutGraph) error {
	return LayoutWithBranches(ctx, g, engine, layout, nil)
}

// BranchLayout can try different routing orders on the same placed board.
// The callback must route all branches. Changing its order never reorders
// the graph or changes the indices that identify its connections.
type BranchLayout func(branches []*d2graph.Edge, route BranchRouter) error

// A guide proposes one projection per branch for a straight-only trial.
// A nil point, missed projection or blocked route returns ErrBranchDetour.
// Retry with a nil guide for the ordinary search, including detours.
var ErrBranchDetour = errors.New("no direct route for branch")

type BranchRouter func(order []*d2graph.Edge, guide BranchGuide) error
type BranchGuide func(BranchGeometry) *geo.Point

// BranchGeometry is a read-only view of the rendered paths and obstacles
// at the time the router chooses the taps. Source and Target are empty at
// shape ends. From and To are the preferred sites on a pair of wires.
type BranchGeometry struct {
	Edge           *d2graph.Edge
	Source, Target d2target.IconMotionPath
	From, To       geo.Point
	Obstacles      []*geo.Box
	Lines          [][]*geo.Point
}

func LayoutWithBranches(ctx context.Context, g *d2graph.Graph, engine string, layout d2graph.LayoutGraph, branches BranchLayout) error {
	return layoutWithBranches(ctx, g, engine, layout, branches, nil, nil)
}

// CycleLayout lets TALA measure a circular scope bottom-up, then orient
// its children once the enclosing layout has placed the callers. Route
// runs on the real endpoints after port placement and before branch taps.
type CycleLayout interface {
	Measure(ctx context.Context, owner *d2graph.Object, part *d2graph.Graph) (*geo.Box, error)
	Place(ctx context.Context, owner *d2graph.Object, offset geo.Point) error
	Route(ctx context.Context, g *d2graph.Graph) error
}

func LayoutWithCycles(ctx context.Context, g *d2graph.Graph, layout d2graph.LayoutGraph, cycles CycleLayout) error {
	return layoutWithBranches(ctx, g, "tala", layout, nil, nil, cycles)
}

func layoutWithBranches(ctx context.Context, g *d2graph.Graph, engine string, layout d2graph.LayoutGraph, branches BranchLayout, taps pipelineTaps, cycles CycleLayout) error {
	p := &plan{
		at:     make(map[*d2graph.Object]*scope),
		proxy:  make(map[*d2graph.Object]*d2graph.Object),
		owners: make(map[*d2graph.Object]*host),
		pins:   make(map[*d2graph.Object]*pin),
	}
	p.collect(g)
	if cycles != nil {
		// Each cycle is atomic to its parent. Its container children in
		// turn need a measured body before we can solve for the radius.
		for _, o := range g.Objects {
			if (o.IsCycle() || o.Parent.IsCycle() && o.IsContainer()) && p.owners[o] == nil {
				p.owners[o] = &host{node: o}
			}
		}
	}
	p.project(g.Root, 0)
	for _, o := range p.proxy {
		// A sequence finds the frame of a note through its references.
		o.References = slices.Clone(o.References)
		for i := range o.References {
			ref := &o.References[i]
			if frame := p.proxy[ref.ScopeObj]; frame != nil {
				ref.ScopeObj = frame
			}
		}
	}
	p.sanitizeNearKeys(g)
	tala := strings.EqualFold(engine, "tala")
	p.connect(g, tala && p.fixedPortBoard(g))
	p.junctions = tala && len(p.branches) != 0
	p.ranked = tala && g.Root.IsHierarchical() && !g.Root.IsNonOrthogonalHierarchy()
	p.refine = taps != nil || cycles == nil && tala && p.canRefine(g)
	for i := len(p.scopes) - 1; i >= 0; i-- {
		s := p.scopes[i]
		var stages []*host
		var face string
		if p.refine && i == 0 {
			stages, face = p.pipeline(g, s.graph, taps)
			if taps != nil && len(stages) == 0 {
				return ErrBranchDetour
			}
		}
		for _, o := range s.graph.Objects {
			if h := p.owners[s.objects[o.AbsID()]]; h != nil {
				if cycles == nil || !h.singleSocket() {
					h.measure(o)
				}
				if o.Parent.IsGridDiagram() {
					tabs := geo.Spacing{
						Left: h.tabProtrusion("left"), Right: h.tabProtrusion("right"),
						Top: h.tabProtrusion("top"), Bottom: h.tabProtrusion("bottom"),
					}
					if tabs != (geo.Spacing{}) {
						s.gridLayout().AddTabs(o, tabs)
					}
				}
			}
		}
		if len(stages) > 0 {
			p.placePipeline(s.graph, stages, face, taps)
		}
		if cycles != nil && s.owner.IsCycle() {
			var err error
			s.bounds, err = cycles.Measure(ctx, s.owner, s.graph)
			if err != nil {
				return err
			}
			continue
		}
		if h := p.owners[s.owner]; h.gridFrame() && len(h.sides) > 0 {
			h.prepareGrid()
		}
		layoutCtx := s.grid.WithContext(ctx)
		if p.ranked && p.junctions {
			layoutCtx = context.WithValue(layoutCtx, projectionScopeKey{}, s)
		}
		if err := layout(layoutCtx, s.graph); err != nil {
			return err
		}
		if p.owners[s.owner].gridFrame() {
			// The grid has already measured the entire host, including
			// the frame, title and insets, in frame-local coordinates.
			s.bounds = s.graph.Root.Box
		} else {
			s.bounds = bounds(s.graph)
		}
	}
	for _, s := range p.scopes {
		if cycles != nil && s.owner.IsCycle() {
			if err := cycles.Place(ctx, s.owner, s.offset()); err != nil {
				return err
			}
		}
		if err := s.grid.Fill(ctx, s.graph, s.owner); err != nil {
			return err
		}
		s.restore(p)
	}
	// An outer port may align with a port on a nested child.
	for i := len(p.scopes) - 1; i >= 0; i-- {
		for _, o := range p.scopes[i].objects {
			if h := p.owners[o]; h != nil {
				h.place()
			}
		}
	}
	// The engine does not know the ports of a face. Move the end of a
	// connection that it attached to one. A straight line, whose ends can be
	// a pixel off, needs its other end moved too. Route it like the wires of
	// the ports, as well as one that would now run through a shape.
	for _, e := range g.Edges {
		n := len(e.Route)
		if n < 2 || e.IsBranch() || e.Src.Port != nil || e.Dst.Port != nil {
			continue
		}
		a, b := e.Route[0], e.Route[n-1]
		if p.socketSide(e.Src, a, e.Route[1])+p.socketSide(e.Dst, b, e.Route[n-2]) == "" {
			continue
		}
		crossed := shapesCrossed(g, e)
		tl, br := geo.Route(e.Route).GetBoundingBox()
		if d := min(br.X-tl.X, br.Y-tl.Y); d > 1 || n > 2 && d == 1 {
			p.slideContact(e.Src, a, e.Route[1], e.Route[min(2, n-1)])
			p.slideContact(e.Dst, b, e.Route[n-2], e.Route[max(0, n-3)])
		}
		if e.Src != e.Dst && (p.socketSide(e.Src, a, e.Route[1])+p.socketSide(e.Dst, b, e.Route[n-2]) != "" || shapesCrossed(g, e) > crossed) {
			e.Route = nil
			p.wires = append(p.wires, e)
		}
	}
	if !g.Root.IsCycle() {
		p.align(g)
	}
	if cycles != nil {
		for _, e := range p.wires {
			e.Route = nil
		}
		if err := cycles.Route(ctx, g); err != nil {
			return err
		}
		p.wires = slices.DeleteFunc(p.wires, func(e *d2graph.Edge) bool { return len(e.Route) != 0 })
		if len(p.wires) > 0 {
			p.measureCurves(g)
		}
	}
	for _, e := range p.branches {
		e.Route = nil
	}
	if err := p.routeEdges(ctx, g, cycles != nil); err != nil {
		return err
	}
	if len(p.branches) != 0 {
		if branches == nil {
			return p.routeBranches(ctx, g)
		}
		return branches(p.branches, func(order []*d2graph.Edge, guide BranchGuide) error {
			p.branches, p.guide = order, guide
			return p.routeBranches(ctx, g)
		})
	}
	return nil
}

// fixedPortBoard reports whether the outer placement is independent of
// its connections. Even a single free object can move when a constraint is
// removed. Nested scopes still need their routes to measure the enclosing
// box, and ordinary endpoints may have labels positioned by the router.
func (p *plan) fixedPortBoard(g *d2graph.Graph) bool {
	if !g.IsWholeLayout() || g.Root.Shape.Value != "" || g.Root.IsGridDiagram() {
		return false
	}
	for _, e := range g.Edges {
		if e.Src.Port == nil || e.Dst.Port == nil {
			return false
		}
	}
	for _, o := range g.Root.ChildrenArray {
		if o.Left == nil || o.Top == nil || o.NearKey != nil || o.IsGridDiagram() {
			return false
		}
		if p.owners[o] == nil {
			// Pinned text and unlabeled images are common diagram keys.
			decoration := o.Shape.Value == d2target.ShapeText || (o.Shape.Value == d2target.ShapeImage && !o.HasLabel())
			if o.IsContainer() || !decoration {
				return false
			}
		}
		if o.HasIcon() && o.Attributes.IconPosition == nil {
			return false
		}
	}
	return true
}

func (p *plan) project(owner *d2graph.Object, depth int) {
	g := owner.Graph
	part := d2graph.NewGraph()
	part.Theme, part.Data = g.Theme, g.Data
	part.RootLevel = int(owner.Level())
	part.IsPartialLayout = depth > 0 || g.IsPartialLayout
	part.Root.Attributes = owner.Attributes
	if depth > 0 {
		// Placement attributes belong to the external box. Reapplying a pin
		// or a near inside its own contents would move it a second time.
		part.Root.NearKey = nil
		part.Root.Left, part.Root.Top = nil, nil
		if p.owners[owner].gridFrame() {
			part.Root.LabelDimensions = owner.LabelDimensions
			part.Root.LabelPosition, part.Root.IconPosition = owner.LabelPosition, owner.IconPosition
		} else {
			part.Root.WidthAttr, part.Root.HeightAttr = nil, nil
		}
	}
	s := &scope{graph: part, owner: owner, depth: depth, objects: make(map[string]*d2graph.Object), edges: make(map[string]*d2graph.Edge)}
	p.scopes = append(p.scopes, s)
	if h := p.owners[owner]; h != nil {
		h.body = s
		// Stack internal stages parallel to the faces carrying the ports.
		if part.Root.Direction.Value == "" {
			part.Root.Direction.Value = "down"
			if len(h.sides["top"])+len(h.sides["bottom"]) > len(h.sides["left"])+len(h.sides["right"]) {
				part.Root.Direction.Value = "right"
			}
		}
	}
	var visit func(*d2graph.Object, *d2graph.Object)
	visit = func(orig, parent *d2graph.Object) {
		for _, child := range orig.ChildrenArray {
			if child.Port != nil {
				continue
			}
			o := *child
			if o.IsCycle() {
				// This is the outside of a measured cycle. Only its
				// inner scope should request circular placement.
				o.Layout, o.Cycle = nil, nil
			}
			o.Box = &geo.Box{Width: child.Width, Height: child.Height}
			o.Graph, o.Parent = part, parent
			o.Children, o.ChildrenArray = make(map[string]*d2graph.Object), nil
			key := o.ID
			if o.SequencePath != nil {
				key = o.AbsID()
			}
			parent.Children[strings.ToLower(key)] = &o
			parent.ChildrenArray = append(parent.ChildrenArray, &o)
			part.Objects = append(part.Objects, &o)
			p.at[child], p.proxy[child] = s, &o
			s.objects[o.AbsID()] = child
			if p.owners[child] != nil {
				if child.IsContainer() {
					// Preserve container title FontSize, non-bold weight, and default
					// outside-top-left icon placement on the leaf proxy so outer layout
					// measures and spaces them accurately.
					if child.Style.FontSize == nil && child.OuterSequenceDiagram() == nil && child.Shape.Value != d2target.ShapeText {
						o.Style.FontSize = &d2graph.Scalar{Value: strconv.Itoa(child.Level().LabelSize())}
					}
					if child.Style.Bold == nil {
						o.Style.Bold = &d2graph.Scalar{Value: "false"}
					}
					if child.HasIcon() && child.Attributes.IconPosition == nil {
						o.Attributes.IconPosition = &d2graph.Scalar{Value: "outside-top-left"}
						o.IconPosition = new(label.OutsideTopLeft.String())
					}
					p.project(child, depth+1)
				}
			} else {
				visit(child, &o)
			}
		}
	}
	visit(owner, part.Root)
}

func relKeyPath(o *d2graph.Object) *d2ast.KeyPath {
	var parts []*d2ast.StringBox
	for cur := o; cur != nil && cur.Parent != nil; cur = cur.Parent {
		var s d2ast.String
		if cur.ID != cur.IDVal {
			s = d2ast.FlatDoubleQuotedString(cur.IDVal)
		} else {
			s = d2ast.RawString(cur.IDVal, true)
		}
		parts = append(parts, d2ast.MakeValueBox(s).StringBox())
	}
	slices.Reverse(parts)
	return &d2ast.KeyPath{Path: parts}
}

// Rewrite or drop NearKey references on projected proxies so inner and outer
// scopes never pass missing or cross-boundary object keys to the layout engine.
func (p *plan) sanitizeNearKeys(g *d2graph.Graph) {
	for _, orig := range g.Objects {
		if orig.NearKey == nil {
			continue
		}
		proxy := p.proxy[orig]
		if proxy == nil {
			continue
		}
		origTarget, ok := g.Root.HasChild(d2graph.Key(orig.NearKey))
		if !ok || origTarget == nil {
			continue
		}
		target := ownerOf(origTarget)
		srcScope := p.at[orig]
		dstScope := p.at[target]
		if srcScope == nil || dstScope == nil {
			proxy.NearKey = nil
			continue
		}
		if srcScope == dstScope {
			if target == orig {
				proxy.NearKey = nil
			} else if srcScope.depth > 0 || target != origTarget {
				if tp := p.proxy[target]; tp != nil {
					proxy.NearKey = relKeyPath(tp)
				}
			}
			continue
		}
		// Lift deeper targets up to srcScope's proxy when possible; otherwise drop
		// the cross-boundary constraint during inner layout so the engine does not fail.
		anc := target
		for p.at[anc] != nil && p.at[anc].depth > srcScope.depth {
			anc = p.at[anc].owner
		}
		if anc != nil && p.at[anc] == srcScope && anc != orig {
			if ap := p.proxy[anc]; ap != nil {
				proxy.NearKey = relKeyPath(ap)
				continue
			}
		}
		proxy.NearKey = nil
	}
}

func ownerOf(o *d2graph.Object) *d2graph.Object {
	if o.Port != nil {
		return o.Parent
	}
	return o
}

// Use flow direction on both the branch and its host. Reversing either
// spelling (a -> b and b <- a) must produce the same placement constraint.
func branchPeer(e *d2graph.Edge, src bool) *d2graph.Object {
	host := e.DstEdge
	if src {
		host = e.SrcEdge
	}
	start := src != (e.SrcArrow && !e.DstArrow)
	if start != (host.SrcArrow && !host.DstArrow) {
		return host.Src
	}
	return host.Dst
}

// Lift cross-boundary endpoints to their nearest common scope. Multiple
// wires on the same pair of boxes need just one placement constraint.
func (p *plan) connect(g *d2graph.Graph, fixedOuter bool) {
	seen := make(map[[2]*d2graph.Object]bool)
	hosts := make(map[*d2graph.Edge]bool)
	for _, e := range g.Edges {
		if e.IsBranch() {
			hosts[e.SrcEdge], hosts[e.DstEdge] = true, true
			continue
		}
		a, b := ownerOf(e.Src), ownerOf(e.Dst)
		if a == e.Src && b == e.Dst && p.at[a] == p.at[b] {
			seen[[2]*d2graph.Object{a, b}] = true
		}
	}
	for _, e := range g.Edges {
		a, b := ownerOf(e.Src), ownerOf(e.Dst)
		if e.IsBranch() {
			p.branches = append(p.branches, e)
			// A dependency on a wire also relates the branch to its
			// endpoints. Keep that placement constraint in the projection
			// only. The final route will attach to the wire itself.
			if e.SrcEdge != nil {
				a = ownerOf(branchPeer(e, true))
			}
			if e.DstEdge != nil {
				b = ownerOf(branchPeer(e, false))
			}
			if a == b || a.Left != nil && a.Top != nil && b.Left != nil && b.Top != nil {
				continue
			}
		}
		for p.at[a] != p.at[b] {
			if p.at[a].depth >= p.at[b].depth {
				a = p.at[a].owner
			} else {
				b = p.at[b].owner
			}
		}
		wire := a != e.Src || b != e.Dst
		if wire {
			if !e.IsBranch() {
				p.wires = append(p.wires, e)
			}
			// Keep all real wires. Only the temporary constraints on
			// the outermost fixed boxes can be omitted.
			if fixedOuter && p.at[a].depth == 0 {
				continue
			}
			if a != b && !e.IsBranch() && a.Parent == b.Parent && a.Parent.IsGridDiagram() {
				p.at[a].gridLayout().AddWire(p.proxy[a], p.proxy[b], e)
			}
			pair := [2]*d2graph.Object{a, b}
			if a == b || seen[pair] || seen[[2]*d2graph.Object{b, a}] {
				continue
			}
			seen[pair] = true
		}
		s := p.at[a]
		edge := *e
		edge.Src, edge.Dst = p.proxy[a], p.proxy[b]
		edge.SrcEdge, edge.DstEdge = nil, nil
		edge.Route = nil
		// A sequence finds the frame of a message the same way.
		edge.References = slices.Clone(e.References)
		for i := range edge.References {
			ref := &edge.References[i]
			if frame := p.proxy[ref.ScopeObj]; frame != nil {
				ref.ScopeObj = frame
			}
		}
		if a != e.Src {
			edge.SrcTableColumnIndex = nil
		}
		if b != e.Dst {
			edge.DstTableColumnIndex = nil
		}
		if (wire || hosts[e]) && a.Shape.Value == d2target.ShapeStep && b.Shape.Value == d2target.ShapeStep && edge.Tooltip == nil {
			// TALA would fuse the two steps and drop the connection, with no
			// path left for a branch or a port. A tooltip keeps them apart.
			edge.Tooltip = &d2graph.Scalar{}
		}
		if !wire {
			s.edges[edge.AbsID()] = e
		} else if a.IsCycle() || b.IsCycle() {
			orientCycleContact(s.graph, &edge, e)
		}
		s.graph.Edges = append(s.graph.Edges, &edge)
	}
}

// bounds covers the whole drawing of a scope, including the names and icons
// outside its shapes and the labels of its connections and arrowheads.
func bounds(g *d2graph.Graph) *geo.Box {
	x, y := math.Inf(1), math.Inf(1)
	right, bottom := math.Inf(-1), math.Inf(-1)
	for _, o := range g.Objects {
		m := o.GetMargin()
		x, y = min(x, o.TopLeft.X-m.Left), min(y, o.TopLeft.Y-m.Top)
		right, bottom = max(right, o.TopLeft.X+o.Width+m.Right), max(bottom, o.TopLeft.Y+o.Height+m.Bottom)
	}
	for _, b := range routedLabels(g.Edges, true) {
		x, y = min(x, b.TopLeft.X), min(y, b.TopLeft.Y)
		right, bottom = max(right, b.TopLeft.X+b.Width), max(bottom, b.TopLeft.Y+b.Height)
	}
	for _, e := range g.Edges {
		for _, pt := range e.Route {
			x, y = min(x, pt.X), min(y, pt.Y)
			right, bottom = max(right, pt.X), max(bottom, pt.Y)
		}
	}
	return geo.NewBox(geo.NewPoint(x, y), right-x, bottom-y)
}

func (s *scope) offset() geo.Point {
	if s.depth == 0 {
		return geo.Point{}
	}
	return geo.Point{
		X: s.owner.TopLeft.X + s.inset.X - s.bounds.TopLeft.X,
		Y: s.owner.TopLeft.Y + s.inset.Y - s.bounds.TopLeft.Y,
	}
}

func (s *scope) restore(p *plan) {
	offset := s.offset()
	dx, dy := offset.X, offset.Y
	for _, o := range s.graph.Objects {
		orig := s.objects[o.AbsID()]
		if orig == nil {
			// A nested sequence can create mirrored actors and checkpoint
			// headers during layout. Attach them to the original actor.
			clone := *o
			clone.Graph, clone.Parent = s.owner.Graph, s.objects[o.Parent.AbsID()]
			if o.Parent == s.graph.Root {
				clone.Parent = s.owner
			}
			if clone.Parent.Children == nil {
				clone.Parent.Children = make(map[string]*d2graph.Object)
			}
			orig = &clone
			clone.Parent.Children[strings.ToLower(o.ID)] = orig
			clone.Parent.ChildrenArray = append(clone.Parent.ChildrenArray, orig)
			clone.Graph.Objects = append(clone.Graph.Objects, orig)
			s.objects[o.AbsID()] = orig
		}
		orig.Box = o.Box.Copy()
		orig.TopLeft.X += dx
		orig.TopLeft.Y += dy
		if h := p.owners[orig]; h != nil {
			orig.TopLeft.X += h.reserve.Left
			orig.TopLeft.Y += h.reserve.Top
			orig.Width -= h.reserve.Left + h.reserve.Right
			orig.Height -= h.reserve.Top + h.reserve.Bottom
		}
		orig.LabelPosition, orig.IconPosition = o.LabelPosition, o.IconPosition
		orig.LabelDimensions = o.LabelDimensions
		if h := p.owners[orig]; h != nil && h.body != nil {
			// Restore container defaults instead of letting leaf-proxy values overwrite them.
			if orig.Style.FontSize != nil {
				orig.Style.FontSize = o.Style.FontSize
			}
			if orig.Attributes.IconPosition == nil && orig.HasIcon() {
				orig.IconPosition = new(label.OutsideTopLeft.String())
			}
		} else {
			orig.Style.FontSize = o.Style.FontSize
			if o.HasLayoutFontSize() {
				orig.MarkLayoutFontSize()
			}
		}
		orig.ZIndex, orig.ContentAspectRatio = o.ZIndex, o.ContentAspectRatio
		if h := p.owners[orig]; h.isCycleBody() && !h.gridFrame() {
			// The parent (especially a grid) may have enlarged the
			// proxy. Center the measured body in its final interior.
			box := orig.LayoutInnerBox()
			h.body.inset = geo.Point{
				X: box.TopLeft.X - orig.TopLeft.X + (box.Width-h.body.bounds.Width)/2,
				Y: box.TopLeft.Y - orig.TopLeft.Y + (box.Height-h.body.bounds.Height)/2,
			}
		}
		orig.MotionOffset, orig.SequenceAppendixLeft = o.MotionOffset, o.SequenceAppendixLeft
	}
	for _, edge := range s.graph.Edges {
		id := edge.AbsID()
		if e := s.edges[id]; e != nil {
			delete(s.edges, id)
			// The layout engine attached the route to the outer box.
			// Reconnect it to the visible face, clear of protruding tabs.
			loop := e.Src == e.Dst && len(edge.Route) > 2
			if s.owner.IsCycle() || !loop && (p.padded(e.Src) || p.padded(e.Dst)) {
				e.Route = nil
				p.wires = append(p.wires, e)
				continue
			}
			e.Route, e.IsCurve, e.ZIndex = edge.Route, edge.IsCurve, edge.ZIndex
			e.LabelPosition, e.LabelPercentage = edge.LabelPosition, edge.LabelPercentage
			e.LabelDimensions, e.WrappedLabel = edge.LabelDimensions, edge.WrappedLabel
			e.SequenceEndpointSide, e.SequenceReplyInset, e.SequenceLabelOffsetY = edge.SequenceEndpointSide, edge.SequenceReplyInset, edge.SequenceLabelOffsetY
			e.Move(dx, dy)
			if loop && p.padded(e.Src) {
				// Only a loop knows its corner of the outer box. Move it to
				// the same corner of the visible face.
				o, r := e.Src, p.owners[e.Src].reserve
				tl, br := geo.Route(e.Route).GetBoundingBox()
				var by geo.Point
				if tl.X < o.TopLeft.X-r.Left {
					by.X = r.Left
				} else if br.X > o.TopLeft.X+o.Width+r.Right {
					by.X = -r.Right
				}
				if tl.Y < o.TopLeft.Y-r.Top {
					by.Y = r.Top
				} else if br.Y > o.TopLeft.Y+o.Height+r.Bottom {
					by.Y = -r.Bottom
				}
				e.Move(by.X, by.Y)
			}
		} else if d2sequence.IsLifelineEnd(edge.Dst) || edge.Dst.IsSequenceDiagramBranch() {
			// Lifelines and the lines between branches are generated during
			// layout. The synthetic end of a lifeline has no parent, but
			// actors, frames and branches must belong to the real graph.
			line := *edge
			line.Src = s.objects[edge.Src.AbsID()]
			if edge.Dst.Parent != nil {
				line.Dst = s.objects[edge.Dst.AbsID()]
			}
			line.Move(dx, dy)
			g := s.owner.Graph
			g.Edges = append(g.Edges, &line)
		}
	}
	if len(s.edges) > 0 {
		pruned := make([]*d2graph.Edge, 0, len(s.edges))
		for _, orig := range s.edges {
			pruned = append(pruned, orig)
		}
		g := s.owner.Graph
		kept := g.Edges[:0]
		for _, e := range g.Edges {
			if !slices.Contains(pruned, e) {
				kept = append(kept, e)
			}
		}
		clear(g.Edges[len(kept):])
		g.Edges = kept
	}
}

func (p *plan) padded(o *d2graph.Object) bool {
	h := p.owners[o]
	return h != nil && h.reserve != (geo.Spacing{})
}
