package d2oracle_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2oracle"
)

func TestEditGridMap(t *testing.T) {
	t.Parallel()
	const src = "rack.layout: grid\nrack.layout.map: | a b |\n"
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	tag, value := "", "b a"
	g, err = d2oracle.Set(g, nil, "rack.layout.map", &tag, &value)
	require.NoError(t, err)
	require.Equal(t, "rack.layout: grid\nrack.layout.map: | b  a |\n", d2format.Format(g.AST))
	label := "Service A"
	g, err = d2oracle.Set(g, nil, "rack.a", nil, &label)
	require.NoError(t, err)
	require.Equal(t, label, g.Root.Children["rack"].Children["a"].Label.Value)

	// Derived dimensions reference the map's key for diagnostics. Editing
	// them must not overwrite the block with a number.
	for _, field := range []string{"layout.rows", "layout.columns"} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		n := "2"
		_, err = d2oracle.Set(g, nil, "rack."+field, nil, &n)
		require.ErrorContains(t, err, "cannot be combined")
	}
}

func TestDeleteGridCellIDDeltas(t *testing.T) {
	t.Parallel()
	const src = "layout: grid {map: | api db |}\napi: {x; y; x -> y}\ndb -> api.x"
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	deltas, err := d2oracle.DeleteIDDeltas(g, nil, "api")
	require.NoError(t, err)
	require.Empty(t, deltas)
	g, err = d2oracle.Delete(g, nil, "api")
	require.NoError(t, err)
	require.Nil(t, d2oracle.GetObj(g, nil, "x"))
	require.Empty(t, g.Edges)
}

func TestEditLayoutGridMap(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"rack.layout: grid {map: | a b |; gap: 5}",
		"rack.layout: grid\nrack.layout.map: | a b |\nrack.layout.gap: 5",
	} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		tag, value := "", "b a"
		g, err = d2oracle.Set(g, nil, "rack.layout.map", &tag, &value)
		require.NoError(t, err)
		require.Equal(t, 1, g.Root.Children["rack"].GridMap["a"].Column)
		require.NotContains(t, d2format.Format(g.AST), "| a")
		label := "Service A"
		g, err = d2oracle.Set(g, nil, "rack.a", nil, &label)
		require.NoError(t, err)
		require.Equal(t, label, g.Root.Children["rack"].Children["a"].Label.Value)
		g, err = d2oracle.Delete(g, nil, "rack.layout.map")
		require.NoError(t, err)
		require.Nil(t, g.Root.Children["rack"].GridMap)
		require.Equal(t, "5", g.Root.Children["rack"].GridGap.Value)
	}
}

func TestEditMappedCell(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"rack.layout: grid {map: | x y |}",
		"rack.layout: grid\nrack.layout.map: | x y |",
		"rack: {layout: grid {map: | x y |}; x: Client; x -> y}",
		"rack.layout: grid {map: | x y |}\nrack.x.width: fit\nrack.x -> rack.y",
		"rack.layout: grid {map: | x y |}\nrack.x: {child; other}",
	} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		g, id, err := d2oracle.Rename(g, nil, "rack.x", "api service")
		require.NoError(t, err, src)
		require.Equal(t, "api service", id)
		rack := g.Root.Children["rack"]
		require.Nil(t, rack.Children["x"])
		require.NotNil(t, rack.Children["api service"])
		require.Contains(t, d2format.Format(g.AST), "| \"api service\"  y |")
		if strings.Contains(src, "->") {
			require.Len(t, g.Edges, 1)
			require.Same(t, rack.Children["api service"], g.Edges[0].Src)
		}
		g, err = d2oracle.Delete(g, nil, "rack.api service")
		require.NoError(t, err, src)
		rack = g.Root.Children["rack"]
		require.Len(t, rack.ChildrenArray, 1)
		require.NotNil(t, rack.Children["y"])
		require.Empty(t, g.Edges)
		require.Contains(t, d2format.Format(g.AST), "| _  y |")
		require.NotContains(t, d2format.Format(g.AST), "width: fit")

		g, err = d2oracle.Delete(g, nil, "rack.y")
		require.NoError(t, err, src)
		require.Empty(t, g.Root.Children["rack"].GridMap)
	}
}

func TestEditMappedSpan(t *testing.T) {
	t.Parallel()
	src := "layout: grid {map: |\n  A 'a'  aa\n  a \"A\"  _\n|}\na: Client\na -> aa\n"
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	g, _, err = d2oracle.Rename(g, nil, "a", "db.v2")
	require.NoError(t, err)
	require.Equal(t, 2, g.Root.GridMap["db.v2"].Columns)
	require.Equal(t, 2, g.Root.GridMap["db.v2"].Rows)
	require.Equal(t, "Client", g.Edges[0].Src.Label.Value)
	require.Equal(t, "aa", g.Edges[0].Dst.IDVal)
	g, err = d2oracle.Delete(g, nil, "\"db.v2\"")
	require.NoError(t, err)
	require.Contains(t, d2format.Format(g.AST), "_  _  aa")
	require.Contains(t, d2format.Format(g.AST), "_  _  _")
	require.Empty(t, g.Edges)
}

