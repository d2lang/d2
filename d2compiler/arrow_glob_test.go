package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

func TestAdjacentEndpointGlobs(t *testing.T) {
	t.Parallel()
	for _, arrow := range []string{"--", "->", "<-", "<->"} {
		for _, gap := range []string{"", " "} {
			src := "eastdb; westdb; app" + gap + arrow + gap + "*db"
			m, err := d2parser.Parse("test.d2", strings.NewReader(src), nil)
			require.NoError(t, err)
			for _, input := range []string{src, d2format.Format(m)} {
				g := compileImplicit(t, input, nil)
				require.Len(t, g.Objects, 3, input)
				require.Len(t, g.Edges, 2, input)
				var targets []string
				for _, e := range g.Edges {
					require.Equal(t, "app", e.Src.IDVal)
					targets = append(targets, e.Dst.IDVal)
					require.Equal(t, strings.HasPrefix(arrow, "<"), e.SrcArrow)
					require.Equal(t, strings.HasSuffix(arrow, ">"), e.DstArrow)
				}
				require.ElementsMatch(t, []string{"eastdb", "westdb"}, targets, input)
			}
		}
	}
}

func TestHyphenatedGlob(t *testing.T) {
	t.Parallel()
	g := compileImplicit(t, `svc-1; svc-2
svc-*.style.fill: red
svc-*1 -> store
(svc-*->*)[*].style.stroke: blue`, nil)
	require.Len(t, g.Objects, 3)
	require.Len(t, g.Edges, 1)
	require.Equal(t, "svc-1", g.Edges[0].Src.IDVal)
	require.Equal(t, "store", g.Edges[0].Dst.IDVal)
	require.NotNil(t, g.Edges[0].Style.Stroke)
	require.Equal(t, "blue", g.Edges[0].Style.Stroke.Value)
	for _, id := range []string{"svc-1", "svc-2"} {
		require.NotNil(t, g.Root.Children[id].Style.Fill)
		require.Equal(t, "red", g.Root.Children[id].Style.Fill.Value)
	}
}
