package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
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

func TestSequenceEventMetadataAndLifetime(t *testing.T) {
	t.Parallel()
	const header = `shape: sequence-diagram
Queue; Worker
Worker.ready.link: https://example.org/status
Worker.ready.style.fill: lightgreen
`
	g := compileSequence(t, header+`Queue -> Worker.create: Start
Worker.ready: Ready {shape: diamond}
Worker -> Queue: Done`)
	ready := sequenceObject(t, g, "Worker.ready")
	require.Equal(t, "https://example.org/status", ready.Link.Value)
	require.Equal(t, "lightgreen", ready.Style.Fill.Value)

	// Report invalid lifetimes at the declaration, even with earlier metadata.
	_, _, err := d2compiler.Compile("worker.d2", strings.NewReader(header+`Worker.ready.shape: diamond
Queue -> Worker.create: Start
Worker.ready: Ready`), nil)
	require.ErrorContains(t, err, "worker.d2:5:1: actor Worker is used before creation")

	_, _, err = d2compiler.Compile("worker.d2", strings.NewReader(header+`Queue -> Worker.delete: Stop
Worker.ready: Ready {shape: diamond}`), nil)
	require.ErrorContains(t, err, "worker.d2:6:1: actor Worker is used after deletion")
}

func TestSequenceEventMetadataBeforeBranch(t *testing.T) {
	t.Parallel()
	g := compileSequence(t, `shape: sequence-diagram
Client; API
result.no.API.limit.tooltip: Deadline
result.no.API.limit.style.fill: gold
Client -> API: Request
result: {
  shape: edge-group {branched: true}
  yes: Approved {API -> Client: Ready}
  no: Failed {API.limit: Timeout {shape: diamond}; API -> Client: Retry}
}`)
	item := sequenceObject(t, g, "API.limit")
	require.Equal(t, "Deadline", item.Tooltip.Value)
	rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{item}, nil, nil)
	require.Len(t, rows, 4)
	require.Same(t, item, rows[2].Object)
	require.Same(t, sequenceObject(t, g, "result.no"), rows[2].Frame)
}

func TestSequenceEventDeclarationOrder(t *testing.T) {
	t.Parallel()
	// The first actual declaration sets the row, even if a later key edits its caption.
	for _, tc := range []struct{ setting, declaration string }{
		{"tooltip: Deadline", "class: marker"},
		{"label.near: bottom-center", "shape: diamond"},
		{"label: {near: bottom-center}", "label: Timeout"},
		{"width: 130", "label: Timeout {near: bottom-center}"},
		{"height: 90", "shape: diamond"},
		{"shape.fit: contain", "shape: image {src: ./icon.png}"},
		{"shape: {fit: contain}", "shape: image {src: ./icon.png}"},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			g := compileSequence(t, `shape: sequence-diagram
classes.marker.shape: diamond
App; API
API.limit.`+tc.setting+`
App -> API: Request
API.limit.`+tc.declaration+`
API -> App: Retry
API.limit: Timeout {class: marker}`)
			item := sequenceObject(t, g, "API.limit")
			rows := d2graph.SequenceTimeline(g.Edges, []*d2graph.Object{item}, nil, nil)
			require.Len(t, rows, 3)
			require.Same(t, item, rows[1].Object)
		})
	}
}
