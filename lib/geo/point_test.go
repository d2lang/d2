package geo

import (
	"testing"
)

func TestPointDistanceTo(t *testing.T) {
	p1 := &Point{0, 0}
	p2 := &Point{100, 0}

	p := &Point{50, 70}

	d := p.DistanceToLine(p1, p2)

	if d != 70.0 {
		t.Fatalf("Expected 70.0 and got %v", d)
	}
}

func TestAddVector(t *testing.T) {
	start := &Point{1.5, 5.3}
	c := NewVector(-3.5, -2.3)
	p2 := start.AddVector(c)

	if p2.X != -2 || p2.Y != 3 {
		t.Fatalf("Expected resulting point to be (-2, 3), got %+v", p2)
	}
}

func TestToVector(t *testing.T) {
	p := &Point{3.5, 6.7}
	v := p.ToVector()

	if v[0] != p.X || v[1] != p.Y {
		t.Fatalf("Expected Vector (%v) coordinates to match the point (%v)", p, v)
	}

	if len(v) != 2 {
		t.Fatal("Expected the Vector to have 2 components")
	}
}

func TestVectorTo(t *testing.T) {
	p1 := &Point{1.5, 5.3}
	p2 := &Point{-2, 3}
	c := p1.VectorTo(p2)
	if !c.equals(NewVector(-3.5, -2.3)) {
		t.Fatalf("Expected Vector to be (-3.5, -2.3), got %v", c)
	}

	p1 = &Point{1.5, 5.3}
	p2 = &Point{-2, 3}
	c = p2.VectorTo(p1)
	if !c.equals(NewVector(3.5, 2.3)) {
		t.Fatalf("Expected Vector to be (3.5, 2.3), got %v", c)
	}
}

func TestInterpolateTrackBoundary(t *testing.T) {
	// These are the crossings of a diagonal with two grid tracks. A
	// value just below a boundary loses a thousandth at SVG export.
	for _, tc := range []struct{ at, want float64 }{{25, 101}, {101, 177}} {
		a, b := Point{76, 76}, Point{241, 241}
		p := a.Interpolate(&b, tc.at/(b.X-a.X))
		if p.X != tc.want || p.Y != tc.want {
			t.Errorf("at %v, got (%.17g, %.17g), want %v on both axes", tc.at, p.X, p.Y, tc.want)
		}
	}
}

func TestInterpolateFixedAxis(t *testing.T) {
	// The anchor and a grid line at the same coordinate must stay on
	// the same side when extra space is inserted at that coordinate.
	a := Point{188, 241}
	if p := a.Interpolate(&Point{188, 398}, .03); p.X != a.X {
		t.Errorf("vertical segment moved to x=%.17g", p.X)
	}
	if p := a.Interpolate(&Point{317, 241}, .03); p.Y != a.Y {
		t.Errorf("horizontal segment moved to y=%.17g", p.Y)
	}
}

func TestLargeDrawingCoordinates(t *testing.T) {
	for _, sign := range []float64{-1, 1} {
		a := Point{sign * 987654321.1239, sign * 16777217.5}
		a.TruncateDecimals()
		a.TruncateFloat32()
		if a.X != sign*987654321.123 || a.Y != sign*16777217.5 {
			t.Errorf("lost precision at %v", a)
		}
		if n := RoundToPixel(a.Y); n != sign*16777218 {
			t.Errorf("rounded %v to %v", a.Y, n)
		}
	}
}
