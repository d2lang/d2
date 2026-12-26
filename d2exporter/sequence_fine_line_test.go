package d2exporter_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/color"
)

func TestSequenceActorThemes(t *testing.T) {
	for _, theme := range slices.Concat(d2themescatalog.LightCatalog, d2themescatalog.DarkCatalog) {
		t.Run(theme.Name, func(t *testing.T) {
			config := "vars.d2-config.theme: " + strconv.FormatInt(theme.ID, 10) + "\n"
			d, err := compile(t.Context(), config+`shape: sequence-diagram {mirrored: true}
a: Service
b: Service
c: Service
a -> b.work: Start
b.hold: Hold {shape: page}
c.hold: {shape: page}
b.work -> a: Done
`)
			require.NoError(t, err)
			// A span or a shared note on the timeline must leave the header alone.
			headers := map[string]d2target.Shape{}
			for _, s := range d.Shapes {
				if s.SequenceRole == "actor" {
					id := s.ID
					s.ID, s.Pos = "", d2target.Point{}
					headers[id] = s
				}
			}
			require.Len(t, headers, 3)
			require.Equal(t, headers["a"], headers["b"])
			require.Equal(t, headers["a"], headers["c"])
			lines := 0
			for _, c := range d.Connections {
				if c.SequenceRole == "lifeline" {
					require.NotEqual(t, theme.Colors.Neutrals.N7, d2themes.ResolveThemeColor(theme, c.Stroke))
					lines++
				}
			}
			require.Equal(t, 5, lines)
		})
	}
}

func TestSequenceC4MessageStyles(t *testing.T) {
	d, err := compile(t.Context(), `vars.d2-config.theme: 303
shape: sequence-diagram
a.style: {stroke: green; stroke-dash: 4}
a -> b: Call
b -> a: Reply {style.stroke-dash: 3}
a -- b: Wait
`)
	require.NoError(t, err)
	edges := map[string]d2target.Connection{}
	for _, c := range d.Connections {
		if c.SequenceRole == "lifeline" {
			edges[c.Src] = c
		} else {
			edges[c.Label] = c
		}
	}
	require.Equal(t, "green", edges["a"].Stroke)
	require.Equal(t, 4., edges["a"].StrokeDash)
	require.Equal(t, color.N5, edges["b"].Stroke)
	require.Equal(t, 1., edges["b"].Opacity)
	call, reply := edges["Call"], edges["Reply"]
	require.Zero(t, call.StrokeDash)
	require.NotNil(t, call.SequenceBadge())
	require.Zero(t, call.SequenceBadge().StrokeWidth)
	require.Equal(t, 3., reply.StrokeDash)
	require.NotNil(t, reply.SequenceBadge())
	require.Positive(t, reply.SequenceBadge().StrokeWidth)
	require.Equal(t, 2., edges["Wait"].StrokeDash)

	ordinary, err := compile(t.Context(), "vars.d2-config.theme: 303\na -> b")
	require.NoError(t, err)
	require.Equal(t, 5., ordinary.Connections[0].StrokeDash)
}

// A frame looks the same whether it holds only messages, another frame or
// branches. The text of its tab and branch captions is dark on light in C4 and
// light on dark in a dark theme, unless the author sets a color.
func TestSequenceC4Frames(t *testing.T) {
	d, err := compile(t.Context(), `vars.d2-config.theme: 303
layout: sequence
plain: Plain {shape: edge-group; a -> b}
outer: Outer {
  shape: edge-group
  inner: Inner {shape: edge-group; a -> b}
}
alt: A long title that does not fit on the top rule of this frame {
  shape: edge-group {branched: true}
  yes: {in: Inner {shape: edge-group; a -> b}}
  no: {b -> a}
}
long: Another long title that does not fit on the top rule of this frame {shape: edge-group; a -> b}
tint: Tint {shape: edge-group; style: {fill: pink; stroke: red; stroke-dash: 0}; a -> b}
tab: Tab {shape: edge-group; label.style.fill: navy; a -> b}
ink: Another long title that does not fit on the top rule of this frame {
  shape: edge-group
  style.font-color: yellow
  a -> b
}
`)
	require.NoError(t, err)
	frames := map[string]d2target.Shape{}
	for _, s := range d.Shapes {
		if s.SequenceRole == "group" || s.SequenceRole == "branch" {
			frames[s.ID] = s
		}
	}
	require.Len(t, frames, 11)
	for _, id := range []string{"plain", "outer", "outer.inner", "alt", "alt.yes.in", "long"} {
		require.Equal(t, "transparent", frames[id].Fill, id)
		require.Equal(t, color.AA2, frames[id].Stroke, id)
		require.Equal(t, 5., frames[id].StrokeDash, id)
	}
	for _, id := range []string{"alt", "alt.yes", "alt.no", "long"} {
		require.Equal(t, color.AA5, frames[id].LabelFill, id)
		require.Equal(t, color.N1, frames[id].Color, id)
	}
	require.Equal(t, "pink", frames["tint"].Fill)
	require.Equal(t, "red", frames["tint"].Stroke)
	require.Zero(t, frames["tint"].StrokeDash)
	require.Equal(t, "navy", frames["tab"].LabelFill)
	require.Equal(t, color.N7, frames["tab"].Color)
	require.Equal(t, color.B4, frames["ink"].LabelFill)
	require.Equal(t, "yellow", frames["ink"].Color)
}

