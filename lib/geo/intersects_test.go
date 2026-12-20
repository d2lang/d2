package geo

import "testing"

func TestSegmentIntersects(t *testing.T) {
	a := Segment{Start: NewPoint(0, 3), End: NewPoint(10, 3)}
	for _, tc := range []struct {
		name string
		b    Segment
		want bool
	}{
		{"inside", Segment{NewPoint(2, 0), NewPoint(3, 4)}, true},
		{"endpoint", Segment{NewPoint(10, 3), NewPoint(10, 8)}, true},
		{"beyond", Segment{NewPoint(10.001, 2), NewPoint(10.001, 6)}, false},
		{"parallel", Segment{NewPoint(0, 0), NewPoint(10, 0)}, false},
		{"collinear", Segment{NewPoint(2, 3), NewPoint(8, 3)}, false},
		{"point", Segment{NewPoint(1, 3), NewPoint(1, 3)}, false},
	} {
		if a.Intersects(tc.b) != tc.want || tc.b.Intersects(a) != tc.want || (IntersectionPoint(a.Start, a.End, tc.b.Start, tc.b.End) != nil) != tc.want {
			t.Errorf("%s: expected intersection %t", tc.name, tc.want)
		}
	}
}

func TestBoxIntersectsBoundary(t *testing.T) {
	b := NewBox(NewPoint(0, 0), 10, 10)
	for _, tc := range []struct {
		name string
		line Segment
		pad  float64
		want bool
	}{
		{"corner", Segment{NewPoint(-1, -1), NewPoint(0, 0)}, 0, true},
		{"inside", Segment{NewPoint(1, 1), NewPoint(9, 9)}, 0, false},
		{"outside", Segment{NewPoint(-2, -1), NewPoint(13, -1)}, 0, false},
		{"buffer", Segment{NewPoint(-2, -1), NewPoint(13, -1)}, 1, true},
		{"inset", Segment{NewPoint(15, 5), NewPoint(9.5, 5)}, -1, false},
	} {
		if b.Intersects(tc.line, tc.pad) != tc.want {
			t.Errorf("%s: expected boundary intersection %t", tc.name, tc.want)
		}
	}
}

func BenchmarkBoxIntersects(b *testing.B) {
	box := NewBox(NewPoint(10, 10), 80, 80)
	for _, tc := range []struct {
		name string
		line Segment
	}{
		{"hit", Segment{NewPoint(0, 50), NewPoint(100, 50)}},
		{"miss", Segment{NewPoint(0, 5), NewPoint(100, 5)}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				box.Intersects(tc.line, 1)
			}
		})
	}
}
