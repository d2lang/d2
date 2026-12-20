package d2elklayout

import (
	"reflect"
	"sort"
	"testing"

	"github.com/d2lang/d2/d2graph"
)

// issue3254 is the diagram of d2lang/d2#3254. Its edges leave the children of
// src in an order that the layout, left to its own devices, does not keep.
const issue3254 = `
src: {p; q; r}
data: {n1; n2; n3; n4}
src.r -> data.n1
src.p -> data.n4
src.q -> data.n2
`

// sortedAlongLayers returns ids sorted along the axis on which the layout
// places the children of a layer: left to right when the diagram runs down or
// up, top to bottom when it runs right or left.
func sortedAlongLayers(t *testing.T, g *d2graph.Graph, ids []string) []string {
	t.Helper()
	vertical := g.Root.Direction.Value == "right" || g.Root.Direction.Value == "left"
	sorted := append([]string(nil), ids...)
	pos := func(id string) float64 {
		obj := objectByID(t, g, id)
		if vertical {
			return obj.TopLeft.Y
		}
		return obj.TopLeft.X
	}
	sort.SliceStable(sorted, func(i, j int) bool { return pos(sorted[i]) < pos(sorted[j]) })
	return sorted
}

func layoutDeclarationOrder(t *testing.T, input string, force bool) *d2graph.Graph {
	t.Helper()
	return layoutOptionFixture(t, input, func(opts *ConfigurableOpts) { opts.ForceNodeModelOrder = force })
}

func prefixed(prefix string, names ...string) []string {
	ids := make([]string, len(names))
	for i, name := range names {
		ids[i] = prefix + name
	}
	return ids
}

// TestForceNodeModelOrderAppliesInsideContainers is d2lang/d2#3254:
// elk-forceNodeModelOrder kept the declaration order of the shapes at the
// root only.
func TestForceNodeModelOrderAppliesInsideContainers(t *testing.T) {
	src := prefixed("src.", "p", "q", "r")
	data := prefixed("data.", "n1", "n2", "n3", "n4")

	for _, direction := range []string{"down", "up", "right", "left"} {
		t.Run(direction, func(t *testing.T) {
			g := layoutDeclarationOrder(t, "direction: "+direction+issue3254, true)
			if got := sortedAlongLayers(t, g, src); !reflect.DeepEqual(got, src) {
				t.Errorf("src children = %v, want declaration order %v", got, src)
			}
			if got := sortedAlongLayers(t, g, data); !reflect.DeepEqual(got, data) {
				t.Errorf("data children = %v, want declaration order %v", got, data)
			}
		})
	}

	t.Run("without the option the layout is the one it was", func(t *testing.T) {
		g := layoutDeclarationOrder(t, issue3254, false)
		want := prefixed("data.", "n3", "n1", "n2", "n4")
		if got := sortedAlongLayers(t, g, data); !reflect.DeepEqual(got, want) {
			t.Errorf("data children = %v, want %v, the order the layout gave before the option reached containers", got, want)
		}
	})

	t.Run("nested containers and crossing edges", func(t *testing.T) {
		const input = `
west: {a1; a2; a3; a4; a5; a6; a7; a8}
outer: {
  mid: {b1; b2; b3; b4; b5; b6; b7; b8}
  tail
}
west.a1 -> outer.mid.b8
west.a2 -> outer.mid.b7
west.a3 -> outer.mid.b6
west.a4 -> outer.mid.b5
west.a5 -> outer.mid.b4
west.a6 -> outer.mid.b3
west.a7 -> outer.mid.b2
west.a8 -> outer.mid.b1
outer.mid.b3 -> outer.tail
`
		g := layoutDeclarationOrder(t, input, true)
		for _, ids := range [][]string{
			prefixed("west.", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8"),
			prefixed("outer.mid.", "b1", "b2", "b3", "b4", "b5", "b6", "b7", "b8"),
		} {
			if got := sortedAlongLayers(t, g, ids); !reflect.DeepEqual(got, ids) {
				t.Errorf("children = %v, want declaration order %v", got, ids)
			}
		}
	})
}

// TestNestedModelOrderRequest checks the options a container is sent with.
func TestNestedModelOrderRequest(t *testing.T) {
	withOption := func(configure func(*ConfigurableOpts)) *elkOpts {
		opts := DefaultOpts
		opts.ForceNodeModelOrder = true
		configure(&opts)
		return newContainerLayoutOptions(&opts)
	}
	ordered := func(o *elkOpts) bool {
		return o.ConsiderModelOrder == "NODES_AND_EDGES" && o.CycleBreakingStrategy == "GREEDY_MODEL_ORDER" && o.ForceNodeModelOrder
	}
	unordered := func(o *elkOpts) bool {
		return o.ConsiderModelOrder == "NONE" && o.CycleBreakingStrategy == "GREEDY" && !o.ForceNodeModelOrder
	}

	if o := withOption(func(*ConfigurableOpts) {}); !ordered(o) {
		t.Errorf("container options with elk-forceNodeModelOrder = consider %q, cycle %q, force %t; want the root's model-order profile",
			o.ConsiderModelOrder, o.CycleBreakingStrategy, o.ForceNodeModelOrder)
	}
	if o := withOption(func(opts *ConfigurableOpts) { opts.WrappingStrategy = "OFF" }); !ordered(o) {
		t.Error("wrapping OFF turned container model order off")
	}
	if o := newContainerLayoutOptions(&DefaultOpts); !unordered(o) {
		t.Errorf("container options without elk-forceNodeModelOrder = consider %q, cycle %q, force %t; want NONE/GREEDY/false",
			o.ConsiderModelOrder, o.CycleBreakingStrategy, o.ForceNodeModelOrder)
	}

	// elk-go panics for these (see TestNestedModelOrderCrashCases): their
	// containers stay as they were.
	for name, configure := range map[string]func(*ConfigurableOpts){
		"merged edges": func(opts *ConfigurableOpts) { opts.MergeEdges = true },
		"single edge":  func(opts *ConfigurableOpts) { opts.WrappingStrategy = "SINGLE_EDGE" },
		"multi edge":   func(opts *ConfigurableOpts) { opts.WrappingStrategy = "MULTI_EDGE" },
		"mrtree":       func(opts *ConfigurableOpts) { opts.Algorithm = "mrtree" },
		"stress":       func(opts *ConfigurableOpts) { opts.Algorithm = "stress" },
		"force":        func(opts *ConfigurableOpts) { opts.Algorithm = "force" },
		"radial":       func(opts *ConfigurableOpts) { opts.Algorithm = "radial" },
		"fixed":        func(opts *ConfigurableOpts) { opts.Algorithm = "fixed" },
	} {
		if o := withOption(configure); !unordered(o) {
			t.Errorf("%s: container options = consider %q, cycle %q, force %t; want NONE/GREEDY/false",
				name, o.ConsiderModelOrder, o.CycleBreakingStrategy, o.ForceNodeModelOrder)
		}
	}
	if o := withOption(func(opts *ConfigurableOpts) { opts.Algorithm = "layered" }); !ordered(o) {
		t.Error("an explicit layered algorithm turned container model order off")
	}

	// The root keeps what it always had.
	root := newRootLayoutOptions(&DefaultOpts)
	if root.ConsiderModelOrder != "NODES_AND_EDGES" || root.CycleBreakingStrategy != "GREEDY_MODEL_ORDER" || root.ForceNodeModelOrder {
		t.Errorf("root options changed: consider %q, cycle %q, force %t", root.ConsiderModelOrder, root.CycleBreakingStrategy, root.ForceNodeModelOrder)
	}
}

// TestNestedModelOrderCrashCases lays out the smallest diagrams found for
// which elk-go panics when model-order processing is on in a container: with
// merged edges (elk-mergeEdges) and with wrapped layers (elk-wrappingStrategy).
// With elk-forceNodeModelOrder they must lay out as they do without it.
func TestNestedModelOrderCrashCases(t *testing.T) {
	for name, tc := range map[string]struct {
		input     string
		configure func(*ConfigurableOpts)
	}{
		// "p3order: expected 2 hierarchical ports, but found only 1"
		"merged edges": {
			input: `
outer: {}
outer -> outer.a
outer.b.c -> outer
outer -> outer.b: label
other -> outer.b
other -> outer
`,
			configure: func(opts *ConfigurableOpts) { opts.MergeEdges = true },
		},
		// "layered: long-edge dummy edge lists are inconsistent"
		"wrapped layers": {
			input: `
outer: {}
outer.b -> other
outer.a -> outer.b
outer.b -> outer.a
`,
			configure: func(opts *ConfigurableOpts) { opts.WrappingStrategy = "SINGLE_EDGE" },
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := layoutOptionFixture(t, tc.input, func(opts *ConfigurableOpts) {
				opts.ForceNodeModelOrder = true
				tc.configure(opts)
			})
			for _, obj := range g.Objects {
				if obj.Width == 0 || obj.Height == 0 {
					t.Errorf("%s has no size after layout", obj.AbsID())
				}
			}
		})
	}
}

