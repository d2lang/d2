package d2talalayout

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const cycleTop = -math.Pi / 2

type cycleLayout struct {
	rings map[*d2graph.Object]*cycleRing
}

type cycleRing struct {
	owner         *d2graph.Object
	outsideLabels bool
	hub           *cycleMember
	rim           []*cycleMember
	byNode        map[*d2graph.Object]*cycleMember
	links         []*d2graph.Edge
	lanes         map[[2]*cycleMember]*cycleBundle
	calls         []cycleCall
	center        geo.Point
	radius        float64
	step          float64
}

type cycleMember struct {
	node, proxy *d2graph.Object
	index       int
	angle       float64
	extent      float64
	linkedNext  bool
	spokeWidth  float64
	shoulder    float64
	minTip      float64
}

type cycleCall struct {
	child, peer *d2graph.Object
	side        string
}

// newCycleLayout indexes a ring of upright children and an optional hub for
// each cycle. Placement never creates a connection between the children.
func newCycleLayout(ctx context.Context, g *d2graph.Graph) (*cycleLayout, error) {
	l := &cycleLayout{rings: make(map[*d2graph.Object]*cycleRing)}
	add := func(o *d2graph.Object) error {
		if o.Port != nil && (o.Parent == nil || o.Parent == g.Root || len(o.ChildrenArray) > 0) {
			return fmt.Errorf("port %q requires a parent and cannot have children", o.ID)
		}
		if !o.IsCycle() {
			return nil
		}
		if o.IsGridDiagram() {
			return fmt.Errorf("cycle %q cannot also be a grid", o.ID)
		}
		if c := o.Cycle; c != nil && c.Start != "" && c.Start != "auto" {
			if _, ok := cycleBearing(c.Start); !ok {
				return fmt.Errorf("invalid cycle start %q", c.Start)
			}
		}
		if o.Cycle != nil && o.Cycle.Center != "" && !o.IsContainer() {
			return fmt.Errorf("cycle center %q must name a direct child", o.Cycle.Center)
		}
		l.rings[o] = &cycleRing{owner: o, byNode: make(map[*d2graph.Object]*cycleMember)}
		return nil
	}
	if err := add(g.Root); err != nil {
		return nil, err
	}
	for _, o := range g.Objects {
		if err := add(o); err != nil {
			return nil, err
		}
	}
	// A nested caller's enclosing box is placed before either body.
	// Find the two children of the common ancestor once, in linear
	// time in the depth of the endpoints, then record the contact at
	// every crossed cycle on the way back.
	contacts := 0
	contact := func(end, peer *d2graph.Object) {
		side := ""
		if end.Port != nil {
			side = end.Port.Side
			end = end.Parent
		}
		a, b, outside := end, peer, peer
		da, db := a.Level(), b.Level()
		for a != b {
			if da >= db {
				a = a.Parent
				da--
			} else {
				outside = b
				b = b.Parent
				db--
			}
		}
		if a == peer {
			return
		}
		for child := end; child != a && child.Parent != a; child = child.Parent {
			if r := l.rings[child.Parent]; r != nil {
				r.calls = append(r.calls, cycleCall{child, outside, side})
				contacts++
			}
		}
	}
	for _, e := range g.Edges {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !e.IsBranch() && e.Src.Parent == e.Dst.Parent && e.Src.Port == nil && e.Dst.Port == nil {
			if r := l.rings[e.Src.Parent]; r != nil {
				r.links = append(r.links, e)
				continue
			}
		}
		if e.SrcEdge != nil {
			contact(e.SrcEdge.Src, e.Dst)
			contact(e.SrcEdge.Dst, e.Dst)
		} else {
			contact(e.Src, e.Dst)
		}
		if e.DstEdge != nil {
			contact(e.DstEdge.Src, e.Src)
			contact(e.DstEdge.Dst, e.Src)
		} else {
			contact(e.Dst, e.Src)
		}
		if contacts > limits.MaxEngineRoutePoints {
			return nil, fmt.Errorf("cycle contact count exceeds limit %d", limits.MaxEngineRoutePoints)
		}
	}
	return l, nil
}

