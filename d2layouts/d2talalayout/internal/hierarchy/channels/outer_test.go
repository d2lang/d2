package channels

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestOuterArcSelection(t *testing.T) {
	// The best single arc (1,6) blocks both (0,3) and (4,7).
	// The latter can also each hold one shorter arc. The shorter
	// arcs share a track, as do the two longer ones above them.
	for _, incoming := range []bool{false, true} {
		heads := make([]int, 10)
		choices := []outerArc{{}}
		add := func(lo, hi, gain int) {
			l := &link{a: &cell{}, b: &cell{}}
			choices = append(choices, outerArc{link: l, x: 42, lo: lo, gain: gain, next: heads[hi]})
			heads[hi] = len(choices) - 1
		}
		add(1, 6, 9)
		add(0, 3, 5)
		add(4, 7, 5)
		add(1, 2, 2)
		add(5, 6, 2)
		add(0, 7, 4)
		if !selectOuterArcs(heads, choices, incoming) {
			t.Fatal("unused outer face")
		}
		for i, want := range []int8{0, 2, 2, 1, 1, 0} {
			l := choices[i+1].link
			track, x, slot := l.outerTrack, l.ex, l.slotB
			if !incoming {
				track, x, slot = -track, l.dx, l.slotA
			}
			if track != want || track != 0 && (x != 42 || slot != -1) {
				t.Errorf("arc %d incoming %t got track %d at %g slot %d, want track %d", i, incoming, track, x, slot, want)
			}
		}
	}
}

func TestOuterRankCaptions(t *testing.T) {
	// A second fitting pass for a wide caption must keep both sides
	// of every occupied gap fixed.
	const size = 8
	var pairs [][2]int
	for rank := range 2 {
		for i := range size {
			for _, step := range []int{0, 1, 3} {
				pairs = append(pairs, [2]int{rank*size + i, (rank+1)*size + (i+step)%size})
			}
		}
	}
	for _, dir := range []geo.Orientation{geo.Bottom, geo.Top, geo.Left, geo.Right} {
		g := testGraph(3*size, pairs)
		g.Directions[nil] = dir
		for i, e := range g.Edges {
			if i%4 == 0 {
				e.Label = &layoutgraph.Label{Text: "synchronization", Width: 168, Height: 23}
			}
		}
		if ok, err := Layout(t.Context(), g); err != nil || !ok {
			t.Fatalf("direction %v handled = %t, error = %v", dir, ok, err)
		}
		outer := 0
		for _, e := range g.Edges {
			if len(e.Points) < 2 {
				t.Fatalf("edge %d has no route", e.ID)
			}
			for i, pt := range e.Points[1:] {
				seg := segmentBox(*e.Points[i], *pt)
				if seg.x < 0 || seg.y < 0 {
					outer++
				}
				for _, v := range g.Nodes {
					if seg.hits(captionBox(v.TopLeft, v.Width, v.Height), -1) {
						t.Errorf("direction %v edge %d runs through node %d", dir, e.ID, v.ID)
					}
				}
			}
		}
		if outer == 0 {
			t.Errorf("direction %v did not use an outside track", dir)
		}
	}
}
