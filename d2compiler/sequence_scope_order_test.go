package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestSequenceExplicitBranchEndpoints(t *testing.T) {
	t.Parallel()
	const header = `shape: sequence-diagram
Shop; Bank
result: Payment {
  shape: edge-group {branched: true; numbered: true}
  approved: Approved
  declined: Declined
}
`
	const qualified = `result.approved.Bank -> result.approved.Shop: Receipt
result.declined.Bank -> result.declined.Shop: Retry
`
	const scoped = `result.approved.(Bank -> Shop): Receipt
result.declined.(Bank -> Shop): Retry
`
	g := compileSequence(t, header+qualified+"result.approved.(Bank -> Shop)[0].style.stroke: red")
	ref := compileSequence(t, header+scoped)
	require.Len(t, g.Edges, 2)
	for i, name := range []string{"result.approved", "result.declined"} {
		require.Same(t, sequenceObject(t, g, name), g.Edges[i].GetGroup())
		require.Equal(t, ref.Edges[i].AbsID(), g.Edges[i].AbsID())
		require.Equal(t, ref.Edges[i].SequenceOrdinal(), g.Edges[i].SequenceOrdinal())
	}
	require.Equal(t, "red", g.Edges[0].Style.Stroke.Value)
	require.Equal(t, "1a", g.Edges[0].SequenceOrdinal())
	require.Equal(t, "1b", g.Edges[1].SequenceOrdinal())

	_, _, err := d2compiler.Compile("scope.d2", strings.NewReader(header+qualified+"result.approved.Shop -> result.approved.Bank: Reopen"), nil)
	require.ErrorContains(t, err, "branch result.approved must be consecutive")
}

func TestSequenceQualifiedNestedFrames(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `flow: {
  shape: sequence-diagram
  A; B
  result: {
    shape: edge-group {branched: true; numbered: true}
    yes: {work: {shape: edge-group}}
    no: {}
    yes.work.A.read -> yes.work.A.write: Update
    no.A -> no.B: Stop
  }
  A -> B: Done
}`)
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	var roundtrip d2graph.Graph
	require.NoError(t, d2graph.DeserializeGraph(data, &roundtrip))
	for _, graph := range []*d2graph.Graph{g, &roundtrip} {
		require.Len(t, graph.Edges, 3)
		require.Same(t, sequenceObject(t, graph, "flow.result.yes.work"), graph.Edges[0].GetGroup())
		require.Same(t, sequenceObject(t, graph, "flow.result.no"), graph.Edges[1].GetGroup())
		require.Nil(t, graph.Edges[2].GetGroup())
		for i, want := range []string{"1a", "1b", "2"} {
			require.Equal(t, want, graph.Edges[i].SequenceOrdinal())
		}
	}
}

func TestSequenceBranchOrderAfterStyle(t *testing.T) {
	t.Parallel()
	const header = "shape: sequence-diagram\nShop; Bank\n"
	const style = "result.declined.style.font-color: red\n"
	const events = `Shop -> Bank: Pay
result: Payment {
  shape: edge-group {branched: true; numbered: true}
  approved: Approved {Bank -> Shop: Receipt}
  declined: Declined {Bank -> Shop: Retry}
}
Shop -> Bank: Close
`
	for _, src := range []string{header + style + events, header + events + style} {
		g := compileSequence(t, src)
		require.Len(t, g.Edges, 4)
		for i, want := range []string{"1", "2a", "2b", "3"} {
			require.Equal(t, want, g.Edges[i].SequenceOrdinal())
		}
	}
}

func TestSequenceEmptyBranchAfterStyle(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
A; B
result.blank.style.font-color: red
A -> B: Pay
result: {
  shape: edge-group {branched: true; numbered: true}
  approved: {B -> A: Paid}
  blank: {}
  declined: {B -> A: Retry}
}
A -> B: Close`)
	require.Len(t, g.Edges, 4)
	for i, want := range []string{"1", "2a", "2c", "3"} {
		require.Equal(t, want, g.Edges[i].SequenceOrdinal())
	}
}
