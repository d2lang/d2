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
		{"svc.api.shape: port\nsvc.api.shape.|", []string{"side: ", "icon: "}},
		{"svc: {api: {shape: port {side: |}}}", []string{"auto", "left", "right", "top", "bottom"}},
		{"svc: {api.shape: port}\nsvc.api.shape.icon: |", []string{"square", "tab", "none"}},
		{"svc.api.shape: port {side: left; icon: |}", []string{"square", "tab", "none"}},
		{"svc.api.shape: port\nsvc.api.shape.icon.|", nil},
		{"svc.api.shape: port {icon.|}", nil},
		{"svc.api.shape: port {icon: tab}\nsvc.icon.|", []string{"near: "}},
		{"classes.shape.icon.|", []string{"near: "}},
		{"svc.api.shape: port {marker: |}", nil},
		{"svc: {shape: rectangle {icon: |}}", nil},
		{"svc.api.shape: port\nsvc.| -> worker", []string{"api"}},
		{"svc.api.shape: port\n[;]; svc.| -> worker", []string{"api"}},
		{"😀 -> SVC.|\nsvc: {api: HTTP {shape: port {icon: tab}}; queue; out.shape: port}", []string{"api", "out"}},
		{"svc: {db.read.shape: port; worker: {x -> _.db.|}}", []string{"read"}},
		{"svc.\"api.v2\".shape: port\nsvc.'shape'.shape: port\na -> b -> svc.|", []string{`"api.v2"`, "'shape'"}},
		{"svc.api.shape: port\nsvc.api.shape: rectangle\nsvc.|", nil},
		{"svc.api.shape: port\nsvc.api: null\nsvc.|", nil},
		{"svc.api.shape: port\nsvc: null\nsvc.new.shape: port\nsvc.|", []string{"new"}},
		{"svc.api.shape: port\nother.api.shape: port\nsvc.api.shape: port\nsvc.|", []string{"api"}},
		{"svc.api.shape: port\nlayers: {b: {svc.other.shape: port; x -> svc.|}}", []string{"other"}},
		{"svc.api.shape: port\nx -> svc: svc.|", nil},
		// Partial port prefix filtering.
		{"svc: {charge.shape: port; check.shape: port; refund.shape: port}\nx -> svc.ch|", []string{"charge", "check"}},
		{"svc: {charge.shape: port; refund.shape: port}\nsvc.ch| -> worker", []string{"charge"}},
		// Base-board inheritance in scenarios and steps (including inside layers).
		{"svc.api.shape: port\nscenarios: {s1: {svc.extra.shape: port; x -> svc.|}}", []string{"extra", "api"}},
		{"svc.api.shape: port\nsteps: {st1: {x -> svc.ap|}}", []string{"api"}},
		{"layers: {l1: {svc.base.shape: port; scenarios: {s1: {x -> svc.|}}}}", []string{"base"}},
		// Same-file classes (both owner class and port class) and wildcard globs.
		{"classes: {api: {in.shape: port; out.shape: port}}\nsvc.class: api\nx -> svc.|", []string{"in", "out"}},
		{"classes: {pin: {shape: port}; accent: {style.stroke: blue}}\nsvc: {rx: {class: [pin; accent]}; tx.class: pin}\nx -> svc.|", []string{"rx", "tx"}},
		{"classes: {a: {class: b; p.shape: port}; b: {class: a; q.shape: port}}\nsvc.class: a\nx -> svc.|", []string{"p", "q"}},
		{"svc: {in; out; *: {shape: port}}\nx -> svc.|", []string{"in", "out"}},
		{"svc: {in; out; *.shape: port}\nx -> svc.o|", []string{"out"}},
		// Scenario null clears inherited base-board ports; layers do not inherit root classes.
		{"svc.api.shape: port\nscenarios: {s1: {svc: null; x -> svc.|}}", nil},
		{"classes: {api: {in.shape: port}}\nlayers: {b: {svc.class: api; x -> svc.|}}", nil},
		// Quoted port name partial prefix and wildcard glob override.
		{"svc.\"api.v2\".shape: port\nx -> svc.ap|", []string{`"api.v2"`}},
		{"svc: {in; *: {shape: port}; *: {shape: rectangle}}\nx -> svc.|", nil},
		// Exact unquoted keywords are not hijacked by similarly prefixed port names.
		{"svc: {style_in.shape: port}\nsvc.style|", nil},
		{"svc: {style_in.shape: port}\nsvc.shape.|", []string{}},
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
		{"layout: sequence\nsvc.api.shape:", false},
		{"svc.layout: sequence\nsvc.api.shape:", false},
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
