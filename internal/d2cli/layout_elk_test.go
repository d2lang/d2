//go:build !noelk

package d2cli

import (
	"context"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2elklayout"
)

func TestELKLayoutOptions(t *testing.T) {
	wantOpts := d2elklayout.Options{
		Algorithm:       "layered",
		NodeSpacing:     123,
		Padding:         "[top=11,left=22,bottom=33,right=44]",
		EdgeNodeSpacing: 67,
		EdgeEdgeSpacing: go2.Pointer(78),
		SelfLoopSpacing: 89,
		LayeredOptions:  d2elklayout.LayeredOptions{NodeNode: go2.Pointer(35.5), EdgeNode: go2.Pointer(16.), EdgeEdge: go2.Pointer(22.), EdgeRouting: "POLYLINE", WrappingStrategy: "OFF", ForceNodeModelOrder: true, FeedbackEdges: true, MergeEdges: true},
	}
	want := layoutGraphJSON(t, func(ctx context.Context, g *d2graph.Graph) error {
		return d2elklayout.Layout(ctx, g, &wantOpts)
	})
	defaults := layoutGraphJSON(t, d2elklayout.DefaultLayout)
	if defaults == want {
		t.Fatal("test graph does not exercise configured ELK spacing")
	}
	state := layoutOptionsState(t,
		"--elk-algorithm=layered", "--elk-nodeNodeBetweenLayers=123",
		"--elk-padding=[tOp=11,LEFT=22,Bottom=33,rIgHt=44]",
		"--elk-edgeNodeBetweenLayers=67", "--elk-edgeEdgeBetweenLayers=78",
		"--elk-nodeSelfLoop=89", "--elk-nodeNode=35.5", "--elk-edgeNode=16", "--elk-edgeEdge=22",
		"--elk-edgeRouting=pOlYliNe", "--elk-wrappingStrategy=oFf", "--elk-forceNodeModelOrder=tRuE", "--elk-feedbackEdges=TrUe", "--elk-mergeEdges")
	resolve := LayoutResolver(t.Context(), state)
	if err := state.Opts.Flags.Set("elk-nodeNodeBetweenLayers", "234"); err != nil {
		t.Fatal(err)
	}
	layout, err := resolve("elk")
	if err != nil {
		t.Fatal(err)
	}
	if got := layoutGraphJSON(t, layout); got != want {
		t.Fatal("ELK command-line options differ from native options")
	}
	cached, err := resolve("ELK")
	if err != nil {
		t.Fatal(err)
	}
	if got := layoutGraphJSON(t, cached); got != want {
		t.Fatal("changing CLI flags changed an already-resolved ELK layout")
	}
	other, err := LayoutResolver(t.Context(), state)("elk")
	if err != nil {
		t.Fatal(err)
	}
	wantOpts.NodeSpacing = 234
	otherWant := layoutGraphJSON(t, func(ctx context.Context, g *d2graph.Graph) error {
		return d2elklayout.Layout(ctx, g, &wantOpts)
	})
	if got := layoutGraphJSON(t, other); got != otherWant {
		t.Fatal("new ELK resolver did not capture changed options")
	}
	if got := layoutGraphJSON(t, layout); got != want {
		t.Fatal("creating another ELK resolver changed the first")
	}
	defaultLayout, err := LayoutResolver(t.Context(), nil)("elk")
	if err != nil {
		t.Fatal(err)
	}
	if got := layoutGraphJSON(t, defaultLayout); got != defaults {
		t.Fatal("nil CLI state did not select ELK defaults")
	}
}

// Exercise the public CLI, D2 configuration, and SVG renderer together.
func TestELKMergeEdgesDiagramPrecedence(t *testing.T) {
	dir := t.TempDir()
	const fan = "direction: right\nGateway -> Orders\nGateway -> Billing\nGateway -> Events\n"
	render := func(config string, flags ...string) []string {
		t.Helper()
		return renderELKPaths(t, dir, config+fan, 3, flags...)
	}
	const enable = "vars: {d2-config: {data: {elk-mergeEdges: \"tRuE\"}}}\n"
	const disable = "vars: {d2-config: {data: {elk-mergeEdges: \"FaLsE\"}}}\n"
	separate := render("")
	shared := render("", "--elk-mergeEdges")
	if slices.Equal(shared, separate) {
		t.Fatal("merge flag did not change SVG paths")
	}
	if !slices.Equal(render("", "--elk-mergeEdges=tRuE"), shared) || !slices.Equal(render("", "--elk-mergeEdges=fAlSe"), separate) {
		t.Fatal("mixed-case merge flags produced different paths")
	}
	if !slices.Equal(render(enable, "--elk-mergeEdges=fAlSe"), shared) || !slices.Equal(render(disable, "--elk-mergeEdges=tRuE"), separate) {
		t.Fatal("diagram configuration did not override the CLI flag")
	}
	if _, err := runLayoutCLI(t, dir, nil, "--layout=elk", "--elk-edgeRouting=unsupported", "diagram.d2", "-"); err == nil || !strings.Contains(err.Error(), "elk-edgeRouting") || !strings.Contains(err.Error(), "expected orthogonal or polyline") {
		t.Fatalf("invalid routing diagnostic: %v", err)
	}
}

