package appendix_test

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/appendix"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileSequence(t *testing.T, source string) (*d2target.Diagram, *textmeasure.Ruler) {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := d2lib.Compile(t.Context(), "shape: sequence-diagram\n"+source, &d2lib.CompileOptions{Ruler: ruler, LayoutFunc: d2dagrelayout.DefaultLayout})
	if err != nil {
		t.Fatal(err)
	}
	return d, ruler
}

func TestRepeatedSequenceFootnotes(t *testing.T) {
	t.Parallel()
	d, ruler := compileSequence(t, `shape.mirrored: true
App: Website {tooltip: Checkout; link: https://example.org}
API: Orders {tooltip: Checkout; link: https://example.org}
App -> API: Create order
mid: {shape: sequence-diagram-checkpoint}
API -> App: Confirmed`)
	check := func(wantMarkers []int, wantText []string) {
		t.Helper()
		svg, err := d2svg.Render(d, &d2svg.RenderOpts{})
		if err != nil {
			t.Fatal(err)
		}
		markers, rows, texts := splitAppendixNumbers(t, string(appendix.Append(d, nil, ruler, svg)))
		if !slices.Equal(markers, wantMarkers) || !slices.Equal(texts, wantText) || len(rows) != len(wantText) {
			t.Fatalf("markers %v, rows %v, text %q", markers, rows, texts)
		}
		for i, n := range rows {
			if n != i+1 {
				t.Fatalf("rows %v", rows)
			}
		}
	}
	// The SVG emits the tooltip before the link but paints it to its right.
	line := []string{"https://example.org", "Checkout", "https://example.org", "Checkout"}
	check([]int{2, 1, 4, 3, 2, 1, 4, 3, 2, 1, 4, 3}, line)
	// A changed tooltip belongs to this checkpoint only. Keep its link
	// reference and the references on the other actor and mirror.
	for i := range d.Shapes {
		if d.Shapes[i].ID == "App.mid" {
			d.Shapes[i].Tooltip = "Confirm"
		}
	}
	check([]int{2, 1, 4, 3, 2, 1, 4, 3, 5, 1, 4, 3}, append(line, "Confirm"))
}

func TestSequenceActivationBadges(t *testing.T) {
	t.Parallel()
	const tip = "tooltip: Executor"
	const link = "link: https://example.org/work"
	const both = tip + "; " + link
	for _, tc := range []struct {
		name, actors, edge, fields string
		left                       bool
	}{
		{"incoming", "App; API; Queue", "App -> API.work", both, false},
		{"incoming from right", "Queue; API; App", "API.work <- App", both, true},
		{"link", "App; API", "App -> API.work", link, false},
		{"tooltip", "API; App", "App -> API.work", tip, true},
		{"pinned above", "App; API", "App -> API.work", both + "; label.near: outside-top-center", false},
		{"explicit side", "App; API", "App -> API.work", both + "; label.near: outside-right-top", true},
		{"shared arrival", "App; API; Queue", "App -> API.work: Start {vertical-gap: 0}\nQueue -> API.work", both, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileSequence(t, fmt.Sprintf("%s\n%s: Request\nAPI.work: Handling {%s}\nAPI.work -> App: Reply", tc.actors, tc.edge, tc.fields))
			svg, err := d2svg.Render(d, &d2svg.RenderOpts{})
			if err != nil {
				t.Fatal(err)
			}
			var span d2target.Shape
			for _, s := range d.Shapes {
				if s.ID == "API.work" {
					span = s
				}
			}
			tip, link, ok := span.SequenceAppendixCenters()
			if !ok || span.SequenceAppendixLeft != tc.left || span.Width != 10 {
				t.Fatalf("unexpected activation geometry: width=%d, left=%t, has badges=%t", span.Width, span.SequenceAppendixLeft, ok)
			}
			r := d2target.AppendixIconRadius
			badges := image.Rect(link.X-r, link.Y-r, tip.X+r, tip.Y+r)
			lo, hi := d.BoundingBox()
			if !badges.In(image.Rect(lo.X, lo.Y, hi.X, hi.Y)) {
				t.Fatalf("badges %v clipped by %v–%v", badges, lo, hi)
			}
			position := label.FromString(span.LabelPosition)
			p := span.LabelTopLeft(position, span.LabelBox(position, span.Geometry()))
			if badges.Overlaps(image.Rect(int(p.X), int(p.Y), int(p.X)+span.LabelWidth, int(p.Y)+span.LabelHeight)) {
				t.Fatal("badges obscure the activation caption")
			}
			for _, e := range d.Connections {
				if e.SequenceRole != "message" {
					continue
				}
				a, b := e.Route[0], e.Route[1]
				if badges.Overlaps(image.Rect(int(a.X), int(a.Y)-6, int(b.X), int(b.Y)+6)) {
					t.Fatalf("badges overlap the tip of %q", e.Label)
				}
				p := e.GetLabelTopLeft()
				if badges.Overlaps(image.Rect(int(p.X), int(p.Y), int(p.X)+e.LabelWidth, int(p.Y)+e.LabelHeight)) {
					t.Fatalf("badges obscure %q", e.Label)
				}
			}
			count := 1
			if span.Link != "" && span.Tooltip != "" {
				count = 2
			}
			if badges.Dx() != count*r*2 || strings.Count(string(svg), `class="appendix-icon"`) != count {
				t.Fatalf("expected %d badges at %v", count, badges)
			}
			if span.Link != "" && !strings.Contains(string(svg), fmt.Sprintf(`tabindex="-1" aria-hidden="true"><g transform="translate(%d %d)" class="appendix-icon">`, link.X-r, link.Y-r)) {
				t.Fatal("missing clickable link badge")
			}
			if span.Tooltip != "" && !strings.Contains(string(svg), fmt.Sprintf(`transform="translate(%d %d)" class="appendix-icon"><title>Executor</title>`, tip.X-r, tip.Y-r)) {
				t.Fatal("missing hover tooltip")
			}
		})
	}
}

func TestActivationBadgesClearLargeArrowheads(t *testing.T) {
	d, _ := compileSequence(t, `shape.numbered: false
App; API; Queue
App -> API.work: {vertical-gap: 0; style.stroke-width: 8}
Queue -> API.work: {style.stroke-width: 8}
API.work: Payload {link: https://example.org/work; tooltip: Executor}
API.work -> App: Reply`)
	for _, s := range d.Shapes {
		if s.ID != "API.work" {
			continue
		}
		tip, _, ok := s.SequenceAppendixCenters()
		for _, e := range d.Connections {
			if e.Dst != "API.work" {
				continue
			}
			_, h := e.DstArrow.Dimensions(e.StrokeWidth)
			if !ok || float64(tip.Y+d2target.AppendixIconRadius) >= e.Route[1].Y-h/2 {
				t.Fatalf("activation badges at %v touch %s", tip, e.ID)
			}
		}
		return
	}
	t.Fatal("missing activation")
}
