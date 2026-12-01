package d2svg_test

import (
	"context"
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func annotationDiagram() *d2target.Diagram {
	shape := func(id string, x int, a *d2target.Annotation) d2target.Shape {
		s := *d2target.BaseShape()
		s.ID, s.Type = id, d2target.ShapeRectangle
		s.Pos, s.Width, s.Height = d2target.Point{X: x, Y: 0}, 100, 60
		s.Fill, s.Stroke = "#fff", "#000"
		s.Annotation = a
		return s
	}
	d := d2target.NewDiagram()
	d.Shapes = []d2target.Shape{
		shape("a", 0, &d2target.Annotation{Shape: d2target.AnnotationCircle, Label: "**late**", LabelWidth: 30, LabelHeight: 21}),
		shape("b", 300, &d2target.Annotation{Shape: d2target.AnnotationCross, Stroke: "#0000ff"}),
	}
	c := *d2target.BaseConnection()
	c.ID, c.Stroke = "(a -> b)[0]", "#000"
	c.Route = []*geo.Point{{X: 100, Y: 30}, {X: 300, Y: 30}}
	c.Annotation = &d2target.Annotation{Shape: d2target.AnnotationTrace}
	d.Connections = []d2target.Connection{c}
	d.Root.Annotation = &d2target.Annotation{Label: "A caption.", LabelWidth: 110, LabelHeight: 31}
	return d
}

var annotationPath = regexp.MustCompile(`<path d="([^"]+)"[^>]*stroke-linecap:round`)

func annotationInk(svg string) (paths int, bytes int) {
	for _, m := range annotationPath.FindAllStringSubmatch(svg, -1) {
		paths++
		bytes += len(m[1])
	}
	return paths, bytes
}

func TestRenderAnnotations(t *testing.T) {
	t.Parallel()

	out, err := d2svg.Render(annotationDiagram(), nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out)
	// One group per mark, written after every shape and connection so that
	// nothing covers them, then the caption.
	if n := strings.Count(svg, `<g class="annotation">`); n != 3 {
		t.Fatalf("got %d marks, want 3", n)
	}
	if strings.Count(svg, `<g class="annotation caption">`) != 1 {
		t.Fatal("caption is missing")
	}
	if last := strings.LastIndex(svg, `class="shape"`); last > strings.Index(svg, `<g class="annotation">`) {
		t.Fatal("a shape is painted over an annotation")
	}
	// A ring, the two strokes of a cross, and a trace.
	if paths, _ := annotationInk(svg); paths != 4 {
		t.Fatalf("got %d pen strokes, want 4", paths)
	}
	for _, want := range []string{
		d2target.DefaultAnnotationStroke, // the ring and its note
		"#0000ff",                        // the cross's own color
		"late",                           // the note
		"A caption.",
		"opacity:0.38", // a trace is a translucent highlighter
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("output is missing %q", want)
		}
	}
	// The note is Markdown.
	if strings.Contains(svg, "**late**") {
		t.Error("note was not rendered as Markdown")
	}

	// The viewport grows to hold marks, notes and the caption.
	plain := annotationDiagram()
	for i := range plain.Shapes {
		plain.Shapes[i].Annotation = nil
	}
	plain.Connections[0].Annotation, plain.Root.Annotation = nil, nil
	bare, err := d2svg.Render(plain, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bare), "annotation") {
		t.Fatal("a board without annotations mentions them")
	}
	viewBox := regexp.MustCompile(`class="[^"]*d2-svg" width="(\d+)" height="(\d+)"`)
	if a, b := viewBox.FindStringSubmatch(svg), viewBox.FindStringSubmatch(string(bare)); a == nil || b == nil || len(a[2]) < len(b[2]) || a[2] <= b[2] && len(a[2]) == len(b[2]) {
		t.Fatalf("annotated board %v is not taller than the bare one %v", a, b)
	}
}

