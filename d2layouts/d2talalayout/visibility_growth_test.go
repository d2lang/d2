package d2talalayout_test

import (
	"math"
	"testing"
)

// The branch terminals define lanes on the facing rank. In vertical flow
// only Complete needs a little more width. In horizontal flow the top and
// bottom edges of the two terminal boxes are too short before stretching.
func TestHierarchyFitsAutomaticFacesToStraightBranches(t *testing.T) {
	for _, tc := range []struct{ direction, gateway, a, b string }{
		{"down", "Incoming workload", "Read", "Write"},
		{"up", "Incoming workload", "Read", "Write"},
		{"left", "Gateway", "A", "B"},
		{"right", "Gateway", "A", "B"},
	} {
		t.Run(tc.direction, func(t *testing.T) {
			source := "layout: hierarchical\ndirection: " + tc.direction + "\nh: " + tc.gateway + "\na: " + tc.a + "\nb: " + tc.b + "\nq: Complete\n"
			diagram := compileRoutingDiagram(t, t.Context(), source+"h -> a -> q\nh -> b -> q", 1, nil)
			before := compileRoutingDiagram(t, t.Context(), source, 1, nil)
			changed := 0
			for _, n := range diagram.Shapes {
				for _, m := range before.Shapes {
					if m.ID != n.ID {
						continue
					}
					w, h := n.Width-m.Width, n.Height-m.Height
					if w == 0 && h == 0 {
						continue
					}
					if n.ID != "q" && n.ID != "h" {
						t.Fatalf("a branch grew: %s", n.ID)
					}
					if tc.direction == "up" || tc.direction == "down" {
						if w <= 0 || w > max(min(m.Width, m.Height), 60) || h != 0 {
							t.Fatalf("%s size changed by %d×%d", n.ID, w, h)
						}
					} else if h <= 0 || h > max(min(m.Width, m.Height), 60) || w != 0 {
						t.Fatalf("%s size changed by %d×%d", n.ID, w, h)
					}
					if n.FontSize != m.FontSize {
						t.Fatalf("%s changed font size", n.ID)
					}
					changed++
				}
			}
			if changed == 0 {
				t.Fatal("expected an automatically extended face")
			}
			for _, e := range diagram.Connections {
				if len(e.Route) != 2 || e.Route[0].X != e.Route[1].X && e.Route[0].Y != e.Route[1].Y {
					t.Fatalf("connection %s is not a straight lane: %v", e.ID, e.Route)
				}
				if tc.direction == "left" || tc.direction == "right" {
					for _, n := range diagram.Shapes {
						if n.ID != e.Src && n.ID != e.Dst {
							continue
						}
						offset := e.Route[0].Y - float64(n.Pos.Y)
						if n.ID == "a" || n.ID == "b" {
							if math.Abs(offset-float64(n.Height)/2) > 0.5 {
								t.Errorf("lane %s misses the center of %s", e.ID, n.ID)
							}
						} else if min(offset, float64(n.Height)-offset) < 16 {
							t.Errorf("lane %s grazes a corner of %s", e.ID, n.ID)
						}
					}
				}
			}
		})
	}
}

func TestHierarchyKeepsAuthoredFaceWhenBranchesNeedMoreRoom(t *testing.T) {
	source := `layout: hierarchical
direction: right
Gateway.height: 66
Complete.height: 66
Gateway -> A -> Complete
Gateway -> B -> Complete`
	diagram := compileRoutingDiagram(t, t.Context(), source, 1, nil)
	for _, n := range diagram.Shapes {
		if (n.ID == "Gateway" || n.ID == "Complete") && n.Height != 66 {
			t.Fatalf("%s height %d, want authored 66", n.ID, n.Height)
		}
	}
}
