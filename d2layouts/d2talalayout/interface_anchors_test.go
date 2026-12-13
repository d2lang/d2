package d2talalayout

import (
	"bytes"
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileDefaultTALANatural(t *testing.T, ctx context.Context, dsl string) (*d2graph.Graph, map[string][2]float64, error) {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	engineName := "tala"
	var natural map[string][2]float64
	_, g, err := d2lib.Compile(ctx, dsl, &d2lib.CompileOptions{
		Ruler:  ruler,
		Layout: &engineName,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				natural = make(map[string][2]float64, len(g.Objects))
				for _, o := range g.Objects {
					if o != nil && !o.IsContainer() {
						natural[o.AbsID()] = [2]float64{o.Width, o.Height}
					}
				}
				return DefaultLayout(ctx, g)
			}, nil
		},
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
	})
	return g, natural, err
}

func TestInterfaceCandidateImprovesSafetyGate(t *testing.T) {
	t.Parallel()

	base := elasticQualitySnapshot{
		hardDefects: 0,
		nodeOv:      0,
		routeObs:    0,
		textOcc:     0,
		hidden:      0,
		intCross:    1,
		crossings:   1,
		diags:       0,
		escapes:     0,
		boxOv:       0,
		loops:       0,
		detour:      1.20,
		penalty:     4.0,
		area:        1_500_000,
	}

	cases := []struct {
		name string
		mod  func(*elasticQualitySnapshot)
		want bool
	}{
		{
			name: "eliminates crossing and detour with smaller area",
			mod: func(s *elasticQualitySnapshot) {
				s.intCross = 0
				s.crossings = 0
				s.detour = 0
				s.area = 1_350_000
			},
			want: true,
		},
		{
			name: "rejects new node overlap",
			mod: func(s *elasticQualitySnapshot) {
				s.intCross = 0
				s.crossings = 0
				s.detour = 0
				s.nodeOv = 1
				s.hardDefects = 1
			},
			want: false,
		},
		{
			name: "rejects new crossing",
			mod: func(s *elasticQualitySnapshot) {
				s.crossings = 2
				s.detour = 0
				s.penalty = 1.0
			},
			want: false,
		},
		{
			name: "rejects large detour spike for single crossing",
			mod: func(s *elasticQualitySnapshot) {
				s.intCross = 0
				s.crossings = 0
				s.detour = 2.0
			},
			want: false,
		},
		{
			name: "rejects excessive area growth",
			mod: func(s *elasticQualitySnapshot) {
				s.intCross = 0
				s.crossings = 0
				s.detour = 0
				s.area = 2_200_000
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cand := base
			tc.mod(&cand)
			if got := interfaceCandidateImproves(base, cand); got != tc.want {
				t.Fatalf("interfaceCandidateImproves = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInterfaceAnchorsWiiUHardwareArchitecture(t *testing.T) {
	t.Parallel()

	const dsl = `
ibm: IBM "Espresso" CPU {
  core0: IBM PowerPC "Broadway" Core 0
  core1: IBM PowerPC "Broadway" Core 1
  core2: IBM PowerPC "Broadway" Core 2

  rom: 16 KB ROM

  core0 -- core2

  rom -> core2
}

amd: AMD "Latte" GPU {
  mem: Memory & I/O Bridge
  dram: DRAM Controller
  edram: 32 MB EDRAM "MEM1"
  rom: 512 B SEEPROM

  sata: SATA IF
  exi: EXI

  gx: GX {
    3 MB 1T-SRAM
  }

  radeon: AMD Radeon R7xx "GX2"

  mem -- gx
  mem -- radeon

  rom -- mem

  mem -- sata
  mem -- exi

  dram -- sata
  dram -- exi
}

ddr3: 2 GB DDR3 RAM "MEM2"

amd.mem -- ddr3
amd.dram -- ddr3
amd.edram -- ddr3

ibm.core1 -- amd.mem

amd.exi -- RTC
`

	g1, nat1, err := compileDefaultTALANatural(t, t.Context(), dsl)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g1, lg, true); err != nil {
		t.Fatalf("translateGraph failed: %v", err)
	}
	metrics, err := quality.Inspect(t.Context(), lg)
	if err != nil {
		t.Fatalf("quality.Inspect failed: %v", err)
	}
	if metrics.NodeOverlaps != 0 || metrics.RouteObstructions != 0 || metrics.TextOcclusions != 0 {
		t.Fatalf("unexpected defects: overlaps=%d obstructions=%d occlusions=%d",
			metrics.NodeOverlaps, metrics.RouteObstructions, metrics.TextOcclusions)
	}
	if metrics.Crossings != 0 || metrics.InteriorCrossings != 0 {
		t.Fatalf("crossings = %.1f (interior=%d), want 0", metrics.Crossings, metrics.InteriorCrossings)
	}
	if metrics.Detour > 0.05 {
		t.Fatalf("detour = %.3f, want <= 0.05", metrics.Detour)
	}

	byID := make(map[string]*d2graph.Object, len(g1.Objects))
	for _, o := range g1.Objects {
		byID[o.AbsID()] = o
		if o.IsContainer() && o.LabelPosition != nil {
			pos := label.FromString(*o.LabelPosition)
			if pos == label.InsideBottomCenter || pos == label.OutsideBottomCenter {
				t.Fatalf("container %s title stranded at bottom: %s", o.AbsID(), *o.LabelPosition)
			}
		}
	}

	ddr3 := byID["ddr3"]
	if ddr3 == nil {
		t.Fatalf("missing ddr3 node")
	}
	if ddr3.Width <= nat1["ddr3"][0]+20 {
		t.Fatalf("expected ddr3 bus bar to stretch beyond natural width %.0f, got %.0f", nat1["ddr3"][0], ddr3.Width)
	}
	ibm := byID["ibm"]
	if ibm == nil {
		t.Fatalf("missing ibm container")
	}
	if ibm.Height > 305 || ibm.Width > 740 {
		t.Fatalf("expected compact 2x2 ibm container (<=740x305), got %.0fx%.0f", ibm.Width, ibm.Height)
	}
	radeon := byID["amd.radeon"]
	if radeon == nil {
		t.Fatalf("missing amd.radeon node")
	}
	if radeon.Height > nat1["amd.radeon"][1]+10 {
		t.Fatalf("expected amd.radeon mixed-cluster leaf height near natural %.0f, got %.0f", nat1["amd.radeon"][1], radeon.Height)
	}
	sata, dram := byID["amd.sata"], byID["amd.dram"]
	if sata != nil && dram != nil {
		sMidY := sata.TopLeft.Y + sata.Height/2
		dMidY := dram.TopLeft.Y + dram.Height/2
		if math.Abs(sMidY-dMidY) > 1.5 {
			t.Fatalf("expected amd.sata and amd.dram baseline-aligned, got midY %.1f vs %.1f", sMidY, dMidY)
		}
	}
	totalBends := 0
	for _, e := range g1.Edges {
		if len(e.Route) > 2 {
			totalBends += len(e.Route) - 2
		}
	}
	if totalBends > 5 {
		t.Fatalf("expected total bends <= 5, got %d", totalBends)
	}

	// Verify determinism across repeated default-seed runs.
	g2, _, err := compileDefaultTALANatural(t, t.Context(), dsl)
	if err != nil {
		t.Fatalf("second compile failed: %v", err)
	}
	if len(g1.Objects) != len(g2.Objects) {
		t.Fatalf("non-deterministic object count: %d vs %d", len(g1.Objects), len(g2.Objects))
	}
	for i := range g1.Objects {
		a, b := g1.Objects[i], g2.Objects[i]
		if a.AbsID() != b.AbsID() ||
			math.Abs(a.TopLeft.X-b.TopLeft.X) > 0.01 ||
			math.Abs(a.TopLeft.Y-b.TopLeft.Y) > 0.01 ||
			math.Abs(a.Width-b.Width) > 0.01 ||
			math.Abs(a.Height-b.Height) > 0.01 {
			t.Fatalf("non-deterministic placement for %s: (%.1f,%.1f %.1fx%.1f) vs (%.1f,%.1f %.1fx%.1f)",
				a.AbsID(), a.TopLeft.X, a.TopLeft.Y, a.Width, a.Height,
				b.TopLeft.X, b.TopLeft.Y, b.Width, b.Height)
		}
	}
}

func TestRectangularContainerTopCornerLabels(t *testing.T) {
	t.Parallel()

	const dsl = `
top_peer: External Peer
box: Subsystem {
  a: Alpha Service
  b: Beta Service
  c: Gamma Service
  a -- b -- c
}
top_peer -- box.b
`

	g, _, err := compileDefaultTALANatural(t, t.Context(), dsl)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	for _, o := range g.Objects {
		if o.AbsID() != "box" {
			continue
		}
		if o.LabelPosition == nil {
			t.Fatalf("box label position is nil")
		}
		pos := label.FromString(*o.LabelPosition)
		if pos != label.InsideTopCenter && pos != label.InsideTopLeft && pos != label.InsideTopRight {
			t.Fatalf("rectangular container box got label position %s, want top-inside slot", *o.LabelPosition)
		}
	}
}

// Every external endpoint also has an internal neighbor, and every external
// route in the original drawing takes at most one bend. The A--A wire crosses
// both wires from C despite all three routes being Manhattan shortest paths.
func TestInterfaceAnchorsDirectCrossings(t *testing.T) {
	t.Parallel()

	const dsl = `
App {
  A -- B -- C -- D -- E
}
Store {
  A -- B
}
App.C -- Store.B
App.C -- Store.A
App.A -- Store.A
App.E -- Store.A
`
	var g *d2graph.Graph
	var first []byte
	for _, workers := range []int{1, 2, 3, 4, 5} {
		g = compileAuditD2Graph(t, dsl)
		if err := Layout(t.Context(), g, &Options{MaxConcurrency: workers}); err != nil {
			t.Fatal(err)
		}
		got := snapshotD2Graph(t, g).serialized
		if first != nil && !bytes.Equal(first, got) {
			t.Fatalf("interface placement changed with %d workers", workers)
		}
		first = got
	}
	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
		t.Fatal(err)
	}
	metrics, err := quality.Inspect(t.Context(), lg)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.InteriorCrossings != 0 || metrics.NodeOverlaps != 0 || metrics.RouteObstructions != 0 || metrics.TextOcclusions != 0 {
		t.Fatalf("expected a clear drawing without through-crossings, got %+v", metrics)
	}
}
