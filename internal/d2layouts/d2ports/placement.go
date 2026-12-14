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
	node       *d2graph.Object
	body       *scope
	sides      map[string][]*pin
	header     float64
	titleWidth float64
	reserve    geo.Spacing
}

type pin struct {
	node            *d2graph.Object
	side            string
	inside, outside []*d2graph.Object
	balance         int
	labelW, labelH  float64
}

var sides = [...]string{"left", "right", "top", "bottom"}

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
		for ancestor := o.Parent; ancestor != nil; ancestor = ancestor.Parent {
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

// Measure the along-side span and the space occupied inside the boundary.
func (h *host) measureSide(side string) (span, inset float64) {
	ports := h.sides[side]
	var pitch float64
	for _, pin := range ports {
		w, ht := pin.size()
		labelW, labelH := float64(pin.node.LabelDimensions.Width), float64(pin.node.LabelDimensions.Height)
		if !lateral(side) {
			w, ht = ht, w
			labelW, labelH = labelH, labelW
		}
		depth := w / 2
		if pin.node.Port.Marker != "tab" && pin.node.HasLabel() {
			depth += labelW + 6
			if len(pin.inside) > 0 {
				ht += 2 * (labelH + 5)
			} else {
				ht = max(ht, labelH)
			}
		}
		inset = max(inset, depth+16)
		pitch = max(pitch, ht+20)
		// A wire between two others needs room for its caption on
		// at least one side. Bound the allowance for very long labels.
		if len(ports) >= 3 {
			if lateral(side) {
				pitch = max(pitch, min(84, pin.labelH+20))
			} else {
				pitch = max(pitch, min(160, pin.labelW+20))
			}
		}
		// Reserve space for a neighboring box to line up with the port.
		for _, peer := range pin.outside {
			if peer.Port != nil {
				continue
			}
			if lateral(side) {
				pitch = max(pitch, min(84, peer.Height+28))
			} else {
				pitch = max(pitch, min(160, peer.Width+28))
			}
		}
	}
	if len(ports) == 0 {
		return 0, 20
	}
	if h.body != nil {
		inset = max(inset+32, 80)
	}
	return float64(len(ports)) * max(46, pitch), inset
}

func (h *host) measure(o *d2graph.Object) {
	l, left := h.measureSide("left")
	r, right := h.measureSide("right")
	t, top := h.measureSide("top")
	b, bottom := h.measureSide("bottom")
	diamond := o.Shape.Value == d2target.ShapeDiamond
	var innerW, innerH float64
	if h.body != nil {
		innerW, innerH = h.body.bounds.Width, h.body.bounds.Height
	}
	if o.HasLabel() && ((l+r > 0 && t == 0 && !diamond) || h.body != nil) {
		h.header = float64(o.LabelDimensions.Height) + 16
	}
	if t > 0 && h.header > 0 {
		h.titleWidth = float64(o.LabelDimensions.Width) + 24
		left += h.titleWidth
		t += h.titleWidth
	}
	w := max(o.Width, float64(o.LabelDimensions.Width)+48, t, b, left+innerW+right+40, 144)
	ht := max(o.Height, max(l, r)+h.header+12, innerH+top+bottom+h.header)
	if h.body == nil && t+b > 0 {
		if l+r > 0 {
			w = max(w, left+right+float64(o.LabelDimensions.Width)+32)
			ht = max(ht, max(l, r)+top+bottom)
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
		if h.body != nil {
			w, ht = max(w, 2*(innerW+left+right)), max(ht, 2*(innerH+top+bottom+h.header))
		}
	}
	if o.Shape.Value == d2target.ShapeSquare {
		w, ht = max(w, ht), max(w, ht)
	}
	// Reserve the halves of tabs that protrude beyond the owner and
	// space for parallel tracks. Keep explicit coordinates fixed.
	if o.Left == nil && o.Top == nil {
		tracks := func(side string) float64 {
			n := 0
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
				for _, peer := range pin.outside {
					if peer.Port != nil {
						n++
					}
				}
			}
			return math.Ceil(protrusion) + min(120, 24*float64(max(0, n-1)))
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
	if h.body != nil {
		h.body.inset = geo.Point{X: (w - innerW + left - right) / 2, Y: (ht - innerH + top + h.header - bottom) / 2}
	}
}

func (h *host) place() {
	o := h.node
	if o.Attributes.LabelPosition == nil && o.HasLabel() {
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
		base, length := o.TopLeft.X, o.Width
		if side == "top" {
			base += h.titleWidth
			length -= h.titleWidth
		}
		if lateral(side) {
			base, length = o.TopLeft.Y+h.header, o.Height-h.header
			if h.body == nil && len(h.sides["top"]) > 0 && o.Shape.Value != d2target.ShapeDiamond {
				_, top := h.measureSide("top")
				_, bottom := h.measureSide("bottom")
				base += top
				length -= top + bottom
			}
		}
		if o.Shape.Value == d2target.ShapeDiamond {
			base, length = base+length/4, length/2
		}
		// Align a port with its internal peer whenever the order and
		// minimum spacing of all the ports on this side permit it.
		slots := make([]float64, len(pins))
		span, _ := h.measureSide(side)
		gap := min(length, span) / float64(len(pins))
		for i, pin := range pins {
			v := base + length*(float64(i)+.5)/float64(len(pins))
			if len(pin.inside) == 1 && (pin.inside[0].Port == nil || pin.inside[0].Parent != o) {
				c := pin.inside[0].Center()
				if lateral(side) {
					v = c.Y
				} else {
					v = c.X
				}
			}
			lower := base + gap/2
			if i > 0 {
				lower = slots[i-1] + gap
			}
			slots[i] = max(lower, min(v, base+length-gap*(float64(len(pins)-i)-.5)))
		}
		for i, pin := range pins {
			x, y := o.TopLeft.X, o.TopLeft.Y
			if lateral(side) {
				y = slots[i]
			} else {
				x = slots[i]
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
	if len(pin.inside) > 0 {
		switch pin.side {
		case "left":
			return label.OutsideCornerNE
		case "right":
			return label.OutsideCornerNW
		case "top":
			return label.OutsideCornerSE
		default:
			return label.OutsideCornerNE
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