func TestELKAlgorithmAndStressLengthFromDiagram(t *testing.T) {
	dir := t.TempDir()
	const chain = "Client -> API -> Store\n"
	const config = "vars: {d2-config: {data: {elk-algorithm: StReSs; elk-stressDesiredEdgeLength: 200}}}\n"
	layered := renderELKPaths(t, dir, chain, 2)
	standard := renderELKPaths(t, dir, chain, 2, "--elk-algorithm=stress")
	long := renderELKPaths(t, dir, chain, 2, "--elk-algorithm=ORG.ECLIPSE.ELK.STRESS", "--elk-stressDesiredEdgeLength=200")
	if slices.Equal(layered, standard) || slices.Equal(standard, long) {
		t.Fatal("selecting stress and doubling its edge length should each change the rendered connections")
	}
	fromData := renderELKPaths(t, dir, config+chain, 2, "--elk-algorithm=force", "--elk-stressDesiredEdgeLength=60")
	if !slices.Equal(fromData, long) {
		t.Fatal("the diagram's algorithm and stress length should override both CLI flags")
	}
	if got := renderELKPaths(t, dir, chain, 2, "--elk-stressDesiredEdgeLength=200"); !slices.Equal(got, layered) {
		t.Fatal("a stress option changed the default layered layout")
	}
}

func renderELKPaths(t *testing.T, dir, source string, wantEdges int, flags ...string) []string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "diagram.d2"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--layout=elk"}, flags...)
	svg, err := runLayoutCLI(t, dir, nil, append(args, "diagram.d2", "-")...)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	decoder := xml.NewDecoder(strings.NewReader(svg))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "path" {
			continue
		}
		var class, d string
		for _, attr := range start.Attr {
			switch attr.Name.Local {
			case "class":
				class = attr.Value
			case "d":
				d = attr.Value
			}
		}
		if slices.Contains(strings.Fields(class), "connection") {
			paths = append(paths, d)
		}
	}
	if len(paths) != wantEdges {
		t.Fatalf("got %d connection paths, want %d", len(paths), wantEdges)
	}
	return paths
}

func TestLayoutFeaturesFollowRenderTarget(t *testing.T) {
	directory := t.TempDir()
	const source = `root -> other
layers: {
  pinned: {a.top: 40}
  plain: {x -> y}
  nested: {
    x -> y
    layers.detail: {a; b.near: a}
  }
}
scenarios.alternate: {b.left: 80}
steps.first: {c.top: 10}
`
	if err := os.WriteFile(filepath.Join(directory, "input.d2"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target, wantError string
	}{
		{"", ""},
		{"plain", ""},
		{"layers.pinned", "does not support locked positions"},
		{"scenarios.alternate", "does not support locked positions"},
		{"steps.first", "does not support locked positions"},
		{"layers.nested", ""},
		{"nested.detail", "only supports constant values"},
		{"layers.nested.*", `board "detail"`},
		{"*", `board "pinned"`},
		{"missing", "not found"},
	} {
		t.Run("target="+tc.target, func(t *testing.T) {
			_, err := runLayoutCLI(t, directory, nil, "--layout=elk", "--target="+tc.target, "input.d2", "output.json")
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("target %q: got %v, want %q", tc.target, err, tc.wantError)
			}
		})
	}
	if err := os.WriteFile(filepath.Join(directory, "root.d2"), []byte("pin.top: 40\nlayers.plain: {x -> y}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runLayoutCLI(t, directory, nil, "--layout=elk", "--target=plain", "root.d2", "output.svg"); err != nil {
		t.Fatalf("unselected root must not constrain the selected layer: %v", err)
	}
}