// C4 boxes hold white text. A name beside its shape is on the page or on a
// transparent frame, where white cannot be read unless the author made it dark.
func TestC4TextOutsideShapes(t *testing.T) {
	d, err := compile(t.Context(), `vars.d2-config.theme: 303
person: Ann {shape: person}
below: Below {label.near: outside-bottom-center}
words: Plain words {shape: text}
md: |md Some *Markdown* |
onfill: On navy {shape: text; style.fill: navy}
badge: |md Name | {shape: circle; label.near: outside-bottom-center}
box: Box
ink: Ink {shape: person; style.font-color: red}
clear: Clear {style.fill: transparent}
clearwords: Plain words {shape: text; style.fill: transparent}
clearbadge: |md Name | {shape: circle; label.near: outside-bottom-center; style.fill: transparent}
dark: Dark {
  style.fill: "#08427B"
  person: Ann {shape: person}
  inner: Inner {words: Plain words {shape: text}}
}
light: Light {
  style.fill: "#eef4fb"
  person: Ann {shape: person}
}
gradient: Gradient {
  style.fill: "linear-gradient(#08427B, #0b1f33)"
  person: Ann {shape: person}
}
seq: "" {
  shape: sequence-diagram
  a -> b
  b.style.fill: navy
  b.outside: Check stock
  frame: Frame {
    shape: edge-group
    a -> b
    b.event: Look it up
    b.person: Ann {shape: person}
    b.words: Plain words {shape: text}
    b.md: |md Some *Markdown* | {shape: text}
    b.inside: Inside {label.near: center-center}
  }
  black: Black {
    shape: edge-group
    style.fill: black
    b.black: Look it up
    white: White {
      shape: edge-group
      style.fill: white
      b.white: Look it up
    }
  }
  patch1: Dark title {shape: edge-group; label: {near: outside-top-left; style.fill: navy}; a -> b}
  patch2: Dark title {shape: edge-group; style.fill: transparent; label.style.fill: navy; a -> b}
  patch3: Dark title {shape: edge-group; style.fill: "#08427B"; label.near: outside-top-left; a -> b}
}
layers: {
  night: {
    style.fill: "#0b1f33"
    night: Ann {shape: person}
  }
}
`)
	require.NoError(t, err)
	want := map[string]string{
		"person": color.N1, "below": color.N1, "words": color.N1, "md": color.N1,
		"onfill": color.N7, "badge": color.N7, "box": color.N7, "ink": "red",
		"clear": color.N1, "clearwords": color.N1, "clearbadge": color.N1,
		"dark.person": color.N7, "dark.inner.words": color.N7, "light.person": color.N1, "gradient.person": color.N7, "night": color.N7,
		"seq.a": color.N7, "seq.b.outside": color.N1, "seq.b.event": color.N1, "seq.b.person": color.N1,
		"seq.b.words": color.N1, "seq.b.md": color.N1, "seq.b.inside": color.N7,
		"seq.b.black": color.N7, "seq.b.white": color.N7,
		"seq.patch1": color.N7, "seq.patch2": color.N7, "seq.patch3": color.N7,
	}
	for _, s := range append(d.Shapes, d.Layers[0].Shapes...) {
		if c, ok := want[s.ID]; ok {
			require.Equal(t, c, s.Color, s.ID)
			delete(want, s.ID)
		}
	}
	require.Empty(t, want)
}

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
