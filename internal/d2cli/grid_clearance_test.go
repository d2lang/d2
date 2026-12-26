package d2cli

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridEdgeClearance(t *testing.T) {
	const cells = `layout: grid {rows: 2; columns: 3}
Build; Test; Deploy
Logs; Metrics; Alerts
`
	const captions = cells + `Build -> Test: artifact
Test -> Deploy: approved
Build -> Deploy: hotfix {style.stroke: "#E85438"; style.font-color: "#E85438"}
Build -> Logs: output
Test -> Metrics: results
Deploy -> Alerts: failures
Logs -> Alerts: errors {style.stroke: "#E85438"; style.font-color: "#E85438"}`
	const bypasses = cells + `Build -> Test
Test -> Deploy
Build -> Deploy: hotfix {style.stroke: "#E85438"; style.font-color: "#E85438"}
Build -> Logs
Test -> Metrics
Deploy -> Alerts
Logs -> Alerts: errors {style.stroke: "#E85438"; style.font-color: "#E85438"}`

	for _, engine := range builtinLayoutNames() {
		for _, tc := range []struct {
			name, source  string
			edges, labels int
		}{
			{"captions", captions, 7, 7},
			{"interior bypass", `layout: grid {rows: 3; columns: 3}
a; b; c; d; e; f; g; h; i
a -> d: output
d -> f: bypass
b -> e: middle
c -> f: end`, 4, 4},
			{"long adjacent captions", `layout: grid {rows: 2; columns: 2}
a; b; c; d
a -> c: validation result
b -> d: validation result`, 2, 2},
			{"reversed map", `layout: grid; layout.map: |
  a b c
  d e f
  g h i
|
c <- a: upper
i -> g: lower
a <- g: left side
i -> c: right side`, 4, 4},
			{"bypasses", bypasses, 7, 2},
			{"vertical bypass", "layout: grid {rows: 3; columns: 2}\na; b; c; d; e; f\na -> e: skip", 1, 1},
		} {
			t.Run(engine+"/"+tc.name, func(t *testing.T) {
				g := compileGridRoutes(t, engine, tc.source)
				var labels []*geo.Box
				for _, edge := range g.Edges {
					c := d2exporter.ToConnection(edge, g.Theme)
					if len(c.Route) < 2 {
						t.Fatalf("%s has no route", edge.AbsID())
					}
					var caption *geo.Box
					if c.HasLabel() {

						// Include the background drawn behind the text.
						p := c.GetLabelTopLeft()
						x, y, w, h := c.LabelFillBounds(p.X, p.Y)
						caption = geo.NewBox(geo.NewPoint(x, y), w, h)
						for _, other := range labels {
							if caption.Overlaps(*other) {
								t.Errorf("caption %q overlaps another label", c.Label)
							}
						}
						labels = append(labels, caption)
					}
					for _, cell := range g.Objects {
						if caption != nil && cell.Box.Overlaps(*caption) {
							t.Errorf("caption %q overlaps %s", c.Label, cell.ID)
						}
						if cell == edge.Src || cell == edge.Dst {
							continue
						}
						for i, p := range c.Route[1:] {
							if cell.Box.Intersects(geo.Segment{Start: c.Route[i], End: p}, -1) {
								t.Errorf("%s crosses %s", edge.AbsID(), cell.ID)
								break
							}
						}
					}
				}
				if len(g.Edges) != tc.edges || len(labels) != tc.labels {
					t.Errorf("got %d edges and %d labels, want %d and %d", len(g.Edges), len(labels), tc.edges, tc.labels)
				}
			})
		}
	}
}

func TestGridClearancePreservesCompactGaps(t *testing.T) {
	const source = `layout: grid {rows: 2; columns: 2; gap: 16}
a; b; c; d
a -> b -> d
a -> c -> d`
	for _, engine := range builtinLayoutNames() {
		t.Run(engine, func(t *testing.T) {
			g := compileGridRoutes(t, engine, source)
			a, b, c := g.Root.Children["a"], g.Root.Children["b"], g.Root.Children["c"]
			dx, dy := b.TopLeft.X-a.TopLeft.X-a.Width, c.TopLeft.Y-a.TopLeft.Y-a.Height
			if dx != 16 || dy != 16 {
				t.Errorf("unlabeled adjacent links changed the gaps to %g × %g", dx, dy)
			}
		})
	}
}
