package d2compiler_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	tassert "github.com/stretchr/testify/assert"

	"github.com/d2lang/util-go/assert"
	"github.com/d2lang/util-go/diff"
	"github.com/d2lang/util-go/mapfs"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
)

func TestCompileAST(t *testing.T) {
	t.Parallel()

	_, _, err := d2compiler.CompileAST(nil, nil)
	tassert.Error(t, err)

	g, _, err := d2compiler.Compile("main.d2", strings.NewReader("x: 'hello'\nx -> y -> z"), nil)
	assert.Success(t, err)
	copy, _, err := d2compiler.CompileAST(g.AST, nil)
	assert.Success(t, err)
	tassert.Equal(t, g.AST.Range, copy.AST.Range)
	tassert.NotSame(t, g.AST, copy.AST)
	edges := copy.AST.Nodes[1].MapKey.Edges
	tassert.NotSame(t, g.AST.Nodes[1].MapKey.Edges[0].Dst, edges[0].Dst)
	tassert.Same(t, edges[0].Dst, edges[1].Src)
	copy.AST.Nodes[0].MapKey.Value.SingleQuotedString.Value = "changed"
	tassert.Equal(t, "hello", g.AST.Nodes[0].MapKey.Value.SingleQuotedString.Value)
	tassert.Equal(t, "changed", copy.Objects[0].Label.MapKey.Value.SingleQuotedString.Value)
}

func TestNilFSDeniesImports(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "secret.d2"), []byte("disclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := d2compiler.Compile(filepath.Join(directory, "index.d2"), strings.NewReader("...@secret"), nil)
	if err == nil || !strings.Contains(err.Error(), "imports are disabled") {
		t.Fatalf("Compile error = %v, want imports-disabled error", err)
	}
}

func TestOpacityValidation(t *testing.T) {
	t.Parallel()

	const wantErr = `opacity.d2:1:18: expected "opacity" to be a number between 0.0 and 1.0`
	for _, value := range []string{
		"NaN", "nan", "NAN",
		"Inf", "+Inf", "-Inf",
		"Infinity", "+Infinity", "-Infinity",
	} {
		t.Run("reject_"+value, func(t *testing.T) {
			t.Parallel()
			_, _, err := d2compiler.Compile("opacity.d2", strings.NewReader("x.style.opacity: "+value), nil)
			assert.ErrorString(t, err, wantErr)
		})
	}

	for _, value := range []string{"0", "0.5", "1"} {
		t.Run("accept_"+value, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("opacity.d2", strings.NewReader("x.style.opacity: "+value), nil)
			assert.Success(t, err)
			assert.String(t, value, g.Objects[0].Style.Opacity.Value)
		})
	}
}

func TestGridCapacityLimit(t *testing.T) {
	t.Parallel()

	maxInt := int(^uint(0) >> 1)
	for _, tc := range []struct {
		name    string
		rows    int
		columns int
		wantErr string
	}{
		{name: "max_int_panic_regression", rows: maxInt, columns: maxInt, wantErr: fmt.Sprintf("exceeds the maximum of %d", d2graph.MaxGridDimension)},
		{name: "allocator_amplification_regression", rows: 20_000_000, columns: 20_000_000, wantErr: fmt.Sprintf("exceeds the maximum of %d", d2graph.MaxGridDimension)},
		{name: "exact_dimension_limit", rows: d2graph.MaxGridDimension, columns: 1},
		{name: "over_dimension_limit", rows: d2graph.MaxGridDimension + 1, columns: 1, wantErr: fmt.Sprintf("exceeds the maximum of %d", d2graph.MaxGridDimension)},
		{name: "exact_cell_limit", rows: 1_000, columns: 1_000},
		{name: "over_cell_limit", rows: 1_000, columns: 1_001, wantErr: fmt.Sprintf("exceed the limit of %d cells", d2graph.MaxGridCells)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			script := fmt.Sprintf("grid: {\n  layout: grid {rows: %d; columns: %d}\n  cell\n}", tc.rows, tc.columns)
			g, _, err := d2compiler.Compile("grid-capacity.d2", strings.NewReader(script), nil)
			if tc.wantErr == "" {
				assert.Success(t, err)
				tassert.NotNil(t, g)
				return
			}
			tassert.Nil(t, g)
			tassert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestSingleGridDimensionLimit(t *testing.T) {
	t.Parallel()

	for _, keyword := range []string{"rows", "columns"} {
		t.Run(keyword, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name    string
				value   int
				wantErr bool
			}{
				{name: "exact_limit", value: d2graph.MaxGridDimension},
				{name: "over_limit", value: d2graph.MaxGridDimension + 1, wantErr: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					script := fmt.Sprintf("grid: {\n  layout: grid {%s: %d}\n  cell\n}", keyword, tc.value)
					g, _, err := d2compiler.Compile("grid-dimension.d2", strings.NewReader(script), nil)
					if !tc.wantErr {
						assert.Success(t, err)
						tassert.NotNil(t, g)
						return
					}
					tassert.Nil(t, g)
					tassert.ErrorContains(t, err, fmt.Sprintf("%s %d exceeds the maximum of %d", keyword, tc.value, d2graph.MaxGridDimension))
				})
			}
		})
	}
}

func TestClassReferenceCycle(t *testing.T) {
	t.Parallel()

	_, _, err := d2compiler.Compile(
		"class-cycle.d2",
		strings.NewReader("classes: { x: { class: x } }\na.class: x"),
		nil,
	)
	assert.ErrorString(t, err, `class-cycle.d2:1:17: "class" cannot appear within "classes"
class-cycle.d2:1:17: class "x" forms a reference cycle`)
}

func TestCompositeVariableCycles(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		dsl  string
		want string
	}{
		{
			name: "self_descendant",
			dsl: `vars: {
  x: {
    y: ${x}
  }
}
a: ${x}`,
			want: `variable-cycle.d2:3:8: cyclic composite variable reference "x"`,
		},
		{
			name: "indirect",
			dsl: `vars: {
  x: {
    through-y: ${y}
  }
  y: {
    through-x: ${x}
  }
}
a: ${x}`,
			want: `variable-cycle.d2:6:16: cyclic composite variable reference "x"`,
		},
		{
			name: "edge",
			dsl: `vars: {
  x: {
    a -> b: ${x}
  }
}`,
			want: `variable-cycle.d2:3:13: cyclic composite variable reference "x"`,
		},
		{
			name: "map_self_spread",
			dsl: `vars: {
  x: {
    ...${x}
  }
}
a: ${x}`,
			want: `variable-cycle.d2:3:5: cyclic composite variable reference "x"`,
		},
		{
			name: "map_indirect_spread",
			dsl: `vars: {
  x: {
    ...${y}
  }
  y: {
    ...${x}
  }
}
a: ${x}`,
			want: `variable-cycle.d2:3:5: cyclic composite variable reference "y"
variable-cycle.d2:6:5: cyclic composite variable reference "x"`,
		},
		{
			name: "map_nested_indirect_spread",
			dsl: `vars: {
  x: {
    nested: {
      ...${y}
    }
  }
  y: {
    ...${x}
  }
}
a: ${x}`,
			want: `variable-cycle.d2:4:7: cyclic composite variable reference "y"
variable-cycle.d2:8:5: cyclic composite variable reference "x"`,
		},
		{
			name: "edge_map_nested_indirect_spread",
			dsl: `vars: {
  x: {
    a -> b: {
      ...${y}
    }
  }
  y: {
    ...${x}
  }
}
a: ${x}`,
			want: `variable-cycle.d2:4:7: cyclic composite variable reference "y"
variable-cycle.d2:8:5: cyclic composite variable reference "x"`,
		},
		{
			name: "array_self_spread",
			dsl: `vars: {
  x: [...${x}]
}
a.class: ${x}`,
			want: `variable-cycle.d2:2:7: cyclic composite variable reference "x"`,
		},
		{
			name: "array_indirect_spread",
			dsl: `vars: {
  x: [...${y}]
  y: [...${x}]
}
a.class: ${x}`,
			want: `variable-cycle.d2:2:7: cyclic composite variable reference "y"
variable-cycle.d2:3:7: cyclic composite variable reference "x"`,
		},
		{
			name: "array_nested_indirect_spread",
			dsl: `vars: {
  x: [[...${y}]]
  y: [...${x}]
}
a.class: ${x}`,
			want: `variable-cycle.d2:3:7: cyclic composite variable reference "x"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := d2compiler.Compile("variable-cycle.d2", strings.NewReader(tc.dsl), nil)
			assert.ErrorString(t, err, tc.want)
		})
	}
}

func TestCompositeVariableAliasingRemainsValid(t *testing.T) {
	t.Parallel()

	g, _, err := d2compiler.Compile("variable-alias.d2", strings.NewReader(`vars: {
  x: {
    child
  }
}
a: ${x}
b: ${x}`), nil)
	assert.Success(t, err)
	assert.Equal(t, 4, len(g.Objects))
	assert.String(t, "a.child", g.Objects[1].AbsID())
	assert.String(t, "b.child", g.Objects[3].AbsID())
}

func TestNumericLabelWithSubstitution(t *testing.T) {
	t.Parallel()

	const label = "x.label: 10${unit}"
	g, _, err := d2compiler.Compile("label.d2", strings.NewReader("vars: {unit: px}\n"+label), nil)
	assert.Success(t, err)
	assert.Equal(t, 1, len(g.Objects))
	assert.Equal(t, "10px", g.Objects[0].Label.Value)

	_, _, err = d2compiler.Compile("label.d2", strings.NewReader(label), nil)
	tassert.ErrorContains(t, err, `could not resolve variable "unit"`)
}

func TestCompositeVariableSpreadsRemainValid(t *testing.T) {
	t.Parallel()

	g, _, err := d2compiler.Compile("variable-spread.d2", strings.NewReader(`vars: {
  children: {
    child
  }
  tags: [one; two]
}
a: {
  ...${children}
  class: [...${tags}]
}`), nil)
	assert.Success(t, err)
	assert.Equal(t, 2, len(g.Objects))
	assert.String(t, "a.child", g.Objects[1].AbsID())
	assert.Equal(t, 2, len(g.Objects[0].Attributes.Classes))
	assert.String(t, "one", g.Objects[0].Attributes.Classes[0])
	assert.String(t, "two", g.Objects[0].Attributes.Classes[1])
}

func TestCompositeVariableForwardSpreadFailsClosed(t *testing.T) {
	t.Parallel()

	_, _, err := d2compiler.Compile("variable-forward-spread.d2", strings.NewReader(`vars: {
  x: {
    ...${y}
  }
  y: {
    ...${z}
  }
  z: {
    leaf
  }
}
a: ${x}`), nil)
	assert.ErrorString(t, err, `variable-forward-spread.d2:3:5: cannot spread composite variable "y" before its spread substitutions are resolved`)
}

func TestEdgeLinkBecomesLabel(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		script    string
		link      string
		wantLabel string
	}{
		{name: "direct", script: `x -> y: {link: https://google.com}`, link: "https://google.com", wantLabel: "https://google.com"},
		{
			name:      "class",
			script:    `classes: {linked: {link: https://class.example}}; x -> y: {class: linked}`,
			link:      "https://class.example",
			wantLabel: "https://class.example",
		},
		{
			name:      "local_override",
			script:    `classes: {linked: {link: https://class.example}}; x -> y: {class: linked; link: https://local.example}`,
			link:      "https://local.example",
			wantLabel: "https://local.example",
		},
		{
			name:      "explicit_empty_label",
			script:    `x -> y: {label: ""; link: https://empty.example}`,
			link:      "https://empty.example",
			wantLabel: "",
		},
		{
			name:      "explicit_empty_primary_label",
			script:    `x -> y: "" {link: https://empty.example}`,
			link:      "https://empty.example",
			wantLabel: "",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			g, _, err := d2compiler.Compile("edge-link.d2", strings.NewReader(tc.script), nil)
			assert.Success(t, err)
			if len(g.Edges) != 1 {
				t.Fatalf("edges = %d, want 1", len(g.Edges))
			}
			if g.Edges[0].Link == nil {
				t.Fatal("edge link is nil")
			}
			if g.Edges[0].Label.Value != tc.wantLabel || g.Edges[0].Link.Value != tc.link {
				t.Fatalf("edge label/link = %q/%q, want %q/%q", g.Edges[0].Label.Value, g.Edges[0].Link.Value, tc.wantLabel, tc.link)
			}
		})
	}
}

func TestEdgeLinkLabelMatchesValidatedBoardLinks(t *testing.T) {
	t.Parallel()

	type edgeExpect struct {
		wantLink  string // empty means nil link
		wantLabel string
	}
	checkEdges := func(t *testing.T, board string, edges []*d2graph.Edge, want []edgeExpect) {
		t.Helper()
		if len(edges) != len(want) {
			t.Fatalf("%s: edges = %d, want %d", board, len(edges), len(want))
		}
		for i, exp := range want {
			gotLink := ""
			if edges[i].Link != nil {
				gotLink = edges[i].Link.Value
			}
			if exp.wantLink == "" && edges[i].Link != nil {
				t.Errorf("%s edge[%d]: link = %q, want nil", board, i, gotLink)
			} else if exp.wantLink != "" && (edges[i].Link == nil || gotLink != exp.wantLink) {
				t.Errorf("%s edge[%d]: link = %v, want %q", board, i, edges[i].Link, exp.wantLink)
			}
			if edges[i].Label.Value != exp.wantLabel {
				t.Errorf("%s edge[%d]: label = %q, want %q", board, i, edges[i].Label.Value, exp.wantLabel)
			}
		}
	}

	t.Run("repros_and_explicit_labels", func(t *testing.T) {
		t.Parallel()
		src := `
classes: {
  blank: { label: "" }
  broken: { link: steps.missing }
}
a -> b: { link: steps.missing }
c -> d: { link: "layers.html?v=1" }
e -> f: { link: layers.docs/page.html }
g -> h: { link: root }
i -> j: { link: layers.target }
k -> l: { link: https://example.com }
m -> n: "" { link: "layers.html?v=1" }
o -> p: "" { link: layers.target }
q -> r: { label: ""; link: layers.target }
s -> t: { class: blank; link: "layers.html?v=1" }
u -> v: { class: broken }
w -> x: "Go" { link: steps.missing }
y -> z: "root.steps.missing" { link: steps.missing }
aa -> ab: "root.layers.html?v=1" { link: "layers.html?v=1" }
layers: {
  target: { z }
  self: {
    e -> f: { link: root.layers.self }
    g -> h: "root.layers.self" { link: root.layers.self }
    i -> j: { link: root }
  }
}
`
		g, _, err := d2compiler.Compile("repros.d2", strings.NewReader(src), nil)
		assert.Success(t, err)
		checkEdges(t, "root", g.Edges, []edgeExpect{
			{wantLink: "", wantLabel: ""},
			{wantLink: "layers.html?v=1", wantLabel: "layers.html?v=1"},
			{wantLink: "layers.docs/page.html", wantLabel: "layers.docs/page.html"},
			{wantLink: "", wantLabel: ""},
			{wantLink: "root.layers.target", wantLabel: "root.layers.target"},
			{wantLink: "https://example.com", wantLabel: "https://example.com"},
			{wantLink: "layers.html?v=1", wantLabel: ""},
			{wantLink: "root.layers.target", wantLabel: ""},
			{wantLink: "root.layers.target", wantLabel: ""},
			{wantLink: "layers.html?v=1", wantLabel: ""},
			{wantLink: "", wantLabel: ""},
			{wantLink: "", wantLabel: "Go"},
			{wantLink: "", wantLabel: "root.steps.missing"},
			{wantLink: "layers.html?v=1", wantLabel: "root.layers.html?v=1"},
		})
		self := g.GetBoard("self")
		if self == nil {
			t.Fatal("missing layers.self")
		}
		checkEdges(t, "layers.self", self.Edges, []edgeExpect{
			{wantLink: "", wantLabel: ""},
			{wantLink: "", wantLabel: "root.layers.self"},
			{wantLink: "root", wantLabel: "root"},
		})
	})

	t.Run("nested_boards_and_inheritance", func(t *testing.T) {
		t.Parallel()
		src := `
a -> b: { link: layers.target }
c -> d: { link: scenarios.self_target }
layers: {
  target: { z }
  outer: {
    steps: {
      one: {
        a -> b: { link: steps.missing }
        c -> d: { link: "layers.html?v=1" }
        e -> f: { link: _.steps.one }
        g -> h: { link: _ }
      }
    }
  }
}
scenarios: {
  self_target: { z }
  override_missing: { (a -> b)[0].link: steps.missing }
  override_empty: { (a -> b)[0]: "" }
  override_custom: { (a -> b)[0]: "Custom" }
  override_relative: { (a -> b)[0].link: "layers.html?v=1" }
}
`
		g, _, err := d2compiler.Compile("boards.d2", strings.NewReader(src), nil)
		assert.Success(t, err)
		checkEdges(t, "root", g.Edges, []edgeExpect{
			{wantLink: "root.layers.target", wantLabel: "root.layers.target"},
			{wantLink: "root.scenarios.self_target", wantLabel: "root.scenarios.self_target"},
		})
		checkEdges(t, "layers.outer.steps.one", g.GetBoard("outer").GetBoard("one").Edges, []edgeExpect{
			{wantLink: "", wantLabel: ""},
			{wantLink: "layers.html?v=1", wantLabel: "layers.html?v=1"},
			{wantLink: "", wantLabel: ""},
			{wantLink: "root.layers.outer", wantLabel: "root.layers.outer"},
		})
		checkEdges(t, "scenarios.self_target", g.GetBoard("self_target").Edges, []edgeExpect{
			{wantLink: "root.layers.target", wantLabel: "root.layers.target"},
			{wantLink: "", wantLabel: ""},
		})
		checkEdges(t, "scenarios.override_missing", g.GetBoard("override_missing").Edges, []edgeExpect{
			{wantLink: "", wantLabel: ""},
			{wantLink: "root.scenarios.self_target", wantLabel: "root.scenarios.self_target"},
		})
		checkEdges(t, "scenarios.override_empty", g.GetBoard("override_empty").Edges, []edgeExpect{
			{wantLink: "root.layers.target", wantLabel: ""},
			{wantLink: "root.scenarios.self_target", wantLabel: "root.scenarios.self_target"},
		})
		checkEdges(t, "scenarios.override_custom", g.GetBoard("override_custom").Edges, []edgeExpect{
			{wantLink: "root.layers.target", wantLabel: "Custom"},
			{wantLink: "root.scenarios.self_target", wantLabel: "root.scenarios.self_target"},
		})
		checkEdges(t, "scenarios.override_relative", g.GetBoard("override_relative").Edges, []edgeExpect{
			{wantLink: "layers.html?v=1", wantLabel: "layers.html?v=1"},
			{wantLink: "root.scenarios.self_target", wantLabel: "root.scenarios.self_target"},
		})
	})

	t.Run("legend_edges", func(t *testing.T) {
		t.Parallel()
		src := `
a -> b
vars: {
  d2-legend: {
    x -> y: { link: https://example.com }
    p -> q: { link: "layers.html?v=1" }
    m -> n: { link: steps.missing }
  }
}
`
		g, _, err := d2compiler.Compile("legend.d2", strings.NewReader(src), nil)
		assert.Success(t, err)
		if g.Legend == nil {
			t.Fatal("missing legend")
		}
		checkEdges(t, "legend", g.Legend.Edges, []edgeExpect{
			{wantLink: "https://example.com", wantLabel: "https://example.com"},
			{wantLink: "layers.html?v=1", wantLabel: "layers.html?v=1"},
			{wantLink: "", wantLabel: ""},
		})
	})

	t.Run("label_dependent_validations_follow_resolved_links", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			script  string
			wantErr string
		}{
			{
				name:   "highlight_with_external_link",
				script: `a -> b: { link: https://example.com; annotation.shape: highlight }`,
			},
			{
				name:   "highlight_with_valid_board_link",
				script: `a -> b: { link: layers.x; annotation.shape: highlight }; layers.x: { c }`,
			},
			{
				name:   "highlight_with_restored_relative_link",
				script: `a -> b: { link: "layers.html?v=1"; annotation.shape: highlight }`,
			},
			{
				name:    "highlight_with_missing_board_link",
				script:  `a -> b: { link: steps.missing; annotation.shape: highlight }`,
				wantErr: `this connection has none; use trace`,
			},
			{
				name:    "highlight_with_self_board_link",
				script:  `layers.self: { a -> b: { link: root.layers.self; annotation.shape: highlight } }`,
				wantErr: `this connection has none; use trace`,
			},
			{
				name:    "highlight_with_explicit_empty_label_and_link",
				script:  `a -> b: "" { link: https://example.com; annotation.shape: highlight }`,
				wantErr: `this connection has none; use trace`,
			},
			{
				name:   "icon_near_with_external_link",
				script: `a -> b: { link: https://example.com; icon.shape: circle; icon.near: top-left }`,
			},
			{
				name:   "icon_near_with_restored_relative_link",
				script: `a -> b: { link: "layers.html?v=1"; icon.shape: circle; icon.near: top-left }`,
			},
			{
				name:    "icon_near_with_missing_board_link",
				script:  `a -> b: { link: steps.missing; icon.shape: circle; icon.near: top-left }`,
				wantErr: `connection icon.near`,
			},
			{
				name:    "icon_near_with_self_board_link",
				script:  `layers.self: { a -> b: { link: root.layers.self; icon.shape: circle; icon.near: top-left } }`,
				wantErr: `connection icon.near`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				_, _, err := d2compiler.Compile("validation.d2", strings.NewReader(tc.script), nil)
				if tc.wantErr == "" {
					assert.Success(t, err)
				} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want error containing %q", err, tc.wantErr)
				}
			})
		}
	})
}

