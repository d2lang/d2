package d2lsp_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2lsp"
)

func TestConnectionEndpointRanges(t *testing.T) {
	fs := map[string]string{"index.d2": `rack.a -> rack.b
rack.a -> rack.b
monitor -> rack.(a -> b)[0]
monitor -> rack.(a -> b)[1]
(monitor -> rack.(a -> b)[1])[0].style.stroke: blue
`}
	ranges, _, err := d2lsp.GetRefRanges("index.d2", fs, nil, "(monitor -> (rack.b <- rack.a)[1])[0]")
	require.NoError(t, err)
	require.Len(t, ranges, 2)
	require.Equal(t, 3, ranges[0].Start.Line)
	require.Equal(t, 4, ranges[1].Start.Line)
}
