package d2lib

import "testing"

func TestGridCaptionLanes(t *testing.T) {
	for name, source := range map[string]string{
		"publish": `layout: grid {columns: 2; gap: 12}
DB; Bus
Shipping; Search
DB <-> Bus: publish
Search -> Bus
Bus -> Bus: retry
Shipping -> Bus`,
		"rows": `layout: grid {columns: 2; gap: 0}
Cart; API
Tax; Invoices
Tax -> API
Cart <-> API: call
Invoices -> Cart
Tax -> Invoices: request`,
		"columns": `layout: grid {columns: 2; gap: 0}
Cache; DB
Bus; Invoices
Logs; Orders
Logs -> DB
Orders -> DB
Cache -> Orders: request`,
		"map": `Region: {
  height: 586
  layout: grid {gap: 8; map: |
    DB DB Logs
    Orders Billing Logs
    API API Logs
    Web Mobile _
  |}
  DB -> Orders: requests
  Web -> Orders: send events
  Mobile -> Orders
}`,
		"panel": `Region: {
  width: 890
  layout: grid {rows: 2; flow: column; gap: 8}
  Auth; Users; Store; Cart
  Cache; Catalog; DB; Shipping
  Cart -> DB
  Users -> DB
  Catalog -> DB: write
  Cache -> Shipping
  Cache <-> Catalog: update
}`,
		"reply beside a rounded port": `layout: grid {gap: 10; rows: 3}
A
B -> C: load shipping address
B -> C
C -> A: ack
C <-> C: ok`,
		"fixed": `layout: grid {widths: equal; columns: 3; gap: 60}
Auth; Cart; Tax
Bus; Invoices; Payments
Cart -> Bus
Bus -> Bus: retry
Bus -> Auth: validate
Tax -> Bus: publish`,
	} {
		t.Run(name, func(t *testing.T) {
			d, g := compileSizedGrid(t, source)
			checkGridRoutes(t, g)
			checkTurnClearance(t, d, g)
			checkGridCaptionWires(t, d)
			if name == "fixed" {
				w := shapeByID(t, d, "Auth").Width
				for _, s := range d.Shapes {
					if s.Width != w {
						t.Fatalf("equal columns changed width at %s, got %d, want %d", s.ID, s.Width, w)
					}
				}
			}
		})
	}
}

func TestGridCaptionOnBusyRoot(t *testing.T) {
	d, g := compileSizedGrid(t, `layout: grid {columns: 3; gap: 0}
Batch; Store; Logs; Outbox; Edge; Replica; Service; Stock; Cart
Stock -> Stock: retry later
Replica -> Outbox
Stock -> Replica: "apply credit\nstatus"
Service <-> Stock: "notify\narchive"
Edge <- Stock: "apply credit\nship item"
Edge <- Stock: "schedule delivery\nlookup"
Batch <-> Stock: "事前承認\nsync"`)
	checkGridRoutes(t, g)
	checkTurnClearance(t, d, g)
}
