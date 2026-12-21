package d2lib

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestSequenceAccessibleDescription(t *testing.T) {
	const src = `vars.d2-config.title: Card check
shape: sequence-diagram
shop: Shop
bank: Bank
shop -> bank: Authorize $40
shop -- bank: 2 seconds
result: Result {
  shape: edge-group {branched: true}
  ok: Approved {shop <- bank: Hold H7}
  no: Declined {bank -> shop: Try again}
}`
	const want = "Shop sends “Authorize $40” to Bank. Wait 2 seconds. Result. If approved, Bank sends “Hold H7” to Shop. If declined, Bank sends “Try again” to Shop."
	d, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	require.Equal(t, want, d.SequenceDescription)
	data, err := json.Marshal(d)
	require.NoError(t, err)
	var restored d2target.Diagram
	require.NoError(t, json.Unmarshal(data, &restored))
	doc, err := d2svg.Render(&restored, nil)
	require.NoError(t, err)
	require.Contains(t, string(doc), ">Card check</title>")
	require.Contains(t, string(doc), ">"+want+"</desc>")
	const accessibleRefs = `aria-labelledby="[^" ]+-title" aria-describedby="[^" ]+-desc"`
	require.Regexp(t, accessibleRefs, string(doc))
	for _, override := range []string{"render", "diagram"} {
		opts := &d2svg.RenderOpts{}
		if override == "render" {
			opts.Description = "Custom"
		} else {
			restored.Description = "Custom"
		}
		doc, err = d2svg.Render(&restored, opts)
		require.NoError(t, err)
		require.Regexp(t, accessibleRefs, string(doc))
		require.Contains(t, string(doc), ">Custom</desc>")
		require.NotContains(t, string(doc), want)
	}
	d, _, _ = sequenceAtWidth(t, src+"\nvars.d2-config.description: User supplied", CompileOptions{})
	require.Empty(t, d.SequenceDescription)
	require.Equal(t, "User supplied", d.Config.Description)
}

func TestSequenceReadingOrder(t *testing.T) {
	const prefix = "shape: sequence-diagram\n"
	for _, tc := range []struct{ name, src, want string }{
		{"self", "A -> A: Check", "A sends “Check” to itself."},
		{"local wait", "A -- A: Wait 2 seconds.", "A waits 2 seconds."},
		{"local wait on client", "C: Client\nC -> Server: Ping\nC -- C: 2 seconds\nServer -> C: Pong", "Client sends “Ping” to Server. Client waits 2 seconds. Server sends “Pong” to Client."},
		{"local wait on server", "Client -> Server: Ping\nServer -- Server: 2 seconds\nServer -> Client: Pong", "Client sends “Ping” to Server. Server waits 2 seconds. Server sends “Pong” to Client."},
		{"wait in a branch", "r: {shape: edge-group {branched: true}; slow: Busy {A -- A: wait 2s; A -> B: Retry}}", "If busy, A waits 2s, then A sends “Retry” to B."},
		{"shared wait", "A -- B: Wait 2 seconds.", "Wait 2 seconds."},
		{"lost", "A <- B: 201 {source-arrowhead.shape: cross; width: 90}", "B sends “201” but it never reaches A."},
		{"activation", "A -> B.run: Start\nB.run -> A: Done", "A sends “Start” to B. B sends “Done” to A."},
		{"checkpoint", "A -> B: Start\nagain: {shape: sequence-diagram-checkpoint}\nB -> A: Done", "A sends “Start” to B. B sends “Done” to A."},
		{"hidden", "A -> B: secret {style.opacity: 0}", ""},
		{"event", "A -> B: Start\nB.status: Ready {shape: diamond}", ""},
		{"payload", "A -> B: |md **Hello** |", ""},
		{"empty", "A -> B", ""},
		{"separate bracket pairs", `f: {shape: edge-group {branched: true}; yes: "[User] == owners[0]" {A -> B: Done}}`, "If [User] == owners[0], A sends “Done” to B."},
		{"nested decisions", `f: {shape: edge-group {branched: true}; ok: {g: {shape: edge-group {branched: true}; yes: {A -> B: Done}}}}`, ""},
		{"consecutive decisions", `f: {shape: edge-group {branched: true}; ok: Approved {A -> B: Send}; no: Declined {A -> B: Log}}
g: {shape: edge-group {branched: true}; retry: HTTP429 {B -> A: Retry}}`, "If approved, A sends “Send” to B. If declined, A sends “Log” to B. The paths rejoin. If HTTP429, B sends “Retry” to A."},
		{"in flight", "A; B; C\nA -> B: Fresh {height: 160; vertical-gap: -100}\nC -> B: Cached {height: 40}", ""},
		{"simultaneous", "A -> B: X {vertical-gap: 0}\nC -> D: Y", ""},
		{"zero height spelling", "A -> B: X {height: 00; vertical-gap: 0}\nC -> D: Y", ""},
		{"wait stays flat", "A -- B: 2s {height: 40; vertical-gap: 0}\nC -> D: Y", ""},
		{"after self-call", "A -> A: Check {vertical-gap: 0}\nC -> D: Y", "A sends “Check” to itself. C sends “Y” to D."},
		{"after receipt", "A -> B: Start {height: 40; vertical-gap: 0}\nB -> A: ACK", "A sends “Start” to B. B sends “ACK” to A."},
		{"bidirectional", "A <-> B: Sync", ""},
		{"long", strings.Repeat("A -> B: Check\n", 13), ""},
		{"verbose", "A -> B: " + strings.Repeat("x", 600), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, _ := sequenceAtWidth(t, prefix+tc.src, CompileOptions{Title: "A & B"})
			require.Equal(t, tc.want, d.SequenceDescription)
		})
	}
	for _, src := range []string{"A -> B: Example", prefix + "A -> B: Example"} {
		d, _, _ := sequenceAtWidth(t, src, CompileOptions{})
		require.Empty(t, d.SequenceDescription)
	}
}

