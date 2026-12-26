package d2layouts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/d2layouts/nestedhints"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

func TestLegacySequenceGraph(t *testing.T) {
	t.Parallel()
	// A graph loaded from pre-1.0 data can bypass the source compiler.
	g := compileLayoutTestGraph(t, "a -> b")
	g.Root.Shape.Value = d2target.ShapeSequenceDiagram
	err := LayoutNested(t.Context(), g, NestedGraphInfo(g.Root), rowLayout, DefaultRouter)
	if err == nil || !strings.Contains(err.Error(), "layout: sequence") {
		t.Fatalf("expected a sequence migration error, got %v", err)
	}
}

func TestNestedSequenceContainerShape(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		shape, title string
		tab          bool
	}{
		{"package", "Checkout", true},
		{"package", "What happens first?", false},
		{"package", "", false},
		{"diamond", "Checkout", false},
	} {
		t.Run(tc.shape+"/"+tc.title, func(t *testing.T) {
			g := compileLayoutTestGraph(t, fmt.Sprintf(`layout: grid {columns: 1}
panel: %q {
  shape: %s
  layout: sequence
  Shop -> Bank: Request
  Bank -> Shop: Approved
  Shop -> Bank: Pay
}`, tc.title, tc.shape))
			ruler, err := textmeasure.NewRuler()
			if err != nil {
				t.Fatal(err)
			}
			if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
				t.Fatal(err)
			}
			if err := LayoutNested(t.Context(), g, NestedGraphInfo(g.Root), rowLayout, DefaultRouter); err != nil {
				t.Fatal(err)
			}
			panel := g.Root.Children["panel"]
			body := panel.LayoutInnerBox()
			titleBottom := panel.GetLabelTopLeft().Y + float64(panel.LabelDimensions.Height)
			if panel.HasLabel() && (titleBottom <= body.TopLeft.Y) != tc.tab {
				t.Errorf("title ends at %g, body starts at %g, expected title in tab: %v", titleBottom, body.TopLeft.Y, tc.tab)
			}
			for _, actor := range panel.ChildrenArray {
				if !body.Contains(actor.TopLeft) || !body.Contains(geo.NewPoint(actor.TopLeft.X+actor.Width, actor.TopLeft.Y+actor.Height)) ||
					panel.HasLabel() && actor.TopLeft.Y <= titleBottom {
					t.Errorf("%s overlaps the frame or its title", actor.ID)
				}
			}
			for _, edge := range g.Edges {
				for _, p := range edge.Route {
					if !body.Contains(p) {
						t.Errorf("%s leaves the frame at %v", edge.AbsID(), p)
					}
				}
			}
			diagram, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !diagram.HasShape(func(s d2target.Shape) bool {
				return s.ID == "panel" && s.Type == tc.shape && s.SequenceRole == "container" && s.StrokeWidth > 0
			}) {
				t.Fatalf("missing visible %s frame", tc.shape)
			}
		})
	}
}

func TestExtractSubgraphsMatchesSequentialExtraction(t *testing.T) {
	t.Parallel()
	input := `
gridA: {
  layout: grid {columns: 2; flow: column}
  a -> b -> c
}
sequenceB: {
  layout: sequence
  x -> y: request
}
ordinary: {
  inner: {
    layout: grid {rows: 1}
    p -> q
  }
}
gridA.c -> sequenceB.x
ordinary.inner.q -> gridA.a
noteA: {
  near: center-right
  n1 -> n2
}
noteB: {
  near: bottom-right
  m1 -> m2
}
noteA.n2 -> noteB.m1
`

	sequentialGraph := compileLayoutTestGraph(t, input)
	sequentialSpecs := collectNestedExtractions(sequentialGraph)
	sequential := make(map[string]extractionSignature, len(sequentialSpecs))
	for _, spec := range sequentialSpecs {
		id := spec.container.AbsID()
		nestedGraph, externalEdges, externalEdgeIDs := extractSubgraph(spec.container, spec.includeSelf)
		sequential[id] = makeExtractionSignature(nestedGraph, externalEdges, externalEdgeIDs)
	}

	batchedGraph := compileLayoutTestGraph(t, input)
	batchedSpecs := collectNestedExtractions(batchedGraph)
	batchedExtractions := extractSubgraphs(batchedGraph, batchedSpecs).extractions
	batched := make(map[string]extractionSignature, len(batchedSpecs))
	for _, spec := range batchedSpecs {
		extraction := batchedExtractions[spec.container]
		batched[spec.container.AbsID()] = makeExtractionSignature(extraction.nestedGraph, extraction.externalEdges, extraction.externalEdgeIDs)
	}

	if got, want := graphMembershipSignature(batchedGraph), graphMembershipSignature(sequentialGraph); !reflect.DeepEqual(got, want) {
		t.Fatalf("remaining parent graph differs:\n got: %#v\nwant: %#v", got, want)
	}
	if !reflect.DeepEqual(batched, sequential) {
		t.Fatalf("extractions differ:\n got: %#v\nwant: %#v", batched, sequential)
	}
}

