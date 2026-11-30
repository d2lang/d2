package d2svg_test

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/util-go/assert"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestImageShapeMixinBorderRadiusAndNullSrcRender(t *testing.T) {
	t.Parallel()

	const script = `
classes.rounded: { icon.style.border-radius: 7 }
classes.poster: { shape: image { src: https://example.com/default.png; fit: cover } }

mixin: { class: rounded; shape: image { src: https://example.com/art.png } }
cleared: { class: poster; shape.src: null; icon: https://example.com/override.png }
`
	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)

	layoutResolver := func(string) (d2graph.LayoutGraph, error) {
		return d2dagrelayout.DefaultLayout, nil
	}
	diagram, _, err := d2lib.Compile(log.WithTB(context.Background(), t), script, &d2lib.CompileOptions{
		Ruler:          ruler,
		LayoutResolver: layoutResolver,
	})
	assert.Success(t, err)

	out, err := d2svg.Render(diagram, nil)
	assert.Success(t, err)
	rendered := string(out)

	if !strings.Contains(rendered, "<clipPath") || !strings.Contains(rendered, `clip-path="url(#`) {
		t.Fatalf("expected mixin image shape to render clipPath and clip-path, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "https://example.com/override.png") {
		t.Fatalf("expected cleared class shape.src to render fallback icon URL, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "https://example.com/default.png") {
		t.Fatalf("expected cleared class shape.src not to render default URL, got:\n%s", rendered)
	}
}
