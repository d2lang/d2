package d2talalayout

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileAndLayoutNestedTALA(t *testing.T, dsl string) *d2graph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("nested_anchor_test.d2", strings.NewReader(dsl), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx := log.WithDefault(t.Context())
	if err := d2layouts.LayoutNested(ctx, g, d2layouts.NestedGraphInfo(g.Root), DefaultLayout, RouteEdges); err != nil {
		t.Fatal(err)
	}
	return g
}

func countD2RouteCrossings(g *d2graph.Graph) int {
	crossings := 0
	for i := 0; i < len(g.Edges); i++ {
		e1 := g.Edges[i]
		for j := i + 1; j < len(g.Edges); j++ {
			e2 := g.Edges[j]
			if e1.Src == e2.Src || e1.Src == e2.Dst || e1.Dst == e2.Src || e1.Dst == e2.Dst {
				continue
			}
			for a := 0; a+1 < len(e1.Route); a++ {
				s1 := geo.NewSegment(e1.Route[a], e1.Route[a+1])
				for b := 0; b+1 < len(e2.Route); b++ {
					s2 := geo.NewSegment(e2.Route[b], e2.Route[b+1])
					if s1.Intersects(*s2) {
						crossings++
					}
				}
			}
		}
	}
	return crossings
}

func objectByAbsID(t *testing.T, g *d2graph.Graph, absID string) *d2graph.Object {
	t.Helper()
	for _, o := range g.Objects {
		if o.AbsID() == absID {
			return o
		}
	}
	t.Fatalf("object %q not found", absID)
	return nil
}

func assertChildrenInsideHost(t *testing.T, host *d2graph.Object, children ...*d2graph.Object) {
	t.Helper()
	for _, c := range children {
		if c.TopLeft.X < host.TopLeft.X-1 || c.TopLeft.Y < host.TopLeft.Y-1 ||
			c.TopLeft.X+c.Width > host.TopLeft.X+host.Width+1 ||
			c.TopLeft.Y+c.Height > host.TopLeft.Y+host.Height+1 {
			t.Fatalf("child %s [%v %vx%v] escapes host %s [%v %vx%v]",
				c.AbsID(), c.TopLeft, c.Width, c.Height, host.AbsID(), host.TopLeft, host.Width, host.Height)
		}
	}
}

