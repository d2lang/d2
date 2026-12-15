package d2ir

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/d2lang/d2/d2ast"
)

func TestLayoutOverrides(t *testing.T) {
	t.Parallel()
	m := compileIRTest(t, `
vars: {layout: hierarchical}
rack: @base
rack.LAYOUT: GRID {columns: 2}
rack.layout.gap: null
rack.shape: package
scenarios: {
  tree: {rack.layout: ${layout} {orthogonal: false}}
  normal: {rack.layout: auto}
  reset: {rack.layout: null}
}
`, fstest.MapFS{"base.d2": {Data: []byte("layout: grid {rows: 3; gap: 10}")}})
	base := fieldAt(m, "rack", "layout").Map()
	if fieldAt(base, "rows") == nil || fieldAt(base, "columns") == nil || !base.HasClearedField("gap") {
		t.Fatalf("expected merged grid options with gap cleared, got %v", base)
	}
	tree := fieldAt(m, "scenarios", "tree", "rack", "layout")
	if tree.Primary().String() != "hierarchical" || len(tree.Map().Fields) != 1 || fieldAt(tree.Map(), "orthogonal") == nil {
		t.Fatalf("expected only hierarchy options, got %v", tree)
	}
	if automatic := fieldAt(m, "scenarios", "normal", "rack", "layout"); automatic.Composite != nil {
		t.Fatalf("expected auto to discard grid options, got %v", automatic)
	}
	if reset := fieldAt(m, "scenarios", "reset", "rack", "layout"); reset != nil {
		t.Fatalf("expected cleared layout, got %v", reset)
	}
}

func TestLayoutFilters(t *testing.T) {
	t.Parallel()
	m := compileIRTest(t, `
*: {&layout: GRID; style.fill: red}
*: {&layout: hierarchical; style.stroke: green}
*: {&layout: auto; style.shadow: true}
*: {&layout.flow: column; style.bold: true}
*: {&layout.flow: row; style.italic: true}
*: {&layout.orthogonal: true; style.stroke-width: 4}
**.style.opacity: 0.5

classes.tiles.layout: grid {flow: COLUMN}
a.class: tiles
b: {class: tiles; layout.flow: null}
c: {class: tiles; layout: hierarchical}
d: {layout: hierarchical {orthogonal: false}}
e.layout: orthogonal
f.grid-rows: 1
g.shape: hierarchy
h
"layout" -> h
`, nil)

	for _, tc := range []struct{ id, expect string }{
		{"a", "fill bold"}, {"b", "fill italic"}, {"c", "stroke stroke-width"},
		{"d", "stroke"}, {"e", ""}, {"f", "fill"}, {"g", "stroke"}, {"h", "shadow"},
	} {
		var matched []string
		for _, key := range []string{"fill", "stroke", "shadow", "bold", "italic", "stroke-width"} {
			if fieldAt(m, tc.id, "style", key) != nil {
				matched = append(matched, key)
			}
		}
		if got := strings.Join(matched, " "); got != tc.expect {
			t.Errorf("%s matched %q, want %q", tc.id, got, tc.expect)
		}
	}
	if f := m.GetField(d2ast.FlatDoubleQuotedString("layout")); f == nil || fieldAt(f.Map(), "style", "opacity") == nil {
		t.Errorf("glob skipped quoted layout node")
	}
	if fieldAt(m, "d", "layout", "orthogonal", "style") != nil {
		t.Errorf("glob styled a layout option")
	}
}