func TestRenderPartlyDrawnAnnotations(t *testing.T) {
	t.Parallel()

	render := func(drawn *[2]float64) string {
		d := annotationDiagram()
		d.Shapes[0].Annotation.Drawn = drawn
		d.Shapes[1].Annotation, d.Connections[0].Annotation = nil, nil
		out, err := d2svg.Render(d, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	whole, half, none := render(nil), render(&[2]float64{0, 0.5}), render(&[2]float64{0, 0})
	_, wholeInk := annotationInk(whole)
	_, halfInk := annotationInk(half)
	if halfInk == 0 || halfInk >= wholeInk {
		t.Fatalf("half a ring has %d bytes of path against %d for the whole", halfInk, wholeInk)
	}
	// The note comes in as the pen finishes.
	if !strings.Contains(whole, "late") || strings.Contains(half, "late") {
		t.Fatal("the note should appear only once the mark is nearly drawn")
	}
	// A mark that has not started leaves nothing behind, and every frame
	// reserves the same room so the picture does not jump.
	if strings.Contains(none, `<g class="annotation">`) {
		t.Fatal("an undrawn mark still wrote a group")
	}
	size := regexp.MustCompile(`viewBox="[^"]+"`)
	if a, b := size.FindAllString(whole, 2), size.FindAllString(none, 2); len(a) != 2 || a[1] != b[1] {
		t.Fatalf("frames have different viewports: %v and %v", a, b)
	}
}

func TestRenderCaptionInItsPen(t *testing.T) {
	t.Parallel()

	d := annotationDiagram()
	d.Shapes[0].Annotation, d.Shapes[1].Annotation, d.Connections[0].Annotation = nil, nil, nil
	plain, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Root.Annotation.Stroke = "#1971c2"
	penned, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "#1971c2") || !strings.Contains(string(penned), "#1971c2") {
		t.Fatal("a caption's stroke should paint its text, and only then")
	}
}

func TestRenderCaptionCrossFade(t *testing.T) {
	t.Parallel()

	d := annotationDiagram()
	d.Root.Annotation.Drawn = &[2]float64{0, 0.25}
	d.Root.LeavingAnnotation = &d2target.Annotation{Label: "The one before.", LabelWidth: 150, LabelHeight: 31, Drawn: &[2]float64{0.5, 1}}
	out, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out)
	leaving, arriving := strings.Index(svg, "The one before."), strings.Index(svg, "A caption.")
	if leaving < 0 || arriving < leaving {
		t.Fatal("both captions should be painted, the leaving one underneath")
	}
	if !strings.Contains(svg, `<g opacity="0.5">`) || !strings.Contains(svg, `<g opacity="0.25">`) {
		t.Fatal("captions are not cross-faded")
	}
}

