package d2ascii_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2renderers/d2ascii"
	"github.com/d2lang/d2/d2target"
)

func TestTallLabelCanvas(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		lines      int
		text       string
	}{
		{"code block", d2target.ShapeCode, 20, "func step(ctx context.Context) error { return run(ctx) } // "},
		{"long code block", d2target.ShapeCode, 1000, "func step(ctx context.Context) error { return run(ctx) } // "},
		// The label starts in the middle of a box that is too short for it.
		{"overflowing label", d2target.ShapeRectangle, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lines []string
			for i := range tc.lines {
				lines = append(lines, fmt.Sprintf("%s%03d", tc.text, i))
			}
			s := *d2target.BaseShape()
			s.ID, s.Type, s.Width, s.Height = "handler", tc.kind, 500, 60
			s.Label, s.LabelPosition = strings.Join(lines, "\n"), "INSIDE_MIDDLE_CENTER"
			d := d2target.NewDiagram()
			d.Shapes = []d2target.Shape{s}
			out, err := d2ascii.Render(t.Context(), d, &d2ascii.RenderOpts{MaxCells: 1 << 20})
			if err != nil {
				t.Fatal(err)
			}
			if tc.kind == d2target.ShapeRectangle && !strings.Contains(string(out), lines[len(lines)-1]) {
				t.Error("lost the end of the label")
			}
		})
	}
}
