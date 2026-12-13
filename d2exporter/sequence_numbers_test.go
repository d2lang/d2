package d2exporter_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestSequenceSharedRowKeepsIndividualInlineNumbers(t *testing.T) {
	const input = `shape: sequence-diagram {numbered: true}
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