func TestCompileRejectsDangerousOrdinaryLinks(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		script string
	}{
		{name: "shape_javascript", script: `x.link: javascript:alert(1)`},
		{name: "shape_encoded_javascript", script: `x.link: "j&#x61;va%73cript:alert(1)"`},
		{name: "shape_unsafe_data", script: `x.link: "data:text/html,<script>alert(1)</script>"`},
		{name: "connection_vbscript", script: `x -> y: {link: vbscript:msgbox(1)}`},
		{name: "connection_obfuscated_javascript", script: "x -> y: {link: \"java\tscript:alert(1)\"}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("dangerous-link.d2", strings.NewReader(tc.script), nil)
			tassert.Nil(t, g)
			tassert.ErrorContains(t, err, "link uses an unsafe URL scheme")
		})
	}
}

func TestCompilePreservesSafeOrdinaryLinks(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		script string
	}{
		{name: "https_shape", script: `x.link: https://example.com`},
		{name: "mailto_connection", script: `x -> y: {link: mailto:security@example.com}`},
		{name: "app_scheme", script: `x.link: vscode://file/example.go:10:2`},
		{name: "safe_raster_data", script: `x.link: "data:image/png;base64,iVBORw0KGgo="`},
		{name: "board", script: `x.link: layers.details; layers: {details: {y}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _, err := d2compiler.Compile("safe-link.d2", strings.NewReader(tc.script), nil)
			tassert.NoError(t, err)
			tassert.NotNil(t, g)
		})
	}
}

func TestRelativeFileLinksAndMissingBoards(t *testing.T) {
	fs := fstest.MapFS{"card.d2": {Data: []byte(`a.link: next.svg; b.link: docs/page.html`)}}
	src := `...@card
c.link: readme.md?raw=1
query.link: "layers.html?download=1"
file.link: layers.docs/page.html
layers: {"reports/index": {target}}
real.link: 'layers."reports/index"'
x -> y: {link: steps.missingEdge}
bad.link: steps.missing
steps: {one: {}; two: {prev.link: _.steps.one; wrong.link: _.one}}`
	var warnings []d2ast.Error
	ctx := d2compiler.WithWarningHandler(t.Context(), func(w d2ast.Error) { warnings = append(warnings, w) })
	g, _, err := d2compiler.Compile("main.d2", strings.NewReader(src), &d2compiler.CompileOptions{FS: fs, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"a": "next.svg", "b": "docs/page.html", "c": "readme.md?raw=1", "query": "layers.html?download=1", "file": "layers.docs/page.html", "prev": "root.steps.one"} {
		obj, ok := g.Steps[1].Root.HasChild([]string{id})
		if !ok || obj.Link == nil || obj.Link.Value != want {
			t.Errorf("missing expected link %s = %q", id, want)
		}
	}
	real, ok := g.Root.HasChild([]string{"real"})
	if !ok || real.Link == nil || !strings.HasPrefix(real.Link.Value, "root.layers.") {
		t.Fatal("quoted board name was treated as a relative URL")
	}
	if g.Edges[0].Link != nil || g.Edges[0].Label.Value != "" || len(warnings) != 3 {
		t.Fatalf("edge link/label = %v/%q, warnings = %v, want nil/\"\" and one per unresolved source link", g.Edges[0].Link, g.Edges[0].Label.Value, warnings)
	}
}

func TestCompile(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		text string
		// For tests that use imports, define `index.d2` as text and other files here
		files map[string]string

		expErr     string
		assertions func(t *testing.T, g *d2graph.Graph)
	}{
		{
			name: "basic_shape",

			text: `
x: {
  shape: circle
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatalf("expected 1 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}

				if g.Objects[0].Shape.Value != d2target.ShapeCircle {
					t.Fatalf("expected g.Objects[0].Shape.Value to be circle: %#v", g.Objects[0].Shape.Value)
				}

			},
		},
		{
			name: "basic_style",

			text: `
x: {
	style.opacity: 0.4
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatalf("expected 1 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}

				if g.Objects[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("expected g.Objects[0].Style.Opacity.Value to be 0.4: %#v", g.Objects[0].Style.Opacity.Value)
				}

			},
		},
		{
			name: "image_style",

			text: `hey: "" {
  icon: https://icons.terrastruct.com/essentials/004-picture.svg
  shape: image
  style.stroke: "#0D32B2"
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatalf("expected 1 objects: %#v", g.Objects)
				}
			},
		},
		{
			name: "dimensions_on_nonimage",

			text: `hey: "" {
  shape: hexagon
	width: 200
	height: 230
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatalf("expected 1 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "hey" {
					t.Fatalf("expected g.Objects[0].ID to be 'hey': %#v", g.Objects[0])
				}
				if g.Objects[0].Shape.Value != d2target.ShapeHexagon {
					t.Fatalf("expected g.Objects[0].Shape.Value to be hexagon: %#v", g.Objects[0].Shape.Value)
				}
				if g.Objects[0].WidthAttr.Value != "200" {
					t.Fatalf("expected g.Objects[0].Width.Value to be 200: %#v", g.Objects[0].WidthAttr.Value)
				}
				if g.Objects[0].HeightAttr.Value != "230" {
					t.Fatalf("expected g.Objects[0].Height.Value to be 230: %#v", g.Objects[0].HeightAttr.Value)
				}
			},
		},
		{
			name: "positions",
			text: `hey: {
	top: 200
	left: 230
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "200", g.Objects[0].Top.Value)
			},
		},
		{
			name: "reserved_missing_values",
			text: `foobar: {
  width
  bottom
  left
  right
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/reserved_missing_values.d2:2:3: reserved field "width" must have a value
d2/testdata/d2compiler/TestCompile/reserved_missing_values.d2:4:3: reserved field "left" must have a value`,
		},
		{
			name: "positions_negative",
			text: `hey: {
	top: 200
	left: -200
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/positions_negative.d2:3:8: left must be a non-negative integer: "-200"`,
		},
		{
			name: "equal_dimensions_on_circle",

			text: `hey: "" {
	shape: circle
	width: 200
	height: 230
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/equal_dimensions_on_circle.d2:3:2: width and height must be equal for circle shapes
d2/testdata/d2compiler/TestCompile/equal_dimensions_on_circle.d2:4:2: width and height must be equal for circle shapes`,
		},
		{
			name: "single_dimension_on_circle",

			text: `hey: "" {
	shape: circle
	height: 230
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatalf("expected 1 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "hey" {
					t.Fatalf("expected ID to be 'hey': %#v", g.Objects[0])
				}
				if g.Objects[0].Shape.Value != d2target.ShapeCircle {
					t.Fatalf("expected Attributes.Shape.Value to be circle: %#v", g.Objects[0].Shape.Value)
				}
				if g.Objects[0].WidthAttr != nil {
					t.Fatalf("expected Attributes.Width to be nil: %#v", g.Objects[0].WidthAttr)
				}
				if g.Objects[0].HeightAttr == nil {
					t.Fatalf("Attributes.Height is nil")
				}
			},
		},
		{
			name: "dimensions_on_containers",
			text: `
containers: {
	circle container: {
		shape: circle
		width: 512

		diamond: {
			shape: diamond
			width: 128
			height: 64
		}
	}
	diamond container: {
		shape: diamond
		width: 512
		height: 256

		circle: {
			shape: circle
			width: 128
		}
	}
	oval container: {
		shape: oval
		width: 512
		height: 256

		hexagon: {
			shape: hexagon
			width: 128
			height: 64
		}
	}
	hexagon container: {
		shape: hexagon
		width: 512
		height: 256

		oval: {
			shape: oval
			width: 128
			height: 64
		}
	}
}
`,
		},
		{
			name: "dimension_with_style",

			text: `x: {
  width: 200
  style.multiple: true
}
`,
		},
		{
			name: "basic_icon",

			text: `hey: "" {
  icon: https://icons.terrastruct.com/essentials/004-picture.svg
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if g.Objects[0].Icon == nil {
					t.Fatal("Attribute icon is nil")
				}
			},
		},
		{
			name: "fill-pattern",
			text: `x: {
	style: {
    fill-pattern: dots
  }
}
`,
		},
		{
			name: "invalid-fill-pattern",
			text: `x: {
	style: {
    fill-pattern: ddots
  }
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/invalid-fill-pattern.d2:3:19: expected "fill-pattern" to be one of: none, dots, lines, grain, paper`,
		},
		{
			name: "shape_unquoted_hex",

			text: `x: {
	style: {
    fill: #ffffff
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "#ffffff", g.Objects[0].Style.Fill.Value)
			},
		},
		{
			name: "edge_unquoted_hex",

			text: `x -> y: {
	style: {
    fill: #ffffff
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "#ffffff", g.Edges[0].Style.Fill.Value)
			},
		},
		{
			name: "blank_underscore",

			text: `x: {
  y
  _
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/blank_underscore.d2:3:3: field key must contain more than underscores`,
		},
		{
			name: "image_non_style",

			text: `x: {
  shape: image
  icon: https://icons.terrastruct.com/aws/_Group%20Icons/EC2-instance-container_light-bg.svg
  name: y
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/image_non_style.d2:4:3: image shapes cannot have children.`,
		},
		{
			name: "image_children_Steps",

			text: `x: {
  icon: https://icons.terrastruct.com/aws/_Group%20Icons/EC2-instance-container_light-bg.svg
  shape: image
  Steps
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/image_children_Steps.d2:4:3: image shapes cannot have children.`,
		},
		{
			name: "name-with-dot-underscore",
			text: `A: {
  _.C
}

"D.E": {
  _.C
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 3, len(g.Objects))
			},
		},
		{
			name: "stroke-width",

			text: `hey {
  style.stroke-width: 0
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatalf("expected 1 objects: %#v", g.Objects)
				}
				if g.Objects[0].Style.StrokeWidth.Value != "0" {
					t.Fatalf("unexpected")
				}
			},
		},
		{
			name: "illegal-stroke-width",

			text: `hey {
  style.stroke-width: -1
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/illegal-stroke-width.d2:2:23: expected "stroke-width" to be a number between 0 and 15`,
		},
		{
			name: "underscore_parent_create",

			text: `
x: {
	_.y
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Root.ChildrenArray) != 2 {
					t.Fatalf("expected 2 objects at the root: %#v", len(g.Root.ChildrenArray))
				}

			},
		},
		{
			name: "underscore_unresolved_obj",

			text: `
x: {
	_.y
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "y", g.Objects[1].ID)
				tassert.Equal(t, g.Objects[0].AbsID(), g.Objects[1].References[0].ScopeObj.AbsID())
			},
		},
		{
			name: "underscore_connection",
			text: `a: {
  _.c.d -> _.c.b
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 4, len(g.Objects))
				tassert.Equal(t, 1, len(g.Edges))
			},
		},
		{
			name: "underscore_parent_not_root",

			text: `
x: {
  y: {
    _.z
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Root.ChildrenArray) != 1 {
					t.Fatalf("expected 1 object at the root: %#v", len(g.Root.ChildrenArray))
				}
				if len(g.Objects[0].ChildrenArray) != 2 {
					t.Fatalf("expected 2 objects within x: %v", len(g.Objects[0].ChildrenArray))
				}

			},
		},
		{
			name: "underscore_parent_preference_1",

			text: `
x: {
	_.y: "All we are given is possibilities -- to make ourselves one thing or another."
}
y: "But it's real.  And if it's real it can be affected ...  we may not be able"
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Root.ChildrenArray) != 2 {
					t.Fatalf("expected 2 objects at the root: %#v", len(g.Root.ChildrenArray))
				}
				if g.Objects[1].Label.Value != "But it's real.  And if it's real it can be affected ...  we may not be able" {
					t.Fatalf("expected g.Objects[1].Label.Value to be last value: %#v", g.Objects[1].Label.Value)
				}
			},
		},
		{
			name: "underscore_parent_preference_2",

			text: `
y: "But it's real.  And if it's real it can be affected ...  we may not be able"
x: {
	_.y: "All we are given is possibilities -- to make ourselves one thing or another."
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "y" {
					t.Fatalf("expected g.Objects[0].ID to be y: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "x" {
					t.Fatalf("expected g.Objects[1].ID to be x: %#v", g.Objects[1])
				}

				if len(g.Root.ChildrenArray) != 2 {
					t.Fatalf("expected 2 objects at the root: %#v", len(g.Root.ChildrenArray))
				}
				if g.Objects[0].Label.Value != "All we are given is possibilities -- to make ourselves one thing or another." {
					t.Fatalf("expected g.Objects[0].Label.Value to be last value: %#v", g.Objects[0].Label.Value)
				}
			},
		},
		{
			name: "underscore_parent_squared",

			text: `
x: {
  y: {
    _._.z
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", len(g.Objects))
				}

				if len(g.Root.ChildrenArray) != 2 {
					t.Fatalf("expected 2 objects at the root: %#v", len(g.Root.ChildrenArray))
				}
			},
		},
		{
			name: "underscore_parent_root",

			text: `
_.x
`,
			expErr: `d2/testdata/d2compiler/TestCompile/underscore_parent_root.d2:2:1: invalid underscore: no parent`,
		},
		{
			name: "underscore_parent_middle_path",

			text: `
x: {
  y._.z
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/underscore_parent_middle_path.d2:3:5: parent "_" can only be used in the beginning of paths, e.g. "_.x"`,
		},
		{
			name: "underscore_parent_sandwich_path",

			text: `
x: {
  _.z._
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/underscore_parent_sandwich_path.d2:3:7: parent "_" can only be used in the beginning of paths, e.g. "_.x"`,
		},
		{
			name: "underscore_edge",

			text: `
x: {
  _.y -> _.x
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "y" {
					t.Fatalf("expected g.Edges[0].Src.ID to be y: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "x" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be x: %#v", g.Edges[0])
				}
				if g.Edges[0].SrcArrow {
					t.Fatalf("expected g.Edges[0].SrcArrow to be false: %#v", g.Edges[0])
				}
				if !g.Edges[0].DstArrow {
					t.Fatalf("expected g.Edges[0].DstArrow to be true: %#v", g.Edges[0])
				}
			},
		},
		{
			name: "underscore_edge_chain",

			text: `
x: {
  _.y -> _.x -> _.z
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}
				if g.Objects[2].ID != "z" {
					t.Fatalf("expected g.Objects[2].ID to be z: %#v", g.Objects[2])
				}

				if len(g.Edges) != 2 {
					t.Fatalf("expected 2 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "y" {
					t.Fatalf("expected g.Edges[0].Src.ID to be y: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "x" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be x: %#v", g.Edges[0])
				}
				if g.Edges[1].Src.ID != "x" {
					t.Fatalf("expected g.Edges[1].Src.ID to be x: %#v", g.Edges[1])
				}
				if g.Edges[1].Dst.ID != "z" {
					t.Fatalf("expected g.Edges[1].Dst.ID to be z: %#v", g.Edges[1])
				}
			},
		},
		{
			name: "md_block_string_err",

			text: `test: |md
  # What about pipes

  Will escaping \| work?
|
`,
			expErr: `d2/testdata/d2compiler/TestCompile/md_block_string_err.d2:4:19: unexpected text after md block string. See https://d2lang.com/tour/text#advanced-block-strings.
d2/testdata/d2compiler/TestCompile/md_block_string_err.d2:5:1: block string must be terminated with |`,
		},
		{
			name:   "no_empty_block_string",
			text:   `Text: |md |`,
			expErr: `d2/testdata/d2compiler/TestCompile/no_empty_block_string.d2:1:1: block string cannot be empty`,
		},
		{
			name:   "no_white_spaces_only_block_string",
			text:   `Text: |md      |`,
			expErr: `d2/testdata/d2compiler/TestCompile/no_white_spaces_only_block_string.d2:1:1: block string cannot be empty`,
		},
		{
			name: "no_new_lines_only_block_string",
			text: `Text: |md


|`,
			expErr: `d2/testdata/d2compiler/TestCompile/no_new_lines_only_block_string.d2:1:1: block string cannot be empty`,
		},
		{
			name: "underscore_edge_existing",

			text: `
a -> b: "Can you imagine how life could be improved if we could do away with"
x: {
	_.a -> _.b: "Well, it's garish, ugly, and derelicts have used it for a toilet."
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if len(g.Edges) != 2 {
					t.Fatalf("expected 2 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "a" {
					t.Fatalf("expected g.Edges[0].Src.ID to be a: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "b" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be b: %#v", g.Edges[0])
				}
				if g.Edges[1].Src.ID != "a" {
					t.Fatalf("expected g.Edges[1].Src.ID to be a: %#v", g.Edges[1])
				}
				if g.Edges[1].Dst.ID != "b" {
					t.Fatalf("expected g.Edges[1].Dst.ID to be b: %#v", g.Edges[1])
				}
				if g.Edges[0].Label.Value != "Can you imagine how life could be improved if we could do away with" {
					t.Fatalf("unexpected g.Edges[0].Label: %#v", g.Edges[0].Label)
				}
				if g.Edges[1].Label.Value != "Well, it's garish, ugly, and derelicts have used it for a toilet." {
					t.Fatalf("unexpected g.Edges[1].Label: %#v", g.Edges[1].Label)
				}
			},
		},
		{
			name: "underscore_edge_index",

			text: `
a -> b: "Can you imagine how life could be improved if we could do away with"
x: {
	(_.a -> _.b)[0]: "Well, it's garish, ugly, and derelicts have used it for a toilet."
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "a" {
					t.Fatalf("expected g.Edges[0].Src.ID to be a: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "b" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be b: %#v", g.Edges[0])
				}
				if g.Edges[0].Label.Value != "Well, it's garish, ugly, and derelicts have used it for a toilet." {
					t.Fatalf("unexpected g.Edges[0].Label: %#v", g.Edges[0].Label)
				}
			},
		},
		{
			name: "legend",

			text: `
			vars: {
  d2-legend: "凡例"{
    User: "A person who interacts with the system" {
      shape: person
      style: {
        fill: "#f5f5f5"
      }
    }

    Database: "Stores application data" {
      shape: cylinder
      style.fill: "#b5d3ff"
    }

    HiddenShape: "This should not appear in the legend" {
      style.opacity: 0
    }

    User -> Database: "Reads data" {
      style.stroke: "blue"
    }

    Database -> User: "Returns results" {
      style.stroke-dash: 5
    }
  }
}

user: User
db: Database
user -> db: Uses
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if g.Legend == nil {
					t.Fatal("Expected Legend to be non-nil")
					return
				}

				if g.Legend.Label != "凡例" {
					t.Errorf("Expected label")
				}

				// 2. Verify the correct objects are in the legend
				if len(g.Legend.Objects) != 2 {
					t.Errorf("Expected 2 objects in legend, got %d", len(g.Legend.Objects))
				}

				// Check for User object
				hasUser := false
				hasDatabase := false
				for _, obj := range g.Legend.Objects {
					if obj.ID == "User" {
						hasUser = true
						if obj.Shape.Value != "person" {
							t.Errorf("User shape incorrect, expected 'person', got: %s", obj.Shape.Value)
						}
					} else if obj.ID == "Database" {
						hasDatabase = true
						if obj.Shape.Value != "cylinder" {
							t.Errorf("Database shape incorrect, expected 'cylinder', got: %s", obj.Shape.Value)
						}
					} else if obj.ID == "HiddenShape" {
						t.Errorf("HiddenShape should not be in legend due to opacity: 0")
					}
				}

				if !hasUser {
					t.Errorf("User object missing from legend")
				}
				if !hasDatabase {
					t.Errorf("Database object missing from legend")
				}

				// 3. Verify the correct edges are in the legend
				if len(g.Legend.Edges) != 2 {
					t.Errorf("Expected 2 edges in legend, got %d", len(g.Legend.Edges))
				}

				// Check for expected edges
				hasReadsEdge := false
				hasReturnsEdge := false
				for _, edge := range g.Legend.Edges {
					if edge.Label.Value == "Reads data" {
						hasReadsEdge = true
						// Check edge properties
						if edge.Style.Stroke == nil {
							t.Errorf("Reads edge stroke is nil")
						} else if edge.Style.Stroke.Value != "blue" {
							t.Errorf("Reads edge stroke incorrect, expected 'blue', got: %s", edge.Style.Stroke.Value)
						}
					} else if edge.Label.Value == "Returns results" {
						hasReturnsEdge = true
						// Check edge properties
						if edge.Style.StrokeDash == nil {
							t.Errorf("Returns edge stroke-dash is nil")
						} else if edge.Style.StrokeDash.Value != "5" {
							t.Errorf("Returns edge stroke-dash incorrect, expected '5', got: %s", edge.Style.StrokeDash.Value)
						}
					} else if edge.Label.Value == "Hidden connection" {
						t.Errorf("Hidden connection should not be in legend due to opacity: 0")
					}
				}

				if !hasReadsEdge {
					t.Errorf("'Reads data' edge missing from legend")
				}
				if !hasReturnsEdge {
					t.Errorf("'Returns results' edge missing from legend")
				}

				// 4. Verify the regular diagram content is still there
				userObj, hasUserObj := g.Root.HasChild([]string{"user"})
				if !hasUserObj {
					t.Errorf("Main diagram missing 'user' object")
				} else if userObj.Label.Value != "User" {
					t.Errorf("User label incorrect, expected 'User', got: %s", userObj.Label.Value)
				}

				dbObj, hasDBObj := g.Root.HasChild([]string{"db"})
				if !hasDBObj {
					t.Errorf("Main diagram missing 'db' object")
				} else if dbObj.Label.Value != "Database" {
					t.Errorf("DB label incorrect, expected 'Database', got: %s", dbObj.Label.Value)
				}

				// Check the main edge
				if len(g.Edges) == 0 {
					t.Errorf("No edges found in main diagram")
				} else {
					mainEdge := g.Edges[0]
					if mainEdge.Label.Value != "Uses" {
						t.Errorf("Main edge label incorrect, expected 'Uses', got: %s", mainEdge.Label.Value)
					}
				}
			},
		},
		{
			name: "underscore_edge_nested",

			text: `
x: {
	y: {
		_._.z -> _.y
	}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.AbsID() != "z" {
					t.Fatalf("expected g.Edges[0].Src.AbsID() to be z: %#v", g.Edges[0].Src.AbsID())
				}
				if g.Edges[0].Dst.AbsID() != "x.y" {
					t.Fatalf("expected g.Edges[0].Dst.AbsID() to be x.y: %#v", g.Edges[0].Dst.AbsID())
				}
			},
		},
		{
			name: "edge",

			text: `
x -> y
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "x" {
					t.Fatalf("expected g.Edges[0].Src.ID to be x: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "y" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be y: %#v", g.Edges[0])
				}
				if g.Edges[0].SrcArrow {
					t.Fatalf("expected g.Edges[0].SrcArrow to be false: %#v", g.Edges[0])
				}
				if !g.Edges[0].DstArrow {
					t.Fatalf("expected g.Edges[0].DstArrow to be true: %#v", g.Edges[0])
				}
			},
		},
		{
			name: "edge_chain",

			text: `
x -> y -> z: "The kids will love our inflatable slides"
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}
				if g.Objects[2].ID != "z" {
					t.Fatalf("expected g.Objects[2].ID to be z: %#v", g.Objects[2])
				}

				if len(g.Edges) != 2 {
					t.Fatalf("expected 2 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "x" {
					t.Fatalf("expected g.Edges[0].Src.ID to be x: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "y" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be y: %#v", g.Edges[0])
				}
				if g.Edges[1].Src.ID != "y" {
					t.Fatalf("expected g.Edges[1].Src.ID to be x: %#v", g.Edges[1])
				}
				if g.Edges[1].Dst.ID != "z" {
					t.Fatalf("expected g.Edges[1].Dst.ID to be y: %#v", g.Edges[1])
				}

				if g.Edges[0].Label.Value != "The kids will love our inflatable slides" {
					t.Fatalf("unexpected g.Edges[0].Label: %#v", g.Edges[0].Label.Value)
				}
				if g.Edges[1].Label.Value != "The kids will love our inflatable slides" {
					t.Fatalf("unexpected g.Edges[1].Label: %#v", g.Edges[1].Label.Value)
				}
			},
		},
		{
			name: "edge_index",

			text: `
x -> y: one
(x -> y)[0]: two
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "x" {
					t.Fatalf("expected g.Edges[0].Src.ID to be x: %#v", g.Edges[0].Src)
				}
				if g.Edges[0].Dst.ID != "y" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be y: %#v", g.Edges[0].Dst)
				}
				if g.Edges[0].SrcArrow {
					t.Fatalf("expected g.Edges[0].SrcArrow to be false: %#v", g.Edges[0].SrcArrow)
				}
				if !g.Edges[0].DstArrow {
					t.Fatalf("expected g.Edges[0].DstArrow to be true: %#v", g.Edges[0].DstArrow)
				}
				if g.Edges[0].Label.Value != "two" {
					t.Fatalf("expected g.Edges[0].Label to be two: %#v", g.Edges[0].Label)
				}
			},
		},
		{
			name: "edge_index_nested",

			text: `
b: {
	x -> y: one
	(x -> y)[0]: two
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "b" {
					t.Fatalf("expected g.Objects[0].ID to be b: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "x" {
					t.Fatalf("expected g.Objects[1].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[2].ID != "y" {
					t.Fatalf("expected g.Objects[2].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.AbsID() != "b.x" {
					t.Fatalf("expected g.Edges[0].Src.AbsoluteID() to be x: %#v", g.Edges[0].Src)
				}
				if g.Edges[0].Dst.AbsID() != "b.y" {
					t.Fatalf("expected g.Edges[0].Dst.AbsoluteID() to be y: %#v", g.Edges[0].Dst)
				}
				if g.Edges[0].SrcArrow {
					t.Fatalf("expected g.Edges[0].SrcArrow to be false: %#v", g.Edges[0].SrcArrow)
				}
				if !g.Edges[0].DstArrow {
					t.Fatalf("expected g.Edges[0].DstArrow to be true: %#v", g.Edges[0].DstArrow)
				}
				if g.Edges[0].Label.Value != "two" {
					t.Fatalf("expected g.Edges[0].Label to be two: %#v", g.Edges[0].Label)
				}
			},
		},
		{
			name: "edge_index_nested_cross_scope",

			text: `
b: {
	x -> y: one
}
b.(x -> y)[0]: two
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "b" {
					t.Fatalf("expected g.Objects[0].ID to be b: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "x" {
					t.Fatalf("expected g.Objects[1].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[2].ID != "y" {
					t.Fatalf("expected g.Objects[2].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.AbsID() != "b.x" {
					t.Fatalf("expected g.Edges[0].Src.AbsoluteID() to be x: %#v", g.Edges[0].Src)
				}
				if g.Edges[0].Dst.AbsID() != "b.y" {
					t.Fatalf("expected g.Edges[0].Dst.AbsoluteID() to be y: %#v", g.Edges[0].Dst)
				}
				if g.Edges[0].SrcArrow {
					t.Fatalf("expected g.Edges[0].SrcArrow to be false: %#v", g.Edges[0].SrcArrow)
				}
				if !g.Edges[0].DstArrow {
					t.Fatalf("expected g.Edges[0].DstArrow to be true: %#v", g.Edges[0].DstArrow)
				}
				if g.Edges[0].Label.Value != "two" {
					t.Fatalf("expected g.Edges[0].Label to be two: %#v", g.Edges[0].Label)
				}
			},
		},
		{
			name: "markdown_ampersand",
			text: `memo: |md
  <a href="https://www.google.com/search?q=d2&newwindow=1&amp;bar">d2</a>
|
`,
		},
		{
			name: "unsemantic_markdown",

			text: `test:|
foobar
<p>
|
`,
			expErr: `d2/testdata/d2compiler/TestCompile/unsemantic_markdown.d2:1:1: malformed Markdown: element <p> closed by </div>`,
		},
		{
			name: "unsemantic_markdown_2",

			text: `test:|
foo<br>
bar
|
`,
			expErr: `d2/testdata/d2compiler/TestCompile/unsemantic_markdown_2.d2:1:1: malformed Markdown: element <br> closed by </p>`,
		},
		{
			name: "edge_map",

			text: `
x -> y: {
  label: "Space: the final frontier.  These are the voyages of the starship Enterprise."
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				if g.Objects[0].ID != "x" {
					t.Fatalf("expected g.Objects[0].ID to be x: %#v", g.Objects[0])
				}
				if g.Objects[1].ID != "y" {
					t.Fatalf("expected g.Objects[1].ID to be y: %#v", g.Objects[1])
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Src.ID != "x" {
					t.Fatalf("expected g.Edges[0].Src.ID to be x: %#v", g.Edges[0])
				}
				if g.Edges[0].Dst.ID != "y" {
					t.Fatalf("expected g.Edges[0].Dst.ID to be y: %#v", g.Edges[0])
				}
				if g.Edges[0].Label.Value != "Space: the final frontier.  These are the voyages of the starship Enterprise." {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_label_map",

			text: `hey y9 -> qwer: asdf {style.opacity: 0.5}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Label.Value != "asdf" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_map_arrowhead",

			text: `x -> y: {
  source-arrowhead: {
    shape: diamond
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "diamond", g.Edges[0].SrcArrowhead.Shape.Value)
				assert.String(t, "", g.Edges[0].Shape.Value)
				// Make sure the DSL didn't change. this is a regression test where it did
				exp := `x -> y: {
  source-arrowhead: {
    shape: diamond
  }
}
`
				newText := d2format.Format(g.AST)
				ds, err := diff.Strings(exp, newText)
				if err != nil {
					t.Fatal(err)
				}
				if ds != "" {
					t.Fatalf("exp != newText:\n%s", ds)
				}
			},
		},
		{
			name: "edge_arrowhead_primary",

			text: `x -> y: {
  source-arrowhead: Reisner's Rule of Conceptual Inertia
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "Reisner's Rule of Conceptual Inertia", g.Edges[0].SrcArrowhead.Label.Value)
			},
		},
		{
			name: "edge_arrowhead_fields",

			text: `x -> y: {
  source-arrowhead: Reisner's Rule of Conceptual Inertia {
    shape: diamond
  }
  target-arrowhead: QOTD
  target-arrowhead: {
    style.filled: true
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "diamond", g.Edges[0].SrcArrowhead.Shape.Value)
				assert.String(t, "Reisner's Rule of Conceptual Inertia", g.Edges[0].SrcArrowhead.Label.Value)
				assert.String(t, "QOTD", g.Edges[0].DstArrowhead.Label.Value)
				assert.String(t, "true", g.Edges[0].DstArrowhead.Style.Filled.Value)
				assert.String(t, "", g.Edges[0].Shape.Value)
				assert.String(t, "", g.Edges[0].Label.Value)
				assert.JSON(t, nil, g.Edges[0].Style.Filled)
			},
		},
		{
			name: "edge_flat_arrowhead",

			text: `x -> y
(x -> y)[0].source-arrowhead.shape: diamond
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "diamond", g.Edges[0].SrcArrowhead.Shape.Value)
				assert.String(t, "", g.Edges[0].Shape.Value)
			},
		},
		{
			// tests setting to an arrowhead-only shape
			name: "edge_non_shape_arrowhead",

			text: `x -> y: { source-arrowhead.shape: triangle }
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "triangle", g.Edges[0].SrcArrowhead.Shape.Value)
				assert.String(t, "", g.Edges[0].Shape.Value)
			},
		},
		{
			name: "object_arrowhead_shape",

			text: `x: {shape: triangle}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/object_arrowhead_shape.d2:1:5: invalid shape, can only set "triangle" for arrowheads`,
		},
		{
			name: "edge_flat_label_arrowhead",

			text: `x -> y: {
  # comment
  source-arrowhead.label: yo
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "yo", g.Edges[0].SrcArrowhead.Label.Value)
				assert.String(t, "", g.Edges[0].Label.Value)
			},
		},
		{
			name: "edge_semiflat_arrowhead",

			text: `x -> y
(x -> y)[0].source-arrowhead: {
  shape: diamond
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "diamond", g.Edges[0].SrcArrowhead.Shape.Value)
				assert.String(t, "", g.Edges[0].Shape.Value)
			},
		},
		{
			name: "edge_mixed_arrowhead",

			text: `x -> y: {
  target-arrowhead.shape: diamond
}
(x -> y)[0].source-arrowhead: {
  shape: diamond
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}
				assert.String(t, "diamond", g.Edges[0].SrcArrowhead.Shape.Value)
				assert.String(t, "diamond", g.Edges[0].DstArrowhead.Shape.Value)
				assert.String(t, "", g.Edges[0].Shape.Value)
			},
		},
		{
			name: "edge_exclusive_style",

			text: `
x -> y: {
	style.animated: true
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Animated.Value != "true" {
					t.Fatalf("Edges[0].Style.Animated.Value: %#v", g.Edges[0].Style.Animated.Value)
				}
			},
		},
		{
			name: "nested_edge",

			text: `sequence -> quest: {
  space -> stars
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/nested_edge.d2:2:3: cannot create edge inside edge`,
		},
		{
			name: "shape_edge_style",

			text: `
x: {
	style.animated: true
}
`,
		},
		{
			name: "edge_invalid_style",

			text: `x -> y: {
  opacity: 0.5
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/edge_invalid_style.d2:2:3: opacity must be style.opacity`,
		},
		{
			name: "obj_invalid_style",

			text: `x: {
  opacity: 0.5
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/obj_invalid_style.d2:2:3: opacity must be style.opacity`,
		},
		{
			name: "edge_chain_map",

			text: `
x -> y -> z: {
  label: "Space: the final frontier.  These are the voyages of the starship Enterprise."
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 2 {
					t.Fatalf("expected 2 edge: %#v", g.Edges)
				}
				if g.Edges[0].Label.Value != "Space: the final frontier.  These are the voyages of the starship Enterprise." {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
				if g.Edges[1].Label.Value != "Space: the final frontier.  These are the voyages of the starship Enterprise." {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[1].Label.Value)
				}
			},
		},
		{
			name: "edge_index_map",

			text: `
x -> y
(x -> y)[0]: {
  label: "Space: the final frontier.  These are the voyages of the starship Enterprise."
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Label.Value != "Space: the final frontier.  These are the voyages of the starship Enterprise." {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_map_nested",

			text: `
x -> y: {
  style: {
    opacity: 0.4
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
			},
		},
		{
			name: "edge_map_nested_flat",

			text: `
x -> y: {
	style.opacity: 0.4
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_map_group_flat",

			text: `
x -> y
(x -> y)[0].style.opacity: 0.4
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_map_group_semiflat",

			text: `x -> y
(x -> y)[0].style: {
  opacity: 0.4
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatalf("expected 2 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_key_group_flat_nested",

			text: `
x: {
  a -> b
}
x.(a -> b)[0].style.opacity: 0.4
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_key_group_flat_nested_underscore",

			text: `
a -> b
x: {
	(_.a -> _.b)[0].style.opacity: 0.4
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_key_group_map_nested_underscore",

			text: `
a -> b
x: {
	(_.a -> _.b)[0]: {
		style: {
			opacity: 0.4
		}
	}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_key_group_map_flat_nested_underscore",

			text: `
a -> b
x: {
	(_.a -> _.b)[0]: {
		style.opacity: 0.4
	}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 3 {
					t.Fatalf("expected 3 objects: %#v", g.Objects)
				}

				if len(g.Edges) != 1 {
					t.Fatalf("expected 1 edge: %#v", g.Edges)
				}
				if g.Edges[0].Style.Opacity.Value != "0.4" {
					t.Fatalf("unexpected g.Edges[0].Style.Opacity.Value: %#v", g.Edges[0].Style.Opacity.Value)
				}
				if g.Edges[0].Label.Value != "" {
					t.Fatalf("unexpected g.Edges[0].Label.Value : %#v", g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "edge_map_non_reserved",

			text: `
x -> y: {
  z
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/edge_map_non_reserved.d2:3:3: edge map keys must be reserved keywords`,
		},
		{
			name: "url_link",

			text: `x: {
  link: https://google.com
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if g.Objects[0].Link.Value != "https://google.com" {
					t.Fatal(g.Objects[0].Link.Value)
				}
			},
		},
		{
			name: "url_relative_link",

			text: `x: {
  link: /google
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if g.Objects[0].Link.Value != "/google" {
					t.Fatal(g.Objects[0].Link.Value)
				}
			},
		},
		{
			name: "non_url_link",

			text: `x: {
  link: vscode://file//Users/pmoura/logtalk/examples/searching/hill_climbing1.lgt:35:0
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if g.Objects[0].Link.Value != "vscode://file//Users/pmoura/logtalk/examples/searching/hill_climbing1.lgt:35:0" {
					t.Fatal(g.Objects[0].Link.Value)
				}
			},
		},
		{
			name: "glob-connection-steps",

			text: `*.style.stroke: black

layers: {
  ok: @ok
}
`,
			files: map[string]string{
				"ok.d2": `
steps: {
  1: {
    step1
  }
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 0, len(g.Steps))
				assert.Equal(t, 1, len(g.Layers))
				assert.Equal(t, 1, len(g.Layers[0].Steps))
			},
		},
		{
			name: "composite-glob-filter",

			text: `
*: {
  &shape: [a; b]
}
k
`,
			expErr: `d2/testdata/d2compiler/TestCompile/composite-glob-filter.d2:3:3: glob filters cannot be composites
d2/testdata/d2compiler/TestCompile/composite-glob-filter.d2:3:3: glob filters cannot be composites`,
		},
		{
			name: "imported-glob-leaf-filter",

			text: `
***: {
  &leaf: true
  style: {
    font-size: 30
  }
}
a: {
	...@x
}
`,
			files: map[string]string{
				"x.d2": `
b
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Objects))
				assert.Equal(t, "b", g.Objects[0].Label.Value)
				assert.Equal(t, "a", g.Objects[1].Label.Value)
				assert.Equal(t, "30", g.Objects[0].Style.FontSize.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[1].Style.FontSize)
			},
		},
		{
			name: "import-nested-var",

			text: `...@models.environment
`,
			files: map[string]string{
				"models.d2": `
vars: {
  c: {
    k
  }
}

environment: {
  ...${c}
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 1, len(g.Objects))
				assert.Equal(t, "k", g.Objects[0].AbsID())
			},
		},
		{
			name: "import-connections",

			text: `b.c -> b.d

b: @imp
`,
			files: map[string]string{
				"imp.d2": `
c
d
d -> c
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Edges))
			},
		},
		{
			name: "import-style-1",

			text: `b.c.style.fill: red

b: @imp
`,
			files: map[string]string{
				"imp.d2": `c`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Objects))
				assert.Equal(t, "c", g.Objects[1].Label.Value)
				assert.Equal(t, "red", g.Objects[1].Style.Fill.Value)
			},
		},
		{
			name: "import-style-2",

			text: `b.k.c.style.fill: red

b: @imp
`,
			files: map[string]string{
				"imp.d2": `
k: {
  c
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, "c", g.Objects[2].Label.Value)
				assert.Equal(t, "red", g.Objects[2].Style.Fill.Value)
			},
		},
		{
			name: "scenario-glob",

			text: `**.style.opacity: 0.2
x.style.opacity: 1
z

scenarios: {
  y: {
    z.style.opacity: 1
  }
}

`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, "x", g.Scenarios[0].Objects[0].ID)
				assert.Equal(t, "1", g.Scenarios[0].Objects[0].Style.Opacity.Value)
			},
		},
		{
			name: "import-scenario",

			text: `a

...@test
`,
			files: map[string]string{
				"test.d2": `
x

scenarios: {
  production: {
    x.tooltip: foo
  }
}

`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Scenarios[0].Objects))
			},
		},
		{
			name: "import-steps",

			text: `a

...@test
`,
			files: map[string]string{
				"test.d2": `
x

steps: {
  1: {
    x.tooltip: foo
  }
  2: {
    x.tooltip: do
  }
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Steps[0].Objects))
				assert.Equal(t, 2, len(g.Steps[1].Objects))
			},
		},
		{
			name: "import-classes-boards",

			text: `classes: {
  a: {
		label: hi
  }
}

layers: {
  asdf: {
    qwer: {
      layers: {
        ok: {
          bok
				}
      }
    }
  }
  wert: {
    classes: @classes
  }
}

`,
			files: map[string]string{
				"classes.d2": `
c: {
	label: bye
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Layers))
				assert.Equal(t, 0, len(g.Layers[0].Layers))
				obj, ok := g.Layers[0].Root.HasChild([]string{"qwer", "layers", "ok", "bok"})
				assert.True(t, ok && obj.ID == "bok")
			},
		},
		{
			name: "import_url_link",

			text: `...@test
`,
			files: map[string]string{
				"test.d2": `elem: elem {
  link: https://google.com
}`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if g.Objects[0].Link.Value != "https://google.com" {
					t.Fatal(g.Objects[0].Link.Value)
				}
			},
		},
		{
			name: "nested-scope-1",

			text: `...@second
`,
			files: map[string]string{
				"second.d2": `second: {
  ...@third
}`,
				"third.d2": `third: {
  elem
}`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 3, len(g.Objects))
			},
		},
		{
			name: "nested-scope-2",

			text: `...@second
a.style.fill: null
`,
			files: map[string]string{
				"second.d2": `a.style.fill: red`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 1, len(g.Objects))
			},
		},
		{
			name: "url_tooltip",
			text: `x: {tooltip: https://google.com}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}

				if g.Objects[0].Tooltip.Value != "https://google.com" {
					t.Fatal(g.Objects[0].Tooltip.Value)
				}
			},
		},
		{
			name:   "no_url_link_and_url_tooltip_concurrently",
			text:   `x: {link: https://not-google.com; tooltip: https://google.com}`,
			expErr: `d2/testdata/d2compiler/TestCompile/no_url_link_and_url_tooltip_concurrently.d2:1:44: Tooltip cannot be set to URL when link is also set (for security)`,
		},
		{
			name:   "url_link_non_url_tooltip_ok",
			text:   `x: {link: https://not-google.com; tooltip: note: url.ParseRequestURI might see this as a URL}`,
			expErr: ``,
		},
		{
			name: "url_link_and_not_url_tooltip_concurrently",
			text: `x: {link: https://google.com; tooltip: hello world}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if g.Objects[0].Link.Value != "https://google.com" {
					t.Fatal(g.Objects[0].Link.Value)
				}

				if g.Objects[0].Tooltip.Value != "hello world" {
					t.Fatal(g.Objects[0].Tooltip.Value)
				}
			},
		},
		{
			name:   "no_url_link_and_path_url_label_concurrently",
			text:   `x -> y: https://google.com {link: https://not-google.com }`,
			expErr: `d2/testdata/d2compiler/TestCompile/no_url_link_and_path_url_label_concurrently.d2:1:35: Label cannot be set to URL when link is also set (for security)`,
		},
		{
			name: "url_link_and_path_url_label_concurrently",
			text: `x -> y: hello world {link: https://google.com}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Edges) != 1 {
					t.Fatal(len(g.Edges))
				}
				if g.Edges[0].Link.Value != "https://google.com" {
					t.Fatal(g.Edges[0].Link.Value)
				}

				if g.Edges[0].Label.Value != "hello world" {
					t.Fatal(g.Edges[0].Label.Value)
				}
			},
		},
		{
			name: "nil_scope_obj_regression",

			text: `a
b: {
  _.a
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "a", g.Objects[0].ID)
				for _, ref := range g.Objects[0].References {
					tassert.NotNil(t, ref.ScopeObj)
				}
			},
		},
		{
			name: "import-near-key",

			text: `b: @x
`,
			files: map[string]string{
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"b", "box2"}, d2graph.Key(obj.NearKey))
				target, ok := obj.NearTarget()
				tassert.True(t, ok)
				tassert.Equal(t, "b.box2", target.AbsID())
			},
		},
		{
			name: "import-near-key-spread",

			text: `b: {...@x}
`,
			files: map[string]string{
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"b", "box2"}, d2graph.Key(obj.NearKey))
				target, ok := obj.NearTarget()
				tassert.True(t, ok)
				tassert.Equal(t, "b.box2", target.AbsID())
			},
		},
		{
			name: "import-near-key-nested",

			text: `b: @y
`,
			files: map[string]string{
				"y.d2": `m: @x
`,
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.m.x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"b", "m", "box2"}, d2graph.Key(obj.NearKey))
				target, ok := obj.NearTarget()
				tassert.True(t, ok)
				tassert.Equal(t, "b.m.box2", target.AbsID())
			},
		},
		{
			name: "import-near-key-board",

			text: `layers: {
  l: @x
}
`,
			files: map[string]string{
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				l := g.Layers[0]
				var obj *d2graph.Object
				for _, o := range l.Objects {
					if o.AbsID() == "x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"box2"}, d2graph.Key(obj.NearKey))
				_, ok := obj.NearTarget()
				tassert.True(t, ok)
			},
		},
		{
			name: "import-near-key-unresolved",

			text: `b: @x
`,
			files: map[string]string{
				"x.d2": `x.near: nothing
`,
			},
			expErr: `d2/testdata/d2compiler/TestCompile/x.d2:1:9: near key "nothing" must be the absolute path to a shape or one of the following constants: top-left, top-center, top-right, center-left, center-right, bottom-left, bottom-center, bottom-right`,
		},
		{
			name: "import-near-key-importer-collision",

			text: `b: {
  box2
  ...@x
}
`,
			files: map[string]string{
				"x.d2": `x
x.near: box2
`,
			},
			expErr: `d2/testdata/d2compiler/TestCompile/x.d2:2:9: near key "box2" must be the absolute path to a shape or one of the following constants: top-left, top-center, top-right, center-left, center-right, bottom-left, bottom-center, bottom-right`,
		},
		{
			name: "import-near-key-both-declare",

			text: `b: {
  box2
  ...@x
}
`,
			files: map[string]string{
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"b", "box2"}, d2graph.Key(obj.NearKey))
			},
		},
		{
			name: "import-near-key-qualified",

			text: `b: @x
`,
			files: map[string]string{
				"x.d2": `x
g.h
x.near: g.h
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"b", "g", "h"}, d2graph.Key(obj.NearKey))
				_, ok := obj.NearTarget()
				tassert.True(t, ok)
			},
		},
		{
			name: "import-near-key-inside-board",

			text: `layers: {
  l: {
    b: @x
  }
}
`,
			files: map[string]string{
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Layers[0].Objects {
					if o.AbsID() == "b.x" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"b", "box2"}, d2graph.Key(obj.NearKey))
				_, ok := obj.NearTarget()
				tassert.True(t, ok)
			},
		},
		{
			name: "import-near-key-importer-owned",

			text: `box2
b: {
  y
  y.near: box2
  ...@x
}
`,
			files: map[string]string{
				"x.d2": `box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.y" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"box2"}, d2graph.Key(obj.NearKey))
				target, ok := obj.NearTarget()
				tassert.True(t, ok)
				tassert.Equal(t, "box2", target.AbsID())
			},
		},
		{
			name: "import-near-key-importer-owned-value",

			text: `box2
b.y
b.y.near: box2
b: @x
`,
			files: map[string]string{
				"x.d2": `box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				var obj *d2graph.Object
				for _, o := range g.Objects {
					if o.AbsID() == "b.y" {
						obj = o
					}
				}
				tassert.NotNil(t, obj)
				tassert.Equal(t, []string{"box2"}, d2graph.Key(obj.NearKey))
			},
		},
		{
			name: "import-near-key-twice",

			text: `a: @x
b: {...@x}
`,
			files: map[string]string{
				"x.d2": `x
box2
x.near: box2
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				got := map[string][]string{}
				for _, o := range g.Objects {
					if o.NearKey != nil {
						got[o.AbsID()] = d2graph.Key(o.NearKey)
					}
				}
				tassert.Equal(t, map[string][]string{
					"a.x": {"a", "box2"},
					"b.x": {"b", "box2"},
				}, got)
			},
		},
		{
			name: "near_constant",

			text: `x.near: top-center
`,
		},
		{
			name: "near-invalid",

			text: `mongodb: MongoDB {
  perspective: perspective (View) {
    password
  }

  explanation: |md
    perspective.model.js
  | {
    near: mongodb
  }
}

a: {
  near: a.b
  b
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/near-invalid.d2:9:11: near keys cannot be set to an ancestor
d2/testdata/d2compiler/TestCompile/near-invalid.d2:14:9: near keys cannot be set to an descendant`,
		},
		{
			name: "near_bad_constant",

			text: `x.near: txop-center
`,
			expErr: `d2/testdata/d2compiler/TestCompile/near_bad_constant.d2:1:9: near key "txop-center" must be the absolute path to a shape or one of the following constants: top-left, top-center, top-right, center-left, center-right, bottom-left, bottom-center, bottom-right`,
		},
		{
			name: "near_special",

			text: `x.near: z.x
z: {
  layout: grid {rows: 1}
  x
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/near_special.d2:1:9: near keys cannot be set to descendants of special objects, like grid cells`,
		},
		{
			name: "near_bad_connected",

			text: `
				x: {
					near: top-center
				}
				x -> y
			`,
			expErr: ``,
		},
		{
			name: "near_descendant_connect_to_outside",
			text: `
				x: {
					near: top-left
					y
				}
				x.y -> z
			`,
			expErr: "",
		},
		{
			name: "nested_near_constant",

			text: `x.y.near: top-center
`,
			expErr: `d2/testdata/d2compiler/TestCompile/nested_near_constant.d2:1:11: constant near keys can only be set on root level shapes`,
		},
		{
			name: "reserved_icon_near_style",

			text: `x: {
  icon: orange
  style.opacity: 0.5
  style.stroke: red
	style.fill: green
}
x.near: y
y
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatal(g.Objects)
				}
				if g.Objects[0].NearKey == nil {
					t.Fatal("missing near key")
				}
				if g.Objects[0].Icon.Path != "orange" {
					t.Fatal(g.Objects[0].Icon)
				}
				if g.Objects[0].Style.Opacity.Value != "0.5" {
					t.Fatal(g.Objects[0].Style.Opacity)
				}
				if g.Objects[0].Style.Stroke.Value != "red" {
					t.Fatal(g.Objects[0].Style.Stroke)
				}
				if g.Objects[0].Style.Fill.Value != "green" {
					t.Fatal(g.Objects[0].Style.Fill)
				}
			},
		},
		{
			name: "reserved_quoted/1",
			text: `x: {
  "label": hello
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Objects))
				assert.Equal(t, "x", g.Objects[0].Label.Value)
			},
		},
		{
			name: "reserved_quoted/2",
			text: `my_table: {
  shape: sql-table
  width: 200
  height: 200
  "shape": string
  "icon": string
  "width": int
  "height": int
}
		`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 4, len(g.Objects[0].SQLTable.Columns))
				assert.Equal(t, `shape`, g.Objects[0].SQLTable.Columns[0].Name.Label)
			},
		},
		{
			name: "reserved_quoted/3",
			text: `*: {"shape"}
x
		`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Objects))
				assert.Equal(t, `x.shape`, g.Objects[0].AbsID())
			},
		},
		{
			name: "reserved_quoted/4",
			text: `x."style"."fill"`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 3, len(g.Objects))
			},
		},
		{
			name: "errors/reserved_icon_style",

			text: `x: {
  near: y
  icon: "::????:::%%orange"
  style.opacity: -1
  style.opacity: 232
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/errors/reserved_icon_style.d2:3:9: bad icon url "::????:::%%orange": parse "::????:::%%orange": missing protocol scheme
d2/testdata/d2compiler/TestCompile/errors/reserved_icon_style.d2:5:18: expected "opacity" to be a number between 0.0 and 1.0
d2/testdata/d2compiler/TestCompile/errors/reserved_icon_style.d2:2:9: near key "y" must be the absolute path to a shape or one of the following constants: top-left, top-center, top-right, center-left, center-right, bottom-left, bottom-center, bottom-right`,
		},
		{
			name: "errors/missing_shape_icon",

			text:   `x.shape: image`,
			expErr: `d2/testdata/d2compiler/TestCompile/errors/missing_shape_icon.d2:1:1: image shape requires "shape.src" or "icon"`,
		},
		{
			name: "edge_in_column",

			text: `x: {
  shape: sql-table
  x: {p -> q}
}`,
			expErr: `d2/testdata/d2compiler/TestCompile/edge_in_column.d2:3:7: sql-table columns cannot have children
d2/testdata/d2compiler/TestCompile/edge_in_column.d2:3:12: sql-table columns cannot have children`,
		},
		{
			name: "no-nested-columns-sql",

			text: `x: {
  shape: sql-table
  a -- b.b
}`,
			expErr: `d2/testdata/d2compiler/TestCompile/no-nested-columns-sql.d2:3:10: sql-table columns cannot have children`,
		},
		{
			name: "no-nested-columns-sql-2",

			text: `x: {
  shape: sql-table
  a
}
x.a.b`,
			expErr: `d2/testdata/d2compiler/TestCompile/no-nested-columns-sql-2.d2:5:5: sql-table columns cannot have children`,
		},
		{
			name: "no-nested-columns-class",

			text: `x: {
  shape: class
  a.a
}`,
			expErr: `d2/testdata/d2compiler/TestCompile/no-nested-columns-class.d2:3:5: class fields cannot have children`,
		},
		{
			name: "improper-class-ref",

			text:   `myobj.class.style.stroke-dash: 3`,
			expErr: `d2/testdata/d2compiler/TestCompile/improper-class-ref.d2:1:7: "class" must be the last part of the key`,
		},
		{
			name: "tail-style",

			text:   `myobj.style: 3`,
			expErr: `d2/testdata/d2compiler/TestCompile/tail-style.d2:1:7: "style" expected to be set to a map of key-values, or contain an additional keyword like "style.opacity: 0.4"`,
		},
		{
			name: "tail-style-map",

			text:   `myobj.style: {}`,
			expErr: `d2/testdata/d2compiler/TestCompile/tail-style-map.d2:1:7: "style" expected to be set to a map of key-values, or contain an additional keyword like "style.opacity: 0.4"`,
		},
		{
			name: "bad-style-nesting",

			text:   `myobj.style.style.stroke-dash: 3`,
			expErr: `d2/testdata/d2compiler/TestCompile/bad-style-nesting.d2:1:13: invalid style keyword: "style"`,
		},
		{
			name: "edge_to_style",

			text: `x: {style.opacity: 0.4}
y -> x.style
`,
			expErr: `d2/testdata/d2compiler/TestCompile/edge_to_style.d2:2:8: reserved keywords are prohibited in edges`,
		},
		{
			name: "keyword-container",

			text: `a.near.b
`,
			expErr: `d2/testdata/d2compiler/TestCompile/keyword-container.d2:1:3: "near" must be the last part of the key`,
		},
		{
			name: "escaped_id",

			text: `b\nb`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				assert.String(t, `"b\nb"`, g.Objects[0].ID)
				assert.String(t, `b
b`, g.Objects[0].Label.Value)
			},
		},
		{
			name: "unescaped_id_cr",

			text: `b\rb`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				assert.String(t, "b\rb", g.Objects[0].ID)
				assert.String(t, "b\rb", g.Objects[0].Label.Value)
			},
		},
		{
			name: "class_style",

			text: `IUserProperties: {
  shape: "class"
  firstName?: "string"
  style.opacity: 0.4
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if len(g.Objects[0].Class.Fields) != 1 {
					t.Fatal(len(g.Objects[0].Class.Fields))
				}
				if len(g.Objects[0].Class.Methods) != 0 {
					t.Fatal(len(g.Objects[0].Class.Methods))
				}
				if g.Objects[0].Style.Opacity.Value != "0.4" {
					t.Fatal(g.Objects[0].Style.Opacity.Value)
				}
			},
		},
		{
			name: "table_style",

			text: `IUserProperties: {
  shape: sql-table
  GetType(): string
  style.opacity: 0.4
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if len(g.Objects[0].SQLTable.Columns) != 1 {
					t.Fatal(len(g.Objects[0].SQLTable.Columns))
				}
				if g.Objects[0].Style.Opacity.Value != "0.4" {
					t.Fatal(g.Objects[0].Style.Opacity.Value)
				}
			},
		},
		{
			name: "table_style_map",

			text: `IUserProperties: {
  shape: sql-table
  GetType(): string
  style: {
    opacity: 0.4
    font-color: blue
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				if len(g.Objects[0].SQLTable.Columns) != 1 {
					t.Fatal(len(g.Objects[0].SQLTable.Columns))
				}
				if g.Objects[0].Style.Opacity.Value != "0.4" {
					t.Fatal(g.Objects[0].Style.Opacity.Value)
				}
			},
		},
		{
			name: "table_connection_attr",

			text: `x: {
  shape: sql-table
  y
}
a: {
  shape: sql-table
  b
}
x.y -> a.b: {
  style.animated: true
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "true", g.Edges[0].Style.Animated.Value)
			},
		},
		{
			name: "class_paren",

			text: `_shape_: "shape" {
  shape: class

	field here
  GetType(): string
  Is(): bool
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				assert.String(t, `field here`, g.Objects[0].Class.Fields[0].Name)
				assert.String(t, `GetType()`, g.Objects[0].Class.Methods[0].Name)
				assert.String(t, `Is()`, g.Objects[0].Class.Methods[1].Name)
			},
		},
		{
			name: "sql_paren",

			text: `_shape_: "shape" {
  shape: sql-table

  GetType(): string
  Is(): bool
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 1 {
					t.Fatal(g.Objects)
				}
				assert.String(t, `GetType()`, g.Objects[0].SQLTable.Columns[0].Name.Label)
				assert.String(t, `Is()`, g.Objects[0].SQLTable.Columns[1].Name.Label)
			},
		},
		{
			name: "sql_column_type_matches_name",

			text: `time: {
  shape: sql-table
  id
  created {constraint: primary-key}
  date: date
  key: key
  key {constraint: unique}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				cols := g.Objects[0].SQLTable.Columns
				assert.String(t, ``, cols[0].Type.Label)
				assert.String(t, ``, cols[1].Type.Label)
				assert.String(t, `date`, cols[2].Type.Label)
				assert.String(t, `key`, cols[3].Type.Label)
			},
		},
		{
			name: "class_field_type_matches_name",

			text: `Event: {
  shape: class
  id
  date: date
  +status: status
  save()
  now(): now()
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				class := g.Objects[0].Class
				assert.String(t, ``, class.Fields[0].Type)
				assert.String(t, `date`, class.Fields[1].Type)
				assert.String(t, `status`, class.Fields[2].Type)
				assert.String(t, `void`, class.Methods[0].Return)
				assert.String(t, `now()`, class.Methods[1].Return)
			},
		},
		{
			name: "nested_sql",

			text: `outer: {
  table: {
    shape: sql-table

    GetType(): string
    Is(): bool
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				if len(g.Objects) != 2 {
					t.Fatal(g.Objects)
				}
				if _, has := g.Objects[0].HasChild([]string{"table"}); !has {
					t.Fatal(g.Objects)
				}
				if len(g.Objects[0].ChildrenArray) != 1 {
					t.Fatal(g.Objects)
				}
				assert.String(t, `GetType()`, g.Objects[1].SQLTable.Columns[0].Name.Label)
				assert.String(t, `Is()`, g.Objects[1].SQLTable.Columns[1].Name.Label)
			},
		},
		{
			name: "3d_oval",

			text: `SVP1.shape: oval
SVP1.style.3d: true`,
			expErr: `d2/testdata/d2compiler/TestCompile/3d_oval.d2:2:1: key "3d" can only be applied to squares, rectangles, and hexagons`,
		}, {
			name: "edge_column_index",
			text: `src: {
	shape: sql-table
	id: int
	dst_id: int
}

dst: {
	shape: sql-table
	id: int
	name: string
}

dst.id <-> src.dst_id
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				srcIndex := g.Edges[0].SrcTableColumnIndex
				if srcIndex == nil || *srcIndex != 0 {
					t.Fatalf("expected SrcTableColumnIndex to be 0, got %v", srcIndex)
				}
				dstIndex := g.Edges[0].DstTableColumnIndex
				if dstIndex == nil || *dstIndex != 1 {
					t.Fatalf("expected DstTableColumnIndex to be 1, got %v", dstIndex)
				}
			},
		},
		{
			name: "basic_sequence",

			text: `x: {
  layout: sequence
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "sequence", g.Objects[0].Layout.Value)
			},
		},
		{
			name: "near_sequence",

			text: `x: {
  layout: sequence
  a
}
b.near: x.a
`,
			expErr: `d2/testdata/d2compiler/TestCompile/near_sequence.d2:5:9: near keys cannot be set to an object within sequence diagrams`,
		},
		{
			name: "sequence-timestamp",

			text: `layout: sequence
a
b

"04:20,11:20": {shape: edge-group
  "loop through each table": {shape: edge-group
    a."start_time = datetime.datetime.now": {shape: page}
    a -> b
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 1, len(g.Edges))
				tassert.Equal(t, 5, len(g.Objects))
				tassert.Equal(t, "a", g.Objects[0].ID)
				tassert.Equal(t, "b", g.Objects[1].ID)
				tassert.Equal(t, `"04:20,11:20"`, g.Objects[2].ID)
				tassert.Equal(t, `loop through each table`, g.Objects[3].ID)
				tassert.Equal(t, 1, len(g.Objects[0].ChildrenArray))
				tassert.Equal(t, 0, len(g.Objects[1].ChildrenArray))
				tassert.Equal(t, 1, len(g.Objects[2].ChildrenArray))
				tassert.True(t, g.Edges[0].ContainedBy(g.Objects[3]))
			},
		},
		{
			name: "root_sequence",

			text: `layout: sequence
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "sequence", g.Root.Layout.Value)
			},
		},
		{
			name: "leaky_sequence",

			text: `x: {
  layout: sequence
  a
}
b -> x.a
`,
			expErr: ``,
		},
		{
			name: "sequence_scoping",

			text: `x: {
  layout: sequence
	a;b
  group: {shape: edge-group
    a -> b
    a.t1 -> b.t1
    b.t1.t2 -> b.t1
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 7, len(g.Objects))
				tassert.Equal(t, 3, len(g.Objects[0].ChildrenArray))
			},
		},
		{
			name: "sequence_grouped_note",

			text: `layout: sequence
a;d
choo: {shape: edge-group
  d."this note": {shape: page}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 4, len(g.Objects))
				tassert.Equal(t, 3, len(g.Root.ChildrenArray))
			},
		},
		{
			name: "sequence_container",

			text: `layout: sequence
x.y.q -> j.y.p
ok: {shape: edge-group
	x.y.q -> j.y.p
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 7, len(g.Objects))
				tassert.Equal(t, 3, len(g.Root.ChildrenArray))
			},
		},
		{
			name: "sequence_container_2",

			text: `layout: sequence
x.y.q
ok: {shape: edge-group
	x.y.q -> j.y.p
	meow
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 8, len(g.Objects))
				tassert.Equal(t, 4, len(g.Root.ChildrenArray))
			},
		},
		{
			name: "root_direction",

			text: `direction: right`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "right", g.Root.Direction.Value)
			},
		},
		{
			name: "default_direction",

			text: `x`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "", g.Objects[0].Direction.Value)
			},
		},
		{
			name: "set_direction",

			text: `x: {
  direction: left
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.String(t, "left", g.Objects[0].Direction.Value)
			},
		},
		{
			name: "constraint_label",

			text: `foo {
  label: bar
  constraint: BIZ
}`,
			expErr: `d2/testdata/d2compiler/TestCompile/constraint_label.d2:3:3: "constraint" keyword can only be used in "sql-table" shapes`,
		},
		{
			name: "invalid_direction",

			text: `x: {
  direction: diagonal
}`,
			expErr: `d2/testdata/d2compiler/TestCompile/invalid_direction.d2:2:14: direction must be one of up, down, right, left, got "diagonal"`,
		},
		{
			name: "self-referencing",

			text: `x -> x
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				_, err := diff.Strings(g.Edges[0].Dst.ID, g.Edges[0].Src.ID)
				if err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "null",

			text: `null
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "'null'", g.Objects[0].ID)
				tassert.Equal(t, "null", g.Objects[0].IDVal)
			},
		},
		{
			name: "sql-regression",

			text: `a: {
  style: {
    fill: lemonchiffon
  }
  b: {
    shape: sql-table
    c
  }
  d
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 3, len(g.Objects))
			},
		},
		{
			name: "sql-constraints",
			text: `x: {
  shape: sql-table
  a: int {constraint: primary-key}
  b: int {constraint: [primary-key; foreign-key]}
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				table := g.Objects[0].SQLTable
				tassert.Equal(t, []string{"primary-key"}, table.Columns[0].Constraint)
				tassert.Equal(t, []string{"primary-key", "foreign-key"}, table.Columns[1].Constraint)
			},
		},
		{
			name: "sql-null-constraint",
			text: `x: {
  shape: sql-table
  a: int {constraint: null}
  b: int {constraint: [null]}
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				table := g.Objects[0].SQLTable
				tassert.Nil(t, table.Columns[0].Constraint)
				tassert.Equal(t, []string{"null"}, table.Columns[1].Constraint)
			},
		},
		{
			name: "wrong_column_index",
			text: `Chinchillas: {
  shape: sql-table
  id: int {constraint: primary-key}
  whisker_len: int
  fur_color: string
  age: int
  server: int {constraint: foreign-key}
  caretaker: int {constraint: foreign-key}
}

Chinchillas_Collectibles: {
  shape: sql-table
  id: int
  collectible: id {constraint: foreign-key}
  chinchilla: id {constraint: foreign-key}
}

Chinchillas_Collectibles.chinchilla -> Chinchillas.id`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 0, *g.Edges[0].DstTableColumnIndex)
				tassert.Equal(t, 2, *g.Edges[0].SrcTableColumnIndex)
			},
		},
		{
			name: "link-board-ok",
			text: `x.link: layers.x
layers: {
	x: {
	  y
	}
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x", g.Objects[0].Link.Value)
			},
		},
		{
			name: "link-board-mixed",
			text: `question: How does the cat go?
question.link: layers.cat

layers: {
  cat: {
    the cat -> meeeowwww: goes
  }
}

scenarios: {
  green: {
    question.style.fill: green
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.cat", g.Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.cat", g.Scenarios[0].Objects[0].Link.Value)
			},
		},
		{
			name: "no-self-link",
			text: `
x.link: scenarios.a

layers: {
  g: {
    s.link: _.layers.g
  }
}

scenarios: {
  a: {
    b
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Scenarios[0].Objects[0].Link)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Layers[0].Objects[0].Link)
			},
		},
		{
			name: "link-board-not-found-1",
			text: `x.link: layers.x
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Link)
			},
		},
		{
			name: "link-board-not-found-2",
			text: `layers: {
    one: {
        ping: {
            link: two
        }
    }
    two: {
        pong: {
            link: one
        }
    }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Layers[0].Objects[0].Link)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Layers[1].Objects[0].Link)
			},
		},
		{
			name: "link-board-not-board",
			text: `zzz
x.link: layers.x.y
layers: {
  x: {
    y
  }
}`,

			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Link)
			},
		},
		{
			name: "link-board-nested",
			text: `x.link: layers.x.layers.x
layers: {
  x: {
    layers: {
      x: {
        hello
      }
    }
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x.layers.x", g.Objects[0].Link.Value)
			},
		},
		{
			name: "link-board-key-nested",
			text: `x: {
  y.link: layers.x
}
layers: {
  x: {
    yo
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x", g.Objects[1].Link.Value)
			},
		},
		{
			name: "link-board-underscore",
			text: `x
layers: {
	x: {
	  yo
    layers: {
      x: {
        hello.link: _._.layers.x
        hey.link: _
      }
    }
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.NotNil(t, g.Layers[0].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.x", g.Layers[0].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.x", g.Layers[0].Layers[0].Objects[1].Link.Value)
			},
		},
		{
			name: "link-file-underscore",
			text: `...@x`,
			files: map[string]string{
				"x.d2": `x

layers: {
  a: { c }
  b: { d.link: _.layers.a }
	e: {
    l

		layers: {
			j: {
			  k.link: _
			  n.link: _._
			  m.link: _._.layers.a
			}
		}
  }
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.a", g.Layers[1].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.e", g.Layers[2].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root", g.Layers[2].Layers[0].Objects[1].Link.Value)
				tassert.Equal(t, "root.layers.a", g.Layers[2].Layers[0].Objects[2].Link.Value)
			},
		},
		{
			name: "link-beyond-import-root",
			text: `...@x`,
			files: map[string]string{
				"x.d2": `x.link: _.layers.z
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Link)
			},
		},
		{
			name: "link-board-underscore-not-found",
			text: `x
layers: {
  x: {
    yo
    layers: {
      x: {
        hello.link: _._._
      }
    }
  }
}`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Layers[0].Layers[0].Objects[0].Link)
			},
		},
		{
			name: "import-icon-near",
			text: `y: @y
`,
			files: map[string]string{
				"y.d2": `syslog
*.icon.near: center-left
`,
			},
		},
		{
			name: "border-radius-negative",
			text: `x
x: {
  style.border-radius: -1
}`,
			expErr: `d2/testdata/d2compiler/TestCompile/border-radius-negative.d2:3:24: expected "border-radius" to be a number greater or equal to 0`,
		},
		{
			name: "text-transform",
			text: `direction: right
x -> y: hi {
  style: {
    text-transform: capitalize
  }
}
x.style.text-transform: uppercase
y.style.text-transform: lowercase`,
		},
		{
			name: "near_near_const",
			text: `
title: Title {
	near: top-center
}

obj {
	near: title
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/near_near_const.d2:7:8: near keys cannot be set to an object with a constant near key`,
		},
		{
			name: "label-near-parent",
			text: `hey: sushi {
	label.near: outside-top-left
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "sushi", g.Objects[0].Attributes.Label.Value)
				tassert.Equal(t, "outside-top-left", g.Objects[0].Attributes.LabelPosition.Value)
			},
		},
		{
			name: "label-near-composite-separate",
			text: `hey: {
	label: sushi
	label.near: outside-top-left
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "sushi", g.Objects[0].Attributes.Label.Value)
				tassert.Equal(t, "outside-top-left", g.Objects[0].Attributes.LabelPosition.Value)
			},
		},
		{
			name: "label-near-composite-together",
			text: `hey: {
  label: sushi {
		near: outside-top-left
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "sushi", g.Objects[0].Attributes.Label.Value)
				tassert.Equal(t, "outside-top-left", g.Objects[0].Attributes.LabelPosition.Value)
			},
		},
		{
			name: "icon-near-composite-together",
			text: `hey: {
	icon: https://asdf.com {
		near: outside-top-left
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "asdf.com", g.Objects[0].Attributes.Icon.Host)
				tassert.Equal(t, "outside-top-left", g.Objects[0].Attributes.IconPosition.Value)
			},
		},
		{
			name: "tooltip-near-parent",
			text: `hey: sushi {
	tooltip.near: top-left
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "sushi", g.Objects[0].Attributes.Label.Value)
				tassert.Equal(t, "top-left", g.Objects[0].Attributes.TooltipPosition.Value)
			},
		},
		{
			name: "tooltip-near-composite-separate",
			text: `hey: {
	tooltip: hover text
	tooltip.near: bottom-right
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "hover text", g.Objects[0].Attributes.Tooltip.Value)
				tassert.Equal(t, "bottom-right", g.Objects[0].Attributes.TooltipPosition.Value)
			},
		},
		{
			name: "tooltip-near-composite-together",
			text: `hey: {
	tooltip: hover text {
		near: center-left
  }
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "hover text", g.Objects[0].Attributes.Tooltip.Value)
				tassert.Equal(t, "center-left", g.Objects[0].Attributes.TooltipPosition.Value)
			},
		},
		{
			name: "tooltip-near-invalid",
			text: `hey: {
	tooltip: hover text {
		near: outside-top-left
  }
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/tooltip-near-invalid.d2:3:3: invalid "near" field`,
		},
		{
			name: "label-near-invalid-edge",
			text: `hey: {
  label: sushi {
		near: outside-top-left
		a -> b
  }
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/label-near-invalid-edge.d2:2:3: unexpected edges in map`,
		},
		{
			name: "label-near-invalid-field",
			text: `hey: {
  label: sushi {
		near: outside-top-left
		a
  }
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/label-near-invalid-field.d2:4:3: unexpected field a`,
		},
		{
			name: "grid",
			text: `hey: {
	layout: grid {rows: 200; columns: 230}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "200", g.Objects[0].GridRows.Value)
			},
		},
		{
			name: "grid_negative",
			text: `hey: {
	layout: grid {rows: 200}
	layout: grid {columns: -200}
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/grid_negative.d2:3:25: columns must be a positive integer: "-200"`,
		},
		{
			name: "grid_gap_negative",
			text: `hey: {
	horizontal-gap: -200
	vertical-gap: -30
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/grid_gap_negative.d2:2:18: horizontal-gap must be a non-negative integer: "-200"
d2/testdata/d2compiler/TestCompile/grid_gap_negative.d2:3:16: vertical-gap must be a non-negative integer: "-30"`,
		},
		{
			name: "grid_edge",
			text: `hey: {
	layout: grid {rows: 1}
	a -> b: ok
}
c -> hey.b
hey.a -> c
hey -> hey.a

hey -> c: ok
`,
			expErr: `d2/testdata/d2compiler/TestCompile/grid_edge.d2:7:1: edge from grid diagram "hey" cannot enter itself`,
		},
		{
			name: "grid_deeper_edge",
			text: `hey: {
	layout: grid {rows: 1}
	a -> b: ok
	b: {
		c -> d: ok now
		c.e -> c.f.g: ok
		c.e -> d.h: ok
		c -> d.h: ok
	}
	a: {
		layout: grid {columns: 1; flow: column}
		e -> f: also ok now
		e: {
			g -> h: ok
			g -> h.h: ok
		}
		e -> f.i: ok now
		e.g -> f.i: ok now
	}
	a -> b.c: ok now
	a.e -> b.c: ok now
	a -> a.e: not ok
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/grid_deeper_edge.d2:22:2: edge from grid diagram "hey.a" cannot enter itself`,
		},
		{
			name: "parent_graph_edge_to_descendant",
			text: `tl: {
	near: top-left
	a.b
}
grid: {
	layout: grid {rows: 1}
	cell.c.d
}
seq: {
	layout: sequence
	e.f
}
tl -> tl.a: no
tl -> tl.a.b: no
grid-> grid.cell: no
grid-> grid.cell.c: no
grid.cell -> grid.cell.c: no
grid.cell -> grid.cell.c.d: no
seq -> seq.e: no
seq -> seq.e.f: no
`,
			expErr: `d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:20:1: external sequence connections must attach to a participant header; seq.e.f is not a participant
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:13:1: edge from constant near "tl" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:14:1: edge from constant near "tl" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:17:1: edge from grid cell "grid.cell" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:18:1: edge from grid cell "grid.cell" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:15:1: edge from grid diagram "grid" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:16:1: edge from grid diagram "grid" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:19:1: edge from sequence diagram "seq" cannot enter itself
d2/testdata/d2compiler/TestCompile/parent_graph_edge_to_descendant.d2:20:1: edge from sequence diagram "seq" cannot enter itself`,
		},
		{
			name: "grid_nested",
			text: `hey: {
	layout: grid {rows: 200; columns: 200}

	a
	b
	c
	d.valid descendant
	e: {
		layout: grid {rows: 1; columns: 2}

		a
		b
	}
}
`,
			expErr: ``,
		},
		{
			name: "classes",
			text: `classes: {
  dragon_ball: {
    label: ""
    shape: circle
    style.fill: orange
  }
  path: {
    label: "then"
    style.stroke-width: 4
  }
}
nostar: { class: dragon_ball }
1star: "*" { class: dragon_ball; style.fill: red }
2star: { label: "**"; class: dragon_ball }

nostar -> 1star: { class: path }
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 3, len(g.Objects))
				tassert.Equal(t, "dragon_ball", g.Objects[0].Classes[0])
				tassert.Equal(t, "", g.Objects[0].Label.Value)
				// An explicitly authored shorthand label overrides the class.
				tassert.Equal(t, "*", g.Objects[1].Label.Value)
				tassert.Equal(t, "**", g.Objects[2].Label.Value)
				tassert.Equal(t, "orange", g.Objects[0].Style.Fill.Value)
				tassert.Equal(t, "red", g.Objects[1].Style.Fill.Value)

				tassert.Equal(t, "4", g.Edges[0].Style.StrokeWidth.Value)
				tassert.Equal(t, "then", g.Edges[0].Label.Value)
			},
		},
		{
			name: "recursive-glob-skips-definitions",
			text: `classes: {
  container: {
    style.fill: red
  }
}
vars: {
  cont_variable: {
    label: cont variable
  }
}
**: {
  &label: cont*
  class: container
}
cont_target
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 1, len(g.Objects))
				tassert.Equal(t, "cont_target", g.Objects[0].AbsID())
				tassert.Equal(t, []string{"container"}, g.Objects[0].Classes)
				tassert.Equal(t, "red", g.Objects[0].Style.Fill.Value)
			},
		},
		{
			name: "array-classes",
			text: `classes: {
  dragon_ball: {
    label: ""
    shape: circle
    style.fill: orange
  }
  path: {
    label: "then"
    style.stroke-width: 4
  }
	path2: {
    style.stroke-width: 2
	}
}
nostar: { class: [dragon_ball; path] }
1star: { class: [path; dragon_ball] }

nostar -> 1star: { class: [path; path2] }
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "then", g.Objects[0].Label.Value)
				tassert.Equal(t, "", g.Objects[1].Label.Value)
				tassert.Equal(t, "circle", g.Objects[0].Shape.Value)
				tassert.Equal(t, "circle", g.Objects[1].Shape.Value)
				tassert.Equal(t, "2", g.Edges[0].Style.StrokeWidth.Value)
			},
		},
		{
			name: "comma-array-class",

			text: `classes: {
  dragon_ball: {
    label: ""
    shape: circle
    style.fill: orange
  }
  path: {
    label: "then"
    style.stroke-width: 4
  }
}
nostar: { class: [dragon_ball, path] }`,
			expErr: `d2/testdata/d2compiler/TestCompile/comma-array-class.d2:12:11: class "dragon_ball, path" not found. Did you mean to use ";" to separate array items?`,
		},
		{
			name: "reordered-classes",
			text: `classes: {
  x: {
    shape: circle
  }
}
a.class: x
classes.x.shape: diamond
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 1, len(g.Objects))
				tassert.Equal(t, "diamond", g.Objects[0].Shape.Value)
			},
		},
		{
			name: "nested-array-classes",
			text: `classes: {
  one target: {
		target-arrowhead.label: 1
  }
	association: {
		target-arrowhead.shape: arrow
	}
}

a -> b: { class: [one target; association] }
a -> b: { class: [association; one target] }
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				// They have the same, regardless of order of class application
				// since the classes modify attributes exclusive of each other
				tassert.Equal(t, "1", g.Edges[0].DstArrowhead.Label.Value)
				tassert.Equal(t, "1", g.Edges[1].DstArrowhead.Label.Value)
				tassert.Equal(t, "arrow", g.Edges[0].DstArrowhead.Shape.Value)
				tassert.Equal(t, "arrow", g.Edges[1].DstArrowhead.Shape.Value)
			},
		},
		{
			name: "var_in_glob",
			text: `vars: {
  v: {
    ok
  }
}

x1 -> x2

x*: {
  ...${v}
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, 4, len(g.Objects))
				tassert.Equal(t, "x1", g.Objects[0].AbsID())
				tassert.Equal(t, "x1.ok", g.Objects[1].AbsID())
				tassert.Equal(t, "x2", g.Objects[2].AbsID())
				tassert.Equal(t, "x2.ok", g.Objects[3].AbsID())
			},
		},
		{
			name: "glob-spread-vars/1",
			text: `vars: {
  b: {
    1
  }
}

a: {
  ...${b}
  *.style.fill: red
}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, "1", g.Objects[1].Label.Value)
				assert.Equal(t, "red", g.Objects[1].Style.Fill.Value)
			},
		},
		{
			name: "glob-spread-vars/2",
			text: `vars: {
  b: {
    1
		2
  }
}

a: {
  ...${b}
  ** -> _.ok
}

ok
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				assert.Equal(t, 2, len(g.Edges))
			},
		},
		{
			name: "import-var-chain",

			text: `...@dev
`,
			files: map[string]string{
				"dev.d2": `
vars: {
  a: {
    b
  }
  c: {
    ...${a}
  }
}
`,
			},
		},
		{
			name: "var_in_markdown",
			text: `vars: {
  v: ok
}

x: |md
  m${v}y

	` + "`hey ${v}`" + `

	regular markdown

	` + "```" + `
	bye ${v}
	` + "```" + `
|
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.True(t, strings.Contains(g.Objects[0].Attributes.Label.Value, "moky"))
				tassert.False(t, strings.Contains(g.Objects[0].Attributes.Label.Value, "m${v}y"))
				// Code spans untouched
				tassert.True(t, strings.Contains(g.Objects[0].Attributes.Label.Value, "hey ${v}"))
				// Code blocks untouched
				tassert.True(t, strings.Contains(g.Objects[0].Attributes.Label.Value, "bye ${v}"))
			},
		},
		{
			name: "var_nested_in_markdown",
			text: `vars: {
  v: {
		g: ok
  }
}

x: |md
  m${v.g}y
|
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.True(t, strings.Contains(g.Objects[0].Attributes.Label.Value, "moky"))
			},
		},
		{
			name: "var_in_vars",
			text: `vars: {
    Apple: {
        shape:circle
        label:Granny Smith
    }
    Cherry: {
        shape:circle
        label:Rainier Cherry
    }
    SummerFruit: {
        xx: ${Apple}
        cc: ${Cherry}
        xx -> cc
    }
}

x: ${Apple}
c: ${Cherry}
sf: ${SummerFruit}
`,
		},
		{
			name: "spread_var_order",
			text: `vars: {
  before_elem: {
    "before_elem"
  }
  after_elem: {
    "after_elem"
  }
}

...${before_elem}
elem
...${after_elem}
`,
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "before_elem", g.Objects[0].AbsID())
				tassert.Equal(t, "elem", g.Objects[1].AbsID())
				tassert.Equal(t, "after_elem", g.Objects[2].AbsID())
			},
		},
		{
			name: "class-shape-class",
			text: `classes: {
  classClass: {
    shape: class
  }
}

object: {
  class: classClass
  length(): int
}
`,
		},
		{
			name: "no-class-primary",
			text: `x.class
`,
			expErr: `d2/testdata/d2compiler/TestCompile/no-class-primary.d2:1:3: reserved field "class" must have a value`,
		},
		{
			name: "no-class-inside-classes",
			text: `classes: {
  x: {
    class: y
  }
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/no-class-inside-classes.d2:3:5: "class" cannot appear within "classes"`,
		},
		{
			// This is okay
			name: "missing-class",
			text: `x.class: yo
`,
		},
		{
			name: "classes-unreserved",
			text: `classes: {
  mango: {
    seed
  }
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/classes-unreserved.d2:3:5: seed is an invalid class field, must be reserved keyword`,
		},
		{
			name: "classes-internal-edge",
			text: `classes: {
  mango: {
		width: 100
  }
  jango: {
    height: 100
  }
  mango -> jango
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/classes-internal-edge.d2:8:3: classes cannot contain an edge`,
		},
		{
			name: "reserved-composite",
			text: `shape: rectangle {
  alice -> bob: What does it mean\nto be well-adjusted?
  bob -> alice: The ability to play bridge or\ngolf as if they were games.
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/reserved-composite.d2:1:1: reserved field shape does not accept composite`,
		},
		{
			name: "text_no_label",
			text: `a: "ok" {
	shape: text
}
b: " \n " {
	shape: text
}
c: "" {
	shape: text
}
d: "" {
	shape: circle
}
e: " \n "
f: |md  |
g: |md

|
`,
			expErr: `d2/testdata/d2compiler/TestCompile/text_no_label.d2:14:1: block string cannot be empty
d2/testdata/d2compiler/TestCompile/text_no_label.d2:15:1: block string cannot be empty
d2/testdata/d2compiler/TestCompile/text_no_label.d2:4:1: shape text must have a non-empty label
d2/testdata/d2compiler/TestCompile/text_no_label.d2:7:1: shape text must have a non-empty label`,
		},
		{
			name: "var-not-color",
			text: `vars: {
  d2-config: {
    theme-overrides: {
      B1: potato
			potato: B1
    }
  }
}
a
`,
			expErr: `d2/testdata/d2compiler/TestCompile/var-not-color.d2:4:7: expected "B1" to be a valid named color ("orange") or a hex code ("#f0ff3a")
d2/testdata/d2compiler/TestCompile/var-not-color.d2:5:4: "potato" is not a valid theme code`,
		},
		{
			name: "no_arrowheads_in_shape",

			text: `x.target-arrowhead.shape: cf-one
y.source-arrowhead.shape: cf-one
`,
			expErr: `d2/testdata/d2compiler/TestCompile/no_arrowheads_in_shape.d2:1:3: "target-arrowhead" can only be used on connections
d2/testdata/d2compiler/TestCompile/no_arrowheads_in_shape.d2:2:3: "source-arrowhead" can only be used on connections`,
		},
		{
			name: "shape-hierarchy",
			text: `x: {
  layout: hierarchical
  a -> b
}
`,
		},
		{
			name: "fixed-pos-shape-hierarchy",
			text: `x: {
  layout: hierarchical
  a -> b
	a.top: 20
	a.left: 20
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/fixed-pos-shape-hierarchy.d2:4:2: position keywords cannot be used with hierarchical layout
d2/testdata/d2compiler/TestCompile/fixed-pos-shape-hierarchy.d2:5:2: position keywords cannot be used with hierarchical layout`,
		},
		{
			name: "vars-in-imports",
			text: `dev: {
  vars: {
    env: Dev
  }
  ...@template.d2
}

qa: {
  vars: {
    env: Qa
  }
  ...@template.d2
}
`,
			files: map[string]string{
				"template.d2": `env: {
  label: ${env} Environment
  vm: {
    label: My Virtual machine!
  }
}`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "dev.env", g.Objects[1].AbsID())
				tassert.Equal(t, "Dev Environment", g.Objects[1].Label.Value)
				tassert.Equal(t, "qa.env", g.Objects[2].AbsID())
				tassert.Equal(t, "Qa Environment", g.Objects[2].Label.Value)
			},
		},
		{
			name: "spread-import-link",
			text: `k

layers: {
  x: {...@x}
}`,
			files: map[string]string{
				"x.d2": `a.link: layers.b
layers: {
  b: {
    d
  }
}`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x.layers.b", g.Layers[0].Objects[0].Link.Value)
			},
		},
		{
			name: "import-link-underscore-1",
			text: `k

layers: {
  x: {...@x}
}`,
			files: map[string]string{
				"x.d2": `a
layers: {
  b: {
    d.link: _
		s.link: _.layers.k

    layers: {
      c: {
        c.link: _
				z.link: _._
				f.link: _._.layers.b
      }
    }
  }
  k: {
    k
  }
}`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x", g.Layers[0].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.x.layers.b", g.Layers[0].Layers[0].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.x", g.Layers[0].Layers[0].Layers[0].Objects[1].Link.Value)
				tassert.Equal(t, "root.layers.x.layers.b", g.Layers[0].Layers[0].Layers[0].Objects[2].Link.Value)
				tassert.Equal(t, "root.layers.x.layers.k", g.Layers[0].Layers[0].Objects[1].Link.Value)
			},
		},
		{
			name: "import-link-underscore-2",
			text: `k

layers: {
  x: @x
}`,
			files: map[string]string{
				"x.d2": `a
layers: {
  b: {
    d.link: _
		s.link: _.layers.k

    layers: {
      c: {
        c.link: _
				z.link: _._
				f.link: _._.layers.b
      }
    }
  }
  k: {
    k
  }
}`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x", g.Layers[0].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.x.layers.b", g.Layers[0].Layers[0].Layers[0].Objects[0].Link.Value)
				tassert.Equal(t, "root.layers.x", g.Layers[0].Layers[0].Layers[0].Objects[1].Link.Value)
				tassert.Equal(t, "root.layers.x.layers.b", g.Layers[0].Layers[0].Layers[0].Objects[2].Link.Value)
				tassert.Equal(t, "root.layers.x.layers.k", g.Layers[0].Layers[0].Objects[1].Link.Value)
			},
		},
		{
			name: "import-link-underscore-3",
			text: `k

layers: {
  x: @x
	b: {
    b
  }
}`,
			files: map[string]string{
				"x.d2": `a
layers: {
  y: @y
}`,
				"y.d2": `o.link: _._.layers.b
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.b", g.Layers[0].Layers[0].Objects[0].Link.Value)
			},
		},
		{
			name: "invalid-link-1",
			text: `k

layers: {
  x: {...@x}
}`,
			files: map[string]string{
				"x.d2": `k
layers: {
  y.link: @n
}`,
				"n.d2": `n`,
			},
			expErr: `d2/testdata/d2compiler/TestCompile/x.d2:3:5: a board itself cannot be linked; only objects within a board can be linked`,
		},
		{
			name: "invalid-link-2",
			text: `k

layers: {
  x: @x
}`,
			files: map[string]string{
				"x.d2": `k
layers: {
  y.link: @n
}`,
				"n.d2": `n`,
			},
			expErr: `d2/testdata/d2compiler/TestCompile/x.d2:3:5: a board itself cannot be linked; only objects within a board can be linked`,
		},
		{
			name: "import-nested-layers",
			text: `k

layers: {
  x: {...@x}
}`,
			files: map[string]string{
				"x.d2": `a
layers: {
  b: {
		d

		layers: {
		  c: {
			  c
			}
		}
  }
}`,
			},
		},
		{
			name: "multiple-import-nested-layers",
			text: `k

layers: {
  x: {...@y/x}
}`,
			files: map[string]string{
				"y/x.d2": `a.c.link: layers.b

layers: {
  b: {...@n}
}`,
				"y/n.d2": "p",
			},
		},
		{
			name: "import-link-layer-1",
			text: `k

layers: {
  x: {...@y}
  z: { hi }
}`,
			files: map[string]string{
				"y.d2": `a.link: _.layers.z
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.z", g.Layers[0].Objects[0].Link.Value)
			},
		},
		{
			name: "import-link-layer-2",
			text: `...@y

layers: {
  z: { hi }
}`,
			files: map[string]string{
				"y.d2": `a.link: layers.z
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.z", g.Objects[0].Link.Value)
			},
		},
		{
			name: "import-link-layer-3",
			text: `k

layers: {
  x: {...@y}
  z: { hi }
}`,
			files: map[string]string{
				"y.d2": `a
layers: {
  lol: {
    asdf.link: _._.layers.z
  }
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.z", g.Layers[0].Layers[0].Objects[0].Link.Value)
			},
		},
		{
			name: "import-link-layer-4",
			text: `k

layers: {
  x: @y
  z: { hi }
}`,
			files: map[string]string{
				"y.d2": `a
layers: {
  lol: {
    asdf.link: _.layers.z
  }
	z: { fjf }
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "root.layers.x.layers.z", g.Layers[0].Layers[0].Objects[0].Link.Value)
			},
		},
		{
			name: "sql-table-header-newline",
			text: `x: {
  shape: sql-table
  label: hello\nworld
}

y: "hello\nworld" {
  shape: sql-table
	hi: there
}
`,
			expErr: `d2/testdata/d2compiler/TestCompile/sql-table-header-newline.d2:3:3: shape sql-table cannot have newlines in label
d2/testdata/d2compiler/TestCompile/sql-table-header-newline.d2:6:1: shape sql-table cannot have newlines in label`,
		},
		{
			name: "sequence-diagram-icons",
			text: `layout: sequence
svc_1: {
  icon: https://icons.terrastruct.com/dev%2Fdocker.svg
  shape: image
}

a: A
b: B

svc_1.t1 -> a: do with A
svc_1."think about A"
svc_1.t2 -> b: do with B
`,
		},
		{
			name: "layer-import-nested-layer",
			text: `layers: {
	ok: {...@meow}
}
`,
			files: map[string]string{
				"meow.d2": `layers: {
  1: {
    asdf
  }
}
`,
			},
			assertions: func(t *testing.T, g *d2graph.Graph) {
				tassert.Equal(t, "d2/testdata/d2compiler/TestCompile/layer-import-nested-layer.d2", g.Layers[0].AST.Range.Path)
				tassert.Equal(t, "d2/testdata/d2compiler/TestCompile/meow.d2", g.Layers[0].Layers[0].AST.Range.Path)
			},
		},
		{
			name: "invalid_gradient_color_stop",
			text: `
				x
				x.style.fill: "linear-gradient(#ggg, #000)"
			`,
			expErr: `d2/testdata/d2compiler/TestCompile/invalid_gradient_color_stop.d2:3:19: expected "fill" to be a valid named color ("orange"), a hex code ("#f0ff3a"), or a gradient ("linear-gradient(red, blue)")`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := &d2compiler.CompileOptions{}
			if tc.files != nil {
				tc.files["index.d2"] = tc.text
				renamed := make(map[string]string)
				for file, content := range tc.files {
					renamed[fmt.Sprintf("d2/testdata/d2compiler/TestCompile/%v", file)] = content
				}
				fs, err := mapfs.New(renamed)
				assert.Success(t, err)
				t.Cleanup(func() {
					err = fs.Close()
					assert.Success(t, err)
				})
				opts.FS = fs
			}
			d2Path := fmt.Sprintf("d2/testdata/d2compiler/%v.d2", t.Name())
			g, _, err := d2compiler.Compile(d2Path, strings.NewReader(tc.text), opts)
			if tc.expErr != "" {
				if err == nil {
					t.Fatalf("expected error with: %q", tc.expErr)
				}
				ds, err := diff.Strings(tc.expErr, err.Error())
				if err != nil {
					t.Fatal(err)
				}
				if ds != "" {
					t.Fatalf("unexpected error: %s", ds)
				}
			} else if err != nil {
				t.Fatal(err)
			}

			if tc.expErr == "" && tc.assertions != nil {
				t.Run("assertions", func(t *testing.T) {
					tc.assertions(t, g)
				})
			}

			got := struct {
				Graph *d2graph.Graph `json:"graph"`
				Err   error          `json:"err"`
			}{
				Graph: g,
				Err:   err,
			}

			err = diff.TestdataJSON(filepath.Join("..", "testdata", "d2compiler", t.Name()), got)
			assert.Success(t, err)
		})
	}
}

func TestCompile2(t *testing.T) {
	t.Parallel()

	t.Run("boards", testBoards)
	t.Run("seqdiagrams", testSeqDiagrams)
	t.Run("nulls", testNulls)
	t.Run("vars", testVars)
	t.Run("globs", testGlobs)
}

func testBoards(t *testing.T) {
	t.Parallel()

	tca := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "root",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `base

layers: {
  one: {
    santa
  }
  two: {
    clause
  }
}
`, "")
				assert.Equal(t, 2, len(g.Layers))
				assert.Equal(t, "one", g.Layers[0].Name)
				assert.Equal(t, "two", g.Layers[1].Name)
			},
		},
		{
			name: "recursive",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `base

layers: {
  one: {
    santa
  }
  two: {
    clause
		steps: {
			seinfeld: {
				reindeer
			}
			missoula: {
				montana
			}
		}
  }
}
`, "")
				assert.Equal(t, 2, len(g.Layers))
				assert.Equal(t, "one", g.Layers[0].Name)
				assert.Equal(t, "two", g.Layers[1].Name)
				assert.Equal(t, 2, len(g.Layers[1].Steps))
			},
		},
		{
			name: "isFolderOnly",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
layers: {
  one: {
    santa
  }
  two: {
    clause
		scenarios: {
			seinfeld: {
			}
			missoula: {
				steps: {
					missus: one two three
				}
			}
		}
  }
}
`, "")
				assert.True(t, g.IsFolderOnly)
				assert.Equal(t, 2, len(g.Layers))
				assert.Equal(t, "one", g.Layers[0].Name)
				assert.Equal(t, "two", g.Layers[1].Name)
				assert.Equal(t, 2, len(g.Layers[1].Scenarios))
				assert.False(t, g.Layers[1].Scenarios[0].IsFolderOnly)
				assert.False(t, g.Layers[1].Scenarios[1].IsFolderOnly)
			},
		},
		{
			name: "isFolderOnly-shapes",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
direction: right

steps: {
  1: {
    RJ
  }
}
`, "")
				assert.True(t, g.IsFolderOnly)
			},
		},
		{
			name: "board-label-primary",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `hi
layers: {
  1: one {
    RJ
  }
  2: {
    label: two
    RJ
  }
}

scenarios: {
  x: b {
    k
  }
}
`, "")
				assert.Equal(t, "one", g.Layers[0].Root.Label.Value)
				assert.Equal(t, "two", g.Layers[1].Root.Label.Value)
				assert.Equal(t, "b", g.Scenarios[0].Root.Label.Value)
			},
		},
		{
			name: "no-inherit-label",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
label: hi

steps: {
  1: {
    RJ
  }
}
`, "")
				assert.True(t, g.Root.Label.MapKey != nil)
				assert.True(t, g.Steps[0].Root.Label.MapKey == nil)
			},
		},
		{
			name: "scenarios_edge_index",
			run: func(t *testing.T) {
				assertCompile(t, `a -> x

scenarios: {
  1: {
    (a -> x)[0].style.opacity: 0.1
  }
}
`, "")
			},
		},
		{
			name: "errs/duplicate_board",
			run: func(t *testing.T) {
				assertCompile(t, `base

layers: {
  one: {
    santa
  }
}
steps: {
	one: {
		clause
	}
}
`, `d2/testdata/d2compiler/TestCompile2/boards/errs/duplicate_board.d2:9:2: board name one already used by another board`)
			},
		},
		{
			name: "style-nested-boards",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `**.style.stroke: black

scenarios: {
  a: {
    x
  }
  b: {
    x
  }
}
steps: {
  c: {
    x
  }
  d: {
    x
  }
}
layers: {
  e: {
    x
  }
}
`, ``)
				assert.Equal(t, "black", g.Scenarios[0].Objects[0].Style.Stroke.Value)
				assert.Equal(t, "black", g.Scenarios[1].Objects[0].Style.Stroke.Value)
				assert.Equal(t, "black", g.Steps[0].Objects[0].Style.Stroke.Value)
				assert.Equal(t, "black", g.Steps[1].Objects[0].Style.Stroke.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Layers[0].Objects[0].Style.Stroke)
			},
		},
	}

	for _, tc := range tca {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.run(t)
		})
	}
}

func testSeqDiagrams(t *testing.T) {
	t.Parallel()

	const frames = `Office chatter: {
  layout: sequence
  alice: Alice
  bob: Bobby
  awkward small talk: {
    shape: edge-group
    alice -> bob: uhm, hi
    bob -> alice: oh, hello
    icebreaker attempt: {
      shape: edge-group
      alice -> bob: what did you have for lunch?
    }
    unfortunate outcome: {
      shape: edge-group
      bob -> alice: that's personal
    }
  }
`
	t.Run("actors across message groups", func(t *testing.T) {
		g := compileSequence(t, frames+`  awkward small talk.icebreaker attempt.alice -> awkward small talk.unfortunate outcome.bob
}`)
		assert.Equal(t, 5, len(g.Edges))
		edge := g.Edges[4]
		assert.Equal(t, "Office chatter.alice", edge.Src.AbsID())
		assert.Equal(t, "Office chatter.bob", edge.Dst.AbsID())
	})

	t.Run("message between groups", func(t *testing.T) {
		_, _, err := d2compiler.Compile("sequence.d2", strings.NewReader(frames+`  awkward small talk.icebreaker attempt -> awkward small talk.unfortunate outcome
}`), nil)
		tassert.ErrorContains(t, err, "sequence diagram messages can only connect actors or spans")
	})
}

func testNulls(t *testing.T) {
	t.Parallel()

	t.Run("basic", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "shape",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a
a: null
`, "")
					assert.Equal(t, 0, len(g.Objects))
				},
			},
			{
				name: "basic-edge",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a -> b
(a -> b)[0]: null
`, "")
					assert.Equal(t, 2, len(g.Objects))
					assert.Equal(t, 0, len(g.Edges))
				},
			},
			{
				name: "nested-edge",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a.b.c -> a.d.e
a.b.c -> a.d.e

a.(b.c -> d.e)[0]: null
(a.b.c -> a.d.e)[1]: null
`, "")
					assert.Equal(t, 5, len(g.Objects))
					assert.Equal(t, 0, len(g.Edges))
				},
			},
			{
				name: "attribute",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a.style.opacity: 0.2
a.style.opacity: null
			`, "")
					assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Opacity)
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("reappear", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "shape",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a
a: null
a
`, "")
					assert.Equal(t, 1, len(g.Objects))
				},
			},
			{
				name: "edge",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a -> b
(a -> b)[0]: null
a -> b
`, "")
					assert.Equal(t, 2, len(g.Objects))
					assert.Equal(t, 1, len(g.Edges))
				},
			},
			{
				name: "attribute-reset",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a.style.opacity: 0.2
a: null
a
`, "")
					assert.Equal(t, 1, len(g.Objects))
					assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Opacity)
				},
			},
			{
				name: "edge-reset",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a -> b
a: null
a
`, "")
					assert.Equal(t, 2, len(g.Objects))
					assert.Equal(t, 0, len(g.Edges))
				},
			},
			{
				name: "children-reset",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a.b.c
a.b: null
a.b
`, "")
					assert.Equal(t, 2, len(g.Objects))
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("implicit", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "delete-connection",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
x -> y
y: null
`, "")
					assert.Equal(t, 1, len(g.Objects))
					assert.Equal(t, 0, len(g.Edges))
				},
			},
			{
				name: "delete-nested-connection",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
a -> b.c
b.c: null
`, "")
					assert.Equal(t, 2, len(g.Objects))
					assert.Equal(t, 0, len(g.Edges))
				},
			},
			{
				name: "delete-multiple-connections",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
x -> y
z -> y
y -> a
y: null
`, "")
					assert.Equal(t, 3, len(g.Objects))
					assert.Equal(t, 0, len(g.Edges))
				},
			},
			{
				name: "no-delete-connection",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
y: null
x -> y
`, "")
					assert.Equal(t, 2, len(g.Objects))
					assert.Equal(t, 1, len(g.Edges))
				},
			},
			{
				name: "delete-children",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
x.y.z
a.b.c

x: null
a.b: null
`, "")
					assert.Equal(t, 1, len(g.Objects))
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("multiboard", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "scenario",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
x

scenarios: {
  a: {
    x: null
  }
}
`, "")
					assert.Equal(t, 0, len(g.Scenarios[0].Objects))
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})
}

