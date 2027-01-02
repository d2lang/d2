package loops

import (
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// SideLoops reserves a pair of ports per self edge. Normally the
// loops sit on opposite sides of the flow. A person has a narrow
// head and an outside name, so split the two sides at the middle
// to leave the name and the incoming and outgoing routes clear.
type SideLoops struct {
	vertical  bool
	gap, need float64
	banks     [4]loopBank
}

type loopBank struct {
	edges             []*layoutgraph.Edge
	span, first, last float64
}

// before and after measure the occupied space from the loop center
// along the host. The two legs sit delta away from that center.
// reach measures their length perpendicular to the host.
type loopSlot struct {
	before, after, half, delta float64
	reach, extent              float64
}

func (s *SideLoops) measure(e *layoutgraph.Edge) loopSlot {
	size := func(a *layoutgraph.Label) (along, across float64) {
		if s.vertical {
			return a.Height, a.Width
		}
		return a.Width, a.Height
	}
	v := loopSlot{half: layoutgraph.MinArrowheadClearance, reach: sharedPortLoopGap}
	if a := e.Label; a != nil {
		along, across := size(a)
		v.half = max(v.half, along/2+8)
		v.extent = across + 10
	}
	v.delta = min(v.half/2, 20)
	v.before, v.after = v.half, v.half
	if e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil {
		// D2 docks the captions outside the two legs of a loop.
		// Keep each one before the turn and clear of the next marker.
		_, _, pitch := e.GridLinkSize()
		pad := v.delta + pitch/2 + 4
		if a := e.SourceArrowheadLabel; a != nil {
			along, across := size(a)
			v.before = max(v.before, pad+along)
			v.reach = max(v.reach, across+14)
		}
		if a := e.TargetArrowheadLabel; a != nil {
			along, across := size(a)
			v.after = max(v.after, pad+along)
			v.reach = max(v.reach, across+14)
		}
	}
	v.extent += v.reach
	return v
}

// ReserveSide runs on the private graph before fitting the ranks.
// The space for an automatic container is checked after packing.
func ReserveSide(n *layoutgraph.Node) *SideLoops {
	if n.IsTable() || n.HasIconDecoration() || n.Label != nil && n.Label.Position.IsOutside() {
		return nil
	}
	var s *SideLoops
	var margins [2]float64
	count, sides := 0, 2
	for _, e := range n.Edges {
		if !e.IsLoop() {
			continue
		}
		if e.IsInvisible || e.HasTableColumn() || e.MovingIcon.Footprint != 0 || e.Label != nil && e.Label.Position != label.Unset && e.Label.StaticIcon.Position == label.Unset {
			return nil
		}
		if s == nil {
			f := n.Container
			for f != nil && n.Graph.Direction(f) == geo.NONE {
				f = f.Container
			}
			s = &SideLoops{vertical: !n.Graph.Direction(f).IsHorizontal()}
			switch {
			case n.ShapeType() == shape.PERSON_TYPE || n.ShapeType() == shape.C4_PERSON_TYPE:
				sides, s.vertical, s.gap = 4, true, layoutgraph.FanCornerInset
				if n.Label != nil {
					s.gap = max(s.gap, label.PADDING+n.Label.Height/2)
				}
			case n.IsImage():
				sides = 1
			}
		}
		count++
		i := 0
		for j := 1; j < sides; j++ {
			if s.banks[j].span < s.banks[i].span {
				i = j
			}
		}
		v := s.measure(e)
		b := &s.banks[i]
		// The first and last captions can extend past the ends
		// of the face, provided their overhang is reserved below.
		if len(b.edges) == 0 && (s.gap == 0 || i < 2) {
			b.first = v.before - v.half
		}
		if s.gap == 0 || i >= 2 {
			b.last = v.after - v.half
		}
		b.span += v.before + v.after
		b.edges = append(b.edges, e)
		margins[i%2] = max(margins[i%2], v.extent)
	}
	if s == nil {
		return nil
	}
	for i := range s.banks {
		b := &s.banks[i]
		b.span -= b.first + b.last
		s.need = max(s.need, b.span)
	}
	if s.gap > 0 {
		s.need = 2 * (s.need + s.gap)
	}
	length := n.Width
	faces := [2]geo.Orientation{geo.Top, geo.Bottom}
	ends := [2]geo.Orientation{geo.Left, geo.Right}
	if s.vertical {
		length = n.Height
		faces, ends = ends, faces
	}
	if length < 40 && count == 1 {
		return nil
	}
	first, span, size := s.face(n, length)
	if !n.IsContainer() && span < s.need {
		if n.RigidSize || n.DesiredHeight != nil || n.DesiredWidth != nil || length <= 0 || s.need > max(320, 3*layoutgraph.ConnectedNodeGap*float64(count)) {
			return nil
		}
		length = s.grow(n, size)
		first, span, _ = s.face(n, length)
	}
	n.LoopOffsets = map[geo.Orientation]float64{}
	reserve := func(side geo.Orientation, space float64) {
		if space > n.LoopOffsets[side] {
			n.LoopOffsets[side] = space
		}
	}
	for i, b := range s.banks {
		if len(b.edges) == 0 {
			continue
		}
		reserve(faces[i%2], margins[i%2])
		at := first + s.start(i, span)
		reserve(ends[0], -at)
		reserve(ends[1], at+b.first+b.span+b.last-length)
	}
	return s
}

func (s *SideLoops) start(i int, length float64) float64 {
	b := &s.banks[i]
	at := (length - b.span) / 2
	if s.gap > 0 {
		at = length/2 + s.gap
		if i < 2 {
			at = length/2 - s.gap - b.span
		}
	}
	return at - b.first
}

// face gives the usable interval and the size needed to fit a bank.
// On a shape with cutouts use the inner box along the flow to keep ports
// clear of a package's tab or the bottom of a document.
func (s *SideLoops) face(n *layoutgraph.Node, length float64) (first, span, size float64) {
	switch typ := n.ShapeType(); typ {
	case shape.DIAMOND_TYPE, shape.HEXAGON_TYPE:
		// Leave the tips free for the through route.
		return length / 10, length * 0.8, math.Ceil(s.need / 0.8)
	case shape.CLOUD_TYPE, shape.PARALLELOGRAM_TYPE, shape.PACKAGE_TYPE, shape.DOCUMENT_TYPE, shape.CALLOUT_TYPE:
		host := shape.NewShape(typ, geo.NewBox(&geo.Point{}, n.Width, n.Height))
		w, h := s.need, 1.
		if s.vertical {
			w, h = h, w
		}
		box := host.GetInnerBoxForContent(w, h)
		if box == nil {
			box = host.GetInnerBox()
		}
		width, height := host.GetDimensionsToFit(w, h, 0, 0)
		if s.vertical {
			return box.TopLeft.Y, box.Height, height
		}
		return box.TopLeft.X, box.Width, width
	}
	return 0, length, s.need
}

func (s *SideLoops) grow(n *layoutgraph.Node, size float64) float64 {
	if s.vertical {
		n.Height = size
	} else {
		n.Width = size
	}
	if !n.Shape.IsRectangular() || n.Shape.AspectRatio1() {
		// Limit stretching on curved and sloping outlines. People and
		// shapes with a fixed aspect ratio have a tighter constraint.
		ar := shape.OVAL_AR_LIMIT
		switch {
		case n.Shape.AspectRatio1():
			ar = 1
		case n.ShapeType() == shape.PERSON_TYPE:
			ar = shape.PERSON_AR_LIMIT
		case n.ShapeType() == shape.C4_PERSON_TYPE:
			ar = shape.C4_PERSON_AR_LIMIT
		}
		n.Width, n.Height = shape.LimitAR(n.Width, n.Height, ar)
		n.Width, n.Height = math.Ceil(n.Width), math.Ceil(n.Height)
	}
	if s.vertical {
		return n.Height
	}
	return n.Width
}

// Route projects the reserved ports onto the painted outline. The
// outside leg stays parallel to the host even on a curved face.
func (s *SideLoops) Route(n *layoutgraph.Node, nodes []*layoutgraph.Node, touched func(*layoutgraph.Edge) int) bool {
	a, b, length, width := n.TopLeft.X, n.TopLeft.Y, n.Width, n.Height
	if s.vertical {
		a, b, length, width = b, a, width, length
	}
	first, span, _ := s.face(n, length)
	if span < s.need {
		return false
	}
	point := func(x, y float64) *geo.Point {
		if s.vertical {
			return geo.NewPoint(y, x)
		}
		return geo.NewPoint(x, y)
	}
	for i, bank := range s.banks {
		if len(bank.edges) == 0 {
			continue
		}
		start := a + first + s.start(i, span)
		wall, sign := b, -1.
		if i%2 == 1 {
			wall, sign = b+width, 1.
		}
		for _, e := range bank.edges {
			slot := s.measure(e)
			outer := wall + sign*slot.reach
			center := start + slot.before
			start += slot.before + slot.after
			x, y := center-slot.delta, center+slot.delta
			p, q := point(x, outer), point(y, outer)
			from, to := point(x, wall), point(y, wall)
			if !n.Shape.IsRectangular() {
				var ok, ok2 bool
				from, ok = shape.TraceBorderHit(n.Shape.Shape, from, p)
				to, ok2 = shape.TraceBorderHit(n.Shape.Shape, to, q)
				if !ok || !ok2 {
					return false
				}
				// Tracing rounds to whole pixels. Keep half-pixel ports
				// aligned with the rest of their segment.
				if s.vertical {
					from.Y, to.Y = x, y
				} else {
					from.X, to.X = x, y
				}
			}
			e.Points = []*geo.Point{from, p, q, to}
			if l := e.Label; l != nil && l.StaticIcon.Position == label.Unset {
				e.LabelPercentage = (math.Hypot(from.X-p.X, from.Y-p.Y) + slot.delta) / geo.Route(e.Points).Length()
				l.Position = label.UnlockedTop
				tl := e.RenderedLabelTopLeft()
				if tl == nil {
					return false
				}
				// The text anchors to the route. A static icon extends
				// to its left and can straddle the line even when the
				// text is entirely to the right.
				if s.vertical && (tl.X+float64(l.StaticIcon.Left) >= outer) == (i%2 == 0) ||
					!s.vertical && (tl.Y+l.Height/2 >= outer) == (i%2 == 0) {
					l.Position = label.UnlockedBottom
				}
			}
		}
		if !scoreLoopPlacement(n, bank.edges, nodes, touched).isClean() {
			return false
		}
	}
	return true
}
