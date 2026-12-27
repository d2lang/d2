package d2talalayout

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/d2graph"
)

// A scope that writes `layout: hierarchical` or a direction runs along that
// direction even when it holds tables, so every one-way connection between its
// children points forward. None of these diagrams has a cycle. Several of them
// differ only in names or in the order of declarations, because the sideways
// drawing this guards against depended on both.
func TestTablesFollowKeptDirection(t *testing.T) {
	ledgerChain := `ledger: {
  shape: sql-table
  id: int
  amount: int
  owner: int
}
intake -> ledger -> review -> archive -> report
`
	// A container inside a container whose scope links one table's rows to
	// two others; a fourth table and a class stand apart.
	linkedRows := func(outer, scope, header string, names [5]string, linksFirst bool) string {
		tables := fmt.Sprintf(`    %[1]s: {
      shape: sql-table
      id: int
      note: int
      qty: int
      reed_id: int
      slate_id: int
    }
    %[2]s: {
      shape: sql-table
      id: int
    }
    %[3]s: {
      shape: sql-table
      id: int
      email: int
      qty: int
      status: int
    }
    %[4]s: {
      shape: sql-table
      id: int
      email: int
      qty: int
      total: int
      city: int
      cobalt_id: int
    }
    %[5]s: {
      shape: class
      id: int
      run(): bool
    }
`, names[0], names[1], names[2], names[3], names[4])
		links := fmt.Sprintf("    %[1]s.reed_id -> %[2]s.id\n    %[1]s.slate_id -> %[3]s.id\n", names[0], names[1], names[2])
		body := tables + links
		if linksFirst {
			body = links + tables
		}
		return outer + ": {\n  " + scope + ": {\n" + header + body + "  }\n}\n"
	}
	// The same kind of scope with one more table and a plain shape feeding a
	// linked table.
	fedRows := func(outer, scope, header string, names [6]string) string {
		return fmt.Sprintf(`%[1]s: {
  %[2]s: {
%[3]s    %[4]s: {
      shape: sql-table
      id: int
      reed_id: int
      slate_id: int
    }
    %[5]s: {
      shape: sql-table
      id: int
    }
    %[6]s: {
      shape: sql-table
      id: int
    }
    %[7]s: {
      shape: sql-table
      id: int
    }
    %[8]s: {
      shape: class
      id: int
      run(): bool
    }
    %[9]s -> %[5]s
    %[4]s.reed_id -> %[5]s.id
    %[4]s.slate_id -> %[6]s.id
  }
}
`, outer, scope, header, names[0], names[1], names[2], names[3], names[4], names[5])
	}
	gems := [5]string{"quartz", "reed", "slate", "jade", "fable"}
	stock := [5]string{"orders", "customers", "items", "suppliers", "Auditor"}
	gemsUp := [6]string{"quartz", "reed", "slate", "nectar", "fable", "umber"}
	stockUp := [6]string{"orders", "customers", "items", "returns", "Auditor", "signup"}
	keywordDown := "    layout: hierarchical\n    direction: down\n"
	keywordUp := "    layout: hierarchical\n    direction: up\n"

	// A keyworded container whose ranks run sideways; the class and the
	// tables are fed from three plain shapes.
	sideways := func(dir string) string {
		return `hub: {
  layout: hierarchical
  direction: ` + dir + `
  zephyr: {
    shape: sql-table
    id: int
    stamp: int
    kind: int
    code: int
    status: int
  }
  nadir: {
    shape: sql-table
    id: int
    status: int
  }
  orbit: {
    shape: class
    id: int
    run(): bool
  }
  cedar -> fable
  fable -> nadir
  fable -> lumen
  cedar -> orbit
  lumen -> orbit: owns
  fable -> zephyr: feeds
  cedar -> zephyr
  lumen -> amber: calls
  zephyr -> basil
  fable -> basil: calls
}
gate -> hub
`
	}

	tests := []struct {
		name   string
		script string
		scope  string
		dir    string
	}{
		{"keyword runs down", "layout: hierarchical\n" + ledgerChain, "", "down"},
		{"keyword runs down with arrows written backward", `layout: hierarchical
report <- archive <- review
review <- journal <- intake
journal: {
  shape: sql-table
  id: int
  amount: int
  owner: int
}
`, "", "down"},
		{"keyword fan runs down", `layout: hierarchical
hub -> orders
hub -> refunds
hub -> notes
orders -> sink
refunds -> sink
notes -> sink
orders: {
  shape: sql-table
  id: int
  total: int
}
refunds: {
  shape: sql-table
  id: int
  reason: int
}
`, "", "down"},
		{"keyword container of linked rows runs down", `shop: {
  layout: hierarchical
  lines: {
    shape: sql-table
    id: int
    invoice_id: int
    sku: int
  }
  invoices: {
    shape: sql-table
    id: int
    account_id: int
    total: int
  }
  accounts: {
    shape: sql-table
    id: int
    zone_id: int
    name: int
  }
  zones: {
    shape: sql-table
    id: int
    code: int
  }
  lines.invoice_id -> invoices.id
  invoices.account_id -> accounts.id
  accounts.zone_id -> zones.id
}
visitor -> shop
`, "shop", "down"},
		{"keyword down container of mixed shapes", `shop: {
  layout: hierarchical
  direction: down
  users: {
    shape: sql-table
    id: int
    email: int
  }
  sessions: {
    shape: sql-table
    id: int
    user_id: int
  }
  api -> users
  api -> sessions
  users -> audit
  sessions -> audit
  sessions.user_id -> users.id
}
visitor -> shop
`, "shop", "down"},
		{"keyword down nested container", linkedRows("site", "hub", keywordDown, gems, false), "site.hub", "down"},
		{"keyword down nested container named otherwise", linkedRows("depot", "stock", keywordDown, stock, false), "depot.stock", "down"},
		{"keyword down nested container with links first", linkedRows("depot", "stock", keywordDown, stock, true), "depot.stock", "down"},
		{"direction down nested container", linkedRows("site", "hub", "    direction: down\n", gems, false), "site.hub", "down"},
		{"direction down nested container named otherwise", linkedRows("depot", "stock", "    direction: down\n", stock, false), "depot.stock", "down"},
		{"keyword up nested container", fedRows("site", "hub", keywordUp, gemsUp), "site.hub", "up"},
		{"keyword up nested container named otherwise", fedRows("depot", "stock", keywordUp, stockUp), "depot.stock", "up"},
		{"direction up nested container", fedRows("site", "hub", "    direction: up\n", gemsUp), "site.hub", "up"},
		{"direction up nested container named otherwise", fedRows("depot", "stock", "    direction: up\n", stockUp), "depot.stock", "up"},
		{"direction up", `direction: up
marble: {
  shape: sql-table
  id: int
}
heron: {
  shape: sql-table
  id: int
  sable_id: int
}
sable: {
  shape: sql-table
  id: int
  kind: int
}
fable: {
  shape: class
  id: int
  run(): bool
}
ember -> fable
heron -> atlas: owns
fable -> marble
ember -> nadir: feeds
nadir -> sable
heron.sable_id -> sable.id
`, "", "up"},
		{"keyword right container", sideways("right"), "hub", "right"},
		{"keyword left container", sideways("left"), "hub", "left"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := compileWithDefaultTALA(t, tc.script)
			assertConnectionsForward(t, g, tc.scope, tc.dir)
		})
	}
}

