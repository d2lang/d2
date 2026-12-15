package d2lib

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSequenceSpokenParticipants(t *testing.T) {
	t.Parallel()
	const source = `shape: sequence-diagram
east: US East {shape: actor-group; db: Database; client: App}
west: US West {shape: actor-group; db: Database}
east.client -> east.db: Write
east.db -> west.db: Replicate
west.db -> east.db: ACK`
	d, _, _ := sequenceAtWidth(t, source, CompileOptions{Title: "Sync"})
	require.Equal(t, "App sends “Write” to Database (US East). Database (US East) sends “Replicate” to Database (US West). Database (US West) sends “ACK” to Database (US East).", d.SequenceDescription)

	d, _, _ = sequenceAtWidth(t, `shape: sequence-diagram
east: East {shape: actor-group; shop: Shop {shape: actor-group; db: DB}}
west: West {shape: actor-group; shop: Shop {shape: actor-group; db: DB}}
east.shop.db -- east.shop.db: Waiting for cache
west.shop.db <- east.shop.db: Update`, CompileOptions{Title: "Sync"})
	require.Equal(t, "DB (East / Shop) waits for cache. DB (East / Shop) sends “Update” to DB (West / Shop).", d.SequenceDescription)
}

func TestSequenceSpokenPhrases(t *testing.T) {
	t.Parallel()
	const source = `shape: sequence-diagram
result: {
  shape: edge-group {branched: true}
  ok: If approved {Bank -> Shop: Receipt}
  slow: Else if pending {Bank -- Bank: Waiting for cache}
  no: Else {Bank -> Shop: Retry}
}
Bank -- Shop: Waiting until noon`
	d, _, _ := sequenceAtWidth(t, source, CompileOptions{Title: "Checkout"})
	require.Equal(t, "If approved, Bank sends “Receipt” to Shop. Else if pending, Bank waits for cache. Otherwise, Bank sends “Retry” to Shop. After the decision, wait until noon.", d.SequenceDescription)

	d, _, _ = sequenceAtWidth(t, `shape: sequence-diagram
choice: {
  shape: edge-group {branched: true}
  a: "[if   User == owners[0]]" {A -> B: Read}
  b: IfReady {A -> B: Write}
  c: When cached {A -- B: Wait 2s}
}`, CompileOptions{Title: "Sync"})
	require.Equal(t, "If User == owners[0], A sends “Read” to B. If IfReady, A sends “Write” to B. When cached, wait 2s.", d.SequenceDescription)

	d, _, _ = sequenceAtWidth(t, `shape: sequence-diagram
App -- API: Waiting 2 seconds.
API -- API: Waiting for cache
API -> App: Waiting for cache`, CompileOptions{Title: "Cache"})
	require.Equal(t, "Wait 2 seconds. API waits for cache. API sends “Waiting for cache” to App.", d.SequenceDescription)
}
