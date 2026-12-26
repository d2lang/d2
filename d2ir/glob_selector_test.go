package d2ir_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
)

func TestGlobObjectPaths(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		source string
		want   string
	}{
		{"existing", "prod.api; dev.db; bare; *.api.style.fill: red", "prod{api{style{fill:red}}} dev{db} bare"},
		{"later", "*.api.style.fill: red; prod.api; dev.db; bare", "prod{api{style{fill:red}}} dev{db} bare"},
		{"missing prefix", "missing.*.api.style.fill: red; dev.db", "dev{db}"},
		{"several wildcards", "*.pool.*.api.style.fill: red; prod.pool.a.api; dev.pool.b.db; bare", "prod{pool{a{api{style{fill:red}}}}} dev{pool{b{db}}} bare"},
		{"recursive", "**.api.style.fill: red; prod.host.api; dev.db; api", "prod{host{api{style{fill:red}}}} dev{db} api{style{fill:red}}"},
		{"recursive pattern", "Question1; box.question2; other; **.Question*.class: question", "Question1{class:question} box{question2{class:question}} other"},
		{"recursive pattern first", "**.Question*.class: question; Question1; box.question2; other", "Question1{class:question} box{question2{class:question}} other"},
		{"recursive scope", "box.**.api.style.fill: red; box.api; box.inner.api; api", "box{api{style{fill:red}} inner{api{style{fill:red}}}} api"},
		{"recursive below root", "*.**.api.style.fill: red; api; box.api; box.inner.api", "api box{api{style{fill:red}} inner{api{style{fill:red}}}}"},
		{"adjacent recursive globs", "api; box.api; **.**.api -> hub", "api box{api} hub (api -> hub)[0] (box.api -> hub)[0]"},
		{"match inside a match", "a.b.c.d; **.*.*: {class: hit}", "a{b{c{d{class:hit} class:hit} class:hit}}"},
		{"match inside a match first", "**.b.*: {class: hit}; a.b.b.b", "a{b{b{b{class:hit} class:hit}}}"},
		{"recursive quoted keyword", `**."shape".style.fill: red; "shape"; box."shape"; x.shape: oval`, "shape{style{fill:red}} box{shape{style{fill:red}}} x{shape:oval}"},
		{"recursive property", "a; box.b; **.style.fill: red", "a{style{fill:red}} box{b{style{fill:red}} style{fill:red}}"},
		{"recursive endpoints", "**.Q* -> hub; Q1; box.Q2", "hub Q1 box{Q2} (Q1 -> hub)[0] (box.Q2 -> hub)[0]"},
		{"recursive edge selection", "Q1 -> answer; box.Q2 -> answer; (**.Q* -> answer)[*].style.stroke: red", "Q1 answer box{Q2} (Q1 -> answer)[0]{style{stroke:red}} (box.Q2 -> answer)[0]{style{stroke:red}}"},
		{"literal keyword", `*."shape".style.fill: red; prod."shape"; dev`, "prod{shape{style{fill:red}}} dev"},
		{"explicit creation", "*: {api.style.fill: red}; prod; dev", "prod{api{style{fill:red}}} dev{api{style{fill:red}}}"},
		{"explicit child of match", "*.api: {child}; prod.api; dev", "prod{api{child}} dev"},
		{"edge endpoints", "*.api -> *.db; a.api; b.db; c.db", "a{api} b{db} c{db} (a.api -> b.db)[0] (a.api -> c.db)[0]"},
		{"literal endpoint", "prod.api; dev.db; *.api -> hub", "prod{api} dev{db} hub (prod.api -> hub)[0]"},
		{"common prefix", "prod.*.api -> prod.*.db; dev", "dev"},
		{"mixed prefix", "prod.*.api -> prod.hub; dev", "prod{hub} dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ast, err := d2parser.Parse("index.d2", strings.NewReader(tc.source), nil)
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := d2ir.Compile(ast, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := shape(m); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestGlobMissPreservesBareFields(t *testing.T) {
	ast, err := d2parser.Parse("index.d2", strings.NewReader(`
prod
prod.*.api.style.fill: red
layers: {first}
layers.*.api.style.fill: red
scenarios: {second}
scenarios.*.api.style.fill: red
scenarios.*.*.api.style.fill: red`), nil)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := d2ir.Compile(ast, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"prod", "layers.first", "scenarios.second"} {
		var keys []d2ast.String
		for _, part := range strings.Split(path, ".") {
			keys = append(keys, d2ast.FlatUnquotedString(part))
		}
		f := m.GetField(keys...)
		if f == nil || f.Map() != nil || len(f.References) != 1 {
			t.Errorf("unmatched selector changed %q", path)
		}
	}
}

func TestRecursiveGlobRejectsMisplacedParent(t *testing.T) {
	t.Parallel()
	ast, err := d2parser.Parse("index.d2", strings.NewReader("x.a; **._.a.style.fill: red"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = d2ir.Compile(ast, nil)
	if err == nil || !strings.Contains(err.Error(), `parent "_" can only be used in the beginning of paths`) {
		t.Fatalf("unexpected error for misplaced parent: %v", err)
	}
}
