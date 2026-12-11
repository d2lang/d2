package d2compiler_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
)

func TestRetiredLayoutConfig(t *testing.T) {
	for _, setting := range []string{"layout-engine: DaGrE", "data.dagre-nodesep: 50", "data: {dagre-edgesep: 20}"} {
		report, err := d2compiler.Validate("retired.d2", strings.NewReader("vars.d2-config: {\n"+setting+"\n}"), nil)
		if err != nil || report.Valid || len(report.Diagnostics) != 1 {
			t.Fatalf("%s: report=%+v err=%v", setting, report, err)
		}
		d := report.Diagnostics[0]
		if d.Line != 2 || !strings.Contains(d.Message, "has been removed") || !strings.Contains(d.Message, "tala") || !strings.Contains(d.Message, "elk") {
			t.Errorf("%s: unexpected diagnostic: %+v", setting, d)
		}
	}

	// Substituted layout-engine values should report the diagnostic on the
	// layout-engine assignment line rather than the variable definition.
	subSrc := "vars: {\n  eng: dagre\n  d2-config.layout-engine: ${eng}\n}\n"
	report, err := d2compiler.Validate("retired-sub.d2", strings.NewReader(subSrc), nil)
	if err != nil || report.Valid || len(report.Diagnostics) != 1 {
		t.Fatalf("substituted layout-engine: report=%+v err=%v", report, err)
	}
	if d := report.Diagnostics[0]; d.Line != 3 || !strings.Contains(d.Message, "has been removed") {
		t.Fatalf("substituted layout-engine diagnostic = %+v, want line 3 removed-dagre error", d)
	}
}
