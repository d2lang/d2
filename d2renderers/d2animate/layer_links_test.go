package d2animate

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"image"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/svg"
)

func TestClickedLayerUsesItsOwnShape(t *testing.T) {
	const href = "root.layers.\"a & b\""
	anchor := svg.OpenElement("a", svg.HrefAttributes(href)...)
	external := svg.OpenElement("a", svg.HrefAttributes("https://example.org/")...)
	other := anchor + `<text>another link with the same href</text></a>`
	one := anchor + `<g class="YQ=="><rect/></g></a>`
	two := anchor + `<clipPath id="round"><rect/></clipPath><g class="Yg== animated-shape"><rect/></g></a>`
	frame := []byte("<g>" + one + two + other + external + `<g class="YQ=="><rect/></g></a></g>`)
	frames := [][]byte{frame, []byte(`<g/>`)}
	links := []layerLink{
		{from: 0, to: 1, shapeID: "a", href: href, legs: []frameLeg{{from: 0, to: 1}}, cameras: []string{"Aout", "Ain"}, duration: 1000},
		{from: 0, to: 1, shapeID: "b", href: href, legs: []frameLeg{{from: 0, to: 1}}, cameras: []string{"Bout", "Bin"}, duration: 1000},
	}
	var buf bytes.Buffer
	slots := []layerSlot{{&layerSequence{count: 1}, 0}, {&layerSequence{id: 1, count: 1}, 0}}
	out, links := bindLayerLinks(frames, links, "d2-test")
	writeLayerNavigation(&buf, "d2-test", links, slots, "", false)
	writeLayerTargets(&buf, "d2-test", links)
	got := string(out[0])
	for _, want := range []string{
		`href="#d2-layer-link-d2-test-0" xlink:href="#d2-layer-link-d2-test-0"><g class="YQ=="`,
		`href="#d2-layer-link-d2-test-1" xlink:href="#d2-layer-link-d2-test-1"><clipPath`,
		other, external,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing anchor %s", want)
		}
	}
	if !bytes.Equal(frame, frames[0]) || !bytes.Contains(frames[0], []byte(one)) || !bytes.Equal(out[1], frames[1]) {
		t.Fatal("navigation modified the input or an unrelated frame")
	}
	for _, want := range []string{
		`id="d2-layer-link-d2-test-0"`,
		"#d2-layer-link-d2-test-1:target~#d2-frame-d2-test-0",
		"#d2-layer-link-d2-test-1:target~#d2-frame-d2-test-1",
		"animation-play-state:paused!important",
		"animation:Aout var(--d2-click-time,1000ms) linear both}",
		"animation:Ain var(--d2-click-time,1000ms) linear}",
		"prefers-reduced-motion:reduce",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("missing navigation state %q", want)
		}
	}
}

func TestLayerLinksUnchangedOnUnsupportedMarkup(t *testing.T) {
	open := svg.OpenElement("a", svg.HrefAttributes("root.layers.x")...)
	targets := map[shapeAnchor]int{{open, "YQ=="}: 0}
	decoy := open + `<g class="YQ=="><rect/></g></a>`
	for _, input := range []string{
		"<g><svg>" + decoy + "</svg></g>",
		"<g><foreignObject><svg>" + decoy + "</svg></foreignObject></g>",
		"<g><defs>" + decoy + "</defs></g>",
		"<g><!--" + decoy + "--></g>",
		"<g><![CDATA[" + decoy + "]]></g>",
		`<g><a href="root.layers.x" target="_blank"><g class="YQ=="/></a></g>`,
		`<g><a href="root.layers.x" xlink:href="root.layers.x"><g class="YQ=="></a>`,
	} {
		if got := findLayerLinks([]byte(input), targets, nil); len(got) != 0 {
			t.Errorf("matched unexpected anchors: %v", got)
		}
	}
}

func TestLayerLinksInCustomGroupWrappers(t *testing.T) {
	const href = "root.layers.x"
	open := svg.OpenElement("a", svg.HrefAttributes(href)...)
	frame := []byte(`<svg><g transform="scale(2)"><g>` + open + `<clipPath><g/></clipPath><g class="YQ=="></g><g class="YQ=="/></a></g></g></svg>`)
	matches := findLayerLinks(frame, map[shapeAnchor]int{{open, "YQ=="}: 1}, nil)
	if len(matches) != 1 || matches[0].route != 1 || string(frame[matches[0].start:matches[0].end]) != open {
		t.Fatalf("custom group wrapper lost its native shape anchor: %v", matches)
	}
}

