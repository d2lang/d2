package d2compiler_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2graph"
)

func TestSequenceEventStyleOrder(t *testing.T) {
	t.Parallel()
	const header = "shape: sequence-diagram\nClient; API\n"
	const style = "API.status.style.fill: gold\n"
	for _, kind := range []string{"diamond", "actor", "page"} {
		t.Run(kind, func(t *testing.T) {
			rows := "Client -> API: Request\nAPI.status: {shape: " + kind + "}\nAPI -> Client: Response\n"
			for _, input := range []string{style + rows, rows + style} {
				g := compileSequence(t, header+input)
				item := sequenceObject(t, g, "API.status")
				require.Equal(t, "gold", item.Style.Fill.Value)
				timeline := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{item}, nil, nil)
				require.Len(t, timeline, 3)
				require.Same(t, item, timeline[1].Object)
			}
		})
	}
}

func TestSequenceDottedEventOrder(t *testing.T) {
	t.Parallel()
	// A later caption edits the existing event. Its shape established the row.
	g := compileSequence(t, `shape: sequence-diagram
App; API
API.limit.style: {fill: gold}
App -> API: Request
API.limit.shape: diamond
API -> App: Retry
API.limit: Timeout`)
	item := sequenceObject(t, g, "API.limit")
	require.Equal(t, "gold", item.Style.Fill.Value)
	require.Equal(t, "Timeout", item.Label.Value)
	rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{item}, nil, nil)
	require.Len(t, rows, 3)
	require.Same(t, item, rows[1].Object)
}

func TestSequenceStyleBeforeCreate(t *testing.T) {
	t.Parallel()
	compileSequence(t, `shape: sequence-diagram
Queue; Worker
Worker.ready.style.fill: lightgreen
Queue -> Worker.create: Start
Worker.ready: Ready {shape: diamond}
Worker -> Queue: Done`)
}

func TestSequenceStyleBeforeBranch(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
Client; API
result.no.API.limit.style.fill: gold
Client -> API: Request
result: {
  shape: edge-group {branched: true}
  yes: Approved {API -> Client: Ready}
  no: Failed {API.limit: Timeout {shape: diamond}; API -> Client: Retry}
}`)
	item := sequenceObject(t, g, "API.limit")
	rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{item}, nil, nil)
	require.Len(t, rows, 4)
	require.Same(t, item, rows[2].Object)
	require.Same(t, sequenceObject(t, g, "result.no"), rows[2].Frame)
}
