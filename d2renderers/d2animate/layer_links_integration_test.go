package d2animate_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2animate"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	d2log "github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileAndAnimateSVG(t *testing.T, source string) ([]byte, *d2target.Diagram, int) {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	engine := "dagre"
	compileOpts := &d2lib.CompileOptions{
		Layout: &engine,
		Ruler:  ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return func(ctx context.Context, g *d2graph.Graph) error {
				return d2dagrelayout.Layout(ctx, g, nil)
			}, nil
		},
	}
	diagram, _, err := d2lib.Compile(d2log.WithDefault(context.Background()), source, compileOpts)
	if err != nil {
		t.Fatal(err)
	}
	zoomMS, err := d2animate.LayerDuration(diagram)
	if err != nil {
		t.Fatal(err)
	}
	intervalMS := 1000
	if diagram.Config != nil && diagram.Config.AnimateInterval != nil {
		intervalMS = int(*diagram.Config.AnimateInterval)
	}
	frames, err := d2animate.SVGTimeline(diagram, nil, intervalMS, zoomMS)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := diagram.HashID(nil)
	if err != nil {
		t.Fatal(err)
	}
	renderOpts := d2svg.RenderOpts{MasterID: hash}
	svgs := make([][]byte, len(frames))
	for i, frame := range frames {
		svgs[i], err = d2svg.Render(frame.Picture(), &renderOpts)
		if err != nil {
			t.Fatal(err)
		}
	}
	out, err := d2animate.WrapTimeline(diagram, nil, frames, svgs, renderOpts, zoomMS)
	if err != nil {
		t.Fatal(err)
	}
	dec := xml.NewDecoder(bytes.NewReader(out))
	for {
		if _, err := dec.Token(); err != nil {
			if err == io.EOF {
				break
			}
			t.Fatalf("invalid SVG XML: %v", err)
		}
	}
	return out, diagram, zoomMS
}

func TestCompiledLinkedLayersZeroAndPositiveZoom(t *testing.T) {
	const base = `
style.fill: "#fff"
a: { link: layers.detail }
layers.detail: {
  style.fill: "#111"
  b: { link: root }
}
`
	for _, tc := range []struct {
		name   string
		config string
		zoom   int
	}{
		{"default animate-duration (0)", `vars: { d2-config: { animate-interval: 1000ms } }`, 0},
		{"explicit animate-duration 0ms", `vars: { d2-config: { animate-interval: 1000ms; animate-duration: 0ms } }`, 0},
		{"positive animate-duration 400ms", `vars: { d2-config: { animate-interval: 1000ms; animate-duration: 400ms } }`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, diagram, zoomMS := compileAndAnimateSVG(t, tc.config+"\n"+base)
			if zoomMS != tc.zoom {
				t.Fatalf("LayerDuration = %d, want %d", zoomMS, tc.zoom)
			}
			hash, err := diagram.HashID(nil)
			if err != nil {
				t.Fatal(err)
			}
			s := string(out)
			if !strings.Contains(s, `href="#d2-layer-link-`+hash+`-0"`) || !strings.Contains(s, `href="#d2-layer-link-`+hash+`-1"`) {
				t.Fatal("missing rewritten internal layer links")
			}
			if tc.zoom == 0 {
				for _, forbidden := range []string{
					`<filter id="d2-ink-`,
					`<filter`,
					`@keyframes d2-hold-`,
					`@keyframes d2-hide-`,
					`@keyframes d2-click-`,
					`var(--d2-click-time,0ms)`,
					`d2LayerStep-`,
				} {
					if strings.Contains(s, forbidden) {
						t.Errorf("zero-zoom SVG unexpectedly emitted %q", forbidden)
					}
				}
				inkMatch := regexp.MustCompile(`@keyframes (d2Ink-[0-9a-f]+)\{0%\{fill:#000000\}50%\{fill:#eeeeee\}\}`).FindStringSubmatch(s)
				if inkMatch == nil {
					t.Fatal("missing stepInk keyframes for #fff and #111 boards")
				}
				inkName := inkMatch[1]
				for _, want := range []string{
					`#d2-layer-link-` + hash + `-0:target~*>.d2-frame-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
					`#d2-layer-link-` + hash + `-1:target~*>.d2-frame-` + hash + `-0{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
					`#d2-layer-link-` + hash + `-0:target~g>.` + inkName + `{fill:#eeeeee!important}`,
					`#d2-layer-link-` + hash + `-1:target~g>.` + inkName + `{fill:#000000!important}`,
				} {
					if !strings.Contains(s, want) {
						t.Errorf("zero-zoom SVG missing %q", want)
					}
				}
			} else {
				for _, want := range []string{
					`<filter id="d2-ink-`,
					`@keyframes d2-click-`,
					`@keyframes d2-hold-`,
					`var(--d2-click-time,400ms)`,
					`@media (prefers-reduced-motion:no-preference){@keyframes d2Transition-`,
				} {
					if !strings.Contains(s, want) {
						t.Errorf("positive-zoom SVG missing %q", want)
					}
				}
				if strings.Contains(s, "@keyframes d2Ink-") {
					t.Error("positive-zoom SVG should use ink contrast filter instead of stepInk")
				}
			}
		})
	}
}

