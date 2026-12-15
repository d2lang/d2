package d2compiler_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestSequenceNestedBranchNumbers(t *testing.T) {
	g := compileSequence(t, `shape: sequence-diagram
a; b
classes.alternatives.shape: edge-group {branched: true; numbered: true}
a -> b: Start
outer: {
 class: alternatives
 hit: {
  first: {shape: edge-group; b -> a: One}
  inner: {
   class: alternatives
   empty: {}
   pause: {a -- b: Wait}
   long: {a -> b: Two; b -> a: Three}
   short: {a -> b: Four}
  }
  b -> a: End hit
 }
 miss: {b -> a: Miss}
}
second: {class: alternatives; yes: {a -> b}; no: {b -> a}}
a -> b: Done`)
	want := []string{"1", "2a", "", "3a.c", "4a.c", "3a.d", "5a", "2b", "6a", "6b", "7"}
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var roundtrip d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(data, &roundtrip))
	require.Len(t, roundtrip.Edges, len(want))
	require.Len(t, g.Edges, len(want))
	for i, e := range g.Edges {
		require.Equal(t, want[i], e.SequenceOrdinal(), e.Label.Value)
		require.Equal(t, want[i], roundtrip.Edges[i].SequenceOrdinal())
		require.Equal(t, e.SequenceNumber, roundtrip.Edges[i].SequenceNumber)
	}
}

func TestSequenceManyBranchNumbers(t *testing.T) {
	var src strings.Builder
	src.WriteString("shape: sequence-diagram\na; b\nf: {shape: edge-group {branched: true; numbered: true}\n")
	for i := range 27 {
		fmt.Fprintf(&src, "arm%d: {a -> b}\n", i)
	}
	src.WriteString("}\na -> b")
	g := compileSequence(t, src.String())
	require.Equal(t, "1z", g.Edges[25].SequenceOrdinal())
	require.Equal(t, "1aa", g.Edges[26].SequenceOrdinal())
	require.Equal(t, "2", g.Edges[27].SequenceOrdinal())
}

func TestSequenceBranchNumberOptions(t *testing.T) {
	const source = `shape: sequence-diagram
a; b
result: {shape: edge-group {branched: true}; yes: {a -> b}; no: {b -> a}}
`
	_, _, err := d2compiler.Compile("", strings.NewReader(source+"result.shape.numbered: tinted"), nil)
	require.ErrorContains(t, err, "edge-group shape.numbered must be true or false")
	for _, option := range []string{"result.shape.numbered: false", "*.shape.numbered: tinted"} {
		g := compileSequence(t, source+option)
		require.Equal(t, "2", g.Edges[1].SequenceOrdinal())
	}
}
