package placement

import (
	"context"
	"math"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func prepareBands(t testing.TB, optim *sizedOptimizer, n *layoutgraph.Node) *optimizerScanTable {
	t.Helper()
	setup, _ := limits.NewOptimizationWorkGuard(context.Background(), "LocalOptimize", limits.MaxOptimizationWorkUnits)
	if err := optim.rebuildSpatialIndex(setup); err != nil {
		t.Fatal(err)
	}
	if !optim.unoccupied.prepare(optim, n) {
		t.Fatal("could not prepare candidate search")
	}
	return &optim.unoccupied.table
}

func TestScanBandsMatchPointSearch(t *testing.T) {
	r := rand.New(rand.NewSource(710))
	var directional, covered, unoccupied, shared int
	for trial := 0; trial < 300; trial++ {
		size := 4 + r.Intn(61)
		cell := float64([]int{9, 8, 10, 12, 25, 48}[trial%6])
		g, nodes := randomSpacingGraph(r, size, cell)
		for _, n := range nodes {
			n.Width = math.Round(n.Width)
			n.Height = math.Round(n.Height)
		}
		// Repeated occupancy, including the moving box and signed zero.
		nodes[0].TopLeft = geo.NewPoint(math.Copysign(0, -1), 0)
		nodes[1].TopLeft = geo.NewPoint(0, 0)
		optim := &sizedOptimizer{g: g, cellSize: cell}
		n := nodes[r.Intn(size)]
		if n.TopLeft == nil {
			n.TopLeft = geo.NewPoint(-2*cell, 3*cell)
		}
		table := prepareBands(t, optim, n)
		if !table.bandsReady {
			t.Fatalf("trial %d did not use scan bands cell=%v n=%v width=%v height=%v pad=%v", trial, cell, size, table.bands.width, table.bands.height, table.maxSafeDelta)
		}
		b := table.bands
		if b.directional != 0 {
			directional++
		}
		for j := 0; j < 200; j++ {
			rx := float64(b.baseX - 2 + r.Intn(b.width+4))
			ry := float64(b.baseY - 2 + r.Intn(b.height+4))
			if j == 0 {
				rx, ry = 0, 0
			}
			x, y := rx*cell, ry*cell
			want, ok := optim.unoccupied.evaluate(x, y)
			got, matched := b.query(table, x, y, rx, ry)
			if !ok || !matched || want != got {
				t.Fatalf("trial %d at %v,%v got %+v, scan %+v", trial, x, y, got, want)
			}
			if j == 0 && got.occupant == 0 {
				shared++
			}
			if got.occupied && got.occupant < 0 {
				covered++
			}
			if !got.occupied {
				unoccupied++
			}
		}
		optim.release()
	}
	if directional == 0 || covered == 0 || unoccupied == 0 || shared != 300 {
		t.Fatalf("coverage: directional %d covered %d free %d duplicate %d", directional, covered, unoccupied, shared)
	}
}

func TestScanBandsBoundaries(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 10
	var moving *layoutgraph.Node
	for i := 0; i < 64; i++ {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 50, 50)
		n.TopLeft = geo.NewPoint(-700, 0)
		g.AddNodeUnchecked(n)
		if i == 0 {
			moving = n
		}
	}
	end := g.Nodes[63]
	end.TopLeft = geo.NewPoint(0, 0)
	g.Connect(moving, end)
	optim := &sizedOptimizer{g: g, cellSize: g.CellSize}
	defer optim.release()
	table := prepareBands(t, optim, moving)
	if !table.bandsReady {
		t.Fatal("64 nodes should fit")
	}
	var lastHit bool
	for i := -140; i <= 70; i++ {
		rx := float64(i)
		got, ok := table.bands.query(table, rx*10, 0, rx, 0)
		want, good := optim.unoccupied.evaluate(rx*10, 0)
		if !ok || !good || got != want {
			t.Fatalf("x=%d: %+v vs %+v", i*10, got, want)
		}
		if rx == 1 && got.occupied && got.occupant < 0 {
			lastHit = true
		}
	}
	if !lastHit {
		t.Fatal("missed the highest bit")
	}
	if _, ok := table.bands.query(table, 0.5, 0, 0, 0); ok {
		t.Fatal("accepted a fractional coordinate")
	}
	// Include the endpoint marker just beyond the final band.
	end.TopLeft.X = 750
	if tbl := prepareBands(t, optim, moving); !tbl.bandsReady || tbl.bands.width != maxScanBands {
		t.Fatal("expected the full band width")
	}
	// Force fallback with the scratch area still warm.
	for _, x := range []float64{751, .5, 50000, math.Inf(1), math.NaN(), 1 << 29} {
		end.TopLeft.X = x
		if !optimizerIndexFinite(x) {
			end.TopLeft.X = 0
			end.Width = x
		}
		if prepareBands(t, optim, moving).bandsReady {
			t.Fatalf("unexpected bands for %v", x)
		}
		end.Width = 50
	}
	end.TopLeft.X = 0
	extra := layoutgraph.NewNode(65, 1, 1)
	extra.TopLeft = geo.NewPoint(0, 0)
	g.AddNodeUnchecked(extra)
	if prepareBands(t, optim, moving).bandsReady {
		t.Fatal("65 nodes should fall back")
	}
}

func BenchmarkCandidateGrid(b *testing.B) {
	g, nodes := randomSpacingGraph(rand.New(rand.NewSource(243)), 48, 50)
	for i, n := range nodes {
		n.Width = 100
		n.Height = 100
		n.TopLeft = geo.NewPoint(float64(i%8)*200, float64(i/8)*200)
	}
	for _, mode := range []string{"scan", "bands"} {
		b.Run(mode, func(b *testing.B) {
			optim := &sizedOptimizer{g: g, cellSize: g.CellSize}
			defer optim.release()
			table := prepareBands(b, optim, nodes[0])
			if !table.bandsReady {
				b.Fatal("expected an integer lattice")
			}
			var hits uint64
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				n := nodes[i%len(nodes)]
				var index *optimizerSpatialIndex
				if mode == "bands" {
					index = &optim.spatialIndex
				}
				table.buildWithMaxSafeDelta(n, optim.spatialIndex.maxSafeDelta, index)
				for j := 0; j < 64; j++ {
					rx := float64((i+j*5)%40 - 6)
					ry := float64((i+j*17)%31 - 4)
					var answer optimizerPointAnswer
					if table.bandsReady {
						answer, _ = table.bands.query(table, rx*50, ry*50, rx, ry)
					} else {
						answer, _ = optim.unoccupied.evaluate(rx*50, ry*50)
					}
					hits += answer.units
				}
			}
			if hits == 0 {
				b.Fatal("no work charged")
			}
		})
	}
}
