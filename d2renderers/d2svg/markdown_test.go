package d2svg

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2target"
)

func TestMarkdownViewportWithFallbackFonts(t *testing.T) {
	t.Parallel()
	const first = "Hosts worker nodes for"
	const last = "other clusters as virtual machines."
	for _, tc := range []struct {
		name, markdown string
		narrowBy       int
		wantOverflow   string
		wantLines      []string
	}{
		{"single line", first + " " + last + "\n<br/>", 0, "visible", []string{first + " " + last}},
		{"hard break", first + "  \n" + last + "\n<br/>", 0, "visible", []string{first, last}},
		{"narrow viewport", first + " " + last, 1, "hidden", nil},
		{"enlarged viewport", first + " " + last, -20, "hidden", nil},
		{"overhanging list marker", "123456789. ok", 0, "hidden", nil},
		{"overflowing heading code", "# `mono heading`", 0, "hidden", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMarkdownRenderer(nil, nil, nil)
			layout, err := r.layout(tc.markdown, "", 16, nil)
			require.NoError(t, err)
			out := r.render(layout, 0, 0, layout.Width-tc.narrowBy, layout.Height, "", "", false, false, nil)
			var viewport struct {
				Overflow string `xml:"overflow,attr"`
				Texts    []struct {
					Text   string  `xml:",chardata"`
					Length float64 `xml:"textLength,attr"`
					X      float64 `xml:"x,attr"`
					Anchor string  `xml:"text-anchor,attr"`
					Adjust string  `xml:"lengthAdjust,attr"`
				} `xml:"g>text"`
			}
			require.NoError(t, xml.Unmarshal([]byte(out), &viewport))
			require.Equal(t, tc.wantOverflow, viewport.Overflow)
			if tc.wantLines != nil {
				require.Len(t, viewport.Texts, len(tc.wantLines))
				for i, line := range viewport.Texts {
					require.Equal(t, tc.wantLines[i], line.Text)
					require.InDelta(t, layout.Primitives[i].Width, line.Length, 0.001)
					require.Equal(t, "spacingAndGlyphs", line.Adjust)
					if len(tc.wantLines) == 1 {
						require.Equal(t, "middle", line.Anchor)
						require.InDelta(t, line.Length/2, line.X, 0.001)
					} else {
						require.Empty(t, line.Anchor)
						require.Zero(t, line.X)
					}
				}
			}
		})
	}
}

func TestMarkdownFallbackFontPreservesShaping(t *testing.T) {
	t.Parallel()
	const label = "السَّلَامُ عَلَيْكُمْ"
	r := newMarkdownRenderer(nil, nil, nil)
	layout, err := r.layout(label, "", 16, nil)
	require.NoError(t, err)
	out := r.render(layout, 0, 0, layout.Width, layout.Height, "", "", false, false, nil)
	require.Contains(t, out, label)
	require.Contains(t, out, `overflow="visible"`)
	require.NotContains(t, out, "textLength=")
	require.NotContains(t, out, "text-anchor=")
}

func TestMarkdownStaticStrikeUsesViewerTextMetrics(t *testing.T) {
	t.Parallel()
	const md = "Hosts worker nodes for ~~other~~ clusters."
	r := newMarkdownRenderer(nil, nil, nil)
	render := func(source string, trans *d2target.MarkdownStrikeTransition) string {
		t.Helper()
		l, err := r.layout(source, "", 16, trans)
		require.NoError(t, err)
		return r.render(l, 0, 0, l.Width, l.Height, "", "", false, false, nil)
	}
	out := render(md, nil)
	require.Contains(t, out, `overflow="visible"`)
	require.Contains(t, out, `text-decoration="line-through">other</tspan>`)
	require.NotContains(t, out, "<rect ")

	// The measured rule must stay intact throughout a strike animation,
	// including the displayed endpoint. A strike enclosing a differently
	// colored link also needs one rule in the enclosing text's color.
	for _, out := range []string{
		render(md, &d2target.MarkdownStrikeTransition{From: "Hosts worker nodes for other clusters.", Progress: .5}),
		render(md, &d2target.MarkdownStrikeTransition{From: "Hosts worker nodes for other clusters.", Progress: 1}),
		render("A ~~word [link](https://example.com)~~", nil),
	} {
		require.Contains(t, out, `overflow="hidden"`)
		require.Contains(t, out, "<rect ")
		require.NotContains(t, out, `text-decoration="line-through"`)
	}
}

func TestMarkdownFlowPreservesCustomStylesheetSelectors(t *testing.T) {
	original := BaseStylesheet
	t.Cleanup(func() { BaseStylesheet = original })
	BaseStylesheet += "text.md-text[x] { fill: red }"
	r := newMarkdownRenderer(nil, nil, nil)
	for _, tc := range []struct{ source, overflow string }{
		{"hello **wide** world", "visible"},
		{"hello ~~wide~~ world", "hidden"},
	} {
		l, err := r.layout(tc.source, "", 16, nil)
		require.NoError(t, err)
		out := r.render(l, 0, 0, l.Width, l.Height, "", "", false, false, nil)
		require.Contains(t, out, `overflow="`+tc.overflow+`"`)
		require.Equal(t, 3, strings.Count(out, "<text x="))
		require.NotContains(t, out, "<tspan")
	}
}