func (l *cycleLayout) Measure(ctx context.Context, owner *d2graph.Object, part *d2graph.Graph) (*geo.Box, error) {
	r := l.rings[owner]
	center := ""
	if owner.Cycle != nil {
		center = owner.Cycle.Center
	}
	for _, o := range part.Root.ChildrenArray {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		node := owner.Children[strings.ToLower(o.ID)]
		if o.Top != nil || o.Left != nil || o.NearKey != nil {
			return nil, fmt.Errorf("cannot pin %s inside a cycle", node.AbsID())
		}
		id := node.IDVal
		if id == "" {
			id = node.ID
		}
		isHub := center != "" && strings.EqualFold(id, center)
		if o.HasLabel() && o.Attributes.LabelPosition == nil {
			pos := label.InsideMiddleCenter
			switch {
			case node.IsContainer():
				pos = label.InsideTopCenter
			case o.HasOutsideBottomLabel() || !cycleFitsLabel(o, isHub):
				pos = label.OutsideBottomCenter
				r.outsideLabels = true
			case o.HasIcon():
				pos = label.InsideBottomCenter
			}
			o.LabelPosition = new(pos.String())
		}
		if o.HasIcon() && o.IconPosition == nil {
			o.IconPosition = new(label.InsideMiddleCenter.String())
		}
		m := &cycleMember{node: node, proxy: o}
		r.byNode[node] = m
		if isHub {
			r.hub = m
			continue
		}
		m.index = len(r.rim)
		r.rim = append(r.rim, m)
	}
	if center != "" && r.hub == nil {
		return nil, fmt.Errorf("cycle center %q must name a direct child", center)
	}

	// Adjacent centers are one chord apart. Bounding disks allow every
	// orientation without remeasuring the enclosing graph. Reserve the
	// painted marker lengths, a readable shaft and the full caption.
	n := len(r.rim)
	r.step = 2 * math.Pi / float64(max(n, 1))
	r.lanes = make(map[[2]*cycleMember]*cycleBundle)
	gap, spoke, extra := 56., 72., 0.
	for _, e := range r.links {
		a, b := r.byNode[e.Src], r.byNode[e.Dst]
		key := r.pair(e)
		if r.lanes[key] == nil {
			r.lanes[key] = &cycleBundle{}
		}
		group := r.lanes[key]
		group.size++
		src, dst := e.Arrowheads()
		_, srcH := src.Dimensions(e.StrokeWidth())
		_, dstH := dst.Dimensions(e.StrokeWidth())
		group.gap = max(group.gap, 18, max(srcH, dstH, e.StrokeWidth())+6)
		if e.Label.Value != "" {
			group.gap = max(group.gap, min(44, math.Hypot(float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))/2+11))
		}
		if a == b {
			extra = max(extra, 72+float64(e.LabelDimensions.Height)+float64(group.size-1)*44)
			continue
		}
		length := cycleEdgeSpace(e)
		if a == r.hub || b == r.hub {
			spoke = max(spoke, length)
			m, head := key[1], src
			if b == r.hub {
				head = dst
			}
			w, h := head.Dimensions(e.StrokeWidth())
			// Distance back from the tip at which the marker reaches
			// full width. Use the front edge for box-shaped markers.
			shoulder := 0.
			switch head {
			case d2target.TriangleArrowhead, d2target.ArrowArrowhead:
				shoulder = w
			case d2target.UnfilledTriangleArrowhead, d2target.LineArrowhead:
				shoulder = max(0, w-e.StrokeWidth())
			case d2target.FilledDiamondArrowhead, d2target.DiamondArrowhead, d2target.CircleArrowhead, d2target.FilledCircleArrowhead:
				shoulder = max(0, (w-e.StrokeWidth())/2)
			}
			if m.spokeWidth == 0 || shoulder < m.shoulder {
				m.shoulder = shoulder
			}
			m.spokeWidth = max(m.spokeWidth, h, e.StrokeWidth())
		} else {
			gap = max(gap, length)
			if (a.index+1)%n == b.index {
				a.linkedNext = true
			} else if (b.index+1)%n == a.index {
				b.linkedNext = true
			}
		}
	}
	// Reserve separate attachment lanes at both ends, including under
	// reversal. For a two-node ring a second arc uses the other half.
	for pair, group := range r.lanes {
		if group.size < 2 || pair[0] == pair[1] || n == 2 && pair[0] != r.hub && group.size == 2 {
			continue
		}
		span := float64(group.size-1) * group.gap
		pair[0].grow(span + 20)
		pair[1].grow(span + 20)
		if pair[0] == r.hub {
			pair[1].spokeWidth += span
		}
	}
	largest := 0.
	for _, m := range r.rim {
		m.measure()
		largest = max(largest, m.extent)
	}
	if r.hub != nil {
		// Adjacent incoming arrows must fit around the hub, even when
		// the hub's own label is short. Sparse stars only reserve space
		// for the endpoints that actually exist.
		var first, prev *cycleMember
		for _, m := range r.rim {
			if m.spokeWidth == 0 {
				continue
			}
			if first == nil {
				first = m
			} else {
				r.reserveSpokes(prev, m)
			}
			prev = m
		}
		if first != prev {
			r.reserveSpokes(prev, first)
		}
		r.hub.measure()
		r.hub.extent = max(r.hub.extent, r.hub.minTip)
	}
	if n > 1 {
		chord := 2 * math.Sin(r.step/2)
		for i, m := range r.rim {
			next := r.rim[(i+1)%n]
			r.radius = max(r.radius, (m.extent+next.extent+gap)/chord)
		}
	}
	if r.hub != nil && n > 0 {
		r.radius = max(r.radius, largest+r.hub.extent+spoke)
	}
	r.radius = math.Ceil(r.radius)
	half := math.Ceil(r.radius + largest + extra)
	if r.hub != nil {
		half = max(half, math.Ceil(r.hub.extent+extra))
	}
	if 2*half > limits.MaxGraphSize {
		return nil, fmt.Errorf("cycle %q exceeds TALA's maximum layout size of %d", owner.AbsID(), limits.MaxGraphSize)
	}
	r.center = geo.Point{X: half, Y: half}
	return geo.NewBox(geo.NewPoint(0, 0), 2*half, 2*half), nil
}

