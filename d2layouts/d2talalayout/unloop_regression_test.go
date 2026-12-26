package d2talalayout_test

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func hasOrthogonalSelfCrossing(pts []*geo.Point) bool {
	for i := 0; i < len(pts)-3; i++ {
		a, b := pts[i], pts[i+1]
		if *a == *b {
			continue
		}
		for j := i + 2; j < len(pts)-1; j++ {
			c, d := pts[j], pts[j+1]
			if *c == *d {
				continue
			}
			var ix *geo.Point
			if a.Y == b.Y && c.X == d.X {
				minX, maxX := min(a.X, b.X), max(a.X, b.X)
				minY, maxY := min(c.Y, d.Y), max(c.Y, d.Y)
				if c.X >= minX && c.X <= maxX && a.Y >= minY && a.Y <= maxY {
					ix = geo.NewPoint(c.X, a.Y)
				}
			} else if a.X == b.X && c.Y == d.Y {
				minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
				minX, maxX := min(c.X, d.X), max(c.X, d.X)
				if a.X >= minX && a.X <= maxX && c.Y >= minY && c.Y <= maxY {
					ix = geo.NewPoint(a.X, c.Y)
				}
			}
			if ix != nil {
				return true
			}
		}
	}
	return false
}

// TestGridRouteEdgesNoSelfCrossingLoop verifies that standalone RouteEdges
// (invoked for grid diagrams) unloops self-crossing orthogonal detours such as
// the cloverleaf loop previously produced on cross_graph_routing's col4.
func TestGridRouteEdgesNoSelfCrossingLoop(t *testing.T) {
	t.Parallel()

	script := `
layout: grid {columns: 1; vertical-gap: 80; horizontal-gap: 50}
UI: "Interaction Layer" {
  layout: grid {rows: 2; columns: 6; horizontal-gap: 15; vertical-gap: 20}
  blank: "" { height: 75 }
  awrusa
  ohs
  OHS Intranet
  Live chat
  blank2: "" { height: 75 }
  PDP
  PLP
  Lead Form
  Check-out
  eMail
  My Account
}
API: "API Layer" {
  layout: grid {rows: 1; vertical-gap: 20; horizontal-gap: 15}
  Customer
  Enrollments
  Products
  Claims
  Tax
  Leads
  Data
  Others 5+
}
services: "OHS Services" {
  layout: grid {rows: 2; columns: 6; vertical-gap: 18; horizontal-gap: 15}
  Store Front
  My Account
  CMS
  oracle: "" { width: 50; height: 50 }
  SFMC: { width: 40; height: 40 }
  Sales Cloud: { width: 40; height: 40 }
  Registration
  Logging
  Email
}
DB: "Data Layer" {
  layout: grid {columns: 4; vertical-gap: 20; horizontal-gap: 10; flow: column}
  db1: "Oracle DB" { width: 70; height: 70 }
  Otables
  db2: "SFMC DB" { width: 70; height: 70 }
  MCtables
  db3: "Sales Cloud DB" { width: 70; height: 70 }
  SCtables
  edp: "EDP" { width: 70; height: 70 }
  edptables
}
API.Customer <-> services.Oracle <-> DB.db1
API.Enrollments <-> services.Oracle
API.Products <-> services.Oracle
API.Claims <-> services.CMS
API.Leads <-> services.Sales Cloud <-> DB.db3
API.Tax <-> services.Oracle
UI.email <- services.SFMC
API.Data <-> DB.edp
`
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := d2lib.Compile(testLogCtx(t), script, &d2lib.CompileOptions{
		Ruler:          ruler,
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if len(d.Connections) == 0 {
		t.Fatal("expected compiled grid diagram to contain connections")
	}
	for _, c := range d.Connections {
		if c.Src == c.Dst {
			continue
		}
		if hasOrthogonalSelfCrossing(c.Route) {
			t.Fatalf("connection %s -> %s self-crosses: %v", c.Src, c.Dst, c.Route)
		}
	}
}