func TestRenderLeavingCaptionBoundsViewBox(t *testing.T) {
	t.Parallel()

	viewBoxRe := regexp.MustCompile(`class="[^"]*d2-svg"[^>]*viewBox="([^"]+)"`)
	parseViewBox := func(t *testing.T, svg string) (x, y, w, h float64) {
		t.Helper()
		m := viewBoxRe.FindStringSubmatch(svg)
		if m == nil {
			t.Fatal("inner d2-svg viewBox not found")
		}
		parts := strings.Fields(m[1])
		if len(parts) != 4 {
			t.Fatalf("unexpected viewBox %q", m[1])
		}
		var err error
		if x, err = strconv.ParseFloat(parts[0], 64); err != nil {
			t.Fatal(err)
		}
		if y, err = strconv.ParseFloat(parts[1], 64); err != nil {
			t.Fatal(err)
		}
		if w, err = strconv.ParseFloat(parts[2], 64); err != nil {
			t.Fatal(err)
		}
		if h, err = strconv.ParseFloat(parts[3], 64); err != nil {
			t.Fatal(err)
		}
		return x, y, w, h
	}

	newStandaloneBoard := func() *d2target.Diagram {
		s := *d2target.BaseShape()
		s.ID, s.Type = "a", d2target.ShapeRectangle
		s.Pos, s.Width, s.Height = d2target.Point{X: 0, Y: 0}, 100, 60
		s.Fill, s.Stroke = "#fff", "#000"
		d := d2target.NewDiagram()
		d.Shapes = []d2target.Shape{s}
		return d
	}

	pad := int64(0)

	cases := []struct {
		name     string
		arriving *d2target.Annotation
		leaving  *d2target.Annotation
	}{
		{
			name:     "only leaving caption without anchor",
			arriving: nil,
			leaving: &d2target.Annotation{
				Label:       "A leaving caption much wider than the board.",
				LabelWidth:  420,
				LabelHeight: 50,
				Drawn:       &[2]float64{0.5, 1},
			},
		},
		{
			name: "leaving caption wider and taller than arriving caption",
			arriving: &d2target.Annotation{
				Label:       "Short.",
				LabelWidth:  60,
				LabelHeight: 24,
				Drawn:       &[2]float64{0, 0.25},
			},
			leaving: &d2target.Annotation{
				Label:       "A much longer leaving caption.",
				LabelWidth:  440,
				LabelHeight: 60,
				Drawn:       &[2]float64{0.5, 1},
			},
		},
		{
			name: "anchored leaving caption without canvas",
			arriving: &d2target.Annotation{
				Label:       "Short.",
				LabelWidth:  60,
				LabelHeight: 24,
				Anchor:      &d2target.Point{X: 50, Y: 100},
				Drawn:       &[2]float64{0, 0.25},
			},
			leaving: &d2target.Annotation{
				Label:       "Anchored leaving caption.",
				LabelWidth:  360,
				LabelHeight: 54,
				Anchor:      &d2target.Point{X: 350, Y: 220},
				Drawn:       &[2]float64{0.5, 1},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := newStandaloneBoard()
			d.Canvas = nil
			d.Root.Annotation = tc.arriving
			d.Root.LeavingAnnotation = tc.leaving

			inkTL, inkBR := d.InkBoundingBox()
			leavingBox := d.Root.LeavingAnnotation.CaptionBox(inkTL, inkBR)
			if leavingBox == nil {
				t.Fatal("leaving caption box is nil")
			}

			out, err := d2svg.Render(d, &d2svg.RenderOpts{Pad: &pad})
			if err != nil {
				t.Fatal(err)
			}
			svg := string(out)
			if !strings.Contains(svg, tc.leaving.Label) {
				t.Fatalf("rendered SVG is missing leaving caption %q", tc.leaving.Label)
			}

			vbX, vbY, vbW, vbH := parseViewBox(t, svg)
			if vbX > leavingBox.TopLeft.X || vbY > leavingBox.TopLeft.Y ||
				vbX+vbW < leavingBox.TopLeft.X+leavingBox.Width ||
				vbY+vbH < leavingBox.TopLeft.Y+leavingBox.Height {
				t.Fatalf("leaving caption box (%v,%v %vx%v) clips outside SVG viewBox (%v,%v %vx%v)",
					leavingBox.TopLeft.X, leavingBox.TopLeft.Y, leavingBox.Width, leavingBox.Height,
					vbX, vbY, vbW, vbH)
			}
			// Verify arriving and leaving captions do not stack vertically when unanchored.
			if tc.leaving.Anchor == nil && (tc.arriving == nil || tc.arriving.Anchor == nil) {
				wantBottom := float64(inkBR.Y + d2target.CaptionGap + tc.leaving.LabelHeight)
				if vbY+vbH != wantBottom {
					t.Fatalf("SVG viewBox bottom = %v, want %v", vbY+vbH, wantBottom)
				}
			}
		})
	}
}

