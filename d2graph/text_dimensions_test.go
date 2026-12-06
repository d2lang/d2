package d2graph_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestStyleFontDefaultAndMonoMeasurementParity(t *testing.T) {
	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	// 1. style.font: default must preserve the diagram's fontFamily (e.g. HandDrawn in sketch mode).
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

	// 2. Custom monoFontFamily must be honored by shape: code, shape: class, style.font: mono, and code edge labels.
	customMono := d2fonts.HandDrawn
	gMono, _, err := d2compiler.Compile("", strings.NewReader(`
code_node: |go
fmt.Println("hello")
|
mono_node: "Hello World Service" { style.font: mono }
cls: {
  shape: class
  field: string
}
code_node -> mono_node: "Edge Label" { style.font: mono }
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

	// 3. style.bold: false on a leaf shape must be respected during measurement.
	gBold, _, err := d2compiler.Compile("", strings.NewReader(`
leaf: "Hello World" {
  style.bold: false
}
`), nil)
	require.NoError(t, err)
	leaf, ok := gBold.Root.HasChild([]string{"leaf"})
	require.True(t, ok)
	assert.False(t, leaf.Text().IsBold)

	// 4. Trailing space-only line in a code block must not double-count a full extra line.
	gCodeSpace, _, err := d2compiler.Compile("", strings.NewReader("c: |text\nfoo\n \n|\n"), nil)
	require.NoError(t, err)
	gCodeInked, _, err := d2compiler.Compile("", strings.NewReader("c: |text\nfoo\nbar\n|\n"), nil)
	require.NoError(t, err)
	require.NoError(t, gCodeSpace.SetDimensions(nil, ruler, nil, nil))
	require.NoError(t, gCodeInked.SetDimensions(nil, ruler, nil, nil))
	cs, _ := gCodeSpace.Root.HasChild([]string{"c"})
	ci, _ := gCodeInked.Root.HasChild([]string{"c"})
	assert.LessOrEqual(t, cs.LabelDimensions.Height, ci.LabelDimensions.Height)
	assert.Greater(t, cs.LabelDimensions.Height, 25)
}
