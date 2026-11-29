package d2lsp

import (
	"strings"
	"testing"
)

func TestGetCompletionItems(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		line    int
		column  int
		want    []CompletionItem
		wantErr bool
	}{
		{
			name: "sequence options across reopened maps",
			text: "a.shape: sequence-diagram\na: {\n  shape.\n}",
			line: 2, column: len("  shape."), want: getSequenceOptionCompletions(),
		},
		{
			name: "frame caption across reopened maps",
			text: "a.b.shape: edge-group\na: {b: {\n  label.style.\n}}",
			line: 2, column: len("  label.style."), want: []CompletionItem{{Label: "fill", Kind: StyleCompletion, Detail: "frame caption background", InsertText: "fill: "}},
		},
		{
			name: "ordinary shape does not accept branched",
			text: "a.shape: rectangle\na.shape.branched:",
			line: 1, column: len("a.shape.branched:"),
		},
		{
			name: "quoted frame caption",
			text: "\"payment.result\": {shape: edge-group}\n\"payment.result\".label.",
			line: 1, column: len("\"payment.result\".label."), want: frameLabelCompletions(),
		},
		{
			name: "message inside edge-group has ordinary label",
			text: "result: {shape: edge-group\n  a -> b: {\n    label.\n  }\n}",
			line: 2, column: len("    label."), want: getLabelCompletions(),
		},
		{
			name: "edge-group dotted caption",
			text: "result: {shape: edge-group}\nresult.label.",
			line: 1, column: len("result.label."), want: frameLabelCompletions(),
		},
		{
			name: "edge-group local caption",
			text: "result: {\n  shape: edge-group\n  label.\n}",
			line: 2, column: len("  label."), want: frameLabelCompletions(),
		},
		{
			name: "edge-group block caption",
			text: "result: {shape: edge-group; label: {\n  \n}}",
			line: 1, column: 2, want: frameLabelCompletions(),
		},
		{
			name: "edge-group caption paint only",
			text: "result.shape: edge-group\nresult.label.style.",
			line: 1, column: len("result.label.style."), want: []CompletionItem{{Label: "fill", Kind: StyleCompletion, Detail: "frame caption background", InsertText: "fill: "}},
		},
		{
			name: "ordinary caption has position only",
			text: "result.shape: rectangle\nresult.label.",
			line: 1, column: len("result.label."), want: getLabelCompletions(),
		},
		{
			name: "ordinary caption has no caption styles",
			text: "result.shape: rectangle\nresult.label.style.",
			line: 1, column: len("result.label.style."),
		},
		{
			name: "edge-group block",
			text: "result: {shape: edge-group {\n  \n}}",
			line: 1, column: 2, want: getBranchOptionCompletions(),
		},
		{
			name: "edge-group option value",
			text: "result: {shape: edge-group {\n  branched: \n}}",
			line: 1, column: len("  branched: "), want: getBooleanCompletions(),
		},
		{
			name: "edge-group dotted option",
			text: "result.shape: edge-group\nresult.shape.",
			line: 1, column: len("result.shape."), want: getBranchOptionCompletions(),
		},
		{
			name: "edge-group dotted value",
			text: "result.shape: edge-group\nresult.shape.branched: ",
			line: 1, column: len("result.shape.branched: "), want: getBooleanCompletions(),
		},
		{
			name: "branched is only valid on edge-groups",
			text: "shape: sequence-diagram {\n  branched: \n}",
			line: 1, column: len("  branched: "),
		},
		{
			name: "sequence option block",
			text: "a.shape: sequence-diagram {\n  \n}",
			line: 1, column: 2,
			want: getSequenceOptionCompletions(),
		},
		{
			name: "sequence option boolean",
			text: "shape: sequence-diagram {\n  numbered: \n}",
			line: 1, column: len("  numbered: "),
			want: getBooleanCompletions(),
		},
		{
			name: "dotted sequence option",
			text: "a.shape: sequence-diagram\na.shape.",
			line: 1, column: len("a.shape."),
			want: getSequenceOptionCompletions(),
		},
		{
			name: "ordinary shape has no dotted options",
			text: "a.shape: rectangle\na.shape.",
			line: 1, column: len("a.shape."),
		},
		{
			name: "dotted sequence option from nested declaration",
			text: "a: {b.shape: sequence-diagram {mirrored: true}}\na.b.shape.",
			line: 1, column: len("a.b.shape."),
			want: getSequenceOptionCompletions(),
		},
		{
			name: "dotted sequence option after nested override",
			text: "a.shape: sequence-diagram\na: {shape: rectangle}\na.shape.",
			line: 2, column: len("a.shape."),
		},
		{
			name: "dotted sequence option inside shape filter",
			text: "*: {\n  &shape: sequence-diagram\n  shape.\n}",
			line: 2, column: len("  shape."),
			want: getSequenceOptionCompletions(),
		},
		{
			name: "negated sequence shape filter",
			text: "*: {\n  !&shape: sequence-diagram\n  shape.\n}",
			line: 2, column: len("  shape."),
		},
		{
			name:   "dotted sequence option boolean",
			text:   "a.shape.mirrored:",
			column: len("a.shape.mirrored:"),
			want:   getBooleanCompletions(),
		},
		{
			name:   "ordinary variable named mirrored",
			text:   "vars.mirrored:",
			column: len("vars.mirrored:"),
		},
		{
			name: "legacy sequence shape has no option block",
			text: "shape: sequence_diagram {\n  \n}",
			line: 1, column: 2,
		},
		{
			name:   "style dot suggestions",
			text:   "a.style.",
			line:   0,
			column: 8,
			want:   getStyleCompletions(),
		},
		{
			name: "style map suggestions",
			text: `a: {
  style.
}
`,
			line:   1,
			column: 8,
			want:   getStyleCompletions(),
		},
		{
			name: "classes shapes",
			text: `classes: {
  goal: {
    shape:
  }
}
`,
			line:   2,
			column: 10,
			want:   getShapeCompletions("shape:"),
		},
		{
			name: "nested style map suggestions",
			text: `a: {
	style: {
    3d:
  }
}
`,
			line:   2,
			column: 7,
			want:   getBooleanCompletions(),
		},
		{
			name: "3d style map suggestions",
			text: `a.style: {
  3d:
}
`,
			line:   1,
			column: 5,
			want:   getBooleanCompletions(),
		},
		{
			name: "fill pattern style map suggestions",
			text: `a.style: {
  fill-pattern:
}
`,
			line:   1,
			column: 15,
			want:   getFillPatternCompletions(),
		},
		{
			name: "opacity style map suggestions",
			text: `a.style: {
  opacity:
}
`,
			line:   1,
			column: 10,
			want:   getValueCompletions("opacity"),
		},
		{
			name:   "width dot",
			text:   `a.width:`,
			line:   0,
			column: 8,
			want:   getValueCompletions("width"),
		},
		{
			name: "layer shape",
			text: `a

layers: {
  hey: {
    go: {
      shape:
    }
  }
}
`,
			line:   5,
			column: 12,
			want:   getShapeCompletions("shape:"),
		},
		{
			name:   "stroke width value",
			text:   `a.style.stroke-width: 1`,
			line:   0,
			column: 23,
			want:   nil,
		},
		{
			name: "no style suggestions",
			text: `a.style:
`,
			line:   0,
			column: 8,
			want:   nil,
		},
		{
			name:   "style property suggestions",
			text:   "a -> b: { style. }",
			line:   0,
			column: 16,
			want:   getStyleCompletions(),
		},
		{
			name:   "style.opacity value hint",
			text:   "a -> b: { style.opacity: }",
			line:   0,
			column: 24,
			want:   getValueCompletions("opacity"),
		},
		{
			name:   "fill pattern completions",
			text:   "a -> b: { style.fill-pattern: }",
			line:   0,
			column: 29,
			want:   getFillPatternCompletions(),
		},
		{
			name:   "text transform completions",
			text:   "a -> b: { style.text-transform: }",
			line:   0,
			column: 31,
			want:   getTextTransformCompletions(),
		},
		{
			name:   "boolean property completions",
			text:   "a -> b: { style.shadow: }",
			line:   0,
			column: 23,
			want:   getBooleanCompletions(),
		},
		{
			name:   "near position completions",
			text:   "a -> b: { label.near: }",
			line:   0,
			column: 21,
			want:   getNearCompletions(),
		},
		{
			name:   "direction completions",
			text:   "a -> b: { direction: }",
			line:   0,
			column: 20,
			want:   getDirectionCompletions(),
		},
		{
			name:   "icon url completions",
			text:   "a -> b: { icon: }",
			line:   0,
			column: 15,
			want:   getIconCompletions(),
		},
		{
			name:   "icon dot url completions",
			text:   "a.icon:",
			line:   0,
			column: 7,
			want:   getIconCompletions(),
		},
		{
			name:   "icon near completions",
			text:   "a -> b: { icon.near: }",
			line:   0,
			column: 20,
			want:   getNearCompletions(),
		},
		{
			name: "icon map",
			text: `a.icon: {
  # here
}`,
			line:   1,
			column: 2,
			want:   nil,
		},
		{
			name:   "icon flat dot",
			text:   `a.icon.`,
			line:   0,
			column: 7,
			want:   getLabelCompletions(),
		},
		{
			name:   "label flat dot",
			text:   `a.label.`,
			line:   0,
			column: 8,
			want:   getLabelCompletions(),
		},
		{
			name:   "arrowhead completions - dot syntax",
			text:   "a -> b: { source-arrowhead. }",
			line:   0,
			column: 27,
			want:   getArrowheadCompletions(),
		},
		{
			name:   "arrowhead completions - colon syntax",
			text:   "a -> b: { source-arrowhead: }",
			line:   0,
			column: 27,
			want:   nil,
		},
		{
			name: "arrowhead completions - map syntax",
			text: `a -> b: {
  source-arrowhead: {
    # here
  }
}`,
			line:   2,
			column: 4,
			want:   getArrowheadCompletions(),
		},
		{
			name:   "arrowhead shape completions - flat dot syntax",
			text:   "(a -> b)[0].source-arrowhead.shape:",
			line:   0,
			column: 35,
			want:   getArrowheadShapeCompletions(),
		},
		{
			name:   "arrowhead shape completions - dot syntax",
			text:   "a -> b: { source-arrowhead.shape: }",
			line:   0,
			column: 33,
			want:   getArrowheadShapeCompletions(),
		},
		{
			name:   "arrowhead shape completions - map syntax",
			text:   "a -> b: { source-arrowhead: { shape: } }",
			line:   0,
			column: 36,
			want:   getArrowheadShapeCompletions(),
		},
		{
			name:   "width value hint",
			text:   "a -> b: { width: }",
			line:   0,
			column: 16,
			want:   getValueCompletions("width"),
		},
		{
			name:   "height value hint",
			text:   "a -> b: { height: }",
			line:   0,
			column: 17,
			want:   getValueCompletions("height"),
		},
		{
			name:   "tooltip markdown template",
			text:   "a -> b: { tooltip: }",
			line:   0,
			column: 18,
			want:   getTooltipCompletions(),
		},
		{
			name:   "tooltip dot markdown template",
			text:   "a.tooltip:",
			line:   0,
			column: 10,
			want:   getTooltipCompletions(),
		},
		{
			name:   "shape dot suggestions",
			text:   "a.shape:",
			line:   0,
			column: 8,
			want:   getShapeCompletions("shape:"),
		},
		{
			name:   "shape suggestions",
			text:   "a -> b: { shape: }",
			line:   0,
			column: 16,
			want:   getShapeCompletions("shape:"),
		},
		{
			name: "shape 2 suggestions",
			text: `a: {
  shape:
}`,
			line:   1,
			column: 8,
			want:   getShapeCompletions("shape:"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetCompletionItems(tt.text, tt.line, tt.column)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetCompletionItems() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if len(got) != len(tt.want) {
				t.Errorf("GetCompletionItems() got %d completions, want %d", len(got), len(tt.want))
				return
			}

			// Create maps for easy comparison
			gotMap := make(map[string]CompletionItem)
			wantMap := make(map[string]CompletionItem)
			for _, item := range got {
				gotMap[item.Label] = item
			}
			for _, item := range tt.want {
				wantMap[item.Label] = item
			}

			// Check that each completion exists and has correct properties
			for label, wantItem := range wantMap {
				gotItem, exists := gotMap[label]
				if !exists {
					t.Errorf("missing completion for %q", label)
					continue
				}
				if gotItem.Kind != wantItem.Kind {
					t.Errorf("completion %q Kind = %v, want %v", label, gotItem.Kind, wantItem.Kind)
				}
				if gotItem.Detail != wantItem.Detail {
					t.Errorf("completion %q Detail = %v, want %v", label, gotItem.Detail, wantItem.Detail)
				}
				if gotItem.InsertText != wantItem.InsertText {
					t.Errorf("completion %q InsertText = %v, want %v", label, gotItem.InsertText, wantItem.InsertText)
				}
			}
		})
	}
}

