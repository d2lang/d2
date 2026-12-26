package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
)

func TestRetiredLayoutConfig(t *testing.T) {
	for _, tc := range []struct{ setting, engine string }{
		{"layout-engine: DaGrE", "dagre"},
		{"layout-engine: ElK", "elk"},
		{"data.dagre-nodesep: 50", "dagre"},
		{"data: {dagre-edgesep: 20}", "dagre"},
	} {
		setting := tc.setting
		report, err := d2compiler.Validate("retired.d2", strings.NewReader("vars.d2-config: {\n"+setting+"\n}"), nil)
		if err != nil || report.Valid || len(report.Diagnostics) != 1 {
			t.Fatalf("%s: report=%+v err=%v", setting, report, err)
		}
		d := report.Diagnostics[0]
		if d.Line != 2 || !strings.Contains(d.Message, tc.engine+" is deprecated, use tala instead") {
			t.Errorf("%s: unexpected diagnostic: %+v", setting, d)
		}
	}

	// Substituted layout-engine values should report the diagnostic on the
	// layout-engine assignment line rather than the variable definition.
	for _, engine := range []string{"dagre", "elk"} {
		subSrc := "vars: {\n  eng: " + engine + "\n  d2-config.layout-engine: ${eng}\n}\n"
		report, err := d2compiler.Validate("retired-sub.d2", strings.NewReader(subSrc), nil)
		if err != nil || report.Valid || len(report.Diagnostics) != 1 {
			t.Fatalf("substituted layout-engine: report=%+v err=%v", report, err)
		}
		if d := report.Diagnostics[0]; d.Line != 3 || !strings.Contains(d.Message, engine+" is deprecated, use tala instead") {
			t.Fatalf("substituted layout-engine diagnostic = %+v, want line 3 retired layout error", d)
		}
	}
}

func TestRetiredELKOptions(t *testing.T) {
	const src = "vars.d2-config.data: {\n  elk-algorithm: radial\n  elk-nodeNode: 80\n  elk-custom: keep\n  extra: {elk-padding: value}\n}\na -> b\n"
	report, err := d2compiler.Validate("options.d2", strings.NewReader(src), nil)
	if err != nil || !report.Valid || len(report.Diagnostics) != 2 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	for i, name := range []string{"elk-algorithm", "elk-nodeNode"} {
		d := report.Diagnostics[i]
		if d.Severity != "warning" || d.Code != "deprecated-config-key" || d.Line != i+2 || d.Column != 3 || !strings.Contains(d.Message, name) {
			t.Errorf("unexpected warning for %s: %+v", name, d)
		}
	}
	// Custom resolvers still have access to the original data.
	_, config, err := d2compiler.Compile("options.d2", strings.NewReader(src), nil)
	if err != nil || config.Data["elk-algorithm"] != "radial" || config.Data["elk-custom"] != "keep" {
		t.Fatalf("config=%+v err=%v", config, err)
	}
}
