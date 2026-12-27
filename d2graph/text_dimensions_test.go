package d2graph_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestMarkdownWidthPremeasured(t *testing.T) {
	const md = "The same **Markdown** text appears in three different widths."
	g, _, err := d2compiler.Compile("", strings.NewReader(
		"a: |md "+md+" | {width: 100}\nb: |md "+md+" | {width: 200}\nc: |md "+md+" |"), nil)
	require.NoError(t, err)
	texts := g.Texts()
	require.Len(t, texts, 1)
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	w, h, err := textmeasure.MeasureMarkdown(md, ruler, nil, nil, texts[0].FontSize)
	require.NoError(t, err)
	texts[0].Dimensions.Width, texts[0].Dimensions.Height = w, h
	natural := texts[0].Dimensions
	for _, r := range []*textmeasure.Ruler{nil, ruler} {
		require.NoError(t, g.SetDimensions(texts, r, nil, nil))
		a, b, c := g.Objects[0], g.Objects[1], g.Objects[2]
		require.Equal(t, 100, a.LabelDimensions.Width)
		require.Equal(t, 200, b.LabelDimensions.Width)
		require.Greater(t, a.LabelDimensions.Height, b.LabelDimensions.Height)
		require.Greater(t, b.LabelDimensions.Height, h)
		require.Equal(t, natural, c.LabelDimensions)
		require.Equal(t, natural, texts[0].Dimensions)
	}
}

