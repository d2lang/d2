//go:build js && wasm

package d2wasm

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestPortCompletions(t *testing.T) {
	call := wrapWASMCall(GetCompletions)
	defer call.Release()
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"📦.events.shape: port {side: |}", []string{"auto", "left", "right", "top", "bottom"}},
		{"📦.events.shape: port {marker: |}", []string{"square", "tab", "none"}},
		{"📦 -> api.|\napi.\"billing.v2\".shape: port\napi.worker", []string{`"billing.v2"`}},
	} {
		before, after, _ := strings.Cut(tc.source, "|")
		column := len(utf16.Encode([]rune(before)))
		raw := call.Invoke(before+after, 0, column).String()
		var response struct {
			Data  CompletionResponse `json:"data"`
			Error *WASMError         `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &response); err != nil || response.Error != nil {
			t.Fatalf("getCompletions(%q): %v, %v", tc.source, err, response.Error)
		}
		var got []string
		for _, item := range response.Data.Items {
			got = append(got, item["insertText"].(string))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("getCompletions(%q) inserts %q, want %q", tc.source, got, tc.want)
		}
	}
}