func TestClickRoutesReuseKeyframesAcrossTweenSamples(t *testing.T) {
	child := &d2target.Diagram{Name: "inner"}
	root := &d2target.Diagram{
		Layers: []*d2target.Diagram{child},
		Shapes: []d2target.Shape{{ID: "portal", Link: "root.layers.inner", Pos: d2target.NewPoint(5, 10), Width: 50, Height: 60}},
	}
	sample := &d2target.Diagram{Shapes: append([]d2target.Shape(nil), root.Shapes...)}
	frames := []Frame{{Diagram: sample, TweenSample: true}, {Diagram: root}, {Diagram: child}}
	var css bytes.Buffer
	links := layerLinks(NewLayerNavigation(root, nil), frames, 1000)
	writeClickZooms(&css, links, "d2-test", image.Rect(0, 0, 150, 150), nil, 1000)
	if len(links) != 2 || links[0].from != 0 || links[1].from != 1 || links[0].to != 2 || links[1].to != 2 {
		t.Fatalf("unexpected click routes: %+v", links)
	}
	if got := strings.Count(css.String(), "@keyframes "); got != 2 {
		t.Errorf("emitted %d camera keyframes for one shared portal geometry, want 2", got)
	}
	sample.Shapes[0].Pos.X++
	css.Reset()
	writeClickZooms(&css, layerLinks(NewLayerNavigation(root, nil), frames, 1000), "d2-test", image.Rect(0, 0, 150, 150), nil, 1000)
	if got := strings.Count(css.String(), "@keyframes "); got != 4 {
		t.Errorf("emitted %d camera keyframes for two distinct portal positions, want 4", got)
	}
}

func TestClickedSiblingUsesBothParentPortals(t *testing.T) {
	left, right := &d2target.Diagram{Name: "left"}, &d2target.Diagram{Name: "right"}
	toRight := "root.layers.right"
	left.Shapes = []d2target.Shape{{ID: "shortcut", Link: toRight, Width: 15, Height: 20}}
	root := &d2target.Diagram{
		Layers: []*d2target.Diagram{left, right},
		Shapes: []d2target.Shape{
			{ID: "a", Link: "root.layers.left", Width: 40, Height: 35},
			{ID: "b", Link: toRight, Width: 80, Height: 50},
		},
	}
	nav := NewLayerNavigation(root, nil)
	frames := []Frame{{Diagram: root}, {Diagram: left}, {Diagram: right}}
	for _, link := range layerLinks(nav, frames, 900) {
		if link.shapeID != "shortcut" {
			continue
		}
		if len(link.legs) != 2 {
			t.Fatalf("got %d legs for sibling shortcut", len(link.legs))
		}
		out, in := link.legs[0], link.legs[1]
		if out.from != 1 || out.to != 0 || out.zoom.Inward || out.zoom.Focus != &root.Shapes[0] {
			t.Fatalf("sibling visit must first exit through the left portal: %+v", out)
		}
		if in.from != 0 || in.to != 2 || !in.zoom.Inward || in.zoom.Focus != &root.Shapes[1] {
			t.Fatalf("sibling visit must enter through the right portal: %+v", in)
		}
		if link.duration != 1150 {
			t.Fatalf("click duration is %d ms, want 900 ms of travel plus the waypoint hold", link.duration)
		}
		var css bytes.Buffer
		writeClickZooms(&css, []layerLink{link}, "d2-test", image.Rect(0, 0, 150, 150), nil, 900)
		for _, ms := range []float64{450, 700} {
			pose := percentage(100*ms/1150, 9) + "{transform:matrix(1,0,0,1,0,0);opacity:1"
			if !strings.Contains(css.String(), pose) {
				t.Errorf("sibling click does not show the settled parent at %g ms", ms)
			}
		}
		return
	}
	t.Fatal("sibling shortcut missing")
}

