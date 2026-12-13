package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/lib/label"
)

func TestSequenceSeparator(t *testing.T) {
	const src = `shape: sequence-diagram {numbered: true}
In parallel: {
  shape: edge-group
  shop -> bank: Pay
  shop -- bank: Next morning
  shop -> bank: Retry
}
shop -- bank
`
	d, err := compile(t.Context(), src)
	require.NoError(t, err)
	var messages []d2target.Connection
	for _, c := range d.Connections {
		if c.SequenceRole == "message" {
			messages = append(messages, c)
		}
		if c.SequenceRole == "lifeline" {
			require.Equal(t, 0.7, c.Opacity)
			require.Equal(t, 5., c.StrokeDash)
			require.Equal(t, color.N3, c.Stroke)
		}
	}
	require.Len(t, messages, 4)
	for i, c := range messages {
		if i%2 == 0 {
			require.Equal(t, i/2+1, c.SequenceNumber)
			require.Zero(t, c.StrokeDash)
			require.Equal(t, 1.5, c.StrokeWidth)
			require.False(t, c.Bold)
			require.Equal(t, 18, c.FontSize)
			require.Equal(t, label.OutsideTopCenter.String(), c.LabelPosition)
			continue
		}
		require.Zero(t, c.SequenceNumber)
		require.Zero(t, c.SequenceNumberWidth)
		require.Empty(t, c.SequenceNumberStyle)
		require.Equal(t, 2., c.StrokeDash)
		require.Equal(t, 1., c.StrokeWidth)
		require.Equal(t, color.B2, c.Stroke)
		require.True(t, c.Bold)
		require.Equal(t, 16, c.FontSize)
		require.Equal(t, label.InsideMiddleCenter.String(), c.LabelPosition)
		require.Equal(t, d2target.NoArrowhead, c.SrcArrow)
		require.Equal(t, d2target.NoArrowhead, c.DstArrow)
	}
	require.Equal(t, "Next morning", messages[1].PlainCaption())
	require.Equal(t, "2. Retry", messages[2].PlainCaption())
	require.False(t, messages[3].HasLabel())

	// The reviewed explicit treatment and the new default must measure
	// and paint identically, including the break in the rule.
	const body = "shape: sequence-diagram\nshop -- bank: Wait 2 seconds"
	auto, err := compile(t.Context(), body)
	require.NoError(t, err)
	styled, err := compile(t.Context(), body+" {label.near: center-center; style: {stroke-dash: 2; stroke-width: 1; bold: true; font-size: 16}}")
	require.NoError(t, err)
	actual, err := d2svg.Render(auto, nil)
	require.NoError(t, err)
	expected, err := d2svg.Render(styled, nil)
	require.NoError(t, err)
	require.Equal(t, string(expected), string(actual))
}

func TestSequenceSeparatorScopeAndOverrides(t *testing.T) {
	const src = `classes.plain: {style: {bold: false; stroke-dash: 0; stroke-width: 3; font-size: 19}}
timeline: {
  shape: sequence-diagram
  a -- b: Plain {class: plain; label.near: outside-top-center}
  b -- a: Colored {style.stroke: green; style.bold: false}
  a -> b: No head {target-arrowhead.shape: none}
  a <-> b: Bidirectional
}
timeline.a -- outside: External
outside -- other: Ordinary`
	d, err := compile(t.Context(), src)
	require.NoError(t, err)
	byLabel := map[string]d2target.Connection{}
	for _, c := range d.Connections {
		byLabel[c.Label] = c
	}
	plain := byLabel["Plain"]
	require.Equal(t, 3., plain.StrokeWidth)
	require.Zero(t, plain.StrokeDash)
	require.Equal(t, 19, plain.FontSize)
	require.False(t, plain.Bold)
	require.Equal(t, label.OutsideTopCenter.String(), plain.LabelPosition)
	colored := byLabel["Colored"]
	require.Equal(t, "green", colored.Stroke)
	require.Equal(t, 2., colored.StrokeDash)
	require.False(t, colored.Bold)
	for _, name := range []string{"No head", "Bidirectional", "External", "Ordinary"} {
		require.Contains(t, byLabel, name)
		require.Zero(t, byLabel[name].StrokeDash, name)
		require.False(t, byLabel[name].Bold, name)
	}
	for _, s := range []string{"shape: sequence_diagram\na -- b: Original", "shape: sequence-diagram\n(* -- *)[*].style.stroke-dash: 0\na -- b: Original"} {
		diagram, err := compile(t.Context(), s)
		require.NoError(t, err)
		require.Equal(t, "Original", diagram.Connections[0].Label)
		require.Zero(t, diagram.Connections[0].StrokeDash)
	}
}