func testVars(t *testing.T) {
	t.Parallel()

	t.Run("basic", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "shape-label",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
hi: ${x}
`, "")
					assert.Equal(t, 1, len(g.Objects))
					assert.Equal(t, "im a var", g.Objects[0].Label.Value)
				},
			},
			{
				name: "style",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  primary-color: red
}
hi: {
  style.fill: ${primary-color}
}
`, "")
					assert.Equal(t, 1, len(g.Objects))
					assert.Equal(t, "red", g.Objects[0].Style.Fill.Value)
				},
			},
			{
				name: "number",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	columns: 2
}
hi: {
	layout: grid {columns: ${columns}; flow: column}
	x
}
`, "")
					assert.Equal(t, "2", g.Objects[0].GridColumns.Value)
				},
			},
			{
				name: "nested",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	colors: {
    primary: {
      button: red
    }
  }
}
hi: {
  style.fill: ${colors.primary.button}
}
`, "")
					assert.Equal(t, "red", g.Objects[0].Style.Fill.Value)
				},
			},
			{
				name: "combined",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
hi: 1 ${x} 2
`, "")
					assert.Equal(t, "1 im a var 2", g.Objects[0].Label.Value)
				},
			},
			{
				name: "double-quoted",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
hi: "1 ${x} 2"
`, "")
					assert.Equal(t, "1 im a var 2", g.Objects[0].Label.Value)
				},
			},
			{
				name: "double-border",
				run: func(t *testing.T) {
					assertCompile(t, `
a.shape: Circle
a.style.double-border: true
`, "")
				},
			},
			{
				name: "invalid-double-border",
				run: func(t *testing.T) {
					assertCompile(t, `
a.shape: hexagon
a.style.double-border: true
`, `d2/testdata/d2compiler/TestCompile2/vars/basic/invalid-double-border.d2:3:1: key "double-border" can only be applied to squares, rectangles, circles, ovals`)
				},
			},
			{
				name: "single-quoted",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
hi: '1 ${x} 2'
`, "")
					assert.Equal(t, "1 ${x} 2", g.Objects[0].Label.Value)
				},
			},
			{
				name: "edge-label",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
a -> b: ${x}
`, "")
					assert.Equal(t, 1, len(g.Edges))
					assert.Equal(t, "im a var", g.Edges[0].Label.Value)
				},
			},
			{
				name: "edge-map",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
a -> b: {
  target-arrowhead.label: ${x}
}
`, "")
					assert.Equal(t, 1, len(g.Edges))
					assert.Equal(t, "im a var", g.Edges[0].DstArrowhead.Label.Value)
				},
			},
			{
				name: "quoted-var",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  primaryColors: {
    button: {
      active: "#4baae5"
    }
  }
}

button: {
  style: {
    border-radius: 5
    fill: ${primaryColors.button.active}
  }
}
`, "")
					assert.Equal(t, `#4baae5`, g.Objects[0].Style.Fill.Value)
				},
			},
			{
				name: "quoted-var-quoted-sub",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: "hi"
}