func TestRenderMarkOpacityOnce(t *testing.T) {
	t.Parallel()

	out, err := d2svg.Render(annotationDiagram(), nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out)
	// A translucent mark carries its opacity on one group, so that strokes
	// which overlap do not double up, and the raster output matches.
	if !strings.Contains(svg, `<g style="opacity:0.38"><path`) {
		t.Fatal("the trace's opacity is not on a group round its strokes")
	}
	if regexp.MustCompile(`stroke-linejoin:round;opacity`).MatchString(svg) {
		t.Fatal("a stroke still carries its own opacity")
	}

	d := annotationDiagram()
	d.Shapes[0].Annotation.Stroke = "url(https://example.com/paint.svg#p)"
	if _, err := d2svg.Render(d, nil); err == nil {
		t.Fatal("a paint server reached an annotation's stroke")
	}
}

func TestRenderHighlightAndNoteColor(t *testing.T) {
	t.Parallel()

	d := annotationDiagram()
	d.Shapes[0].Annotation = &d2target.Annotation{Shape: d2target.AnnotationHighlight, Label: "late", LabelWidth: 30, LabelHeight: 21}
	d.Shapes[1].Annotation = &d2target.Annotation{Shape: d2target.AnnotationArrow, Label: "here", LabelWidth: 30, LabelHeight: 21, Stroke: "#0000ff", FontColor: "#008000"}
	out, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := string(out)
	// A highlighter ends square, in its own yellow, and its note is in the pen.
	if !regexp.MustCompile(`<path d="[^"]+"[^>]*stroke="` + d2target.DefaultHighlightStroke + `"[^>]*stroke-linecap:butt`).MatchString(svg) {
		t.Fatal("no square-ended highlighter stroke in the default yellow")
	}
	if !strings.Contains(svg, "color:"+d2target.DefaultAnnotationStroke) && !strings.Contains(svg, `fill="`+d2target.DefaultAnnotationStroke+`"`) {
		t.Fatal("the highlight's note is not written in the default pen")
	}
	// An arrow is a shaft and two barbs in the pen, and font-color colors its note alone.
	if n := len(regexp.MustCompile(`stroke="#0000ff"[^>]*stroke-linecap:round`).FindAllString(svg, -1)); n != 3 {
		t.Fatalf("arrow drew %d strokes in its pen, want 3", n)
	}
	if !strings.Contains(svg, "#008000") {
		t.Fatal("font-color did not reach the note")
	}
}

