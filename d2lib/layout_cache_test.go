package d2lib

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/textmeasure"
)

func previewOptions(t *testing.T, cache *LayoutCache, calls *int) *CompileOptions {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	engine := "tala"
	return &CompileOptions{
		Layout: &engine, Ruler: ruler, LayoutReuse: true, LayoutCache: cache,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				(*calls)++
				return d2talalayout.DefaultLayout(ctx, g)
			}, nil
		},
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	}
}

const previewSource = "a.style.fill: red\na -> b: sends\nb -> c\n"

func assertCachedGraph(t *testing.T, got, want *d2graph.Graph) {
	t.Helper()
	a, err := d2graph.SerializeGraph(got)
	if err != nil {
		t.Fatal(err)
	}
	b, err := d2graph.SerializeGraph(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("the cached graph differs from a fresh compile")
	}
}

func TestLayoutCacheEdit(t *testing.T) {
	var cache LayoutCache
	compile := func(source string, cache *LayoutCache, wantCalls int) (*d2target.Diagram, *d2graph.Graph) {
		t.Helper()
		calls := 0
		d, g, err := Compile(context.Background(), source, previewOptions(t, cache, &calls))
		if err != nil {
			t.Fatal(err)
		}
		if calls != wantCalls {
			t.Fatalf("layout called %d times, want %d", calls, wantCalls)
		}
		return d, g
	}
	_, g := compile(previewSource, &cache, 1)
	for _, color := range []string{"blue", "green", "red"} {
		// Neither the first result nor a replay may share writable data with future edits.
		g.Objects[0].TopLeft.X += 500
		g.Edges[0].Route[0].Y -= 100
		source := strings.Replace(previewSource, "red", color, 1)
		got, replayed := compile(source, &cache, 0)
		want, fresh := compile(source, nil, 1)
		assertExactDiagramAndSVG(t, got, want)
		assertCachedGraph(t, replayed, fresh)
		g = replayed
	}
}

func TestLayoutCacheMiss(t *testing.T) {
	var cache LayoutCache
	calls := 0
	if _, _, err := Compile(context.Background(), previewSource, previewOptions(t, &cache, &calls)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, change string }{
		{"size", "a.width: 360"},
		{"text", "b: another label"},
		{"edge", "a -> c"},
		{"direction", "direction: right"},
		{"hierarchy", "layout: hierarchical"},
		{"seed", "vars: {d2-config: {data: {tala-seeds: [7]}}}"},
		{"arrowhead", "(a -> b)[0].target-arrowhead.label: endpoint"},
		{"board", "layers: {next: {x -> y}}"},
		{"disabled", ""},
		{"other-engine", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each case starts from the exact same warmed entry.
			var c LayoutCache
			c.last.Store(cache.last.Load())
			calls := 0
			opts := previewOptions(t, &c, &calls)
			if tc.name == "disabled" {
				opts.LayoutReuse = false
			}
			if tc.name == "other-engine" {
				*opts.Layout = "custom"
			}
			if _, _, err := Compile(context.Background(), previewSource+tc.change, opts); err != nil {
				t.Fatal(err)
			}
			if calls == 0 {
				t.Fatal("unexpected geometry replay")
			}
			if (tc.change == "" || tc.name == "board") && c.last.Load() != cache.last.Load() {
				t.Fatal("ineligible board evicted a valid entry")
			}
		})
	}
}

func TestLayoutCacheIsolation(t *testing.T) {
	var c LayoutCache
	calls := 0
	if _, _, err := Compile(context.Background(), previewSource, previewOptions(t, &c, &calls)); err != nil {
		t.Fatal(err)
	}
	original := c.last.Load()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Compile(ctx, previewSource, previewOptions(t, &c, &calls)); err == nil {
		t.Fatal("cache hid cancellation")
	}
	if _, _, err := Compile(context.Background(), "a -> ", previewOptions(t, &c, &calls)); err == nil {
		t.Fatal("cache hid parse error")
	}
	if c.last.Load() != original {
		t.Fatal("a failed edit evicted a valid entry")
	}
	for _, change := range []string{"", "a -> d", "c -> e", "# comment"} {
		t.Run("concurrent", func(t *testing.T) {
			t.Parallel()
			input := previewSource + change
			calls := 0
			d, _, err := Compile(context.Background(), input, previewOptions(t, &c, &calls))
			if err != nil {
				t.Fatal(err)
			}
			want, _, err := Compile(context.Background(), input, previewOptions(t, nil, &calls))
			if err != nil {
				t.Fatal(err)
			}
			assertExactDiagramAndSVG(t, d, want)
		})
	}
}