y: "hey ${x}"
`, "")
					assert.Equal(t, `hey hi`, g.Objects[0].Label.Value)
				},
			},
			{
				name: "parent-scope",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im root var
}
a: {
  vars: {
    b: im nested var
  }
  hi: ${x}
}
`, "")
					assert.Equal(t, "im root var", g.Objects[1].Label.Value)
				},
			},
			{
				name: "map",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  cool-style: {
		fill: red
  }
  arrows: {
    target-arrowhead.label: yay
  }
}
hi.style: ${cool-style}
a -> b: ${arrows}
`, "")
					assert.Equal(t, "red", g.Objects[0].Style.Fill.Value)
					assert.Equal(t, "yay", g.Edges[0].DstArrowhead.Label.Value)
				},
			},
			{
				name: "primary-and-composite",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	x: all {
		a: b
  }
}
z: ${x}
`, "")
					assert.Equal(t, "z", g.Objects[0].ID)
					assert.Equal(t, "all", g.Objects[0].Label.Value)
					assert.Equal(t, 1, len(g.Objects[0].Children))
				},
			},
			{
				name: "spread",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	x: all {
		a: b
    b: c
  }
}
z: {
  ...${x}
  c
}
`, "")
					assert.Equal(t, "z", g.Objects[0].ID)
					assert.Equal(t, 4, len(g.Objects))
					assert.Equal(t, 3, len(g.Objects[0].Children))
				},
			},
			{
				name: "array",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	base-constraints: [UNQ; NOT NULL]
}
a: {
  shape: sql-table
	b: int {constraint: ${base-constraints}}
}
`, "")
					assert.Equal(t, "a", g.Objects[0].ID)
					assert.Equal(t, 2, len(g.Objects[0].SQLTable.Columns[0].Constraint))
				},
			},
			{
				name: "comment-array",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  list: [
    "a";
    "b";
    "c";
    "d"
    # e
  ]
}

