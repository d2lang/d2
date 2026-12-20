package geo

import "testing"

func TestOrthogonalRouteDistance(t *testing.T) {
	// A 33 px endpoint caption on a horizontal or vertical connection
	// is centered 21.5 px from the end of its last segment. Even a tiny
	// error at the half pixel can change which layouts pass clearance.
	for _, tc := range []struct {
		name     string
		route    Route
		distance float64
		want     Point
		segment  int
	}{
		{"right after turn", Route{{1006, 251}, {1006, 175}, {2205, 175}}, 76 + 1177.5, Point{2183.5, 175}, 1},
		{"down after turn", Route{{251, 1006}, {175, 1006}, {175, 2205}}, 76 + 1177.5, Point{175, 2183.5}, 1},
		{"left", Route{{-1006, 175}, {-2205, 175}}, 1177.5, Point{-2183.5, 175}, 0},
		{"up", Route{{175, -1006}, {175, -2205}}, 1177.5, Point{175, -2183.5}, 0},
		{"at bend", Route{{4, 8}, {4, 2}, {9, 2}}, 6, Point{4, 2}, 0},
		{"before start", Route{{4, 8}, {4, 2}}, -2, Point{4, 10}, 0},
		{"past end", Route{{4, 8}, {4, 2}, {9, 2}}, 13, Point{11, 2}, 1},
		{"repeated point", Route{{4, 8}, {4, 8}}, 0, Point{4, 8}, 0},
		{"diagonal", Route{{0, 0}, {6, 8}}, 5, Point{3, 4}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, i := tc.route.GetPointAtDistance(tc.distance)
			if *got != tc.want || i != tc.segment {
				t.Errorf("got %v on segment %d, want %v on segment %d", *got, i, tc.want, tc.segment)
			}
		})
	}
}
