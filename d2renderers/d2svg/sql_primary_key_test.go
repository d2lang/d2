package d2svg_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
)

func TestRenderCompositePrimaryKey(t *testing.T) {
	t.Parallel()
	d := sqlConstraintEscapingDiagram("")
	s := &d.Shapes[0]
	s.Height = 120
	s.PrimaryKey = []int{0, 1}
	s.PrimaryKeyLabelWidth = 20
	s.Columns = []d2target.SQLColumn{
		{Name: d2target.Text{Label: "tenant_id", LabelWidth: 65}, Type: d2target.Text{Label: "uuid", LabelWidth: 32}},
		{Name: d2target.Text{Label: "project_id", LabelWidth: 65}, Type: d2target.Text{Label: "uuid", LabelWidth: 32}},
		{Name: d2target.Text{Label: "title", LabelWidth: 27}, Type: d2target.Text{Label: "text", LabelWidth: 26}},
	}
	for _, sketch := range []bool{false, true} {
		out, err := d2svg.Render(d, &d2svg.RenderOpts{Sketch: &sketch})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(out), ">PK</text>"); got != 1 {
			t.Fatalf("sketch %t: rendered %d PK labels, want 1", sketch, got)
		}
		if !sketch && !strings.Contains(string(out), `x2="380" y1="60" y2="60"`) {
			t.Fatal("separator between members should stop 40 diagram units short of the outer border")
		}
	}
	s.PrimaryKey = []int{2, 0}
	s.Columns[0].Constraint = []string{"foreign-key"}
	out, err := d2svg.Render(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{">PK·1</text>", ">PK·2, FK</text>"} {
		if !strings.Contains(string(out), label) {
			t.Fatalf("separated key did not render %q", label)
		}
	}
}
