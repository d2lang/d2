package d2talalayout

import (
	"fmt"
	"testing"

	"github.com/d2lang/d2/d2graph"
)

// A scope that writes `shape: hierarchy` or a direction runs along that
// direction even when it holds tables, so every one-way connection between its
// children points forward. None of these diagrams has a cycle. Several of them
// differ only in names or in the order of declarations, because the sideways
// drawing this guards against depended on both.
func TestTablesFollowKeptDirection(t *testing.T) {
	ledgerChain := `ledger: {
  shape: sql_table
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
      shape: sql_table
      id: int
      note: int
      qty: int
      reed_id: int
      slate_id: int
    }
    %[2]s: {
      shape: sql_table
      id: int
    }
    %[3]s: {
      shape: sql_table
      id: int
      email: int
      qty: int
      status: int
    }
    %[4]s: {
      shape: sql_table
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
      shape: sql_table
      id: int
      reed_id: int
      slate_id: int
    }
    %[5]s: {
      shape: sql_table
      id: int
    }
    %[6]s: {
      shape: sql_table
      id: int
    }
    %[7]s: {
      shape: sql_table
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
	keywordDown := "    shape: hierarchy\n    direction: down\n"
	keywordUp := "    shape: hierarchy\n    direction: up\n"

	// A keyworded container whose ranks run sideways; the class and the
	// tables are fed from three plain shapes.
	sideways := func(dir string) string {
		return `hub: {
  shape: hierarchy
  direction: ` + dir + `
  zephyr: {
    shape: sql_table
    id: int
    stamp: int
    kind: int
    code: int
    status: int
  }
  nadir: {
    shape: sql_table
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
		{"keyword runs down", "shape: hierarchy\n" + ledgerChain, "", "down"},
		{"keyword runs down with arrows written backward", `shape: hierarchy
report <- archive <- review
review <- journal <- intake
journal: {
  shape: sql_table
  id: int
  amount: int
  owner: int
}
`, "", "down"},
		{"keyword fan runs down", `shape: hierarchy
hub -> orders
hub -> refunds
hub -> notes
orders -> sink
refunds -> sink
notes -> sink
orders: {
  shape: sql_table
  id: int
  total: int
}
refunds: {
  shape: sql_table
  id: int
  reason: int
}
`, "", "down"},
		{"keyword container of linked rows runs down", `shop: {
  shape: hierarchy
  lines: {
    shape: sql_table
    id: int
    invoice_id: int
    sku: int
  }
  invoices: {
    shape: sql_table
    id: int
    account_id: int
    total: int
  }
  accounts: {
    shape: sql_table
    id: int
    zone_id: int
    name: int
  }
  zones: {
    shape: sql_table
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
  shape: hierarchy
  direction: down
  users: {
    shape: sql_table
    id: int
    email: int
  }
  sessions: {
    shape: sql_table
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
  shape: sql_table
  id: int
}
heron: {
  shape: sql_table
  id: int
  sable_id: int
}
sable: {
  shape: sql_table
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

// A table scope that writes neither `shape: hierarchy` nor a direction keeps
// running left to right, as an entity-relationship diagram does.
func TestTablesWithoutKeptDirectionRunRight(t *testing.T) {
	for _, tc := range []struct{ name, script, scope string }{
		{"diagram", `invoices: {
  shape: sql_table
  id: int
  account_id: int
}
ledger: {
  shape: sql_table
  id: int
}
accounts: {
  shape: sql_table
  id: int
  region_id: int
}
regions: {
  shape: sql_table
  id: int
}
invoices.account_id -> accounts.id
signup -> accounts
accounts.region_id -> regions.id
invoices -> ledger
`, ""},
		{"container", `shop: {
  carts: {
    shape: sql_table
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