// TestNestedModelOrderReachesELK checks the request the layout sends for the
// diagram of d2lang/d2#3254: model order below the root is requested for each
// container and for no leaf.
func TestNestedModelOrderReachesELK(t *testing.T) {
	var sent *ELKGraph
	beforeELKHook = func(g *ELKGraph) {
		// The request's option structs are shared; copy what is read.
		sent = &ELKGraph{}
		for _, child := range g.Children {
			c := *child
			o := *child.LayoutOptions
			c.LayoutOptions = &o
			c.Children = nil
			for _, leaf := range child.Children {
				l := *leaf.LayoutOptions
				c.Children = append(c.Children, &ELKNode{ID: leaf.ID, LayoutOptions: &l})
			}
			sent.Children = append(sent.Children, &c)
		}
	}
	defer func() { beforeELKHook = nil }()
	layoutDeclarationOrder(t, issue3254, true)

	if sent == nil || len(sent.Children) != 2 {
		t.Fatalf("request = %+v, want src and data", sent)
	}
	for _, container := range sent.Children {
		o := container.LayoutOptions
		if o.ConsiderModelOrder != "NODES_AND_EDGES" || o.CycleBreakingStrategy != "GREEDY_MODEL_ORDER" || !o.ForceNodeModelOrder {
			t.Errorf("%s: consider %q, cycle %q, force %t; want NODES_AND_EDGES/GREEDY_MODEL_ORDER/true",
				container.ID, o.ConsiderModelOrder, o.CycleBreakingStrategy, o.ForceNodeModelOrder)
		}
		if len(container.Children) == 0 {
			t.Errorf("%s has no children in the request", container.ID)
		}
		for _, leaf := range container.Children {
			if leaf.LayoutOptions.ConsiderModelOrder != "" || leaf.LayoutOptions.ForceNodeModelOrder {
				t.Errorf("%s: leaf options carry model order: %+v", leaf.ID, leaf.LayoutOptions)
			}
		}
	}
}