func TestMappedCellUnsafeEdits(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"vars.item: x\nrack.layout: grid {map: | ${item} y |}",
		"vars.cells: | x y |\nrack.layout: grid {map: ${cells}}",
		"vars.template: {layout: grid {map: | x y |}}\nrack: ${template}",
		"rack; other\n*.layout: grid {map: | x y |}",
		"rack.layout: grid {map: | x y |}\nscenarios.dev: {rack.x: staging}",
	} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src+"\nrack.x: Client\nrack.x -> rack.y"), nil)
		require.NoError(t, err, src)
		before := d2format.Format(g.AST)
		_, _, err = d2oracle.Rename(g, nil, "rack.x", "new")
		require.Error(t, err, src)
		require.Equal(t, before, d2format.Format(g.AST), src)
		_, err = d2oracle.Delete(g, nil, "rack.x")
		require.Error(t, err, src)
		require.Equal(t, before, d2format.Format(g.AST), src)
	}
}

func TestEditGridSizing(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"widths", "heights", "padding"} {
		src := "classes.tiles.layout: grid {widths: 1 2; heights: equal; padding: 0}\na.class: tiles\nb.class: tiles\na: {x;y}"
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		g, err = d2oracle.Delete(g, nil, "a.layout."+field)
		require.NoError(t, err)
		a, b := g.Root.Children["a"].GridSizing, g.Root.Children["b"].GridSizing
		require.Contains(t, d2format.Format(g.AST), "a.layout."+field+": null")
		switch field {
		case "widths":
			require.Nil(t, a.Widths)
			require.NotNil(t, b.Widths)
		case "heights":
			require.Nil(t, a.Heights)
			require.NotNil(t, b.Heights)
		case "padding":
			require.Nil(t, a.Padding)
			require.NotNil(t, b.Padding)
		}
	}
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("a: {layout: grid {widths: 1 2; heights: 2 1}; x.width: fit; x.height: fit}"), nil)
	require.NoError(t, err)
	for key, value := range map[string]string{"a.layout.columns": "2", "a.layout.rows": "2", "a.x.width": "200", "a.x.height": "100"} {
		g, err = d2oracle.Set(g, nil, key, nil, &value)
		require.NoError(t, err, key)
	}
	rendered := d2format.Format(g.AST)
	require.Contains(t, rendered, "widths: 1 2")
	require.Contains(t, rendered, "heights: 2 1")
	require.NotContains(t, rendered, "fit")
}

func TestEditMappedBoardCell(t *testing.T) {
	t.Parallel()
	const src = "layers: {sheet: {a.layout: grid {map: | x y |}; a.x -> a.y}}"
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	board := []string{"sheet"}
	g, _, err = d2oracle.Rename(g, board, "a.x", "api")
	require.NoError(t, err)
	require.Contains(t, d2format.Format(g.AST), "a.api -> a.y")
	require.Contains(t, d2format.Format(g.AST), "| api  y |")
	g, err = d2oracle.Delete(g, board, "a.api")
	require.NoError(t, err)
	require.NotContains(t, d2format.Format(g.AST), "api")
	require.Contains(t, d2format.Format(g.AST), "| _  y |")
}

func TestDeleteInheritedCellFit(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		"layout: grid\nclasses.badge.width: fit\nx.class: badge\ny.class: badge",
		"layout: grid\n*.width: fit\nx; y",
	} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		g, err = d2oracle.Delete(g, nil, "x.width")
		require.NoError(t, err)
		require.Contains(t, d2format.Format(g.AST), "x.width: null")
		require.Nil(t, g.Root.Children["x"].GridSizing)
		require.True(t, g.Root.Children["y"].GridSizing.FitWidth)
	}
}

func TestSetMappedCellLabel(t *testing.T) {
	t.Parallel()
	label := "API"
	for _, tc := range []struct{ key, cell, want string }{
		{"rack.api", "api: {worker}", "api: API {worker}"},
		{"rack.api", "api: Old {worker}", "api: API {worker}"},
		{"rack.api", "api: Old", "api: API"},
		{"rack.api.label", "api: {shape: circle}", "api: API {shape: circle}"},
	} {
		// The map names the same cell, above or below its declaration.
		for _, format := range []string{"rack: {\n  %s\n  layout: grid {map: | api  db |}\n}\n", "rack: {\n  layout: grid {map: | api  db |}\n  %s\n}\n"} {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(fmt.Sprintf(format, tc.cell)), nil)
			require.NoError(t, err)
			g, err = d2oracle.Set(g, nil, tc.key, nil, &label)
			require.NoError(t, err, tc.cell)
			require.Equal(t, fmt.Sprintf(format, tc.want), d2format.Format(g.AST))
		}
	}
}
