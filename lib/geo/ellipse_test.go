package geo

import (
	"math"
	"testing"
)

func TestEllipseLineIntersections(t *testing.T) {
	e := NewEllipse(NewPoint(0, 0), 11, 11)

	intersections := e.Intersections(Segment{
		Start: NewPoint(0, 20),
		End:   NewPoint(0, -20),
	})
	if len(intersections) != 2 ||
		!intersections[0].Equals(NewPoint(0, 11)) ||
		!intersections[1].Equals(NewPoint(0, -11)) {
		t.Fatalf("vertical intersection check failed [%v,%v]", intersections[0].ToString(), intersections[1].ToString())
	}

	intersections = e.Intersections(Segment{
		Start: NewPoint(0, 2),
		End:   NewPoint(0, -2),
	})
	if len(intersections) != 0 {
		t.Fatalf("(vertical) line intersects but segment shouldn't")
	}

	intersections = e.Intersections(Segment{
		Start: NewPoint(2, 2),
		End:   NewPoint(5, 5),
	})
	if len(intersections) != 0 {
		t.Fatalf("line intersects but segment shouldn't")
	}

	intersections = e.Intersections(Segment{
		Start: NewPoint(2, 2),
		End:   NewPoint(50, 50),
	})
	x := math.Sqrt2 / 2 * 11
	expected := NewPoint(x, x)
	if len(intersections) != 1 || !intersections[0].Equals(expected) {
		t.Fatalf("intersection check failed with %v expected %v", intersections[0].ToString(), expected.ToString())
	}

	// test with cx,cy offset
	e = NewEllipse(NewPoint(100, 200), 21, 21)
	intersections = e.Intersections(Segment{
		Start: NewPoint(0, 0),
		End:   NewPoint(100, 150),
	})
	if len(intersections) != 0 {
		t.Fatalf("shouldn't intersect with offset")
	}
	intersections = e.Intersections(Segment{
		Start: NewPoint(50, 150),
		End:   NewPoint(200, 250),
	})
	if len(intersections) != 2 {
		t.Fatalf("should intersect with offset")
	}

	// tangent
	intersections = e.Intersections(Segment{
		Start: NewPoint(0, 221),
		End:   NewPoint(200, 221),
	})
	if len(intersections) != 1 {
		t.Fatalf("should intersect horizontal tangent")
	}
	intersections = e.Intersections(Segment{
		Start: NewPoint(121, 100),
		End:   NewPoint(121, 300),
	})
	if len(intersections) != 1 {
		t.Fatalf("should intersect vertical tangent")
	}
	intersections = NewEllipse(
		NewPoint(1, 1),
		2/math.Sqrt2,
		2/math.Sqrt2,
	).Intersections(Segment{
		Start: NewPoint(1, 3),
		End:   NewPoint(3, 1),
	})
	if len(intersections) != 1 {
		t.Fatalf("diagonal tangent has %d hits", len(intersections))
	}
}

func TestEllipseTangentPrecision(t *testing.T) {
	// A stretched grid can put the entire port on a tangent. Swapping
	// axes, reversing the wire or moving the panel must keep a single hit.
	for _, offset := range []float64{0, 1e8, -1e8} {
		for _, vertical := range []bool{true, false} {
			point := func(x, y float64) *Point {
				if vertical {
					x, y = y, x
				}
				return NewPoint(offset+x, offset+y)
			}
			e := NewEllipse(point(2452, 480), 478, 291.85135135135124)
			if vertical {
				e.Rx, e.Ry = e.Ry, e.Rx
			}
			for _, tc := range []struct {
				delta float64
				hits  int
			}{{0, 1}, {-.00001, 0}, {.00001, 2}} {
				y := 188.14864864864876 + tc.delta
				a, b := point(1024, y), point(3388, y)
				for range 2 {
					got := e.Intersections(Segment{Start: a, End: b})
					if len(got) != tc.hits || tc.hits == 1 && !got[0].Equals(point(2452, y)) {
						t.Fatalf("offset %g vertical %t shift %g want %d hits, got %v", offset, vertical, tc.delta, tc.hits, Points(got).ToString())
					}
					a, b = b, a
				}
			}
		}
	}
}

func TestEllipseSegmentEnds(t *testing.T) {
	e := NewEllipse(NewPoint(50, 50), 30, 20)
	for _, tc := range []struct {
		a, b  Point
		count int
	}{
		{Point{50, 30}, Point{50, 30}, 1},
		{Point{50, 50}, Point{50, 50}, 0},
		{Point{50, 10}, Point{50, 30}, 1},
		{Point{50, 31}, Point{50, 69}, 0},
		{Point{20, 51}, Point{20, 55}, 0},
		{Point{50.000001, 90}, Point{50, 10}, 2},
	} {
		hits := e.Intersections(Segment{Start: &tc.a, End: &tc.b})
		if len(hits) != tc.count || len(hits) > 1 && hits[0].X < hits[1].X {
			t.Errorf("segment %v to %v got %v", tc.a, tc.b, Points(hits).ToString())
		}
	}
}