func TestLinksWithoutCamerasSelectOnlyIncludedBoards(t *testing.T) {
	root := d2target.NewDiagram()
	step := &d2target.Diagram{Name: "two"}
	root.Steps = []*d2target.Diagram{step}
	root.Shapes = []d2target.Shape{
		{ID: "jump", Link: "root.steps.two", Width: 30, Height: 30},
		{ID: "self", Link: "root"},
		{ID: "outside", Link: "root.layers.missing", Width: 30, Height: 30},
		{ID: "url", Link: "https://example.com/", Width: 30, Height: 30},
	}
	frames := []Frame{{Diagram: root, DurationMS: 100}, {Diagram: step, DurationMS: 60}}
	links := layerLinks(NewLayerNavigation(root, nil), frames, 40)
	if len(links) != 2 || links[0].to != 1 || links[1].to != 0 || len(links[0].legs) != 0 || len(links[1].legs) != 0 {
		t.Fatalf("unexpected jumps: %+v", links)
	}
	svgs := [][]byte{[]byte(`<g viewBox="-100 10 50 60"><a href="root.steps.two" xlink:href="root.steps.two"><g class="anVtcA=="><rect/></g></a><a href="https://example.com/" xlink:href="https://example.com/"><g class="dXJs"><rect/></g></a></g>`), []byte(`<g viewBox="300 400 50 60"/>`)}
	on := true
	opts := d2svg.RenderOpts{AnimateProgress: &on}
	legacy, err := WrapTimed(root, svgs, opts, []int{100, 60})
	if err != nil {
		t.Fatal(err)
	}
	out, err := WrapTimeline(root, nil, frames, svgs, opts, 40)
	if err != nil {
		t.Fatal(err)
	}
	// An instant jump doesn't recenter the viewport or create a private step clock.
	header := func(svg []byte) string {
		a := strings.Index(string(svg), `class="d2-svg"`)
		return strings.SplitN(string(svg)[a:], ">", 2)[0]
	}
	if header(legacy) != header(out) || bytes.Contains(out, []byte("d2LayerStep-")) || !bytes.Contains(out, []byte("160ms steps(1,end) infinite")) {
		t.Fatal("links without cameras changed automatic playback or the world viewport")
	}
	if !bytes.Contains(out, []byte(`href="#d2-layer-link-`)) || !bytes.Contains(out, []byte(`href="https://example.com/"`)) {
		t.Fatal("internal and external anchor destinations were not preserved")
	}
	hash, _ := root.HashID(nil)
	if !bytes.Contains(out, []byte(".d2-layer-link-"+hash+":target~g>.d2-progress-"+hash+"{animation-play-state:paused!important}")) {
		t.Fatal("manual board navigation must pause the global progress clock")
	}
	if bytes.Contains(out, []byte("<filter")) || !bytes.Contains(out, []byte(`:target~g>.d2Ink-`)) {
		t.Fatal("instant board links should select the destination's exact step ink")
	}
}

func TestAnimatedConnectionNavigatesFromItsOwnLabel(t *testing.T) {
	const href = "root.steps.next"
	open := svg.OpenElement("a", svg.HrefAttributes(href)...)
	step := &d2target.Diagram{Name: "next"}
	root := &d2target.Diagram{
		Steps:       []*d2target.Diagram{step},
		Connections: []d2target.Connection{{ID: "e", Link: href}, {ID: "file", Link: "README"}},
	}
	links := layerLinks(NewLayerNavigation(root, nil), []Frame{{Diagram: root}, {Diagram: step}}, 300)
	if len(links) != 1 || links[0].from != 0 || links[0].to != 1 || !links[0].connection {
		t.Fatalf("connection routes = %v", links)
	}
	decoy := open + `<text>other</text></a>`
	file := svg.OpenElement("a", svg.HrefAttributes("README")...) + `<text>readme</text></a>`
	edge := `<g class="ZQ=="><path/><g opacity="0.7">` + open + `<text>next</text></a></g></g>`
	frames := [][]byte{[]byte(`<g><g>` + decoy + `</g>` + edge + `<g class="ZmlsZQ==">` + file + `</g></g>`), []byte(`<g/>`)}
	out, active := bindLayerLinks(frames, links, "test")
	var targets bytes.Buffer
	writeLayerTargets(&targets, "test", active)
	if len(active) != 1 || !strings.Contains(string(out[0]), `href="#d2-layer-link-test-0"><text>next`) ||
		!bytes.Contains(targets.Bytes(), []byte(`id="d2-layer-link-test-0"`)) ||
		!bytes.Contains(out[0], []byte(decoy)) || !bytes.Contains(out[0], []byte(file)) {
		t.Fatalf("targets=%s; frame=%s", targets.String(), out[0])
	}
}

func assertValidXML(t *testing.T, data []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := dec.Token(); err != nil {
			if err == io.EOF {
				return
			}
			t.Fatalf("invalid SVG XML: %v", err)
		}
	}
}