func TestGetCompletionItemsUTF16(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		column int
		want   []CompletionItem
	}{
		{
			name:   "shape after non-BMP key",
			text:   "😀.shape:",
			column: 9,
			want:   getShapeCompletions("shape:"),
		},
		{
			name:   "shape after multibyte BMP key",
			text:   "é.shape:",
			column: 8,
			want:   getShapeCompletions("shape:"),
		},
		{
			name:   "style after non-BMP key",
			text:   "😀.style.",
			column: 9,
			want:   getStyleCompletions(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetCompletionItemsUTF16(tt.text, 0, tt.column)
			if err != nil {
				t.Fatal(err)
			}
			if !equalCompletionSets(got, tt.want) {
				t.Fatalf("GetCompletionItemsUTF16() got %d completions, want %d", len(got), len(tt.want))
			}
		})
	}

	got, err := GetCompletionItems("😀.shape:", 0, len("😀.shape:"))
	if err != nil {
		t.Fatal(err)
	}
	if !equalCompletionSets(got, getShapeCompletions("shape:")) {
		t.Fatalf("byte-based GetCompletionItems() got %d completions, want %d", len(got), len(getShapeCompletions("shape:")))
	}
}

func TestColumnByteOffset(t *testing.T) {
	text := "😀.x"
	tests := []struct {
		column int
		want   int
	}{{
		column: 0,
		want:   0,
	}, {
		column: 1,
		want:   0,
	}, {
		column: 2,
		want:   len("😀"),
	}, {
		column: 3,
		want:   len("😀."),
	}, {
		column: 99,
		want:   len(text),
	}}

	for _, tt := range tests {
		if got := columnByteOffset(text, tt.column, true); got != tt.want {
			t.Errorf("columnByteOffset(%q, %d, true) = %d, want %d", text, tt.column, got, tt.want)
		}
	}
}

