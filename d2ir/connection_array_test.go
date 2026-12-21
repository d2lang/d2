package d2ir

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2parser"
)

func TestConnectionArrayQuery(t *testing.T) {
	m := compileIRTest(t, "[A; B] -> [X; Y]", nil)
	const query = "([B; A] -> [Y; X])[0]"
	k, err := d2parser.ParseMapKey(query)
	require.NoError(t, err)
	ids := NewEdgeIDs(k)
	require.Len(t, ids, 4)
	matches, err := m.QueryAll(query)
	require.NoError(t, err)
	require.Len(t, matches, 4)
	for i, node := range matches {
		require.Same(t, m.Edges[3-i], node)
		require.True(t, node.(*Edge).ID.Match(ids[i]))
	}
	require.Len(t, k.Edges, 1)

	list := "[" + strings.Repeat("A;", 33) + "]"
	tooMany := list + " -> " + list
	k, err = d2parser.ParseMapKey(tooMany)
	require.NoError(t, err)
	require.Nil(t, NewEdgeIDs(k))
	_, err = m.QueryAll(tooMany)
	require.ErrorContains(t, err, "connection array expansion exceeds limit")
}
