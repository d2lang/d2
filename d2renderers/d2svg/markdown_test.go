package d2svg

import (
	"encoding/xml"
	"testing"

	"github.com/stretchr/testify/require"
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
