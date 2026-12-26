package d2talalayout

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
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
