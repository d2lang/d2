// The curve/line intersection follows the approach described at
// https://www.particleincell.com/2013/cubic-line-intersection/

package geo

import "math"

// How precise should comparisons be, avoid being too precise due to floating point issues
const PRECISION = 0.0001

// Local types to replace gonum dependencies
type bezierPoint struct {
	X, Y float64
}

type bezierControlPoint struct {
	Point, Control bezierPoint
}

type bezierCurveImpl []bezierControlPoint

// newBezierCurveImpl creates a new bezier curve from control points
// Implementation based on Robert D. Miller's algorithm from Graphics Gems 5
func newBezierCurveImpl(cp ...bezierPoint) bezierCurveImpl {
	if len(cp) == 0 {
		return nil
	}
	c := make(bezierCurveImpl, len(cp))
	for i, p := range cp {
		c[i].Point = p
	}

	var w float64
	for i, p := range c {
		switch i {
		case 0:
			w = 1
		case 1:
			w = float64(len(c)) - 1
		default:
			w *= float64(len(c)-i) / float64(i)
		}
		c[i].Control.X = p.Point.X * w
		c[i].Control.Y = p.Point.Y * w
	}

	return c
}

// pointAt returns the point at t along the curve, where 0 ≤ t ≤ 1
func (c bezierCurveImpl) pointAt(t float64) bezierPoint {
	c[0].Point = c[0].Control
	u := t
	for i, p := range c[1:] {
		c[i+1].Point = bezierPoint{
			X: p.Control.X * u,
			Y: p.Control.Y * u,
		}
		u *= t
	}

	var (
		t1 = 1 - t
		tt = t1
	)
	p := c[len(c)-1].Point
	for i := len(c) - 2; i >= 0; i-- {
		p.X += c[i].Point.X * tt
		p.Y += c[i].Point.Y * tt
		tt *= t1
	}

	return p
}

type BezierCurve struct {
	curve  bezierCurveImpl
	points []*Point
}

func NewBezierCurve(points []*Point) *BezierCurve {
	localPoints := make([]bezierPoint, len(points))
	for i := 0; i < len(points); i++ {
		localPoints[i] = bezierPoint{
			X: points[i].X,
			Y: points[i].Y,
		}
	}
	localCurve := newBezierCurveImpl(localPoints...)

	curve := &BezierCurve{
		curve:  localCurve,
		points: points,
	}
	return curve
}

func (bc BezierCurve) Intersections(segment Segment) []*Point {
	return ComputeIntersections(
		[]float64{
			bc.points[0].X,
			bc.points[1].X,
			bc.points[2].X,
			bc.points[3].X,
		},
		[]float64{
			bc.points[0].Y,
			bc.points[1].Y,
			bc.points[2].Y,
			bc.points[3].Y,
		},
		[]float64{
			segment.Start.X,
			segment.End.X,
		},
		[]float64{
			segment.Start.Y,
			segment.End.Y,
		},
	)
}

func (bc BezierCurve) At(point float64) *Point {
	curvePoint := bc.curve.pointAt(point)
	return NewPoint(curvePoint.X, curvePoint.Y)
}

// ComputeIntersections returns intersections of a cubic Bézier with a
// segment, in parameter order along the curve. Keep the three candidate
// roots on the stack. Most outline sections have no hit on this segment.
func ComputeIntersections(px, py, lx, ly []float64) []*Point {
	a := ly[1] - ly[0]
	b := lx[0] - lx[1]
	if a == 0 && b == 0 {
		return []*Point{}
	}
	// The signed distances of the control points from the line, up
	// to a common factor, form a scalar cubic. Take the differences
	// first so translating a panel doesn't affect its coefficients.
	// A cubic stays in the convex hull of its control points. Most
	// pieces of an outline lie entirely on one side of this line.
	var v [4]float64
	for i := range v {
		x, y := float64(a*(px[i]-lx[0])), float64(b*(py[i]-ly[0]))
		v[i] = x + y
		// Keep an exact vertex when the two products round apart.
		if math.Abs(v[i]) <= 1e-15*(math.Abs(x)+math.Abs(y)) {
			v[i] = 0
		}
	}
	if min(v[0], v[1], v[2], v[3]) > 0 || max(v[0], v[1], v[2], v[3]) < 0 {
		return []*Point{}
	}
	roots := cubicRoots(v)
	out := make([]*Point, 0)
	for _, t := range roots {
		if t < 0 {
			continue
		}
		x := cubicValue([4]float64(px), t)
		y := cubicValue([4]float64(py), t)
		// Clip on the dominant axis. A relative tolerance on the segment
		// parameter would accept a miss of a whole pixel on a long link.
		pos, lo, hi := x, lx[0], lx[1]
		if math.Abs(a) > math.Abs(b) {
			pos, lo, hi = y, ly[0], ly[1]
		}
		if pos >= min(lo, hi)-1e-7 && pos <= max(lo, hi)+1e-7 {
			out = append(out, NewPoint(x, y))
		}
	}
	return out
}

