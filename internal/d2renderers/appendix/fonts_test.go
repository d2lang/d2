package appendix_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2dagrelayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/appendix"
	"github.com/d2lang/d2/internal/d2renderers/d2scenebuild"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestAppendixFallbackFonts(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	opts := &d2svg.RenderOpts{}
	script := `api: API {tooltip: "Verify office traffic: Ж é 漢"}
api -> db`
	diagram, _, err := d2lib.Compile(context.Background(), script, &d2lib.CompileOptions{
		Ruler: ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
			return d2dagrelayout.DefaultLayout, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	svg, err := d2svg.Render(diagram, opts)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := appendix.AppendRendered(diagram, opts, ruler, svg)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := diagram.HashID(opts.Salt)
	if err != nil {
		t.Fatal(err)
	}
	regular := []byte("." + scope + " .text{font-family:" + scope + "-font-regular}")
	bold := []byte("." + scope + " .text-bold{font-family:" + scope + "-font-bold}")
	full := []byte(d2fonts.SourceSansPro.Font(0, d2fonts.FONT_STYLE_REGULAR).GetEncodedFull())
	if !bytes.Contains(rendered, regular) || bytes.Count(rendered, bold) != bytes.Count(svg, bold) || !bytes.Contains(rendered, full) {
		t.Fatal("expected only the full regular font for the tooltip")
	}

	// A tab is serialized as an XML character reference in generated text.
	// Keep the complete face for whitespace with browser-dependent aliases.
	withTab := *diagram
	withTab.Shapes = append([]d2target.Shape(nil), diagram.Shapes...)
	for i := range withTab.Shapes {
		if withTab.Shapes[i].Tooltip != "" {
			withTab.Shapes[i].Tooltip = "Two\twords"
		}
	}
	tabBoard, err := d2svg.Render(&withTab, opts)
	if err != nil {
		t.Fatal(err)
	}
	tabSVG, err := appendix.AppendRendered(&withTab, opts, ruler, tabBoard)
	if err != nil || !bytes.Contains(tabSVG, full) {
		t.Fatalf("tabbed footnote lost the complete regular font: %v", err)
	}

	if bytes.LastIndex(rendered, []byte("</text>")) > bytes.LastIndex(rendered, []byte("<style>")) {
		t.Fatal("standalone appendix fallback must follow the footnote text for ImageIO")
	}

	// A registered font URL can contain a literal </style> inside CDATA.
	// In this case fallbacks must follow the entire original stylesheet.
	const uri = "https://example.org/a (regular)</style>.woff?a=1&b=2"
	withURL := bytes.Replace(svg, []byte("<style>"), []byte(`<style><![CDATA[@font-face{font-family:external;src:url("`+uri+`")}`), 1)
	withURL = bytes.Replace(withURL, []byte("}</style>"), []byte("}]]></style>"), 1)
	withFallback, err := appendix.AppendRendered(diagram, opts, ruler, withURL)
	if err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(bytes.NewReader(withFallback))
	var sheets []string
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if el, ok := token.(xml.StartElement); ok && el.Name.Local == "style" {
			var css string
			if err := d.DecodeElement(&css, &el); err != nil {
				t.Fatal(err)
			}
			sheets = append(sheets, css)
		}
	}
	if len(sheets) != 2 || !strings.Contains(sheets[0], `url("`+uri+`")`) || !strings.Contains(sheets[1], string(regular)) {
		t.Fatal("appendix altered the original font URL or misplaced the fallback face")
	}

	// Consumers can pass SVG with their own styles, even ones referring to
	// the fallback family by name. Both global aliases remain available.
	custom := bytes.Replace(svg, []byte("</svg></svg>"), []byte(`<style>.x {font-family:font-bold}</style><text class="x">Custom</text></svg></svg>`), 1)
	preserved, err := appendix.AppendWithError(diagram, opts, ruler, custom)
	if err != nil {
		t.Fatal(err)
	}
	fullBold := []byte(d2fonts.SourceSansPro.Font(0, d2fonts.FONT_STYLE_BOLD).GetEncodedFull())
	if !bytes.Contains(preserved, full) || !bytes.Contains(preserved, fullBold) {
		t.Fatal("custom SVG lost a full font")
	}
}

func TestAppendixUsesConfiguredPrimaryFont(t *testing.T) {
	t.Parallel()
	primary := d2fonts.SourceCodePro
	text := strings.Repeat("i", 116)
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	dims := d2graph.GetTextDimensions(nil, ruler, &d2target.MText{Text: text, FontSize: appendix.FONT_SIZE}, &primary)
	right := 3*appendix.ICON_RADIUS + dims.Width

	for _, tc := range []struct{ name, extra string }{
		{"embedded", "\nb: |md ordinary text |"},
		{"appendix-only", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, err := d2lib.Compile(t.Context(), "a: ii {tooltip: "+text+"}"+tc.extra, &d2lib.CompileOptions{
				Ruler: ruler, FontFamily: &primary, LayoutFunc: d2dagrelayout.DefaultLayout,
			})
			require.NoError(t, err)
			pad := int64(0)
			opts := &d2svg.RenderOpts{Pad: &pad}
			board, err := d2svg.Render(d, opts)
			require.NoError(t, err)
			out, err := appendix.AppendRendered(d, opts, ruler, board)
			require.NoError(t, err)
			box := appendix.FindViewboxSlice(out)
			x, err := strconv.Atoi(box[0])
			require.NoError(t, err)
			w, err := strconv.Atoi(box[2])
			require.NoError(t, err)
			t.Run("SVG", func(t *testing.T) {
				require.GreaterOrEqual(t, x+w, right, "right edge of the footnote")
				if tc.extra == "" {
					require.True(t, bytes.Contains(out, []byte(primary.Font(0, d2fonts.FONT_STYLE_REGULAR).GetEncodedFull())), "appendix must select the configured regular face")
				}
			})
			t.Run("native", func(t *testing.T) {
				scene, err := d2scenebuild.Build(t.Context(), d, d2scenebuild.Options{Pad: &pad, Appendix: true,
					LinkBudget: d2scenebuild.LinkBudget{MaxRegions: 1, MaxStringBytes: 4096}})
				require.NoError(t, err)
				require.GreaterOrEqual(t, scene.ViewBox.X+scene.ViewBox.Width, float64(right), "right edge of the footnote")
			})
		})
	}
}
