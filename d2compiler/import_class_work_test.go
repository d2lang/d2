package d2compiler_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2ir"
)

// Projects that reuse authored shapes or styles should not have to inline
// them to fit the default variable-substitution budget (issue #3198).
func TestOrdinaryImportAndClassWork(t *testing.T) {
	t.Parallel()

	var services, selections strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&services, "service%d: Service %d {shape: image; icon: https://icons.example.com/dev%%2Fdocker.svg; link: https://service%d.example.com/}\n", i, i, i)
	}
	selections.WriteString("group: {\n")
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&selections, "s%d: @common.service%d\n", i, i)
	}
	selections.WriteString("}\nother: @common.service30\n")

	const style = "style: {fill: honeydew; stroke: seagreen; stroke-width: 2; opacity: 0.8; font-size: 14}"
	var library, nodes, edges, layers strings.Builder
	library.WriteString("classes: {\n")
	for i := range 127 {
		fmt.Fprintf(&library, "# Shared style for component %d\ncard%d: {%s}\n", i, i, style)
	}
	library.WriteString("}\n")
	fmt.Fprintf(&nodes, "classes.card: {%s}\n", style)
	fmt.Fprintf(&edges, "classes.wire: {%s}\n", style)
	for i := range 512 {
		fmt.Fprintf(&nodes, "node%d.class: card\n", i)
		fmt.Fprintf(&edges, "a%d -> b%d: {class: wire}\n", i, i)
	}

	// Each layer copies the classes of the board above it.
	layers.WriteString("...@common\n")
	for i := range 20 {
		fmt.Fprintf(&layers, "layers.page%d.card.class: card%d\n", i, i)
	}

	for _, tc := range []struct {
		name, lib, source string
		path              []string
		label, fill       string
		edges             int
	}{
		{name: "selective imports", lib: services.String(), source: selections.String(), path: []string{"other"}, label: "Service 30"},
		{name: "imported stylesheet", lib: library.String(), source: "...@common\ncard.class: card126\n", path: []string{"card"}, fill: "honeydew"},
		{name: "repeated node class", source: nodes.String(), path: []string{"node511"}, fill: "honeydew"},
		{name: "repeated edge class", source: edges.String(), edges: 512},
		{name: "classes shared by layers", lib: library.String(), source: layers.String(), path: []string{"card"}, fill: "honeydew"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := &d2compiler.CompileOptions{FS: fstest.MapFS{"common.d2": {Data: []byte(tc.lib)}}}
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(tc.source), opts)
			if err != nil {
				t.Fatal(err)
			}
			if tc.edges != 0 {
				if len(g.Edges) != tc.edges || g.Edges[tc.edges-1].Style.Stroke == nil || g.Edges[tc.edges-1].Style.Stroke.Value != "seagreen" {
					t.Fatal("class was not applied to the connections")
				}
			} else {
				if len(g.Layers) != 0 {
					g = g.Layers[len(g.Layers)-1]
				}
				obj, ok := g.Root.HasChild(tc.path)
				if !ok {
					t.Fatalf("missing object %v", tc.path)
				}
				if tc.label != "" && obj.Label.Value != tc.label {
					t.Fatalf("label = %q, want %q", obj.Label.Value, tc.label)
				}
				if tc.fill != "" && (obj.Style.Fill == nil || obj.Style.Fill.Value != tc.fill) {
					t.Fatalf("missing class fill %q", tc.fill)
				}
			}

			// An explicitly configured limit still bounds the combined work.
			opts.MaxVariableExpansion = d2ir.DefaultMaxVariableExpansion
			_, _, err = d2compiler.Compile("main.d2", strings.NewReader(tc.source), opts)
			assertVariableExpansionError(t, err, opts.MaxVariableExpansion)
		})
	}

	// The separate allowance still bounds the copies.
	for i := range 40 {
		fmt.Fprintf(&layers, "layers.more%d.card.class: card%d\n", i, i)
	}
	opts := &d2compiler.CompileOptions{FS: fstest.MapFS{"common.d2": {Data: []byte(library.String())}}}
	_, _, err := d2compiler.Compile("main.d2", strings.NewReader(layers.String()), opts)
	if err == nil || !strings.Contains(err.Error(), "import and class expansion exceeds limit") {
		t.Fatalf("got error %v, want the import and class limit", err)
	}
}