// A scalar cubic is monotone between its turning points. Bracket each
// intersection on [0,1] instead of normalizing by the leading coefficient.
// That coefficient can be tiny relative to the others for the shallow
// curves on a wide document or the rounded end of a narrow queue.
func cubicRoots(v [4]float64) [3]float64 {
	roots := [3]float64{-1, -1, -1}
	// The derivative divided by three is a*t² + 2*b*t + p.
	p, q, r := v[1]-v[0], v[2]-v[1], v[3]-v[2]
	a, b := p-2*q+r, q-p
	var cuts [4]float64
	n := 1
	if a == 0 {
		if b != 0 {
			if t := -p / (2 * b); t >= 0 && t <= 1 {
				cuts[n] = t
				n++
			}
		}
	} else if disc := float64(q*q) - float64(p*r); disc >= 0 {
		// Use the larger numerator, then the product of the roots to
		// avoid cancellation. At a double root the two cuts coincide.
		x, y := -b/a, -b/a
		if disc > 0 {
			z := -b - math.Copysign(math.Sqrt(disc), b)
			x, y = z/a, p/z
			if x > y {
				x, y = y, x
			}
		}
		for _, t := range [...]float64{x, y} {
			if t >= 0 && t <= 1 {
				cuts[n] = t
				n++
			}
		}
	}
	cuts[n] = 1
	// Adjacent intervals both contribute a hit at a tangent. If the
	// whole curve lies on the line, keep its two boundary points.
	eps := 1e-15 * (math.Abs(v[0]) + math.Abs(v[1]) + math.Abs(v[2]) + math.Abs(v[3]))
	if eps == 0 {
		return [3]float64{0, 1, -1}
	}
	f := v[0]
	for j := 1; j <= n; j++ {
		lo, hi := cuts[j-1], cuts[j]
		g := cubicValue(v, hi)
		switch {
		case math.Abs(f) <= eps:
			roots[j-1] = lo
		case math.Abs(g) <= eps:
			roots[j-1] = hi
		case (f < 0) != (g < 0):
			roots[j-1] = bracketedRoot(v, lo, hi, f, g, a, b, p)
		}
		f = g
	}
	return roots
}

// Newton steps accelerate the usual case. Maintain the bracket
// and bisect when the tangent is too flat or the step leaves it.
func bracketedRoot(v [4]float64, lo, hi, f, g, a, b, p float64) float64 {
	t := lo + (hi-lo)*f/(f-g)
	for k := 0; k < 56; k++ {
		y := cubicValue(v, t)
		if y == 0 {
			break
		}
		if (y < 0) == (f < 0) {
			lo = t
		} else {
			hi = t
		}
		if slope := 3 * ((a*t+2*b)*t + p); k < 8 && slope != 0 {
			next := t - y/slope
			if math.Abs(next-t) < 1e-15 {
				break
			}
			if lo < next && next < hi {
				t = next
				continue
			}
		}
		t = (lo + hi) / 2
	}
	return t
}

func cubicValue(v [4]float64, t float64) float64 {
	u := 1 - t
	return float64(u*u*(u*v[0]+3*t*v[1])) + float64(t*t*(3*u*v[2]+t*v[3]))
}
