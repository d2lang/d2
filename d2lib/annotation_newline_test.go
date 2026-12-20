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
	if label := shapeOf(t, diagram, "a").Annotation; label == nil || label.Label != "foo<br/>bar" {
		t.Fatalf("br annotation label = %#v, want foo<br/>bar", shapeOf(t, diagram, "a").Annotation)
	}
	if label := shapeOf(t, diagram, "b").Annotation; label == nil || label.Label != "foo  \nbar" {
		t.Fatalf("newline annotation label = %#v, want a hard break", shapeOf(t, diagram, "b").Annotation)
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

func TestAnnotationNewlineKeepsQuoteAndReferenceLink(t *testing.T) {
	const src = `grid-columns: 1
a.annotation: "> foo\n> bar"
b.annotation: "[load\nbalancer]\n\n[load balancer]: https://example.org"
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
	out, err := d2svg.Render(diagram, nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out)
	notes := regexp.MustCompile(`<text[^>]*class="md-text[^"]*"[^>]*>([^<]*)</text>`).FindAllStringSubmatch(svg, -1)
	var got []string
	for _, note := range notes {
		if strings.Contains(note[1], ">") {
			t.Fatalf("blockquote marker leaked into rendered text %q", note[1])
		}
		got = append(got, note[1])
	}
	want := []string{"foo", "bar", "load", "balancer"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("annotation lines %q, want %q", got, want)
	}
	if !strings.Contains(svg, `href="https://example.org"`) {
		t.Fatal("reference link did not resolve to https://example.org")
	}
}
