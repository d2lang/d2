package d2ports

import (
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

type host struct {
	node        *d2graph.Object
	body        *scope
	sides       map[string][]*pin
	header      float64
	footer      float64 // Like header, for a title at the bottom.
	titleWidth  float64
	reserve     geo.Spacing
	crossedBank bool               // Facing banks are permuted or point away from each other.
	sharedSpan  map[string]float64 // Common face lengths for a TALA pipeline only.
}

type pin struct {
	node            *d2graph.Object
	side            string
	inside, outside []*d2graph.Object
	balance         int
	index           int     // slot within this side of the owner
	lane            float64 // normal coordinate of a proposed turn
	hasLane         bool
	labelW, labelH  float64
	innerW, innerH  float64 // Captions on the side facing the body.
}

var sides = [...]string{"left", "right", "top", "bottom"}

// Share the side tests across port placement and branch routing.
//
//go:noinline
func opposite(side string) string {
	switch side {
	case "right":
		return "left"
	case "left":
		return "right"
	case "bottom":
		return "top"
	default:
		return "bottom"
	}
}

//go:noinline
func lateral(side string) bool { return side == "left" || side == "right" }

func (p *plan) collect(g *d2graph.Graph) {
	for _, o := range g.Objects {
		if o.Port == nil {
			continue
		}
		p.pins[o] = &pin{node: o, side: o.Port.Side}
		if p.owners[o.Parent] == nil {
			p.owners[o.Parent] = &host{node: o.Parent, sides: make(map[string][]*pin)}
		}
	}
	for _, e := range g.Edges {
		for _, src := range []bool{true, false} {
			a, b := e.Src, e.Dst
			if e.SrcEdge != nil {
				// A port on the other end needs a concrete peer to
				// estimate its side and reserve label clearance.
				if src {
					continue
				}
				a = branchPeer(e, true)
			}
			if e.DstEdge != nil {
				if !src {
					continue
				}
				b = branchPeer(e, false)
			}
			if !src {
				a, b = b, a
			}
			pin := p.pins[a]
			if pin == nil {
				continue
			}
			incoming := !src
			if e.SrcArrow && !e.DstArrow {
				incoming = !incoming
			}
			// A signal received at the boundary leaves the port on the
			// inside, so its internal and external edges vote the same way.
			if b.IsDescendantOf(a.Parent) {
				incoming = !incoming
				pin.inside = append(pin.inside, b)
				if e.Label.Value != "" && (b.Port == nil || b.Parent != a.Parent) {
					pin.innerW = max(pin.innerW, float64(e.LabelDimensions.Width))
					pin.innerH = max(pin.innerH, float64(e.LabelDimensions.Height))
				}
			} else {
				pin.outside = append(pin.outside, b)
			}
			if e.Label.Value != "" {
				pin.labelW = max(pin.labelW, float64(e.LabelDimensions.Width))
				pin.labelH = max(pin.labelH, float64(e.LabelDimensions.Height))
			}
			if incoming {
				pin.balance--
			} else {
				pin.balance++
			}
		}
	}
	for _, o := range g.Objects {
		h := p.owners[o]
		if h == nil {
			continue
		}
		flow := "bottom"
		for ancestor := o; ancestor != nil; ancestor = ancestor.Parent {
			switch ancestor.Direction.Value {
			case "left", "right":
				flow = ancestor.Direction.Value
			case "up":
				flow = "top"
			case "down":
				flow = "bottom"
			default:
				continue
			}
			break
		}
		for _, child := range o.ChildrenArray {
			pin := p.pins[child]
			if pin == nil {
				continue
			}
			if pin.side == "auto" || pin.side == "" {
				pin.side = flow
				if pin.balance < 0 {
					pin.side = opposite(flow)
				}
			}
			pin.index = len(h.sides[pin.side])
			h.sides[pin.side] = append(h.sides[pin.side], pin)
		}
	}
}

func (pin *pin) size() (float64, float64) {
	switch pin.node.Port.Marker {
	case "none":
		return 0, 0
	case "tab":
		return float64(pin.node.LabelDimensions.Width) + 24, float64(pin.node.LabelDimensions.Height) + 10
	default:
		return 10, 10
	}
}

// footprint includes the label and marker, measured normal to and
// along the face. Both sizing and placement use these extents.
func (pin *pin) footprint() (depth, span float64) {
	w, ht := pin.size()
	labelW, labelH := float64(pin.node.LabelDimensions.Width), float64(pin.node.LabelDimensions.Height)
	if !lateral(pin.side) {
		w, ht = ht, w
		labelW, labelH = labelH, labelW
	}
	depth = w / 2
	if pin.node.Port.Marker != "tab" && pin.node.HasLabel() {
		depth += labelW + 6
		if len(pin.inside) > 0 {
			ht += 2 * (labelH + 5)
		} else {
			ht = max(ht, labelH)
		}
	}
	return depth, ht
}

// Measure the along-side span and the space occupied inside the boundary.
func (h *host) measureSide(side string) (span, inset float64) {
	ports := h.sides[side]
	var pitch, channel float64
	for _, pin := range ports {
		depth, ht := pin.footprint()
		inset = max(inset, depth+16)
		pitch = max(pitch, ht+20)
		if pin.innerW > 0 {
			// Leave enough straight wire between the port and the first
			// child for the caption, even if the host also has outer links.
			if lateral(side) {
				channel = max(channel, depth+pin.innerW+2*shapeGap)
				pitch = max(pitch, pin.innerH+20)
			} else {
				// A vertical entry can turn halfway to the first row. Make
				// the first run long enough for a centered caption.
				channel = max(channel, 2*(depth+pin.innerH+shapeGap)+shapeGap)
				pitch = max(pitch, pin.innerW+20)
			}
		}
		// A wire between two others needs room for its caption on
		// at least one side. Bound the allowance for very long labels.
		if len(ports) >= 3 {
			if lateral(side) {
				pitch = max(pitch, min(84, pin.labelH+20))
			} else {
				limit := 160.0
				if h.sharedSpan != nil {
					// The pipeline can make room on both sides of a vertical link.
					limit = 256
				}
				pitch = max(pitch, min(limit, pin.labelW+20))
			}
		}
		// Reserve space for a neighboring box to line up with the port.
		for _, peer := range pin.outside {
			if peer.Port != nil {
				continue
			}
			if lateral(side) {
				pitch = max(pitch, min(84, peer.Height+terminalGap))
			} else {
				pitch = max(pitch, min(160, peer.Width+terminalGap))
			}
		}
	}
	if len(ports) == 0 {
		return 0, 20
	}
	if h.body != nil {
		inset = max(inset+32, 80, math.Ceil(channel))
	}
	return float64(len(ports)) * max(46, pitch), inset
}

// A named grid owns its frame, including the title, shape and padding.
// A node with only ports is still a leaf and has no nested grid body.
func (h *host) gridFrame() bool {
	return h != nil && h.node.Layout != nil && h.node.Layout.Value == d2target.LayoutGrid && h.node.IsContainer()
}

// A title can share a horizontal face with ports. Keep the bank
// together, on the free side of a centered or corner title.
func gridTitle(o *d2graph.Object, side string) (width float64, centered, right bool) {
	if o.LabelPosition == nil || !o.HasLabel() {
		return 0, false, false
	}
	pos := label.FromString(*o.LabelPosition)
	bottom := side == "bottom"
	if bottom {
		pos = pos.Mirrored()
	}
	w := float64(o.LabelDimensions.Width) + 24
	switch pos {
	case label.InsideTopLeft, label.BorderTopLeft, label.OutsideTopLeft:
		return w, false, bottom
	case label.InsideTopRight, label.BorderTopRight, label.OutsideTopRight:
		return w, false, !bottom
	case label.InsideTopCenter, label.BorderTopCenter, label.OutsideTopCenter:
		return w, true, false
	}
	return 0, false, false
}

func (h *host) prepareGrid() {
	root := h.body.graph.Root
	layout := h.body.gridLayout()
	layout.Frame = root
	side := func(name string, inset *float64) float64 {
		span, depth := h.measureSide(name)
		if span > 0 {
			*inset = math.Ceil(depth)
		}
		return span
	}
	left, right := side("left", &layout.Insets.Left), side("right", &layout.Insets.Right)
	top, bottom := side("top", &layout.Insets.Top), side("bottom", &layout.Insets.Bottom)
	if root.HasLabel() {
		h.header = float64(root.LabelDimensions.Height) + 16
		if top > 0 && root.Attributes.LabelPosition == nil {
			root.LabelPosition = new(label.InsideTopLeft.String())
		}
	}
	minimum := func(attr **d2graph.Scalar, span float64) {
		current := 0
		if *attr != nil {
			current, _ = strconv.Atoi((*attr).Value)
		}
		if span > float64(current) {
			*attr = &d2graph.Scalar{Value: strconv.Itoa(int(math.Ceil(span)))}
		}
	}
	bankWidth := func(side string, span float64) float64 {
		if span == 0 {
			return 0
		}
		title, centered, _ := gridTitle(root, side)
		if centered {
			span *= 2
		}
		return span + title
	}
	minimum(&root.WidthAttr, max(bankWidth("top", top), bankWidth("bottom", bottom)))
	if span := max(left, right); span > 0 {
		minimum(&root.HeightAttr, span+h.header+12)
	}
}

func (h *host) measure(o *d2graph.Object) {
	if h.gridFrame() {
		root := h.body.graph.Root
		o.Width, o.Height = root.Width, root.Height
		o.ContentAspectRatio = root.ContentAspectRatio
		o.LabelPosition, o.IconPosition = root.LabelPosition, root.IconPosition
		if len(h.sides) > 0 && !o.Parent.IsGridDiagram() {
			h.sizeProxy(o, o.Width, o.Height)
		}
		return
	}
	l, left := h.measureSide("left")
	r, right := h.measureSide("right")
	t, top := h.measureSide("top")
	b, bottom := h.measureSide("bottom")
	diamond := o.Shape.Value == d2target.ShapeDiamond
	var innerW, innerH float64
	if h.body != nil {
		innerW, innerH = h.body.bounds.Width, h.body.bounds.Height
	}
	// An icon takes the middle of a shape, so the title moves to the top.
	titled := o.HasIcon() && o.Attributes.IconPosition == nil && o.Attributes.LabelPosition == nil
	if o.HasLabel() && ((l+r > 0 && t == 0 || titled) && !diamond || h.body != nil) {
		h.header = float64(o.LabelDimensions.Height) + 16
	}
	if h.body != nil && h.header > 0 && o.Attributes.LabelPosition != nil {
		// Reserve the room for a title with a position of its own on
		// that side. Ports on the same side keep it at the top.
		switch pos := label.FromString(*o.LabelPosition); pos {
		case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight:
			if b == 0 {
				h.header, h.footer = 0, h.header
				bottom += h.footer
			}
		case label.InsideMiddleLeft:
			if l == 0 {
				h.header = 0
				left += float64(o.LabelDimensions.Width) + 16
			}
		case label.InsideMiddleRight:
			if r == 0 {
				h.header = 0
				right += float64(o.LabelDimensions.Width) + 16
			}
		}
	}
	if h.isCycleBody() {
		// Keep the axis of the ring on the centerline used by outer
		// placement. A title on one side should not skew every spoke.
		bottom = max(bottom, h.header+8)
		top = bottom - h.header
		left = max(left, right)
		right = left
	}
	if t > 0 && h.header > 0 {
		h.titleWidth = float64(o.LabelDimensions.Width) + 24
		left += h.titleWidth
		t += h.titleWidth
	}
	w := max(o.Width, float64(o.LabelDimensions.Width)+48, t, b, left+innerW+right+40, 144)
	ht := max(o.Height, max(l, r)+h.header+h.footer+12, innerH+top+bottom+h.header)
	if h.body == nil && o.HasIcon() {
		iconSz := float64(d2target.MAX_ICON_SIZE)
		w = max(w, left+right+iconSz+24)
		ht = max(ht, top+bottom+h.header+iconSz+24)
	}
	if h.body == nil && t+b > 0 {
		if l+r > 0 {
			w = max(w, left+right+float64(o.LabelDimensions.Width)+32)
			ht = max(ht, max(l, r)+h.header+top+bottom)
		}
		ht = max(ht, top+bottom+float64(o.LabelDimensions.Height)+24)
		// A centered title needs clearance on both sides even when
		// only one face has a long caption or a multi-line tab.
		if h.header == 0 && o.HasLabel() {
			w = max(w, 2*max(left, right)+float64(o.LabelDimensions.Width))
			ht = max(ht, 2*max(top, bottom)+float64(o.LabelDimensions.Height))
		}
	}
	if diamond {
		// Multiple pins occupy the middle half of each sloping side.
		// At the outermost slots the usable cross section can be half
		// the full width or height. Keep a single anchor at the tip.
		contentW := max(float64(o.LabelDimensions.Width), innerW)
		contentH := float64(o.LabelDimensions.Height) + innerH
		w = max(o.Width, contentW+2*max(left, right))
		ht = max(o.Height, contentH+2*max(top, bottom))
		if len(h.sides["left"]) > 1 || len(h.sides["right"]) > 1 {
			w = max(w, 2*(left+right)+contentW)
			ht = max(ht, 2*max(l, r))
		}
		if len(h.sides["top"]) > 1 || len(h.sides["bottom"]) > 1 {
			ht = max(ht, 2*(top+bottom)+contentH)
			w = max(w, 2*max(t, b))
		}
		if len(h.sides["top"]) == 1 || len(h.sides["bottom"]) == 1 {
			hasVisibleTB := func(pins []*pin) bool {
				return len(pins) == 1 && (pins[0].node.HasLabel() || pins[0].node.Port.Marker == "tab")
			}
			if hasVisibleTB(h.sides["top"]) || hasVisibleTB(h.sides["bottom"]) {
				w = max(w, 2*max(t, b))
				ht = max(ht, 1.4*max(top+bottom, contentH)+40)
			}
		}
		if h.body != nil {
			w, ht = max(w, 2*(innerW+left+right)), max(ht, 2*(innerH+top+bottom+h.header))
		}
	}
	if o.Shape.Value == d2target.ShapeSquare {
		w, ht = max(w, ht), max(w, ht)
	}
	// Each projected container in a ring has a measured body. For
	// shaped containers reserve the same usable rectangle that D2
	// uses for grids, e.g. below a package tab or inside an oval.
	// A diamond with ports already has its own fit above.
	if h.isCycleBody() {
		fitted := *h.node
		fitted.Box = geo.NewBox(geo.NewPoint(0, 0), 0, 0)
		fitted.SizeToContent(max(innerW+left+right+40, float64(o.LabelDimensions.Width)+48, 144), innerH+top+bottom+h.header, 0, 0)
		w, ht = fitted.Width, fitted.Height
		o.ContentAspectRatio = fitted.ContentAspectRatio
	}
	if h.body != nil {
		h.body.inset = geo.Point{X: (w - innerW + left - right) / 2, Y: (ht - innerH + top + h.header - bottom) / 2}
	}
	h.sizeProxy(o, w, ht)
}

func (h *host) sizeProxy(o *d2graph.Object, w, ht float64) {
	// Reserve the halves of tabs that protrude beyond the owner and
	// space for parallel tracks. Keep explicit coordinates and grid cells fixed.
	gridCell := o.Parent != nil && o.Parent.IsGridDiagram()
	// A TALA pipeline measures its own gaps between adjacent stages.
	if h.sharedSpan == nil && o.Left == nil && o.Top == nil && !gridCell {
		tracks := func(side string) float64 {
			n := 0
			for _, pin := range h.sides[side] {
				for _, peer := range pin.outside {
					if peer.Port != nil {
						n++
					}
				}
			}
			return math.Ceil(h.tabProtrusion(side)) + min(120, 24*float64(max(0, n-1)))
		}
		r := geo.Spacing{Left: tracks("left"), Right: tracks("right"), Top: tracks("top"), Bottom: tracks("bottom")}
		if o.Shape.Value == d2target.ShapeSquare {
			// The outer projection must also be square.
			pad := max(r.Left, r.Right, r.Top, r.Bottom)
			r = geo.Spacing{Left: pad, Right: pad, Top: pad, Bottom: pad}
		}
		h.reserve = r
	}
	o.Width, o.Height = math.Ceil(w)+h.reserve.Left+h.reserve.Right, math.Ceil(ht)+h.reserve.Top+h.reserve.Bottom
	// Only the projection gets these constraints. A subsequent layout can
	// still shrink the original when a port is removed or renamed.
	o.WidthAttr = &d2graph.Scalar{Value: strconv.Itoa(int(o.Width))}
	o.HeightAttr = &d2graph.Scalar{Value: strconv.Itoa(int(o.Height))}
}

func (h *host) tabProtrusion(side string) float64 {
	var protrusion float64
	for _, pin := range h.sides[side] {
		if pin.node.Port.Marker == "tab" {
			w, ht := pin.size()
			if lateral(side) {
				protrusion = max(protrusion, w/2)
			} else {
				protrusion = max(protrusion, ht/2)
			}
		}
	}
	return protrusion
}

func (h *host) place() {
	o := h.node
	if h.gridFrame() {
		o.LabelPosition, o.IconPosition = h.body.graph.Root.LabelPosition, h.body.graph.Root.IconPosition
	} else if o.Attributes.LabelPosition == nil && o.HasLabel() {
		pos := label.InsideMiddleCenter
		if h.header > 0 {
			pos = label.InsideTopCenter
			if h.titleWidth > 0 {
				pos = label.InsideTopLeft
			}
		}
		o.LabelPosition = new(pos.String())
	}
	for _, side := range sides {
		pins := h.sides[side]
		if len(pins) == 0 {
			continue
		}
		base, length := h.slotRange(side)
		// Solve monotonic port positions globally with PAVA (Pool Adjacent Violators)
		// so downstream ports pulling up slide earlier ports up instead of bunching low.
		n := len(pins)
		span, _ := h.measureSide(side)
		gap := min(length, span) / float64(n)
		desired := make([]float64, n)
		for i, pin := range pins {
			v := base + length*(float64(i)+.5)/float64(n)
			if len(pin.inside) == 1 && (pin.inside[0].Port == nil || pin.inside[0].Parent != o) {
				c := pin.inside[0].Center()
				if lateral(side) {
					v = c.Y
				} else {
					v = c.X
				}
			}
			desired[i] = v - float64(i)*gap
		}
		// One side port needs to clear the header, but needs no
		// inter-port spacing. Let the wire line up with its child.
		if n == 1 && lateral(side) && len(pins[0].inside) == 1 && pins[0].innerW > 0 {
			_, onFace := pins[0].footprint()
			gap = min(gap, onFace+2)
		}
		loBound := base + gap/2
		hiBound := base + length - gap*(float64(n)-.5)
		poolAdjacent(desired)
		for i := range desired {
			desired[i] = max(loBound, min(hiBound, desired[i])) + float64(i)*gap
		}
		for i, pin := range pins {
			x, y := o.TopLeft.X, o.TopLeft.Y
			if lateral(side) {
				y = desired[i]
			} else {
				x = desired[i]
			}
			if side == "right" {
				x += o.Width
			}
			if side == "bottom" {
				y += o.Height
			}
			if o.Shape.Value == d2target.ShapeDiamond {
				c := o.Center()
				if lateral(side) {
					x += (c.X - x) * math.Abs(y-c.Y) * 2 / o.Height
				} else {
					y += (c.Y - y) * math.Abs(x-c.X) * 2 / o.Width
				}
			}
			w, ht := pin.size()
			pin.node.Box = geo.NewBox(geo.NewPoint(math.Round(x-w/2), math.Round(y-ht/2)), w, ht)
			pin.node.LabelPosition = new(pin.caption().String())
		}
	}
}

func (pin *pin) caption() label.Position {
	if pin.node.Port.Marker == "tab" {
		return label.InsideMiddleCenter
	}
	// The slope of a diamond runs through one of the two corners that are
	// clear of the wire. Which one depends on the half that the port is on.
	diamond := pin.node.Parent != nil && pin.node.Parent.Shape.Value == d2target.ShapeDiamond
	var dx, dy float64
	if diamond {
		c, middle := pin.node.Center(), pin.node.Parent.Center()
		dx, dy = c.X-middle.X, c.Y-middle.Y
	}
	if len(pin.inside) > 0 {
		switch {
		case pin.side == "left" && dy < -1:
			return label.OutsideCornerSE
		case pin.side == "left":
			return label.OutsideCornerNE
		case pin.side == "right" && dy < -1, pin.side == "top" && dx > 1:
			return label.OutsideCornerSW
		case pin.side == "right", pin.side == "bottom" && dx > 1:
			return label.OutsideCornerNW
		case pin.side == "top":
			return label.OutsideCornerSE
		default:
			return label.OutsideCornerNE
		}
	}
	if diamond && !lateral(pin.side) {
		switch {
		case pin.side == "top" && dx < -1:
			return label.OutsideCornerNW
		case pin.side == "top":
			return label.OutsideCornerNE
		case dx < -1:
			return label.OutsideCornerSW
		default:
			return label.OutsideCornerSE
		}
	}
	switch pin.side {
	case "left":
		return label.OutsideRightMiddle
	case "right":
		return label.OutsideLeftMiddle
	case "top":
		return label.OutsideBottomCenter
	default:
		return label.OutsideTopCenter
	}
}

// slotRange excludes the title, the adjacent rows of ports and the tips
// of a diamond. The initial slots and any refinements use the same limits.
func (h *host) slotRange(side string) (base, length float64) {
	o := h.node
	base, length = o.TopLeft.X, o.Width
	if h.gridFrame() && !lateral(side) {
		title, centered, right := gridTitle(o, side)
		length -= title
		if centered {
			length /= 2
		}
		if !right {
			base += o.Width - length
		}
	} else if side == "top" {
		base += h.titleWidth
		length -= h.titleWidth
	}
	if lateral(side) {
		base, length = o.TopLeft.Y+h.header, o.Height-h.header-h.footer
		if h.gridFrame() {
			if width, _, _ := gridTitle(o, "bottom"); width > 0 {
				base = o.TopLeft.Y
			}
		}
		if h.body == nil && (len(h.sides["top"]) > 0 || len(h.sides["bottom"]) > 0) && o.Shape.Value != d2target.ShapeDiamond {
			var top, bottom float64
			if len(h.sides["top"]) > 0 {
				_, top = h.measureSide("top")
			}
			if len(h.sides["bottom"]) > 0 {
				_, bottom = h.measureSide("bottom")
			}
			base += top
			length = max(0, length-top-bottom)
		}
	}
	length = max(0, length)
	if o.Shape.Value == d2target.ShapeDiamond {
		base, length = base+length/4, length/2
	}
	if shared := h.sharedSpan[side]; shared > 0 {
		base += (length - shared) / 2
		length = shared
	}
	return base, length
}

// poolAdjacent computes the closest nondecreasing sequence in linear
// time by pooling adjacent violators. Callers subtract the cumulative
// minimum spacing first so a run of ties describes a packed group.
func poolAdjacent(desired []float64) {
	if len(desired) < 2 {
		return
	}
	type block struct {
		sum   float64
		count int
	}
	blocks := make([]block, 0, len(desired))
	for _, u := range desired {
		blocks = append(blocks, block{sum: u, count: 1})
		for len(blocks) >= 2 {
			b1 := blocks[len(blocks)-2]
			b2 := blocks[len(blocks)-1]
			if b1.sum/float64(b1.count) <= b2.sum/float64(b2.count) {
				break
			}
			blocks[len(blocks)-2] = block{sum: b1.sum + b2.sum, count: b1.count + b2.count}
			blocks = blocks[:len(blocks)-1]
		}
	}

	idx := 0
	for _, blk := range blocks {
		avg := blk.sum / float64(blk.count)
		for range blk.count {
			desired[idx] = avg
			idx++
		}
	}
}
