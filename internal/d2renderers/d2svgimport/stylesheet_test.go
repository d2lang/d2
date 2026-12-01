package d2svgimport

import (
	"context"
	"errors"
	"image/color"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/internal/d2renderers/d2scene"
)

func TestImportNodeStylesheetCascadeGlobalOrderAndClasses(t *testing.T) {
	result := mustImport(t, `<svg width="20" height="10" fill="#aa0000">
  <style type=" Text/CSS ">
    .base { fill: #010203; stroke: #040506; stroke-width: 2; opacity: .5; }
    .first { fill: #111213; }
  </style>
  <g id="group" class="base">
    <rect id="sheet" class=" first&#x9;base&#xA;first " fill="#ff0000" width="4" height="4"/>
    <rect id="inline" class="first base" x="5" width="4" height="4" fill="#ff0000" style="fill:#aabbcc;stroke-width:4"/>
    <rect id="inherited" x="10" width="4" height="4"/>
  </g>
  <style><![CDATA[
    .first { fill: #070809; }
    .base { fill: #0a0b0c; stroke-width: 3; }
  ]]></style>
</svg>`)

	// Both style elements are non-rendering. The second block occurs after the
	// shapes, but still participates in the global author cascade.
	if len(result.Root.Children) != 1 || result.Root.Children[0].ID != "group" {
		t.Fatalf("root children = %#v", result.Root.Children)
	}
	group := result.Root.Children[0]
	if !reflect.DeepEqual(group.Classes, []string{"base"}) || len(group.Children) != 3 {
		t.Fatalf("group classes/children = %#v/%d", group.Classes, len(group.Children))
	}

	sheetNode := group.Children[0]
	if !reflect.DeepEqual(sheetNode.Classes, []string{"first", "base"}) || sheetNode.Opacity != .5 {
		t.Fatalf("sheet classes/opacity = %#v/%v", sheetNode.Classes, sheetNode.Opacity)
	}
	sheet := sheetNode.Primitive.(d2scene.Rect)
	// Presentation fill loses to class rules. Class attribute token order does
	// not affect the result; the later .base rule wins by stylesheet order.
	assertSolidColor(t, sheet.Fill, color.NRGBA{R: 0x0a, G: 0x0b, B: 0x0c, A: 0xff})
	assertSolidColor(t, sheet.Stroke.Paint, color.NRGBA{R: 4, G: 5, B: 6, A: 0xff})
	if sheet.Stroke.Width != 3 {
		t.Fatalf("stylesheet stroke width = %v", sheet.Stroke.Width)
	}

	inlineNode := group.Children[1]
	inline := inlineNode.Primitive.(d2scene.Rect)
	assertSolidColor(t, inline.Fill, color.NRGBA{R: 0xaa, G: 0xbb, B: 0xcc, A: 0xff})
	if inline.Stroke == nil || inline.Stroke.Width != 4 || inlineNode.Opacity != .5 {
		t.Fatalf("inline cascade = %#v, opacity %v", inline.Stroke, inlineNode.Opacity)
	}

	// The class rule on the group inherits to an unclassified descendant;
	// opacity remains non-inherited.
	inheritedNode := group.Children[2]
	inherited := inheritedNode.Primitive.(d2scene.Rect)
	assertSolidColor(t, inherited.Fill, color.NRGBA{R: 0x0a, G: 0x0b, B: 0x0c, A: 0xff})
	if inherited.Stroke == nil || inherited.Stroke.Width != 3 || inheritedNode.Opacity != 1 {
		t.Fatalf("inherited stylesheet = %#v, opacity %v", inherited.Stroke, inheritedNode.Opacity)
	}
	if result.Metrics.ParsedElements != 7 || result.Metrics.EmittedElements != 5 {
		t.Fatalf("stylesheet element metrics = %+v", result.Metrics)
	}
}

