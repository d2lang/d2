package d2lib

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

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