func (r *cycleRing) reserveSpokes(a, b *cycleMember) {
	delta := (b.index - a.index + len(r.rim)) % len(r.rim)
	width := (a.spokeWidth+b.spokeWidth)/2 + 5
	pitch := math.Sin(float64(delta) * r.step / 2)
	r.hub.grow(width / pitch)
	// When an explicit dimension or a narrow silhouette prevents
	// growth, keep heads in their angular sectors. A common minimum
	// tip radius preserves symmetry without resizing the user's hub.
	for _, m := range []*cycleMember{a, b} {
		r.hub.minTip = max(r.hub.minTip, (m.spokeWidth/2+2)/pitch-m.shoulder)
	}
}

// Increasing an unconstrained leaf's size never changes a user-supplied
// dimension or the inset of a nested scope.
func (m *cycleMember) grow(side float64) {
	if m.node.IsContainer() || m.node.WidthAttr != nil || m.node.HeightAttr != nil {
		return
	}
	m.proxy.Width = max(m.proxy.Width, math.Ceil(side))
	m.proxy.Height = max(m.proxy.Height, math.Ceil(side))
}

func cycleFitsLabel(o *d2graph.Object, hub bool) bool {
	if o.WidthAttr == nil && o.HeightAttr == nil {
		return true
	}
	box := o.ToShape().GetInnerBox()
	// The text box needs room for the font ascenders and the border.
	padding := o.StrokeWidth() + 4
	// A hub may have spokes on every side. Prefer its inner label box
	// over the annulus occupied by the incoming arrows.
	if hub {
		padding = 0
	}
	return box.Width >= float64(o.LabelDimensions.Width)+padding && box.Height >= float64(o.LabelDimensions.Height)+padding
}

