package d2svg_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/assert"
)

func renderTooltipSVG(t *testing.T, script string) ([]byte, *goquery.Document) {
	t.Helper()
	return renderTooltipSVGWithPad(t, script, nil)
}

func renderTooltipSVGWithPad(t *testing.T, script string, pad *int64) ([]byte, *goquery.Document) {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)
	diagram, _, err := d2lib.Compile(log.WithTB(context.Background(), t), script, &d2lib.CompileOptions{
		Ruler: ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				return d2talalayout.Layout(ctx, g, nil)
			}, nil
		},
	})
	assert.Success(t, err)
	out, err := d2svg.Render(diagram, &d2svg.RenderOpts{Pad: pad})
	assert.Success(t, err)
	var parsed any
	assert.Success(t, xml.Unmarshal(out, &parsed))
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(out))
	assert.Success(t, err)
	return out, doc
}

func floatAttr(t *testing.T, s *goquery.Selection, name string) float64 {
	t.Helper()
	v, ok := s.Attr(name)
	if !ok {
		t.Fatalf("missing %s attribute", name)
	}
	f, err := strconv.ParseFloat(v, 64)
	assert.Success(t, err)
	return f
}

// Tooltips used to show only on mouse hover. A tap or the keyboard focuses
// the icon, and CSS shows the tooltip's box while it has focus.
func TestTooltipOpensOnFocus(t *testing.T) {
	t.Parallel()

	out, doc := renderTooltipSVG(t, `x: {tooltip: "Line one & \"two\"\nLine three"}`)
	svg := string(out)

	triggers := doc.Find("g.tooltip-trigger")
	if triggers.Length() != 1 {
		t.Fatalf("expected 1 tooltip trigger, got %d", triggers.Length())
	}
	trigger := triggers.First()
	for name, want := range map[string]string{
		"tabindex":         "0",
		"role":             "button",
		"aria-description": "",
		"aria-label":       "Line one & \"two\"\nLine three",
	} {
		if got, ok := trigger.Attr(name); !ok || got != want {
			t.Fatalf("trigger %s = %q, want %q", name, got, want)
		}
	}
	// The icon is unchanged, and hover still shows the full title on both.
	if !regexp.MustCompile(`<g transform="translate\(-?\d+ -?\d+\)" class="appendix-icon"><title>Line one &amp; &#34;two&#34;&#xA;Line three</title><svg`).MatchString(svg) ||
		trigger.Find("title").Text() != "Line one & \"two\"\nLine three" {
		t.Fatal("tooltip icon or its hover title changed")
	}
	// A tap elsewhere in the diagram moves focus to the root, closing the box.
	if !regexp.MustCompile(`^<\?xml[^>]*><svg [^>]*tabindex="-1"`).MatchString(svg) {
		t.Fatal("the root SVG must take focus on a tap")
	}

	box := doc.Find("g.tooltip-boxes > g.focus-tooltip")
	if box.Length() != 1 || box.AttrOr("display", "") != "none" {
		t.Fatal("expected one tooltip hidden by default")
	}
	if box.Parent().AttrOr("aria-hidden", "") != "true" {
		t.Fatal("the box repeats the trigger's label and must be hidden from screen readers")
	}
	var lines []string
	box.Find("text").Each(func(_ int, s *goquery.Selection) { lines = append(lines, s.Text()) })
	if strings.Join(lines, "|") != "Line one & \"two\"|Line three" {
		t.Fatalf("unexpected tooltip lines %q", lines)
	}
	if box.Find("rect").Length() != 1 {
		t.Fatal("missing tooltip box background")
	}

	hash := regexp.MustCompile(`class="(d2-\d+) d2-svg"`).FindStringSubmatch(svg)
	if hash == nil {
		t.Fatal("missing diagram class")
	}
	for _, rule := range []string{
		"." + hash[1] + " .tooltip-trigger:nth-child(1):focus-within~.tooltip-boxes>.focus-tooltip:nth-child(1){display:inline}",
	} {
		if !strings.Contains(svg, rule) {
			t.Fatalf("missing CSS rule %s", rule)
		}
	}
}