a
`, "")
				},
			},
			{
				name: "spread-array",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	base-constraints: [UNQ; NOT NULL]
}
a: {
  shape: sql-table
	b: int {constraint: [PK; ...${base-constraints}]}
}
`, "")
					assert.Equal(t, "a", g.Objects[0].ID)
					assert.Equal(t, 3, len(g.Objects[0].SQLTable.Columns[0].Constraint))
				},
			},
			{
				name: "sub-array",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	x: all
}
z.class: [a; ${x}]
`, "")
					assert.Equal(t, "z", g.Objects[0].ID)
					assert.Equal(t, "all", g.Objects[0].Attributes.Classes[1])
				},
			},
			{
				name: "multi-part-array",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	x: all
}
z.class: [a; ${x}together]
`, "")
					assert.Equal(t, "z", g.Objects[0].ID)
					assert.Equal(t, "alltogether", g.Objects[0].Attributes.Classes[1])
				},
			},
			{
				name: "double-quote-primary",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	x: always {
    a: b
  }
}
z: "${x} be my maybe"
`, "")
					assert.Equal(t, "z", g.Objects[0].ID)
					assert.Equal(t, "always be my maybe", g.Objects[0].Label.Value)
				},
			},
			{
				name: "spread-nested",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  disclaimer: {
    I am not a lawyer
  }
}
custom-disclaimer: DRAFT DISCLAIMER {
  ...${disclaimer}
}
`, "")
					assert.Equal(t, 2, len(g.Objects))
				},
			},
			{
				name: "spread-edge",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  connections: {
    x -> a
  }
}
hi: {
  ...${connections}
}
`, "")
					assert.Equal(t, 3, len(g.Objects))
					assert.Equal(t, 1, len(g.Edges))
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("override", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "label",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}
hi: ${x}
hi: not a var
`, "")
					assert.Equal(t, 1, len(g.Objects))
					assert.Equal(t, "not a var", g.Objects[0].Label.Value)
				},
			},
			{
				name: "map",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im root var
}
a: {
  vars: {
    x: im nested var
  }
  hi: ${x}
}
`, "")
					assert.Equal(t, "im nested var", g.Objects[1].Label.Value)
				},
			},
			{
				name: "var-in-var",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
	surname: Smith
}
a: {
  vars: {
		trade1: Black${surname}
		trade2: Metal${surname}
  }
  hi: ${trade1}
}
`, "")
					assert.Equal(t, "BlackSmith", g.Objects[1].Label.Value)
				},
			},
			{
				name: "recursive-var",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: a
}
hi: {
  vars: {
    x: ${x}-b
		b: ${x}
  }
  yo: ${x}
  hey: ${b}
}
`, "")
					assert.Equal(t, "a-b", g.Objects[1].Label.Value)
					assert.Equal(t, "a-b", g.Objects[2].Label.Value)
				},
			},
			{
				name: "null",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	surname: Smith
}
a: {
  vars: {
		surname: null
  }
  hi: John ${surname}
}
`, `d2/testdata/d2compiler/TestCompile2/vars/override/null.d2:9:3: could not resolve variable "surname"`)
				},
			},
			{
				name: "nested-null",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	surnames: {
    john: smith
  }
}
a: {
  vars: {
		surnames: {
      john: null
    }
  }
  hi: John ${surname}
}
`, `d2/testdata/d2compiler/TestCompile2/vars/override/nested-null.d2:13:3: could not resolve variable "surname"`)
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("boards", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "layer",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}

layers: {
  l: {
    hi: ${x}
  }
}
`, "")
					assert.Equal(t, 1, len(g.Layers[0].Objects))
					assert.Equal(t, "im a var", g.Layers[0].Objects[0].Label.Value)
				},
			},
			{
				name: "layer-2",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: root var x
  y: root var y
}

