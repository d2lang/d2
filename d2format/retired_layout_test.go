package d2format_test

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/util-go/assert"
)

func TestFormatReplacesRetiredDagreLayout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		in             string
		want           string
		compiles       bool
		wantRootEngine string
	}{
		{
			name:           "nested map",
			in:             "vars: {\n  d2-config: {\n    layout-engine: dagre\n  }\n}\na -> b\n",
			want:           "vars: {\n  d2-config: {\n    layout-engine: tala\n  }\n}\na -> b\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "dotted path",
			in:             "vars.d2-config.layout-engine: dagre\na -> b\n",
			want:           "vars.d2-config.layout-engine: tala\na -> b\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "mixed dotted and case variants",
			in:             "VaRs.D2-Config: {\n  layout-engine: DaGrE # comment\n}\n",
			want:           "vars.D2-Config: {\n  layout-engine: tala # comment\n}\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "vars map with dotted config key",
			in:             "vars: {\n  d2-config.layout-engine: DAGRE\n}\n",
			want:           "vars: {\n  d2-config.layout-engine: tala\n}\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "quoted and block values preserve style",
			in:             "vars.d2-config.layout-engine: \"dagre\"\nlayers.a.vars.d2-config.layout-engine: 'DAGRE'\nsteps.b.vars.d2-config.layout-engine: | dagre |\nsteps.c.vars.d2-config.layout-engine: |\n  DAGRE\n|\n",
			want:           "vars.d2-config.layout-engine: \"tala\"\nlayers.a.vars.d2-config.layout-engine: 'tala'\nsteps.b.vars.d2-config.layout-engine: | tala |\nsteps.c.vars.d2-config.layout-engine: |\n  tala\n|\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "quoted config keys",
			in:             "vars.\"d2-config\".\"layout-engine\": dagre\n",
			want:           "vars.\"d2-config\".\"layout-engine\": tala\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:     "nested board scopes",
			in:       "layers: {\n  sub: {\n    scenarios: {\n      alt: {\n        vars: {\n          d2-config: {\n            layout-engine: dagre\n          }\n        }\n      }\n    }\n  }\n}\n",
			want:     "layers: {\n  sub: {\n    scenarios: {\n      alt: {\n        vars: {\n          d2-config: {\n            layout-engine: tala\n          }\n        }\n      }\n    }\n  }\n}\n",
			compiles: true,
		},
		{
			name:           "retired elk layout",
			in:             "vars.d2-config.layout-engine: ELK\n",
			want:           "vars.d2-config.layout-engine: tala\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "ELK migration preserves labels, variables and data",
			in:             "elk: ELK\nvars.engine: elk\nvars.d2-config.layout-engine: \"ElK\"\nvars.d2-config.data.elk-algorithm: radial\nlayers.stage.vars.d2-config.layout-engine: 'elk'\n",
			want:           "elk: ELK\nvars.engine: elk\nvars.d2-config.layout-engine: \"tala\"\nvars.d2-config.data.elk-algorithm: radial\nlayers.stage.vars.d2-config.layout-engine: 'tala'\n",
			compiles:       true,
			wantRootEngine: "tala",
		},
		{
			name:           "other layout engines unchanged",
			in:             "vars.d2-config.layout-engine: custom\n",
			want:           "vars.d2-config.layout-engine: custom\n",
			compiles:       true,
			wantRootEngine: "custom",
		},
		{
			name: "substitution untouched",
			in:   "vars: {\n  eng: dagre\n  d2-config.layout-engine: ${eng}\n}\n",
			want: "vars: {\n  eng: dagre\n  d2-config.layout-engine: ${eng}\n}\n",
		},
		{
			name: "non-config dagre strings untouched",
			in: strings.Join([]string{
				`dagre -> tala`,
				`a: dagre`,
				`vars: {`,
				`  other: dagre`,
				`  d2-config: {`,
				`    title: dagre`,
				`    data: {`,
				`      layout-engine: dagre`,
				`    }`,
				`  }`,
				`}`,
				`"vars".d2-config.layout-engine: dagre`,
				`box: {`,
				`  vars: {`,
				`    d2-config: {`,
				`      layout-engine: dagre`,
				`    }`,
				`  }`,
				`}`,
				`service.layers.sub.vars.d2-config.layout-engine: dagre`,
				`classes.c.vars.d2-config.layout-engine: dagre`,
				``,
			}, "\n"),
			want: strings.Join([]string{
				`dagre -> tala`,
				`a: dagre`,
				`vars: {`,
				`  other: dagre`,
				`  d2-config: {`,
				`    title: dagre`,
				`    data: {`,
				`      layout-engine: dagre`,
				`    }`,
				`  }`,
				`}`,
				`"vars".d2-config.layout-engine: dagre`,
				`box: {`,
				`  vars: {`,
				`    d2-config: {`,
				`      layout-engine: dagre`,
				`    }`,
				`  }`,
				`}`,
				`service.layers.sub.vars.d2-config.layout-engine: dagre`,
				`classes.c.vars.d2-config.layout-engine: dagre`,
				``,
			}, "\n"),
		},
		{
			name: "filter and map values untouched",
			in:   "vars.d2-config: {\n  &layout-engine: dagre\n}\nvars.d2-config.layout-engine: {\n  nested: dagre\n}\n",
			want: "vars.d2-config: {\n  &layout-engine: dagre\n}\nvars.d2-config.layout-engine: {\n  nested: dagre\n}\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ast, err := d2parser.Parse("test.d2", strings.NewReader(tc.in), nil)
			assert.Success(t, err)

			got := d2format.Format(ast)
			assert.String(t, tc.want, got)

			// Verify formatting is idempotent.
			reparsed, err := d2parser.Parse("test.d2", strings.NewReader(got), nil)
			assert.Success(t, err)
			assert.String(t, got, d2format.Format(reparsed))

			if tc.compiles {
				_, config, err := d2compiler.Compile("test.d2", strings.NewReader(got), nil)
				assert.Success(t, err)
				if tc.wantRootEngine != "" {
					if config == nil || config.LayoutEngine == nil || *config.LayoutEngine != tc.wantRootEngine {
						t.Fatalf("compiled root LayoutEngine = %+v, want %q", config, tc.wantRootEngine)
					}
				}
			}
		})
	}
}

func TestFormatDoesNotMutateRetiredLayoutAST(t *testing.T) {
	t.Parallel()
	ast, err := d2parser.Parse("test.d2", strings.NewReader("vars.d2-config.layout-engine: dagre\n"), nil)
	assert.Success(t, err)
	assert.String(t, "vars.d2-config.layout-engine: tala\n", d2format.Format(ast))
	gotVal := ast.Nodes[0].MapKey.Value.Unbox().(interface{ ScalarString() string }).ScalarString()
	assert.String(t, "dagre", gotVal)
}

func TestFormatMarkdownReplacesRetiredDagreLayout(t *testing.T) {
	t.Parallel()
	const in = "```d2\nvars.d2-config.layout-engine: dagre\na -> b\n```\n\n```txt\nvars.d2-config.layout-engine: dagre\n```\n"
	const want = "```d2\nvars.d2-config.layout-engine: tala\na -> b\n```\n\n```txt\nvars.d2-config.layout-engine: dagre\n```\n"
	got, err := d2format.FormatMarkdown(context.Background(), "README.md", []byte(in))
	assert.Success(t, err)
	assert.String(t, want, string(got))
}