func TestImportNodeStylesheetSelectorMatchingIsCaseSensitive(t *testing.T) {
	result := mustImport(t, `<svg width="2" height="1"><style>.Paint{fill:red}</style><rect class="paint" width="1" height="1"/><rect class="Paint" x="1" width="1" height="1"/></svg>`)
	first := result.Root.Children[0].Primitive.(d2scene.Rect)
	second := result.Root.Children[1].Primitive.(d2scene.Rect)
	assertSolidColor(t, first.Fill, color.NRGBA{A: 0xff})
	assertSolidColor(t, second.Fill, color.NRGBA{R: 0xff, A: 0xff})
}

func TestClassTokensUseOnlySVGWhitespaceAndPreserveOrder(t *testing.T) {
	importer := svgImporter{ctx: context.Background(), source: "classes.svg", limits: generousImportLimits()}
	classes, classSet, err := importer.classTokens(&svgElement{name: "rect", attrs: map[string]string{
		"class": " alpha\tbeta\ngamma\ralpha\fpunctuated:name ",
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"alpha", "beta", "gamma", "punctuated:name"}
	if !reflect.DeepEqual(classes, want) || len(classSet) != len(want) {
		t.Fatalf("classes/set = %#v/%#v, want %#v", classes, classSet, want)
	}
	for _, class := range want {
		if _, ok := classSet[class]; !ok {
			t.Fatalf("class set is missing %q", class)
		}
	}
}

func TestImportNodeRejectsUnsupportedStylesheets(t *testing.T) {
	tests := []struct {
		name, source, want string
	}{
		{"type", `<svg width="1" height="1"><style type="text/plain">.a{fill:red}</style></svg>`, "unsupported type"},
		{"style-attribute", `<svg width="1" height="1"><style class="a">.a{fill:red}</style></svg>`, `unsupported attribute "class"`},
		{"style-child", `<svg width="1" height="1"><style>.a{fill:red}<g/></style></svg>`, "cannot contain child"},
		{"at-rule", `<svg width="1" height="1"><style>@media screen {.a{fill:red}}</style></svg>`, "at-rules"},
		{"id-selector", `<svg width="1" height="1"><style>#a{fill:red}</style></svg>`, "unsupported stylesheet selector"},
		{"compound-selector", `<svg width="1" height="1"><style>.a.b{fill:red}</style></svg>`, "unsupported stylesheet selector"},
		{"descendant-selector", `<svg width="1" height="1"><style>.a .b{fill:red}</style></svg>`, "unsupported stylesheet selector"},
		{"comma-selector", `<svg width="1" height="1"><style>.a,rect{fill:red}</style></svg>`, "unsupported stylesheet selector"},
		{"pseudo-selector", `<svg width="1" height="1"><style>.a:hover{fill:red}</style></svg>`, "unsupported stylesheet selector"},
		{"attribute-selector", `<svg width="1" height="1"><style>.a[x]{fill:red}</style></svg>`, "unsupported stylesheet selector"},
		{"empty-selector", `<svg width="1" height="1"><style>{animation:spin 1s}</style></svg>`, "malformed stylesheet selector"},
		{"unterminated-css-comment", `<svg width="1" height="1"><style>/* no .a{fill:red}</style></svg>`, "unterminated CSS comment"},
		{"unterminated-css-comment-slash-star-slash", `<svg width="1" height="1"><style>/*/</style></svg>`, "unterminated CSS comment"},
		{"stray-css-comment-end", `<svg width="1" height="1"><style>.a{fill:red}*/</style></svg>`, "malformed CSS comment"},
		{"comment-splits-property", `<svg width="1" height="1"><style>.a{fi/*c*/ll:red}</style></svg>`, "malformed stylesheet declaration"},
		{"xml-comment", `<svg width="1" height="1"><style>.a{fill:red}<!-- no --></style></svg>`, "XML comments"},
		{"inline-unterminated-css-comment", `<svg width="1" height="1"><rect width="1" height="1" style="fill:red /* oops"/></svg>`, "unterminated CSS comment"},
		{"inline-stray-css-comment-end", `<svg width="1" height="1"><rect width="1" height="1" style="fill:red */"/></svg>`, "malformed CSS comment"},
		{"important", `<svg width="1" height="1"><style>.a{fill:red ! important}</style></svg>`, "!important"},
		{"unknown-property-unused", `<svg width="1" height="1"><style>.unused{unsupported-property:none}</style></svg>`, `unsupported stylesheet property "unsupported-property"`},
		{"css-rotate-property", `<svg width="1" height="1"><style>.a{rotate:45deg}</style></svg>`, `unsupported stylesheet property "rotate"`},
		{"offset-path-property", `<svg width="1" height="1"><style>.a{offset-path:path('M0 0L1 1')}</style></svg>`, `unsupported stylesheet property "offset-path"`},
		{"invalid-value-unused", `<svg width="1" height="1"><style>.unused{stroke-width:bad}</style></svg>`, "invalid stroke-width"},
		{"css-transform", `<svg width="1" height="1"><style>.a{transform:scale(2)}</style></svg>`, "unsupported stylesheet transform"},
		{"keyframes-missing-name", `<svg width="1" height="1"><style>@keyframes {from{opacity:0}}</style></svg>`, "at-rules"},
		{"media-color-scheme", `<svg width="1" height="1"><style>@media (prefers-color-scheme: dark) {.a{fill:white}}</style></svg>`, "at-rules"},
		{"media-min-width", `<svg width="1" height="1"><style>@media (min-width: 600px) {.a{fill:red}}</style></svg>`, "at-rules"},
		{"media-compound-and", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: reduce) and (min-width: 600px) {.a{animation:none}}</style></svg>`, "at-rules"},
		{"media-compound-comma", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: reduce), screen {.a{animation:none}}</style></svg>`, "at-rules"},
		{"media-negated", `<svg width="1" height="1"><style>@media not (prefers-reduced-motion: reduce) {.a{animation:spin 1s}}</style></svg>`, "at-rules"},
		{"media-screen-and-reduced", `<svg width="1" height="1"><style>@media screen and (prefers-reduced-motion: reduce) {.a{animation:none}}</style></svg>`, "at-rules"},
		{"media-invalid-value", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: always) {.a{animation:none}}</style></svg>`, "at-rules"},
		{"media-unterminated", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: reduce) {.a{animation:none}</style></svg>`, "unterminated CSS @media"},
		{"media-nested-unsupported", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: reduce) {@media screen {.a{fill:red}}}</style></svg>`, "at-rules"},
		{"media-reduced-unsupported-prop", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: reduce) {.a{unsupported-property:none}}</style></svg>`, `unsupported stylesheet property "unsupported-property"`},
		{"media-reduced-css-transform", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: reduce) {.a{transform:scale(2)}}</style></svg>`, "unsupported stylesheet transform"},
		{"media-no-preference-paint", `<svg width="1" height="1"><style>@media (prefers-reduced-motion: no-preference) {.a{fill:red}}</style></svg>`, "no-preference"},
		{"media-deep-nesting", `<svg width="1" height="1"><style>` + strings.Repeat("@media (prefers-reduced-motion: reduce){", 9) + strings.Repeat("}", 9) + `</style></svg>`, "nesting exceeds limit"},
		{"transform-origin-with-class-transform", `<svg width="10" height="10"><style>.spin{transform-origin:center;animation:spin 1s infinite}</style><rect class="spin" width="4" height="4" transform="rotate(45)"/></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-box-with-class-transform", `<svg width="10" height="10"><style>.spin{transform-box:fill-box;animation:spin 1s infinite}</style><rect class="spin" width="4" height="4" transform="scale(2)"/></svg>`, "combines transform with unsupported transform-box"},
		{"transform-origin-with-paint-and-transform", `<svg width="10" height="10"><style>.spin{fill:red;transform-origin:center}</style><rect class="spin" width="4" height="4" transform="rotate(45)"/></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-origin-with-tag-selector-transform", `<svg width="10" height="10"><style>rect{transform-origin:center;animation:spin 1s infinite}</style><rect width="4" height="4" transform="rotate(45)"/></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-origin-with-id-selector-transform", `<svg width="10" height="10"><style>#gear{transform-origin:center;animation:spin 1s infinite}</style><rect id="gear" width="4" height="4" transform="rotate(45)"/></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-origin-with-complex-selector-transform", `<svg width="10" height="10"><style>g > rect{transform-origin:center;animation:spin 1s infinite}</style><g><rect width="4" height="4" transform="rotate(45)"/></g></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-origin-inline-with-transform", `<svg width="10" height="10"><rect width="4" height="4" transform="rotate(45)" style="transform-origin:center"/></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-box-inline-with-transform", `<svg width="10" height="10"><rect width="4" height="4" transform="rotate(45)" style="transform-box:fill-box"/></svg>`, "combines transform with unsupported transform-box"},
		{"transform-origin-with-css-transform", `<svg width="10" height="10"><style>.spin{transform-origin:center;transform:rotate(45deg)}</style><rect class="spin" width="4" height="4"/></svg>`, "unsupported stylesheet transform"},
		{"transform-origin-in-reduced-motion-with-transform", `<svg width="10" height="10"><style>@media (prefers-reduced-motion: reduce){.spin{transform-origin:center}}</style><rect class="spin" width="4" height="4" transform="rotate(45)"/></svg>`, "combines transform with unsupported transform-origin"},
		{"transform-origin-in-no-preference-with-transform", `<svg width="10" height="10"><style>@media (prefers-reduced-motion: no-preference){.spin{transform-origin:center;animation:spin 1s}}</style><rect class="spin" width="4" height="4" transform="rotate(45)"/></svg>`, "combines transform with unsupported transform-origin"},
		{"missing-colon", `<svg width="1" height="1"><style>.a{fill}</style></svg>`, "malformed stylesheet declaration"},
		{"empty-value", `<svg width="1" height="1"><style>.a{fill:}</style></svg>`, "malformed stylesheet declaration"},
		{"nested-brace", `<svg width="1" height="1"><style>.a{{fill:red}}</style></svg>`, "malformed stylesheet declaration block"},
		{"unterminated", `<svg width="1" height="1"><style>.a{fill:red</style></svg>`, "unterminated declaration block"},
		{"unexpected-close", `<svg width="1" height="1"><style>}</style></svg>`, "unexpected closing brace"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := ImportNode(context.Background(), "style.svg", []byte(test.source), generousImportLimits())
			if err == nil || result != nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("result/error = %#v/%v; want %q", result, err, test.want)
			}
		})
	}
}

