package d2grid

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func mapGraph(t *testing.T, source string) *d2graph.Graph {
	t.Helper()
	g, _, err := d2compiler.Compile("map.d2", strings.NewReader(source), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Supply predictable measurements so these tests don't depend on fonts.
	g.Root.Box = &geo.Box{}
	for _, o := range g.Objects {
		o.Box = &geo.Box{Width: 80, Height: 40}
	}
	return g
}

func TestGridMapTracks(t *testing.T) {
	g := mapGraph(t, `layout: grid; layout.map: |
  header header _ nav
  a      b      _ nav
  _      _      _ _
  footer footer _ _
|
layout.gap: 11
layout.horizontal-gap: 10
b; nav; a; footer; Header
`)
	cells := g.Root.Children
	cells["header"].Width = 201
	cells["nav"].Height = 101
	gd, err := layoutGrid(g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gd.width != 341 || gd.height != 203 {
		t.Fatalf("grid size %g×%g, want 341×203", gd.width, gd.height)
	}
	for id, want := range map[string][4]float64{
		"header": {0, 0, 201, 45},
		"a":      {0, 56, 96, 45},
		"b":      {106, 56, 95, 45},
		"nav":    {261, 0, 80, 101},
		"footer": {0, 163, 201, 40},
	} {
		o := cells[id]
		if got := [4]float64{o.TopLeft.X, o.TopLeft.Y, o.Width, o.Height}; got != want {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
	}
}

func TestGridMapEqualSpansIgnoreDeclarationOrder(t *testing.T) {
	for _, order := range []string{"a; b", "b; a"} {
		g := mapGraph(t, order+`
layout: grid; layout.map: |
  a a _
  _ b b
|
layout.gap: 0
`)
		gd, err := layoutGrid(g, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		a, b := g.Root.Children["a"], g.Root.Children["b"]
		if gd.width != 120 || a.Width != 80 || b.Width != 80 || a.TopLeft.X != 0 || b.TopLeft.X != 40 {
			t.Errorf("%s: width %g, a %v, b %v", order, gd.width, a.Box.ToString(), b.Box.ToString())
		}
	}
}

func TestGridMapTwoAxisSpan(t *testing.T) {
	g := mapGraph(t, `"Core box"
layout: grid; layout.map: |
  a b          c          d
  e "Core box" "Core box" f
  g "Core box" "Core box" h
  i j          k          l
|
a; b; c; d; e; f; g; h; i; j; k; l
`)
	if _, err := layoutGrid(g, nil, nil); err != nil {
		t.Fatal(err)
	}
	o := g.Root.ChildrenArray[0]
	if got := [4]float64{o.TopLeft.X, o.TopLeft.Y, o.Width, o.Height}; got != [4]float64{120, 80, 200, 120} {
		t.Errorf("2×2 area bounds %v", got)
	}
}

func TestGridMapAspectAndOutsideLabel(t *testing.T) {
	g := mapGraph(t, `layout: grid; layout.map: |
  c c
  a b
|
layout.gap: 0
c: Circle {shape: circle}
a; b
`)
	c := g.Root.Children["c"]
	c.Width = 40
	c.LabelPosition = new(label.OutsideBottomCenter.String())
	c.LabelDimensions.Width, c.LabelDimensions.Height = 100, 24
	if _, err := layoutGrid(g, nil, nil); err != nil {
		t.Fatal(err)
	}
	if c.Width != c.Height || c.Center().X != 80 {
		t.Errorf("circle not centered within span: %s", c.Box.ToString())
	}
	if c.GetLabelTopLeft().Y+float64(c.LabelDimensions.Height) > g.Root.Children["a"].TopLeft.Y {
		t.Fatal("outside label overlaps the next row")
	}
}

func TestGridMapBarConnections(t *testing.T) {
	g := mapGraph(t, `layout: grid; layout.map: |
  bar bar rail
  a   b   rail
|
a -> bar
bar -> b
rail -> b
bar -> rail
`)
	if err := Layout(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	for i, want := range [][4]float64{
		{40, 80, 40, 40},
		{160, 40, 160, 80},
		{240, 100, 200, 100},
		{200, 20, 240, 20},
	} {
		r := g.Edges[i].Route
		if len(r) != 2 || [4]float64{r[0].X, r[0].Y, r[1].X, r[1].Y} != want {
			t.Errorf("edge %d: want straight route %v, got %v", i, want, r)
		}
	}
}

func TestGridMapLoopsWidenOnlyTheirGutter(t *testing.T) {
	g := mapGraph(t, `layout: grid; layout.map: |
  bar bar bar
  a   b   c
|
layout.gap: 0
c; b; bar; a
a -> a
bar -> bar
`)
	if err := Layout(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	a, b, c, bar := g.Root.Children["a"], g.Root.Children["b"], g.Root.Children["c"], g.Root.Children["bar"]
	_, _, right, _ := routeBounds(g.Edges[0])
	if right <= a.TopLeft.X+a.Width || right >= b.TopLeft.X || b.TopLeft.X+b.Width != c.TopLeft.X {
		t.Fatalf("loop reaches %g, b %s, c %s", right, b.Box.ToString(), c.Box.ToString())
	}
	if bar.Width != c.TopLeft.X+c.Width || g.Edges[1].Route[0].X != bar.Width {
		t.Fatal("wide bar or its loop no longer reaches the final column")
	}
}

func TestGridMapRejectsMalformedLayoutInput(t *testing.T) {
	for _, gap := range []string{"-1", "1.5", "99999999999999999999"} {
		root := dimensionedGridRoot("1", "1", 1)
		root.ChildrenArray[0].IDVal = "a"
		root.GridMap = map[string]d2graph.GridArea{"a": {Rows: 1, Columns: 1}}
		root.HorizontalGap = &d2graph.Scalar{Value: gap}
		if _, err := newGridDiagram(root); err == nil {
			t.Errorf("accepted malformed gap %q", gap)
		}
	}
	for name, invalid := range map[string]d2graph.GridArea{
		"negative row":       {Row: -1, Rows: 1, Columns: 1},
		"empty span":         {Column: 1, Rows: 1},
		"overflowing span":   {Column: 1, Rows: 1, Columns: math.MaxInt},
		"overflowing origin": {Row: math.MaxInt, Rows: 1, Columns: 1},
		"overlap":            {Rows: 1, Columns: 1},
	} {
		t.Run(name, func(t *testing.T) {
			root := dimensionedGridRoot("1", "2", 2)
			root.ChildrenArray[0].IDVal, root.ChildrenArray[1].IDVal = "a", "b"
			root.GridMap = map[string]d2graph.GridArea{
				"a": {Rows: 1, Columns: 1}, "b": invalid,
			}
			if _, err := newGridDiagram(root); err == nil {
				t.Fatal("accepted malformed grid-map")
			}
		})
	}
}