layers: {
  l: {
    vars: {
      x: layer var x
    }
    hi: ${x}
    hello: ${y}
  }
}
`, "")
					assert.Equal(t, "hi", g.Layers[0].Objects[0].ID)
					assert.Equal(t, "layer var x", g.Layers[0].Objects[0].Label.Value)
					assert.Equal(t, "hello", g.Layers[0].Objects[1].ID)
					assert.Equal(t, "root var y", g.Layers[0].Objects[1].Label.Value)
				},
			},
			{
				name: "scenario",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im a var
}

scenarios: {
  l: {
    hi: ${x}
  }
}
`, "")
					assert.Equal(t, 1, len(g.Scenarios[0].Objects))
					assert.Equal(t, "im a var", g.Scenarios[0].Objects[0].Label.Value)
				},
			},
			{
				name: "overlay",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im x var
}

scenarios: {
  l: {
    vars: {
      y: im y var
    }
    x: ${x}
    y: ${y}
  }
}
layers: {
  l2: {
    vars: {
      y: im y var
    }
    x: ${x}
    y: ${y}
  }
}
`, "")
					assert.Equal(t, 2, len(g.Scenarios[0].Objects))
					assert.Equal(t, "im x var", g.Scenarios[0].Objects[0].Label.Value)
					assert.Equal(t, "im y var", g.Scenarios[0].Objects[1].Label.Value)
					assert.Equal(t, 2, len(g.Layers[0].Objects))
					assert.Equal(t, "im x var", g.Layers[0].Objects[0].Label.Value)
					assert.Equal(t, "im y var", g.Layers[0].Objects[1].Label.Value)
				},
			},
			{
				name: "replace",
				run: func(t *testing.T) {
					g, _ := assertCompile(t, `
