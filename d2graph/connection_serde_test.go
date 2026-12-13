package d2graph_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2graph"
)

func TestConnectionEndpointSerialization(t *testing.T) {
	g := d2graph.NewGraph()
	key := func(id string) []d2ast.String { return d2ast.MakeKeyPath(strings.Split(id, ".")).IDA() }
	for range 2 {
		_, err := g.Root.Connect(key("rack.a"), key("rack.b"), false, true, "")
		require.NoError(t, err)
	}
	host := g.Edges[1]
	second, err := g.Root.Connect(key("c"), key("d"), false, true, "")
	require.NoError(t, err)
	branch, err := g.Root.ConnectEndpoints(nil, nil, host, second, false, true, "trigger")
	require.NoError(t, err)
	branch.SrcEdgePosition, branch.DstEdgePosition = .35, .75
	repeated, err := g.Root.ConnectEndpoints(nil, nil, second, host, true, false, "")
	require.NoError(t, err)
	require.Equal(t, 1, repeated.Index)
	require.Equal(t, "(rack.(a -> b)[1] -> (c -> d)[0])[0]", branch.AbsID())
	g.Edges[0], g.Edges[3] = g.Edges[3], g.Edges[0]
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	out := d2graph.NewGraph()
	require.NoError(t, d2graph.DeserializeGraph(data, out))
	require.Len(t, out.Objects, 5)
	require.Len(t, out.Edges, 5)
	require.True(t, out.HasEdgeEndpoints())
	require.Same(t, out.Edges[1], out.Edges[0].SrcEdge)
	require.Same(t, out.Edges[2], out.Edges[0].DstEdge)
	require.Same(t, out.Edges[0].Src, out.Edges[4].Dst)
	require.Equal(t, branch.AbsID(), out.Edges[0].AbsID())
	require.Equal(t, .35, out.Edges[0].SrcEdgePosition)
	require.Equal(t, .75, out.Edges[0].DstEdgePosition)
	bad := bytes.ReplaceAll(data, []byte("rack.(a"), []byte("absent.(a"))
	require.ErrorContains(t, d2graph.DeserializeGraph(bad, d2graph.NewGraph()), "reference")
	for field, value := range map[string]any{
		"Src": true, "Dst": "unknown", "SrcEdge": second.AbsID(),
		"sequenceKey": "(a -> b)[0]", "dstEdgePosition": 1.2,
	} {
		var sg d2graph.SerializedGraph
		require.NoError(t, json.Unmarshal(data, &sg))
		sg.Edges[0][field] = value
		bad, err := json.Marshal(sg)
		require.NoError(t, err)
		require.Error(t, d2graph.DeserializeGraph(bad, d2graph.NewGraph()), field)
	}
}