func TestNestedGridChildAnchorPlacementZeroCrossings(t *testing.T) {
	tests := []struct {
		name      string
		dsl       string
		hostPaths [][3]string // [host, child1, child2]
	}{
		{
			name: "state_sync_canonical",
			dsl: `
owner: Owner {shape: person}

browser: Browser {
  layout: grid {columns: 2; gap: 100; flow: column}
  page: Artifact page
  store: State store
  page -> store: answers
}

worker: Worker {
  layout: grid {columns: 2; gap: 60; flow: column}
  api: State API
  db: D1 {shape: cylinder}
  api -> db
}

owner -> browser.page: studies
browser.store -> worker.api: saves
`,
			hostPaths: [][3]string{
				{"browser", "browser.page", "browser.store"},
				{"worker", "worker.api", "worker.db"},
			},
		},
		{
			name: "state_sync_reversed_declaration_order",
			dsl: `
worker: Worker {
  layout: grid {columns: 2; gap: 60; flow: column}
  api: State API
  db: D1 {shape: cylinder}
  api -> db
}

owner: Owner {shape: person}

browser: Browser {
  layout: grid {columns: 2; gap: 100; flow: column}
  page: Artifact page
  store: State store
  page -> store: answers
}

browser.store -> worker.api: saves
owner -> browser.page: studies
`,
			hostPaths: [][3]string{
				{"browser", "browser.page", "browser.store"},
				{"worker", "worker.api", "worker.db"},
			},
		},
		{
			name: "state_sync_source_only_reversed_arrow",
			dsl: `
worker: Worker {
  layout: grid {columns: 2; gap: 60; flow: column}
  api: State API
  db: D1 {shape: cylinder}
  api -> db
}

browser: Browser {
  layout: grid {columns: 2; gap: 100; flow: column}
  page: Artifact page
  store: State store
  page -> store: answers
}

owner: Owner {shape: person}

browser.page <- owner: studies
worker.api <- browser.store: saves
`,
			hostPaths: [][3]string{
				{"browser", "browser.page", "browser.store"},
				{"worker", "worker.api", "worker.db"},
			},
		},
		{
			name: "nested_grids_inside_container",
			dsl: `
app: App {
  worker: Worker {
    layout: grid {columns: 2; gap: 60; flow: column}
    api: State API
    db: D1 {shape: cylinder}
    api -> db
  }
  owner: Owner {shape: person}
  browser: Browser {
    layout: grid {columns: 2; gap: 100; flow: column}
    page: Artifact page
    store: State store
    page -> store: answers
  }
  owner -> browser.page: studies
  browser.store -> worker.api: saves
}
`,
			hostPaths: [][3]string{
				{"app.browser", "app.browser.page", "app.browser.store"},
				{"app.worker", "app.worker.api", "app.worker.db"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := compileAndLayoutNestedTALA(t, tc.dsl)
			if crossings := countD2RouteCrossings(g); crossings != 0 {
				t.Fatalf("%s: got %d route crossings, want 0", tc.name, crossings)
			}
			for _, hp := range tc.hostPaths {
				host := objectByAbsID(t, g, hp[0])
				c1 := objectByAbsID(t, g, hp[1])
				c2 := objectByAbsID(t, g, hp[2])
				assertChildrenInsideHost(t, host, c1, c2)
			}
		})
	}
}

func TestNestedGridChildAnchorDeterministic(t *testing.T) {
	dsl := `
owner: Owner {shape: person}
browser: Browser {
  layout: grid {columns: 2; gap: 100; flow: column}
  page: Artifact page
  store: State store
  page -> store: answers
}
worker: Worker {
  layout: grid {columns: 2; gap: 60; flow: column}
  api: State API
  db: D1 {shape: cylinder}
  api -> db
}
owner -> browser.page: studies
browser.store -> worker.api: saves
`
	first := compileAndLayoutNestedTALA(t, dsl)
	second := compileAndLayoutNestedTALA(t, dsl)
	if len(first.Objects) != len(second.Objects) {
		t.Fatalf("object count differed: %d vs %d", len(first.Objects), len(second.Objects))
	}
	for i := range first.Objects {
		a, b := first.Objects[i], second.Objects[i]
		if a.AbsID() != b.AbsID() || a.TopLeft.X != b.TopLeft.X || a.TopLeft.Y != b.TopLeft.Y ||
			a.Width != b.Width || a.Height != b.Height {
			t.Fatalf("non-deterministic layout for %s: %v %vx%v vs %v %vx%v",
				a.AbsID(), a.TopLeft, a.Width, a.Height, b.TopLeft, b.Width, b.Height)
		}
	}
}

// A grid is placed as a single box, but its external connections terminate
// at the cells. The grid should not add a bend to a clear three-way join.
func TestNestedGridStraightConnections(t *testing.T) {
	const peers = `
example-no-grid-1: no grid 1 { child }
example-no-grid-2: no grid 2 { child }
target
`
	for _, tc := range []struct {
		name, grid, link string
	}{
		{"rows", "layout: grid {rows: 1}; child", "*.* -> target"},
		{"columns_reversed", "layout: grid {columns: 1}; child", "target <- *.*"},
		{"both_ends", "layout: grid {rows: 1}; child", "*.* <-> target"},
		{"edge_labels", "layout: grid {rows: 1}; child", "*.* -> target: arrow"},
		{"padding", "layout: grid {rows: 1; padding: 15}; child", "*.* -- target"},
		{"off_center_column", "layout: grid {rows: 1}; child; second", "*.child -> target"},
		{"off_center_row", "layout: grid {columns: 1}; child; second", "*.child -> target"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileAndLayoutNestedTALA(t, "example-grid: with grid {"+tc.grid+"}"+peers+tc.link)
			assertStraightGridLinks(t, g, 3)
			frame := objectByAbsID(t, g, "example-grid")
			assertChildrenInsideHost(t, frame, frame.ChildrenArray...)
			for _, other := range g.Root.ChildrenArray {
				if other != frame && frame.Box.Overlaps(*other.Box) {
					t.Errorf("grid overlaps %s", other.AbsID())
				}
			}
		})
	}
}

func TestNestedGridPinnedPanelStaysPut(t *testing.T) {
	g := compileAndLayoutNestedTALA(t, `
panel: with grid {
  left: 399
  top: 186
  layout: grid {rows: 1}
  child
}
target: {left: 264; top: 198}
panel.child -> target
`)
	frame := objectByAbsID(t, g, "panel")
	if frame.TopLeft.X != 399 || frame.TopLeft.Y != 186 {
		t.Fatalf("alignment moved the pinned grid to %v", frame.TopLeft)
	}
}