// The box is drawn on top of the diagram, so it must fit in the viewport even
// when the shape is at the diagram's edge. It sits below the icon, or above it
// when there is no room below.
func TestTooltipFocusBoxStaysInViewport(t *testing.T) {
	t.Parallel()

	wide := strings.Repeat("a long tooltip that is wider than the diagram ", 3)
	tall := strings.Repeat("line\\n", 12) + "line"
	for _, tc := range []struct {
		name    string
		tooltip string
		above   bool
	}{
		{"wide", wide, false},
		{"tall", tall, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, doc := renderTooltipSVG(t, "a -> b -> c\nc.tooltip: \""+tc.tooltip+"\"")

			viewBox, _ := doc.Find("svg.d2-svg").First().Attr("viewBox")
			var vb [4]float64
			for i, field := range strings.Fields(viewBox) {
				f, err := strconv.ParseFloat(field, 64)
				assert.Success(t, err)
				vb[i] = f
			}
			rect := doc.Find("g.focus-tooltip rect").First()
			x, y := floatAttr(t, rect, "x"), floatAttr(t, rect, "y")
			w, h := floatAttr(t, rect, "width"), floatAttr(t, rect, "height")
			if x < vb[0] || x+w > vb[0]+vb[2] {
				t.Fatalf("box x %v..%v is outside the viewport %v..%v", x, x+w, vb[0], vb[0]+vb[2])
			}
			if y < vb[1] || y+h > vb[1]+vb[3] {
				t.Fatalf("box y %v..%v is outside the viewport %v..%v", y, y+h, vb[1], vb[1]+vb[3])
			}

			icon := doc.Find("g.tooltip-trigger").First()
			iconTop := floatAttr(t, icon.Find("circle"), "cy") - float64(d2target.AppendixIconRadius)
			iconBottom := iconTop + 2*float64(d2target.AppendixIconRadius)
			if tc.above && y+h > iconTop {
				t.Fatalf("box (bottom %v) should sit above the icon (top %v)", y+h, iconTop)
			}
			if !tc.above && y < iconBottom {
				t.Fatalf("box (top %v) should sit below the icon (bottom %v)", y, iconBottom)
			}
			if tc.name == "wide" && doc.Find("g.focus-tooltip text").Length() < 2 {
				t.Fatal("a tooltip wider than the diagram should wrap")
			}
		})
	}
}

// A tooltip with a position is always visible already and has no icon.
func TestPositionedTooltipHasNoFocusBox(t *testing.T) {
	t.Parallel()

	out, doc := renderTooltipSVG(t, "x: {tooltip: \"shown\"; tooltip.near: top-center}")
	if doc.Find("g.tooltip-trigger, g.focus-tooltip").Length() != 0 {
		t.Fatal("a positioned tooltip must not get a focus box")
	}
	if !strings.Contains(string(out), `class="positioned-tooltip"`) {
		t.Fatal("positioned tooltip was not rendered")
	}
	if strings.Contains(string(out), "tooltip-trigger") {
		t.Fatal("CSS for focus tooltips must only be added when they are used")
	}
}

// The review's cases: an unbroken URL at default padding, a tooltip taller than
// the diagram, and icons that come later in the diagram.
func TestTooltipFocusBoxOverflow(t *testing.T) {
	t.Parallel()

	url := "https://example.org/workers/fc8a817c837a4deb8965c060a29bbe18e3c6a8d4604227d77ed5be5972424ae8"
	tall := strings.Repeat("line\\n", 60) + "last"
	for _, tc := range []struct {
		name    string
		script  string
		tooltip string
	}{
		{"unbroken token", "cache.tooltip: " + url, url},
		{"taller than the diagram", "x.tooltip: \"" + tall + "\"", strings.ReplaceAll(tall, "\\n", "\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, doc := renderTooltipSVG(t, tc.script)

			viewBox, _ := doc.Find("svg.d2-svg").First().Attr("viewBox")
			var vb [4]float64
			for i, field := range strings.Fields(viewBox) {
				f, err := strconv.ParseFloat(field, 64)
				assert.Success(t, err)
				vb[i] = f
			}
			rect := doc.Find("g.focus-tooltip rect").First()
			x, y := floatAttr(t, rect, "x"), floatAttr(t, rect, "y")
			w, h := floatAttr(t, rect, "width"), floatAttr(t, rect, "height")
			if x < vb[0] || x+w > vb[0]+vb[2] || y < vb[1] || y+h > vb[1]+vb[3] {
				t.Fatalf("box %v,%v %vx%v is outside the viewport %v", x, y, w, h, vb)
			}
			// The box may be shortened, but the full text stays available.
			trigger := doc.Find("g.tooltip-trigger")
			if label, _ := trigger.Attr("aria-label"); label != tc.tooltip || trigger.Find("title").Text() != tc.tooltip {
				t.Fatal("the label and title must keep the full tooltip")
			}
		})
	}
}

