package textmeasure_test

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/lib/textmeasure"
)

func TestMarkdownSVGFlowsStyledLines(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	layout, err := textmeasure.LayoutMarkdown("Join **team** [online](https://example.com \"home\").  \nCheck *here* again.", ruler, nil, nil, 16)
	require.NoError(t, err)
	out := layout.SVG(textmeasure.MarkdownSVGOptions{FitText: true})
	type span struct {
		X      *float64 `xml:"x,attr"`
		Text   string   `xml:",chardata"`
		Class  string   `xml:"class,attr"`
		Weight string   `xml:"font-weight,attr"`
		Style  string   `xml:"style,attr"`
		Slant  string   `xml:"font-style,attr"`
	}
	var group struct {
		Lines []struct {
			X      float64 `xml:"x,attr"`
			Y      float64 `xml:"y,attr"`
			Anchor string  `xml:"text-anchor,attr"`
			Width  float64 `xml:"textLength,attr"`
			Spans  []span  `xml:"tspan"`
			Link   struct {
				Title string `xml:"title"`
				Span  span   `xml:"tspan"`
			} `xml:"a"`
		} `xml:"text"`
	}
	require.NoError(t, xml.Unmarshal([]byte(out), &group))
	require.Len(t, group.Lines, 2)
	require.Less(t, group.Lines[0].Y, group.Lines[1].Y)
	for _, line := range group.Lines {
		require.Zero(t, line.X)
		require.Empty(t, line.Anchor)
		require.Positive(t, line.Width)
		for _, span := range line.Spans {
			require.Nil(t, span.X, "each span must follow the advance of the font the viewer chose")
		}
	}
	require.Equal(t, "team", group.Lines[0].Spans[1].Text)
	require.Contains(t, group.Lines[0].Spans[1].Class, "text-bold")
	require.Equal(t, "bold", group.Lines[0].Spans[1].Weight)
	require.Contains(t, group.Lines[0].Spans[1].Style, "font-synthesis-weight:none")
	require.Equal(t, "home", group.Lines[0].Link.Title)
	require.Equal(t, "online", group.Lines[0].Link.Span.Text)
	require.Nil(t, group.Lines[0].Link.Span.X)
	require.Contains(t, group.Lines[1].Spans[1].Class, "text-italic")
	require.Equal(t, "italic", group.Lines[1].Spans[1].Slant)
	require.Contains(t, group.Lines[1].Spans[1].Style, "font-synthesis-style:none")
}

func TestMarkdownSVGFlowsComplexScriptsAtNaturalWidth(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	layout, err := textmeasure.LayoutMarkdown("عربي **مرحبا** بالعالم", ruler, nil, nil, 16)
	require.NoError(t, err)
	out := layout.SVG(textmeasure.MarkdownSVGOptions{FitText: true})
	require.Equal(t, 1, strings.Count(out, "<text "))
	require.Equal(t, 3, strings.Count(out, "<tspan "))
	require.NotContains(t, out, "textLength=")
	require.NotContains(t, out, "text-anchor=")
}

func TestMarkdownSVGItalicBoldWithPartialUnderline(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	layout, err := textmeasure.LayoutMarkdown("***bold italic***", ruler, nil, nil, 16)
	require.NoError(t, err)
	progress := 0.5
	out := layout.SVG(textmeasure.MarkdownSVGOptions{FitText: true, UnderlineProgress: &progress})
	require.NoError(t, xml.Unmarshal([]byte(out), new(any)))
	require.Equal(t, 2, strings.Count(out, `font-style="italic"`))
	require.Equal(t, 2, strings.Count(out, `font-weight="bold"`))
	require.Equal(t, 2, strings.Count(out, `;clip-path:inset(`))
	require.Contains(t, out, `text-decoration="underline"`)
}