func TestCompiledLinkedLayersZeroZoomWithStepsAndMultiHop(t *testing.T) {
	t.Run("uniform step ink uses stepInk and plays layer steps without click holds", func(t *testing.T) {
		const source = `
vars: { d2-config: { animate-interval: 1000ms; animate-duration: 0ms } }
style.fill: "#fff"
a: { link: layers.a }
b: { link: layers.b }
layers: {
  a: {
    style.fill: "#111"
    deep: { link: layers.deep }
    shortcut: { link: root.layers.b }
    layers.deep: {
      style.fill: "#222"
      home: { link: root }
    }
    steps.1: {
      extra
    }
  }
  b: {
    style.fill: "#eee"
    back: { link: root }
  }
}
`
		out, diagram, zoomMS := compileAndAnimateSVG(t, source)
		if zoomMS != 0 {
			t.Fatalf("LayerDuration = %d, want 0", zoomMS)
		}
		hash, err := diagram.HashID(nil)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		for _, forbidden := range []string{
			`<filter`,
			`d2-ink-`,
			`@keyframes d2-hold-`,
			`@keyframes d2-hide-`,
			`@keyframes d2-click-`,
			`var(--d2-click-time,0ms)`,
			`filter:none!important`,
		} {
			if strings.Contains(s, forbidden) {
				t.Errorf("zero-zoom multi-hop/steps SVG unexpectedly emitted %q", forbidden)
			}
		}
		for _, want := range []string{
			`@keyframes d2Ink-`,
			`@keyframes d2LayerStep-` + hash + `-1{`,
			`@keyframes d2LayerStep-` + hash + `-3{`,
			`#d2-layer-link-` + hash + `-0:target~*>.d2-layer-` + hash + `-1{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important}`,
			`#d2-layer-link-` + hash + `-0:target~*>.d2-layer-` + hash + `-1>g{animation:var(--d2-slot) 0ms infinite;animation-play-state:var(--d2-step-play,running)}`,
		} {
			if !strings.Contains(s, want) {
				t.Errorf("zero-zoom multi-hop/steps SVG missing %q", want)
			}
		}
		// Remaining 7 single-frame links (including 2-hop sibling shortcut and 2-hop ancestor return) cut directly.
		re := regexp.MustCompile(`#d2-layer-link-` + regexp.QuoteMeta(hash) + `-[1-7]:target~\*>\.d2-frame-` + regexp.QuoteMeta(hash) + `-[024]\{opacity:1!important;--d2-link-visibility:initial!important;pointer-events:inherit!important\}`)
		if got := len(re.FindAllString(s, -1)); got != 7 {
			t.Fatalf("found %d single-frame instant-cut navigation rules, want 7", got)
		}
	})

	t.Run("contrasting step backgrounds inside multi-step layer retain filter for live step contrast", func(t *testing.T) {
		const source = `
vars: { d2-config: { animate-interval: 1000ms; animate-duration: 0ms } }
style.fill: "#fff"
a: { link: layers.detail }
layers.detail: {
  style.fill: "#111"
  b: { link: root }
  steps.1: {
    style.fill: "#fff"
    extra
  }
}
`
		out, diagram, zoomMS := compileAndAnimateSVG(t, source)
		if zoomMS != 0 {
			t.Fatalf("LayerDuration = %d, want 0", zoomMS)
		}
		hash, err := diagram.HashID(nil)
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		for _, want := range []string{
			`<filter id="d2-ink-`,
			`@keyframes d2LayerStep-` + hash + `-1{`,
			`@keyframes d2LayerStep-` + hash + `-2{`,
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
		} {
			if strings.Contains(s, forbidden) {
				t.Errorf("contrasting multi-step zero-zoom SVG unexpectedly emitted %q", forbidden)
			}
		}
	})
}
