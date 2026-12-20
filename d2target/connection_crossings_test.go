package d2target

import (
	"math"
	"slices"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestConnectionCrossings(t *testing.T) {
	line := func(id string, x1, y1, x2, y2 float64) Connection {
		c := *BaseConnection()
		c.ID = id
		c.Stroke = "#123456"
		c.Src, c.Dst = id+"-src", id+"-dst"
		c.Route = []*geo.Point{{X: x1, Y: y1}, {X: x2, Y: y2}}
		return c
	}
	horizontal := line("horizontal", 0, 50, 100, 50)
	vertical := line("vertical", 50, 0, 50, 100)
	arrow := horizontal
	arrow.DstArrow = TriangleArrowhead
	corner := *BaseConnection()
	corner.ID = "corner"
	corner.Stroke = horizontal.Stroke
	corner.BorderRadius = 30
	corner.Route = []*geo.Point{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 100}}
	highPriority := horizontal
	highPriority.ZIndex = 1
	invisible := vertical
	invisible.Opacity = 0
	unpainted := vertical
	unpainted.Stroke = ""
	// The 1px stroke inset moves the cubic endpoints to y=21. At t=1/4 and
	// t=3/4 its off-chord intersections are exactly y=65.4375.
	arch := line("arch", 0, 20, 100, 20)
	arch.IsCurve = true
	arch.Route = []*geo.Point{{X: 0, Y: 20}, {X: 0, Y: 100}, {X: 100, Y: 100}, {X: 100, Y: 20}}

	tangent := arch
	tangent.Route = []*geo.Point{{X: 0, Y: 20}, {X: 10, Y: 50}, {X: 25, Y: 80}, {X: 50, Y: 80}, {X: 75, Y: 80}, {X: 90, Y: 50}, {X: 100, Y: 20}}

	for _, tt := range []struct {
		name  string
		edges []Connection
		under int
		want  []geo.Point
	}{
		{"orthogonal", []Connection{horizontal, vertical}, 0, []geo.Point{{X: 50, Y: 50}}},
		{"z-index overrides declaration order", []Connection{highPriority, vertical}, 1, []geo.Point{{X: 50, Y: 50}}},
		{"two crossings on a cubic", []Connection{arch, line("rail", -10, 65.4375, 110, 65.4375)}, 0, []geo.Point{{X: 15.625, Y: 65.4375}, {X: 84.375, Y: 65.4375}}},
		{"shared endpoint", []Connection{horizontal, line("branch", 100, 50, 150, 100)}, 0, nil},
		{"T junction", []Connection{horizontal, line("branch", 50, 50, 50, 100)}, 0, nil},
		{"overlapping strokes", []Connection{horizontal, line("overlap", 20, 50, 120, 50)}, 0, nil},
		{"tangent to a cubic", []Connection{tangent, line("tangent", -10, 80, 110, 80)}, 0, nil},
		{"near miss", []Connection{arch, line("outside", -10, 85, 110, 85)}, 0, nil},
		{"near arrowhead", []Connection{arrow, line("neighbor", 93, 0, 93, 100)}, 0, nil},
		{"clear of rounded bend", []Connection{corner, line("neighbor", 95, -80, 95, 5)}, 0, nil},
		{"upper edge without stroke paint", []Connection{horizontal, unpainted}, 0, nil},
		{"invisible upper edge", []Connection{horizontal, invisible}, 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gaps := ConnectionCrossings(tt.edges, nil, false, nil)
			for i := range tt.edges {
				var want []geo.Point
				if i == tt.under {
					want = tt.want
				}
				var got []ConnectionGap
				if i < len(gaps) {
					got = gaps[i]
				}
				if len(got) != len(want) {
					t.Fatalf("gaps on %s = %v, want %v", tt.edges[i].ID, got, want)
				}
				for _, point := range want {
					found := slices.ContainsFunc(got, func(gap ConnectionGap) bool {
						return math.Hypot(gap.Center.X-point.X, gap.Center.Y-point.Y) < 0.5 && gap.Radius > tt.edges[i].StrokeWidth/2
					})
					if !found {
						t.Errorf("missing gap at %v on %s: %v", point, tt.edges[i].ID, got)
					}
				}
			}
		})
	}
}

