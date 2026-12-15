package d2exporter_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/color"
)

func TestSequenceActorGroupDefaults(t *testing.T) {
	for _, theme := range slices.Concat(d2themescatalog.LightCatalog, d2themescatalog.DarkCatalog) {
		t.Run(theme.Name, func(t *testing.T) {
			d, err := compile(t.Context(), "vars.d2-config.theme: "+strconv.FormatInt(theme.ID, 10)+"\n"+`shape: sequence-diagram
shop: Store {shape: actor-group; checkout; orders}
pay: Store {shape: actor-group; style: {stroke-width: 0; bold: true}; api; events}
shop.checkout -> pay.api: Charge
pay.events -> shop.orders: Paid`)
			require.NoError(t, err)
			groups := map[string]d2target.Shape{}
			for _, s := range d.Shapes {
				if s.SequenceRole == "group" {
					groups[s.ID] = s
				}
			}
			require.Len(t, groups, 2)
			g := groups["shop"]
			require.Zero(t, g.StrokeWidth)
			require.True(t, g.Bold)
			require.Equal(t, groups["pay"].LabelWidth, g.LabelWidth)
			require.Equal(t, groups["pay"].LabelHeight, g.LabelHeight)
			require.NotEqual(t, theme.Colors.Neutrals.N7, d2themes.ResolveThemeColor(theme, g.Fill))
			if theme.SpecialRules.NoCornerRadius {
				require.Zero(t, g.BorderRadius)
			} else {
				require.Equal(t, 12, g.BorderRadius)
			}
		})
	}
}

func TestSequenceActorGroupNestedAndStyled(t *testing.T) {
	d, err := compile(t.Context(), `flow: {
  shape: sequence-diagram
  root: {shape: actor-group; one: {shape: actor-group; two: {shape: actor-group; a}}}
  ink: {shape: actor-group; style.stroke: green; b}
  dash: {shape: actor-group; style.stroke-dash: 4; c}
  custom: {shape: actor-group; style: {stroke: red; stroke-width: 0; fill: pink; border-radius: 0; bold: false}; d}
  thick: {shape: actor-group; style: {stroke-width: 3; border-radius: 7}; e}
  root.one.two.a -> ink.b -> dash.c -> custom.d -> thick.e
}`)
	require.NoError(t, err)
	groups := map[string]d2target.Shape{}
	for _, s := range d.Shapes {
		if s.SequenceRole == "group" {
			groups[s.ID] = s
		}
	}
	require.Len(t, groups, 7)
	require.Equal(t, color.B5, groups["flow.root"].Fill)
	require.NotEqual(t, groups["flow.root"].Fill, groups["flow.root.one"].Fill)
	require.Equal(t, groups["flow.root"].Fill, groups["flow.root.one.two"].Fill)
	require.Equal(t, "green", groups["flow.ink"].Stroke)
	require.Positive(t, groups["flow.ink"].StrokeWidth)
	require.Equal(t, 4., groups["flow.dash"].StrokeDash)
	require.Positive(t, groups["flow.dash"].StrokeWidth)
	require.Equal(t, 3., groups["flow.thick"].StrokeWidth)
	require.Equal(t, 7, groups["flow.thick"].BorderRadius)
	s := groups["flow.custom"]
	require.Zero(t, s.StrokeWidth)
	require.Equal(t, "pink", s.Fill)
	require.Zero(t, s.BorderRadius)
	require.False(t, s.Bold)
}
