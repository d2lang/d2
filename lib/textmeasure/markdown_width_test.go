package textmeasure_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestMarkdownWidthFencedCode(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	const source = "```go\na\tb 👩‍💻0123456789\n\nend\n```"
	const width = 74
	layout, err := textmeasure.LayoutMarkdownWithWidth(source, ruler, nil, nil, 16, width)
	require.NoError(t, err)
	panel := layout.Primitives[0]
	require.Equal(t, float64(width), panel.Width)
	require.LessOrEqual(t, panel.Height, float64(layout.Height))

	lines := layout.Primitives[1:]
	require.Greater(t, len(lines), 2)
	font := d2fonts.SourceCodePro.Font(16, d2fonts.FONT_STYLE_REGULAR)
	var text strings.Builder
	for _, line := range lines {
		require.Equal(t, "go", line.CodeLanguage)
		advance, ok := ruler.MarkdownAdvance(font, line.Text)
		require.True(t, ok)
		require.LessOrEqual(t, advance*textmeasure.FontSize_pre_code_em+2*line.X, panel.Width)
		text.WriteString(line.Text)
	}
	require.Equal(t, "a   b 👩‍💻0123456789end", text.String())
	require.Contains(t, lines[1].Text, "👩‍💻")
	last := lines[len(lines)-1]
	require.Equal(t, "end", last.Text)
	lineHeight := textmeasure.LineHeight_pre * last.FontSize
	require.InDelta(t, 2*lineHeight, last.Y-lines[len(lines)-2].Y, 0.001)
	require.InDelta(t, 2*textmeasure.Padding_pre+float64(len(lines)+1)*lineHeight, panel.Height, 0.001)
}

func TestMarkdownWidthKeepsAllLines(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	for _, tc := range []struct {
		name, md, visible string
		width             int
	}{
		{"hard break", "start **the first line**  \nnext [line](https://example.org)", "startthefirstlinenextline", 90},
		{"quote and list", "> A **long** quotation with several words\n\n- another long line", "Alongquotationwithseveralwordsanotherlongline", 105},
		{"narrow quote", "> Keep the quote visible", "Keepthequotevisible", 32},
		{"narrow list", "- Keep each item visible", "Keepeachitemvisible", 32},
		{"table", "| Field | Description |\n| --- | --- |\n| DB | UninterruptedLongServerName |", "FieldDescriptionDBUninterruptedLongServerName", 150},
		{"identifier", strings.Repeat("abc123", 900), strings.Repeat("abc123", 900), 120},
		{"grapheme", strings.Repeat("e\u0301", 10), strings.Repeat("e\u0301", 10), 24},
		{"soft hyphen at edge", "abcdefgh\u00adjklmnop", "abcdefghjklmnop", 63},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout, err := textmeasure.LayoutMarkdownWithWidth(tc.md, ruler, nil, nil, 16, tc.width)
			require.NoError(t, err)
			require.Equal(t, tc.width, layout.Width)
			require.Greater(t, layout.Height, 24)
			var visible strings.Builder
			for _, p := range layout.Primitives {
				require.LessOrEqual(t, p.X+p.Width, float64(tc.width)+0.001, p.Text)
				if p.Kind == textmeasure.MarkdownTextPrimitive {
					require.LessOrEqual(t, p.Y+p.FontSize/4, float64(layout.Height), p.Text)
					require.False(t, strings.HasPrefix(p.Text, "\u0301"))
					visible.WriteString(strings.ReplaceAll(p.Text, " ", ""))
				} else {
					require.LessOrEqual(t, p.Y+p.Height, float64(layout.Height))
				}
			}
			require.Equal(t, tc.visible, visible.String())
		})
	}
}

func TestMarkdownWidthListMarkers(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	for _, tc := range []struct {
		marker string
		width  int
		above  bool
	}{
		{"12345.", 90, false},
		{"12.", 32, true},
		{"123456789.", 40, true},
		{"-", 16, true},
	} {
		layout, err := textmeasure.LayoutMarkdownWithWidth(tc.marker+" Wrap these words in a list", ruler, nil, nil, 16, tc.width)
		require.NoError(t, err)
		marker, first := layout.Primitives[0], layout.Primitives[1]
		require.GreaterOrEqual(t, marker.X, 0.0)
		require.LessOrEqual(t, marker.X+marker.Width, float64(tc.width))
		if tc.above {
			require.GreaterOrEqual(t, first.Y-marker.Y, 16.0)
		} else {
			require.Equal(t, first.Y, marker.Y)
			require.Less(t, marker.X+marker.Width, first.X)
		}
		last := layout.Primitives[len(layout.Primitives)-1]
		require.LessOrEqual(t, last.Y+last.FontSize/4, float64(layout.Height))
	}
}

func TestMarkdownWidthNaturalAndStrike(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	const plain = "multiple words on more than one line"
	const md = "~~" + plain + "~~"
	natural, err := textmeasure.LayoutMarkdown(md, ruler, nil, nil, 16)
	require.NoError(t, err)
	for _, w := range []int{0, natural.Width, natural.Width + 20} {
		wide, err := textmeasure.LayoutMarkdownWithWidth(md, ruler, nil, nil, 16, w)
		require.NoError(t, err)
		require.Equal(t, natural, wide)
	}
	narrow, err := textmeasure.LayoutMarkdownWithWidth(md, ruler, nil, nil, 16, 100)
	require.NoError(t, err)
	require.Greater(t, narrow.Height, natural.Height)
	frame, err := textmeasure.LayoutMarkdownStrikeFrameWithWidth(plain, md, .5, ruler, nil, nil, 16, 100)
	require.NoError(t, err)
	require.Equal(t, narrow.Width, frame.Width)
	require.Equal(t, narrow.Height, frame.Height)
	require.Equal(t, narrow.Corpus, frame.Corpus)
}

func TestMarkdownWidthFallbackLine(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	// The historical estimate for an em dash can leave the last word
	// below the viewport even though that estimate fits the limit.
	for _, width := range []int{88, 89, 90, 155} {
		l, err := textmeasure.LayoutMarkdownWithWidth("p99 — 900 ms", ruler, nil, nil, 16, width)
		require.NoError(t, err)
		require.LessOrEqual(t, l.Width, width)
		require.Contains(t, l.Corpus, "ms")
		for _, p := range l.Primitives {
			require.LessOrEqual(t, p.Y+p.FontSize/4, float64(l.Height))
		}
	}
}

func BenchmarkMarkdownUnbrokenWord(b *testing.B) {
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		b.Fatal(err)
	}
	for _, size := range []int{1024, 4096, 16384} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			source := strings.Repeat("a", size)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := textmeasure.LayoutMarkdownWithWidth(source, ruler, nil, nil, 16, 128); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