func TestLayoutNestedBatchRollsBackLaterSiblingsOnError(t *testing.T) {
	t.Parallel()
	input := `
base
first: {
  near: center-right
  a -> b
}
middle
second: {
  layout: grid {columns: 1; flow: column}
  c -> d
}
third: {
  near: bottom-right
  e -> f
}
last
first.b -> second.c
base -> second.d
first.b -> third.e
base -> third.f
`
	wantErr := errors.New("injected layout failure")
	failingLayout := func(context.Context, *d2graph.Graph) error {
		return wantErr
	}
	ctx := log.WithDefault(context.Background())

	batchedGraph := compileLayoutTestGraph(t, input)
	batchedTracked := trackLayoutObjects(batchedGraph)
	err := LayoutNested(ctx, batchedGraph, GraphInfo{}, failingLayout, DefaultRouter)
	if !errors.Is(err, wantErr) {
		t.Fatalf("batched LayoutNested error = %v, want %v", err, wantErr)
	}
	got := layoutErrorState(batchedGraph, batchedTracked)

	sequentialGraph := compileLayoutTestGraph(t, input)
	sequentialTracked := trackLayoutObjects(sequentialGraph)
	restoreOrder := SaveOrder(sequentialGraph)
	specs := collectNestedExtractions(sequentialGraph)
	if len(specs) < 2 {
		t.Fatalf("test needs at least two nested diagrams, got %d", len(specs))
	}
	first := specs[0]
	nestedGraph, _, _ := extractSubgraph(first.container, first.includeSelf)
	nestedInfo := first.graphInfo
	if first.graphInfo.IsConstantNear {
		nestedInfo = GraphInfo{}
		first.container.NearKey = nil
	}
	err = LayoutNested(ctx, nestedGraph, nestedInfo, failingLayout, DefaultRouter)
	if !errors.Is(err, wantErr) {
		t.Fatalf("sequential reference error = %v, want %v", err, wantErr)
	}
	restoreOrder()
	want := layoutErrorState(sequentialGraph, sequentialTracked)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("batched error state differs from sequential extraction:\n got: %#v\nwant: %#v", got, want)
	}
}

type layoutErrorGraphState struct {
	parent  graphMembership
	objects []string
}

func trackLayoutObjects(g *d2graph.Graph) map[string]*d2graph.Object {
	tracked := make(map[string]*d2graph.Object, len(g.Objects))
	for _, obj := range g.Objects {
		tracked[obj.AbsID()] = obj
	}
	return tracked
}

