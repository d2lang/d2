package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/color"
)

func TestSequenceMessageInk(t *testing.T) {
	d, err := compile(t.Context(), `shape: sequence-diagram
a; b; c
a -> b.work: Request {style.stroke-dash: 0}
a -> c: Crossing {height: 24}
a -> c: Transparent {style.fill: transparent}
b.work -> a: Reply {style.stroke-dash: 3; target-arrowhead: Done}
a <- b: Reversed {style.stroke-dash: 3; height: 20}
a -> b: Custom {style: {stroke-dash: 3; fill: pink; font-color: purple}; target-arrowhead.shape: diamond}
a -> b: Outline {style.stroke-dash: 3; target-arrowhead.style.filled: false}
a -> b: On wire {label.near: center-center}
a -- b: Wait
a <-> b: Both {style.stroke-dash: 3}
`)
	require.NoError(t, err)
	m := map[string]d2target.Connection{}
	for _, c := range d.Connections {
		if c.SequenceRole == "message" {
			m[c.Label] = c
		}
	}
	require.Len(t, m, 10)
	require.Equal(t, d2target.DefaultArrowhead, m["Request"].DstArrow)
	require.Equal(t, color.N1, m["Request"].Color)
	require.Empty(t, m["Request"].Fill)
	require.Equal(t, color.N2, m["Reply"].Color)
	require.Equal(t, d2target.LineArrowhead, m["Reply"].DstArrow)
	require.Equal(t, d2target.LineArrowhead, m["Reversed"].SrcArrow)
	require.Equal(t, "purple", m["Custom"].Color)
	require.Equal(t, "pink", m["Custom"].Fill)
	require.Equal(t, d2target.DiamondArrowhead, m["Custom"].DstArrow)
	require.Equal(t, d2target.UnfilledTriangleArrowhead, m["Outline"].DstArrow)
	require.Empty(t, m["Transparent"].Fill)
	for _, name := range []string{"On wire", "Wait", "Crossing"} {
		require.Equal(t, color.N7, m[name].Fill, name)
	}
	require.Equal(t, d2target.DefaultArrowhead, m["Both"].SrcArrow)
	require.Equal(t, d2target.DefaultArrowhead, m["Both"].DstArrow)
	for _, sketch := range []bool{false, true} {
		out, err := d2svg.Render(d, &d2svg.RenderOpts{Sketch: &sketch})
		require.NoError(t, err)
		if !sketch {
			require.Contains(t, string(out), "<polyline ")
		}
	}
}

func TestSequenceInkDoesNotChangeOtherEdges(t *testing.T) {
	for _, prefix := range []string{"", "shape: sequence_diagram\n"} {
		d, err := compile(t.Context(), prefix+"a -> b: Outside {style.stroke-dash: 3}")
		require.NoError(t, err)
		c := d.Connections[0]
		require.Equal(t, "Outside", c.Label)
		require.Equal(t, d2target.DefaultArrowhead, c.DstArrow)
		require.Equal(t, color.N2, c.Color)
		require.Equal(t, color.N7, c.Fill)
	}
}

func TestSequenceCaptionContrast(t *testing.T) {
	for _, source := range []string{
		"style.fill: navy\na -> b: Ping",
		"g: Team {shape: actor-group; style.fill: navy; a; b}\ng.a -> g.b: Ping",
	} {
		d, err := compile(t.Context(), "shape: sequence-diagram\n"+source)
		require.NoError(t, err)
		require.Equal(t, color.N7, d.Connections[0].Fill)
	}
	for _, tc := range []struct {
		theme, style string
	}{
		{"303", ""},
		{"0", "style.fill: navy"},
	} {
		d, err := compile(t.Context(), "vars.d2-config.theme: "+tc.theme+"\n"+`shape: sequence-diagram
pay: {
  shape: edge-group
  `+tc.style+`
  Shop -> Bank: Request
  Bank -> Shop: Reply {style.stroke-dash: 3}
}`)
		require.NoError(t, err)
		for _, c := range d.Connections {
			if c.SequenceRole == "message" {
				require.Equal(t, color.N7, c.Fill, "theme %s, %s", tc.theme, tc.style)
			}
		}
	}
}

func TestExplicitBorderTitleKeepsItsOwnMask(t *testing.T) {
	d, err := compile(t.Context(), `shape: sequence-diagram
pay: Payment {
  shape: edge-group
  label.near: border-top-center
  label.style.fill: pink
  a -> b: Pay
}`)
	require.NoError(t, err)
	for _, s := range d.Shapes {
		if s.ID == "pay" {
			require.Equal(t, "pink", s.LabelFill)
			require.True(t, s.HasSequenceFrameTitle())
			out, err := d2svg.Render(d, nil)
			require.NoError(t, err)
			require.Regexp(t, `mask="url\(#[^"]+-frame-[^"]+\)"`, string(out))
			return
		}
	}
	t.Fatal("missing payment frame")
}