// A table scope that writes neither `layout: hierarchical` nor a direction keeps
// running left to right, as an entity-relationship diagram does.
func TestTablesWithoutKeptDirectionRunRight(t *testing.T) {
	for _, tc := range []struct{ name, script, scope string }{
		{"diagram", `invoices: {
  shape: sql-table
  id: int
  account_id: int
}
ledger: {
  shape: sql-table
  id: int
}
accounts: {
  shape: sql-table
  id: int
  region_id: int
}
regions: {
  shape: sql-table
  id: int
}
invoices.account_id -> accounts.id
signup -> accounts
accounts.region_id -> regions.id
invoices -> ledger
`, ""},
		{"container", `shop: {
  carts: {
    shape: sql-table
    id: int
  }
  Checkout: {
    shape: class
    id: int
    run(): bool
  }
  carts -> pricing: feeds
  pricing -> tax
  coupon -> Checkout
  pricing -> Checkout
}
`, "shop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileWithDefaultTALA(t, tc.script)
			assertConnectionsForward(t, g, tc.scope, "right")
		})
	}
}

// A scope that writes `direction: up` or `down` without `layout: hierarchical` is
// ranked by the direction rescue. With its tables routed along the direction,
// their side row ports can cost the ranked drawing a crossing that sideways
// routing avoided, and the rescue refused the drawing; it now tries the tables
// routed sideways as well. Whether it refused depended on the names, so these
// diagrams differ only in names.
func TestDirectedTableScopesRankedLikeBefore(t *testing.T) {
	for _, tc := range []struct{ name, script, scope, dir string }{
		{"diagram up", upwardTableFan([9]string{"oasis", "slate", "pivot", "reed", "raven", "basil", "kestrel", "quartz", "karma"}), "", "up"},
		{"diagram up named for rivers", upwardTableFan([9]string{"volga", "danube", "rhine", "loire", "tagus", "elbe", "oder", "seine", "douro"}), "", "up"},
		{"diagram up named for trees", upwardTableFan([9]string{"alder", "birch", "cedar", "maple", "rowan", "aspen", "larch", "hazel", "elm"}), "", "up"},
		{"diagram up with long names", upwardTableFan([9]string{"northern_store", "harbor_index", "lantern_queue", "meadow_cache", "copper_ledger", "willow_feed", "summit_journal", "valley_router", "canyon_relay"}), "", "up"},
		{"container down", downwardTableWeb([13]string{"hub", "flint", "grove", "nadir", "lumen", "onyx", "fable", "zephyr", "juniper", "yonder", "raven", "fjord", "gate"}), "hub", "down"},
		{"container down named by letters", downwardTableWeb([13]string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m"}), "a", "down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileWithDefaultTALA(t, tc.script)
			assertConnectionsForward(t, g, tc.scope, tc.dir)
		})
	}
}