func linkedShapeFrame(viewBox string, shapes ...d2target.Shape) []byte {
	var b bytes.Buffer
	b.WriteString(`<g viewBox="` + viewBox + `">`)
	for _, s := range shapes {
		class := base64.URLEncoding.EncodeToString([]byte(svg.EscapeText(s.ID)))
		b.WriteString(svg.OpenElement("a", svg.HrefAttributes(s.Link)...))
		b.WriteString(`<g class="` + class + `"><rect/></g></a>`)
	}
	b.WriteString(`</g>`)
	return b.Bytes()
}

func TestLinkedLayersZeroZoomUsesStepInkAndInstantNavigation(t *testing.T) {
	root, detail := d2target.NewDiagram(), d2target.NewDiagram()
	detail.Name = "detail"
	root.Root.Fill, detail.Root.Fill = "#fff", "#111"
	root.Layers = []*d2target.Diagram{detail}
	root.Shapes = []d2target.Shape{{ID: "a", Type: "rectangle", Link: "root.layers.detail", Width: 40, Height: 20}}
	detail.Shapes = []d2target.Shape{{ID: "b", Type: "rectangle", Link: "root", Width: 40, Height: 20}}
	frames, err := Timeline(root, 1000)
	if err != nil {
		t.Fatal(err)
	}
	svgs := [][]byte{
		linkedShapeFrame("0 0 100 60", root.Shapes...),
		linkedShapeFrame("0 0 100 60", detail.Shapes...),
	}
	hash, err := root.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	nav := NewLayerNavigation(root, nil)
	zeroLinks := layerLinks(nav, frames, 0)
	if len(zeroLinks) != 2 {
		t.Fatalf("got %d links at zoomMS=0, want 2", len(zeroLinks))
	}
	for i, link := range zeroLinks {
		if len(link.legs) != 0 || link.duration != 0 || link.hasCamera() {
			t.Fatalf("link %d at zoomMS=0 unexpectedly carried camera state: %+v", i, link)
		}
		if link.inner != detail {
			t.Fatalf("link %d at zoomMS=0 lost its inner layer identity: got %v, want detail", i, link.inner)
		}
	}

	on, off := true, false
	t.Run("zero zoom with progress uses stepInk and instant cut", func(t *testing.T) {
		out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{AnimateProgress: &on}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		for _, forbidden := range []string{
			"<filter",
			"d2-ink-",
			"@keyframes d2-hold-",
			"@keyframes d2-hide-",
			"@keyframes d2-click-",
			"var(--d2-click-time,0ms)",
			"d2LayerStep-",
			"@media (prefers-reduced-motion:no-preference){@keyframes d2Transition-",
		} {
			if strings.Contains(s, forbidden) {
				t.Errorf("zero-zoom linked layers unexpectedly emitted %q", forbidden)
			}
		}
		inkMatch := regexp.MustCompile(`@keyframes (d2Ink-[0-9a-f]+)\{0%\{fill:#000000\}50%\{fill:#eeeeee\}\}`).FindStringSubmatch(s)
		if inkMatch == nil {
			t.Fatalf("missing stepInk keyframes for #fff/#111 boards")
		}
		inkName := inkMatch[1]
		for _, want := range []string{
			`href="#d2-layer-link-` + hash + `-0"`,
			`href="#d2-layer-link-` + hash + `-1"`,
			`<g id="d2-layer-link-` + hash + `-0" class="d2-layer-link-` + hash + `"/>`,
			`<g id="d2-layer-link-` + hash + `-1" class="d2-layer-link-` + hash + `"/>`,
			`#d2-layer-link-` + hash + `-0:target~*>.d2-frame-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`#d2-layer-link-` + hash + `-1:target~*>.d2-frame-` + hash + `-0{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`#d2-layer-link-` + hash + `-0:target~g>.` + inkName + `{fill:#eeeeee!important}`,
			`#d2-layer-link-` + hash + `-1:target~g>.` + inkName + `{fill:#000000!important}`,
			`.d2-layer-link-` + hash + `:target~g>.d2-progress-` + hash + `{animation-play-state:paused!important}`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("missing expected instant navigation or stepInk rule %q", want)
			}
		}
	})

	t.Run("zero zoom with dark theme updates stepInk overrides", func(t *testing.T) {
		darkRoot := d2target.NewDiagram()
		darkRoot.Layers = []*d2target.Diagram{detail}
		darkRoot.Shapes = root.Shapes
		darkFrames, err := Timeline(darkRoot, 1000)
		if err != nil {
			t.Fatal(err)
		}
		darkHash, err := darkRoot.HashID(nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := WrapTimeline(darkRoot, nil, darkFrames, svgs, d2svg.RenderOpts{
			AnimateProgress: &on,
			DarkThemeID:     &d2themescatalog.DarkMauve.ID,
		}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		if strings.Contains(s, "<filter") || strings.Contains(s, "@keyframes d2-hold-") {
			t.Fatal("zero-zoom dark-theme linked layers unexpectedly emitted contrast filter or hold keyframes")
		}
		inkMatch := regexp.MustCompile(`@keyframes (d2Ink-[0-9a-f]+)\{0%\{fill:#000000\}50%\{fill:#eeeeee\}\}`).FindStringSubmatch(s)
		if inkMatch == nil {
			t.Fatal("missing light-theme stepInk keyframes")
		}
		inkName := inkMatch[1]
		for _, want := range []string{
			`@media screen and (prefers-color-scheme:dark){@keyframes ` + inkName + `{0%{fill:#e1e1d1}50%{fill:#eeeeee}}}`,
			`#d2-layer-link-` + darkHash + `-1:target~g>.` + inkName + `{fill:#000000!important}`,
			`@media screen and (prefers-color-scheme:dark){#d2-layer-link-` + darkHash + `-1:target~g>.` + inkName + `{fill:#e1e1d1!important}}`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("missing dark-theme stepInk rule %q", want)
			}
		}
	})

	t.Run("zero zoom with uniform fills omits filter and stepInk", func(t *testing.T) {
		uRoot, uDetail := d2target.NewDiagram(), d2target.NewDiagram()
		uDetail.Name = "detail"
		uRoot.Root.Fill, uDetail.Root.Fill = "#fff", "#fff"
		uRoot.Layers = []*d2target.Diagram{uDetail}
		uRoot.Shapes = root.Shapes
		uDetail.Shapes = detail.Shapes
		uFrames, err := Timeline(uRoot, 1000)
		if err != nil {
			t.Fatal(err)
		}
		uHash, err := uRoot.HashID(nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := WrapTimeline(uRoot, nil, uFrames, svgs, d2svg.RenderOpts{AnimateProgress: &on}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		for _, forbidden := range []string{"<filter", "d2-ink-", "d2Ink-", "@keyframes d2-hold-", "@keyframes d2-hide-", "@keyframes d2-click-", "d2LayerStep-"} {
			if strings.Contains(s, forbidden) {
				t.Errorf("uniform-fill zero-zoom linked layers unexpectedly emitted %q", forbidden)
			}
		}
		for _, want := range []string{
			`#d2-layer-link-` + uHash + `-0:target~*>#d2-frame-` + uHash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`#d2-layer-link-` + uHash + `-1:target~*>#d2-frame-` + uHash + `-0{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("uniform-fill zero-zoom missing navigation rule %q", want)
			}
		}
	})

	t.Run("zero zoom with non-uniform frame durations keeps clip-path reset on target", func(t *testing.T) {
		cRoot, cDetail := d2target.NewDiagram(), d2target.NewDiagram()
		cDetail.Name = "detail"
		cRoot.Root.Fill, cDetail.Root.Fill = "#fff", "#111"
		cDetail.Root.Annotation = &d2target.Annotation{Label: "Read this longer caption carefully before advancing."}
		cRoot.Layers = []*d2target.Diagram{cDetail}
		cRoot.Shapes = root.Shapes
		cDetail.Shapes = detail.Shapes
		cFrames, err := Timeline(cRoot, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if cFrames[0].DurationMS == cFrames[1].DurationMS {
			t.Fatalf("expected non-uniform durations from caption ReadingMS, got %+v", cFrames)
		}
		cHash, err := cRoot.HashID(nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := WrapTimeline(cRoot, nil, cFrames, svgs, d2svg.RenderOpts{AnimateProgress: &on}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		for _, forbidden := range []string{"<filter", "d2-ink-", "@keyframes d2-hold-", "@keyframes d2-hide-", "@keyframes d2-click-", "d2LayerStep-"} {
			if strings.Contains(s, forbidden) {
				t.Errorf("non-uniform zero-zoom linked layers unexpectedly emitted %q", forbidden)
			}
		}
		for _, want := range []string{
			`{clip-path:inset(50%)`,
			`.d2-layer-link-` + cHash + `:target~*>.d2-frame-` + cHash + `{animation-play-state:paused!important;opacity:0!important;transform:none!important;clip-path:none!important;pointer-events:none!important;--d2-link-visibility:hidden!important}`,
			`#d2-layer-link-` + cHash + `-0:target~*>.d2-frame-` + cHash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`@keyframes d2Ink-`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("non-uniform zero-zoom missing %q", want)
			}
		}
	})

	t.Run("zero zoom without progress keeps direct sibling target navigation", func(t *testing.T) {
		out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{AnimateProgress: &off}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		for _, forbidden := range []string{"<filter", "d2Ink-", "@keyframes d2-hold-", "@keyframes d2-hide-", "@keyframes d2-click-"} {
			if strings.Contains(s, forbidden) {
				t.Errorf("zero-zoom without progress unexpectedly emitted %q", forbidden)
			}
		}
		for _, want := range []string{
			`#d2-layer-link-` + hash + `-0:target~#d2-frame-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`#d2-layer-link-` + hash + `-1:target~#d2-frame-` + hash + `-0{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("missing direct target rule %q", want)
			}
		}
	})

	t.Run("positive zoom preserves camera zooms and contrast filter", func(t *testing.T) {
		posLinks := layerLinks(nav, frames, 400)
		if len(posLinks) != 2 || !posLinks[0].hasCamera() || !posLinks[1].hasCamera() || posLinks[0].duration != 400 {
			t.Fatalf("unexpected positive-zoom links: %+v", posLinks)
		}
		out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{AnimateProgress: &on}, 400)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		for _, want := range []string{
			`<filter id="d2-ink-`,
			`@keyframes d2-click-`,
			`@keyframes d2-hold-`,
			`@media (prefers-reduced-motion:no-preference){@keyframes d2Transition-`,
			`var(--d2-click-time,400ms)`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("positive-zoom linked layers missing %q", want)
			}
		}
		if strings.Contains(s, "@keyframes d2Ink-") {
			t.Error("positive-zoom linked layers should use the crossfade contrast filter instead of stepInk")
		}
	})
}

