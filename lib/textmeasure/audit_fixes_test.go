package textmeasure_test

import (
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestMeasureCarriageReturn(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	font := d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD)

	// Bare '\r' renders as inline whitespace in SVG/raster, not a cursor reset.
	wCR, hCR := ruler.Measure(font, "eighty\reight")
	wSp, hSp := ruler.Measure(font, "eighty eight")
	assert.Equal(t, wSp, wCR)
	assert.Equal(t, hSp, hCR)

	// CRLF pairs break lines without adding trailing width.
	wCRLF, hCRLF := ruler.Measure(font, "seventy\r\nseven")
	wLF, hLF := ruler.Measure(font, "seventy\nseven")
	assert.Equal(t, wLF, wCRLF)
	assert.Equal(t, hLF, hCRLF)
}

func TestMeasureTabStopsAndCodeTabs(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	mono := d2fonts.SourceCodePro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_REGULAR)

	// True 4-column tab stops in MeasurePrecise: col 1..3 advance to col 4,
	// col 4..7 advance to col 8 (adding a 5th char must not shrink), and col 8 advances to col 12.
	w1, _ := ruler.MeasurePrecise(mono, "a\t12345")
	w3, _ := ruler.MeasurePrecise(mono, "abc\t12345")
	w4, _ := ruler.MeasurePrecise(mono, "abcd\tfoo")
	w5, _ := ruler.MeasurePrecise(mono, "abcde\tfoo")
	w8, _ := ruler.MeasurePrecise(mono, "abcdefgh\tfoo")
	assert.InDelta(t, w1, w3, 1.0)
	assert.InDelta(t, w4, w5, 1.0)
	assert.Greater(t, w8, w5)

	// Size 0 must never produce NaN / MinInt64 on tabs.
	zeroFont := d2fonts.SourceCodePro.Font(0, d2fonts.FONT_STYLE_REGULAR)
	zw, zh := ruler.Measure(zeroFont, "a\tb")
	assert.GreaterOrEqual(t, zw, 0)
	assert.GreaterOrEqual(t, zh, 0)
	assert.NotEqual(t, math.MinInt64, zw)

	// MeasureMono matches code block SVG & raster renderers, which expand every
	// '\t' to TAB_SIZE literal spaces regardless of column.
	for _, sample := range []string{"a\t12345", "abc\tfoo", "abcd\tfoo", "abcde\tfoo", "a\t\tb"} {
		gotW, gotH := ruler.MeasureMono(mono, sample)
		wantW, wantH := ruler.MeasureMono(mono, strings.ReplaceAll(sample, "\t", "    "))
		assert.Equal(t, wantW, gotW, sample)
		assert.Equal(t, wantH, gotH, sample)
	}
}

func TestMeasureLeadingAndTrailingBlankLines(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	font := d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD)

	_, h2 := ruler.Measure(font, "foo\nbar")
	_, h3 := ruler.Measure(font, "a\nfoo\nbar")
	_, h4 := ruler.Measure(font, "a\nb\nc\nfoo")

	_, hLead := ruler.Measure(font, "\nfoo\nbar")
	_, hTrail := ruler.Measure(font, "foo\nbar\n")
	_, hTrailSpaces := ruler.Measure(font, "foo\n   ")
	_, hLead3 := ruler.Measure(font, "\n\n\nfoo")
	_, hOnlyBlanks := ruler.Measure(font, "\n\n")

	assert.Equal(t, h3, hLead)
	assert.Equal(t, h3, hTrail)
	assert.Equal(t, h2, hTrailSpaces)
	assert.Equal(t, h4, hLead3)
	assert.Equal(t, h3, hOnlyBlanks)
}