func TestStyleFontDefaultAndMonoMeasurementParity(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	// 1. style.font: default must preserve the diagram's fontFamily (e.g. HandDrawn in sketch mode),
	// including when overriding a Theme.SpecialRules.Mono theme.
	gDefault, _, err := d2compiler.Compile("", strings.NewReader(`
a: "Hello World Service"
b: "Hello World Service" { style.font: default }
`), nil)
	require.NoError(t, err)
	handDrawn := d2fonts.HandDrawn
	require.NoError(t, gDefault.SetDimensions(nil, ruler, &handDrawn, nil))
	a, ok := gDefault.Root.HasChild([]string{"a"})
	require.True(t, ok)
	b, ok := gDefault.Root.HasChild([]string{"b"})
	require.True(t, ok)
	assert.Equal(t, a.LabelDimensions.Width, b.LabelDimensions.Width, "style.font: default must measure with diagram FontFamily")

	gMonoTheme, _, err := d2compiler.Compile("", strings.NewReader(`
m: "Hello World Service"
d: "Hello World Service" { style.font: default }
`), nil)
	require.NoError(t, err)
	gMonoTheme.Theme = &d2themescatalog.Terminal
	customMono := d2fonts.HandDrawn
	require.NoError(t, gMonoTheme.SetDimensions(nil, ruler, nil, &customMono))
	mNode, _ := gMonoTheme.Root.HasChild([]string{"m"})
	dNode, _ := gMonoTheme.Root.HasChild([]string{"d"})
	// Terminal also sets SpecialRules.CapsLock, so labels are uppercased before measurement.
	wantMonoThemeW, _ := ruler.Measure(customMono.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD), "HELLO WORLD SERVICE")
	wantDefaultThemeW, _ := ruler.Measure(d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD), "HELLO WORLD SERVICE")
	assert.Equal(t, wantMonoThemeW, mNode.LabelDimensions.Width, "Mono theme must honor custom monoFontFamily")
	assert.Equal(t, wantDefaultThemeW, dNode.LabelDimensions.Width, "style.font: default must override Mono theme")

	// 2. Custom monoFontFamily must be honored by shape: code, shape: class, style.font: mono,
	// code edge labels, and arrowhead labels.
	gMono, _, err := d2compiler.Compile("", strings.NewReader(`
code_node: |go
fmt.Println("hello")
|
mono_node: "Hello World Service" { style.font: mono }
cls: "MyServiceClass" {
  shape: class
  field: string
}
code_node -> mono_node: "Edge Label" {
  style.font: mono
  source-arrowhead: "1..*" { style.font: mono }
}
mono_node -> cls: |go
x := 42
|
`), nil)
	require.NoError(t, err)
	require.NoError(t, gMono.SetDimensions(nil, ruler, nil, &customMono))

	monoNode, ok := gMono.Root.HasChild([]string{"mono_node"})
	require.True(t, ok)
	wantMonoW, _ := ruler.Measure(customMono.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_BOLD), "Hello World Service")
	assert.Equal(t, wantMonoW, monoNode.LabelDimensions.Width)

	codeNode, ok := gMono.Root.HasChild([]string{"code_node"})
	require.True(t, ok)
	wantCodeW, _ := ruler.MeasureMono(customMono.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_REGULAR), `fmt.Println("hello")`)
	assert.Equal(t, wantCodeW, codeNode.LabelDimensions.Width)

	clsNode, ok := gMono.Root.HasChild([]string{"cls"})
	require.True(t, ok)
	wantClsHeaderW, _ := ruler.Measure(customMono.Font(clsNode.Text().FontSize, d2fonts.FONT_STYLE_REGULAR), "MyServiceClass")
	assert.Equal(t, wantClsHeaderW, clsNode.LabelDimensions.Width)

	require.Len(t, gMono.Edges, 2)
	wantEdgeMonoW, _ := ruler.Measure(customMono.Font(gMono.Edges[0].Text().FontSize, d2fonts.FONT_STYLE_REGULAR), "Edge Label")
	assert.Equal(t, wantEdgeMonoW, gMono.Edges[0].LabelDimensions.Width)
	// Compare arrowhead measurement directly against a SourceCodePro baseline (different width from HandDrawn).
	gMonoDefaultArrow, _, err := d2compiler.Compile("", strings.NewReader(`
code_node -> mono_node: "Edge Label" {
  source-arrowhead: "1..*" { style.font: mono }
}
`), nil)
	require.NoError(t, err)
	require.NoError(t, gMonoDefaultArrow.SetDimensions(nil, ruler, nil, nil))
	wantArrowW, _ := ruler.Measure(customMono.Font(gMono.Edges[0].ArrowheadText(gMono.Edges[0].SrcArrowhead).FontSize, d2fonts.FONT_STYLE_REGULAR), "1..*")
	defaultArrowW, _ := ruler.Measure(d2fonts.SourceCodePro.Font(gMono.Edges[0].ArrowheadText(gMono.Edges[0].SrcArrowhead).FontSize, d2fonts.FONT_STYLE_REGULAR), "1..*")
	assert.Equal(t, wantArrowW-defaultArrowW, gMono.Edges[0].SrcArrowhead.LabelDimensions.Width-gMonoDefaultArrow.Edges[0].SrcArrowhead.LabelDimensions.Width)
	wantEdgeCodeW, _ := ruler.MeasureMono(customMono.Font(gMono.Edges[1].Text().FontSize, d2fonts.FONT_STYLE_REGULAR), "x := 42")
	assert.Equal(t, wantEdgeCodeW, gMono.Edges[1].LabelDimensions.Width)

	// 3. style.bold: false on a leaf shape must be respected during measurement (and match regular width).
	gBold, _, err := d2compiler.Compile("", strings.NewReader(`
leaf: "Hello World Service" {
  style.bold: false
}
`), nil)
	require.NoError(t, err)
	require.NoError(t, gBold.SetDimensions(nil, ruler, nil, nil))
	leaf, ok := gBold.Root.HasChild([]string{"leaf"})
	require.True(t, ok)
	assert.False(t, leaf.Text().IsBold)
	wantRegularW, _ := ruler.Measure(d2fonts.SourceSansPro.Font(d2fonts.FONT_SIZE_M, d2fonts.FONT_STYLE_REGULAR), "Hello World Service")
	assert.Equal(t, wantRegularW, leaf.LabelDimensions.Width)

	// 4. Trailing space-only or bare-CR lines in a code block must not double-count a full extra line.
	gCodeSpace, _, err := d2compiler.Compile("", strings.NewReader("c: |text\nfoo\n \n|\n"), nil)
	require.NoError(t, err)
	gCodeCR, _, err := d2compiler.Compile("", strings.NewReader("c: |text\nfoo\n\r\n|\n"), nil)
	require.NoError(t, err)
	gCodeInked, _, err := d2compiler.Compile("", strings.NewReader("c: |text\nfoo\nbar\n|\n"), nil)
	require.NoError(t, err)
	require.NoError(t, gCodeSpace.SetDimensions(nil, ruler, nil, nil))
	require.NoError(t, gCodeCR.SetDimensions(nil, ruler, nil, nil))
	require.NoError(t, gCodeInked.SetDimensions(nil, ruler, nil, nil))
	cs, _ := gCodeSpace.Root.HasChild([]string{"c"})
	ccr, _ := gCodeCR.Root.HasChild([]string{"c"})
	ci, _ := gCodeInked.Root.HasChild([]string{"c"})
	assert.LessOrEqual(t, cs.LabelDimensions.Height, ci.LabelDimensions.Height)
	assert.Greater(t, cs.LabelDimensions.Height, 25)
	// "foo\n\r" (bare CR on line 2, no trailing LF) normalizes to "foo\n " and must match 2-line height, not 3-line height.
	gRawBareCR, _, err := d2compiler.Compile("", strings.NewReader("c: |text\nfoo\n|\n"), nil)
	require.NoError(t, err)
	cRaw, _ := gRawBareCR.Root.HasChild([]string{"c"})
	cRaw.Label.Value = "foo\n\r"
	require.NoError(t, gRawBareCR.SetDimensions(nil, ruler, nil, nil))
	assert.Equal(t, cs.LabelDimensions.Height, cRaw.LabelDimensions.Height)
	assert.Greater(t, ccr.LabelDimensions.Height, 0)
}