func TestRenderAnnotationsOn3DMultipleAndC4Person(t *testing.T) {
	t.Parallel()

	viewBoxRe := regexp.MustCompile(`class="[^"]*d2-svg"[^>]*viewBox="([^"]+)"`)
	pointRe := regexp.MustCompile(`[ML](-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)`)

	cases := []struct {
		name                                     string
		setup                                    func(*d2target.Shape)
		wantLeft, wantTop, wantRight, wantBottom float64
	}{
		{
			name: "3d rectangle",
			setup: func(s *d2target.Shape) {
				s.ThreeDee = true
			},
			wantLeft: 100, wantTop: 185, wantRight: 260 + d2target.THREE_DEE_OFFSET, wantBottom: 270,
		},
		{
			name: "3d hexagon",
			setup: func(s *d2target.Shape) {
				s.Type = d2target.ShapeHexagon
				s.ThreeDee = true
			},
			wantLeft: 100, wantTop: 200 - d2target.THREE_DEE_OFFSET/2, wantRight: 260 + d2target.THREE_DEE_OFFSET, wantBottom: 270,
		},
		{
			name: "multiple rectangle",
			setup: func(s *d2target.Shape) {
				s.Multiple = true
			},
			wantLeft: 100, wantTop: 200 - d2target.MULTIPLE_OFFSET, wantRight: 260 + d2target.MULTIPLE_OFFSET, wantBottom: 270,
		},
		{
			name: "c4-person",
			setup: func(s *d2target.Shape) {
				s.Type = d2target.ShapeC4Person
				s.Width, s.Height = 120, 120
			},
			wantLeft: 100, wantTop: 200, wantRight: 220, wantBottom: 320,
		},
		{
			name: "multiple c4-person",
			setup: func(s *d2target.Shape) {
				s.Type = d2target.ShapeC4Person
				s.Width, s.Height = 120, 120
				s.Multiple = true
			},
			wantLeft: 100, wantTop: 190, wantRight: 230, wantBottom: 320,
		},
	}

	pad := int64(0)
	for _, tc := range cases {
		for _, markShape := range []string{d2target.AnnotationBox, d2target.AnnotationCircle} {
			t.Run(tc.name+"/"+markShape, func(t *testing.T) {
				t.Parallel()
				s := *d2target.BaseShape()
				s.ID, s.Type = "a", d2target.ShapeRectangle
				s.Pos, s.Width, s.Height = d2target.Point{X: 100, Y: 200}, 160, 70
				s.Fill, s.Stroke = "#fff", "#000"
				s.Annotation = &d2target.Annotation{Shape: markShape}
				tc.setup(&s)

				d := d2target.NewDiagram()
				d.Shapes = []d2target.Shape{s}

				out, err := d2svg.Render(d, &d2svg.RenderOpts{Pad: &pad})
				if err != nil {
					t.Fatal(err)
				}
				svg := string(out)

				vbMatch := viewBoxRe.FindStringSubmatch(svg)
				if vbMatch == nil {
					t.Fatal("inner d2-svg viewBox not found")
				}
				parts := strings.Fields(vbMatch[1])
				if len(parts) != 4 {
					t.Fatalf("unexpected viewBox %q", vbMatch[1])
				}
				vbX, _ := strconv.ParseFloat(parts[0], 64)
				vbY, _ := strconv.ParseFloat(parts[1], 64)
				vbW, _ := strconv.ParseFloat(parts[2], 64)
				vbH, _ := strconv.ParseFloat(parts[3], 64)

				paths := annotationPath.FindAllStringSubmatch(svg, -1)
				if len(paths) != 1 {
					t.Fatalf("got %d annotation paths, want 1", len(paths))
				}
				pts := pointRe.FindAllStringSubmatch(paths[0][1], -1)
				if len(pts) < 4 {
					t.Fatalf("annotation path %q has too few points", paths[0][1])
				}

				minX, minY := 1e9, 1e9
				maxX, maxY := -1e9, -1e9
				halfStroke := float64(d2target.AnnotationStrokeWidth) / 2
				for _, pt := range pts {
					x, err := strconv.ParseFloat(pt[1], 64)
					if err != nil {
						t.Fatal(err)
					}
					y, err := strconv.ParseFloat(pt[2], 64)
					if err != nil {
						t.Fatal(err)
					}
					if x < minX {
						minX = x
					}
					if y < minY {
						minY = y
					}
					if x > maxX {
						maxX = x
					}
					if y > maxY {
						maxY = y
					}
					// Every point plus stroke half-width must stay inside the SVG viewBox.
					if x-halfStroke < vbX || y-halfStroke < vbY || x+halfStroke > vbX+vbW || y+halfStroke > vbY+vbH {
						t.Fatalf("annotation point (%v,%v) clips outside viewBox (%v,%v %vx%v)", x, y, vbX, vbY, vbW, vbH)
					}
				}
				if minX >= tc.wantLeft || minY >= tc.wantTop || maxX <= tc.wantRight || maxY <= tc.wantBottom {
					t.Fatalf("annotation path bounds (%v,%v)-(%v,%v) do not enclose painted shape (%v,%v)-(%v,%v)",
						minX, minY, maxX, maxY, tc.wantLeft, tc.wantTop, tc.wantRight, tc.wantBottom)
				}
			})
		}
	}
}

