package d2lib

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridPanelRuns(t *testing.T) {
	names := []string{"Ashburn", "Oregon", "Tokyo", "London", "Paris", "Sydney", "Seoul", "Osaka", "Toronto", "Paris West", "Singapore", "Berlin"}
	for _, cols := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			var s strings.Builder
			if cols {
				s.WriteString("layout: grid {rows: 3; gap: 48; flow: column}\n")
			} else {
				s.WriteString("layout: grid {columns: 3; gap: 48}\n")
			}
			for i, name := range names {
				fmt.Fprintf(&s, "R%d: %s {layout: grid {columns: 2}; API; Cache; Queue; SQL}\n", i, name)
			}
			// Deliberately declare the wraps before the links inside each row.
			for _, wrap := range []bool{true, false} {
				for i := 1; i < len(names); i++ {
					if (i%3 == 0) != wrap {
						continue
					}
					a, b := i-1, i
					if reverse {
						a, b = b, a
					}
					fmt.Fprintf(&s, "R%d.API -> R%d.API: sync\n", a, b)
				}
			}
			d, g := compileSizedGrid(t, s.String())
			checkGridRoutes(t, g)
			if len(d.Connections) != len(names)-1 {
				t.Fatal("missing connection")
			}
			topLeft, bottomRight := shapeByID(t, d, "R0"), shapeByID(t, d, "R11")
			right := float64(bottomRight.Pos.X + bottomRight.Width)
			bottom := float64(bottomRight.Pos.Y + bottomRight.Height)
			var runs []geo.Box
			for _, e := range d.Connections {
				a, b := shapeByID(t, d, strings.TrimSuffix(e.Src, ".API")), shapeByID(t, d, strings.TrimSuffix(e.Dst, ".API"))
				pt := e.GetLabelTopLeft()
				x, y, w, h := e.LabelFillBounds(pt.X, pt.Y)
				// The caption center should stay between the panels, even on a
				// three-turn route with one long and one short approach.
				if cols {
					mid := float64(a.Pos.Y+b.Pos.Y+a.Height) / 2
					if math.Abs(y+h/2-mid) > 1.01 {
						t.Errorf("%s caption center y %v, want %v", e.ID, y+h/2, mid)
					}
				} else {
					mid := float64(a.Pos.X+b.Pos.X+a.Width) / 2
					if math.Abs(x+w/2-mid) > 1.01 {
						t.Errorf("%s caption center x %v, want %v", e.ID, x+w/2, mid)
					}
				}
				before := len(runs)
				for j, p := range e.Route {
					if p.X < float64(topLeft.Pos.X) || p.X > right || p.Y < float64(topLeft.Pos.Y) || p.Y > bottom {
						t.Errorf("%s leaves the grid at %v", e.ID, p)
					}
					if j == 0 {
						continue
					}
					q := e.Route[j-1]
					if p.X != q.X && p.Y != q.Y {
						t.Errorf("%s unexpected diagonal at %v", e.ID, p)
					}
					strip := geo.Box{TopLeft: geo.NewPoint(min(p.X, q.X)-2, min(p.Y, q.Y)-2), Width: math.Abs(p.X-q.X) + 4, Height: math.Abs(p.Y-q.Y) + 4}
					for _, ink := range runs[:before] {
						if strip.Overlaps(ink) {
							t.Fatalf("cols=%v reverse=%v %s crosses an earlier link at %v", cols, reverse, e.ID, p)
						}
					}
					runs = append(runs, strip)
				}
			}
		}
	}
}

func TestGridPanelLabelBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("large grid")
	}
	// A board at the object limit. Repeated global scans per caption
	// exhaust the normal routing or label work budget.
	const count = 2000
	var s strings.Builder
	s.WriteString("layout: grid {columns: 50}\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&s, "Rack%d: {layout: grid {columns: 2}; Orders; Cache; Auth; SQL}\n", i)
		if i > 0 {
			fmt.Fprintf(&s, "Rack%d.Orders -> Rack%d.Orders: replicate\n", i-1, i)
		}
	}
	d, g := compileSizedGrid(t, s.String())
	checkGridRoutes(t, g)
	if len(d.Shapes) != 5*count || len(d.Connections) != count-1 {
		t.Fatalf("got %d objects and %d links", len(d.Shapes), len(d.Connections))
	}
	for _, e := range d.Connections {
		if e.Label != "replicate" || e.GetLabelTopLeft() == nil {
			t.Fatalf("missing caption on %s", e.ID)
		}
	}
}
