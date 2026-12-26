package d2lsp

import (
	"slices"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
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
			line: 2, column: len("  shape."), want: getShapeOptionCompletions("sequence-diagram"),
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
			line: 1, column: 2, want: getShapeOptionCompletions("edge-group"),
		},
		{
			name: "edge-group option value",
			text: "result: {shape: edge-group {\n  branched: \n}}",
			line: 1, column: len("  branched: "), want: getBooleanCompletions(),
		},
		{
			name: "edge-group numbering is a boolean",
			text: "result.shape: edge-group\nresult.shape.numbered: ",
			line: 1, column: len("result.shape.numbered: "), want: getBooleanCompletions(),
		},
		{
			name: "edge-group dotted option",
			text: "result.shape: edge-group\nresult.shape.",
			line: 1, column: len("result.shape."), want: getShapeOptionCompletions("edge-group"),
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
			want: getShapeOptionCompletions("sequence-diagram"),
		},
		{
			name: "sequence numbering styles",
			text: "shape: sequence-diagram {\n  numbered: \n}",
			line: 1, column: len("  numbered: "),
			want: getShapeOptionValues(&d2target.ShapeOptionValues{Type: "message numbering", Allowed: []string{"paired", "inline", "filled", "tinted", "true", "false"}}),
		},
		{
			name: "dotted sequence option",
			text: "a.shape: sequence-diagram\na.shape.",
			line: 1, column: len("a.shape."),
			want: getShapeOptionCompletions("sequence-diagram"),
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
			want: getShapeOptionCompletions("sequence-diagram"),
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
			want: getShapeOptionCompletions("sequence-diagram"),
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
			name: "hierarchy option inside block",
			text: "shape: hierarchy {\n  \n}",
			line: 1, column: 2,
			want: getShapeOptionCompletions("hierarchy"),
		},
		{
			name:   "dotted hierarchy option boolean",
			text:   "a.shape.orthogonal:",
			column: len("a.shape.orthogonal:"),
			want:   getBooleanCompletions(),
		},
		{
			name: "completion uses current line",
			text: "abcde.style: {fill: red}\nshape:",
			line: 1, column: 6, want: getShapeCompletions("shape:"),
		},
		{
			name: "quoted shape owner",
			text: `"foo".shape:`,
			line: 0, column: 12, want: getShapeCompletions("shape:"),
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
			want:   getShapeCompletions("child.shape:"),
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
			name:   "shape icon near completions",
			text:   "a: { icon.near: }",
			line:   0,
			column: 15,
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
			name:   "annotation dot suggestions",
			text:   "a.annotation.",
			line:   0,
			column: 13,
			want:   getAnnotationCompletions(),
		},
		{
			name:   "annotation shape values",
			text:   "a.annotation.shape:",
			line:   0,
			column: 19,
			want:   getAnnotationShapeCompletions(),
		},
		{
			name:   "annotation shape values in a map",
			text:   "a.annotation: late {shape: }",
			line:   0,
			column: 27,
			want:   getAnnotationShapeCompletions(),
		},
		{
			name:   "annotation near values",
			text:   "(a -> b)[0].annotation.near:",
			line:   0,
			column: 28,
			want:   getAnnotationNearCompletions(),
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
			name:   "layout after non-BMP key",
			text:   "😀.layout:",
			column: 10,
			want:   getLayoutCompletions(),
		},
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

func TestStyleCompletionsAreSorted(t *testing.T) {
	t.Parallel()
	for range 5 {
		items, err := GetCompletionItems("a.style.", 0, 8)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.IsSortedFunc(items, func(a, b CompletionItem) int { return strings.Compare(a.Label, b.Label) }) {
			t.Fatalf("style completions are not in alphabetical order: %v", items)
		}
	}
}

