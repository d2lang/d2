package d2lib

import (
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestGridArrowsAtCorners(t *testing.T) {
	// Exercise both a short list of obstacles and the block index
	// used when the same corner appears in a much wider grid.
	var wide strings.Builder
	wide.WriteString("layout: grid {gap: 10; map: |\n")
	for j, row := range []string{"Metrics Cart Cart", "Client _ Console", "Queue Gateway Region"} {
		wide.WriteString(row)
		for i := range 44 {
			fmt.Fprintf(&wide, " Tile%d", 3*i+j)
		}
		wide.WriteByte('\n')
	}
	wide.WriteString("|}\nQueue -> Cart\nQueue <-> Cart\nMetrics -> Cart")
	for name, source := range map[string]string{
		"indexed": wide.String(),
		"narrow column": `West: {
  width: 600
  layout: grid {columns: 2; gap: 1}
  Search; Jobs
  Metrics; Replica
  Orders; Region
  Orders -> Metrics
  Metrics -> Orders: lookup
  Region <- Metrics
  Region <-> Metrics
}`,
		"flush": `layout: grid {columns: 4; gap: 0}
Catalog; Queue; Region; Index
Users; Jobs; Auth; API
Queue -> Jobs
Jobs -> Queue: "verify address\nsync"
Region <-> Jobs: "return order status\nrecord event"
Region <-> Jobs`,
		"stretch": `West: {
  width: 758
  layout: grid {gap: 7; map: |
    Outbox  Batch Gateway
    Outbox  _     Search
    Replica _     Cache
  |}
  Search -> Outbox
  Outbox -> Search
  Cache <- Outbox
}`,
		"hole": `West: {
  width: 878
  layout: grid {gap: 10; map: |
    Client Cache   Cache
    API    _       Search
    Outbox Console Users
  |}
  Cache <-> Outbox
}`,
		"balance": `layout: grid {gap: 10; map: |
  Metrics Cart    Cart
  Client  _       Console
  Queue   Gateway Region
|}
Queue -> Cart
Queue <-> Cart
Metrics -> Cart`,
		"paired": `layout: grid {columns: 2; gap: 12}
Active: {
  layout: grid {columns: 2; gap: 1}
  Stock; Web
  Batch; Region
  Batch -> Stock
  Stock -> Batch
  Stock -> Stock
  Region <-> Stock
  Region <-> Stock
  Stock -> Batch: "record event\nrecord event"
}
Standby: {height: 804}`,
	} {
		t.Run(name, func(t *testing.T) {
			d, g := compileSizedGrid(t, source)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			checkGridCaptionWires(t, d)
			for _, c := range d.Connections {
				check := func(head d2target.Arrowhead, id string, a, b *geo.Point) {
					t.Helper()
					lo, hi, ok := head.MarkerBounds(a, b, c.StrokeWidth, shapeByID(t, d, id).StrokeWidth)
					if !ok {
						return
					}
					marker := geo.NewBox(&lo, hi.X-lo.X, hi.Y-lo.Y)
					for _, o := range g.Objects {
						if !o.IsContainer() && o.AbsID() != id && marker.Overlaps(*o.Box) {
							t.Errorf("%s marker at %s overlaps %s", c.ID, id, o.AbsID())
						}
					}
				}
				last := len(c.Route) - 1
				check(c.SrcArrow, c.Src, c.Route[1], c.Route[0])
				check(c.DstArrow, c.Dst, c.Route[last-1], c.Route[last])
			}
		})
	}
}

func TestGridCaptionOnBypass(t *testing.T) {
	d, g := compileSizedGrid(t, `West: {
  width: 918
  layout: grid {gap: 6; map: |
    Edge    Console Console Console  Store
    Index   Batch   Users   Gateway  Store
    Client  Stock   Metrics Orders   Store
    Region  Queue   Cache   Shipping Store
    Billing Web     Web     Web      Store
  |}
  Cache <- Users: "pack and dispatch\narchive"
  Metrics -> Edge
}`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
	checkGridCaptionWires(t, d)
}