func TestTooltipFocusBoxPaintsAboveLaterIcons(t *testing.T) {
	t.Parallel()

	pad := int64(8)
	_, doc := renderTooltipSVGWithPad(t, `layout: grid
layout: grid {columns: 2; gap: 10; flow: column}
a.tooltip: "Registry issue in the region"
b.tooltip: Fetch
c.tooltip: Fail
d.tooltip: z`, &pad)

	// In document order, every icon comes before the first focus box.
	all := doc.Find("g.appendix-icon, g.focus-tooltip")
	firstBox := -1
	lastIcon := -1
	all.Each(func(i int, s *goquery.Selection) {
		if s.Is("g.focus-tooltip") && firstBox < 0 {
			firstBox = i
		}
		if s.Is("g.appendix-icon") {
			lastIcon = i
		}
	})
	if doc.Find("g.focus-tooltip").Length() != 4 || firstBox < 0 || lastIcon > firstBox {
		t.Fatalf("icons must be painted before the focus boxes (last icon %d, first box %d)", lastIcon, firstBox)
	}
	// The triggers are transparent, so a later one does not hide an earlier box.
	if fill, _ := doc.Find("g.tooltip-trigger circle").Last().Attr("fill"); fill != "transparent" {
		t.Fatalf("trigger fill = %q", fill)
	}
	// Every target, including the last one, must precede all the boxes.
	layer := doc.Find("g.focus-tooltips")
	if layer.Children().Length() != 5 || layer.Children().Last().Find("g.focus-tooltip").Length() != 4 {
		t.Fatal("all tooltip boxes should be in the last layer")
	}
	for i := 1; i <= 4; i++ {
		rule := fmt.Sprintf(".tooltip-trigger:nth-child(%d):focus-within~.tooltip-boxes>.focus-tooltip:nth-child(%d){display:inline}", i, i)
		if !strings.Contains(doc.Find("style").Text(), rule) {
			t.Fatalf("missing CSS rule %s", rule)
		}
	}
}

func TestPositionedTooltipNewline(t *testing.T) {
	t.Parallel()

	_, ref := renderTooltipSVG(t, `d.tooltip: "foo<br/>bar" {near: top-left}`)
	want := ref.Find("g.positioned-tooltip svg")

	for _, tc := range []struct{ name, source string }{
		{"dotted", `d: {tooltip: "foo\nbar"; tooltip.near: top-left}`},
		{"inline", `d.tooltip: "foo\nbar" {near: top-left}`},
		{"inherited text", `classes.tip.tooltip: "foo\nbar"
d: {class: tip; tooltip.near: top-left}`},
		{"inherited placement", `classes.tip.tooltip.near: top-left
d: {class: tip; tooltip: "foo\nbar"}`},
		{"variable", `vars.msg: "foo\nbar"
d.tooltip: ${msg} {near: top-left}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, doc := renderTooltipSVG(t, tc.source)
			box := doc.Find("g.positioned-tooltip svg")
			lines := box.Find("text")
			if lines.Length() != 2 || lines.Eq(0).Text() != "foo" || lines.Eq(1).Text() != "bar" {
				t.Fatalf("expected foo and bar on separate lines, got %d lines with %q", lines.Length(), lines.Text())
			}
			for _, dim := range []string{"width", "height"} {
				if floatAttr(t, box, dim) != floatAttr(t, want, dim) {
					t.Errorf("tooltip %s differs from the same text with <br/>", dim)
				}
			}
			first, last := floatAttr(t, lines.First(), "y"), floatAttr(t, lines.Last(), "y")
			if first >= last || last >= floatAttr(t, box, "height") {
				t.Fatal("tooltip must fit both lines in order")
			}
		})
	}
}

func TestPositionedTooltipKeepsMarkdownBreaks(t *testing.T) {
	t.Parallel()
	_, doc := renderTooltipSVG(t, `d.tooltip: |md
  foo
  bar<br/>baz
| {near: top-left}`)
	lines := doc.Find("g.positioned-tooltip svg text")
	if lines.Length() != 2 || lines.First().Text() != "foo bar" || lines.Last().Text() != "baz" {
		t.Fatalf("expected a soft break and a hard break, got %d lines with %q", lines.Length(), lines.Text())
	}
}
