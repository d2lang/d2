package d2talalayout

import (
	"math"
	"strconv"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

func TestContextPrescaleCapsPropagateThroughEngineLayout(t *testing.T) {
	const src = `layout: hierarchical
direction: down
hub -> a
hub -> b
hub -> c
hub -> d
hub -> e
hub -> f
`
	_, input := directionTestInput(t, src)
	caps := placement.KeywordFlowAxisCaps(input.graph)
	if len(caps) == 0 {
		t.Fatal("expected flow-axis caps for 6-edge hub in layout: hierarchical scope")
	}

	// Pass caps exclusively via context (LayoutOptions.PrescaleCaps left nil)
	// to verify nested trials preserve bar sizing and measured font size.
	ctx := placement.WithPrescaleCaps(t.Context(), caps)
	laidOut, err := engine.Layout(ctx, input.graph, engine.LayoutOptions{Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	if hasBloatedKeywordHub(input.graph, laidOut, caps) {
		t.Fatal("expected context-scoped PrescaleCaps to prevent hub height bloat")
	}
	for _, n := range laidOut.Nodes {
		capSize, ok := caps[n.ID]
		if !ok {
			continue
		}
		if math.Abs(n.Height-capSize.Height) > 1.0 {
			t.Fatalf("hub height=%g, want measured bar height %g", n.Height, capSize.Height)
		}
		if n.Width < capSize.Width-1.0 {
			t.Fatalf("hub width=%g, want at least capped cross-flow span %g", n.Width, capSize.Width)
		}
	}
}

func TestKeywordHierarchyHubBarsAndLeafSpacing(t *testing.T) {
	// Layered service DAG in a layout: hierarchical scope with multi-edge hubs
	// (hub, bus, sink) and narrow multi-outgoing leaves (n1, n2).
	const src = `layout: hierarchical
direction: down
entry -> hub
hub -> n1
hub -> n2
hub -> n3
hub -> n4
hub -> bus
n1 -> a
n1 -> b
n1 -> c
n2 -> b
n2 -> c
n2 -> d
n3 -> bus
n4 -> bus
a -> sink
b -> sink
c -> sink
d -> sink
bus -> sink
`
	source, _ := directionTestInput(t, src)
	origHeights := make(map[string]float64, len(source.Objects))
	origFonts := make(map[string]int, len(source.Objects))
	for _, obj := range source.Objects {
		origHeights[obj.ID] = obj.Height
		if obj.Attributes.Style.FontSize != nil {
			if fs, err := strconv.Atoi(obj.Attributes.Style.FontSize.Value); err == nil {
				origFonts[obj.ID] = fs
			}
		}
	}

	if err := Layout(t.Context(), source, nil); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"hub", "bus", "sink", "n1", "n2"} {
		obj, ok := source.Root.HasChild([]string{id})
		if !ok || obj == nil {
			t.Fatalf("missing object %q", id)
		}
		if origH := origHeights[id]; obj.Height > origH+16.0 {
			t.Fatalf("node %q inflated vertically from %.0f to %.0f", id, origH, obj.Height)
		}
		if origFS, ok := origFonts[id]; ok && obj.Attributes.Style.FontSize != nil {
			if fs, err := strconv.Atoi(obj.Attributes.Style.FontSize.Value); err == nil && fs > origFS {
				t.Fatalf("node %q font scaled up from %d to %d", id, origFS, fs)
			}
		}
	}

	// Narrow 3-outgoing leaves should widen cleanly so outgoing flow-face ports
	// have room to separate without cramming.
	for _, id := range []string{"n1", "n2"} {
		leaf, ok := source.Root.HasChild([]string{id})
		if !ok || leaf == nil {
			t.Fatalf("missing node %q", id)
		}
		if leaf.Width < 80 {
			t.Fatalf("expected 3-outgoing narrow leaf %q to widen to >=80px, got %.1f", id, leaf.Width)
		}
	}
}
