package channels

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// None of these drawings fits in a single row or column. A parallel
// column must keep the direction of the chain. Splitting the fan must
// leave a route to the hub even for the farthest row.
func TestLargeRanks(t *testing.T) {
	const count = 420
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Top, geo.Left, geo.Right} {
		for _, pattern := range []string{"fan", "chain", "split"} {
			var pairs [][2]int
			for i := 1; i < count; i++ {
				switch pattern {
				case "fan":
					pairs = append(pairs, [2]int{i, 0})
				case "split":
					// Two different sinks and a loose cell rule out
					// the specialized one-hub column arrangement.
					if i > 1 && i < count-1 {
						pairs = append(pairs, [2]int{i, i % 2})
					}
				case "chain":
					pairs = append(pairs, [2]int{i - 1, i})
					if i%7 == 0 && i > 10 {
						pairs = append(pairs, [2]int{i - 10, i})
					}
				}
			}
			g := testGraph(count, pairs)
			g.Directions[nil] = dir
			if ok, err := Layout(t.Context(), g); err != nil || !ok {
				t.Fatalf("direction %v pattern %s handled = %t, error = %v", dir, pattern, ok, err)
			}
			a, b := g.BoundingBox()
			if b.X-a.X > limits.MaxGraphSize || b.Y-a.Y > limits.MaxGraphSize {
				t.Fatalf("direction %v pattern %s overflow %v to %v", dir, pattern, a, b)
			}
			for _, e := range g.Edges {
				if len(e.Points) < 2 {
					t.Fatalf("edge %d has no route", e.ID)
				}
				for i, q := range e.Points[1:] {
					p := e.Points[i]
					if p.X != q.X && p.Y != q.Y {
						t.Fatalf("edge %d is not orthogonal", e.ID)
					}
					if i == 0 || i == len(e.Points)-2 {
						if dir == geo.Bottom && q.Y < p.Y || dir == geo.Top && q.Y > p.Y || dir == geo.Right && q.X < p.X || dir == geo.Left && q.X > p.X {
							t.Fatalf("direction %v pattern %s reversed edge %d", dir, pattern, e.ID)
						}
					}
					seg := segmentBox(*p, *q)
					for _, n := range g.Nodes {
						if seg.hits(captionBox(n.TopLeft, n.Width, n.Height), -1) {
							t.Fatalf("direction %v pattern %s edge %d crosses node %d", dir, pattern, e.ID, n.ID)
						}
					}
				}
			}
		}
	}
}
