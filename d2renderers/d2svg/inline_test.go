package d2svg_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2animate"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/assert"
)

// Exercise complete exports together. A valid standalone SVG can still borrow
// another drawing's shadows, patterns, gradient stops or legend arrowheads.
func TestInlineSVGResources(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)
	diagram, _, err := d2lib.Compile(context.Background(), `
vars.d2-legend: {
  x: Sender {style.3d: true}
  y: Receiver
  x -> y: Sends {target-arrowhead.shape: circle}
}
x: Source {style.3d: true}
my-shape: {
  class: customer-facing
  tooltip: Details
  style.shadow: true
  style.fill: "radial-gradient(red, blue)"
  style.fill-pattern: dots
}
my-shape -> b: {style.stroke: "linear-gradient(green, yellow)"}
steps.next: {b -> c}
`, &d2lib.CompileOptions{
		Ruler:          ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
	})
	assert.Success(t, err)
	render := func(salt string, animated bool) []byte {
		t.Helper()
		inline := true
		opts := &d2svg.RenderOpts{NoXMLTag: &inline, Salt: &salt, Title: "Orders", Description: "Order flow"}
		var data []byte
		var err error
		if animated {
			opts.MasterID, err = diagram.HashID(&salt)
			assert.Success(t, err)
			frames, err := d2svg.RenderMultiboard(diagram, opts)
			assert.Success(t, err)
			if len(frames) < 2 {
				t.Fatal("expected an animation with repeated paint")
			}
			data, err = d2animate.Wrap(diagram, frames, *opts, 900)
			assert.Success(t, err)
		} else {
			data, err = d2svg.Render(diagram, opts)
			assert.Success(t, err)
		}
		assertUniqueResolvableLocalIRIs(t, data)
		for _, want := range []string{`data-d2-version="`, "customer-facing", "bXktc2hhcGU=", "<marker ", "<clipPath ", "<linearGradient "} {
			if !bytes.Contains(data, []byte(want)) {
				t.Errorf("SVG missing %q", want)
			}
		}
		for _, tag := range []string{"<filter ", "<radialGradient ", "<pattern "} {
			if n := bytes.Count(data, []byte(tag)); n != 1 {
				t.Errorf("%s has %d %s definitions, want one", salt, n, tag)
			}
		}
		if bytes.Contains(data, []byte(`id="grad-`)) || bytes.Contains(data, []byte(`id="shadow-filter"`)) {
			t.Error("an internal paint key reached the page")
		}
		return data
	}
	var page bytes.Buffer
	page.WriteString("<svg>")
	for _, animated := range []bool{false, true} {
		salt := "still"
		if animated {
			salt = "movie"
		}
		first := render(salt, animated)
		if !bytes.Equal(first, render(salt, animated)) {
			t.Fatal("re-rendering the same placement changed its output")
		}
		page.Write(first)
		page.Write(render(salt+"-second", animated))
	}
	page.WriteString("</svg>")
	assertUniqueResolvableLocalIRIs(t, page.Bytes())
}