func TestMeasureNonBreakingSpaces(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	font := d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD)

	wOnly, hOnly := ruler.Measure(font, "\u00a0\u00a0\u00a0\u00a0\u00a0")
	assert.Greater(t, wOnly, 0)
	assert.Greater(t, hOnly, 0)

	wPlain, _ := ruler.Measure(font, "a")
	wLead, _ := ruler.Measure(font, "\u00a0\u00a0\u00a0\u00a0\u00a0a")
	wTrail, _ := ruler.Measure(font, "a\u00a0\u00a0\u00a0\u00a0\u00a0")
	wAnchoredSpaces, hAnchoredSpaces := ruler.Measure(font, "\u00a0   \u00a0")
	wTwoNBSP, _ := ruler.Measure(font, "\u00a0\u00a0")
	assert.Greater(t, wLead, wPlain)
	assert.Greater(t, wTrail, wPlain)
	assert.Greater(t, wAnchoredSpaces, wTwoNBSP)
	assert.Greater(t, hAnchoredSpaces, 0)
}

func TestMeasureTruncatedUTF8DoesNotLeakAcrossCalls(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	font := d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD)

	wantW, wantH := ruler.Measure(font, "a")

	// Measure replaces invalid/truncated UTF-8 with U+FFFD (matching SVG) and
	// must not leak trailing incomplete bytes into subsequent calls.
	badW, badH := ruler.Measure(font, "\xc3")
	assert.Greater(t, badW, 0)
	assert.Greater(t, badH, 0)

	gotW, gotH := ruler.Measure(font, "a")
	assert.Equal(t, wantW, gotW)
	assert.Equal(t, wantH, gotH)

	// MeasurePrecise must also reset its internal buffer on every call.
	wantPW, wantPH := ruler.MeasurePrecise(font, "a")
	_, _ = ruler.MeasurePrecise(font, "A\xc3")
	gotPW, gotPH := ruler.MeasurePrecise(font, "a")
	assert.Equal(t, wantPW, gotPW)
	assert.Equal(t, wantPH, gotPH)
}

func TestMeasureUnloadedFontDoesNotPanic(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	assert.NotPanics(t, func() {
		w, h := ruler.Measure(d2fonts.Font{}, "hello")
		assert.GreaterOrEqual(t, w, 0)
		assert.GreaterOrEqual(t, h, 0)

		unknown := d2fonts.Font{Family: d2fonts.FontFamily("NonExistentFamily"), Style: d2fonts.FONT_STYLE_REGULAR, Size: 16}
		uw, uh := ruler.Measure(unknown, "hello")
		assert.Greater(t, uw, 0)
		assert.Greater(t, uh, 0)
	})
}

func TestMeasureScaleUnicodeNonZeroOrigin(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	font := d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD)

	w0, h0 := ruler.Measure(font, "中文測試")
	mw0, mh0 := ruler.MeasureMono(font, "  abc  ")
	ruler.Orig = geo.NewPoint(120, -40)
	w1, h1 := ruler.Measure(font, "中文測試")
	mw1, mh1 := ruler.MeasureMono(font, "  abc  ")
	assert.Equal(t, w0, w1)
	assert.Equal(t, h0, h1)
	assert.Equal(t, mw0, mw1)
	assert.Equal(t, mh0, mh1)
}

