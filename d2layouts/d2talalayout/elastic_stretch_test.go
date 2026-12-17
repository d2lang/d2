package d2talalayout

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileWithTALA(t *testing.T, ctx context.Context, dsl string, seed int64) (*d2graph.Graph, map[string][2]float64, error) {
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
				return Layout(ctx, g, &Options{Seeds: []int64{seed}})
			}, nil
		},
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return RouteEdges, nil },
	})
	return g, natural, err
}

func TestElasticStretchImprovesSafetyGate(t *testing.T) {
	t.Parallel()

	base := elasticQualitySnapshot{
		hardDefects: 0,
		nodeOv:      0,
		routeObs:    0,
		textOcc:     0,
		hidden:      2,
		intCross:    2,
		crossings:   3,
		diags:       0,
		crowded:     2,
		escapes:     0,
		boxOv:       0,
		loops:       0,
		detour:      1.0,
		penalty:     6.5,
		area:        100000,
	}

	cases := []struct {
		name string
		mod  func(*elasticQualitySnapshot)
		want bool
	}{
		{
			name: "strict routing win accepted",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 5.0
				s.intCross = 1
				s.hidden = 1
			},
			want: true,
		},
		{
			name: "rejects new text occlusion",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 2.0
				s.textOcc = 1
			},
			want: false,
		},
		{
			name: "rejects new node overlap",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 2.0
				s.nodeOv = 1
			},
			want: false,
		},
		{
			name: "rejects new container escape",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 2.0
				s.escapes = 1
			},
			want: false,
		},
		{
			name: "rejects new diagonal",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 2.0
				s.diags = 1
			},
			want: false,
		},
		{
			name: "rejects higher penalty without removing diagonal",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 7.0
				s.crowded = 0
				s.detour = 0.0
			},
			want: false,
		},
		{
			name: "rejects new hidden terminal",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 1.0
				s.hidden = 3
			},
			want: false,
		},
		{
			name: "rejects NaN area",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 2.0
				s.area = math.NaN()
			},
			want: false,
		},
		{
			name: "rejects runaway area bloat against original baseline",
			mod: func(s *elasticQualitySnapshot) {
				s.penalty = 2.0
				s.area = 170000 // > 1.65 * 100000
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cand := base
			tc.mod(&cand)
			if got := elasticStretchImproves(base.area, base, cand); got != tc.want {
				t.Fatalf("elasticStretchImproves = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestElasticStretchConnectedContainers(t *testing.T) {
	t.Parallel()

	const dsl = `
resource_layer: "Resource layer" {
  datasets: "External datasets" {shape: cloud}
  mturks: "Mechanical turk" {shape: person}
}
knowledge_layer: "Knowledge layer" {
  downloading: "Downloading" {shape: step}
  parsing: "Parsing" {shape: step}
  mapping: "Mapping" {shape: step}
  downloading -> parsing -> mapping
}
value_layer: "Value layer" {
  download_cache: "Download cache" {shape: document}
  parsed_data: "Parsed data cache" {shape: stored_data}
  mapped_data: "Mapped data storage" {shape: stored_data}
}
communication_layer: "Communication layer" {
  api: "Quart API" {shape: package}
  websockets: "WebSocket server" {shape: package}
  graphql: "GraphQL" {shape: package}
}
presentation_layer: "Presentation layer" {
  future_medium: "Future other medium" {shape: package}
  website: "Website" {shape: package}
}
resource_layer.datasets -> knowledge_layer.downloading
knowledge_layer.downloading -> value_layer.download_cache
knowledge_layer.parsing <- value_layer.download_cache
knowledge_layer.parsing -> value_layer.parsed_data
knowledge_layer.mapping <- value_layer.parsed_data
knowledge_layer.mapping <-> resource_layer.mturks
knowledge_layer.mapping -> value_layer.mapped_data
communication_layer.api <-> value_layer.mapped_data
communication_layer.graphql <-> value_layer.mapped_data
communication_layer.websockets <-> value_layer.mapped_data
communication_layer.api <-> presentation_layer.website
communication_layer.api <-> presentation_layer.future_medium
communication_layer.graphql <-> presentation_layer.future_medium
communication_layer.websockets <-> presentation_layer.future_medium
`
	g, natural, err := compileWithTALA(t, t.Context(), dsl, 0)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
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
	if metrics.HiddenTerminals != 0 {
		t.Fatalf("hiddenTerminals = %d, want 0", metrics.HiddenTerminals)
	}
	if metrics.InteriorCrossings > 1 {
		t.Fatalf("interiorCrossings = %d, want <= 1", metrics.InteriorCrossings)
	}
	if metrics.Crossings > 1 {
		t.Fatalf("crossings = %.1f, want <= 1", metrics.Crossings)
	}
	// Elastic stretching should expand the stressed mapped_data hub to open
	// separated ports instead of letting compact 44px faces crowd routes.
	var mappedDataStretched bool
	posY := make(map[string]float64)
	for _, o := range g.Objects {
		if o.IsContainer() {
			posY[o.AbsID()] = o.TopLeft.Y
			continue
		}
		if o.AbsID() == "value_layer.mapped_data" {
			if nat, ok := natural[o.AbsID()]; ok && o.Height > nat[1]+20 {
				mappedDataStretched = true
			}
		}
	}
	if !mappedDataStretched {
		t.Fatalf("expected value_layer.mapped_data to elastically stretch height for multi-port routing")
	}
	// The ingest stack should progress cleanly top-to-bottom.
	if !(posY["resource_layer"] < posY["knowledge_layer"] &&
		posY["knowledge_layer"] < posY["value_layer"]) {
		t.Fatalf("expected top-to-bottom ingest stack (resource < knowledge < value), got Y=%v", posY)
	}
}

func TestElasticStretchLeavesCleanAndAuthoredNodesUntouched(t *testing.T) {
	t.Parallel()

	const cleanDSL = `a -> b -> c`
	g, natural, err := compileWithTALA(t, t.Context(), cleanDSL, 1)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	for _, o := range g.Objects {
		if o.IsContainer() {
			continue
		}
		nat := natural[o.AbsID()]
		if math.Abs(o.Width-nat[0]) > 1 || math.Abs(o.Height-nat[1]) > 1 {
			t.Fatalf("clean node %s resized from %.0fx%.0f to %.0fx%.0f", o.AbsID(), nat[0], nat[1], o.Width, o.Height)
		}
	}

	const authoredDSL = `
hub: {width: 140; height: 70}
a -> hub
b -> hub
c -> hub
d -> hub
hub -> e
hub -> f
`
	g2, _, err := compileWithTALA(t, t.Context(), authoredDSL, 1)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	for _, o := range g2.Objects {
		if o.AbsID() == "hub" {
			if o.Width != 140 || o.Height != 70 {
				t.Fatalf("authored hub resized to %.0fx%.0f, want 140x70", o.Width, o.Height)
			}
		}
	}
}

// The elastic stretch grows shapes to space out the ends of their
// connections, which a layout that keeps the shapes' sizes does not.
func TestTheElasticStretchKeepsShapeSizesWhenTold(t *testing.T) {
	t.Parallel()

	_, input, current := selectedSeed(t, t.Context(), "a -> hub\nb -> hub\nc -> hub\nd -> hub\nhub -> e\nhub -> f\n")
	if plan, err := planElasticStretch(t.Context(), input, current); err != nil || plan == nil {
		t.Fatalf("no stretch planned (%v), so the test checks nothing", err)
	}
	if plan, err := planElasticStretch(placement.KeepShapeSizes(t.Context()), input, current); err != nil || plan != nil {
		t.Errorf("planned a stretch (%v) for a layout that keeps the shapes' sizes", err)
	}
}

func TestElasticStretchDeterministicAndCancellable(t *testing.T) {
	t.Parallel()

	const dsl = `
a: {
  x; y; z
}
b: {
  p; q; r
}
a.x <-> b.p
a.y <-> b.p
a.z <-> b.p
a.x <-> b.q
a.z <-> b.r
`
	g1, _, err := compileWithTALA(t, t.Context(), dsl, 1)
	if err != nil {
		t.Fatalf("run 1 failed: %v", err)
	}
	g2, _, err := compileWithTALA(t, t.Context(), dsl, 1)
	if err != nil {
		t.Fatalf("run 2 failed: %v", err)
	}
	if len(g1.Objects) != len(g2.Objects) {
		t.Fatalf("object count mismatch: %d vs %d", len(g1.Objects), len(g2.Objects))
	}
	for i := range g1.Objects {
		o1, o2 := g1.Objects[i], g2.Objects[i]
		if o1.TopLeft.X != o2.TopLeft.X || o1.TopLeft.Y != o2.TopLeft.Y || o1.Width != o2.Width || o1.Height != o2.Height {
			t.Fatalf("non-deterministic geometry for %s: (%.0f,%.0f %.0fx%.0f) vs (%.0f,%.0f %.0fx%.0f)",
				o1.AbsID(), o1.TopLeft.X, o1.TopLeft.Y, o1.Width, o1.Height, o2.TopLeft.X, o2.TopLeft.Y, o2.Width, o2.Height)
		}
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := compileWithTALA(t, canceled, dsl, 1); err == nil {
		t.Fatalf("expected error on cancelled context")
	}
}
