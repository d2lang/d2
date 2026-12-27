package d2lib

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestMarkdownWidth(t *testing.T) {
	const md = "Save **changes** before opening the [next page](https://example.org) to continue editing this document."
	const note = "note: |md " + md + " |"
	for _, tc := range []struct {
		name, source, id       string
		labelWidth, frameWidth int
	}{
		{"direct", note + " {width: 180}", "note", 180, 0},
		{"rectangle", note + " {shape: rectangle; width: 180; height: 40}", "note", 170, 0},
		{"parent", "p: {width: 380; " + note + "}", "p.note", 260, 380},
		{"grandparent", "p: {width: 480; q: {" + note + "}}", "p.q.note", 240, 480},
		{"narrower child", "p: {width: 380; " + note + " {width: 150}}", "p.note", 150, 380},
		{"narrower parent", "p: {width: 320; " + note + " {width: 480}}", "p.note", 200, 320},
		{"grid padding", "p: {width: 240; layout: grid {columns: 1; padding: 12}; " + note + "}", "p.note", 216, 240},
		{"grid gap", "p: {width: 240; layout: grid {columns: 1; horizontal-gap: 20}; " + note + "}", "p.note", 200, 240},
		{"equal columns", "p: {width: 210; layout: grid {columns: 2; widths: equal; gap: 10}; " + note + "; b: ok}", "p.note", 90, 210},
		{"implicit columns", "p: {width: 360; layout: grid {gap: 5}; " + note + "; b: |md " + md + " |}", "p.note", 172, 360},
		{"fit columns", "p: {width: 360; layout: grid {columns: 2; widths: fit; gap: 5}; " + note + "; b: |md " + md + " |}", "p.note", 172, 360},
		{"weighted columns", "p: {width: 240; layout: grid {widths: 2 1; gap: 5}; " + note + "; b: |md " + md + " |}", "p.note", 150, 240},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileSizedGrid(t, tc.source)
			s := shapeByID(t, d, tc.id)
			if s.Label != md || s.LabelWidth != tc.labelWidth || s.LabelHeight <= s.FontSize*2 ||
				s.Width < s.LabelWidth || s.Height < s.LabelHeight || label.FromString(s.LabelPosition).IsOutside() {
				t.Fatalf("label %q at %s, %dx%d in %dx%d shape", s.Label, s.LabelPosition, s.LabelWidth, s.LabelHeight, s.Width, s.Height)
			}
			if tc.frameWidth != 0 {
				if p := shapeByID(t, d, "p"); p.Width != tc.frameWidth {
					t.Fatalf("frame grew to %d, want %d", p.Width, tc.frameWidth)
				}
			} else if s.Width != 180 {
				t.Fatalf("shape grew to %d, want 180", s.Width)
			}
			out, err := d2svg.Render(d, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, fragment, ok := strings.Cut(string(out), `class="md md-native">`)
			fragment, _, _ = strings.Cut(fragment, "</g>")
			lines := strings.Count(fragment, "<text ")
			if !ok || lines < 2 || float64(lines*s.FontSize)*textmeasure.MarkdownLineHeight != float64(s.LabelHeight) ||
				!strings.Contains(fragment, `href="https://example.org"`) || !strings.Contains(fragment, `font-weight="bold"`) {
				t.Fatalf("expected %dpx of wrapped SVG lines with formatting, got %s", s.LabelHeight, fragment)
			}
		})
	}
}

func TestMarkdownDashKeepsLastWord(t *testing.T) {
	t.Parallel()
	d, _ := compileSizedGrid(t, `
title: {shape: text; near: top-center; label: |md # Alpha — Beta |}
text: |md Alpha — Beta |
circle: |md Alpha — Beta | {shape: circle}
frame: "" {label: |md Alpha — Beta |; shape: rectangle; child}
text -> circle: |md Alpha — Beta |
`)
	out, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	fragments := strings.Split(string(out), `class="md md-native">`)[1:]
	if len(fragments) != 5 {
		t.Fatalf("got %d Markdown labels, want 5", len(fragments))
	}
	for _, f := range fragments {
		f, _, _ = strings.Cut(f, "</g>")
		if n := strings.Count(f, "<text "); n != 1 || !strings.Contains(f, "Beta") {
			t.Errorf("want one line of text ending in Beta, got %s", f)
		}
	}
}

func BenchmarkMarkdownWidth(b *testing.B) {
	const text = "Save **changes** before opening the [next page](https://example.org) to continue editing this document."
	for _, kind := range []string{"plain", "natural", "repeated", "unique"} {
		b.Run(kind, func(b *testing.B) {
			var source strings.Builder
			source.WriteString("p: {layout: grid {columns: 5; gap: 12}\n")
			if kind != "natural" {
				source.WriteString("width: 1200\n")
			}
			for i := range 100 {
				caption := "|md " + text + " |"
				switch kind {
				case "plain":
					caption = "Save changes"
				case "unique":
					caption = fmt.Sprintf("|md Record %d. %s |", i, text)
				}
				fmt.Fprintf(&source, "a%d: %s\n", i, caption)
			}
			source.WriteString("}")
			src, opts := source.String(), gridCompileOptions()
			b.ReportAllocs()
			for b.Loop() {
				d, _, err := Compile(b.Context(), src, opts)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := d2svg.Render(d, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
