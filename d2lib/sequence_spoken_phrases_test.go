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

func TestSequenceSpokenEndpointLabels(t *testing.T) {
	t.Parallel()
	const src = `shape: sequence-diagram
result: Signed in? {
  shape: edge-group {branched: true}
  no: No {API -> App: Denied {target-arrowhead: 401}}
  yes: Yes {App <- API: Denied {source-arrowhead: 403}}
}`
	d, _, _ := sequenceAtWidth(t, src, CompileOptions{Title: "Auth"})
	require.Equal(t, "Signed in? If no, API sends “Denied” to App (receiver label “401”). If yes, API sends “Denied” to App (receiver label “403”).", d.SequenceDescription)
	for _, msg := range []string{
		"App -> API: Check {source-arrowhead: 10:01; target-arrowhead: 10:02}",
		"API <- App: Check {source-arrowhead: 10:02; target-arrowhead: 10:01}",
	} {
		d, _, _ = sequenceAtWidth(t, "shape: sequence-diagram\n"+msg, CompileOptions{Title: "Auth"})
		require.Equal(t, "App sends “Check” to API (sender label “10:01”, receiver label “10:02”).", d.SequenceDescription)
	}
	d, _, _ = sequenceAtWidth(t, `shape: sequence-diagram
App -- API: Wait {source-arrowhead: 10:01; target-arrowhead: 10:02}
API -> App: Done {source-arrowhead: "   "; target-arrowhead: 200}`, CompileOptions{Title: "Progress"})
	require.Equal(t, "Wait (App label “10:01”, API label “10:02”). API sends “Done” to App (receiver label “200”).", d.SequenceDescription)
}