func equalCompletionSets(a, b []CompletionItem) bool {
	if len(a) != len(b) {
		return false
	}
	bm := make(map[string]CompletionItem, len(b))
	for _, item := range b {
		bm[item.Label] = item
	}
	for _, item := range a {
		if item != bm[item.Label] {
			return false
		}
	}
	return true
}

func TestGetArrowheadShapeCompletions(t *testing.T) {
	got := getArrowheadShapeCompletions()

	expectedLabels := []string{
		"triangle", "arrow", "diamond", "circle",
		"cf-one", "cf-one-required",
		"cf-many", "cf-many-required",
	}

	if len(got) != len(expectedLabels) {
		t.Errorf("getArrowheadShapeCompletions() returned %d items, want %d", len(got), len(expectedLabels))
		return
	}

	for i, label := range expectedLabels {
		if got[i].Label != label {
			t.Errorf("completion[%d].Label = %v, want %v", i, got[i].Label, label)
		}
		if got[i].Kind != ShapeCompletion {
			t.Errorf("completion[%d].Kind = %v, want ShapeCompletion", i, got[i].Kind)
		}
		if got[i].InsertText != label {
			t.Errorf("completion[%d].InsertText = %v, want %v", i, got[i].InsertText, label)
		}
	}
}

func TestGetValueCompletions(t *testing.T) {
	tests := []struct {
		property   string
		wantLabel  string
		wantDetail string
	}{
		{
			property:   "opacity",
			wantLabel:  "(number between 0.0 and 1.0)",
			wantDetail: "e.g. 0.4",
		},
		{
			property:   "stroke-width",
			wantLabel:  "(number between 0 and 15)",
			wantDetail: "e.g. 2",
		},
		{
			property:   "font-size",
			wantLabel:  "(number between 8 and 100)",
			wantDetail: "e.g. 14",
		},
		{
			property:   "width",
			wantLabel:  "(pixels)",
			wantDetail: "e.g. 400",
		},
		{
			property:   "stroke",
			wantLabel:  "(color name or hex code)",
			wantDetail: "e.g. blue, #ff0000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.property, func(t *testing.T) {
			got := getValueCompletions(tt.property)
			if len(got) != 1 {
				t.Fatalf("getValueCompletions(%s) returned %d items, want 1", tt.property, len(got))
			}
			if got[0].Label != tt.wantLabel {
				t.Errorf("completion.Label = %v, want %v", got[0].Label, tt.wantLabel)
			}
			if got[0].Detail != tt.wantDetail {
				t.Errorf("completion.Detail = %v, want %v", got[0].Detail, tt.wantDetail)
			}
			if got[0].InsertText != "" {
				t.Errorf("completion.InsertText = %v, want empty string", got[0].InsertText)
			}
		})
	}
}

func TestSequenceShapeSuggestions(t *testing.T) {
	for _, tc := range []struct {
		source               string
		frame, group, repeat bool
	}{
		{"ordinary.shape:", false, false, false},
		{"s.shape: sequence_diagram\ns.a.shape:", false, false, false},
		{"s.shape: sequence-diagram\ns.a.shape:", true, true, false},
		{"s.shape: sequence-diagram\ns.a.note.shape:", false, false, true},
		{"s: {shape: sequence-diagram; svc: {shape: actor-group}}\ns.svc.user.shape:", false, true, false},
		{"shape: sequence-diagram\nf: {shape: edge-group {branched: true}}\nf.yes.shape:", false, false, false},
		{"shape: sequence-diagram\nf: {shape: edge-group {branched: true}}\nf.yes.child.shape:", true, true, false},
	} {
		lines := strings.Split(tc.source, "\n")
		items, err := GetCompletionItems(tc.source, len(lines)-1, len(lines[len(lines)-1]))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, item := range items {
			got[item.Label] = true
		}
		if got["edge-group"] != tc.frame || got["actor-group"] != tc.group || got["actor"] != tc.repeat {
			t.Fatalf("%s: unexpected shape completions %v", tc.source, got)
		}
	}
}
