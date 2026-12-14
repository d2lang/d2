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
	const want = "Shop sends “Authorize $40” to Bank. Wait 2 seconds. If approved, Bank sends “Hold H7” to Shop. If declined, Bank sends “Try again” to Shop."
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
	require.Regexp(t, `aria-labelledby="([^" ]+)-title" aria-describedby="([^" ]+)-desc"`, string(doc))
	for _, override := range []string{"render", "diagram"} {
		opts := &d2svg.RenderOpts{}
		if override == "render" {
			opts.Description = "Custom"
		} else {
			restored.Description = "Custom"
		}
		doc, err = d2svg.Render(&restored, opts)
		require.NoError(t, err)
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
		{"wait", "A -- A: Wait 2 seconds.", "Wait 2 seconds."},
		{"lost", "A <- B: 201 {source-arrowhead.shape: cross; width: 90}", "B sends “201” but it never reaches A."},
		{"activation", "A -> B.run: Start\nB.run -> A: Done", "A sends “Start” to B. B sends “Done” to A."},
		{"checkpoint", "A -> B: Start\nagain: {shape: sequence-diagram-checkpoint}\nB -> A: Done", "A sends “Start” to B. B sends “Done” to A."},
		{"hidden", "A -> B: secret {style.opacity: 0}", ""},
		{"event", "A -> B: Start\nB.status: Ready {shape: diamond}", ""},
		{"payload", "A -> B: |md **Hello** |", ""},
		{"empty", "A -> B", ""},
		{"in flight", "A; B; C\nA -> B: Fresh {height: 160; vertical-gap: -100}\nC -> B: Cached {height: 40}", ""},
		{"simultaneous", "A -> B: X {vertical-gap: 0}\nC -> D: Y", ""},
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
