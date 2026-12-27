package d2talalayout

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestCrossGraphGridRoutingOrthogonalAndFillerClear(t *testing.T) {
	t.Parallel()

	dsl := `
layout: grid {rows: 1; columns: 4; horizontal-gap: 0}

filler: {
  width: 754
  height: 87
}

col1: {
  layout: grid {columns: 1; vertical-gap: 80; horizontal-gap: 0}
  UI: "Interaction Layer" {
    layout: grid {columns: 5; rows: 2; vertical-gap: 20; horizontal-gap: 15; flow: column}
    Admin
    blank: "" {
      height: 75
    }
    AB Testing
  }
  API: "API Layer" {
    layout: grid {rows: 1; vertical-gap: 20; horizontal-gap: 15}
    Session API
    JS API
  }
  services: "Services Layer" {
    layout: grid {rows: 2; vertical-gap: 20; horizontal-gap: 15}
    Recommendations
    PopUps
    AB Testing
    Events
    Personalization
  }
  DB: "Data Layer" {
    layout: grid {columns: 1; vertical-gap: 20; horizontal-gap: 50}
    db: "Nosto DB" {
      width: 70
      height: 70
    }
    tables
  }
  UI <-> API <-> services <-> DB.db
}

filler2: {
  width: 754
  height: 87
}

col4: {
  layout: grid {columns: 1; vertical-gap: 80; horizontal-gap: 50}
  UI: "Interaction Layer" {
    layout: grid {rows: 2; columns: 6; horizontal-gap: 15; vertical-gap: 20}
    blank: "" {
      height: 75
    }

    awrusa
    ohs
    OHS Intranet
    Live chat

    blank2: "" {
      height: 75
    }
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
    layout: grid {rows: 2; columns: 6; widths: fit; vertical-gap: 18; horizontal-gap: 15}
    Store Front
    My Account
    CMS
    oracle: "" {
      width: 50
      height: 50
    }
    SFMC: {
      width: 40
      height: 40
    }
    Sales Cloud: {
      width: 40
      height: 40
    }
    Registration
    Logging
    Email
  }
  DB: "Data Layer" {
    layout: grid {columns: 4; vertical-gap: 20; horizontal-gap: 10; flow: column}
    db1: "Oracle DB" {
      width: 70
      height: 70
    }
    Otables
    db2: "SFMC DB" {
      width: 70
      height: 70
    }
    MCtables
    db3: "Sales Cloud DB" {
      width: 70
      height: 70
    }
    SCtables
    edp: "EDP" {
      width: 70
      height: 70
    }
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
}

col1.API <-> col4.services.Store Front: {
  style.stroke: red
}
`
	diagram := compileDiagramWithDefaultTALA(t, dsl)
	shapes := make(map[string]d2target.Shape, len(diagram.Shapes))
	isContainer := make(map[string]bool, len(diagram.Shapes))
	for _, s := range diagram.Shapes {
		shapes[s.ID] = s
	}
	for _, s := range diagram.Shapes {
		for otherID := range shapes {
			if strings.HasPrefix(otherID, s.ID+".") {
				isContainer[s.ID] = true
				break
			}
		}
	}
	if _, ok := shapes["filler"]; !ok {
		t.Fatal("missing filler shape")
	}
	if _, ok := shapes["filler2"]; !ok {
		t.Fatal("missing filler2 shape")
	}

	if len(diagram.Connections) != 14 {
		t.Fatalf("expected 14 connections, got %d", len(diagram.Connections))
	}
	for _, conn := range diagram.Connections {
		if len(conn.Route) < 2 {
			t.Fatalf("connection %s has empty route", conn.ID)
		}
		for i := 0; i+1 < len(conn.Route); i++ {
			a, b := conn.Route[i], conn.Route[i+1]
			if math.Abs(a.X-b.X) > 1 && math.Abs(a.Y-b.Y) > 1 {
				t.Errorf("connection %s has non-orthogonal diagonal segment %v -> %v", conn.ID, a, b)
			}
			seg := geo.Segment{Start: a, End: b}
			for id, s := range shapes {
				if isContainer[id] && s.Label != "" {
					pos := label.FromString(s.LabelPosition)
					title := geo.NewBox(s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
					if title.Intersects(seg, -1) || title.Contains(a) || title.Contains(b) {
						t.Errorf("connection %s crosses heading %q at %v to %v", conn.ID, s.Label, a, b)
					}
				}
				if isContainer[id] || id == conn.Src || id == conn.Dst {
					continue
				}
				if s.Width <= 2 || s.Height <= 2 {
					continue
				}
				inset := geo.NewBox(
					geo.NewPoint(float64(s.Pos.X)+1, float64(s.Pos.Y)+1),
					float64(s.Width)-2,
					float64(s.Height)-2,
				)
				if len(inset.Intersections(seg)) > 0 || inset.Contains(a) || inset.Contains(b) {
					t.Errorf("connection %s pierced leaf shape %q (%+v) via segment %v -> %v", conn.ID, id, inset, a, b)
				}
			}
		}
	}

	// Count strict orthogonal crossings between endpoint-disjoint connections.
	crossings := 0
	for i := 0; i < len(diagram.Connections); i++ {
		c1 := diagram.Connections[i]
		for j := i + 1; j < len(diagram.Connections); j++ {
			c2 := diagram.Connections[j]
			if c1.Src == c2.Src || c1.Src == c2.Dst || c1.Dst == c2.Src || c1.Dst == c2.Dst {
				continue
			}
			for a := 0; a+1 < len(c1.Route); a++ {
				p1, p2 := c1.Route[a], c1.Route[a+1]
				h1 := math.Abs(p1.Y-p2.Y) <= 1
				v1 := math.Abs(p1.X-p2.X) <= 1
				for b := 0; b+1 < len(c2.Route); b++ {
					q1, q2 := c2.Route[b], c2.Route[b+1]
					h2 := math.Abs(q1.Y-q2.Y) <= 1
					v2 := math.Abs(q1.X-q2.X) <= 1
					const eps = 1e-3
					if h1 && v2 {
						if min(p1.X, p2.X)+eps < q1.X && q1.X < max(p1.X, p2.X)-eps &&
							min(q1.Y, q2.Y)+eps < p1.Y && p1.Y < max(q1.Y, q2.Y)-eps {
							crossings++
						}
					} else if v1 && h2 {
						if min(q1.X, q2.X)+eps < p1.X && p1.X < max(q1.X, q2.X)-eps &&
							min(p1.Y, p2.Y)+eps < q1.Y && q1.Y < max(p1.Y, p2.Y)-eps {
							crossings++
						}
					}
				}
			}
		}
	}
	if crossings > 5 {
		t.Errorf("total endpoint-disjoint crossings = %d, want <= 5", crossings)
	}
	// Specifically verify the two inter-container DB edges in col4 use separate
	// parallel corridor tracks without crossing each other.
	var oracleDB, salesDB *d2target.Connection
	for i := range diagram.Connections {
		c := &diagram.Connections[i]
		if strings.Contains(c.ID, "db1") {
			oracleDB = c
		} else if strings.Contains(c.ID, "db3") {
			salesDB = c
		}
	}
	if oracleDB == nil || salesDB == nil {
		t.Fatalf("missing expected DB connections: oracleDB=%v salesDB=%v", oracleDB != nil, salesDB != nil)
	}
	for a := 0; a+1 < len(oracleDB.Route); a++ {
		p1, p2 := oracleDB.Route[a], oracleDB.Route[a+1]
		h1, v1 := math.Abs(p1.Y-p2.Y) <= 1, math.Abs(p1.X-p2.X) <= 1
		for b := 0; b+1 < len(salesDB.Route); b++ {
			q1, q2 := salesDB.Route[b], salesDB.Route[b+1]
			h2, v2 := math.Abs(q1.Y-q2.Y) <= 1, math.Abs(q1.X-q2.X) <= 1
			const eps = 1e-3
			if (h1 && v2 && min(p1.X, p2.X)+eps < q1.X && q1.X < max(p1.X, p2.X)-eps && min(q1.Y, q2.Y)+eps < p1.Y && p1.Y < max(q1.Y, q2.Y)-eps) ||
				(v1 && h2 && min(q1.X, q2.X)+eps < p1.X && p1.X < max(q1.X, q2.X)-eps && min(p1.Y, p2.Y)+eps < q1.Y && q1.Y < max(p1.Y, p2.Y)-eps) {
				t.Errorf("col4 DB corridor edges unexpectedly crossed: oracleDB=%v salesDB=%v", oracleDB.Route, salesDB.Route)
			}
		}
	}
}

// A chain across a 16 by 16 board used to exceed the visibility graph
// construction budget before routing the first edge.
func TestLargeGridChildConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("large grid")
	}
	const n = 256
	var src strings.Builder
	src.WriteString("layout: grid {columns: 16}\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&src, "Rack%d: {layout: grid {columns: 2}; Orders; Cache; Auth; SQL}\n", i)
		if i > 0 {
			fmt.Fprintf(&src, "Rack%d.Orders -> Rack%d.Orders: replicate\n", i-1, i)
		}
	}
	d := compileDiagramWithDefaultTALA(t, src.String())
	if len(d.Shapes) != 5*n || len(d.Connections) != n-1 {
		t.Fatalf("got %d shapes and %d links", len(d.Shapes), len(d.Connections))
	}
	for _, e := range d.Connections {
		if len(e.Route) < 2 {
			t.Fatalf("link %s not routed", e.ID)
		}
		for i, a := range e.Route[1:] {
			b := e.Route[i]
			if math.Abs(a.X-b.X) > 1 && math.Abs(a.Y-b.Y) > 1 {
				t.Fatalf("diagonal on %s from %v to %v", e.ID, b, a)
			}
			for _, s := range d.Shapes {
				if !strings.Contains(s.ID, ".") || s.ID == e.Src || s.ID == e.Dst {
					continue
				}
				if math.Max(a.X, b.X) > float64(s.Pos.X)+1 && math.Min(a.X, b.X) < float64(s.Pos.X+s.Width)-1 &&
					math.Max(a.Y, b.Y) > float64(s.Pos.Y)+1 && math.Min(a.Y, b.Y) < float64(s.Pos.Y+s.Height)-1 {
					t.Fatalf("link %s crossed %s at %v to %v", e.ID, s.ID, b, a)
				}
			}
		}
	}
}
