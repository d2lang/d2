package d2svg_test

import (
	"context"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/assert"
)

func TestConnectionTooltipRenderedAsTitle(t *testing.T) {
	t.Parallel()

	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)
	layoutResolver := func(string) (d2graph.LayoutGraph, error) {
		return d2dagrelayout.DefaultLayout, nil
	}

	t.Run("with_tooltip", func(t *testing.T) {
		t.Parallel()

		script := `a -> b: { tooltip: "p99 < 5ms & mTLS" }`
		diagram, _, err := d2lib.Compile(log.WithTB(context.Background(), t), script, &d2lib.CompileOptions{
			Ruler:          ruler,
			LayoutResolver: layoutResolver,
		})
		assert.Success(t, err)

		out, err := d2svg.Render(diagram, nil)
		assert.Success(t, err)
		var parsed any
		assert.Success(t, xml.Unmarshal(out, &parsed))

		svg := string(out)
		want := `<title>p99 &lt; 5ms &amp; mTLS</title></g>`
		if !strings.Contains(svg, want) {
			t.Fatalf("expected SVG to contain %q", want)
		}
	})

	t.Run("without_tooltip", func(t *testing.T) {
		t.Parallel()

		diagram, _, err := d2lib.Compile(log.WithTB(context.Background(), t), `a -> b`, &d2lib.CompileOptions{
			Ruler:          ruler,
			LayoutResolver: layoutResolver,
		})
		assert.Success(t, err)

		out, err := d2svg.Render(diagram, nil)
		assert.Success(t, err)
		if strings.Contains(string(out), `<title>`) {
			t.Fatalf("unexpected <title> element for connection without tooltip")
		}
	})
}