func TestZeroZoomLinkedLayersWithStepsAndMultiHop(t *testing.T) {
	portal := func(id, link string) d2target.Shape {
		return d2target.Shape{ID: id, Type: "rectangle", Link: link, Width: 30, Height: 20}
	}
	root := d2target.NewDiagram()
	a, aStep, deep, b := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	a.Name, aStep.Name, deep.Name, b.Name = "a", "1", "deep", "b"
	// Layer a and its step share #111 (same #eeeeee ink), so stepInk stays filter-free
	// while layer a still runs its local two-step d2LayerStep sequence when clicked.
	root.Root.Fill, a.Root.Fill, aStep.Root.Fill, deep.Root.Fill, b.Root.Fill = "#fff", "#111", "#111", "#222", "#eee"
	root.Shapes = []d2target.Shape{
		portal("a", "root.layers.a"),
		portal("aStep", "root.layers.a.steps.1"),
		portal("b", "root.layers.b"),
	}
	a.Shapes = []d2target.Shape{portal("deep", "root.layers.a.layers.deep"), portal("shortcut", "root.layers.b")}
	aStep.Shapes = []d2target.Shape{portal("deep", "root.layers.a.layers.deep"), portal("shortcut", "root.layers.b")}
	deep.Shapes = []d2target.Shape{portal("home", "root")}
	b.Shapes = []d2target.Shape{portal("back", "root")}
	a.Layers = []*d2target.Diagram{deep}
	a.Steps = []*d2target.Diagram{aStep}
	root.Layers = []*d2target.Diagram{a, b}

	frames, err := Timeline(root, 1000)
	if err != nil {
		t.Fatal(err)
	}
	// Preorder: 0=root, 1=a, 2=deep, 3=a.steps.1, 4=b.
	if len(frames) != 5 {
		t.Fatalf("got %d frames, want 5", len(frames))
	}
	svgs := make([][]byte, len(frames))
	for i, f := range frames {
		svgs[i] = linkedShapeFrame("0 0 120 80", f.Diagram.Shapes...)
	}
	on := true
	out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{AnimateProgress: &on}, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertValidXML(t, out)
	s := string(out)
	for _, forbidden := range []string{
		"<filter",
		"d2-ink-",
		"@keyframes d2-hold-",
		"@keyframes d2-hide-",
		"@keyframes d2-click-",
		"var(--d2-click-time,0ms)",
		"filter:none!important",
	} {
		if strings.Contains(s, forbidden) {
			t.Errorf("zero-zoom multi-hop/steps unexpectedly emitted %q", forbidden)
		}
	}
	hash, err := root.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	inkMatch := regexp.MustCompile(`@keyframes (d2Ink-[0-9a-f]+)\{`).FindStringSubmatch(s)
	if inkMatch == nil {
		t.Fatal("missing stepInk keyframes")
	}
	inkName := inkMatch[1]
	// Layer a (frames 1 and 3) keeps its local two-step clock when clicked at zoomMS=0.
	for _, want := range []string{
		`@keyframes d2LayerStep-` + hash + `-1{`,
		`@keyframes d2LayerStep-` + hash + `-3{`,
		`#d2-layer-link-` + hash + `-0:target~*>.d2-layer-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
		`#d2-layer-link-` + hash + `-0:target~*>.d2-layer-` + hash + `-1>g{animation:var(--d2-slot) 0ms infinite;animation-play-state:var(--d2-step-play,running)}`,
		`#d2-layer-link-` + hash + `-1:target~*>.d2-layer-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
		`#d2-layer-link-` + hash + `-1:target~*>.d2-layer-` + hash + `-1>g{animation:var(--d2-slot) -1000ms infinite;animation-play-state:var(--d2-step-play,running)}`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing multi-step layer playback rule %q", want)
		}
	}
	// Single-frame destinations (including 2-hop sibling shortcut and 2-hop ancestor pullback) cut directly.
	// Links in frame order:
	// 0: root.a -> slot 1 (a, #111 -> #eeeeee)
	// 1: root.aStep -> slot 1 at -1000ms (a.steps.1, #111 -> #eeeeee)
	// 2: root.b -> frame 4 (b, #eee -> #111111)
	// 3: a.deep -> frame 2 (deep, #222 -> #dddddd)
	// 4: a.shortcut -> frame 4 (b, #eee -> #111111)   [2-hop sibling]
	// 5: deep.home -> frame 0 (root, #fff -> #000000) [2-hop pullback]
	// 6: a.steps.1.deep -> frame 2 (deep, #222 -> #dddddd)
	// 7: a.steps.1.shortcut -> frame 4 (b, #eee -> #111111)
	// 8: b.back -> frame 0 (root, #fff -> #000000)
	wantLinks := []struct {
		to       int
		ink      string
		sequence bool
	}{
		{1, "#eeeeee", true},
		{3, "#eeeeee", true},
		{4, "#111111", false},
		{2, "#dddddd", false},
		{4, "#111111", false},
		{0, "#000000", false},
		{2, "#dddddd", false},
		{4, "#111111", false},
		{0, "#000000", false},
	}
	for idx, want := range wantLinks {
		id := "d2-layer-link-" + hash + "-" + strconv.Itoa(idx)
		if !want.sequence {
			navRule := "#" + id + ":target~*>.d2-frame-" + hash + "-" + strconv.Itoa(want.to) + "{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}"
			if !strings.Contains(s, navRule) {
				t.Errorf("link %d missing navigation rule %q", idx, navRule)
			}
		}
		inkRule := "#" + id + ":target~g>." + inkName + "{fill:" + want.ink + "!important}"
		if !strings.Contains(s, inkRule) {
			t.Errorf("link %d missing stepInk rule %q", idx, inkRule)
		}
	}

	// Defensive checks when zero-duration links are passed directly to helpers.
	synthetic := []layerLink{{
		id:       "d2-layer-link-test-0",
		from:     0,
		to:       1,
		legs:     []frameLeg{{from: 0, to: 1, zoom: LayerZoom{Focus: &root.Shapes[0], Inward: true}}},
		duration: 0,
	}}
	var css bytes.Buffer
	writeClickZooms(&css, synthetic, "test", image.Rect(0, 0, 100, 100), nil, 0)
	writeClickZooms(&css, synthetic, "test", image.Rect(0, 0, 100, 100), nil, 400)
	if css.Len() != 0 {
		t.Errorf("writeClickZooms on zero-duration link emitted %q", css.String())
	}
	writeLayerNavigation(&css, "test", synthetic, nil, "", false)
	if got := css.String(); strings.Contains(got, "d2-hold-") || strings.Contains(got, "d2-hide-") ||
		!strings.Contains(got, "#d2-layer-link-test-0:target~#d2-frame-test-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}") {
		t.Errorf("writeLayerNavigation with zero-duration link emitted unexpected CSS: %s", got)
	}
}

