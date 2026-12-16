package d2lib

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// A label in a neighboring row can put a shared face on a fractional
// coordinate. The shared port alone must never become a one-pixel arrow.
func TestGridSharedBorderDetour(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"top", `layout: grid {gap: 0; rows: 2; flow: row}
n0: a; n1: a; n2: a; n3: a
n1 <-> n0
n0 <-> n2: ok
n2 <-> n0`},
		{"bottom", `layout: grid {gap: 0; columns: 2}
n0: a; n1: a; n2: a; n3: a
n2 <-> n3
n2 <- n0: fetch invoice
n2 <-> n0`},
		{"nested", `rack: Rack {
 layout: grid {gap: 0; columns: 2; rows: 2; padding: 0}
 n0: API; n1: API; n2: API; n3: API
 n2 -> n3
 n0 -> n2: save
 n2 <- n0: save
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			checkGridRoutes(t, g)
			e := g.Edges[0]
			if math.Abs(e.Src.Center().X-e.Dst.Center().X) != (e.Src.Width+e.Dst.Width)/2 {
				t.Fatal("opened the requested zero gap")
			}
			p := e.Route
			if len(p) < 4 || geo.Route(p[:2]).Length() < 12 || geo.Route(p[len(p)-2:]).Length() < 12 {
				t.Fatalf("missing visible detour, got %d points", len(p))
			}
			for i, b := range p[1:] {
				seg := geo.Segment{Start: p[i], End: b}
				for _, n := range g.Objects {
					if !n.IsContainer() && n.Intersects(seg, -1) {
						t.Errorf("arrow passes through %s", n.AbsID())
					}
				}
			}
			if len(d.Connections) != 3 {
				t.Fatalf("lost connection: %d", len(d.Connections))
			}
		})
	}
}

// A large marker can project past the outside of a zero-padding grid.
// A pair that cannot turn side by side needs a gap between the cells.
func TestGridOutsideMarkers(t *testing.T) {
	const cells = `
a: "" {width: 32; height: 32}
b: "" {width: 32; height: 32}
`
	for _, tc := range []struct {
		name, link string
		flush      bool
	}{
		{"one marker", "a -> b: {style.stroke-width: 8; target-arrowhead.shape: circle}", true},
		{"small pair", "a <-> b: {style.stroke-width: 2; source-arrowhead.shape: circle; target-arrowhead.shape: circle}", true},
		{"wide pair", "a <-> b: {style.stroke-width: 8; source-arrowhead.shape: circle; target-arrowhead.shape: circle}", false},
		{"long marker", "a <- b: {style.stroke-width: 12; source-arrowhead.shape: box}", false},
	} {
		for _, cols := range []int{1, 2} {
			for _, nested := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/columns=%d/nested=%v", tc.name, cols, nested), func(t *testing.T) {
					src := fmt.Sprintf("layout: grid {columns: %d; gap: 0}", cols) + cells + tc.link
					prefix := ""
					if nested {
						src = "panel: \"\" {\n" + src + "\nlayout.padding: 0\n}"
						prefix = "panel."
					}
					d, _ := compileSizedGrid(t, src)
					a, b := shapeByID(t, d, prefix+"a"), shapeByID(t, d, prefix+"b")
					gap := b.Pos.X - a.Pos.X - a.Width
					if cols == 1 {
						gap = b.Pos.Y - a.Pos.Y - a.Height
					}
					e := d.Connections[0]
					if (gap == 0) != tc.flush || (len(e.Route) > 2) != tc.flush {
						t.Fatalf("gap %d, route %v", gap, e.Route)
					}
					lo, hi := d.BoundingBox()
					if nested {
						p := shapeByID(t, d, "panel")
						lo = p.Pos
						hi.X, hi.Y = p.Pos.X+p.Width, p.Pos.Y+p.Height
					}
					check := func(x, y, pad float64) {
						t.Helper()
						if x-pad < float64(lo.X) || y-pad < float64(lo.Y) || x+pad > float64(hi.X) || y+pad > float64(hi.Y) {
							t.Errorf("ink at (%v,%v) with radius %v exceeds %v..%v", x, y, pad, lo, hi)
						}
					}
					for _, p := range e.Route[1 : len(e.Route)-1] {
						check(p.X, p.Y, e.StrokeWidth/2)
					}
					for i, arrow := range []d2target.Arrowhead{e.SrcArrow, e.DstArrow} {
						last := len(e.Route) - 1
						p, q := e.Route[0], e.Route[1]
						if i == 1 {
							p, q = e.Route[last], e.Route[last-1]
						}
						_, h := arrow.Dimensions(e.StrokeWidth)
						if p.X == q.X {
							check(p.X, p.Y+math.Copysign(h/2, q.Y-p.Y), h/2)
						} else {
							check(p.X+math.Copysign(h/2, q.X-p.X), p.Y, h/2)
						}
					}
				})
			}
		}
	}
}

func TestGridAdjacentLabelBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("large grid")
	}
	// Scatter the declarations across the diagram. Consecutive blocks
	// of labels then provide almost no geometric pruning.
	const side = 72
	var s strings.Builder
	fmt.Fprintf(&s, "layout: grid {columns: %d; gap: 32}\n", side)
	var pairs [][2]int
	for i := 0; i < side*side; i++ {
		fmt.Fprintf(&s, "s%d\n", i)
		if i%side != 0 {
			pairs = append(pairs, [2]int{i - 1, i})
		}
		if i >= side {
			pairs = append(pairs, [2]int{i - side, i})
		}
	}
	rng := rand.New(rand.NewSource(13))
	for _, j := range rng.Perm(len(pairs)) {
		caption := "sync"
		if j%4 == 0 {
			caption = "fetch settlement details for all billing accounts in tenant"
		}
		fmt.Fprintf(&s, "s%d -> s%d: %s\n", pairs[j][0], pairs[j][1], caption)
	}
	d, g := compileSizedGrid(t, s.String())
	checkGridRoutes(t, g)
	if len(d.Connections) != len(pairs) {
		t.Fatalf("got %d links, want %d", len(d.Connections), len(pairs))
	}
	for _, e := range d.Connections {
		if len(e.Route) != 2 || e.Label == "" || e.GetLabelTopLeft() == nil {
			t.Fatalf("missing direct route or caption on %s", e.ID)
		}
	}
}