func TestCodeLabelFitsOtherShapes(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	const code = "c: |go\n  x := 1\n  y := 2\n  z := 3\n| {style.font-size: 16}\n"
	var block *d2graph.Object
	for _, source := range []string{
		code,
		code + "c.shape: rectangle",
		code + "c.shape: cylinder",
		code + "c.shape: rectangle; c.width: 20",
		"layout: sequence\n" + code,
		"layout: sequence\na." + code + "a.c.shape: rectangle",
		"layout: sequence {numbered: false}\n" + code + "c -> d",
	} {
		g, _, err := d2compiler.Compile("", strings.NewReader(source), nil)
		require.NoError(t, err)
		require.NoError(t, g.SetDimensions(nil, ruler, nil, nil))
		for _, c := range g.Objects {
			if c.Language == "" {
				continue
			}
			if block == nil {
				// A code shape is exactly as large as the block it paints.
				block = c
			}
			inner := c.ToShape().GetInnerBox()
			assert.GreaterOrEqual(t, inner.Height, block.Height, source)
			assert.GreaterOrEqual(t, inner.Width, block.Width, source)
		}
	}
}

func TestSequenceNotesAreSizedAsPages(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	g, _, err := d2compiler.Compile("", strings.NewReader(`s: {
  layout: sequence
  a -> b
  a.note: Retry later {shape: page}
  b.page: Retry later {shape: page}
  idle: Retry later
}
plain: Retry later
grid: {layout: grid {rows: 1}; box: Retry later}
key: {near: top-center; box: Retry later}
`), nil)
	require.NoError(t, err)
	require.NoError(t, g.SetDimensions(nil, ruler, nil, nil))
	size := func(id ...string) [2]float64 {
		o, ok := g.Root.HasChild(id)
		require.True(t, ok)
		return [2]float64{o.Width, o.Height}
	}
	assert.Equal(t, size("s", "b", "page"), size("s", "a", "note"))
	assert.NotEqual(t, size("s", "b", "page"), size("s", "idle"), "a participant without messages is not a note")
	assert.Equal(t, size("plain"), size("grid", "box"), "a grid cell is not a note")
	assert.Equal(t, size("plain"), size("key", "box"), "a box in a legend is not a note")
}

func TestThemeCapsLeaveCodeAndFormulas(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)
	for _, layout := range []string{"", "layout: sequence\n"} {
		g, _, err := d2compiler.Compile("", strings.NewReader(layout+`a: |go func Main() {} |
b: |go func Main() {} | {shape: rectangle}
c: |latex \frac{a}{b} |
d: |md Read *this* | {shape: rectangle}
e: Plain
a -> b: |go func Main() {} |
b -> c: |latex \frac{a}{b} |
c -> d: Plain
`), nil)
		require.NoError(t, err)
		require.NoError(t, g.ApplyTheme(d2themescatalog.Terminal.ID))
		// The labels are measured from Texts and drawn as SetDimensions leaves them.
		for _, text := range g.Texts() {
			assert.NotRegexp(t, "FUNC|FRAC", text.Text, layout)
		}
		require.NoError(t, g.SetDimensions(nil, ruler, nil, nil))
		var labels []string
		for _, o := range g.Objects {
			labels = append(labels, o.Label.Value)
		}
		for _, e := range g.Edges {
			labels = append(labels, e.Label.Value)
		}
		assert.Equal(t, []string{
			"func Main() {}", "func Main() {}", `\frac{a}{b}`, "READ *THIS*", "PLAIN",
			"func Main() {}", `\frac{a}{b}`, "PLAIN",
		}, labels, layout)
	}
}