func layoutErrorState(parentGraph *d2graph.Graph, tracked map[string]*d2graph.Object) layoutErrorGraphState {
	state := layoutErrorGraphState{parent: graphMembershipSignature(parentGraph)}
	ids := make([]string, 0, len(tracked))
	for id := range tracked {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, originalID := range ids {
		obj := tracked[originalID]
		parentID := "<nil>"
		if obj.Parent != nil {
			parentID = obj.Parent.AbsID()
		}
		var children []string
		for _, child := range obj.ChildrenArray {
			children = append(children, child.AbsID())
		}
		var graphObjects, graphEdges []string
		for _, graphObject := range obj.Graph.Objects {
			graphObjects = append(graphObjects, graphObject.AbsID())
		}
		for _, graphEdge := range obj.Graph.Edges {
			graphEdges = append(graphEdges, graphEdge.AbsID())
		}
		state.objects = append(state.objects, fmt.Sprintf(
			"%s current=%s parent=%s parentGraph=%t rootLevel=%d nearNil=%t children=%v graphObjects=%v graphEdges=%v",
			originalID,
			obj.AbsID(),
			parentID,
			obj.Graph == parentGraph,
			obj.Graph.RootLevel,
			obj.NearKey == nil,
			children,
			graphObjects,
			graphEdges,
		))
	}
	return state
}

type graphMembership struct {
	objects      []string
	edges        []string
	rootChildren []string
}

type extractionSignature struct {
	graphMembership
	externalEdgeCount int
	externalIDs       []string
}

func graphMembershipSignature(g *d2graph.Graph) graphMembership {
	signature := graphMembership{}
	for _, obj := range g.Objects {
		signature.objects = append(signature.objects, obj.AbsID())
	}
	for _, edge := range g.Edges {
		signature.edges = append(signature.edges, edge.AbsID())
	}
	for _, obj := range g.Root.ChildrenArray {
		signature.rootChildren = append(signature.rootChildren, obj.AbsID())
	}
	return signature
}

func makeExtractionSignature(g *d2graph.Graph, externalEdges []*d2graph.Edge, externalEdgeIDs []edgeIDs) extractionSignature {
	signature := extractionSignature{
		graphMembership:   graphMembershipSignature(g),
		externalEdgeCount: len(externalEdges),
	}
	for _, ids := range externalEdgeIDs {
		signature.externalIDs = append(signature.externalIDs, ids.srcID+" -> "+ids.dstID)
	}
	return signature
}

func compileLayoutTestGraph(tb testing.TB, input string) *d2graph.Graph {
	tb.Helper()
	g, _, err := d2compiler.Compile("index.d2", strings.NewReader(input), nil)
	if err != nil {
		tb.Fatal(err)
	}
	return g
}

func nestedPartitionSource(diagrams, children int) string {
	var out strings.Builder
	for diagram := 0; diagram < diagrams; diagram++ {
		fmt.Fprintf(&out, "g%d: {\n  layout: grid {columns: 2; flow: column}\n", diagram)
		for child := 0; child < children; child++ {
			fmt.Fprintf(&out, "  n%d\n", child)
			if child > 0 {
				fmt.Fprintf(&out, "  n%d -> n%d\n", child-1, child)
			}
		}
		out.WriteString("}\n")
		if diagram > 0 {
			fmt.Fprintf(&out, "g%d.n%d -> g%d.n0\n", diagram-1, children-1, diagram)
		}
	}
	return out.String()
}

var layoutBenchmarkGraphSink *d2graph.Graph

func BenchmarkNestedSubgraphPartition(b *testing.B) {
	for _, diagrams := range []int{8, 32, 128} {
		input := nestedPartitionSource(diagrams, 4)
		b.Run(fmt.Sprintf("diagrams-%d", diagrams), func(b *testing.B) {
			b.Run("sequential", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					g := compileLayoutTestGraph(b, input)
					specs := collectNestedExtractions(g)
					b.StartTimer()
					for _, spec := range specs {
						extractSubgraph(spec.container, spec.includeSelf)
					}
				}
			})
			b.Run("one-pass", func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					g := compileLayoutTestGraph(b, input)
					specs := collectNestedExtractions(g)
					b.StartTimer()
					extractSubgraphs(g, specs)
				}
			})
		})
	}
}

func BenchmarkLayoutNestedPartitions(b *testing.B) {
	ctx := log.WithDefault(context.Background())
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		b.Fatal(err)
	}
	for _, diagrams := range []int{8, 32, 128} {
		input := nestedPartitionSource(diagrams, 4)
		b.Run(fmt.Sprintf("diagrams-%d", diagrams), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				g := compileLayoutTestGraph(b, input)
				if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
					b.Fatal(err)
				}
				if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				if err := LayoutNested(ctx, g, GraphInfo{}, rowLayout, DefaultRouter); err != nil {
					b.Fatal(err)
				}
				layoutBenchmarkGraphSink = g
			}
		})
	}
}