func TestZeroZoomMultiStepLayerWithContrastingStepBackgrounds(t *testing.T) {
	root, detail, step := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
	detail.Name, step.Name = "detail", "1"
	root.Root.Fill, detail.Root.Fill, step.Root.Fill = "#fff", "#111", "#fff"
	root.Shapes = []d2target.Shape{{ID: "a", Type: "rectangle", Link: "root.layers.detail", Width: 40, Height: 20}}
	detail.Shapes = []d2target.Shape{{ID: "b", Type: "rectangle", Link: "root", Width: 40, Height: 20}}
	step.Shapes = []d2target.Shape{{ID: "b", Type: "rectangle", Link: "root", Width: 40, Height: 20}}
	detail.Steps = []*d2target.Diagram{step}
	root.Layers = []*d2target.Diagram{detail}

	frames, err := Timeline(root, 1000)
	if err != nil {
		t.Fatal(err)
	}
	svgs := [][]byte{
		linkedShapeFrame("0 0 100 60", root.Shapes...),
		linkedShapeFrame("0 0 100 60", detail.Shapes...),
		linkedShapeFrame("0 0 100 60", step.Shapes...),
	}
	hash, err := root.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	on := true
	t.Run("contrasting light-theme steps keep filter for live progress contrast without click holds", func(t *testing.T) {
		out, err := WrapTimeline(root, nil, frames, svgs, d2svg.RenderOpts{AnimateProgress: &on}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		for _, want := range []string{
			`<filter id="d2-ink-`,
			`@keyframes d2LayerStep-` + hash + `-1{`,
			`@keyframes d2LayerStep-` + hash + `-2{`,
			`#d2-layer-link-` + hash + `-0:target~*>.d2-layer-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`#d2-layer-link-` + hash + `-0:target~*>.d2-layer-` + hash + `-1>g{animation:var(--d2-slot) 0ms infinite;animation-play-state:var(--d2-step-play,running)}`,
			`#d2-layer-link-` + hash + `-1:target~*>.d2-frame-` + hash + `-0{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("contrasting multi-step zero-zoom SVG missing %q", want)
			}
		}
		for _, forbidden := range []string{
			`@keyframes d2Ink-`,
			`@keyframes d2-hold-`,
			`@keyframes d2-hide-`,
			`@keyframes d2-click-`,
			`var(--d2-click-time,0ms)`,
			`@media (prefers-reduced-motion:no-preference){@keyframes d2Transition-`,
		} {
			if strings.Contains(s, forbidden) {
				t.Errorf("contrasting multi-step zero-zoom SVG unexpectedly emitted %q", forbidden)
			}
		}
	})

	t.Run("dark-theme-only contrast variation within steps also enables filter", func(t *testing.T) {
		dRoot, dDetail, dStep := d2target.NewDiagram(), d2target.NewDiagram(), d2target.NewDiagram()
		dDetail.Name, dStep.Name = "detail", "1"
		// In light theme, #fff and N7 both resolve to #ffffff -> #000000 ink.
		// In DarkMauve, #fff -> #000000 while N7 -> #e1e1d1, so ink varies across steps.
		dRoot.Root.Fill, dDetail.Root.Fill, dStep.Root.Fill = "#111", "#fff", "N7"
		dRoot.Shapes, dDetail.Shapes, dStep.Shapes = root.Shapes, detail.Shapes, step.Shapes
		dDetail.Steps = []*d2target.Diagram{dStep}
		dRoot.Layers = []*d2target.Diagram{dDetail}
		dFrames, err := Timeline(dRoot, 1000)
		if err != nil {
			t.Fatal(err)
		}
		out, err := WrapTimeline(dRoot, nil, dFrames, svgs, d2svg.RenderOpts{
			AnimateProgress: &on,
			DarkThemeID:     &d2themescatalog.DarkMauve.ID,
		}, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertValidXML(t, out)
		s := string(out)
		if !strings.Contains(s, `<filter id="d2-ink-`) || strings.Contains(s, `@keyframes d2Ink-`) || strings.Contains(s, `@keyframes d2-hold-`) {
			t.Fatal("dark-theme-only contrasting multi-step layer should use contrast filter without click holds")
		}
	})
}