func TestCrossingGapsLeaveVisibleStrokeBetweenTracks(t *testing.T) {
	line := func(x1, y1, x2, y2 float64) Connection {
		c := *BaseConnection()
		c.Stroke = "#123456"
		c.Route = []*geo.Point{{X: x1, Y: y1}, {X: x2, Y: y2}}
		return c
	}
	lower := line(0, 0, 160, 0)
	track := func(x float64) Connection { return line(x, -80, x, 80) }
	for _, tc := range []struct {
		name        string
		connections []Connection
		want        map[float64]float64
	}{
		{"eleven units apart", []Connection{lower, track(60), track(71)}, map[float64]float64{60: 4.5, 71: 4.5}},
		{"too close to separate", []Connection{lower, track(60), track(61)}, nil},
		{"coincident independent tracks", []Connection{lower, track(60), track(60), track(71)}, map[float64]float64{60: 4.5, 71: 4.5}},
		{"widely separated", []Connection{lower, track(60), track(95)}, map[float64]float64{60: 6, 95: 6}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ConnectionCrossings(tc.connections, nil, false, nil)[0]
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for _, gap := range got {
				want, ok := tc.want[math.Round(gap.Center.X)]
				if !ok || gap.Radius != want {
					t.Errorf("gap at %v = %v, want %v", gap.Center, gap.Radius, want)
				}
			}
		})
	}
}

// In #3502 the wide foreground stroke crosses w -> sw just three pixels
// before its rounded turn. A 10px gap radius erases nearly the entire bend.
func TestCrossingGapPreservesBend(t *testing.T) {
	back := *BaseConnection()
	back.Stroke, back.StrokeWidth, back.BorderRadius = "black", 1.5, 8
	back.Route = geo.Points{{X: 274, Y: 215}, {X: 274, Y: 277}, {X: 214, Y: 277}}
	front := back
	front.Route = geo.Points{{X: 214, Y: 266}, {X: 371, Y: 266}}
	for _, reverse := range []bool{false, true} {
		if reverse {
			slices.Reverse(back.Route)
		}
		for _, width := range []float64{4, 8} {
			front.StrokeWidth = width
			gaps := ConnectionCrossings([]Connection{back, front}, nil, false, nil)
			if len(gaps[0]) != 1 || len(gaps[1]) != 0 {
				t.Fatalf("reverse=%v width=%g: want one opening on the back stroke, got %v", reverse, width, gaps)
			}
			g := gaps[0][0]
			// Leave ink for at least the last half of the turn, and a visible
			// separation on either side of the crossing.
			if g.Center != (geo.Point{X: 274, Y: 266}) || g.Radius <= width/2 ||
				g.Center.Y+g.Radius > back.Route[1].Y-back.BorderRadius/2 {
				t.Errorf("reverse=%v width=%g: gap %v must separate the strokes without erasing the bend", reverse, width, g)
			}
		}
	}
}

func TestCrossingGapNearVertex(t *testing.T) {
	back := *BaseConnection()
	back.Stroke, back.BorderRadius = "black", 0
	front := back
	front.StrokeWidth = 4
	front.Route = geo.Points{{X: 50, Y: -50}, {X: 50, Y: 50}}
	for _, tc := range []struct {
		name     string
		route    geo.Points
		min, max float64
	}{
		{"sharp corner", geo.Points{{}, {X: 55}, {X: 55, Y: 40}}, 2, 4},
		{"corner just beyond gap", geo.Points{{}, {X: 61}, {X: 61, Y: 40}}, 5, 7},
		{"corner past waypoint", geo.Points{{}, {X: 51}, {X: 55}, {X: 55, Y: 40}}, 2, 4},
		{"no room", geo.Points{{}, {X: 51}, {X: 51, Y: 40}}, 0, 0},
		{"hidden by front stroke", geo.Points{{}, {X: 53}, {X: 53, Y: 40}}, 0, 0},
		{"collinear", geo.Points{{}, {X: 50}, {X: 51}, {X: 100}}, 10, 10},
		{"slight change of direction", geo.Points{{}, {X: 51}, {X: 100, Y: 1}}, 10, 10},
		{"distant bend", geo.Points{{}, {X: 80}, {X: 80, Y: 40}}, 10, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			back.Route = tc.route
			gaps := ConnectionCrossings([]Connection{back, front}, nil, false, nil)[0]
			if tc.max == 0 {
				if len(gaps) != 0 {
					t.Fatalf("want no opening, got %v", gaps)
				}
				return
			}
			if len(gaps) != 1 || gaps[0].Radius < tc.min || gaps[0].Radius > tc.max {
				t.Fatalf("got %v, want radius in [%g, %g]", gaps, tc.min, tc.max)
			}
		})
	}
}

func TestCrossingGapDoesNotCutFoldedRouteTwice(t *testing.T) {
	lower := *BaseConnection()
	lower.Stroke = "black"
	lower.BorderRadius = 0
	lower.Route = geo.Points{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 5}, {X: 0, Y: 5}}
	upper := lower
	upper.Route = geo.Points{{X: 50, Y: -50}, {X: 50, Y: 2}, {X: 85, Y: 2}}

	gaps := ConnectionCrossings([]Connection{lower, upper}, nil, false, nil)[0]
	if len(gaps) != 1 || math.Hypot(gaps[0].Center.X-50, gaps[0].Center.Y) > 1e-6 {
		t.Fatalf("expected one crossing on the first leg, got %v", gaps)
	}
	if r := gaps[0].Radius; r < 2 || r > 4 {
		t.Fatalf("gap radius %v must leave the 2-unit stroke centered at y=5 intact", r)
	}
}