// When routing the tables sideways does not save the ranked drawing either,
// the rescue keeps the unranked one and the layout ends: it chooses again
// once, not over and over.
func TestDirectedTableRescueRetriesOnce(t *testing.T) {
	compileWithDefaultTALA(t, upwardTableFan([9]string{"vega", "rigel", "deneb", "spica", "antares", "altair", "sirius", "castor", "pollux"}))
}

// upwardTableFan draws a diagram that runs up: a shape feeds three tables and
// another shape, and one of those tables links a row to another and feeds four
// tables and a class.
func upwardTableFan(n [9]string) string {
	return fmt.Sprintf(`direction: up
%[1]s: {
  shape: sql-table
  id: int
  email: int
  note: int
  stamp: int
  qty: int
}
%[2]s: {
  shape: sql-table
  id: int
  stamp: int
  code: int
}
%[3]s: {
  shape: sql-table
  id: int
  qty: int
  rank: int
}
%[4]s: {
  shape: sql-table
  id: int
  rank: int
  stamp: int
  city: int
}
%[5]s: {
  shape: sql-table
  id: int
  code: int
  price: int
  stamp: int
  %[1]s_id: int
}
%[6]s: {
  shape: sql-table
  id: int
  stamp: int
}
%[7]s: {
  shape: class
  id: int
  run(): bool
}
%[8]s -> %[5]s
%[5]s -> %[3]s
%[8]s -> %[1]s
%[5]s.%[1]s_id -> %[1]s.id
%[8]s -> %[9]s
%[3]s -> %[7]s
%[5]s -> %[7]s: calls
%[5]s -> %[2]s: owns
%[8]s -> %[6]s: reads
%[5]s -> %[6]s
%[5]s -> %[4]s
`, n[0], n[1], n[2], n[3], n[4], n[5], n[6], n[7], n[8])
}

// downwardTableWeb draws a container that runs down: five tables, a class
// and plain shapes linked in a web.
func downwardTableWeb(n [13]string) string {
	return fmt.Sprintf(`%[1]s: {
  direction: down
  %[2]s: {
    shape: sql-table
    id: int
    stamp: int
    kind: int
    qty: int
    rank: int
  }
  %[3]s: {
    shape: sql-table
    id: int
    note: int
    stamp: int
    email: int
  }
  %[4]s: {
    shape: sql-table
    id: int
    code: int
    stamp: int
    kind: int
  }
  %[5]s: {
    shape: sql-table
    id: int
    rank: int
  }
  %[6]s: {
    shape: sql-table
    id: int
    email: int
    note: int
  }
  %[7]s: {
    shape: class
    id: int
    run(): bool
  }
  %[3]s -> %[8]s
  %[3]s -> %[5]s: owns
  %[8]s -> %[9]s
  %[8]s -> %[10]s
  %[9]s -> %[10]s
  %[3]s -> %[11]s
  %[9]s -> %[11]s
  %[11]s -> %[4]s
  %[11]s -> %[7]s
  %[8]s -> %[7]s
  %[10]s -> %[6]s: feeds
  %[7]s -> %[6]s: feeds
  %[5]s -> %[2]s
  %[10]s -> %[12]s
  %[8]s -> %[12]s: owns
}
%[13]s -> %[1]s
`, n[0], n[1], n[2], n[3], n[4], n[5], n[6], n[7], n[8], n[9], n[10], n[11], n[12])
}

// assertConnectionsForward checks every one-way connection between two
// children of scope ("" for the diagram): its target must start where its
// source ends along dir, or later.
func assertConnectionsForward(t *testing.T, g *d2graph.Graph, scope, dir string) {
	t.Helper()
	parent := g.Root
	if scope != "" {
		parent = mustFindTestObject(t, g, scope)
	}
	child := func(o *d2graph.Object) *d2graph.Object {
		for ; o != nil; o = o.Parent {
			if o.Parent == parent {
				return o
			}
		}
		return nil
	}
	checked := 0
	var back []string
	for _, e := range g.Edges {
		if e.SrcArrow == e.DstArrow {
			continue
		}
		from, to := child(e.Src), child(e.Dst)
		if e.SrcArrow {
			from, to = to, from
		}
		if from == nil || to == nil || from == to {
			continue
		}
		checked++
		var forward bool
		switch dir {
		case "down":
			forward = to.TopLeft.Y >= from.TopLeft.Y+from.Height-1
		case "up":
			forward = to.TopLeft.Y+to.Height <= from.TopLeft.Y+1
		case "right":
			forward = to.TopLeft.X >= from.TopLeft.X+from.Width-1
		case "left":
			forward = to.TopLeft.X+to.Width <= from.TopLeft.X+1
		default:
			t.Fatalf("unknown direction %q", dir)
		}
		if !forward {
			back = append(back, e.AbsID())
		}
	}
	if checked == 0 {
		t.Fatalf("no one-way connections between children of %q", scope)
	}
	if len(back) > 0 {
		t.Fatalf("%d of %d connections in %q do not run %s: %v", len(back), checked, scope, dir, back)
	}
}