vars: {
  x: im x var
}

scenarios: {
  l: {
    vars: {
      x: im replaced x var
    }
    x: ${x}
  }
}
`, "")
					assert.Equal(t, 1, len(g.Scenarios[0].Objects))
					assert.Equal(t, "im replaced x var", g.Scenarios[0].Objects[0].Label.Value)
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("config", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "basic",
				run: func(t *testing.T) {
					_, config := assertCompile(t, `
vars: {
	d2-config: {
    sketch: true
  }
}

x -> y
`, "")
					assert.Equal(t, true, *config.Sketch)
				},
			},
			{
				name: "invalid",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	d2-config: {
    sketch: lol
  }
}

x -> y
`, `d2/testdata/d2compiler/TestCompile2/vars/config/invalid.d2:4:5: expected a boolean for "sketch", got "lol"`)
				},
			},
			{
				name: "not-root",
				run: func(t *testing.T) {
					assertCompile(t, `
x: {
  vars: {
  	d2-config: {
      sketch: false
    }
  }
}
`, `d2/testdata/d2compiler/TestCompile2/vars/config/not-root.d2:4:4: "d2-config" can only appear at root vars`)
				},
			},
			{
				name: "data",
				run: func(t *testing.T) {
					_, config := assertCompile(t, `
vars: {
	d2-config: {
		data: {
      cat: hat
      later: [1;5;2]
    }
  }
}
`, ``)
					assert.Equal(t, 2, len(config.Data))
					assert.Equal(t, "hat", config.Data["cat"])
					assert.Equal(t, "1", (config.Data["later"]).([]any)[0])
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})

	t.Run("errors", func(t *testing.T) {
		t.Parallel()

		tca := []struct {
			name string
			skip bool
			run  func(t *testing.T)
		}{
			{
				name: "missing",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  x: hey
}
hi: ${z}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/missing.d2:5:1: could not resolve variable "z"`)
				},
			},
			{
				name: "multi-part-map",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  x: {
    a: b
  }
}
hi: 1 ${x}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/multi-part-map.d2:7:1: cannot substitute composite variable "x" as part of a string`)
				},
			},
			{
				name: "quoted-empty",
				run: func(t *testing.T) {
					assertCompile(t, `vars: {steps}
hi: "count: ${steps}"
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/quoted-empty.d2:2:1: cannot substitute variable without value: "steps"`)
				},
			},
			{
				name: "quoted-map",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  x: {
    a: b
  }
}
hi: "${x}"
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/quoted-map.d2:7:1: cannot substitute map variable "x" in quotes`)
				},
			},
			{
				name: "nested-missing",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  x: {
    y: hey
  }
}
hi: ${x.z}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/nested-missing.d2:7:1: could not resolve variable "x.z"`)
				},
			},
			{
				name: "out-of-scope",
				run: func(t *testing.T) {
					assertCompile(t, `
a: {
  vars: {
    x: hey
  }
}
hi: ${x}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/out-of-scope.d2:7:1: could not resolve variable "x"`)
				},
			},
			{
				name: "recursive-var",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  x: ${x}
}
hi: ${x}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/recursive-var.d2:3:3: could not resolve variable "x"`)
				},
			},

			{
				name: "spread-non-map",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	x: all
}
z: {
  ...${x}
  c
}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/spread-non-map.d2:6:3: cannot spread non-composite`)
				},
			},
			{
				name: "missing-array",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	x: b
}
z: {
  class: [...${a}]
}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/missing-array.d2:6:3: could not resolve variable "a"`)
				},
			},
			{
				name: "spread-non-array",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	x: {
    a: b
  }
}
z: {
  class: [...${x}]
}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/spread-non-array.d2:8:11: cannot spread non-array into array`)
				},
			},
			{
				name: "spread-non-solo",
				// NOTE: this doesn't get parsed correctly and so the error message isn't exactly right, but the important thing is that it errors
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
	x: {
    a: b
  }
}
z: {
	d: ...${x}
  c
}
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/spread-non-solo.d2:8:2: cannot substitute composite variable "x" as part of a string`)
				},
			},
			{
				name: "spread-mid-string",
				run: func(t *testing.T) {
					assertCompile(t, `
