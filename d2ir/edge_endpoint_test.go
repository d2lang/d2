package d2ir

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
)

func TestEdgeEndpointIR(t *testing.T) {
	t.Parallel()
	ast, err := d2parser.Parse("input.d2", strings.NewReader(`
"style".(a -> b)[0] -> "style".("x.y" -> z)[0]: trigger
"style": { a -> b; "x.y" -> z }
`), nil)
	require.NoError(t, err)
	m, _, err := Compile(ast, nil)
	require.NoError(t, err)
	cp := m.Copy(nil).(*Map)
	query := `"style".((z <- "x.y")[0] <- (b <- a)[0])[0]`
	original, err := m.Query(query)
	require.NoError(t, err)
	require.NotNil(t, original)
	cloned, err := cp.Query(query)
	require.NoError(t, err)
	require.NotNil(t, cloned)
	require.Equal(t, "trigger", cloned.Primary().String())
	require.NotSame(t, original.(*Edge).ID.SrcEdge, cloned.(*Edge).ID.SrcEdge)
	require.NotSame(t, original.(*Edge).ID.DstEdge.Index, cloned.(*Edge).ID.DstEdge.Index)
	flat := d2format.Format(cp.AST())
	ast, err = d2parser.Parse("flat.d2", strings.NewReader(flat), nil)
	require.NoError(t, err, flat)
	round, _, err := Compile(ast, nil)
	require.NoError(t, err, flat)
	match, err := round.Query(query)
	require.NoError(t, err)
	require.NotNil(t, match, flat)
	require.Equal(t, "trigger", match.Primary().String())
}