func TestMeasureMarkdownNestedTablesLinearTime(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	// 30-level nested HTML table previously triggered 16^30 calls in
	// measureMarkdownNode and 2^30 calls in paintTable.
	const depth = 30
	var b strings.Builder
	for range depth {
		b.WriteString("<table><tbody><tr><td>")
	}
	b.WriteString("cell")
	for range depth {
		b.WriteString("</td></tr></tbody></table>")
	}

	start := time.Now()
	w, h, err := textmeasure.MeasureMarkdown(b.String(), ruler, nil, nil, 16)
	require.NoError(t, err)
	assert.Greater(t, w, 0)
	assert.Greater(t, h, 0)
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestMeasureMarkdownPreAndParagraphCarriageReturn(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	layoutPreCR, err := textmeasure.LayoutMarkdown("<pre>eighty&#13;eight</pre>", ruler, nil, nil, 16)
	require.NoError(t, err)
	layoutPreSp, err := textmeasure.LayoutMarkdown("<pre>eighty eight</pre>", ruler, nil, nil, 16)
	require.NoError(t, err)
	assert.Equal(t, layoutPreSp.Width, layoutPreCR.Width)
	var preTexts []string
	for _, p := range layoutPreCR.Primitives {
		if p.Kind == textmeasure.MarkdownTextPrimitive {
			assert.False(t, strings.ContainsRune(p.Text, '\r'), "paintPre leaked raw CR: %q", p.Text)
			preTexts = append(preTexts, p.Text)
		}
	}
	assert.Contains(t, preTexts, "eighty eight")

	// Non-code paragraphs must also normalize bare '\r' in legacy outer-box measurement.
	wParaCR, _, err := textmeasure.MeasureMarkdown("<p>eighty&#13;eight</p>", ruler, nil, nil, 16)
	require.NoError(t, err)
	wParaSp, _, err := textmeasure.MeasureMarkdown("<p>eighty eight</p>", ruler, nil, nil, 16)
	require.NoError(t, err)
	assert.Equal(t, wParaSp, wParaCR)
}

func TestMeasureMarkdownBlockquoteTrailingComment(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	_, hPlain, err := textmeasure.MeasureMarkdown("<blockquote><p>hello</p></blockquote>", ruler, nil, nil, 16)
	require.NoError(t, err)
	_, hEmptyComment, err := textmeasure.MeasureMarkdown("<blockquote><p>hello</p><!-- -->\n</blockquote>", ruler, nil, nil, 16)
	require.NoError(t, err)
	_, hTextComment, err := textmeasure.MeasureMarkdown("<blockquote><p>hello</p><!-- trailing note -->\n</blockquote>", ruler, nil, nil, 16)
	require.NoError(t, err)
	assert.Equal(t, hPlain, hEmptyComment)
	assert.Equal(t, hPlain, hTextComment)
}

func TestMeasureMarkdownInlineTrailingBR(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	for _, md := range []string{"**a<br>**b", "<strong>a<br> </strong>b"} {
		layout, err := textmeasure.LayoutMarkdown(md, ruler, nil, nil, 16)
		require.NoError(t, err)
		// Two rendered lines at 16px * 1.5 = 24px each require at least 48px height so
		// "b" is not clipped off the bottom.
		assert.GreaterOrEqual(t, layout.Height, 48, md)
	}

	// Heading with inline trailing <br> must not double-count lineHeight in paintBlock.
	h1Inline, err := textmeasure.LayoutMarkdown("# **a<br>**b", ruler, nil, nil, 16)
	require.NoError(t, err)
	h1Plain, err := textmeasure.LayoutMarkdown("# a<br>b", ruler, nil, nil, 16)
	require.NoError(t, err)
	assert.Equal(t, h1Plain.Height, h1Inline.Height)
	var borderY float64
	for _, p := range h1Inline.Primitives {
		if p.Kind == textmeasure.MarkdownRectPrimitive && p.FillRole == textmeasure.MarkdownColorBorderMuted {
			borderY = p.Y
		}
	}
	// 2 lines at 32px * 1.25 = 80px + 0.3*32px padding = ~90px (must not jump to ~130px).
	assert.InDelta(t, 90, borderY, 4)
}

func TestLayoutMarkdownSoftHyphensDoNotLeakOrEmitEmptyPrimitives(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	for _, tc := range []struct {
		md   string
		want string
	}{
		{"# `long\u00ad\u00adlonglonglonglong`", "long-longlonglonglong"},
		{"# `long \u00adlonglonglonglong`", "long -longlonglonglong"},
		// Space after \u00ad wraps the line (consuming the break space) without leaking \u00ad.
		{"# `long\u00ad longlonglonglong`", "longlonglonglonglong"},
		{"# `long\u00ad!longlonglonglong`", "long!longlonglonglong"},
	} {
		layout, err := textmeasure.LayoutMarkdown(tc.md, ruler, nil, nil, 16)
		require.NoError(t, err)
		var rendered strings.Builder
		for _, p := range layout.Primitives {
			if p.Kind == textmeasure.MarkdownTextPrimitive {
				assert.NotEmpty(t, p.Text, "emitted empty MarkdownTextPrimitive for %q", tc.md)
				assert.False(t, strings.Contains(p.Text, "\u00ad"), "soft-hyphen atom leaked raw token text: %q", p.Text)
				rendered.WriteString(p.Text)
			}
		}
		assert.Equal(t, tc.want, rendered.String(), tc.md)
	}
}

func TestLayoutMarkdownSkinToneEmojiAdvance(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	// U+270C (VICTORY HAND) with skin-tone modifier U+1F3FD is a color emoji
	// cluster and must receive the 1.25em color-emoji advance rather than 1em.
	layout, err := textmeasure.LayoutMarkdown("\u270c\U0001f3fd", ruler, nil, nil, 16)
	require.NoError(t, err)
	var width float64
	for _, p := range layout.Primitives {
		if p.Kind == textmeasure.MarkdownTextPrimitive {
			width += p.Width
		}
	}
	assert.GreaterOrEqual(t, width, 16*1.25)
}

func TestNewRulerConcurrentWithFontRegistration(t *testing.T) {
	// Intentionally not t.Parallel() because AddFontFamily/RemoveFontFamily
	// mutate process-global custom font registrations.
	regular, ok := d2fonts.LookupFace(d2fonts.SourceSansPro.Font(0, d2fonts.FONT_STYLE_REGULAR))
	require.True(t, ok)

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				fam, err := d2fonts.AddFontFamily("ConcurrentRaceTestFont", regular, nil, nil, nil)
				if err == nil && fam != nil {
					d2fonts.RemoveFontFamily(*fam)
				}
			}
		}
	}()

	for range 10 {
		r, err := textmeasure.NewRuler()
		require.NoError(t, err)
		require.NotNil(t, r)
	}
	close(stop)
	wg.Wait()
}