func TestExtractAsNestedGraphPreservesTheme(t *testing.T) {
	g := compileLayoutTestGraph(t, "box: {a -> b}")
	if err := g.ApplyTheme(d2themescatalog.Origami.ID); err != nil {
		t.Fatal(err)
	}
	nested := g.ExtractAsNestedGraph(g.Root.Children["box"])
	if nested.Theme == nil || *nested.Theme != *g.Theme || nested.Theme == g.Theme {
		t.Fatal("nested graph needs an independent copy of the board theme")
	}
}

func TestExtractSubgraphsPreservesIndependentConfigData(t *testing.T) {
	for _, batched := range []bool{false, true} {
		t.Run(fmt.Sprintf("batched=%t", batched), func(t *testing.T) {
			g := compileLayoutTestGraph(t, `grid: {layout: grid {columns: 1; flow: column}; a -> b}
note: {near: top-left; c -> d}`)
			data := map[string]interface{}{
				"tala-seeds": []interface{}{"7", "11"},
				"metadata":   map[string]interface{}{"name": "original"},
			}
			g.Data = map[string]interface{}{
				"tala-seeds": []interface{}{"7", "11"},
				"metadata":   map[string]interface{}{"name": "original"},
			}
			if err := g.ApplyTheme(d2themescatalog.Origami.ID); err != nil {
				t.Fatal(err)
			}
			specs := collectNestedExtractions(g)
			var graphs []*d2graph.Graph
			if batched {
				batch := extractSubgraphs(g, specs)
				for _, spec := range specs {
					graphs = append(graphs, batch.extractions[spec.container].nestedGraph)
				}
			} else {
				for _, spec := range specs {
					nested, _, _ := extractSubgraph(spec.container, spec.includeSelf)
					graphs = append(graphs, nested)
				}
			}
			for _, graph := range graphs {
				if graph.Theme == nil || *graph.Theme != *g.Theme || graph.Theme == g.Theme {
					t.Fatal("nested graph needs an independent copy of the board theme")
				}
				if !reflect.DeepEqual(graph.Data, data) {
					t.Fatalf("nested data = %#v, want %#v", graph.Data, data)
				}
				graph.Data["tala-seeds"].([]interface{})[0] = "changed"
				graph.Data["metadata"].(map[string]interface{})["name"] = "changed"
			}
			if !reflect.DeepEqual(g.Data, data) {
				t.Fatalf("nested layout changed parent data: %#v", g.Data)
			}
		})
	}
}

// shapesRecorder keeps the "shapes" attribute of every record, unformatted.
type shapesRecorder struct {
	mu     sync.Mutex
	shapes []slog.Value
}

func (h *shapesRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (h *shapesRecorder) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *shapesRecorder) WithGroup(string) slog.Handler            { return h }
func (h *shapesRecorder) Handle(_ context.Context, record slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "shapes" {
			h.shapes = append(h.shapes, attr.Value)
		}
		return true
	})
	return nil
}

func TestLayoutNestedLogsShapesLazily(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	// A grid, a sequence diagram and ordinary shapes reach every log call.
	g := compileLayoutTestGraph(t, "a -> b\ngrid: {\n  layout: grid {columns: 1; flow: column}\n  c -> d\n}\nsequence: {\n  layout: sequence\n  e -> f\n}\n")
	if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	recorder := &shapesRecorder{}
	ctx := log.With(context.Background(), slog.New(recorder))
	if err := LayoutNested(ctx, g, GraphInfo{}, rowLayout, DefaultRouter); err != nil {
		t.Fatal(err)
	}
	// Every graph is handed to the handler unformatted, so listing its objects
	// costs nothing unless a handler asks for the text.
	if len(recorder.shapes) < 6 {
		t.Fatalf("LayoutNested logged the shapes of %d graphs, want at least 6", len(recorder.shapes))
	}
	for _, value := range recorder.shapes {
		if value.Kind() != slog.KindLogValuer {
			t.Fatalf("shapes were formatted before a handler asked for them: %v", value.Kind())
		}
	}

	// The text is what was logged eagerly before, for both kinds of handler.
	want := g.PrintString()
	attr := slog.Any("shapes", graphShapes{g})
	// log.PrettyHandler formats attribute values with fmt.
	if got := fmt.Sprintf("%v", attr.Value); got != want {
		t.Fatalf("fmt formatted %q, want %q", got, want)
	}
	// slog's own handlers resolve them.
	var out strings.Builder
	logger := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	log.Debug(log.With(context.Background(), logger), "layout", attr)
	if !strings.Contains(out.String(), "shapes="+strconv.Quote(want)) {
		t.Fatalf("text handler wrote %q, want shapes=%q", out.String(), want)
	}
}

