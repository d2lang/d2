package d2grid

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridSizedSpans(t *testing.T) {
	for _, order := range []string{"title; a; b; c; d; fitBar", "d; b; fitBar; title; c; a"} {
		g := mapGraph(t, order+`
layout: grid {
  gap: 10
  widths: fit fit 2 1
  heights: 1 1 2
  map: |
    title   title   title title
    a       b       c     d
    fitBar  fitBar  _     _
  |
}`)
		cells := g.Root.Children
		cells["a"].Width, cells["b"].Width = 20, 40
		cells["fitbar"].Width = 100
		cells["title"].Width = 420
		gd, err := layoutGrid(g, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// The fitted pair needs 90 px plus its gap, so each column gains
		// 15. The title needs 300 more after subtracting all three gaps.
		if gd.width != 420 || gd.height != 180 {
			t.Fatalf("got grid %gx%g", gd.width, gd.height)
		}
		for id, want := range map[string][4]float64{
			"title":  {0, 0, 420, 40},
			"a":      {0, 50, 35, 40},
			"b":      {45, 50, 55, 40},
			"c":      {110, 50, 200, 40},
			"d":      {320, 50, 100, 40},
			"fitbar": {0, 100, 100, 80},
		} {
			o := cells[id]
			if got := [4]float64{o.TopLeft.X, o.TopLeft.Y, o.Width, o.Height}; got != want {
				t.Errorf("%s = %v, want %v", id, got, want)
			}
		}
	}
}

func TestGridSizingHolesAndColumnFlow(t *testing.T) {
	g := mapGraph(t, `layout: grid {widths: 1 fit 2; heights: equal; gap: 0; map: |
  a _ b
  _ _ _
  c _ _
|}`)
	gd, err := layoutGrid(g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gd.width != 280 || gd.height != 120 || g.Root.Children["b"].TopLeft.X != 120 || g.Root.Children["c"].TopLeft.Y != 80 {
		t.Fatal("a fitted hole needs a natural size and an equal row of holes gets its share")
	}
	g = mapGraph(t, `layout: grid {flow: column; heights: 2 1; widths: 1 1 2; gap: 0}
a; b; c; d; e`)
	gd, err = layoutGrid(g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gd.width != 320 || gd.height != 120 || g.Root.Children["b"].TopLeft.Y != 80 || g.Root.Children["e"].TopLeft.X != 160 {
		t.Fatal("column flow did not use inferred dimensions")
	}
}

func TestGridSizingRejectsInvalidGraph(t *testing.T) {
	for _, bad := range []*d2graph.GridSizing{
		{Widths: d2graph.GridTracks{1, 1, 1}},
		{Heights: d2graph.GridTracks{2}},
		{Widths: d2graph.GridTracks{-1, 0}},
		{Padding: new(-1)},
		{Widths: d2graph.GridTracks{1, math.MaxInt32}},
	} {
		g := mapGraph(t, "layout: grid {columns: 2}; a; b")
		g.Root.GridSizing = bad
		if _, err := layoutGrid(g, nil, nil); err == nil {
			t.Fatalf("invalid grid sizing accepted: %+v", bad)
		}
	}
	g := mapGraph(t, "layout: grid {columns: 2; flow: column}; a; b")
	// Older serialized dynamic grids have no explicit layout mode.
	g.Root.Layout = nil
	g.Root.GridSizing = &d2graph.GridSizing{Widths: d2graph.GridTracks{1, 2}}
	if _, err := layoutGrid(g, nil, nil); err == nil {
		t.Fatal("cannot size a serialized dynamic grid as a fixed grid")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := PlaceCells(ctx, g, nil, CrossLinks{}, nil); err != context.Canceled {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestGridTracksKeepContentAndRatios(t *testing.T) {
	// Random disjoint bars on different rows exercise overlapping size
	// constraints, holes, fitted tracks, and non-divisible final sizes.
	rng := rand.New(rand.NewPCG(42, 918))
	for trial := range 1000 {
		n, gap := 2+rng.IntN(14), rng.IntN(30)
		shares := make(d2graph.GridTracks, n)
		for i := range shares {
			shares[i] = rng.IntN(5)
		}
		gd := gridDiagram{columns: n, rows: 5, mapped: &mappedGrid{}}
		for r := range gd.rows {
			for start := 0; start < n; {
				count := 1 + rng.IntN(n-start)
				if rng.IntN(5) != 0 {
					gd.mapped.areas = append(gd.mapped.areas, d2graph.GridArea{Row: r, Rows: 1, Column: start, Columns: count})
					gd.objects = append(gd.objects, &d2graph.Object{Box: &geo.Box{Width: float64(1 + rng.IntN(400)), Height: 40}})
				}
				start += count
			}
		}
		tracks, base := gd.measureTracks(n, gap, true, shares)
		slices.Reverse(gd.objects)
		slices.Reverse(gd.mapped.areas)
		if again, _ := gd.measureTracks(n, gap, true, shares); !slices.Equal(tracks, again) {
			t.Fatalf("trial %d depends on declaration order", trial)
		}
		for _, extra := range []float64{0, 1, 2, 37, 1033} {
			offsets, _ := gd.growth(extra, n, shares, base, true)
			if offsets == nil {
				offsets = make([]float64, n+1)
			}
			var weight, total float64
			for i, track := range tracks {
				if shares[i] > 0 {
					weight += float64(shares[i])
					total += track.end - track.start + offsets[i+1] - offsets[i]
				} else if offsets[i] != offsets[i+1] {
					t.Fatalf("trial %d changed fitted track %d", trial, i)
				}
			}
			if weight != 0 && total != base+extra {
				t.Fatalf("trial %d distributed %g of %g", trial, total, base+extra)
			}
			for i, track := range tracks {
				if shares[i] == 0 {
					continue
				}
				want := total * float64(shares[i]) / weight
				got := track.end - track.start + offsets[i+1] - offsets[i]
				if math.Abs(got-want) >= 1 {
					t.Fatalf("trial %d lost ratio of track %d: got %g want %g", trial, i, got, want)
				}
			}
			for i, o := range gd.objects {
				a := gd.mapped.areas[i]
				end := a.Column + a.Columns
				got := tracks[end-1].end + offsets[end] - tracks[a.Column].start - offsets[a.Column]
				if got < o.Width {
					t.Fatalf("trial %d, %v+%g: span %+v width %g below minimum %g", trial, shares, extra, a, got, o.Width)
				}
			}
		}
	}
}

func TestGridHugeSparseShares(t *testing.T) {
	// Occupied storage should track the number of axes and actual children.
	g := mapGraph(t, "layout: grid {rows: 100; widths: "+strings.Repeat("1 ", d2graph.MaxGridDimension)+"}; tiny")
	gd, err := layoutGrid(g, nil, nil)
	if err != nil || gd.width != 80*10000+DEFAULT_GAP*9999 {
		t.Fatalf("largest legal sparse matrix: %v, %v", gd, err)
	}
}

func TestGridAdjacentGap(t *testing.T) {
	a, b := &d2graph.Object{}, &d2graph.Object{}
	for _, test := range []struct{ first, last, next, want int }{
		{0, 0, 1, 1}, {0, 2, 3, 3}, {2, 4, 5, 5},
		{0, 1, 3, 0}, {1, 3, 2, 0}, {0, 0, 0, 0},
	} {
		axis := axisTracks{slots: map[*d2graph.Object]cellSlot{
			a: {track: test.first, last: test.last},
			b: {track: test.next, last: test.next},
		}}
		if got, back := axis.adjacentGap(a, b), axis.adjacentGap(b, a); got != test.want || back != test.want {
			t.Errorf("tracks %d..%d and %d gave gaps %d and %d, want %d in both directions", test.first, test.last, test.next, got, back, test.want)
		}
	}
}