func TestCoincidentCrossingsKeepDiscoveryOrder(t *testing.T) {
	// Two parallel strokes each cross the back route twice. Calculating
	// the same intersection from different segments can change the
	// accumulated distance by one floating-point step.
	gaps := []ConnectionGap{
		{Center: geo.Point{X: 10, Y: 20}, Radius: 5},
		{Center: geo.Point{X: 10, Y: 60}, Radius: 5},
		{Center: geo.Point{X: 10, Y: 20}, Radius: 7},
		{Center: geo.Point{X: 10, Y: 60}, Radius: 7},
	}
	locations := []locatedGap{
		{index: 0, distance: 20, maxRadius: 5},
		{index: 1, distance: 60, maxRadius: 5},
		{index: 2, distance: math.Nextafter(20, 0), maxRadius: 7},
		{index: 3, distance: 60, maxRadius: 7},
	}
	got := spaceCrossingGaps(gaps, locations, 2)
	if len(got) != 2 || got[0].Center.Y != 20 || got[1].Center.Y != 60 || got[0].Radius != 7 || got[1].Radius != 7 {
		t.Fatalf("expected the widest openings in discovery order, got %v", got)
	}
}

// The last leg in a grid passes from -62 to 33. A crossing at 18
// leaves exactly the five-pixel gap radius and a ten-pixel arrowhead.
// Interpolating the constant coordinate can change that decision.
func TestCrossingAtMarkerBoundary(t *testing.T) {
	for _, transpose := range []bool{false, true} {
		point := func(x, y float64) geo.Point {
			if transpose {
				return geo.Point{X: y, Y: x}
			}
			return geo.Point{X: x, Y: y}
		}
		leg := crossingRoute{points: []geo.Point{point(224, -62), point(224, 33)}, dstMarker: 10}
		for _, at := range []float64{1, 17.999, 18, 18.001} {
			across := []geo.Point{point(380, at), point(105, at)}
			for _, p := range []*geo.Point{properCrossing(leg.points, 0, across, 0), properCrossing(across, 0, leg.points, 0)} {
				if p == nil || *p != point(224, at) {
					t.Errorf("crossing = %v, want %v", p, point(224, at))
				}
				if p != nil && leg.touchesEndpoint(*p, 5) != (at >= 18) {
					t.Errorf("wrong marker clearance at %v", p)
				}
			}
		}
	}
}

// A pair of routes can leave the same grid port and share a rounded
// bend. Only one has a source arrowhead, so the visible shafts start
// at different points on the same slightly sloped line.
func TestSharedGridBend(t *testing.T) {
	a := *BaseConnection()
	a.Src, a.Dst, a.Stroke, a.StrokeWidth = "CDN", "App", "#123456", 1.5
	a.DstArrow = TriangleArrowhead
	a.Route = []*geo.Point{{X: 269, Y: 130}, {X: 129, Y: 129.5}, {X: 129, Y: 673}, {X: 249, Y: 673}}
	b := a
	b.SrcArrow = TriangleArrowhead
	b.Route = []*geo.Point{a.Route[0], a.Route[1], {X: 129, Y: 594.5}, {X: 169, Y: 595}}
	shapes := map[string]Shape{"CDN": {StrokeWidth: 1.5}, "App": {StrokeWidth: 1.5}}
	for _, edges := range [][]Connection{{a, b}, {b, a}} {
		for i, gaps := range ConnectionCrossings(edges, shapes, false, nil) {
			if len(gaps) != 0 {
				t.Fatalf("spurious crossing on edge %d at shared bend: %v", i, gaps)
			}
		}
	}
}

// The length of the strokes must not change the angular tolerance.
// A shallow crossing still cuts the line in both drawing directions.
func TestShallowCrossing(t *testing.T) {
	for _, scale := range []float64{.01, 1, 1e6} {
		a := []geo.Point{{X: -scale}, {X: scale}}
		for _, sign := range []float64{-1, 1} {
			for _, slope := range []float64{1e-14, 1e-7} {
				x := sign * scale
				b := []geo.Point{{X: -x, Y: -x * slope}, {X: x, Y: x * slope}}
				p := properCrossing(a, 0, b, 0)
				if (p != nil) != (slope == 1e-7) {
					t.Fatalf("scale %v, direction %v, slope %v: crossing %v", scale, sign, slope, p)
				}
			}
		}
	}
}
