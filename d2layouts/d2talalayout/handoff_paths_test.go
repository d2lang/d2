package d2talalayout

import (
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// A third panel consumes a copy of one path. The primary continuation and
// the two unbranched paths should all stay straight across the two walls.
const framedHandoffPaths = `direction: right
*.style.font-size: 25
library: {apples; books; videos}
agents: {feed; test; release}
library.apples -> mark -> agents.feed: work
library.books -> fetch -> agents.test: work
library.videos -> write -> agents.release: work
write -> backup.cloud: work
write.height: 120
`

func TestHandoffPathsContinuePastBranch(t *testing.T) {
	for _, direction := range []string{"left", "right"} {
		t.Run(direction, func(t *testing.T) {
			source := strings.Replace(framedHandoffPaths, "direction: right", "direction: "+direction, 1)
			g := handoffGraph(t, source)
			if err := Layout(t.Context(), g, nil); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 6; i += 2 {
				a, b := g.Edges[i].Route, g.Edges[i+1].Route
				if len(a) != 2 || len(b) != 2 || a[0].Y != a[1].Y || b[0].Y != b[1].Y || math.Abs(a[1].Y-b[0].Y) > 1 {
					t.Fatalf("handoff %d interrupts the path (%d incoming points, %d outgoing points)", i/2, len(a), len(b))
				}
				if (a[0].X > a[1].X) != (direction == "left") {
					t.Fatal("reversed handoff direction")
				}
			}
			branch := g.Edges[6].Route
			if len(branch) != 4 || math.Abs(branch[0].Y-g.Edges[5].Route[0].Y) < 20 {
				t.Fatal("side path should have its own outgoing port")
			}
		})
	}
}

func handoffPathTrial(t *testing.T, source string) (base, trial *layoutgraph.Graph) {
	t.Helper()
	g := handoffGraph(t, source)
	input, err := newSeedInput(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	order := make(map[layoutgraph.EntityID]int)
	for i, o := range g.Objects {
		order[input.bindings.objectIDs[o]] = i
	}
	trial, err = engine.HandoffPathCandidate(t.Context(), seed.graph, order)
	if err != nil {
		t.Fatal(err)
	}
	return seed.graph, trial
}

func TestHandoffPathsRejectIncompatibleRanks(t *testing.T) {
	for _, suffix := range []string{"write -> library.videos", "library.apples -> agents.feed", "library.apples -> mark"} {
		t.Run(suffix, func(t *testing.T) {
			base, trial := handoffPathTrial(t, framedHandoffPaths+suffix+"\n")
			if trial != base {
				t.Fatal("incompatible graph produced a trial")
			}
		})
	}
}

// The destination frame grows to fit its title. The branch must turn before
// that frame, or abandon the trial when the column is too narrow.
func TestHandoffPathsClearExpandedFrame(t *testing.T) {
	for _, direction := range []string{"right", "left"} {
		t.Run(direction, func(t *testing.T) {
			source := strings.ReplaceAll(framedHandoffPaths, ": work", "")
			source = strings.Replace(source, "direction: right", "direction: "+direction, 1)
			base, trial := handoffPathTrial(t, source+"backup.label: mmmmmmmmmm\n")
			if trial != base && !pathFrameClearance(trial, layoutgraph.MinRouteNodeClearance) {
				t.Fatal("handoff elbow runs along a widened frame")
			}
		})
	}
}
