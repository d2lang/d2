package d2exporter_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSequenceLifelineFollowsActorOpacity(t *testing.T) {
	d, err := compile(t.Context(), `shape: sequence-diagram {mirrored: true}
Client
Cache.style.opacity: 0
Origin.style.opacity: 0.5
Store.style: {stroke: purple; opacity: 0.25}
Client -> Origin: Get
Origin -> Store: Read
Store -> Origin: Found
Origin.again: {shape: actor}
Origin -> Client: Data`)
	require.NoError(t, err)
	lines := map[string]int{}
	for _, c := range d.Connections {
		switch c.SequenceRole {
		case "lifeline":
			lines[c.Src]++
			want := map[string]float64{"Client": 0.7, "Cache": 0, "Origin": 0.35, "Store": 0.25}
			require.InDelta(t, want[c.Src], c.Opacity, 1e-8, c.Src)
		case "message":
			require.Equal(t, 1., c.Opacity)
		}
	}
	require.Equal(t, map[string]int{"Client": 1, "Cache": 1, "Origin": 2, "Store": 1}, lines)
}

func TestSequenceDividerFollowsFrameOpacity(t *testing.T) {
	for _, tt := range []struct {
		style   string
		opacity float64
	}{
		{"opacity: 0", 0},
		{"opacity: 0.5", 0.325},
		{"opacity: 0.25; stroke: red", 0.25},
	} {
		d, err := compile(t.Context(), `shape: sequence-diagram
Client; Server
request: Cache lookup {
 shape: edge-group {branched: true}
 style: {`+tt.style+`}
 hit: Hit {Server -> Client: Found}
 miss: Miss {Server -> Client: Missing}
}`)
		require.NoError(t, err)
		count := 0
		for _, c := range d.Connections {
			switch c.SequenceRole {
			case "divider":
				count++
				require.InDelta(t, tt.opacity, c.Opacity, 1e-8)
			case "message":
				require.Equal(t, 1., c.Opacity)
			}
		}
		require.Equal(t, 1, count)
	}
}
