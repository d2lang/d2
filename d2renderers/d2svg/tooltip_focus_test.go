package d2svg_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/assert"
)

func renderTooltipSVG(t *testing.T, script string) ([]byte, *goquery.Document) {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	assert.Success(t, err)
	diagram, _, err := d2lib.Compile(log.WithTB(context.Background(), t), script, &d2lib.CompileOptions{
		Ruler: ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return d2dagrelayout.DefaultLayout, nil
		},
	})
	assert.Success(t, err)
	out, err := d2svg.Render(diagram, &d2svg.RenderOpts{})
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

	triggers := doc.Find("g.appendix-icon[tabindex]")
	if triggers.Length() != 1 {
		t.Fatalf("expected 1 tooltip trigger, got %d", triggers.Length())
	}
	trigger := triggers.First()
	for name, want := range map[string]string{
		"tabindex":   "0",
		"role":       "button",
		"aria-label": "Line one & \"two\"\nLine three",
	} {
		if got, _ := trigger.Attr(name); got != want {
			t.Fatalf("trigger %s = %q, want %q", name, got, want)
		}
	}
	// Hover keeps working, and the icon stays as the appendix expects it.
	if !regexp.MustCompile(`<g tabindex="0" role="button" aria-label="Line one &amp; &#34;two&#34;&#xA;Line three" transform="translate\(-?\d+ -?\d+\)" class="appendix-icon"><title>Line one &amp; &#34;two&#34;&#xA;Line three</title><svg`).MatchString(svg) {
		t.Fatal("tooltip icon or its hover title changed")
	}

	box := trigger.Next()
	if !box.Is("g.focus-tooltip") {
		t.Fatal("the tooltip box must directly follow its trigger for the CSS sibling rule")
	}
	if hidden, _ := box.Attr("aria-hidden"); hidden != "true" {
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
		"." + hash[1] + " .focus-tooltip{display:none}",
		"." + hash[1] + " .appendix-icon[tabindex]:focus + .focus-tooltip{display:inline}",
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

			icon := doc.Find("g.appendix-icon[tabindex]").First()
			transform, _ := icon.Attr("transform")
			iconTop, err := strconv.ParseFloat(strings.Fields(strings.Trim(transform, "translate()"))[1], 64)
			assert.Success(t, err)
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
	if doc.Find("g.appendix-icon[tabindex], g.focus-tooltip").Length() != 0 {
		t.Fatal("a positioned tooltip must not get a focus box")
	}
	if !strings.Contains(string(out), `class="positioned-tooltip"`) {
		t.Fatal("positioned tooltip was not rendered")
	}
	if strings.Contains(string(out), "[tabindex]:focus") {
		t.Fatal("CSS for focus tooltips must only be added when they are used")
	}
}