func assertStraightGridLinks(t *testing.T, g *d2graph.Graph, count int) {
	t.Helper()
	if len(g.Edges) != count {
		t.Fatalf("got %d connections, want %d", len(g.Edges), count)
	}
	for _, e := range g.Edges {
		if len(e.Route) != 2 {
			t.Fatalf("%s: got %d route points, want 2", e.AbsID(), len(e.Route))
		}
		if e.Route[0].X != e.Route[1].X && e.Route[0].Y != e.Route[1].Y {
			t.Fatalf("%s: diagonal connection from %v to %v", e.AbsID(), *e.Route[0], *e.Route[1])
		}
	}
}

func TestNestedGridTitleClearsStraightConnection(t *testing.T) {
	g := compileAndLayoutNestedTALA(t, `
a: with grid {layout: grid {rows: 1}; child}
b: with grid {layout: grid {rows: 1}; child}
c: with grid {layout: grid {rows: 1}; child}
d: with grid {layout: grid {rows: 1}; child}
target
*.* -> target
`)
	assertStraightGridLinks(t, g, 4)
	for _, e := range g.Edges {
		frame := e.Src.Parent
		assertChildrenInsideHost(t, frame, e.Src)
		title := geo.NewBox(frame.GetLabelTopLeft(), float64(frame.LabelDimensions.Width), float64(frame.LabelDimensions.Height))
		if title.Overlaps(*e.Src.Box) || title.Intersects(*geo.NewSegment(e.Route[0], e.Route[1]), 0) {
			t.Errorf("title of %s intersects the cell or its route", frame.AbsID())
		}
	}
}

func TestNestedGridTitleClearsStaggeredEntry(t *testing.T) {
	g := compileAndLayoutNestedTALA(t, `
direction: up
panel: with grid {layout: grid {rows: 1}; child}
a: no grid 1 {child}
b: no grid 2 {child}
target
*.* -> target
`)
	// The side links turn into the target. Only the middle one has a
	// clear vertical path, even though the two centers are offset.
	child := objectByAbsID(t, g, "panel.child")
	for _, e := range g.Edges {
		if e.Src == child {
			if len(e.Route) != 2 || e.Route[0].X != e.Route[1].X {
				t.Fatalf("expected a straight vertical route from %s", child.AbsID())
			}
			return
		}
	}
	t.Fatal("missing connection from grid cell")
}

func TestNestedGridNarrowCell(t *testing.T) {
	// The 39px cell is narrower than the normal 40px spacing between
	// connections. The centers are offset, so a center-to-center line tilts.
	g := compileAndLayoutNestedTALA(t, `
panel: Cluster {left: 40; top: 230; layout: grid {rows: 1}; a}
hub: {left: 0; top: 0; width: 210; height: 120}
panel.a <-> hub
`)
	assertStraightGridLinks(t, g, 1)
}

func TestNestedGridTitleRespectsPositionAndSpacing(t *testing.T) {
	const src = `
source: {top: 0; left: 16; width: 100}
panel: Panel {
  top: 200
  left: 0
  layout: grid {columns: 1; padding: 16; gap: 25}
  a.width: 100
  b.width: 100
}
source -> panel.a
`
	for _, tc := range []struct {
		name, extra string
		want        label.Position
	}{
		{"automatic", "", label.InsideBottomCenter},
		{"explicit", "panel.label.near: top-center", label.InsideTopCenter},
		{"internal_link", "panel.a -> panel.b", label.InsideTopCenter},
		{"visible", "(source -> panel.a)[0].style.opacity: 0.5", label.InsideBottomCenter},
		{"invisible", "(source -> panel.a)[0].style.opacity: 0", label.InsideTopCenter},
		{"transparent", "(source -> panel.a)[0].style.stroke: transparent", label.InsideTopCenter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileAndLayoutNestedTALA(t, src+tc.extra)
			frame := objectByAbsID(t, g, "panel")
			a, b := objectByAbsID(t, g, "panel.a"), objectByAbsID(t, g, "panel.b")
			if frame.LabelPosition == nil || *frame.LabelPosition != tc.want.String() {
				t.Fatalf("expected the grid title at %s", tc.want.String())
			}
			if frame.TopLeft.Y != 200 || frame.TopLeft.X != 0 || a.TopLeft.X != 16 || b.TopLeft.X != 16 {
				t.Fatalf("grid moved or lost its side padding: %v %v %v", frame.TopLeft, a.TopLeft, b.TopLeft)
			}
			if tc.want == label.InsideBottomCenter {
				assertStraightGridLinks(t, g, 1)
				if a.TopLeft.Y-frame.TopLeft.Y != 16 || b.TopLeft.Y-a.TopLeft.Y-a.Height != 25 {
					t.Errorf("expected 16px top padding and 25px row gap, got %v and %v", a.Box, b.Box)
				}
			}
		})
	}
}
