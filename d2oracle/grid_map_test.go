package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2oracle"
)

func TestEditGridMap(t *testing.T) {
	t.Parallel()
	const src = "rack.grid-map: | a b |\n"
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
	require.NoError(t, err)
	tag, value := "", "b a"
	g, err = d2oracle.Set(g, nil, "rack.grid-map", &tag, &value)
	require.NoError(t, err)
	require.Equal(t, "rack.grid-map: | b  a |\n", d2format.Format(g.AST))
	label := "Service A"
	g, err = d2oracle.Set(g, nil, "rack.a", nil, &label)
	require.NoError(t, err)
	require.Equal(t, label, g.Root.Children["rack"].Children["a"].Label.Value)

	// Derived dimensions reference the map's key for diagnostics. Editing
	// them must not overwrite the block with a number.
	for _, field := range []string{"grid-rows", "grid-columns"} {
		g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), nil)
		require.NoError(t, err)
		n := "2"
		_, err = d2oracle.Set(g, nil, "rack."+field, nil, &n)
		require.ErrorContains(t, err, "cannot be combined")
	}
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