func TestImportNodeStylesheetLimitsAndMetrics(t *testing.T) {
	source := []byte(`<svg width="2" height="1"><style type="text/css">.paint{fill:red}</style><rect class="paint" width="2" height="1"/></svg>`)
	limits := generousImportLimits()
	limits.MaxBytes = len(source)
	result, err := ImportNode(context.Background(), "style.svg", source, limits)
	if err != nil {
		t.Fatal(err)
	}
	if result.Metrics.SourceBytes != len(source) || result.Metrics.ParsedElements != 3 || result.Metrics.ParsedAttributes != 6 || result.Metrics.EmittedElements != 2 {
		t.Fatalf("stylesheet metrics = %+v", result.Metrics)
	}

	for _, test := range []struct {
		name, want string
		change     func(*Limits)
	}{
		{"bytes", "bytes", func(l *Limits) { l.MaxBytes = len(source) - 1 }},
		{"elements", "element count", func(l *Limits) { l.MaxElements = result.Metrics.ParsedElements - 1 }},
		{"attributes", "attribute count", func(l *Limits) { l.MaxAttributes = result.Metrics.ParsedAttributes - 1 }},
		{"attribute-bytes", "attribute bytes", func(l *Limits) { l.MaxAttributeBytes = result.Metrics.ParsedAttributeBytes - 1 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			limited := limits
			test.change(&limited)
			got, err := ImportNode(context.Background(), "style.svg", source, limited)
			if err == nil || got != nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("result/error = %#v/%v; want %q", got, err, test.want)
			}
		})
	}
}

