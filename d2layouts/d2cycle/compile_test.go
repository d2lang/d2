package d2cycle_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2cycle"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

// TestCompiledCycle compiles a `shape: cycle` container through d2lib, so the
// test also covers the dispatch in d2layouts (NestedGraphInfo -> LayoutNested
// -> d2cycle.Layout) and the container placement around the ring.
func TestCompiledCycle(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	source := `ring: {
  shape: cycle
  a -> b -> c -> d -> a
  b -> b
}
`
	opts := &d2lib.CompileOptions{Ruler: ruler, LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
		return d2dagrelayout.DefaultLayout, nil
	}}
	diagram, _, err := d2lib.Compile(context.Background(), source, opts, nil)
	require.NoError(t, err)

	shapes := make(map[string]d2target.Shape)
	for _, s := range diagram.Shapes {
		shapes[s.ID] = s
	}
	ring, ok := shapes["ring"]
	require.True(t, ok)
	require.Equal(t, d2target.ShapeCycleDiagram, ring.Type)

	ids := []string{"ring.a", "ring.b", "ring.c", "ring.d"}
	centers := make([]*geo.Point, len(ids))
	center := geo.NewPoint(0, 0)
	for i, id := range ids {
		s, ok := shapes[id]
		require.True(t, ok, id)
		require.True(t, inside(ring, box(s).TopLeft, 0) && inside(ring, geo.NewPoint(box(s).TopLeft.X+box(s).Width, box(s).TopLeft.Y+box(s).Height), 0),
			"%s is not inside the cycle container", id)
		centers[i] = box(s).Center()
		center.X += centers[i].X / float64(len(ids))
		center.Y += centers[i].Y / float64(len(ids))
	}
	// The children sit on one ring of at least MIN_RADIUS around their centroid.
	radius := dist(centers[0], center)
	require.GreaterOrEqual(t, radius, float64(d2cycle.MIN_RADIUS)-1)
	for i, c := range centers {
		require.InDelta(t, radius, dist(c, center), 1.5, ids[i])
	}

	require.Len(t, diagram.Connections, 5)
	for _, conn := range diagram.Connections {
		src, dst := shapes[conn.Src], shapes[conn.Dst]
		require.Greater(t, len(conn.Route), 2, "%s is not drawn as an arc", conn.ID)
		first, last := conn.Route[0], conn.Route[len(conn.Route)-1]
		require.True(t, onBorder(box(src), first), "%s starts at %v, not on the border of %s", conn.ID, first, src.ID)
		require.True(t, onBorder(box(dst), last), "%s ends at %v, not on the border of %s", conn.ID, last, dst.ID)
		if conn.Src == conn.Dst {
			// A self loop leaves the shape and comes back to it.
			out := false
			for _, p := range conn.Route {
				out = out || !box(src).Contains(p)
			}
			require.True(t, out, "%s never leaves %s", conn.ID, src.ID)
			continue
		}
		// Between the two borders the route follows the ring.
		for _, p := range conn.Route[1 : len(conn.Route)-1] {
			require.InDelta(t, radius, dist(p, center), 1.5, "%s point %v is off the ring", conn.ID, p)
		}
	}
}

func box(s d2target.Shape) *geo.Box {
	return geo.NewBox(geo.NewPoint(float64(s.Pos.X), float64(s.Pos.Y)), float64(s.Width), float64(s.Height))
}

func inside(s d2target.Shape, p *geo.Point, slack float64) bool {
	b := box(s)
	return p.X >= b.TopLeft.X-slack && p.X <= b.TopLeft.X+b.Width+slack &&
		p.Y >= b.TopLeft.Y-slack && p.Y <= b.TopLeft.Y+b.Height+slack
}

// onBorder reports whether p is within 1.5 px of the rectangle's outline.
func onBorder(b *geo.Box, p *geo.Point) bool {
	const tol = 1.5
	in := p.X >= b.TopLeft.X-tol && p.X <= b.TopLeft.X+b.Width+tol &&
		p.Y >= b.TopLeft.Y-tol && p.Y <= b.TopLeft.Y+b.Height+tol
	d := math.Min(math.Min(math.Abs(p.X-b.TopLeft.X), math.Abs(p.X-b.TopLeft.X-b.Width)),
		math.Min(math.Abs(p.Y-b.TopLeft.Y), math.Abs(p.Y-b.TopLeft.Y-b.Height)))
	return in && d <= tol
}

func dist(a, b *geo.Point) float64 {
	return math.Hypot(a.X-b.X, a.Y-b.Y)
}
