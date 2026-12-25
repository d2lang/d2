package d2talalayout

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2grid"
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
	pinPeers      map[*d2graph.Object][]*d2graph.Object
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
	spokeLabel  float64
	rimWidth    float64
	spokeTip    float64
	callerSpan  float64
	callerMax   float64
	shoulder    float64
	minTip      float64
	loopSpace   float64
	loopAngle   float64
	chords      []int
	bearings    []float64
	chordTip    float64
	setback     float64
}

type cycleCall struct {
	child, peer *d2graph.Object
	side        string
	width       float64
}

func cycleLocation(o *d2graph.Object) string {
	if o.Parent == nil {
		return "on the board"
	}
	return fmt.Sprintf("in %q", o.AbsID())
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
			return fmt.Errorf("cycle layout %s cannot also be a grid", cycleLocation(o))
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
	contact := func(end, peer *d2graph.Object, width float64) {
		side := ""
		if end.Port != nil {
			if r := l.rings[end.Parent.Parent]; r != nil {
				if r.pinPeers == nil {
					r.pinPeers = make(map[*d2graph.Object][]*d2graph.Object)
				}
				r.pinPeers[end] = append(r.pinPeers[end], peer)
			}
			width = 0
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
		for child := end; child != a; child = child.Parent {
			if child.Parent == a {
				// A port on the enclosing cycle is a fixed entry point
				// even though both endpoints share the same scope.
				if peer.Port == nil || peer.Parent != a {
					break
				}
				side = peer.Port.Side
				if _, fixed := cycleBearing(side); !fixed {
					break
				}
			}
			if r := l.rings[child.Parent]; r != nil {
				r.calls = append(r.calls, cycleCall{child, outside, side, width})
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
		src, dst := e.Arrowheads()
		_, sh := src.Dimensions(e.StrokeWidth())
		_, dh := dst.Dimensions(e.StrokeWidth())
		if e.SrcEdge != nil {
			contact(e.SrcEdge.Src, e.Dst, 0)
			contact(e.SrcEdge.Dst, e.Dst, 0)
		} else {
			contact(e.Src, e.Dst, max(sh, e.StrokeWidth()))
		}
		if e.DstEdge != nil {
			contact(e.DstEdge.Src, e.Src, 0)
			contact(e.DstEdge.Dst, e.Src, 0)
		} else {
			contact(e.Dst, e.Src, max(dh, e.StrokeWidth()))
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
		if o.HasIcon() && o.IconPosition == nil {
			o.IconPosition = new(label.InsideMiddleCenter.String())
		}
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
				d2grid.FitIconLabel(o)
			}
			o.LabelPosition = new(pos.String())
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
	gap, spoke, arcSpace := 56., 72., 0.
	shortest, nearHub := n, n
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
		for _, caption := range []*d2graph.Attributes{&e.Attributes, e.SrcArrowhead, e.DstArrowhead} {
			if caption != nil && caption.Label.Value != "" {
				d := caption.LabelDimensions
				gap := math.Hypot(float64(d.Width), float64(d.Height))
				// Spokes converge at the hub. Parallel endpoint pills may
				// have to share a side with their neighbors.
				if key[0] != r.hub || caption == &e.Attributes || a == b {
					gap = gap/2 + 11
				}
				group.gap = max(group.gap, min(44, gap))
			}
		}
		if a == b {
			a.loopSpace = max(a.loopSpace, 2*group.loopRadius(group.size-1)+math.Hypot(float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))/2+8)
			continue
		}
		length := cycleEdgeSpace(e)
		if a == r.hub || b == r.hub {
			spoke = max(spoke, length)
			m, head, tip, end := key[1], src, dstH, e.SrcArrowhead
			if b == r.hub {
				head, tip, end = dst, srcH, e.DstArrowhead
			}
			if end != nil && end.Label.Value != "" {
				m.spokeLabel = max(m.spokeLabel, math.Hypot(float64(end.LabelDimensions.Width), float64(end.LabelDimensions.Height)))
			}
			m.spokeTip = max(m.spokeTip, tip, e.StrokeWidth())
			w, h := head.Dimensions(e.StrokeWidth())
			shoulder := cycleShoulder(head, w, e.StrokeWidth())
			if m.spokeWidth == 0 || shoulder < m.shoulder {
				m.shoulder = shoulder
			}
			m.spokeWidth = max(m.spokeWidth, h, e.StrokeWidth())
		} else {
			a.reserveMarker(src, e.StrokeWidth())
			b.reserveMarker(dst, e.StrokeWidth())
			gap = max(gap, length)
			arcSpace = max(arcSpace, math.Hypot(float64(e.LabelDimensions.Width), float64(e.LabelDimensions.Height))/2+8)
			if (a.index+1)%n == b.index {
				a.linkedNext = true
			} else if (b.index+1)%n == a.index {
				b.linkedNext = true
			} else if group.size == 1 {
				j := (b.index - a.index + n) % n
				a.chords = append(a.chords, j)
				b.chords = append(b.chords, n-j)
				span := min(j, n-j)
				shortest = min(shortest, span)
				if span*2 != n {
					nearHub = min(nearHub, n-2*span)
				}
			}
		}
	}
	// Reserve separate attachment lanes at both ends, including under
	// reversal. For a two-node ring a second arc uses the other half.
	for pair, group := range r.lanes {
		if group.size < 2 || n == 2 && pair[0] != pair[1] && pair[0] != r.hub && group.size == 2 {
			continue
		}
		if pair[0] == pair[1] {
			pair[0].grow(2*group.loopRadius(group.size-1) + 16)
			continue
		}
		span := float64(group.size-1) * group.gap
		pair[0].grow(span + 20)
		pair[1].grow(span + 20)
		if pair[0] == r.hub {
			pair[1].spokeWidth += span
			if pair[1].spokeLabel != 0 {
				pair[1].spokeLabel += span / 2
			}
		} else {
			arcSpace = max(arcSpace, span/2+8)
		}
	}
	// Count only free attachments. Ports already reserve their own space.
	for _, call := range r.calls {
		if m := r.byNode[call.child]; m != nil && call.width > 0 {
			m.callerSpan += call.width + 3
			m.callerMax = max(m.callerMax, call.width+3)
		}
	}
	largest := 0.
	for _, m := range r.rim {
		if m.callerSpan > m.callerMax {
			// A crowded face can spill onto a neighbor. Budget half
			// the bank plus one marker per face to clear the rim arc.
			m.grow(min(m.callerSpan, m.callerSpan/2+m.callerMax))
		}
		// Spokes and arcs meet at roughly a right angle. Leave a clear
		// sector for each marker even on a small or tapered silhouette.
		if m.rimWidth > 0 && m.spokeTip > 0 {
			width := max(m.rimWidth, m.spokeTip)
			m.minTip = width/2 + 3
			m.grow(2 * m.minTip)
		}
		if len(m.chords) > 0 {
			r.reserveChords(m)
		}
		m.measure()
		largest = max(largest, m.extent)
	}
	if r.hub != nil {
		r.measureHub()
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
	if shortest != n {
		// The nearest intervening vertex is one step away from a
		// chord's endpoint. Its normal distance to the chord is the
		// product below times R. Bound expansion on a large sparse
		// ring, where a local detour is preferable.
		separation := 2 * math.Sin(r.step/2) * math.Sin(float64(shortest-1)*r.step/2)
		clearance := (largest + 10) / separation
		if r.hub != nil && nearHub != n {
			// Keep straight chords outside the hub where possible.
			clearance = max(clearance, (r.hub.extent+19)/math.Sin(float64(nearHub)*r.step/4))
		}
		r.radius = max(r.radius, min(3*r.radius, clearance))
	}
	r.radius = math.Ceil(r.radius)
	body := r.bounds(arcSpace)
	if max(body.Width, body.Height) > limits.MaxGraphSize {
		return nil, fmt.Errorf("cycle layout %s exceeds TALA's maximum layout size of %d (needs %.0f x %.0f)", cycleLocation(owner), limits.MaxGraphSize, math.Ceil(body.Width), math.Ceil(body.Height))
	}
	return body, nil
}

// With no outside constraints the orientation is already known. Bound
// the upright boxes at their real offsets instead of reserving the
// largest member's diagonal on all four sides.
func (r *cycleRing) bounds(arcSpace float64) *geo.Box {
	start, fixed := cycleTop, false
	if r.owner.Cycle != nil {
		if angle, pinned := cycleBearing(r.owner.Cycle.Start); pinned {
			start, fixed = angle, true
		}
	}
	extent := 0.
	if arcSpace != 0 {
		extent = r.radius + arcSpace
	}
	if r.hub != nil {
		extent = max(extent, r.hub.extent)
	}
	left, top, right, bottom := extent, extent, extent, extent
	for i, m := range r.rim {
		x, y := 0., 0.
		w, h := m.extent+r.radius, m.extent+r.radius
		if fixed || len(r.calls) == 0 {
			sn, cs := math.Sincos(start + float64(i)*r.step)
			x, y = cs*r.radius, sn*r.radius
			pad := m.proxy.GetMargin()
			w = m.proxy.Width/2 + max(pad.Left, pad.Right) + m.proxy.StrokeWidth()/2
			h = m.proxy.Height/2 + max(pad.Top, pad.Bottom) + m.proxy.StrokeWidth()/2
		}
		w += m.loopSpace
		h += m.loopSpace
		left, right = max(left, w-x), max(right, x+w)
		top, bottom = max(top, h-y), max(bottom, y+h)
	}
	r.center = geo.Point{X: math.Ceil(left), Y: math.Ceil(top)}
	return geo.NewBox(geo.NewPoint(0, 0), r.center.X+math.Ceil(right), r.center.Y+math.Ceil(bottom))
}

func (r *cycleRing) measureHub() {
	n := len(r.rim)
	// Adjacent incoming arrows must fit around the hub, even when
	// the hub's own label is short. Sparse stars only reserve space
	// for the endpoints that actually exist.
	widestSpoke := 0.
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
		widestSpoke = max(widestSpoke, m.spokeWidth)
		prev = m
	}
	if first != prev {
		r.reserveSpokes(prev, first)
		// A caller can share the gap between two spokes. Reserve
		// space for all incoming and outgoing terminals before
		// measuring the hub, while its orientation is still unknown.
		if span := r.hub.callerSpan; span > 0 {
			r.hub.grow((span + widestSpoke + 3) / math.Sin(r.step/2))
		}
	}
	if loops := r.lanes[[2]*cycleMember{r.hub, r.hub}]; loops != nil {
		// Fit a hub loop between consecutive spokes. An unconstrained
		// hub can grow to keep the loop inside the widest free sector.
		widest, previous := 0, -1
		if first != nil {
			previous = first.index
		}
		for i := 1; i <= n && first != nil; i++ {
			j := first.index + i
			if r.rim[j%n].spokeWidth == 0 {
				continue
			}
			if j-previous > widest {
				widest = j - previous
				r.hub.loopAngle = float64(j+previous) * r.step / 2
			}
			previous = j
		}
		if widest > 0 && widest*2 < n {
			pitch := math.Sin(float64(widest) * r.step / 2)
			radius := loops.loopRadius(loops.size - 1)
			r.hub.grow(2 * ((radius+6)/pitch - radius + 8))
		}
	}
	r.hub.measure()
	r.hub.extent = max(r.hub.extent, r.hub.minTip) + r.hub.loopSpace
}

func (r *cycleRing) reserveSpokes(a, b *cycleMember) {
	delta := (b.index - a.index + len(r.rim)) % len(r.rim)
	width := (a.spokeWidth+b.spokeWidth)/2 + 5
	pitch := math.Sin(float64(delta) * r.step / 2)
	// Reserve room for captions around an unconstrained hub. Only the
	// markers affect how far a tip may sit from a fixed-size hub.
	width = max(width, (a.spokeLabel+b.spokeLabel)/2+5)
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
		if o.Shape.Value == d2target.ShapeCircle || o.Shape.Value == d2target.ShapeOval {
			// A wide, short caption can fit the ellipse even if it
			// extends beyond the inscribed rectangle.
			return math.Hypot((float64(o.LabelDimensions.Width)+o.StrokeWidth())/o.Width,
				(float64(o.LabelDimensions.Height)+o.StrokeWidth())/o.Height) <= 1
		}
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
		// Sincos can differ by an ulp between Go and WebAssembly.
		// Resolve half-pixel ties identically before snapping node boxes.
		snap := func(x float64) float64 { return math.Round(math.Round(x*1e8) / 1e8) }
		x := snap(r.center.X + radius*cs - m.proxy.Width/2)
		y := snap(r.center.Y + radius*sn - m.proxy.Height/2)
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
	// The cross-scope router approaches from the four cardinal faces.
	// Sum rim votes as unit vectors, minimizing total squared chord
	// distance without introducing a tilt for an off-center caller.
	var x, y float64
	var hubs [4]int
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
		side := (int(math.Round(angle/(math.Pi/2))) + 4) % 4
		if m == r.hub {
			hubs[side]++
		} else {
			sn, cs := math.Sincos(float64(side)*math.Pi/2 - float64(m.index)*r.step)
			x += cs
			y += sn
		}
	}
	preferred := cycleTop
	if math.Hypot(x, y) > 1e-8 {
		preferred = math.Atan2(y, x)
	}
	if hubs == [4]int{} {
		return preferred
	}

	// Check every gap against all hub approaches, not just the first
	// caller. Eight samples per slot include all four exact axis
	// alignments and the midpoints between competing alignments.
	// Work stays linear even with many callers sharing a face.
	n := len(r.rim)
	best := math.Inf(1)
	start := preferred
	for i := -1; i < 8*n; i++ {
		angle := preferred
		if i >= 0 {
			angle = cycleTop + float64(i)*r.step/8
		}
		cost := 1 - math.Cos(angle-preferred)
		for side, count := range hubs {
			if count == 0 {
				continue
			}
			phase := (float64(side)*math.Pi/2 - angle) / r.step
			gap := math.Floor(phase)
			k := (int(gap)%n + n) % n
			// Prefer crossing open space, then an unobstructed link,
			// and only as a last resort a detour around a member.
			f := phase - gap
			penalty := math.Abs(f - .5)
			if r.rim[k].linkedNext {
				penalty += 3
			}
			for j := range 2 {
				separation := math.Abs(f-float64(j)) * r.step
				if separation < math.Pi/2 && r.radius*math.Sin(separation) < r.rim[(k+j)%n].extent+6 {
					penalty += 6
				}
			}
			cost += float64(count) * penalty
		}
		if cost < best-1e-8 {
			start, best = angle, cost
		}
	}
	return start
}