func TestStylesheetAndClassScansPreserveCancellation(t *testing.T) {
	limits := generousImportLimits()
	limits.MaxBytes = 1 << 20
	limits.MaxAttributeBytes = 1 << 20

	importer := svgImporter{ctx: &cancelAfterContext{remaining: 3}, source: "cancel.svg", limits: limits}
	if _, err := importer.parseStylesheet(strings.Repeat(" ", 32<<10)); !errors.Is(err, context.Canceled) {
		t.Fatalf("stylesheet cancellation = %v", err)
	}

	importer = svgImporter{ctx: &cancelAfterContext{remaining: 3}, source: "cancel.svg", limits: limits}
	if _, err := importer.parseStylesheet("/*" + strings.Repeat("x", 32<<10) + "*/"); !errors.Is(err, context.Canceled) {
		t.Fatalf("stylesheet comment cancellation = %v", err)
	}

	importer = svgImporter{ctx: &cancelAfterContext{remaining: 3}, source: "cancel.svg", limits: limits}
	if _, err := importer.parseStylesheet("@media (prefers-reduced-motion: reduce){" + strings.Repeat(" ", 32<<10) + "}"); !errors.Is(err, context.Canceled) {
		t.Fatalf("stylesheet reduced-motion cancellation = %v", err)
	}

	importer = svgImporter{ctx: &cancelAfterContext{remaining: 3}, source: "cancel.svg", limits: limits}
	_, _, err := importer.classTokens(&svgElement{name: "rect", attrs: map[string]string{"class": strings.Repeat("x ", 16<<10)}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("class token cancellation = %v", err)
	}

	importer = svgImporter{ctx: &cancelAfterContext{remaining: 3}, source: "cancel.svg", limits: limits}
	if err := importer.appendStylesheetText(&svgElement{name: "style"}, []byte(strings.Repeat("x", 32<<10))); !errors.Is(err, context.Canceled) {
		t.Fatalf("stylesheet text cancellation = %v", err)
	}
}

func TestImportAnimatedSVGWithCompanionCSSAndReducedMotion(t *testing.T) {
	result := mustImport(t, `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="16" viewBox="0 0 32 16">
  <style>
    /* Spinner icon stylesheet (don't { break } comments) */
    @keyframes /* rotation */ spin {
      /* 0% start */
      0% { transform: rotate(0deg); }
      100% { transform: rotate(360deg); }
    }
    @-webkit-keyframes "my pulse" {
      from { opacity: 1; }
      to { opacity: 0.4; }
    }
    .spinner {
      fill: /* cobalt */ #2563eb;
      transform-box: fill-box;
      transform-origin: center;
      -webkit-transform-origin: 50% 50%;
      will-change: transform, opacity;
      transition: opacity 200ms ease, transform 200ms ease;
      transition-property: opacity;
      transition-duration: 200ms;
      transition-timing-function: ease-in-out;
      transition-delay: 0s;
      transition-behavior: normal;
      animation: spin 1.2s linear infinite;
      -webkit-animation: spin 1.2s linear infinite;
    }
    #pulse {
      transform-origin: center;
      animation: "my pulse" 1s ease-in-out infinite;
    }
    circle {
      transform-box: fill-box;
      transform-origin: center;
      transition: transform 150ms ease;
    }
    @media (prefers-reduced-motion: reduce) {
      /* Stop motion cleanly */
      *, *::before, *::after {
        animation: none !important;
        animation-duration: 0.01ms !important;
        transition: none !important;
      }
    }
    @media all and (prefers-reduced-motion: reduce) {
      .spinner { animation-play-state: paused; }
    }
    @media (prefers-reduced-motion) {
      #pulse { animation: none; }
    }
    @media (prefers-reduced-motion: no-preference) {
      @keyframes wobble { from { transform: rotate(-5deg); } to { transform: rotate(5deg); } }
      .spinner { animation-name: spin; will-change: transform; }
    }
  </style>
  <rect class="spinner" x="0" y="0" width="12" height="16"/>
  <circle id="pulse" cx="18" cy="8" r="4" fill="#10b981" style="/* inline */ transform-origin: center; will-change: opacity; transition: opacity 100ms"/>
  <rect x="0" y="0" width="8" height="16" fill="#dc2626" transform="translate(24 0)"/>
</svg>`)

	frame := renderImportedRaster(t, result)
	if got := frame.NRGBAAt(6, 8); got != (color.NRGBA{R: 0x25, G: 0x63, B: 0xeb, A: 0xff}) {
		t.Fatalf("spinner base pixel = %v, want cobalt #2563eb", got)
	}
	if got := frame.NRGBAAt(18, 8); got != (color.NRGBA{R: 0x10, G: 0xb9, B: 0x81, A: 0xff}) {
		t.Fatalf("pulse circle pixel = %v, want emerald #10b981", got)
	}
	if got := frame.NRGBAAt(28, 8); got != (color.NRGBA{R: 0xdc, G: 0x26, B: 0x26, A: 0xff}) {
		t.Fatalf("unrelated transformed sibling pixel = %v, want red #dc2626", got)
	}
}

func TestImportReducedMotionMediaAppliesStaticFallbackPaint(t *testing.T) {
	result := mustImport(t, `<svg width="16" height="16" viewBox="0 0 16 16">
  <style>
    .moving { fill: #ff0000; animation: spin 1s linear infinite; }
    .still { display: none; fill: #127944; }
    @media (prefers-reduced-motion: reduce) {
      .moving { display: none; }
      .still { display: inline; }
    }
    .still { opacity: 1; }
  </style>
  <rect class="moving" width="16" height="16"/>
  <rect class="still" width="16" height="16"/>
</svg>`)

	frame := renderImportedRaster(t, result)
	if got := frame.NRGBAAt(8, 8); got != (color.NRGBA{R: 0x12, G: 0x79, B: 0x44, A: 0xff}) {
		t.Fatalf("reduced-motion fallback pixel = %v, want #127944", got)
	}
}

func TestImportTransformOriginSafeWithoutStaticTransformOnElement(t *testing.T) {
	result := mustImport(t, `<svg width="20" height="10" viewBox="0 0 20 10">
  <style>
    /* transform-origin is not inherited, and transform="none" is not a static transform */
    .pivot { transform-box: fill-box; transform-origin: center; animation: spin 1s infinite; }
    .unused { transform-origin: center; }
  </style>
  <rect class="pivot" width="8" height="10" fill="#1d4ed8" transform="none"/>
  <g style="transform-origin: center; transform-box: fill-box">
    <rect x="0" y="0" width="8" height="10" fill="#15803d" transform="translate(12 0)"/>
  </g>
</svg>`)

	frame := renderImportedRaster(t, result)
	if got := frame.NRGBAAt(4, 5); got != (color.NRGBA{R: 0x1d, G: 0x4e, B: 0xd8, A: 0xff}) {
		t.Fatalf("transform=none pixel = %v, want #1d4ed8", got)
	}
	if got := frame.NRGBAAt(16, 5); got != (color.NRGBA{R: 0x15, G: 0x80, B: 0x3d, A: 0xff}) {
		t.Fatalf("child translated pixel = %v, want #15803d", got)
	}
	if got := frame.NRGBAAt(10, 5); got.A != 0 {
		t.Fatalf("gap pixel = %v, want transparent", got)
	}
}
