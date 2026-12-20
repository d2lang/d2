package d2layouts

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func panelGraph(tb testing.TB, source string, ruler *textmeasure.Ruler) *d2graph.Graph {
	tb.Helper()
	g := compileLayoutTestGraph(tb, source)
	if err := g.ApplyTheme(d2themescatalog.NeutralDefault.ID); err != nil {
		tb.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		tb.Fatal(err)
	}
	return g
}

// Place the frame away from the origin so reattaching children also exercises
// the translation from local to grid coordinates.
func positionPanel(_ context.Context, part *d2graph.Graph) error {
	for i, o := range part.Objects {
		o.LabelPosition = new("INSIDE_MIDDLE_CENTER")
		o.TopLeft = geo.NewPoint(80+float64(i)*100, 130)
		if o.IsContainer() {
			o.Box = geo.NewBox(geo.NewPoint(80, 70), 520, 180)
		}
	}
	return nil
}

func TestGridPanelExtractionWithReplacedObjects(t *testing.T) {
	t.Parallel()
	const src = `
layout: grid {map: | East Store West Gateway |}
West: {a; b}
Store: {layout: grid; a; b}
East: {a; b}
East -> West
East.a -> West.b: copy
West.a -> Store.a
Store.b -> Gateway
Gateway -> East
Gateway -> West.b
`
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g := panelGraph(t, src, ruler)
	want := graphMembershipSignature(g)
	old := trackLayoutObjects(g)
	seen := 0
	core := func(ctx context.Context, part *d2graph.Graph) error {
		seen++
		// A plugin may replace all pointers during layout.
		data, err := d2graph.SerializeGraph(part)
		if err != nil {
			return err
		}
		if err := d2graph.DeserializeGraph(data, part); err != nil {
			return err
		}
		return positionPanel(ctx, part)
	}
	if err := LayoutNested(log.WithDefault(t.Context()), g, NestedGraphInfo(g.Root), core, DefaultRouter); err != nil {
		t.Fatal(err)
	}
	if seen != 2 {
		t.Fatalf("laid out %d ordinary panels, want 2", seen)
	}
	if got := graphMembershipSignature(g); !reflect.DeepEqual(got, want) {
		t.Fatalf("lost source order or membership\ngot %+v\nwant %+v", got, want)
	}
	objects := trackLayoutObjects(g)
	for _, name := range []string{"East", "West"} {
		panel := objects[name]
		child := objects[name+".a"]
		if panel == old[name] || child == old[name+".a"] || panel.Graph != g || child.Graph != g || child.Parent != panel || g.Root.Children[strings.ToLower(name)] != panel {
			t.Fatalf("stale reference for %s", name)
		}
		if child.TopLeft.X-panel.TopLeft.X != 100 || child.TopLeft.Y-panel.TopLeft.Y != 60 {
			t.Fatalf("lost child offset for %s: %v, %v", name, panel.Box, child.Box)
		}
	}
	for _, e := range g.Edges {
		if e.Src != objects[e.Src.AbsID()] || e.Dst != objects[e.Dst.AbsID()] || len(e.Route) < 2 {
			t.Fatalf("stale or unrouted connection %s", e.AbsID())
		}
	}
}

func TestGridPanelExtractionErrorKeepsLaterSiblings(t *testing.T) {
	t.Parallel()
	g := compileLayoutTestGraph(t, `
layout: grid {columns: 2}
first: {a; b}
other
second: {a -> b}
third: {layout: grid; c; d}
last: {a; b}
second.b -> last.a
other -> last
`)
	wantErr := errors.New("panel layout failed")
	fail := func(context.Context, *d2graph.Graph) error { return wantErr }
	err := LayoutNested(log.WithDefault(t.Context()), g, NestedGraphInfo(g.Root), fail, DefaultRouter)
	if !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
	got := graphMembershipSignature(g)
	if !reflect.DeepEqual(got.rootChildren, []string{"other", "second", "third", "last"}) || len(g.Edges) != 3 {
		t.Fatalf("lost later siblings: %+v", got)
	}
	for _, name := range []string{"second", "third", "last"} {
		panel := g.Root.Children[name]
		if panel == nil || panel.Parent != g.Root || len(panel.ChildrenArray) != 2 {
			t.Fatalf("missing panel %s", name)
		}
		for _, child := range panel.ChildrenArray {
			if child.Parent != panel || child.Graph != g {
				t.Fatalf("detached %s", child.ID)
			}
		}
	}
}

func BenchmarkLayoutGridPanels(b *testing.B) {
	ctx := log.WithDefault(b.Context())
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		b.Fatal(err)
	}
	for _, kind := range []string{"ordinary", "grid", "mixed"} {
		for _, n := range []int{8, 64, 512} {
			var input strings.Builder
			input.WriteString("layout: grid {columns: 8}\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&input, "g%d: {", i)
				if kind == "grid" || kind == "mixed" && i%2 == 0 {
					input.WriteString("layout: grid {columns: 2}; ")
				}
				input.WriteString("a; b; c; d}\n")
			}
			source := input.String()
			b.Run(fmt.Sprintf("%s/%d", kind, n), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					g := panelGraph(b, source, ruler)
					b.StartTimer()
					if err := LayoutNested(ctx, g, NestedGraphInfo(g.Root), positionPanel, DefaultRouter); err != nil {
						b.Fatal(err)
					}
					layoutBenchmarkGraphSink = g
				}
			})
		}
	}
}
