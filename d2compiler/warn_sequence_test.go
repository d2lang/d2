package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
)

func TestReusedSequenceEvent(t *testing.T) {
	t.Parallel()
	const first = "shape: sequence-diagram\nAPI.status: Queued {shape: diamond}\n"
	const change = "API.status: Processed {shape: diamond}"
	for _, tc := range []struct {
		name, between, last string
		warn                bool
	}{
		{"message", "client -> API: Check", change, true},
		{"event", "API.check: Check {shape: circle}", change, true},
		{"note", "API.note: Checking {shape: page}", change, true},
		{"inline", "client -> API: Check", "API.status: {label: Processed; shape: diamond}", true},
		{"repeat", "client -> API: Check", "API.status: Queued {shape: diamond}", false},
		{"override", "client -> API: Check", "API.status.label: Processed", false},
		{"separate", "client -> API: Check", "API.done: Processed {shape: diamond}", false},
		{"adjacent", "", change, false},
		{"style", "API.status.style.stroke: red", change, false},
		{"removed", "client -> API: Check; (client -> API)[0]: null", change, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := d2compiler.Validate("job.d2", strings.NewReader(first+tc.between+"\n"+tc.last+"\nAPI -> client: Ready"), nil)
			require.NoError(t, err)
			require.True(t, r.Valid, "%+v", r.Diagnostics)
			if !tc.warn {
				require.Empty(t, r.Diagnostics)
				return
			}
			require.Len(t, r.Diagnostics, 1)
			w := r.Diagnostics[0]
			require.Equal(t, "reused-sequence-event", w.Code)
			require.Equal(t, 4, w.Line)
			require.Contains(t, w.Message, "job.d2:2:1")
			require.Contains(t, w.Message, "API.status")
		})
	}
}

func TestReusedBranchSpan(t *testing.T) {
	t.Parallel()
	const call = "API -> DB.write: Save; DB.write -> API: OK"
	for _, tc := range []struct {
		name, before, first, second, after string
		warn                               bool
	}{
		{"pairs", "", call, call, "", true},
		{"reverse", "", "DB.write <- API; API <- DB.write", call, "", true},
		{"nested frame", "", "work: {shape: edge-group; " + call + "}", call, "", true},
		{"separate", "", call, "API -> DB.log; DB.log -> API", "", false},
		{"declared", "DB.write", call, call, "", false},
		{"opens before", "App -> DB.write", call, call, "", false},
		{"ends later", "", call, call, "DB.write -> App", false},
		{"another peer", "", call, "API -> DB.write; DB.write -> App", "", false},
		{"incomplete", "", call, "API -> DB.write", "", false},
		{"one arm", "", call + "; " + call, "App -> API", "", false},
		{"wait", "", call, "API -- DB.write; DB.write -> API", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "shape: sequence-diagram\nApp; API; DB\n" + tc.before + "\noutcome: {shape: edge-group {branched: true}\n  yes: {" + tc.first + "}\n  no: {" + tc.second + "}\n}\n" + tc.after
			r, err := d2compiler.Validate("save.d2", strings.NewReader(src), nil)
			require.NoError(t, err)
			require.True(t, r.Valid, "%+v", r.Diagnostics)
			if !tc.warn {
				require.Empty(t, r.Diagnostics)
				return
			}
			require.Len(t, r.Diagnostics, 1)
			w := r.Diagnostics[0]
			require.Equal(t, "reused-branch-span", w.Code)
			require.Equal(t, 6, w.Line)
			require.Contains(t, w.Message, "save.d2:5:")
			require.Contains(t, w.Message, "DB.write")
		})
	}
}