func TestLayoutCacheDetachedNear(t *testing.T) {
	var cache LayoutCache
	var calls int
	original := previewSource + "note: Top { near: top-center }"
	if _, _, err := Compile(context.Background(), original, previewOptions(t, &cache, &calls)); err != nil {
		t.Fatal(err)
	}
	calls = 0
	edited := previewSource + "note: New caption { near: bottom-right }"
	got, _, err := Compile(context.Background(), edited, previewOptions(t, &cache, &calls))
	if err != nil {
		t.Fatal(err)
	}
	reusedCalls := calls
	calls = 0
	want, _, err := Compile(context.Background(), edited, previewOptions(t, nil, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if reusedCalls+1 != calls {
		t.Fatalf("expected to reuse just the main graph, got %d calls vs %d fresh", reusedCalls, calls)
	}
	assertExactDiagramAndSVG(t, got, want)
}

func TestLayoutCacheInvisibleSpacer(t *testing.T) {
	var c LayoutCache
	for _, color := range []string{"red", "green"} {
		input := "box: { style.fill: " + color + "; spacer: {style.font-color: transparent; style.fill: red; style.stroke: red}; a -> b }"
		calls := 0
		if _, _, err := Compile(context.Background(), input, previewOptions(t, &c, &calls)); err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatal("background change could affect spacer visibility")
		}
	}
}

func TestLayoutCacheLeavesStructuralLayoutsAlone(t *testing.T) {
	for _, source := range []string{
		"layout: sequence {numbered: false}\na -> b\n",
		"layout: grid {columns: 2; flow: column}\na\nb\n",
	} {
		var c LayoutCache
		calls := 0
		if _, _, err := Compile(context.Background(), source, previewOptions(t, &c, &calls)); err != nil {
			t.Fatal(err)
		}
		if c.last.Load() != nil {
			t.Fatalf("unexpected entry for %q", source)
		}
	}
}

func TestLayoutCacheUndo(t *testing.T) {
	var c LayoutCache
	var calls int
	compile := func(change string, hit bool) {
		t.Helper()
		calls = 0
		src := previewSource + change
		d, g, err := Compile(t.Context(), src, previewOptions(t, &c, &calls))
		if err != nil {
			t.Fatal(err)
		}
		if (calls == 0) != hit {
			t.Fatalf("edit %q: layout calls = %d, expected cache hit = %v", change, calls, hit)
		}
		want, fresh, err := Compile(t.Context(), src, previewOptions(t, nil, &calls))
		if err != nil {
			t.Fatal(err)
		}
		assertExactDiagramAndSVG(t, d, want)
		assertCachedGraph(t, g, fresh)
	}
	compile("", false)
	compile("a.width: 240", false)
	compile("a -> d\nd.style.fill: green", false)
	compile("a -> d\nd.style.fill: red", true)
	compile("a.width: 240", true)
	snapshot := c.last.Load()
	previous := *snapshot
	compile("", true)
	if *snapshot != previous {
		t.Fatal("undo changed a published history")
	}
	recent := c.last.Load()
	compile("", true)
	if c.last.Load() != recent {
		t.Fatal("the most recent entry should need no promotion")
	}
	compile("a -> d\nd.style.fill: green", true)
	compile("a.width: 300", false)
	compile("a.width: 400", false)
	// The original layout was used more recently than the 240-wide
	// variant. The fifth distinct layout evicts the latter.
	compile("", true)
	compile("a.width: 240", false)

	// Repeatedly try changes from the same original and undo each one.
	// Keep the original even as older variants leave the history.
	for _, width := range []string{"410", "420", "430", "440", "450"} {
		compile("a.width: "+width, false)
		compile("", true)
	}
}

func TestLayoutCacheFusedTransitions(t *testing.T) {
	const steps = "a.shape: step\nb.shape: step\na -> b\n"
	for _, suffix := range []string{"", "b -> c\n", "(a -> b)[0].style.stroke: red\n"} {
		var c LayoutCache
		var calls int
		src := steps + suffix
		_, first, err := Compile(t.Context(), src, previewOptions(t, &c, &calls))
		if err != nil {
			t.Fatal(err)
		}
		if suffix == "" && len(first.Edges) != 0 {
			t.Fatal("expected a fused transition")
		}
		calls = 0
		got, graph, err := Compile(t.Context(), src+"# changed\n", previewOptions(t, &c, &calls))
		if err != nil {
			t.Fatal(err)
		}
		if calls != 0 {
			t.Fatalf("repeated layout for %q", suffix)
		}
		want, fresh, err := Compile(t.Context(), src+"# changed\n", previewOptions(t, nil, &calls))
		if err != nil {
			t.Fatal(err)
		}
		assertExactDiagramAndSVG(t, got, want)
		assertCachedGraph(t, graph, fresh)
	}
	var c LayoutCache
	var calls int
	for _, change := range []string{"", "a.style.fill: transparent\na.style.stroke: transparent", "(a -> b)[0].style.opacity: 1", "(a -> b)[0].tooltip: explicit"} {
		calls = 0
		if _, _, err := Compile(t.Context(), steps+change, previewOptions(t, &c, &calls)); err != nil {
			t.Fatal(err)
		}
		if calls == 0 {
			t.Fatalf("reused a step row after %q", change)
		}
	}
}

func TestLayoutCacheVisibleRecolor(t *testing.T) {
	for _, example := range []string{
		"box: {style.fill: red; spacer: {style.font-color: transparent; style.fill: blue; style.stroke: blue}; a -> b}",
		"a: {shape: step; style.fill: red}\nb.shape: step\na -> b",
		"a: \"\" {style.fill: red}\na -> b",
	} {
		var c LayoutCache
		calls := 0
		if _, _, err := Compile(t.Context(), example, previewOptions(t, &c, &calls)); err != nil {
			t.Fatal(err)
		}
		edit := strings.Replace(example, "red", "green", 1)
		calls = 0
		d, replayed, err := Compile(t.Context(), edit, previewOptions(t, &c, &calls))
		if err != nil {
			t.Fatal(err)
		}
		if calls != 0 {
			t.Fatalf("recomputed a layout despite unchanged visibility for %q", example)
		}
		fresh, want, err := Compile(t.Context(), edit, previewOptions(t, nil, &calls))
		if err != nil {
			t.Fatal(err)
		}
		assertExactDiagramAndSVG(t, d, fresh)
		assertCachedGraph(t, replayed, want)
	}
}

// Captions of a fused row only move away from each other on plain steps.
func TestLayoutCacheFusedCaptions(t *testing.T) {
	const board = `Payments: {
  direction: right
  Intake: Validate incoming payment {shape: step; width: 120; height: 60}
  Review: Check settlement window {shape: step; width: 120; height: 60}
  Release: Release payment to merchant {shape: step; width: 120; height: 60}
  Record: Record transaction state {shape: step; width: 120; height: 60}
  Archive: Archive customer ledger {shape: step; width: 120; height: 60}
  Intake -> Review -> Release -> Record -> Archive
}
`
	var c LayoutCache
	var calls int
	plain, _, err := Compile(t.Context(), board, previewOptions(t, &c, &calls))
	if err != nil {
		t.Fatal(err)
	}
	const recolor = "Payments.Intake.style.fill: honeydew\n"
	got, _, err := Compile(t.Context(), board+recolor, previewOptions(t, &c, &calls))
	if err != nil {
		t.Fatal(err)
	}
	want, _, err := Compile(t.Context(), board+recolor, previewOptions(t, nil, &calls))
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(diagramGeometryOf(want), diagramGeometryOf(plain)) {
		t.Fatal("the example no longer depends on paint")
	}
	assertExactDiagramAndSVG(t, got, want)
}

func TestLayoutCachePortEdits(t *testing.T) {
	const board = `direction: right
svc: {
  in.shape: port {icon: tab}
  out.shape: port
  worker.style.fill: red
  in -> worker -> out
}
client -> svc.in: fetch
svc.out -> reports
`
	var history LayoutCache
	for _, edit := range []struct {
		name, source string
		reuse        bool
	}{
		{"original", board, false},
		{"worker fill", strings.Replace(board, "red", "blue", 1), true},
		{"marker fill", board + "svc.in.style.fill: green\n", true},
		{"wire width", board + "(client -> svc.in)[0].style.stroke-width: 8\n", false},
		{"move", board + "svc.in.shape.side: top\n", false},
		{"undo", board, true},
		{"marker", strings.Replace(board, "tab", "square", 1), false},
		{"caption", board + "svc.out.label: a longer caption\n", false},
	} {
		t.Run(edit.name, func(t *testing.T) {
			var calls, all int
			got, g, err := Compile(t.Context(), edit.source, previewOptions(t, &history, &calls))
			if err != nil {
				t.Fatal(err)
			}
			want, fresh, err := Compile(t.Context(), edit.source, previewOptions(t, nil, &all))
			if err != nil {
				t.Fatal(err)
			}
			if all == 0 || edit.reuse && calls != 0 || !edit.reuse && calls != all {
				t.Fatalf("got %d placement calls, fresh %d, expected reuse %v", calls, all, edit.reuse)
			}
			assertExactDiagramAndSVG(t, got, want)
			assertCachedGraph(t, g, fresh)
			// The history must own the port geometry and every wire point.
			g.Edges[0].Route[0].Y += 100
			g.Objects[0].TopLeft.X += 500
		})
	}
}

func TestLayoutCachePortVisibility(t *testing.T) {
	const board = `group: {
  in.shape: port
  style.fill: red
  a: {left: 0; top: 0; width: 150; height: 100}
  b: {left: 600; top: 0; width: 150; height: 100}
  barrier: "" {left: 300; top: 0; width: 150; height: 100; style.fill: red; style.stroke: red}
  a -> b
}`
	var history LayoutCache
	for _, color := range []string{"red", "blue", "green", "red"} {
		source := strings.Replace(board, "red", color, 1)
		var calls, all int
		got, g, err := Compile(t.Context(), source, previewOptions(t, &history, &calls))
		if err != nil {
			t.Fatal(err)
		}
		want, fresh, err := Compile(t.Context(), source, previewOptions(t, nil, &all))
		if err != nil {
			t.Fatal(err)
		}
		assertExactDiagramAndSVG(t, got, want)
		assertCachedGraph(t, g, fresh)
		if color == "green" && calls != 0 {
			t.Fatal("an unchanged visible obstacle should reuse the wire route")
		}
		if color == "blue" && calls == 0 {
			t.Fatal("the newly visible obstacle should force a new wire route")
		}
	}
}

// An annotation is drawn over the finished diagram. Adding one moves nothing,
// and the preview cache agrees with a fresh compile.
func TestAnnotationKeepsLayout(t *testing.T) {
	for _, tc := range []struct{ name, board string }{
		{"shapes", "direction: right\nOrders -> Queue\nAudit\nQueue -> Worker: ack\nQueue -> Worker: job\n"},
		{"ports", "direction: right\nOrders.api.shape: port\nAudit\nOrders -> Queue\nQueue -> Worker: ack\nQueue -> Worker: job\n"},
		{"port beside a skipped rank", "Orders -> Queue\nOrders -> Audit\nQueue -> Worker\nAudit -> Worker\nOrders -> Worker: skip\nOrders.new.shape: port {side: right}\n"},
		{"hierarchy", "layout: hierarchical\nOrders -> Queue: job\nOrders -> Audit\nQueue -> Worker\nAudit -> Worker\nOrders -> Worker: skip\n"},
		{"containers", `Orders -> Web.Build -> Web.Test -> Deploy
Orders -> API.Build -> API.Test -> Deploy
Orders -> Mobile.Build -> Mobile.Test -> Deploy
Orders -> Queue
API.Build -> Web.Test
API.Build -> Mobile.Test
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			plain, _, err := Compile(t.Context(), tc.board, previewOptions(t, nil, &calls))
			if err != nil {
				t.Fatal(err)
			}
			for _, note := range []string{"Orders.annotation: note", "(Orders -> Queue)[0].annotation: note"} {
				var history LayoutCache
				if _, _, err := Compile(t.Context(), tc.board, previewOptions(t, &history, &calls)); err != nil {
					t.Fatal(err)
				}
				cached, _, err := Compile(t.Context(), tc.board+note, previewOptions(t, &history, &calls))
				if err != nil {
					t.Fatal(err)
				}
				fresh, _, err := Compile(t.Context(), tc.board+note, previewOptions(t, nil, &calls))
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(diagramGeometryOf(fresh), diagramGeometryOf(plain)) {
					t.Errorf("%s changes the layout", note)
				}
				assertExactDiagramAndSVG(t, cached, fresh)
			}
		})
	}
}
