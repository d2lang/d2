package d2ir

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2parser"
)

func TestExplicitEdgeEdits(t *testing.T) {
	const pair = "a -> b: first; a -> b: second; "
	for _, tc := range []struct{ edit, want string }{
		{"(a -> b)[0]: null", "a -> b: second"},
		{"(a -> b)[*]: null", "a; b"},
		{"(a -> b)[1]: suspend", "a -> b: first"},
		{"(a -> b)[*]: suspend; (a -> b)[1]: unsuspend", "a -> b: second"},
		{"(a -> b)[0]: suspend; (a -> b)[*]: unsuspend", "a -> b: first; a -> b: second"},
		{"(a -> b)[1].label: edited", "a -> b: first; a -> b: second {label: edited}"},
		{"(a -> b)[*].style.stroke: red", "a -> b: first {style.stroke: red}; a -> b: second {style.stroke: red}"},
	} {
		t.Run(tc.edit, func(t *testing.T) {
			got := compileIndexTestSource(t, pair+tc.edit)
			want := compileIndexTestSource(t, tc.want)
			if got.String() != want.String() {
				t.Fatalf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestEdgeDeclarationLabels(t *testing.T) {
	m := compileIndexTestSource(t, `a -> b: "null"; (a -> b): 'suspend'; a -> b: "unsuspend" {style.stroke: null}`)
	if len(m.Edges) != 3 {
		t.Fatalf("expected three declarations, got %s", m)
	}
	for i, want := range []string{"null", "suspend", "unsuspend"} {
		if label := m.Edges[i].Primary(); label == nil || label.Value.ScalarString() != want {
			t.Errorf("edge %d: want label %q, got %v", i, want, label)
		}
	}
}

func TestMissingIndexInEditedAST(t *testing.T) {
	for _, edit := range []string{"(a -> b)[0]: null", "(a -> b)[*]: suspend", "box.(a -> b)[0].style.stroke: red"} {
		t.Run(edit, func(t *testing.T) {
			ast, err := d2parser.Parse("in.d2", strings.NewReader("a -> b: first; "+edit), nil)
			if err != nil {
				t.Fatal(err)
			}
			ast.Nodes[1].MapKey.EdgeIndex = nil
			m, _, err := Compile(ast, &CompileOptions{Partial: true})
			if err == nil || !strings.Contains(err.Error(), "index") {
				t.Fatalf("want missing index error, got %v", err)
			}
			if len(m.Fields) != 2 || len(m.Edges) != 1 || m.Edges[0].Primary().Value.ScalarString() != "first" {
				t.Fatalf("unindexed edit changed the partial graph: %s", m)
			}
		})
	}
}