func TestRenderAnnotationMarkdownLinks(t *testing.T) {
	t.Parallel()

	t.Run("external links render clickable anchors and unsafe schemes are blocked", func(t *testing.T) {
		t.Parallel()

		d := annotationDiagram()
		d.Shapes[0].Annotation = &d2target.Annotation{
			Shape:       d2target.AnnotationCircle,
			Label:       `See [runbook](https://example.com/ops?a=1&b=2 "Ops") and [xss](javascript:alert(1)).`,
			LabelWidth:  260,
			LabelHeight: 30,
		}
		d.Shapes[1].Annotation = nil
		d.Connections[0].Annotation = &d2target.Annotation{
			Shape:       d2target.AnnotationTrace,
			Label:       `Check [trace](https://example.com/trace) or [bad](vbscript:msgbox(1)).`,
			LabelWidth:  260,
			LabelHeight: 30,
		}
		d.Root.Annotation = &d2target.Annotation{
			Label:       `Read [docs](https://d2lang.com) and skip [evil](javascript:alert(2)).`,
			LabelWidth:  360,
			LabelHeight: 36,
		}

		out, err := d2svg.Render(d, nil)
		if err != nil {
			t.Fatal(err)
		}
		var parsed any
		if err := xml.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("rendered SVG is not valid XML: %v", err)
		}
		svg := string(out)
		for _, want := range []string{
			` xmlns:xlink="http://www.w3.org/1999/xlink"`,
			`<a href="https://example.com/ops?a=1&amp;b=2" xlink:href="https://example.com/ops?a=1&amp;b=2"><title>Ops</title>`,
			`<a href="https://example.com/trace" xlink:href="https://example.com/trace">`,
			`<a href="https://d2lang.com" xlink:href="https://d2lang.com">`,
		} {
			if !strings.Contains(svg, want) {
				t.Errorf("SVG missing %q", want)
			}
		}
		for _, bad := range []string{"javascript:", "vbscript:"} {
			if strings.Contains(strings.ToLower(svg), bad) {
				t.Errorf("SVG unexpectedly contains unsafe scheme %q", bad)
			}
		}
	})

	t.Run("caption cues emit no anchor while external links do and code spans stay literal", func(t *testing.T) {
		t.Parallel()

		ruler, err := textmeasure.NewRuler()
		if err != nil {
			t.Fatal(err)
		}
		layoutResolver := func(string) (d2graph.LayoutGraph, error) {
			return d2dagrelayout.DefaultLayout, nil
		}
		script := `api -> db
api.annotation: |md See [spec](https://example.com/api). |
annotation: ||md
The [API](api) ignores ` + "`[db](db)`" + ` and links to [docs](https://example.com/docs).
||
`
		diagram, _, err := d2lib.Compile(log.WithTB(context.Background(), t), script, &d2lib.CompileOptions{
			Ruler:          ruler,
			LayoutResolver: layoutResolver,
		})
		if err != nil {
			t.Fatal(err)
		}

		out, err := d2svg.Render(diagram, nil)
		if err != nil {
			t.Fatal(err)
		}
		var parsed any
		if err := xml.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("rendered SVG is not valid XML: %v", err)
		}
		svg := string(out)
		if !strings.Contains(svg, `<a href="https://example.com/api" xlink:href="https://example.com/api">`) {
			t.Error("object annotation external link did not render an anchor")
		}
		if !strings.Contains(svg, `<a href="https://example.com/docs" xlink:href="https://example.com/docs">`) {
			t.Error("caption external link did not render an anchor")
		}
		if strings.Contains(svg, `href="api"`) || strings.Contains(svg, `href="db"`) {
			t.Error("board-target caption cue or code span unexpectedly rendered as an anchor")
		}
		if !strings.Contains(svg, "[db](db)") {
			t.Error("inline code span in caption was not preserved literally")
		}
		// Only api should be marked; db was only inside a code span.
		if n := strings.Count(svg, `<g class="annotation">`); n != 1 {
			t.Fatalf("got %d annotation marks, want 1 (api only)", n)
		}
	})
}
