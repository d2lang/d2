package d2lib

import (
	"fmt"
	"testing"
)

// A heading can be the widest item in the parent. Crossing that minimum
// by one pixel must not suddenly redistribute the entire heading width.
func TestGridHeadingSetsMinimum(t *testing.T) {
	for _, policy := range []string{"auto", "equal", "2 1", "fit 1", "fit"} {
		t.Run(policy, func(t *testing.T) {
			source := fmt.Sprintf(`layout: grid {columns: 1}
p: Primary and standby availability zones {
 layout: grid {columns: 2; widths: %s; padding: 12; gap: 8}
 API; DB
 API -> DB
}
Queue`, policy)
			d, _ := compileSizedGrid(t, source)
			minWidth := shapeByID(t, d, "p").Width
			var first int
			for _, extra := range []string{"", "p.width: 1", fmt.Sprintf("Queue.width: %d", minWidth), fmt.Sprintf("Queue.width: %d", minWidth+1)} {
				d, g := compileSizedGrid(t, source+"\n"+extra)
				p, a, b := shapeByID(t, d, "p"), shapeByID(t, d, "p.API"), shapeByID(t, d, "p.DB")
				left, right := a.Pos.X-p.Pos.X, p.Pos.X+p.Width-b.Pos.X-b.Width
				gap := b.Pos.X - a.Pos.X - a.Width
				if first == 0 {
					first = a.Width + b.Width
				}
				sum := a.Width + b.Width
				if sum < first || sum > first+1 || gap < 8 || (policy != "fit" && (left != 12 || right != 12)) || (policy == "fit" && (left <= 12 || sum != first)) {
					t.Fatalf("%s: frame %d, cells %d+%d, gap %d, insets %d/%d", extra, p.Width, a.Width, b.Width, gap, left, right)
				}
				checkGridRoutes(t, g)
			}
		})
	}
}

func TestGridShareTracksWithLocalLink(t *testing.T) {
	for _, tc := range []struct {
		layout, panel, label string
		rows                 bool
	}{
		{"rows: 1", "columns: 1", `Gateway\nWAF\nTLS\nRate limiting`, true},
		{"columns: 1", "rows: 1", "Gateway and rate limiting", false},
	} {
		for _, link := range []string{"East.App -> East.Store", "East.Store -> East.App", "West.App -> West.Store"} {
			src := fmt.Sprintf(`layout: grid {%s; gap: 80}
*.layout: grid {%s}
East: {Edge: %s; App: Orders; Store: SQL}
West: {Edge: Ingress; App: Orders; Store: SQL}
East.Edge -> West.Edge
East.App -> West.App
East.Store -> West.Store
%s`, tc.layout, tc.panel, tc.label, link)
			d, g := compileSizedGrid(t, src)
			for _, name := range []string{"Edge", "App", "Store"} {
				a, b := shapeByID(t, d, "East."+name), shapeByID(t, d, "West."+name)
				if tc.rows && (a.Pos.Y != b.Pos.Y || a.Height != b.Height) || !tc.rows && (a.Pos.X != b.Pos.X || a.Width != b.Width) {
					t.Errorf("%s %s %s: got %v %dx%d vs %v %dx%d", tc.panel, link, name, a.Pos, a.Width, a.Height, b.Pos, b.Width, b.Height)
				}
			}
			checkGridRoutes(t, g)
		}
	}
}