func TestGetArrowheadShapeCompletions(t *testing.T) {
	got := getArrowheadShapeCompletions()

	expectedLabels := []string{
		"triangle", "arrow", "diamond", "circle", "box",
		"cf-one", "cf-one-required",
		"cf-many", "cf-many-required",
		"cross",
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
			wantLabel:  "(color name, hex code, or gradient)",
			wantDetail: "e.g. blue, \"#ff0000\", \"linear-gradient(red, blue)\"",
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
		{"layout: sequence\na.shape:", true, true, false},
		{"layout: sequence\nlayers: {other: {a.shape:", false, false, false},
		{"layout: sequence\nscenarios: {other: {a.shape:", true, true, false},
		{"layout: sequence\nsteps: {other: {layout: grid; a.shape:", false, false, false},
		{"s.shape: package\ns.layout: sequence {numbered: paired; mirrored: true}\ns.a.shape:", true, true, false},
		{"s: {layout: sequence; svc: {shape: actor-group}}\ns.svc.user.shape:", false, true, false},
		{"s.layout: SEQUENCE\ns.a.note.shape:", false, false, true},
		{"layout: sequence\nf: {shape: edge-group {branched: true}}\nf.yes.child.shape:", true, true, false},
		{"s.layout: sequence\ns.layout: auto\ns.a.shape:", false, false, false},
		{"s.\"layout\": sequence\ns.a.shape:", false, false, false},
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
		if got["sequence_diagram"] || got["sequence-diagram"] || got["hierarchy"] {
			t.Fatalf("%s: layout offered as a shape: %v", tc.source, got)
		}
		if got["edge-group"] != tc.frame || got["sequence-diagram-checkpoint"] != tc.frame || got["actor-group"] != tc.group || got["actor"] != tc.repeat {
			t.Fatalf("%s: unexpected shape completions %v", tc.source, got)
		}
	}
}

func TestConnectionIconCompletions(t *testing.T) {
	for _, tc := range []struct {
		source, want, absent string
	}{
		{"a -> b: {icon.|}", "shape", "fill"},
		{"a -> b: {icon: { | }}", "shape", "fill"},
		{"(a -> b)[0].icon.style.|", "animated", "fill"},
		{"a -> b: {icon.shape: |}", "circle", "rectangle"},
		{"a -> b: {icon.shape: |}", "square", "rectangle"},
		{"a -> b: {icon: {shape: |}}", "triangle", "rectangle"},
		{"(a -> b)[0].icon.shape: |", "diamond", "rectangle"},
		{"a -> b: {icon.near: |}", "outside-top-center", "top-left"},
		{"(a -> b)[0].icon: {near: |}", "center-center", "(object ID)"},
		{"a -> b: {icon.style.animated: |}", "2/s", "circle"},
		{"a -> b: {icon: {style: {animated: |}}}", "200ms", "circle"},
		{"(a -> b)[0].icon.style.animated: |", "2/s", "2/s in 200ms"},
		{"a -> b: {style.animated: |}", "true", "2/s"},
		{"a: {icon: {style: {animated: |}}}", "true", "2/s"},
	} {
		at := strings.IndexByte(tc.source, '|')
		src := strings.Replace(tc.source, "|", "", 1)
		items, err := GetCompletionItems(src, 0, at)
		if err != nil {
			t.Fatal(err)
		}
		labels := make([]string, 0, len(items))
		for _, item := range items {
			labels = append(labels, item.Label)
		}
		if !slices.Contains(labels, tc.want) || slices.Contains(labels, tc.absent) {
			t.Errorf("%q: got %v, want %q and exclude %q", tc.source, labels, tc.want, tc.absent)
		}
	}
}

func TestShapeArrayCompletions(t *testing.T) {
	for source, want := range map[string]string{
		"[a; b].style.|":     "fill",
		"[a; b].shape: |":    "circle",
		"[a; b]: {shape: |}": "circle",
		"[a; b]: {style.|}":  "fill",
		// An array that is still empty does not disturb the rest of the file.
		"[\n]\nx.shape: |":       "circle",
		"[ # core\n]\nx.style.|": "fill",
		"[;]; x.shape: |":        "circle",
	} {
		before, after, _ := strings.Cut(source, "|")
		line := strings.Count(before, "\n")
		items, err := GetCompletionItems(before+after, line, len(before)-strings.LastIndexByte(before, '\n')-1)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(items, func(item CompletionItem) bool { return item.Label == want }) {
			t.Errorf("%q: missing %q in %v", source, want, items)
		}
	}
}

