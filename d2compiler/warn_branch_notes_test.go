package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
)

func TestBranchNoteWarnings(t *testing.T) {
	t.Parallel()
	const source = `shape: sequence-diagram
Shop; Bank
Decision: {
  shape: edge-group {branched: true}
  Approved: {
    Bank -> Shop: OK
    Shop.status: Order accepted {shape: page}
  }
  Denied: {
    Bank -> Shop: No funds
    Shop.status: Order rejected {shape: page}
  }
}
`
	report, err := d2compiler.Validate("order.d2", strings.NewReader(source), nil)
	require.NoError(t, err)
	require.True(t, report.Valid)
	require.Len(t, report.Diagnostics, 1)
	w := report.Diagnostics[0]
	require.Equal(t, "warning", w.Severity)
	require.Equal(t, "reused-branch-note", w.Code)
	require.Equal(t, "order.d2", w.File)
	require.Equal(t, 11, w.Line)
	require.Equal(t, 5, w.Column)
	require.Contains(t, w.Message, "order.d2:7:5")
	require.Contains(t, w.Message, "Approved")
	require.Contains(t, w.Message, "Shop.status")
	require.Contains(t, w.Message, "distinct note ID")

	for _, before := range []string{
		"Shop.status.style.stroke: tomato",
		"Shop.status -> Bank: {style.stroke: red}; (Shop.status -> Bank)[0]: null",
	} {
		report, err := d2compiler.Validate("order.d2", strings.NewReader(before+"\n"+source), nil)
		require.NoError(t, err)
		require.True(t, report.Valid, "%+v", report.Diagnostics)
		require.Len(t, report.Diagnostics, 1)
		require.Equal(t, 12, report.Diagnostics[0].Line)
		require.Contains(t, report.Diagnostics[0].Message, "order.d2:8:5")
	}

	report, err = d2compiler.Validate("order.d2", strings.NewReader(`shape: sequence-diagram
f: {shape: edge-group; Shop.status: OK {shape: page}}
g: {shape: edge-group; Shop.status: Updated {shape: page}}
`), nil)
	require.NoError(t, err)
	require.Empty(t, report.Diagnostics)

	const prefix = "classes.memo.shape: page\nshape: sequence-diagram\nShop; Bank\nDecision: {shape: edge-group {branched: true}; "
	for _, tc := range []struct {
		name, body string
		count      int
	}{
		{"fresh ID", "yes: {Shop.status: OK {shape: page}}; no: {Shop.error: Denied {shape: page}}", 0},
		{"style", "yes: {Shop.status: OK {shape: page}}; no: {Shop.status.style.stroke: red}", 0},
		{"style map", "yes: {Shop.status: OK {shape: page}}; no: {Shop.status: {style.stroke: red}}", 0},
		{"label", "yes: {Shop.status: OK {shape: page}}; no: {Shop.status.label: Denied}", 0},
		{"scalar", "yes: {Shop.status: OK {shape: page}}; no: {Shop.status: Denied}", 0},
		{"same branch", "yes: {Shop.status: OK {shape: page}; Shop.status: Updated {shape: page}}", 0},
		{"event", "yes: {Shop.status: OK {shape: circle}}; no: {Shop.status: Denied {shape: circle}}", 0},
		{"label map", "yes: {Shop.status: OK {shape: page}}; no: {Shop.status: {shape: page; label: Denied}}", 1},
		{"class", "yes: {Shop.status: OK {class: memo}}; no: {Shop.status: Denied {class: memo}}", 1},
		{"dotted", "yes.Shop.status: OK {shape: page}; no.Shop.status: Denied {shape: page}", 1},
		{"nested", "yes: {f: {shape: edge-group; Shop.status: OK {shape: page}}}; no: {Shop.status: Denied {shape: page}}", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := d2compiler.Validate("review.d2", strings.NewReader(prefix+tc.body+"}"), nil)
			require.NoError(t, err)
			require.True(t, report.Valid, "%+v", report.Diagnostics)
			require.Len(t, report.Diagnostics, tc.count)
		})
	}
}
