package d2lib

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2renderers/d2svg"
)

func TestAnnotationNewlineMatchesHTMLBreak(t *testing.T) {
	const src = `a{annotation: "foo<br/>bar" { shape:circle; }}
b{annotation: "foo\nbar" { shape:circle; }}
`
	engine := "dagre"
	diagram, _, err := Compile(context.Background(), src, &CompileOptions{
		Layout: &engine,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				return d2dagrelayout.Layout(ctx, g, nil)
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		shape := shapeOf(t, diagram, id)
		if shape.Annotation == nil || shape.Annotation.Label != "foo<br/>bar" {
			t.Fatalf("%s annotation label = %#v, want foo<br/>bar", id, shape.Annotation)
		}
	}
	if shapeOf(t, diagram, "a").Annotation.LabelHeight != shapeOf(t, diagram, "b").Annotation.LabelHeight {
		t.Fatalf("<br/> height %d != \\n height %d", shapeOf(t, diagram, "a").Annotation.LabelHeight, shapeOf(t, diagram, "b").Annotation.LabelHeight)
	}

	out, err := d2svg.Render(diagram, nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out)
	if strings.Contains(svg, "foo bar") {
		t.Fatal(`\n still rendered as one line, "foo bar"`)
	}
	notes := regexp.MustCompile(`<text[^>]*class="md-text[^"]*"[^>]*>([^<]*)</text>`).FindAllStringSubmatch(svg, -1)
	var got []string
	for _, note := range notes {
		got = append(got, note[1])
	}
	want := []string{"foo", "bar", "foo", "bar"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("annotation lines %q, want %q", got, want)
	}
}