func (m *cycleMember) measure() {
	o := m.proxy
	pad := o.GetMargin()
	rx := o.Width/2 + max(pad.Left, pad.Right)
	ry := o.Height/2 + max(pad.Top, pad.Bottom)
	extent := math.Hypot(rx, ry)
	if o.Shape.Value == d2target.ShapeCircle && pad == (geo.Spacing{}) {
		extent = max(rx, ry)
	}
	m.extent = extent + o.StrokeWidth()/2
}

func cycleEdgeSpace(e *d2graph.Edge) float64 {
	src, dst := e.Arrowheads()
	sw := e.StrokeWidth()
	a, _ := src.Dimensions(sw)
	b, _ := dst.Dimensions(sw)
	space := a + b + 32
	if e.Label.Value != "" {
		space += 16 + math.Hypot(float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))
	}
	for _, end := range []*d2graph.Attributes{e.SrcArrowhead, e.DstArrowhead} {
		if end != nil && end.Label.Value != "" {
			space += float64(end.LabelDimensions.Width) + 16
		}
	}
	return space
}

func (l *cycleLayout) Place(ctx context.Context, owner *d2graph.Object, offset geo.Point) error {
	r := l.rings[owner]
	r.center.X += offset.X
	r.center.Y += offset.Y
	place := func(m *cycleMember, radius float64) {
		sn, cs := math.Sincos(m.angle)
		// D2 emits integer node bounds. Snap once in board coordinates,
		// leaving the arc center and radius at full precision.
		x := math.Round(r.center.X + radius*cs - m.proxy.Width/2)
		y := math.Round(r.center.Y + radius*sn - m.proxy.Height/2)
		m.proxy.TopLeft = geo.NewPoint(x-offset.X, y-offset.Y)
	}
	if r.hub != nil {
		place(r.hub, 0)
	}
	if len(r.rim) == 0 {
		return nil
	}
	start := r.orientation(owner.Cycle)
	for i, m := range r.rim {
		if err := ctx.Err(); err != nil {
			return err
		}
		m.angle = start + float64(i)*r.step
		place(m, r.radius)
	}
	return nil
}

func cycleBearing(side string) (float64, bool) {
	switch side {
	case "top":
		return cycleTop, true
	case "right":
		return 0, true
	case "bottom":
		return math.Pi / 2, true
	case "left":
		return math.Pi, true
	}
	return 0, false
}

func (r *cycleRing) orientation(opts *d2graph.CycleOptions) float64 {
	if opts != nil {
		if angle, ok := cycleBearing(opts.Start); ok {
			return angle
		}
	}
	// Each rim contact votes for a rotation. The direction of the
	// resultant vector minimizes the sum of squared chord distances.
	// Opposing votes cancel, with the first child at twelve on ties.
	var x, y float64
	var hubs []float64
	for _, c := range r.calls {
		m := r.byNode[c.child]
		if m == nil {
			continue
		}
		angle, fixed := cycleBearing(c.side)
		if !fixed {
			if c.peer.Box == nil || c.peer.TopLeft == nil {
				continue
			}
			pt := c.peer.Center()
			angle = math.Atan2(pt.Y-r.center.Y, pt.X-r.center.X)
		}
		if m == r.hub {
			hubs = append(hubs, angle)
			continue
		}
		sn, cs := math.Sincos(angle - float64(m.index)*r.step)
		x += cs
		y += sn
	}
	start := cycleTop
	if math.Hypot(x, y) > 1e-8 {
		start = math.Atan2(y, x)
	}
	// Aim the best available gap at a connection to the hub. Leave
	// the rim in declaration order even when there is no open gap.
	if len(hubs) > 0 {
		best := math.Inf(1)
		preferred := start
		for i, m := range r.rim {
			angle := hubs[0] - (float64(i)+.5)*r.step
			cost := 1 - math.Cos(angle-preferred)
			if m.linkedNext {
				cost += 3
			}
			if cost < best-1e-8 {
				best, start = cost, angle
			}
		}
	}
	return start
}