func TestNestedLayoutMarksOnlyPartialInputs(t *testing.T) {
	g := compileLayoutTestGraph(t, "a\nnote: {near: top-center}\na -> note")
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	var sawParent, sawNested bool
	core := func(ctx context.Context, part *d2graph.Graph) error {
		if !part.IsPartialLayout {
			t.Fatal("core layout saw a partial graph marked as a whole board")
		}
		if part == g {
			sawParent = true
			if h := nestedhints.LayoutHintsFromContext(ctx, part); h != nil && h.OnlyDetachedNears {
				t.Fatal("a connection to the detached note is missing from the parent layout")
			}
		} else {
			sawNested = true
		}
		return rowLayout(ctx, part)
	}
	router := func(ctx context.Context, board *d2graph.Graph, edges []*d2graph.Edge) error {
		if board.IsPartialLayout {
			t.Fatal("router saw a restored board marked as partial")
		}
		return DefaultRouter(ctx, board, edges)
	}
	if err := LayoutNested(log.WithDefault(t.Context()), g, GraphInfo{}, core, router); err != nil {
		t.Fatal(err)
	}
	if !sawParent || !sawNested || g.IsPartialLayout {
		t.Fatalf("partial input state: parent %v, extracted %v, returned board %v", sawParent, sawNested, g.IsPartialLayout)
	}
}

func TestOnlyIsolatedNearsLeaveCompleteLayoutBody(t *testing.T) {
	g := compileLayoutTestGraph(t, "a -> b\ntitle: {near: top-center}")
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	sawBody := false
	core := func(ctx context.Context, part *d2graph.Graph) error {
		h := nestedhints.LayoutHintsFromContext(ctx, part)
		body := h != nil && h.OnlyDetachedNears
		if body != (part == g) {
			t.Fatalf("isolated title hints on wrong layout: body=%v", body)
		}
		sawBody = sawBody || body
		return rowLayout(ctx, part)
	}
	if err := LayoutNested(log.WithDefault(t.Context()), g, GraphInfo{}, core, DefaultRouter); err != nil {
		t.Fatal(err)
	}
	if !sawBody {
		t.Fatal("missing isolated-title layout")
	}
}

// rowLayout is a minimal core layout for these tests. This package can't use
// TALA, which imports it, and the tests only need every shape placed and every
// connection routed.
func rowLayout(_ context.Context, g *d2graph.Graph) error {
	var place func(objects []*d2graph.Object, x, y float64) (float64, float64)
	place = func(objects []*d2graph.Object, x, y float64) (float64, float64) {
		const gap, pad = 40, 30
		left, bottom := x, y
		for _, obj := range objects {
			if len(obj.ChildrenArray) > 0 {
				right, childBottom := place(obj.ChildrenArray, x+pad, y+pad)
				obj.Width = max(obj.Width, right-x+pad-gap)
				obj.Height = max(obj.Height, childBottom-y+pad)
			}
			obj.TopLeft = geo.NewPoint(x, y)
			if obj.HasLabel() && obj.LabelPosition == nil {
				obj.LabelPosition = go2.Pointer(label.InsideMiddleCenter.String())
			}
			x += obj.Width + gap
			bottom = max(bottom, y+obj.Height)
		}
		return max(x, left), bottom
	}
	place(g.Root.ChildrenArray, 0, 0)
	for _, e := range g.Edges {
		e.Route = []*geo.Point{e.Src.Center(), e.Dst.Center()}
		if e.Label.Value != "" && e.LabelPosition == nil {
			e.LabelPosition = go2.Pointer(label.InsideMiddleCenter.String())
		}
	}
	return nil
}
