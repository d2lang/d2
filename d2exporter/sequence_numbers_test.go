package d2exporter_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestSequenceSharedRowKeepsIndividualInlineNumbers(t *testing.T) {
	const input = `shape: sequence-diagram {numbered: inline}
Stock; Checkout; Risk
Checkout -> Stock: Check stock {vertical-gap: 0}
Checkout -> Risk: Check risk
`
	d, err := compile(t.Context(), input+strings.Repeat("Risk -> Checkout: Done\n", 98))
	require.NoError(t, err)
	var messages []d2target.Connection
	for _, c := range d.Connections {
		if c.SequenceRole == "message" {
			messages = append(messages, c)
		}
	}
	require.Len(t, messages, 100)
	require.Equal(t, messages[0].Route[0].Y, messages[1].Route[0].Y)
	for i, c := range messages {
		require.Equal(t, i+1, c.SequenceNumber)
		require.NotContains(t, c.Label, fmt.Sprintf("%d. ", i+1))
	}
	svg, err := d2svg.Render(d, nil)
	require.NoError(t, err)
	for _, caption := range []string{"1. Check stock", "2. Check risk", "100. Done"} {
		require.Contains(t, string(svg), ">"+caption+"</text>")
	}
}

func TestSequenceNumberStyles(t *testing.T) {
	const messages = `
client -> api: Send
client -- api: Next morning
client <- api: Ready {style.stroke-dash: 3}
client -> api: |md **Read**|
api -> client: |json {"ok": true}|
client -> api: |latex x^2|
api -> client
`
	for _, tc := range []struct {
		option                  string
		solid, outlined, tinted int
	}{
		{"", 5, 1, 0}, {"true", 5, 1, 0}, {"paired", 5, 1, 0},
		{"filled", 6, 0, 0}, {"tinted", 0, 0, 6},
		{"inline", 0, 0, 0}, {"false", 0, 0, 0},
	} {
		t.Run(tc.option, func(t *testing.T) {
			src := "shape: sequence-diagram"
			if tc.option != "" {
				src += " {numbered: " + tc.option + "}"
			}
			d, err := compile(t.Context(), src+messages)
			require.NoError(t, err)
			out, err := d2svg.Render(d, nil)
			require.NoError(t, err)
			svg := string(out)
			require.Equal(t, tc.solid, strings.Count(svg, `class="sequence-number fill-B1"`))
			require.Equal(t, tc.outlined, strings.Count(svg, `class="sequence-number stroke-B1 fill-N7"`))
			require.Equal(t, tc.tinted, strings.Count(svg, `class="sequence-number fill-N7"`))
			require.Equal(t, tc.tinted, strings.Count(svg, `style="fill-opacity:0.18"`))
			require.Contains(t, svg, ">Next morning</text>")
			switch tc.option {
			case "inline":
				require.Contains(t, svg, ">2. Ready</text>")
			case "false":
				require.Contains(t, svg, ">Ready</text>")
				require.NotContains(t, svg, ">6</text>")
			default:
				require.Contains(t, svg, ">Ready</text>")
				for n := 1; n <= 6; n++ {
					require.Equal(t, 1, strings.Count(svg, fmt.Sprintf(">%d</text>", n)))
				}
			}
		})
	}
}

func TestSequenceBranchNumbers(t *testing.T) {
	const source = `
Shop; Bank; Buyer
Shop -> Bank: Pay
result: Payment {
 shape: edge-group {branched: true; numbered: true}
 accepted: Accepted {Bank -> Shop: Charge; Shop -> Buyer: |md **Receipt**|}
 failed: Declined {Bank -> Shop: |json {"reason": "late"}|; Shop -- Buyer: Wait; Shop -> Buyer}
}
Shop -> Bank: Disconnect
`
	messages := func(src string) (*d2target.Diagram, []d2target.Connection) {
		t.Helper()
		d, err := compile(t.Context(), src)
		require.NoError(t, err)
		var out []d2target.Connection
		for _, c := range d.Connections {
			if c.SequenceRole == "message" {
				out = append(out, c)
			}
		}
		require.Len(t, out, 7)
		return d, out
	}
	_, linear := messages("shape: sequence-diagram" + strings.Replace(source, "; numbered: true", "", 1))
	for _, style := range []string{"paired", "inline", "filled", "tinted", "false"} {
		t.Run(style, func(t *testing.T) {
			d, edges := messages("shape: sequence-diagram {numbered: " + style + "}" + source)
			svg, err := d2svg.Render(d, nil)
			require.NoError(t, err)
			if style == "paired" {
				encoded, err := json.Marshal(edges[3])
				require.NoError(t, err)
				require.Contains(t, string(encoded), `"sequenceNumber":4`)
				require.Contains(t, string(encoded), `"sequenceNumberText":"2b"`)
			}
			for i, want := range []string{"1", "2a", "3a", "2b", "", "3b", "4"} {
				edge := edges[i]
				require.Equal(t, linear[i].ID, edge.ID)
				require.Equal(t, linear[i].Label, edge.Label)
				require.Empty(t, linear[i].SequenceNumberText)
				if style == "false" || want == "" {
					require.Zero(t, edge.SequenceNumber)
					require.Empty(t, edge.SequenceNumberText)
					require.Empty(t, edge.SequenceOrdinal())
					continue
				}
				require.Equal(t, linear[i].SequenceNumber, edge.SequenceNumber)
				require.Equal(t, want, edge.SequenceOrdinal())
				require.True(t, strings.HasPrefix(edge.PlainCaption(), want))
				if style == "inline" {
					require.Nil(t, edge.SequenceBadge())
					if edge.Language != "" {
						require.Equal(t, want+".", edge.RichNumber())
						require.Greater(t, edge.SequenceNumberWidth, d2target.SequenceNumberGap)
					}
				} else {
					badge := edge.SequenceBadge()
					require.NotNil(t, badge)
					require.Equal(t, want, badge.Text)
					require.GreaterOrEqual(t, edge.SequenceNumberWidth, int(badge.Width))
					require.Contains(t, string(svg), ">"+want+"</text>")
				}
			}
			if style == "inline" {
				require.Contains(t, string(svg), ">2a. Charge</text>")
				require.Contains(t, string(svg), ">3b</text>")
				require.Contains(t, string(svg), ">4. Disconnect</text>")
			}
		})
	}
}