func TestMeasureMarkdownBreaksAcrossInlineElements(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	for _, tc := range []struct {
		name, markdown string
		lines          int
	}{
		{"Markdown hard breaks", "**first  \nsecond** *third  \nfourth*", 3},
		{"nested emphasis and link", "<strong><em>first<br>second</em></strong> <a href='/'>third<br>fourth</a>", 3},
		{"trailing break", "<strong>first<br>second</strong> <em>third<br>fourth<br></em>", 3},
		{"consecutive breaks", "<strong>first<br><br>second</strong> <em>third<br>fourth</em>", 4},
		{"whitespace before initial break", "<p>  <br/>fourth</p>", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout, err := textmeasure.LayoutMarkdown(tc.markdown, ruler, nil, nil, 16)
			require.NoError(t, err)
			require.Equal(t, tc.lines*24, layout.Height)
			last := layout.Primitives[len(layout.Primitives)-1]
			require.Equal(t, "fourth", last.Text)
			require.Less(t, last.Y, float64(layout.Height))
		})
	}
}

func TestMeasureMarkdownSpacesAcrossInlineBoundaries(t *testing.T) {
	t.Parallel()
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	for _, md := range []string{
		"First[ last word](/)",
		"[first word ](/)last",
		"<strong>first<em> </em></strong><em>last</em>",
		"a[ ](/)b",
		"a<a href='/'>\t</a>b",
	} {
		layout, err := textmeasure.LayoutMarkdown(md, ruler, nil, nil, 16)
		require.NoError(t, err)
		require.Equal(t, 24, layout.Height, md)
		for _, p := range layout.Primitives {
			if p.Kind == textmeasure.MarkdownTextPrimitive {
				require.Equal(t, layout.Primitives[0].Y, p.Y, md)
				require.LessOrEqual(t, p.X+p.Width, float64(layout.Width), md)
			}
		}
	}

	// Only the first of the two adjacent whitespace runs contributes width.
	w1, _, err := textmeasure.MeasureMarkdown("[first ](/)   next", ruler, nil, nil, 16)
	require.NoError(t, err)
	w2, _, err := textmeasure.MeasureMarkdown("[first](/) next", ruler, nil, nil, 16)
	require.NoError(t, err)
	require.Equal(t, w2, w1)
}
