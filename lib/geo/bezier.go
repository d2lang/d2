// bezier.go is a manual translation of the code from (including some amendments in the comments section)
// https://www.particleincell.com/2013/cubic-line-intersection/

package geo

import (
	"math"
)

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
	c := lx[0]*(ly[0]-ly[1]) + ly[0]*(lx[1]-lx[0])
	bx := bezierCoeffs(px[0], px[1], px[2], px[3])
	by := bezierCoeffs(py[0], py[1], py[2], py[3])
	roots := cubicRoots(
		a*bx[0]+b*by[0],
		a*bx[1]+b*by[1],
		a*bx[2]+b*by[2],
		a*bx[3]+b*by[3]+c,
	)
	out := make([]*Point, 0)
	for _, t := range roots {
		if !unitParameter(t) {
			continue
		}
		x := bx[0]*t*t*t + bx[1]*t*t + bx[2]*t + bx[3]
		y := by[0]*t*t*t + by[1]*t*t + by[2]*t + by[3]
		var s float64
		if lx[1] != lx[0] {
			s = (x - lx[0]) / (lx[1] - lx[0])
		} else {
			s = (y - ly[0]) / (ly[1] - ly[0])
		}
		if unitParameter(s) {
			out = append(out, NewPoint(x, y))
		}
	}
	return out
}

func unitParameter(v float64) bool {
	return PrecisionCompare(v, 0, PRECISION) >= 0 && PrecisionCompare(v, 1, PRECISION) <= 0
}

// Solve a*t³ + b*t² + c*t + d = 0, keeping repeated roots and
// ordering them as on the curve. Mark unused slots with -1, which
// the caller discards along with the other out-of-range roots.
func cubicRoots(a, b, c, d float64) [3]float64 {
	t := [3]float64{-1, -1, -1}
	if PrecisionCompare(a, 0, PRECISION) == 0 {
		if PrecisionCompare(b, 0, PRECISION) == 0 {
			if c != 0 {
				t[0] = -d / c
			}
			return t
		}
		delta := float64(c*c) - 4*b*d
		if delta < 0 {
			return t
		}
		v := math.Sqrt(delta)
		t[0] = -(v + c) / (2 * b)
		t[1] = (v - c) / (2 * b)
		if PrecisionCompare(t[0], t[1], PRECISION) > 0 {
			t[0], t[1] = t[1], t[0]
		}
		return t
	}
	// Use explicit rounding for the powers. A fused multiply-add can
	// change the sign of the discriminant near a tangent.
	A, B, C := b/a, c/a, d/a
	a2 := float64(A * A)
	Q := (3*B - a2) / 9
	R := (9*A*B - 27*C - 2*float64(A*a2)) / 54
	q3 := float64(Q * float64(Q*Q))
	D := q3 + float64(R*R)
	if PrecisionCompare(D, 0, PRECISION) >= 0 {
		h := math.Sqrt(D)
		S, T := signedCubeRoot(R+h), signedCubeRoot(R-h)
		t[0] = -A/3 + (S + T)
		if PrecisionCompare(math.Abs(math.Sqrt(3)*(S-T)/2), 0, PRECISION) != 0 {
			return t
		}
		t[1] = -A/3 - (S+T)/2
		t[2] = t[1]
	} else {
		th := math.Acos(R / math.Sqrt(-q3))
		t[0] = 2*math.Sqrt(-Q)*math.Cos(th/3) - A/3
		t[1] = 2*math.Sqrt(-Q)*math.Cos((th+2*math.Pi)/3) - A/3
		t[2] = 2*math.Sqrt(-Q)*math.Cos((th+4*math.Pi)/3) - A/3
	}
	for i := 1; i < len(t); i++ {
		for j := i; j > 0 && PrecisionCompare(t[j-1], t[j], PRECISION) > 0; j-- {
			t[j-1], t[j] = t[j], t[j-1]
		}
	}
	return t
}

// Keep the power-based evaluation used to project ports onto outlines.
func signedCubeRoot(x float64) float64 {
	v := math.Pow(math.Abs(x), 1.0/3)
	if x < 0 {
		return -v
	}
	return v
}

func bezierCoeffs(P0, P1, P2, P3 float64) [4]float64 {
	var Z [4]float64
	Z[0] = -P0 + 3*P1 + -3*P2 + P3
	Z[1] = 3*P0 - 6*P1 + 3*P2
	Z[2] = -3*P0 + 3*P1
	Z[3] = P0
	return Z
}
