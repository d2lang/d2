package d2talalayout

import (
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// outline is in exported, integer node coordinates. Rectangles and ovals
// have analytic support lines. Custom silhouettes come from the same path
// commands as the renderer, including rounded diamonds and cylinders.
type cycleOutline struct {
	center geo.Point
	rx, ry float64
	corner float64
	oval   bool
	path   []geo.Point
	extra  *cycleOutline
	minTip float64
}

func newCycleOutline(o *d2graph.Object) cycleOutline {
	v := *o
	v.Box = geo.NewBox(geo.NewPoint(math.Trunc(o.TopLeft.X), math.Trunc(o.TopLeft.Y)), math.Trunc(o.Width), math.Trunc(o.Height))
	dx, dy := v.GetModifierElementAdjustments()
	b := cycleFace(&v)
	if v.Is3D() {
		// The 3D border has straight beveled corners. The SVG and scene
		// renderers truncate the hexagon's fractional coordinates.
		x, y, w, h := v.TopLeft.X, v.TopLeft.Y, v.Width, v.Height
		at := func(u, t float64) geo.Point { return geo.Point{X: x + u, Y: y + t} }
		if v.Shape.Value == d2target.ShapeHexagon {
			l, r, m := math.Trunc(w/4), math.Trunc(3*w/4), math.Trunc(h*(43.6/87.3))
			b.path = []geo.Point{at(l, 0), at(l+dx, -dy), at(r+dx, -dy), at(w+dx, m-dy), at(r+dx, h-dy), at(r, h), at(l, h), at(0, m)}
		} else {
			b.path = []geo.Point{at(0, 0), at(dx, -dy), at(w+dx, -dy), at(w+dx, h-dy), at(w, h), at(0, h)}
		}
	} else if v.IsMultiple() {
		v.TopLeft.X += dx
		v.TopLeft.Y -= dy
		back := cycleFace(&v)
		last := &b
		for last.extra != nil {
			last = last.extra
		}
		last.extra = &back
	}
	// A fixed caption is part of the terminal. Prefer a free spot on
	// the body, but never let a marker land under an outside label.
	if v.Attributes.LabelPosition != nil && v.LabelPosition != nil && v.HasLabel() && label.FromString(*v.LabelPosition).IsOutside() {
		b.reserveCaption(geo.NewBox(v.GetLabelTopLeft(), float64(v.LabelDimensions.Width), float64(v.LabelDimensions.Height)))
	}
	return b
}

func (b *cycleOutline) reserveCaption(box *geo.Box) {
	b.extra = &cycleOutline{center: *box.Center(), rx: box.Width/2 + 2, ry: box.Height/2 + 2, extra: b.extra}
}

func cycleFace(v *d2graph.Object) cycleOutline {
	b := cycleOutline{center: *v.Center(), rx: v.Width / 2, ry: v.Height / 2}
	switch v.Shape.Value {
	case d2target.ShapeCircle, d2target.ShapeOval:
		b.oval = true
	case "", d2target.ShapeRectangle, d2target.ShapeSquare, d2target.ShapeHierarchy, d2target.ShapeCycle:
		if v.Style.BorderRadius != nil {
			b.corner, _ = strconv.ParseFloat(v.Style.BorderRadius.Value, 64)
		} else if v.Graph.Theme == nil || !v.Graph.Theme.SpecialRules.NoCornerRadius {
			b.corner = 6
			if v.IsContainer() {
				b.corner = 10
			}
		}
		b.corner = max(0, min(b.rx, b.ry, b.corner))
	default:
		paths := shape.GetPathCommands(v.ToShape())
		if len(paths) > 0 {
			b.trace(paths[0])
		}
		// A cylinder's second path is decoration, but a C4 person's
		// head contributes to the silhouette just as its body does.
		if v.Shape.Value == d2target.ShapeC4Person && len(paths) > 1 {
			b.extra = &cycleOutline{}
			b.extra.trace(paths[1])
		}
	}
	return b
}

func (b *cycleOutline) trace(commands []geo.PathCommand) {
	for _, cmd := range commands {
		switch cmd.Kind {
		case geo.PathCommandMove, geo.PathCommandLine:
			b.path = append(b.path, cmd.End)
		case geo.PathCommandCubic:
			b.flatten(b.path[len(b.path)-1], cmd.Control1, cmd.Control2, cmd.End, 0)
		}
	}
}

func cycleMidpoint(a, b geo.Point) geo.Point {
	return geo.Point{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}
}

func (b *cycleOutline) flatten(p, a, c, q geo.Point, depth int) {
	// A cubic lies in the convex hull of its four control points.
	if depth >= 14 || cycleDistance2(p, a, q) <= .05*.05 && cycleDistance2(p, c, q) <= .05*.05 {
		b.path = append(b.path, q)
		return
	}
	u, v, w := cycleMidpoint(p, a), cycleMidpoint(a, c), cycleMidpoint(c, q)
	j, k := cycleMidpoint(u, v), cycleMidpoint(v, w)
	m := cycleMidpoint(j, k)
	b.flatten(p, u, j, m, depth+1)
	b.flatten(m, k, w, q, depth+1)
}

func cycleNearest(a, p, b geo.Point) geo.Point {
	dx, dy := b.X-a.X, b.Y-a.Y
	if dx == 0 && dy == 0 {
		return a
	}
	t := max(0, min(1., ((p.X-a.X)*dx+(p.Y-a.Y)*dy)/(dx*dx+dy*dy)))
	return geo.Point{X: a.X + t*dx, Y: a.Y + t*dy}
}

func cycleDistance2(a, p, b geo.Point) float64 {
	q := cycleNearest(a, p, b)
	dx, dy := p.X-q.X, p.Y-q.Y
	return dx*dx + dy*dy
}

// separation returns the clearance of p from the outline and a unit normal
// pointing away from the shape. A nonpositive distance is inside.
func (b *cycleOutline) separation(p geo.Point) (float64, geo.Point) {
	x, y := p.X-b.center.X, p.Y-b.center.Y
	if b.oval && b.rx > 0 && b.ry > 0 {
		// The tangent to the ellipse on the ray through p is a separating
		// line. Its distance is exact for circles and conservative for ovals.
		v := math.Hypot(x/b.rx, y/b.ry)
		if v <= 1 {
			return -1, geo.Point{}
		}
		nx, ny := x/(b.rx*b.rx), y/(b.ry*b.ry)
		norm := math.Hypot(nx, ny)
		return v * (v - 1) / norm, geo.Point{X: nx / norm, Y: ny / norm}
	}
	if len(b.path) == 0 {
		dx := math.Copysign(max(0, math.Abs(x)-b.rx+b.corner), x)
		dy := math.Copysign(max(0, math.Abs(y)-b.ry+b.corner), y)
		d := math.Hypot(dx, dy)
		if d == 0 {
			return -1, geo.Point{}
		}
		return d - b.corner, geo.Point{X: dx / d, Y: dy / d}
	}
	inside := false
	d2 := math.Inf(1)
	var normal geo.Point
	a := b.path[len(b.path)-1]
	for _, v := range b.path {
		if (a.Y > p.Y) != (v.Y > p.Y) && p.X < (v.X-a.X)*(p.Y-a.Y)/(v.Y-a.Y)+a.X {
			inside = !inside
		}
		q := cycleNearest(a, p, v)
		dx, dy := p.X-q.X, p.Y-q.Y
		if dd := dx*dx + dy*dy; dd < d2 {
			d2, normal = dd, geo.Point{X: dx, Y: dy}
		}
		a = v
	}
	if inside || d2 == 0 {
		return -1, geo.Point{}
	}
	d := math.Sqrt(d2)
	return d, geo.Point{X: normal.X / d, Y: normal.Y / d}
}

// clear tests the entire painted terminal. The marker reference lies
// 1.5 strokes behind the tip for ordinary D2 arrows. Hollow triangles
// have round joins on an inset polygon, which extend beyond the sides of
// the equivalent solid triangle at oblique angles.
func (b *cycleOutline) clear(p, out geo.Point, arrow d2target.Arrowhead, stroke, border float64) bool {
	if b.extra != nil && !b.extra.clear(p, out, arrow, stroke, border) {
		return false
	}
	const tolerance = .2 // flattening and serialization to SVG
	gap := border/2 + tolerance
	if len(b.path) > 0 || b.oval && b.rx != b.ry {
		// Custom paths and ellipses are tessellated independently by the SVG viewer.
		gap += .3
	}
	if arrow == d2target.NoArrowhead {
		d, _ := b.separation(p)
		return d >= gap+stroke/2
	}
	tip := cycleShift(p, out, -1.5*stroke)
	if b.minTip > 0 && math.Hypot(tip.X-b.center.X, tip.Y-b.center.Y) < b.minTip {
		return false
	}
	w, h := arrow.Dimensions(stroke)
	at := func(x, y float64) geo.Point {
		return geo.Point{X: tip.X + x*out.X - y*out.Y, Y: tip.Y + x*out.Y + y*out.X}
	}
	switch arrow {
	case d2target.TriangleArrowhead, d2target.ArrowArrowhead:
		return b.clearHull([]geo.Point{tip, at(w, -h/2), at(w, h/2)}, gap)
	case d2target.UnfilledTriangleArrowhead, d2target.LineArrowhead:
		r := stroke / 2
		return b.clearHull([]geo.Point{at(r, 0), at(w-r, r-h/2), at(w-r, h/2-r)}, gap+r)
	case d2target.FilledDiamondArrowhead:
		return b.clearHull([]geo.Point{tip, at(w/2, -h/2), at(w, 0), at(w/2, h/2)}, gap)
	case d2target.DiamondArrowhead:
		x := .9 * stroke // the unfilled diamond uses a .6 stroke reference
		return b.clearHull([]geo.Point{at(x, 0), at(x+w/2, -h*.4), at(x+w, 0), at(x+w/2, h*.4)}, gap+stroke/2)
	case d2target.CircleArrowhead, d2target.FilledCircleArrowhead:
		r := (w - stroke) / 2
		d, _ := b.separation(at(r, 0))
		return d >= gap+r
	default:
		// Box and crow's foot markers can use the full viewport width.
		return b.clearHull([]geo.Point{at(0, 0), at(0, -h/2), at(w, -h/2), at(w, h/2), at(0, h/2)}, gap)
	}
}

// A supporting line separates the marker from any convex primitive.
// On a custom outline the nearest point can be in a concavity. Check
// the remaining edges against the flattened silhouette as well.
func (b *cycleOutline) clearHull(hull []geo.Point, gap float64) bool {
	p := hull[0]
	d, n := b.separation(p)
	if d < gap {
		return false
	}
	if len(b.path) == 0 {
		// Near a rounded corner the side of the marker can make first
		// contact. The supporting line at the tip alone can leave a large
		// visible gap. Try the normal at each vertex and each edge normal.
		separates := func(n geo.Point) bool {
			support := (b.rx-b.corner)*math.Abs(n.X) + (b.ry-b.corner)*math.Abs(n.Y) + b.corner
			if b.oval {
				support = math.Hypot(b.rx*n.X, b.ry*n.Y)
			}
			for _, v := range hull {
				if (v.X-b.center.X)*n.X+(v.Y-b.center.Y)*n.Y < support+gap {
					return false
				}
			}
			return true
		}
		if separates(n) {
			return true
		}
		prev := hull[len(hull)-1]
		for i, v := range hull {
			if i != 0 {
				d, normal := b.separation(v)
				if d < gap {
					return false
				}
				if separates(normal) {
					return true
				}
			}
			dx, dy := v.X-prev.X, v.Y-prev.Y
			if length := math.Hypot(dx, dy); length > 0 {
				sign := math.Copysign(1, (v.X-b.center.X)*dy-(v.Y-b.center.Y)*dx)
				if separates(geo.Point{X: sign * dy / length, Y: -sign * dx / length}) {
					return true
				}
			}
			prev = v
		}
		return false
	}
	a := b.path[len(b.path)-1]
	for _, v := range b.path {
		c := hull[len(hull)-1]
		for _, q := range hull {
			if cycleCloseSegments(a, v, c, q, gap) {
				return false
			}
			c = q
		}
		a = v
	}
	return true
}

func cycleCloseSegments(a, b, c, d geo.Point, gap float64) bool {
	if min(a.X, b.X) > max(c.X, d.X)+gap || max(a.X, b.X) < min(c.X, d.X)-gap ||
		min(a.Y, b.Y) > max(c.Y, d.Y)+gap || max(a.Y, b.Y) < min(c.Y, d.Y)-gap {
		return false
	}
	g2 := gap * gap
	if min(cycleDistance2(a, c, b), cycleDistance2(a, d, b), cycleDistance2(c, a, d), cycleDistance2(c, b, d)) < g2 {
		return true
	}
	cross := func(x, y, z geo.Point) float64 {
		return (y.X-x.X)*(z.Y-x.Y) - (y.Y-x.Y)*(z.X-x.X)
	}
	return cross(a, b, c)*cross(a, b, d) < 0 && cross(c, d, a)*cross(c, d, b) < 0
}
