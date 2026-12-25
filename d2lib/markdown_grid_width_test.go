package d2lib

import "testing"

func TestMarkdownGridWidth(t *testing.T) {
	const md = "|md A long paragraph of text that wraps to the space left by the other cells in this grid. |"
	for _, tc := range []struct {
		name, layout, cells string
		width               int
	}{
		{"column overflow", "rows: 1; columns: 2; flow: column", "a: " + md + "; b: " + md + "; note: " + md, 120},
		{"wide sibling", "columns: 2", "note: " + md + "; b: \"\" {width: 280}", 90},
		{"narrow sibling", "columns: 2", "b: \"\" {width: 60}; note: " + md + " {width: 300}", 300},
		{"same column twice", "columns: 2", "a: \"\" {width: 90}; note: " + md + "; b: \"\" {width: 120}", 250},
		{"equal columns", "columns: 2; widths: equal", "note: " + md + "; b: \"\" {width: 60}", 185},
		{"proportional columns", "widths: 3 2", "note: " + md + "; b: \"\" {width: 60}", 222},
		{"fit with proportions", "widths: fit 1 2", "a: \"\" {width: 90}; b: " + md + "; note: " + md, 180},
		{"spanning cell", "map: | a note note |", "a: \"\" {width: 90}; note: " + md, 280},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := compileSizedGrid(t, `p: "" {width: 400; layout: grid {gap: 10; `+tc.layout+"}; "+tc.cells+"}")
			p, note := shapeByID(t, d, "p"), shapeByID(t, d, "p.note")
			if p.Width != 400 || note.LabelWidth != tc.width {
				t.Fatalf("frame width %d, label width %d, want 400 and %d", p.Width, note.LabelWidth, tc.width)
			}
		})
	}
}
