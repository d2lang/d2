package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
)

func TestSequenceQualifiedItems(t *testing.T) {
	t.Parallel()
	const header = `shape: sequence-diagram
Shop -> Bank: Pay
result: Payment {
  shape: edge-group {branched: true; numbered: true}
  yes: Approved
  no: Declined
}
`
	const first = `result.yes.Bank.paid: Settled {shape: diamond}
result.yes.Bank -> result.yes.Shop: Receipt
result.no.Bank.failed: Refused {shape: diamond}
result.no.Bank -> result.no.Shop: Retry
`
	g := compileSequence(t, header+first+`Bank -> Shop: Status
result.yes.Bank.paid.style.fill: red`)
	check := func(g *d2graph.Graph) {
		settled, refused := sequenceObject(t, g, "Bank.paid"), sequenceObject(t, g, "Bank.failed")
		require.Equal(t, "red", settled.Style.Fill.Value)
		rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{settled, refused}, nil, nil)
		require.Len(t, rows, 6)
		require.Nil(t, rows[0].Frame)
		require.Nil(t, rows[5].Frame)
		for i, branch := range []string{"result.yes", "result.no"} {
			event, message := rows[1+2*i], rows[2+2*i]
			require.Same(t, []*d2graph.Object{settled, refused}[i], event.Object)
			require.Same(t, sequenceObject(t, g, branch), event.Frame)
			require.Same(t, event.Frame, message.Frame)
			require.Equal(t, []string{"2a", "2b"}[i], message.Edge.SequenceOrdinal())
		}
	}
	check(g)
	data, err := d2graph.SerializeGraph(g)
	require.NoError(t, err)
	restored := d2graph.NewGraph()
	require.NoError(t, d2graph.DeserializeGraph(data, restored))
	check(restored)

	_, _, err = d2compiler.Compile("event.d2", strings.NewReader(header+first+`result.yes.Shop.extra: Late {shape: page}`), nil)
	require.ErrorContains(t, err, "branch result.yes must be consecutive")
}

func TestSequenceQualifiedNestedItems(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `flow: {
  shape: sequence-diagram
  Shop
  team: {shape: actor-group; Bank}
  result: {
    shape: edge-group {branched: true}
    yes: {work: {shape: edge-group}}
    no: {}
    yes.work.Shop.note: Reserved {shape: page}
    yes.work.team.Bank.note.shape: page
  }
  result.yes.work.team.Bank.again: {shape: actor}
  result.no.team.Bank.job.fail: Refused {shape: diamond}
  Shop.final: Done {shape: page}
}`)
	var events []*d2graph.Object
	for _, id := range []string{"Shop.note", "team.Bank.note", "team.Bank.again", "team.Bank.job.fail", "Shop.final"} {
		events = append(events, sequenceObject(t, g, "flow."+id))
	}
	rows := d2graph.SequenceTimeline(nil, events, nil, nil)
	require.Len(t, rows, 5)
	require.True(t, events[1].SequenceNoteContinuation)
	for _, row := range rows[:3] {
		require.Same(t, sequenceObject(t, g, "flow.result.yes.work"), row.Frame)
	}
	require.Same(t, sequenceObject(t, g, "flow.result.no"), rows[3].Frame)
	require.Nil(t, rows[4].Frame)
}

func TestSequenceParentRelativeItemKeepsLexicalFrame(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
f: {
  shape: edge-group
  Bank -> Shop: First
  _.g.yes.Bank.status: Pending {shape: diamond}
  _.g.yes.Bank -> _.g.yes.Shop: Second
}
g: {shape: edge-group {branched: true}; yes: Yes; no: No}`)
	event := sequenceObject(t, g, "Bank.status")
	rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{event}, nil, nil)
	require.Len(t, rows, 3)
	require.Same(t, event, rows[1].Object)
	for _, row := range rows {
		require.Same(t, sequenceObject(t, g, "f"), row.Frame)
	}
}