vars: {
  test: hello
}

mybox: {
  label: prefix${test}suffix
}
`, "")
				},
			},
			{
				name: "undeclared-var-usage",
				run: func(t *testing.T) {
					assertCompile(t, `
x: { ...${v} }
`, `d2/testdata/d2compiler/TestCompile2/vars/errors/undeclared-var-usage.d2:2:4: could not resolve variable "v"`)
				},
			},
			{
				name: "split-var-usage",
				run: func(t *testing.T) {
					assertCompile(t, `
x1

vars: {
  v: {
    style.fill: green
  }
}

x1: { ...${v} }
`, ``)
				},
			},
		}

		for _, tc := range tca {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if tc.skip {
					t.SkipNow()
				}
				tc.run(t)
			})
		}
	})
}

func testGlobs(t *testing.T) {
	t.Parallel()

	tca := []struct {
		name string
		skip bool
		run  func(t *testing.T)
	}{
		{
			name: "alixander-lazy-globs-review/1",
			run: func(t *testing.T) {
				assertCompile(t, `
***.style.fill: yellow
**.shape: circle
*.style.multiple: true

x: {
  y
}

layers: {
  next: {
    a
  }
}
`, "")
			},
		},
		{
			name: "alixander-lazy-globs-review/2",
			run: func(t *testing.T) {
				assertCompile(t, `
**.style.fill: yellow

scenarios: {
  b: {
    a -> b
  }
}
`, "")
			},
		},
		{
			name: "alixander-lazy-globs-review/3",
			run: func(t *testing.T) {
				assertCompile(t, `
***: {
  c: d
}

***: {
  style.fill: red
}

table: {
  shape: sql-table
  a: b
}

class: {
  shape: class
  a: b
}
`, "")
			},
		},
		{
			name: "double-glob-err-val",
			run: func(t *testing.T) {
				assertCompile(t, `
**: {
  label: hi
  label.near: center
}

x: {
  a -> b
}
`, `d2/testdata/d2compiler/TestCompile2/globs/double-glob-err-val.d2:4:3: invalid "near" field`)
			},
		},
		{
			name: "double-glob-override-err-val",
			run: func(t *testing.T) {
				assertCompile(t, `
(** -> **)[*]: {
	label.near: top-center
}
(** -> **)[*]: {
	label.near: invalid
}

x: {
  a -> b
}
`, `d2/testdata/d2compiler/TestCompile2/globs/double-glob-override-err-val.d2:6:2: invalid "near" field`)
			},
		},
		{
			name: "creating-node-bug",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*.*a -> *.*b

container_1: {
	a
}

container_2: {
	b
}
`, ``)
				assert.Equal(t, 4, len(g.Objects))
			},
		},
		{
			name: "override-edge/1",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
(* -> *)[*].style.stroke: red
(* -> *)[*].style.stroke: green
a -> b
`, ``)
				assert.Equal(t, "green", g.Edges[0].Attributes.Style.Stroke.Value)
			},
		},
		{
			name: "override-edge/2",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
(* -> *)[*].style.stroke: red
a -> b: {style.stroke: green}
a -> b
`, ``)
				assert.Equal(t, "green", g.Edges[0].Attributes.Style.Stroke.Value)
				assert.Equal(t, "red", g.Edges[1].Attributes.Style.Stroke.Value)
			},
		},
		{
			name: "exists-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
  &link: *
	style.underline: true
}

x
y.link: https://google.com
`, ``)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Underline)
				assert.Equal(t, "true", g.Objects[1].Attributes.Style.Underline.Value)
			},
		},
		{
			name: "leaf-filter-1",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
**: {
  &leaf: false
  style.fill: red
}
**: {
  &leaf: true
  style.stroke: yellow
}
a.b.c
`, ``)
				assert.Equal(t, "a", g.Objects[0].ID)
				assert.Equal(t, "red", g.Objects[0].Attributes.Style.Fill.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Stroke)
				assert.Equal(t, "b", g.Objects[1].ID)
				assert.Equal(t, "red", g.Objects[1].Attributes.Style.Fill.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[1].Attributes.Style.Stroke)
				assert.Equal(t, "c", g.Objects[2].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[2].Attributes.Style.Fill)
				assert.Equal(t, "yellow", g.Objects[2].Attributes.Style.Stroke.Value)
			},
		},
		{
			name: "leaf-filter-2",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
**: {
  &leaf: true
  style.stroke: yellow
}
a: {
  b -> c
}
d: {
  e
}
`, ``)
				assert.Equal(t, "a", g.Objects[0].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Stroke)
				assert.Equal(t, "b", g.Objects[1].ID)
				assert.Equal(t, "yellow", g.Objects[1].Attributes.Style.Stroke.Value)
				assert.Equal(t, "c", g.Objects[2].ID)
				assert.Equal(t, "yellow", g.Objects[2].Attributes.Style.Stroke.Value)
				assert.Equal(t, "d", g.Objects[3].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[3].Attributes.Style.Stroke)
				assert.Equal(t, "e", g.Objects[4].ID)
				assert.Equal(t, "yellow", g.Objects[4].Attributes.Style.Stroke.Value)
			},
		},
		{
			name: "level-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
**: {
  &level: 0
  style.fill: red
}
**: {
  &level: 1
  style.stroke: yellow
}
(** -> **)[*]: {
  &src.level: 0
  &dst.level: 0
  style.stroke: blue
}
a.b.c

x -> y
a: {
  1 -> 2
}
a.1 -> x
`, ``)
				assert.Equal(t, "a", g.Objects[0].ID)
				assert.Equal(t, "red", g.Objects[0].Attributes.Style.Fill.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Stroke)

				assert.Equal(t, "b", g.Objects[1].ID)
				assert.Equal(t, "yellow", g.Objects[1].Attributes.Style.Stroke.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[1].Attributes.Style.Fill)

				assert.Equal(t, "c", g.Objects[2].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[2].Attributes.Style.Fill)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[2].Attributes.Style.Stroke)

				assert.Equal(t, "(x -> y)[0]", g.Edges[0].AbsID())
				assert.Equal(t, "blue", g.Edges[0].Attributes.Style.Stroke.Value)

				assert.Equal(t, "a.(1 -> 2)[0]", g.Edges[1].AbsID())
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[1].Attributes.Style.Stroke)

				assert.Equal(t, "(a.1 -> x)[0]", g.Edges[2].AbsID())
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[2].Attributes.Style.Stroke)
			},
		},
		{
			name: "connected-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
  &connected: true
  style.fill: red
}
a -> b
c
`, ``)
				assert.Equal(t, "a", g.Objects[0].ID)
				assert.Equal(t, "red", g.Objects[0].Attributes.Style.Fill.Value)
				assert.Equal(t, "b", g.Objects[1].ID)
				assert.Equal(t, "red", g.Objects[1].Attributes.Style.Fill.Value)
				assert.Equal(t, "c", g.Objects[2].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[2].Attributes.Style.Fill)
			},
		},
		{
			name: "and-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
  &shape: person
  &connected: true
  style.fill: red
}
(** -> **)[*]: {
  &src: a
  &dst: c
  style.stroke: yellow
}
a -> b
a.shape: person
a -> c
`, ``)
				assert.Equal(t, "a", g.Objects[0].ID)
				assert.Equal(t, "red", g.Objects[0].Attributes.Style.Fill.Value)
				assert.Equal(t, "b", g.Objects[1].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[1].Attributes.Style.Fill)
				assert.Equal(t, "c", g.Objects[2].ID)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[2].Attributes.Style.Fill)

				assert.Equal(t, "(a -> b)[0]", g.Edges[0].AbsID())
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[0].Attributes.Style.Stroke)
				assert.Equal(t, "(a -> c)[0]", g.Edges[1].AbsID())
				assert.Equal(t, "yellow", g.Edges[1].Attributes.Style.Stroke.Value)
			},
		},
		{
			name: "glob-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
  &link: *google*
	style.underline: true
}

x
y.link: https://google.com
z.link: https://yahoo.com
`, ``)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[0].Attributes.Style.Underline)
				assert.Equal(t, "true", g.Objects[1].Attributes.Style.Underline.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[2].Attributes.Style.Underline)
			},
		},
		{
			name: "reapply-scenario",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*.b*.shape: circle
x: {
  b
}

scenarios: {
  k: {
    x: {
      b
    }
  }
}
`, ``)
				assert.Equal(t, "circle", g.Objects[1].Attributes.Shape.Value)
				assert.Equal(t, "circle", g.Scenarios[0].Objects[1].Attributes.Shape.Value)
			},
		},
		{
			name: "second-scenario",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*.b*.shape: circle

scenarios: {
  k: {
    x: {
      b
    }
  }
  z: {
    x: {
      b
    }
  }
}
`, ``)
				assert.Equal(t, "circle", g.Scenarios[0].Objects[1].Attributes.Shape.Value)
				assert.Equal(t, "circle", g.Scenarios[1].Objects[1].Attributes.Shape.Value)
			},
		},
		{
			name: "default-glob-filter/1",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
	&shape: rectangle
  style.fill: red
}
*: {
  &style.opacity: 1
  style.stroke: blue
}
a
b.shape: circle
c.shape: rectangle
`, ``)
				assert.Equal(t, "red", g.Objects[0].Style.Fill.Value)
				assert.Equal(t, "blue", g.Objects[0].Style.Stroke.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[1].Style.Fill)
				assert.Equal(t, "red", g.Objects[2].Style.Fill.Value)
			},
		},
		{
			name: "default-glob-filter/2",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
	&shape: rectangle
  style.opacity: 0.2
}
a
b -> c
`, ``)
				assert.Equal(t, "0.2", g.Objects[0].Style.Opacity.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[0].Style.Opacity)
			},
		},
		{
			name: "default-glob-filter/3",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
	&icon: ""
  style.opacity: 0.2
}
a
b.icon: https://google.com/cat.jpg
`, ``)
				assert.Equal(t, "0.2", g.Objects[0].Style.Opacity.Value)
				assert.Equal(t, (*d2graph.Scalar)(nil), g.Objects[1].Style.Opacity)
			},
		},
		{
			name: "default-glob-filter/4",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
*: {
	&opacity: 1
  style.stroke: red
}
(* -> *)[*]: {
	&opacity: 1
  style.stroke: red
}
a
b -> c
`, ``)
				assert.Equal(t, "red", g.Objects[0].Style.Stroke.Value)
				assert.Equal(t, "red", g.Edges[0].Style.Stroke.Value)
			},
		},
		{
			name: "merge-glob-values",
			run: func(t *testing.T) {
				assertCompile(t, `
"a"
*.style.stroke-width: 2
*.style.font-size: 14
a.width: 339
`, ``)
			},
		},
		{
			name: "mixed-edge-quoting",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
"a"."b"."c"."z1" -> "a"."b"."c"."z2"
`, ``)
				assert.Equal(t, 5, len(g.Objects))
			},
		},
		{
			name: "suspension-lazy",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a -> b
c
**: suspend
(** -> **)[*]: suspend
d
`, ``)
				assert.Equal(t, 1, len(g.Objects))
			},
		},
		{
			name: "suspension-quotes",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a -> b
c
**: suspend
(** -> **)[*]: suspend
d: "suspend"
d -> d: "suspend"
`, ``)
				assert.Equal(t, 1, len(g.Objects))
				assert.Equal(t, 1, len(g.Edges))
			},
		},
		{
			name: "unsuspend-edge-label",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a -> b: hello
c
**: suspend
(** -> **)[*]: suspend

(* -> *)[*]: unsuspend
`, ``)
				assert.Equal(t, 2, len(g.Objects))
				assert.Equal(t, 1, len(g.Edges))
				assert.Equal(t, "hello", g.Edges[0].Label.Value)
			},
		},
		{
			name: "glob-edge-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
x -> y: {class: foo}
a -> b


(** -> **)[*]: {
  &class: foo
  source-arrowhead: 1
  target-arrowhead: * {
    shape: diamond
  }
}
`, ``)
				assert.Equal(t, 2, len(g.Edges))
				assert.Equal(t, "(x -> y)[0]", g.Edges[0].AbsID())
				assert.Equal(t, "(a -> b)[0]", g.Edges[1].AbsID())
				assert.Equal(t, "1", g.Edges[0].SrcArrowhead.Label.Value)
				assert.Equal(t, (*d2graph.Attributes)(nil), g.Edges[1].SrcArrowhead)
				assert.Equal(t, "diamond", g.Edges[0].DstArrowhead.Shape.Value)
				assert.Equal(t, "*", g.Edges[0].DstArrowhead.Label.Value)
				assert.Equal(t, (*d2graph.Attributes)(nil), g.Edges[1].DstArrowhead)
			},
		},
		{
			name: "unsuspend-edge-filter",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a -> b
**: suspend
(** -> **)[*]: suspend
(* -> *)[*]: unsuspend {
  &dst: a
}
`, ``)
				assert.Equal(t, 0, len(g.Objects))
				assert.Equal(t, 0, len(g.Edges))
			},
		},
		{
			name: "unsuspend-edge-child",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a: {
  b -> c
}

**: suspend
(** -> **)[*]: suspend
(** -> **)[*]: unsuspend {
  &dst: a.c
}
`, ``)
				assert.Equal(t, 3, len(g.Objects))
				assert.Equal(t, 1, len(g.Edges))
			},
		},
		{
			name: "unsuspend-cross-container-edge-label",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a: {
  b
}
c: {
  d
}
a.b -> c.d: likes
**: suspend
(** -> **)[*]: suspend
(** -> **)[*]: unsuspend {
  &label: likes
}
`, ``)
				assert.Equal(t, 4, len(g.Objects))
				assert.Equal(t, 1, len(g.Edges))
			},
		},
		{
			name: "unsuspend-shape-label",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a: hello
*: suspend
*: unsuspend
`, ``)
				assert.Equal(t, 1, len(g.Objects))
				assert.Equal(t, "hello", g.Objects[0].Label.Value)
			},
		},
		{
			name: "suspend-shape",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a: hello
*: suspend
`, ``)
				assert.Equal(t, 0, len(g.Objects))
			},
		},
		{
			name: "edge-glob-ampersand-filter/1",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
  (* -> *)[*]: {
    &src: a
    style.stroke-dash: 3
  }
  (* -> *)[*]: {
    &dst: c
    style.stroke: blue
  }
  (* -> *)[*]: {
    &src: b
    &dst: c
    style.fill: red
  }
  a -> b
  b -> c
  a -> c
  `, ``)
				tassert.Equal(t, 3, len(g.Edges))

				tassert.Equal(t, "a", g.Edges[0].Src.ID)
				tassert.Equal(t, "b", g.Edges[0].Dst.ID)
				tassert.Equal(t, "3", g.Edges[0].Style.StrokeDash.Value)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[0].Style.Stroke)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[0].Style.Fill)

				tassert.Equal(t, "b", g.Edges[1].Src.ID)
				tassert.Equal(t, "c", g.Edges[1].Dst.ID)
				tassert.Equal(t, "blue", g.Edges[1].Style.Stroke.Value)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[1].Style.StrokeDash)
				tassert.Equal(t, "red", g.Edges[1].Style.Fill.Value)

				tassert.Equal(t, "a", g.Edges[2].Src.ID)
				tassert.Equal(t, "c", g.Edges[2].Dst.ID)
				tassert.Equal(t, "3", g.Edges[2].Style.StrokeDash.Value)
				tassert.Equal(t, "blue", g.Edges[2].Style.Stroke.Value)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[2].Style.Fill)
			},
		},
		{
			name: "edge-glob-ampersand-filter/2",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a: {
		shape: circle
		style: {
				fill: blue
				opacity: 0.8
		}
}
b: {
		shape: rectangle
		style: {
				fill: red
				opacity: 0.5
		}
}
c: {
		shape: diamond
		style.fill: green
		style.opacity: 0.8
}

(* -> *)[*]: {
		&src.style.fill: blue
		style.stroke-dash: 3
}
(* -> *)[*]: {
		&dst.style.opacity: 0.8
		style.stroke: cyan
}
(* -> *)[*]: {
		&src.shape: rectangle
		&dst.style.fill: green
		style.stroke-width: 5
}

a -> b
b -> c
a -> c
        `, ``)

				tassert.Equal(t, 3, len(g.Edges))

				tassert.Equal(t, "a", g.Edges[0].Src.ID)
				tassert.Equal(t, "b", g.Edges[0].Dst.ID)
				tassert.Equal(t, "3", g.Edges[0].Style.StrokeDash.Value)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[0].Style.Stroke)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[0].Style.StrokeWidth)

				tassert.Equal(t, "b", g.Edges[1].Src.ID)
				tassert.Equal(t, "c", g.Edges[1].Dst.ID)
				tassert.Equal(t, "cyan", g.Edges[1].Style.Stroke.Value)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[1].Style.StrokeDash)
				tassert.Equal(t, "5", g.Edges[1].Style.StrokeWidth.Value)

				tassert.Equal(t, "a", g.Edges[2].Src.ID)
				tassert.Equal(t, "c", g.Edges[2].Dst.ID)
				tassert.Equal(t, "3", g.Edges[2].Style.StrokeDash.Value)
				tassert.Equal(t, "cyan", g.Edges[2].Style.Stroke.Value)
				tassert.Equal(t, (*d2graph.Scalar)(nil), g.Edges[2].Style.StrokeWidth)
			},
		},
		{
			name: "md-shape",
			run: func(t *testing.T) {
				g, _ := assertCompile(t, `
a.shape: circle
a: |md #hi |

b.shape: circle
b.label: |md #hi |

c: |md #hi |
c.shape: circle

d.label: |md #hi |
d.shape: circle

e: {
  shape: circle
  label: |md #hi |
}
        `, ``)
				tassert.Equal(t, 5, len(g.Objects))
				for _, obj := range g.Objects {
					tassert.Equal(t, "circle", obj.Shape.Value, "Object "+obj.ID+" should have circle shape")
					tassert.Equal(t, "markdown", obj.Language, "Object "+obj.ID+" should have md language")
				}
			},
		},
	}

	for _, tc := range tca {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.skip {
				t.SkipNow()
			}
			tc.run(t)
		})
	}
}

func assertCompile(t *testing.T, text string, expErr string) (*d2graph.Graph, *d2target.Config) {
	d2Path := fmt.Sprintf("d2/testdata/d2compiler/%v.d2", t.Name())
	g, config, err := d2compiler.Compile(d2Path, strings.NewReader(text), nil)
	if expErr != "" {
		assert.Error(t, err)
		assert.ErrorString(t, err, expErr)
	} else {
		assert.Success(t, err)
	}

	got := struct {
		Graph *d2graph.Graph `json:"graph"`
		Err   error          `json:"err"`
	}{
		Graph: g,
		Err:   err,
	}

	err = diff.TestdataJSON(filepath.Join("..", "testdata", "d2compiler", t.Name()), got)
	assert.Success(t, err)
	return g, config
}
