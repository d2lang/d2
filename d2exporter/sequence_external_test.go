package d2exporter_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestSequenceExternalEdgesUseOriginalHeaders(t *testing.T) {
	t.Parallel()
	const source = `direction: right
checkout: {
  shape: sequence-diagram {numbered: true; mirrored: true}
  client: Client
  services: {shape: actor-group; api: API}
  client -> services.api.work: Request
  handling: {shape: edge-group {branched: true}; accepted: {
    worker -> _._._.queue: Schedule
    _._._.queue -> worker: Dispatch
  }}
  services.api.work -> client: Acknowledge
}
queue: Queue
billing: {shape: sequence-diagram; processor: Processor}
queue -> checkout.services.api: Deliver
checkout.services.api -> queue: Enqueue
checkout.services.api <-> billing.processor: Reconcile
`
	diagram, err := compile(context.Background(), source)
	require.NoError(t, err)

	headers := make(map[string]d2target.Shape)
	for _, shape := range diagram.Shapes {
		headers[shape.ID] = shape
	}
	expectHeader := func(id string, point *geo.Point) {
		t.Helper()
		header := headers[id]
		require.Equal(t, "actor", header.SequenceRole, id)
		dx := math.Abs(point.X - (float64(header.Pos.X) + float64(header.Width)/2))
		dy := math.Abs(point.Y - (float64(header.Pos.Y) + float64(header.Height)/2))
		require.LessOrEqual(t, dx, float64(header.Width)/2+1, id)
		require.LessOrEqual(t, dy, float64(header.Height)/2+1, id)
		require.True(t, dx >= float64(header.Width)/2-1 || dy >= float64(header.Height)/2-1,
			"route endpoint %v should touch the perimeter of %s", point, id)
	}
	messages := make(map[string]int)
	external := make(map[string][2]string)
	for _, edge := range diagram.Connections {
		switch edge.SequenceRole {
		case "message":
			messages[edge.Label] = edge.SequenceNumber
		case "":
			require.Zero(t, edge.SequenceNumber)
			require.GreaterOrEqual(t, len(edge.Route), 2)
			external[edge.Label] = [2]string{edge.Src, edge.Dst}
			if edge.Src != "queue" {
				expectHeader(edge.Src, edge.Route[0])
			}
			if edge.Dst != "queue" {
				expectHeader(edge.Dst, edge.Route[len(edge.Route)-1])
			}
		}
	}
	require.Equal(t, map[string]int{"Request": 1, "Acknowledge": 2}, messages)
	require.Equal(t, map[string][2]string{
		"Deliver":   {"queue", "checkout.services.api"},
		"Enqueue":   {"checkout.services.api", "queue"},
		"Reconcile": {"checkout.services.api", "billing.processor"},
		"Schedule":  {"checkout.worker", "queue"},
		"Dispatch":  {"queue", "checkout.worker"},
	}, external)
}
