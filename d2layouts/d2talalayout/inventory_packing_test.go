package d2talalayout

import (
	"cmp"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func TestInventoryPackingKeepsLeafOrderAndSize(t *testing.T) {
	// The numeric names sort differently from their declaration order.
	const source = "direction: down\nstart -> devices -> end\ndevices: {breaker9; breaker2; breaker7; breaker3; breaker11; breaker1}"
	src := handoffGraph(t, source)
	input, err := newSeedInput(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := inventoryPackingCandidate(t.Context(), src, input, base)
	if err != nil {
		t.Fatal(err)
	}
	if packed.graph == base.graph {
		t.Fatal("expected an inventory trial")
	}
	lookup := func(g *layoutgraph.Graph, name string) *layoutgraph.Node {
		for _, n := range g.Nodes {
			if n.D2ID != nil && *n.D2ID == name {
				return n
			}
		}
		t.Fatalf("missing %s", name)
		return nil
	}
	frame := lookup(packed.graph, "devices")
	leaves := slices.Clone(packed.graph.Containers[frame])
	slices.SortFunc(leaves, func(a, b *layoutgraph.Node) int {
		if c := cmp.Compare(a.TopLeft.Y, b.TopLeft.Y); c != 0 {
			return c
		}
		return cmp.Compare(a.TopLeft.X, b.TopLeft.X)
	})
	if len(leaves) != 6 || leaves[0].TopLeft.Y == leaves[len(leaves)-1].TopLeft.Y {
		t.Fatal("expected multiple shelf rows")
	}
	for i, id := range []string{"breaker9", "breaker2", "breaker7", "breaker3", "breaker11", "breaker1"} {
		want := "devices." + id
		item := leaves[i]
		prior := lookup(base.graph, want)
		if *item.D2ID != want || item.Width != prior.Width || item.Height != prior.Height || !frame.Surrounds(item, 0) {
			t.Fatalf("leaf %s left its ordered cell or changed size", want)
		}
	}
}

func TestInventoryPackingKeepsConnectedAndDirectedContents(t *testing.T) {
	const boxes = "devices: {a;b;c;d}\nstart -> devices -> end\n"
	for _, addition := range []string{"devices.a -> devices.c", "devices.direction: right", "devices.width: 600", "devices.c.near: devices.b"} {
		t.Run(addition, func(t *testing.T) {
			src := handoffGraph(t, boxes+addition)
			input, err := newSeedInput(t.Context(), src)
			if err != nil {
				t.Fatal(err)
			}
			base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := inventoryPackingCandidate(t.Context(), src, input, base)
			if err != nil {
				t.Fatal(err)
			}
			if candidate.graph != base.graph {
				t.Fatal("repacked constrained inventory")
			}
		})
	}
}

func TestInventoryPackingTranslatesConstrainedSiblingAsAUnit(t *testing.T) {
	src := handoffGraph(t, `direction: right
 source -> catalogue -> target
 catalogue: { washer; spring; screw; nut; clip }
 catalogue -> panel
 panel: {
   width: 550
   height: 260
   sensors: {one; two; three}
   status: Ready {label.near: outside-right-center}
 }
 `)
	input, err := newSeedInput(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := inventoryPackingCandidate(t.Context(), src, input, base)
	if err != nil {
		t.Fatal(err)
	}
	if packed.graph == base.graph {
		t.Fatal("expected a trial for the independent catalogue")
	}
	before := map[layoutgraph.EntityID]*layoutgraph.Node{}
	for _, n := range base.graph.Nodes {
		before[n.ID] = n
	}
	for _, n := range packed.graph.Nodes {
		p := before[n.ID]
		if *n.D2ID == "panel" {
			if n.Width != p.Width || n.Height != p.Height {
				t.Fatalf("constrained panel changed from %gx%g to %gx%g", p.Width, p.Height, n.Width, n.Height)
			}
		} else if n.Container != nil && (*n.Container.D2ID == "panel" || *n.Container.D2ID == "panel.sensors") {
			if n.Width != p.Width || n.Height != p.Height || n.TopLeft.X-n.Container.TopLeft.X != p.TopLeft.X-p.Container.TopLeft.X || n.TopLeft.Y-n.Container.TopLeft.Y != p.TopLeft.Y-p.Container.TopLeft.Y || n.Label.Position != p.Label.Position {
				t.Fatalf("constrained subtree geometry changed for %s", *n.D2ID)
			}
		}
	}
}

// Packing the first frame used to squeeze the four captions into a 60-unit
// corridor. The widest label then had four units of clearance on each side.
func TestInventoryPackingLeavesRoomForParallelCaptions(t *testing.T) {
	src := handoffGraph(t, `k8s: Kubernetes
k8s.m1: k8s-master1
k8s.m2: k8s-master2
k8s.m3: k8s-master3
k8s.w1: k8s-worker1
k8s.w2: k8s-worker2
k8s.w3: k8s-worker3
osvc: opensvc
osvc.vm1: VM1
osvc.vm2: VM2
k8s -> osvc: keycloak
k8s -> osvc: heptapod
k8s -> osvc: harbor
k8s -> osvc: vault`)
	if err := Layout(t.Context(), src, nil); err != nil {
		t.Fatal(err)
	}
	diagram, err := d2exporter.Export(t.Context(), src, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range diagram.Connections {
		p := e.GetLabelTopLeft()
		first, last := e.Route[0], e.Route[len(e.Route)-1]
		a, b := p.X-min(first.X, last.X), max(first.X, last.X)-(p.X+float64(e.LabelWidth))
		if first.Y != last.Y || min(a, b) < layoutgraph.NodeGap-1 {
			t.Errorf("%q has %g and %g units of clearance in its corridor, want %d", e.Label, a, b, layoutgraph.NodeGap)
		}
	}
}