func TestSequenceSpokenChoices(t *testing.T) {
	const src = `shape: sequence-diagram
vars.d2-config.title: Owner check
check: Owner {
  shape: edge-group {branched: true; numbered: true}
  yes: User == owners[0] {
    API -> Vault: Unlock
    Vault -> API: Key
  }
  no: Otherwise {
    API -> Vault: Log denial
  }
}
API -> Vault: Close`
	d, _, _ := sequenceAtWidth(t, src, CompileOptions{})
	require.Equal(t, "Owner. If User == owners[0], API sends “Unlock” to Vault, then Vault sends “Key” to API. Otherwise, API sends “Log denial” to Vault. After either outcome, API sends “Close” to Vault.", d.SequenceDescription)
	d, _, _ = sequenceAtWidth(t, src+"\nvars.d2-config.description: Check ownership", CompileOptions{})
	require.Empty(t, d.SequenceDescription)
	require.Equal(t, "Check ownership", d.Config.Description)

	d, _, _ = sequenceAtWidth(t, `shape: sequence-diagram
result: {
  shape: edge-group {branched: true}
  ok: API {A -> B: Done}
  slow: IsPending {A -- B: Wait 1s; work: {shape: edge-group; A -> B: Retry}}
  no: "[Status[1] == 403]" {A -> B: Log; A -- B: Wait 2s}
}
A -- B: Wait 5s`, CompileOptions{Title: "Status"})
	require.Equal(t, "If API, A sends “Done” to B. If IsPending, wait 1s, then A sends “Retry” to B. If Status[1] == 403, A sends “Log” to B, then wait 2s. After the decision, wait 5s.", d.SequenceDescription)
}

func TestSequenceDecisionTitles(t *testing.T) {
	const src = `shape: sequence-diagram
Shop -> Bank: Verify
result: Card valid? {
  shape: edge-group {branched: true}
  approved: Yes {Bank -> Shop: Accept}
  declined: No {Bank -> Shop: Decline}
}
internal: {
  label: PIN correct?
  shape: edge-group {branched: true}
  yes: Yes {Bank -> Shop: Unlock}
  no: No {Bank -> Shop: Retry}
}`
	compile := func(source string) string {
		t.Helper()
		d, _, _ := sequenceAtWidth(t, source, CompileOptions{Title: "Checkout"})
		return d.SequenceDescription
	}
	const want = "Shop sends “Verify” to Bank. Card valid? If yes, Bank sends “Accept” to Shop. If no, Bank sends “Decline” to Shop. The paths rejoin. PIN correct? If yes, Bank sends “Unlock” to Shop. If no, Bank sends “Retry” to Shop."
	require.Equal(t, want, compile(src))
	for _, title := range []string{"result", "カードは有効？", ""} {
		spoken := title
		if title == "result" {
			spoken += "."
		}
		require.Equal(t, strings.Replace(want, "Card valid? If", strings.TrimSpace(spoken+" If"), 1), compile(strings.Replace(src, "Card valid?", title, 1)))
	}
	require.Empty(t, compile(strings.Replace(src, "Card valid?", strings.Repeat("x", 600), 1)))
}
