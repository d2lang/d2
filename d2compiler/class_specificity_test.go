package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
)

func TestClassAndGlobSpecificity(t *testing.T) {
	t.Parallel()
	const classes = `classes: {
  base: {shape: oval; label: base; style: {fill: red; stroke: pink}}
  accent: {style.fill: blue}
  wire: {label: class wire; style.stroke: blue; target-arrowhead: {shape: diamond; style.filled: true}}
}
`
	const shapes = `card: named {class: [base; accent]; style.stroke: purple}
plain
a -> b: message {class: wire}
a -> b: {class: wire}
(a -> b)[1].target-arrowhead.style.filled: false
`
	const globs = `*.style: {fill: green; stroke: green; opacity: 0.6}
*.shape: rectangle
(* -> *)[*]: {label: glob wire; style.stroke: green; target-arrowhead: {shape: arrow; style: {filled: true; stroke: green}}}
`
	for _, tc := range []struct{ name, source string }{
		{"globs first", classes + globs + shapes},
		{"globs last", classes + shapes + globs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileImplicit(t, tc.source, nil)
			card := findObject(t, g, "card")
			require.Equal(t, "blue", card.Style.Fill.Value)
			require.Equal(t, "purple", card.Style.Stroke.Value)
			require.Equal(t, "0.6", card.Style.Opacity.Value)
			require.Equal(t, "oval", card.Shape.Value)
			require.Equal(t, "named", card.Label.Value)
			require.Equal(t, "green", findObject(t, g, "plain").Style.Fill.Value)
			require.Len(t, g.Edges, 2)
			require.Equal(t, "message", g.Edges[0].Label.Value)
			require.Equal(t, "class wire", g.Edges[1].Label.Value)
			for _, edge := range g.Edges {
				require.Equal(t, "blue", edge.Style.Stroke.Value)
				require.Equal(t, "diamond", edge.DstArrowhead.Shape.Value)
				require.Equal(t, "green", edge.DstArrowhead.Style.Stroke.Value)
			}
			require.Equal(t, "true", g.Edges[0].DstArrowhead.Style.Filled.Value)
			require.Equal(t, "false", g.Edges[1].DstArrowhead.Style.Filled.Value)
		})
	}
}

func TestClassSpecificityAcrossBoardsAndImports(t *testing.T) {
	t.Parallel()
	const src = `
classes.card: {style: {fill: red; stroke: purple}}
classes.selected: {style.fill: orange}
*.class: card
*.style: {fill: green; stroke: green}
plain
manual.class: selected
imported: @panel
scenarios: {alternate: {classes.card.style.fill: blue; plain.style.stroke: yellow}}
`
	g := compileImplicit(t, src, map[string]string{"panel.d2": "style.fill: pink"})
	check := func(g *d2graph.Graph, fill, stroke string) {
		t.Helper()
		require.Equal(t, fill, findObject(t, g, "plain").Style.Fill.Value)
		require.Equal(t, stroke, findObject(t, g, "plain").Style.Stroke.Value)
		require.Equal(t, "orange", findObject(t, g, "manual").Style.Fill.Value)
		require.Equal(t, "pink", findObject(t, g, "imported").Style.Fill.Value)
	}
	check(g, "red", "purple")
	check(g.Scenarios[0], "blue", "yellow")
}

func TestSequenceClassShapeBeatsGlob(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, strings.TrimSpace(`
classes.seq: {shape: sequence-diagram}
s*.shape: rectangle
s: {class: seq; frame: {shape: edge-group; a -> b: Hello}}
`), nil)
	require.Equal(t, "sequence-diagram", findObject(t, g, "s").Shape.Value)
	require.Equal(t, "edge-group", findObject(t, g, "s.frame").Shape.Value)
	require.Len(t, g.Edges, 1)
	require.Equal(t, "s.a", g.Edges[0].Src.AbsID())
}

func TestClassAndGlobConnectionIconSources(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `classes.asset.icon: https://example.com/icon.svg
classes.badge.icon.shape: diamond
a -> b: {class: asset}
b -> c: {class: badge}
(a -> b)[*].icon.shape: circle
(b -> c)[*].icon: https://example.com/default.svg`, nil)
	require.NotNil(t, g.Edges[0].Icon)
	require.Equal(t, "https://example.com/icon.svg", g.Edges[0].Icon.String())
	require.Nil(t, g.Edges[0].IconShape)
	require.Nil(t, g.Edges[1].Icon)
	require.Equal(t, "diamond", g.Edges[1].IconShape.Value)
}
