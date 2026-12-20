package shape

import (
	"github.com/d2lang/d2/internal/geomath"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

// pathBuilder is the part of *svg.SvgPathContext the shapes draw their
// outlines with. Each outline is drawn by one function that is generic over
// the builder, so the SVG path (*svg.SvgPathContext) and the border tracer
// (*borderTracer) receive the same commands with the same arguments.
type pathBuilder interface {
	Absolute(x, y float64) *geo.Point
	StartAt(p *geo.Point)
	L(isLowerCase bool, x, y float64)
	C(isLowerCase bool, x1, y1, x2, y2, x3, y3 float64)
	H(isLowerCase bool, x float64)
	V(isLowerCase bool, y float64)
	Z()
}

// borderOutline is implemented by the shapes of this package: traceBorder
// draws the outline whose Path is the shape's Perimeter into t, or reports
// false if the shape has no such outline.
type borderOutline interface {
	traceBorder(t *borderTracer) bool
}

// borderTracer is the loop of TraceToShapeBorder over Perimeter() as a
// pathBuilder. It intersects each piece as the outline is drawn, keeping
// the hit closest to ref, or to seg0 for an incoming grid connection.
// This avoids building the path. Its points are the ones svg.SvgPathContext
// computes with svg.PathPoint. For each piece it uses the same arithmetic
// as that piece's Intersections method (Segment:
// geo.IntersectionPoint's, i.e. geomath.SegmentIntersection; BezierCurve:
// geo.ComputeIntersections) and the pieces come in the order of Perimeter(),
// so the closest point and its distance are the same. Points are kept as
// values.
type borderTracer struct {
	sx, sy  float64
	topLeft geo.Point
	start   geo.Point
	current geo.Point

	seg0, seg1   geo.Point
	ref          geo.Point
	closestD     float64
	closest      geo.Point
	found, first bool
}

// newPath starts an outline, as svg.NewSVGPathContext does.
func (t *borderTracer) newPath(tl *geo.Point, sx, sy float64) *borderTracer {
	t.topLeft = *tl
	t.sx, t.sy = sx, sy
	return t
}

func (t *borderTracer) Absolute(x, y float64) *geo.Point {
	return new(t.point(false, x, y))
}

func (t *borderTracer) StartAt(p *geo.Point) {
	t.start = *p
	t.current = *p
}

func (t *borderTracer) point(isLowerCase bool, x, y float64) geo.Point {
	base := t.topLeft
	if isLowerCase {
		base = t.current
	}
	return svg.PathPoint(base, t.sx, t.sy, x, y)
}

// lineTo intersects the segment from the current point to end.
func (t *borderTracer) lineTo(end geo.Point) {
	start := t.current
	// The intended ray goes through ref. Extending it in floating point
	// can miss both lines at a shared vertex, leaving only the far side.
	t.current = end
	if t.vertex(start, end) {
		return
	}
	if x, y, ok := geomath.SegmentIntersection(start.X, start.Y, end.X, end.Y, t.seg0.X, t.seg0.Y, t.seg1.X, t.seg1.Y); ok {
		t.consider(x, y)
	}
}

func (t *borderTracer) vertex(a, b geo.Point) bool {
	// Rounding a short edge can put both its vertices past the
	// reference point. A collinear approach hits the nearer end.
	if t.first && (a.X == b.X && a.X == t.seg0.X && a.X == t.ref.X || a.Y == b.Y && a.Y == t.seg0.Y && a.Y == t.ref.Y) {
		if onRay(a, t.seg0, t.seg1) {
			t.consider(a.X, a.Y)
		}
		if onRay(b, t.seg0, t.seg1) {
			t.consider(b.X, b.Y)
		}
		return true
	}
	if t.ref != a && t.ref != b {
		return false
	}
	t.consider(t.ref.X, t.ref.Y)
	return true
}

func onRay(p, a, b geo.Point) bool {
	return (p.X-a.X)*(p.X-b.X)+(p.Y-a.Y)*(p.Y-b.Y) <= 0
}

func (t *borderTracer) consider(x, y float64) {
	near := t.ref
	if t.first {
		near = t.seg0
	}
	d := geo.EuclideanDistance(near.X, near.Y, x, y)
	if d < t.closestD {
		t.closestD = d
		t.closest = geo.Point{X: x, Y: y}
		t.found = true
	}
}

func (t *borderTracer) L(isLowerCase bool, x, y float64) {
	t.lineTo(t.point(isLowerCase, x, y))
}

func (t *borderTracer) C(isLowerCase bool, x1, y1, x2, y2, x3, y3 float64) {
	p0 := t.current
	p1 := t.point(isLowerCase, x1, y1)
	p2 := t.point(isLowerCase, x2, y2)
	p3 := t.point(isLowerCase, x3, y3)
	for _, p := range geo.ComputeIntersections(
		[]float64{p0.X, p1.X, p2.X, p3.X},
		[]float64{p0.Y, p1.Y, p2.Y, p3.Y},
		[]float64{t.seg0.X, t.seg1.X},
		[]float64{t.seg0.Y, t.seg1.Y},
	) {
		t.consider(p.X, p.Y)
	}
	t.current = p3
}

func (t *borderTracer) H(isLowerCase bool, x float64) {
	end := t.point(isLowerCase, x, 0)
	if !isLowerCase {
		end.Y = t.current.Y
	}
	t.lineTo(end)
}

func (t *borderTracer) V(isLowerCase bool, y float64) {
	end := t.point(isLowerCase, 0, y)
	if !isLowerCase {
		end.X = t.current.X
	}
	t.lineTo(end)
}

func (t *borderTracer) Z() {
	t.lineTo(t.start)
}
