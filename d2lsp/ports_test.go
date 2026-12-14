package d2lsp

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestPortCompletions(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"svc.api.shape: port\nsvc.api.shape.|", []string{"side: ", "marker: "}},
		{"svc: {api: {shape: port {side: |}}}", []string{"auto", "left", "right", "top", "bottom"}},
		{"svc: {api.shape: port}\nsvc.api.shape.marker: |", []string{"square", "tab", "none"}},
		{"svc: {shape: rectangle {marker: |}}", nil},
		{"svc.api.shape: port\nsvc.| -> worker", []string{"api"}},
		{"😀 -> SVC.|\nsvc: {api: HTTP {shape: port {marker: tab}}; queue; out.shape: port}", []string{"api", "out"}},
		{"svc: {db.read.shape: port; worker: {x -> _.db.|}}", []string{"read"}},
		{"svc.\"api.v2\".shape: port\nsvc.'shape'.shape: port\na -> b -> svc.|", []string{`"api.v2"`, "'shape'"}},
		{"svc.api.shape: port\nsvc.api.shape: rectangle\nsvc.|", nil},
		{"svc.api.shape: port\nsvc.api: null\nsvc.|", nil},
		{"svc.api.shape: port\nsvc: null\nsvc.new.shape: port\nsvc.|", []string{"new"}},
		{"svc.api.shape: port\nother.api.shape: port\nsvc.api.shape: port\nsvc.|", []string{"api"}},
		{"svc.api.shape: port\nlayers: {b: {svc.other.shape: port; x -> svc.|}}", []string{"other"}},
		{"svc.api.shape: port\nx -> svc: svc.|", nil},
	} {
		before, after, _ := strings.Cut(tc.source, "|")
		last := before[strings.LastIndexByte(before, '\n')+1:]
		items, err := GetCompletionItemsUTF16(before+after, strings.Count(before, "\n"), len(utf16.Encode([]rune(last))))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range items {
			got = append(got, item.InsertText)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.source, got, tc.want)
		}
	}
}

func TestPortShapeSuggestions(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{"api.shape:", false},
		{"svc.api.shape:", true},
		{"svc.shape: diamond\nsvc.api.shape:", true},
		{"svc.shape: oval\nsvc.api.shape:", false},
		{"layers: {board: {api.shape:", false},
		{"layers: {board: {svc.api.shape:", true},
		{"shape: sequence-diagram\nsvc.api.shape:", false},
		{"shape: sequence_diagram\nsvc.api.shape:", false},
	} {
		lines := strings.Split(tc.source, "\n")
		items, err := GetCompletionItems(tc.source, len(lines)-1, len(lines[len(lines)-1]))
		if err != nil {
			t.Fatal(err)
		}
		got := slices.ContainsFunc(items, func(item CompletionItem) bool { return item.InsertText == "port" })
		if got != tc.want {
			t.Errorf("%q: got port suggestion %v, want %v", tc.source, got, tc.want)
		}
	}
}