func TestAnnotationInkCompletion(t *testing.T) {
	for _, tc := range []struct {
		text     string
		gradient bool
	}{
		{"annotation.style.stroke: |", false},
		{"x.annotation: note {style: {font-color: |}}", false},
		{"a -> b: {annotation.style.stroke: |}", false},
		{"(a -> b)[0].annotation.style.font-color: |", false},
		{`"annotation".style.stroke: |`, true},
		{"x.style: {font-color: |}", true},
	} {
		at := strings.IndexByte(tc.text, '|')
		items, err := GetCompletionItems(strings.Replace(tc.text, "|", "", 1), 0, at)
		if err != nil || len(items) != 1 || !strings.Contains(items[0].Label, "hex code") || strings.Contains(items[0].Label+items[0].Detail, "gradient") != tc.gradient {
			t.Errorf("%s: %v, %v", tc.text, items, err)
		}
	}
}

func TestImageAndSQLTableShapeOptionCompletions(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		line   int
		column int
		want   []CompletionItem
	}{
		{
			name:   "image dotted options",
			text:   "a.shape: image\na.shape.",
			line:   1,
			column: len("a.shape."),
			want:   getShapeOptionCompletions(d2target.ShapeImage),
		},
		{
			name:   "image block options",
			text:   "a.shape: image {\n  \n}",
			line:   1,
			column: 2,
			want:   getShapeOptionCompletions(d2target.ShapeImage),
		},
		{
			name:   "image reopened map options",
			text:   "a.shape: image\na: {\n  shape.\n}",
			line:   2,
			column: len("  shape."),
			want:   getShapeOptionCompletions(d2target.ShapeImage),
		},
		{
			name:   "image filter options",
			text:   "*: {\n  &shape: image\n  shape.\n}",
			line:   2,
			column: len("  shape."),
			want:   getShapeOptionCompletions(d2target.ShapeImage),
		},
		{
			name:   "image src dotted value",
			text:   "a.shape: image\na.shape.src: ",
			line:   1,
			column: len("a.shape.src: "),
			want:   getShapeOptionValueCompletions(d2target.ShapeImage, "src"),
		},
		{
			name:   "image src block value",
			text:   "a: {shape: image {\n  src: \n}}",
			line:   1,
			column: len("  src: "),
			want:   getShapeOptionValueCompletions(d2target.ShapeImage, "src"),
		},
		{
			name:   "image fit dotted value",
			text:   "a.shape: image\na.shape.fit: ",
			line:   1,
			column: len("a.shape.fit: "),
			want:   getImageFitCompletions(),
		},
		{
			name:   "image fit block value",
			text:   "a: {shape: image {\n  fit: \n}}",
			line:   1,
			column: len("  fit: "),
			want:   getImageFitCompletions(),
		},
		{
			name:   "image position dotted value",
			text:   "a.shape: image\na.shape.position: ",
			line:   1,
			column: len("a.shape.position: "),
			want:   getImagePositionCompletions(),
		},
		{
			name:   "image position block value",
			text:   "a: {shape: image {\n  position: \n}}",
			line:   1,
			column: len("  position: "),
			want:   getImagePositionCompletions(),
		},
		{
			name:   "unqualified image fit value",
			text:   "a.shape.fit:",
			line:   0,
			column: len("a.shape.fit:"),
			want:   getImageFitCompletions(),
		},
		{
			name:   "unqualified image position value",
			text:   "a.shape.position:",
			line:   0,
			column: len("a.shape.position:"),
			want:   getImagePositionCompletions(),
		},
		{
			name:   "unqualified image src value",
			text:   "a.shape.src:",
			line:   0,
			column: len("a.shape.src:"),
			want:   getShapeOptionValueCompletions("", "src"),
		},
		{
			name:   "sql-table dotted options",
			text:   "t.shape: sql-table\nt.shape.",
			line:   1,
			column: len("t.shape."),
			want:   getShapeOptionCompletions(d2target.ShapeSQLTable),
		},
		{
			name:   "sql_table dotted options",
			text:   "t.shape: sql_table\nt.shape.",
			line:   1,
			column: len("t.shape."),
			want:   getShapeOptionCompletions(d2target.ShapeSQLTable),
		},
		{
			name:   "sql_table block options",
			text:   "t: {shape: sql_table {\n  \n}}",
			line:   1,
			column: 2,
			want:   getShapeOptionCompletions(d2target.ShapeSQLTable),
		},
		{
			name:   "sql_table filter options",
			text:   "*: {\n  &shape: sql_table\n  shape.\n}",
			line:   2,
			column: len("  shape."),
			want:   getShapeOptionCompletions(d2target.ShapeSQLTable),
		},
		{
			name:   "sql_table primary-key dotted value",
			text:   "t.shape: sql_table\nt.shape.primary-key: ",
			line:   1,
			column: len("t.shape.primary-key: "),
			want:   getShapeOptionValueCompletions(d2target.ShapeSQLTable, "primary-key"),
		},
		{
			name:   "sql_table primary-key block value",
			text:   "t: {shape: sql_table {\n  primary-key: \n}}",
			line:   1,
			column: len("  primary-key: "),
			want:   getShapeOptionValueCompletions(d2target.ShapeSQLTable, "primary-key"),
		},
		{
			name:   "unqualified primary-key value",
			text:   "t.shape.primary-key:",
			line:   0,
			column: len("t.shape.primary-key:"),
			want:   getShapeOptionValueCompletions("", "primary-key"),
		},
		{
			name:   "rectangle rejects image fit",
			text:   "a.shape: rectangle\na.shape.fit: ",
			line:   1,
			column: len("a.shape.fit: "),
		},
		{
			name:   "sql_table rejects image fit",
			text:   "t.shape: sql_table\nt.shape.fit: ",
			line:   1,
			column: len("t.shape.fit: "),
		},
		{
			name:   "image rejects sql_table primary-key",
			text:   "a.shape: image\na.shape.primary-key: ",
			line:   1,
			column: len("a.shape.primary-key: "),
		},
		{
			name:   "ordinary fit property has no image completions",
			text:   "a.fit: ",
			line:   0,
			column: len("a.fit: "),
		},
		{
			name:   "annotation shape rejects image options",
			text:   "a.annotation.shape.fit: ",
			line:   0,
			column: len("a.annotation.shape.fit: "),
		},
		{
			name:   "edge dotted shape option rejected",
			text:   "a -> b: { shape.fit: }",
			line:   0,
			column: len("a -> b: { shape.fit: "),
		},
		{
			name:   "edge indexed dotted shape option rejected",
			text:   "(a -> b)[0].shape.fit: ",
			line:   0,
			column: len("(a -> b)[0].shape.fit: "),
		},
		{
			name:   "edge shape option block rejected",
			text:   "a -> b: { shape: image {\n  \n} }",
			line:   1,
			column: 2,
		},
		{
			name:   "edge shape option block value rejected",
			text:   "a -> b: { shape: image {\n  fit: \n} }",
			line:   1,
			column: len("  fit: "),
		},
		{
			name:   "edge shape dot rejected",
			text:   "a -> b: { shape. }",
			line:   0,
			column: len("a -> b: { shape."),
		},
		{
			name:   "vars dotted shape option rejected",
			text:   "vars.shape.fit: ",
			line:   0,
			column: len("vars.shape.fit: "),
		},
		{
			name:   "vars nested shape option rejected",
			text:   "vars: { shape.fit: }",
			line:   0,
			column: len("vars: { shape.fit: "),
		},
		{
			name:   "vars shape option block rejected",
			text:   "vars: { shape: image {\n  \n} }",
			line:   1,
			column: 2,
		},
		{
			name:   "vars shape dot rejected",
			text:   "vars: {\n  shape: image\n  shape.\n}",
			line:   2,
			column: len("  shape."),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetCompletionItems(tt.text, tt.line, tt.column)
			if err != nil {
				t.Fatal(err)
			}
			if !equalCompletionSets(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}

	for _, item := range getImageFitCompletions() {
		if !d2target.ImageFit(item.Label).Valid() {
			t.Errorf("invalid image fit completion %q", item.Label)
		}
	}
	for _, item := range getImagePositionCompletions() {
		if _, _, ok := d2target.ImagePosition(item.Label).Alignment(); !ok {
			t.Errorf("invalid image position completion %q", item.Label)
		}
	}
}

func TestFillPatternColorCompletions(t *testing.T) {
	wantSubfield := []CompletionItem{{Label: "color", Kind: StyleCompletion, Detail: "fill pattern foreground color (dots, lines)", InsertText: "color: "}}
	wantColor := getValueCompletions("fill")
	wantPattern := getFillPatternCompletions()

	tests := []struct {
		name   string
		text   string
		line   int
		column int
		want   []CompletionItem
	}{
		{
			name:   "value after colon",
			text:   "x.style.fill-pattern: ",
			line:   0,
			column: len("x.style.fill-pattern: "),
			want:   wantPattern,
		},
		{
			name:   "subfield inside block",
			text:   "x: {\n  style: {\n    fill-pattern: dots {\n      \n    }\n  }\n}",
			line:   3,
			column: 6,
			want:   wantSubfield,
		},
		{
			name:   "subfield after dotted fill-pattern",
			text:   "x.style.fill-pattern.",
			line:   0,
			column: len("x.style.fill-pattern."),
			want:   wantSubfield,
		},
		{
			name:   "subfield after fill-pattern dot in style map",
			text:   "x: {\n  style: {\n    fill-pattern.\n  }\n}",
			line:   2,
			column: len("    fill-pattern."),
			want:   wantSubfield,
		},
		{
			name:   "color value dotted",
			text:   "x.style.fill-pattern.color: ",
			line:   0,
			column: len("x.style.fill-pattern.color: "),
			want:   wantColor,
		},
		{
			name:   "color value inside block",
			text:   "x.style.fill-pattern: dots {\n  color: \n}",
			line:   1,
			column: len("  color: "),
			want:   wantColor,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GetCompletionItems(tt.text, tt.line, tt.column)
			if err != nil {
				t.Fatal(err)
			}
			if !equalCompletionSets(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLayoutCompletions(t *testing.T) {
	modes := []string{"auto", "cycle", "grid", "hierarchical", "orthogonal", "sequence"}
	sequence := []string{"gap", "horizontal-gap", "mirrored", "numbered", "vertical-gap"}
	numbering := []string{"false", "filled", "inline", "paired", "tinted", "true"}
	grid := []string{"columns", "flow", "gap", "heights", "horizontal-gap", "map", "padding", "rows", "vertical-gap", "widths"}
	rootGrid := []string{"columns", "flow", "gap", "heights", "horizontal-gap", "map", "rows", "vertical-gap", "widths"}
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"layout: |", modes},
		{"service.layout: |", modes},
		{"classes.card: {layout: |}", modes},
		{"layout: grid { | }", rootGrid},
		{"classes.card.layout: grid { | }", []string{"columns", "flow", "gap", "heights", "horizontal-gap", "padding", "rows", "vertical-gap", "widths"}},
		{"layers.app.classes.card.layout: grid {map: |}", nil},
		{"classes.card: {grid-map: |}", nil},
		{"classes.card.layout: grid {rows: 2; flow: column}\np.class: card\np.layout.|", grid},
		{"*.layout: grid {columns: 2}\np.layout.map: |", []string{"(grid map)"}},
		{"*.layout: grid {map: | api jobs |}\np.layout.map: |", []string{"(grid map)"}},
		{"*.layout: grid {columns: 2}\np.layout.flow: row\np.layout.map: |", nil},
		{"*.layout: grid {columns: 2}\np.layout.widths: |", []string{"1 2", "auto", "equal", "fit", "fit 2"}},
		{"p.layout: grid {columns: 2}\np.grid-map: |", nil},
		{"p: {layout: grid; grid-map: |}", []string{"(grid map)"}},
		{"classes.tiles.layout: grid {columns: 3}\n*.layout: grid {columns: 2}\np.class: tiles\np.layout.widths: |", []string{"1 2 1", "auto", "equal", "fit", "fit 2 1"}},
		{"classes.tiles.layout: grid\n*.layout: auto\np.class: tiles\np.layout.|", grid},
		{"classes.tiles.layout: auto\n*.layout: grid\np.class: tiles\np.layout.|", nil},
		{"classes.tiles.layout: grid\n*.class: tiles\n*.layout: auto\np.x.width: |", []string{"(pixels)", "fit"}},
		{"p.layout: grid {columns: 3}\np: {layout: auto}\np.layout: grid\np.layout.|", grid},
		{"p.layout: grid {columns: 3}\np.layout: grid\np.layout.widths: |", []string{"1 2 1", "auto", "equal", "fit", "fit 2 1"}},
		{"p.layout: grid {map: | x y |}\np.layout: auto\np.layout: grid\np.layout.|", grid},
		{"*.layout: grid {columns: 3}\np.layout: auto\np.layout: grid\np.layout.widths: |", []string{"1 2", "auto", "equal", "fit", "fit 2 1"}},
		{"classes.tile.layout: grid {columns: 3}\nclasses.tree.layout: auto\np.class: [tile; tree]\np.layout: grid\np.layout.widths: |", []string{"1 2", "auto", "equal", "fit", "fit 2 1"}},
		{"classes.tile.layout: grid {columns: 3}\np.class: tile\np.layout: auto\np.layout: grid\np.layout.widths: |", []string{"1 2 1", "auto", "equal", "fit", "fit 2 1"}},
		{"classes.tile.layout: grid {columns: 3}\n*.layout: grid {columns: 4}\np.class: tile\np.layout.columns: null\np.layout.widths: |", []string{"1 2", "auto", "equal", "fit", "fit 2 1"}},
		{"p.layout: grid {columns: 3}\np.layout: null\np.layout: grid\np.layout.|", grid},
		{"p.layout: grid {columns: 3}\nscenarios.test.p: {layout: auto; layout: grid; layout.|}", grid},
		{"p.grid-map: |", []string{"(grid map)"}},
		{"p.layout: sequence\np.grid-map: |", nil},
		{"p.layout.grid-map: |", nil},
		{"a -> b: {grid-map: |}", nil},
		{"vars.grid-map: |", nil},
		{"layers.grid-map: |", nil},
		{`"classes".layout: grid { | }`, grid},
		{"layout: sequence { | }", sequence},
		{"layout: sequence\nscenarios: {other: {layout.|}}", sequence},
		{"layout.|", []string{"center", "columns", "flow", "gap", "heights", "horizontal-gap", "map", "mirrored", "numbered", "orthogonal", "rows", "start", "vertical-gap", "widths"}},
		{"layout: cycle { | }", []string{"center", "start"}},
		{"layout: cycle {center: |}", []string{"(child ID)"}},
		{"ring.layout: cycle\nring.layout.start: |", []string{"auto", "bottom", "left", "right", "top"}},
		{"layout: sequence {horizontal-gap: |}", []string{"(nonnegative pixels)"}},
		{"a: {shape: package; layout: sequence}\na.layout.|", sequence},
		{"a.layout: sequence\na: {layout.numbered: |}", numbering},
		{"layout: sequence {numbered: |}", numbering},
		{"layout: sequence {mirrored: |}", []string{"false", "true"}},
		{"layout: sequence {branched: |}", nil},
		{"layout: sequence {columns: |}", nil},
		{"layout: grid {mirrored: |}", nil},
		{"service.LAYOUT: GRID\nservice.layout.|", grid},
		{"layout: hierarchical { | }", []string{"orthogonal"}},
		{"a: {b.layout: grid}\na.b.layout.|", grid},
		{"a.layout: grid\na: {layout: hierarchical}\na.layout.|", []string{"orthogonal"}},
		{"a: {layout: hierarchical {orthogonal: |}}", []string{"false", "true"}},
		{"layout: hierarchical\nlayout.orthogonal: |", []string{"false", "true"}},
		{"a.layout: grid {flow: |}", []string{"column", "row"}},
		{"a.layout: grid\na.layout.flow: |", []string{"column", "row"}},
		{"*.layout: grid\nrack.x.width: |", []string{"(pixels)", "fit"}},
		{"site: {*.layout: grid; rack.x.height: |}", []string{"(pixels)", "fit"}},
		{"classes.tiles.layout: grid\nrack.class: tiles\nrack.x.width: |", []string{"(pixels)", "fit"}},
		{"classes.tiles.layout: grid\nrack.class: [base; tiles]\nrack.x.height: |", []string{"(pixels)", "fit"}},
		{"*.layout: grid\nrack.layout: hierarchical\nrack.x.width: |", []string{"(pixels)"}},
		{"layout: grid {map: | a b |; rows: |}", nil},
		{"layout: grid {padding: |}", nil},
		{"classes.tiles.layout: grid\n*.class: tiles\nrack.x.width: |", []string{"(pixels)", "fit"}},
		{"layout: grid {map: | a b |; |}", []string{"gap", "heights", "horizontal-gap", "vertical-gap", "widths"}},
		{"rack.layout: grid {map: | a a b c |; |}", []string{"gap", "heights", "horizontal-gap", "padding", "vertical-gap", "widths"}},
		{"rack.layout: grid {map: | a a b c |}\nrack.layout.widths: |", []string{"1 2 1 1", "auto", "equal", "fit", "fit 2 1 1"}},
		{"rack.layout: grid {map: | a a b c |}\nrack.layout.heights: |", []string{"auto", "equal", "fit"}},
		{"layout: grid {columns: 4; widths: |}", []string{"1 2 1 1", "auto", "equal", "fit", "fit 2 1 1"}},
		{"layout: grid {columns: 4; |}", []string{"columns", "flow", "gap", "heights", "horizontal-gap", "rows", "vertical-gap", "widths"}},
		{"rack.layout: grid {rows: 1}\nrack.layout.heights: |", []string{"auto", "equal", "fit"}},
		{"layout: grid {widths: |}", []string{"1 2", "auto", "equal", "fit", "fit 2 1"}},
		{"a.layout: grid\na.layout.heights: |", []string{"1 2", "auto", "equal", "fit", "fit 2 1"}},
		{"a.layout: grid {padding: |}", []string{"(nonnegative pixels)"}},
		{"layout: grid\na.width: |", []string{"(pixels)", "fit"}},
		{"layout: grid\nlegend.near: top-right\nlegend.width: |", []string{"(pixels)"}},
		{"a: {layout: grid; p.shape: port; p.height: |}", []string{"(pixels)"}},
		{"p: {layout: grid; a: {height: |}}", []string{"(pixels)", "fit"}},
		{"grid-columns: 2\na.height: |", []string{"(pixels)", "fit"}},
		{"a.width: |", []string{"(pixels)"}},
		{"layout: grid {map: |}", []string{"(grid map)"}},
		{"a.layout: grid\na.layout.map: |", []string{"(grid map)"}},
		{"grid-map: |", []string{"(grid map)"}},
		{"layout.columns: |", []string{"(positive integer)"}},
		{"layout: grid {horizontal-gap: |}", []string{"(nonnegative pixels)"}},
		{`"layout".layout: |`, modes},
		{`"layout": |`, nil},
		{`"layout".flow: |`, nil},
		{"layout: grid {orthogonal: |}", nil},
		{"layout: hierarchical\nlayout.flow: |", nil},
		{"a.layout: auto\na.layout.|", nil},
		{"a.layout: orthogonal\na.layout.|", nil},
		{"a -> b: {layout: |}", nil},
		{"(a -> b)[0].layout.flow: |", nil},
		{"vars: {layout: |}", nil},
		{"vars.layout.flow: |", nil},
		{"classes.layout: |", nil},
		{"classes.layout: {layout: |}", modes},
		{"layers.layout: {layout: |}", modes},
		{"layers.layout: {layout: grid { | }}", rootGrid},
		{"layers.layout.flow: |", nil},
	} {
		// A map can contain pipes before the cursor.
		cursor := strings.LastIndexByte(tc.source, '|')
		lines := strings.Split(tc.source[:cursor], "\n")
		items, err := GetCompletionItems(tc.source[:cursor]+tc.source[cursor+1:], len(lines)-1, len(lines[len(lines)-1]))
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, item := range items {
			labels = append(labels, item.Label)
			if item.Detail == "" || (item.InsertText == "" && !strings.HasPrefix(item.Label, "(")) {
				t.Errorf("%q: incomplete item %+v", tc.source, item)
			}
		}
		slices.Sort(labels)
		if !slices.Equal(labels, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.source, labels, tc.want)
		}
	}
}
