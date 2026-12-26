package d2cli

import (
	"strings"
	"testing"
)

func TestConnectedGridTracks(t *testing.T) {
	// The first row in #3277 has no link. Its height determines the positions
	// of both subsequent links, including the one with a caption.
	const explicit = `layout: grid {rows: 1; columns: 2; gap: 120}
a: Group A {layout: grid {rows: 3; columns: 1; gap: 40}; a1: A1 (taller) {height: 160}; a2; a3}
b: Group B {layout: grid {rows: 3; columns: 1; gap: 40}; b1; b2; b3}
a.a2 -> b.b2: meant to be level
a.a3 -> b.b3`
	const panels = `layout: grid {rows: 1; horizontal-gap: 36}
*.layout: grid {columns: 1; flow: column}
*.layout.gap: 12
events: Events {a: New order; b: Payment; c: Refund; d: Return}
rules: Workers {a: Verify stock; b: Settle; c: Reverse; d: Restock}
outputs: Outputs {a: Warehouse; b: Ledger; c: Card issuer; d: Inventory}
events.a -> rules.a -> outputs.a
events.b -> rules.b -> outputs.b
events.c -> rules.c -> outputs.c
events.d -> rules.d -> outputs.d
`
	const mapped = `a: {x; y; layout: grid; layout.map: |
  y
  x
|}
b: {x; y; layout: grid; layout.map: |
  x
  y
|}
layout: grid; layout.map: |
  b a
|
a.y.height: 160
a.y -> b.x
b.y -> a.x`
	for _, engine := range builtinLayoutNames() {
		for _, tc := range []struct {
			name, source string
			links        int
			columns      bool
		}{
			{"explicit", explicit, 2, false},
			{"transposed", strings.NewReplacer("rows", "columns", "columns", "rows", "height", "width").Replace(explicit), 2, true},
			{"long first row", panels + `rules.a: Verify stock\nCheck price\nReserve\nDispatch`, 8, false},
			{"uneven rows", panels + `events.a: Order\nconfirmed
rules.b: Check tax\nApply fees\nPost credit`, 8, false},
			{"map order", mapped, 2, false},
		} {
			t.Run(engine+"/"+tc.name, func(t *testing.T) {
				g := compileGridRoutes(t, engine, tc.source)
				if len(g.Edges) != tc.links {
					t.Fatalf("got %d links, want %d", len(g.Edges), tc.links)
				}
				if tc.name == "explicit" && g.Root.Children["b"].Children["b1"].Height != 160 {
					t.Error("unconnected first row did not grow to 160px")
				}
				for _, e := range g.Edges {
					a, b := e.Src, e.Dst
					r := e.Route
					if len(r) != 2 || e.IsCurve {
						t.Fatalf("%s: want a single straight segment", e.AbsID())
					}
					if tc.columns {
						if a.TopLeft.X != b.TopLeft.X || a.Width != b.Width || r[0].X != r[1].X {
							t.Errorf("%s: misaligned columns %s, %s", e.AbsID(), a.Box.ToString(), b.Box.ToString())
						}
					} else if a.TopLeft.Y != b.TopLeft.Y || a.Height != b.Height || r[0].Y != r[1].Y {
						t.Errorf("%s: misaligned rows %s, %s", e.AbsID(), a.Box.ToString(), b.Box.ToString())
					}
				}
			})
		}
	}
}

func TestIndependentGridTracks(t *testing.T) {
	const grid = `layout: grid {rows: 1}
*.layout: grid {columns: 1; flow: column; heights: fit}
a: {x.height: 160; y; z}
b: {x; y; z}
`
	const matching = "a.y -> b.y\na.z -> b.z\n"
	for name, extra := range map[string]string{
		"unlinked":          "",
		"one row":           "a.y -> b.y",
		"reciprocal":        "a.y -> b.y\nb.y -> a.y",
		"crossed":           matching + "a.x -> b.y",
		"different gaps":    matching + "b.layout.vertical-gap: 5",
		"unequal counts":    matching + "b.w",
		"different headers": matching + `b: Group\nB`,
		"internal route":    matching + "a.y -> a.y",
	} {
		t.Run(name, func(t *testing.T) {
			g := compileGridRoutes(t, "tala", grid+extra)
			if g.Root.Children["b"].Children["x"].Height >= 160 {
				t.Error("unrelated or incompatible grids shared row heights")
			}
		})
	}
	t.Run("overhanging title", func(t *testing.T) {
		g := compileGridRoutes(t, "tala", `layout: grid {columns: 1; flow: column}
*.layout: grid {rows: 1; widths: fit}
a: Extremely long title that exceeds the width of this panel {x.width: 160; y; z}
b: {x; y; z}
`+matching)
		if g.Root.Children["b"].Children["x"].Width >= 160 {
			t.Error("overhanging title changes column offsets")
		}
	})
	t.Run("unrelated sibling", func(t *testing.T) {
		g := compileGridRoutes(t, "tala", grid+"c: {x.height: 240; y; z}\n"+matching)
		if got := g.Root.Children["b"].Children["x"].Height; got != 160 {
			t.Errorf("got %g, want 160 from the connected sibling only", got)
		}
	})
}
