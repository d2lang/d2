package d2oracle_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2oracle"
)

func TestEditCycleHub(t *testing.T) {
	for _, owner := range []string{"layout", "shape"} {
		for _, decl := range []string{
			"ring: {" + owner + ": cycle {center: H; start: top}; H -> A; B}",
			"ring: {" + owner + ": cycle {center: H}; H: {in.shape: port}; H.in -> A; B}",
			"ring." + owner + ": cycle\nring." + owner + ".center: H\nring.H -> ring.A\nring.B",
			"classes.fan." + owner + ": cycle {center: H}\nring: {class: fan; H -> A; B}\nother: {class: fan; H -> B}",
		} {
			g, _, err := d2compiler.Compile("main.d2", strings.NewReader(decl), nil)
			require.NoError(t, err)
			g, _, err = d2oracle.Rename(g, nil, "ring.H", "queue.v2")
			require.NoError(t, err, decl)
			require.Equal(t, "queue.v2", g.Root.Children["ring"].Cycle.Center)
			if other := g.Root.Children["other"]; other != nil {
				require.Equal(t, "H", other.Cycle.Center)
			}
			g, err = d2oracle.Delete(g, nil, `ring."queue.v2"`)
			require.NoError(t, err, decl)
			require.Empty(t, g.Root.Children["ring"].Cycle.Center)
			if other := g.Root.Children["other"]; other != nil {
				require.Equal(t, "H", other.Cycle.Center)
			}
		}
	}
}

func TestEditCycleRoot(t *testing.T) {
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("layout: cycle {center: H}\nH -> A\nB"), nil)
	require.NoError(t, err)
	g, _, err = d2oracle.Rename(g, nil, "H", "queue")
	require.NoError(t, err)
	require.Equal(t, "queue", g.Root.Cycle.Center)
	g, err = d2oracle.Move(g, nil, "queue", "B.queue", true)
	require.NoError(t, err)
	require.Empty(t, g.Root.Cycle.Center)
	require.Contains(t, d2format.Format(g.AST), "queue")
}
