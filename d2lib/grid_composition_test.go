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

func TestGridCrossPanelClearance(t *testing.T) {
	const text = "record settled transaction"
	for _, tc := range []struct {
		name, opts, link string
		vertical         bool
	}{
		{"three columns", "columns: 3", "Orders.Events -> Billing.Ledger", false},
		{"three rows", "rows: 3", "Billing.Ledger -> Orders.Events", true},
		{"span", "map: |\nOrders Billing Spare\nOrders Invoice Spare\n|", "Orders.Events -> Billing.Ledger", false},
		{"nested to panel", "columns: 3", "Orders.Events -> Billing", false},
		{"panel to nested", "columns: 3", "Orders -> Billing.Ledger", false},
		{"reverse", "columns: 3", "Billing.Ledger -> Orders.Events", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`layout: grid {gap: 12; %s}
Orders: {layout: grid; Events}
Billing: {layout: grid; Ledger}
Spare
%s: %s`, tc.opts, tc.link, text)
			d, g := compileSizedGrid(t, src)
			a, b, c := shapeByID(t, d, "Orders"), shapeByID(t, d, "Billing"), shapeByID(t, d, "Spare")
			edge := d.Connections[0]
			pt := edge.GetLabelTopLeft()
			x, y, w, h := edge.LabelFillBounds(pt.X, pt.Y)
			gap := c.Pos.X - b.Pos.X - b.Width
			if tc.vertical {
				gap = c.Pos.Y - b.Pos.Y - b.Height
				if y < float64(a.Pos.Y+a.Height) || y+h > float64(b.Pos.Y) {
					t.Errorf("caption Y [%v,%v] outside [%d,%d]", y, y+h, a.Pos.Y+a.Height, b.Pos.Y)
				}
			} else if x < float64(a.Pos.X+a.Width) || x+w > float64(b.Pos.X) {
				t.Errorf("caption X [%v,%v] outside [%d,%d]", x, x+w, a.Pos.X+a.Width, b.Pos.X)
			}
			if gap != 12 {
				t.Errorf("unrelated gap changed to %d", gap)
			}
			checkGridRoutes(t, g)
		})
	}
}
