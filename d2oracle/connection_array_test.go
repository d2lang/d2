package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2oracle"
)

func TestArrayConnectionEdits(t *testing.T) {
	const src = `[Fruit, Food] -> [
  Apple # keep me
  Pear
]: eats {style.stroke: red}
Other -> [x, y]
Melon
`
	compile := func(t *testing.T) *d2graph.Graph {
		t.Helper()
		g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		return g
	}
	const target = "(Fruit -> Apple)[0]"
	t.Run("override", func(t *testing.T) {
		g, err := d2oracle.Set(compile(t), nil, target+".style.stroke", nil, new("blue"))
		require.NoError(t, err)
		require.Contains(t, d2format.Format(g.AST), "[Fruit, Food] -> [")
		for _, e := range g.Edges[:4] {
			if e.AbsID() == target {
				require.Equal(t, "blue", e.Style.Stroke.Value)
			} else {
				require.Equal(t, "red", e.Style.Stroke.Value)
			}
		}
	})
	t.Run("override shared selector", func(t *testing.T) {
		const src = "Fruit -> Apple: first\nFruit -> Pear\n(Fruit -> [Apple, Pear])[0]: {style.stroke: red; label: both}\n"
		g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		for _, color := range []string{"green", "blue"} {
			g, err = d2oracle.Set(g, nil, target+".style.stroke", nil, &color)
			require.NoError(t, err)
		}
		g, err = d2oracle.Set(g, nil, target, nil, new("one"))
		require.NoError(t, err)
		require.Equal(t, "blue", g.Edges[0].Style.Stroke.Value)
		require.Equal(t, "one", g.Edges[0].Label.Value)
		require.Equal(t, "red", g.Edges[1].Style.Stroke.Value)
		require.Equal(t, "both", g.Edges[1].Label.Value)
		require.Equal(t, src+target+".style.stroke: blue\n"+target+".label: one\n", d2format.Format(g.AST))
	})
	t.Run("delete", func(t *testing.T) {
		before := compile(t)
		g, err := d2oracle.Delete(before, nil, target)
		require.NoError(t, err)
		require.Len(t, g.Edges, 5)
		require.Nil(t, d2oracle.GetEdge(g, nil, target))
		require.Equal(t, "red", d2oracle.GetEdge(g, nil, "(Food -> Apple)[0]").Style.Stroke.Value)
		require.Contains(t, d2format.Format(g.AST), "Other -> [x, y]")
		require.Equal(t, 1, strings.Count(d2format.Format(g.AST), "# keep me"))
		require.Equal(t, src, d2format.Format(before.AST))
	})
	t.Run("reconnect", func(t *testing.T) {
		g, err := d2oracle.ReconnectEdge(compile(t), nil, target, nil, new("Melon"))
		require.NoError(t, err)
		require.Len(t, g.Edges, 6)
		require.Nil(t, d2oracle.GetEdge(g, nil, target))
		require.Equal(t, "eats", d2oracle.GetEdge(g, nil, "(Fruit -> Melon)[0]").Label.Value)
		require.NotNil(t, d2oracle.GetEdge(g, nil, "(Food -> Apple)[0]"))
	})
	t.Run("rename shape", func(t *testing.T) {
		g, name, err := d2oracle.Rename(compile(t), nil, "Apple", "Plum")
		require.NoError(t, err)
		require.Equal(t, "Plum", name)
		require.Equal(t, strings.ReplaceAll(src, "Apple", "Plum"), d2format.Format(g.AST))
	})
	t.Run("rename to a comma-containing key", func(t *testing.T) {
		g, _, err := d2oracle.Rename(compile(t), nil, "Apple", "0,1")
		require.NoError(t, err)
		require.Len(t, g.Edges, 6)
		require.Equal(t, "0,1", g.Edges[0].Dst.IDVal)
		again, _, err := d2compiler.Compile("test.d2", strings.NewReader(d2format.Format(g.AST)), nil)
		require.NoError(t, err)
		require.Len(t, again.Edges, 6)
		require.Equal(t, "0,1", again.Edges[0].Dst.IDVal)
	})
	t.Run("renumber parallel selector", func(t *testing.T) {
		const src = `Fruit -> [Apple, Pear]
Fruit -> [Apple, Pear]
(Fruit -> [Apple, Pear])[1].style.stroke: red`
		g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		g, err = d2oracle.Delete(g, nil, target)
		require.NoError(t, err)
		require.Len(t, g.Edges, 3)
		require.Equal(t, "red", d2oracle.GetEdge(g, nil, target).Style.Stroke.Value)
		require.Nil(t, d2oracle.GetEdge(g, nil, "(Fruit -> Pear)[0]").Style.Stroke)
		require.Equal(t, "red", d2oracle.GetEdge(g, nil, "(Fruit -> Pear)[1]").Style.Stroke.Value)
	})
	t.Run("delete shape", func(t *testing.T) {
		g, err := d2oracle.Delete(compile(t), nil, "Apple")
		require.NoError(t, err)
		require.Len(t, g.Edges, 4)
		require.NotContains(t, d2format.Format(g.AST), "Apple")
	})
	t.Run("single ID", func(t *testing.T) {
		g := compile(t)
		_, _, err := d2oracle.Create(g, nil, "Fruit -> [Peach, Fig]")
		require.ErrorContains(t, err, "one connection")
		_, err = d2oracle.Delete(g, nil, "(Fruit -> [Apple, Pear])[0]")
		require.ErrorContains(t, err, "one connection")
		require.Equal(t, src, d2format.Format(g.AST))
	})
}

func TestArrayConnectionScenarioEdit(t *testing.T) {
	const src = "Fruit -> [Apple, Pear]\nscenarios: {one: {}}"
	g, _, err := d2compiler.Compile("test.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	g, err = d2oracle.Delete(g, []string{"one"}, "(Fruit -> Apple)[0]")
	require.NoError(t, err)
	require.Len(t, g.Edges, 2)
	require.Len(t, g.Scenarios[0].Edges, 1)
	require.Equal(t, "Pear", g.Scenarios[0].Edges[0].Dst.AbsID())
	require.Contains(t, d2format.Format(g.AST), "Fruit -> [Apple, Pear]")
}

func TestDeleteArrayConnectionContainer(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"x.([a, b] -> [c, d])", "a -> c\na -> d\nb -> c\nb -> d"},
		{"x: {[a, b] -> [c, d]}", "a -> c\na -> d\nb -> c\nb -> d"},
		{"x: {a -> [_.b, _.c]}", "a -> b\na -> c"},
		{"x: {a -> [b, c]}\na\nc", "a 2 -> b\na 2 -> c 2\na\nc"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			const unrelated = "\nOther -> [Apple, Pear]\n"
			g, _, err := d2compiler.Compile("test.d2", strings.NewReader(tc.src+unrelated), nil)
			require.NoError(t, err)
			before := d2format.Format(g.AST)
			edited, err := d2oracle.Delete(g, nil, "x")
			require.NoError(t, err)
			require.Equal(t, tc.want+unrelated, d2format.Format(edited.AST))
			require.Equal(t, before, d2format.Format(g.AST))
		})
	}
}
