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
		{"recursive", "**.api.style.fill: red; prod.host.api; dev.db; api", "prod{host{api{style{fill:red}}}} dev{db} api"},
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
