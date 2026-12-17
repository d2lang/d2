package d2talalayout

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileAndLayoutSQLRegression(t *testing.T, dsl string) *d2graph.Graph {
	t.Helper()
	return compileAndLayoutSQLRegressionWith(t, dsl, DefaultLayout)
}

func compileAndLayoutSQLRegressionWith(t *testing.T, dsl string, layout d2graph.LayoutGraph) *d2graph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("sql_regression.d2", strings.NewReader(dsl), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := layout(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	return g
}

func assertSQLRowPorts(t *testing.T, g *d2graph.Graph) {
	t.Helper()
	for _, e := range g.Edges {
		if len(e.Route) < 2 {
			t.Fatalf("edge %s has fewer than 2 route points", e.AbsID())
		}
		checkEnd := func(idx *int, obj *d2graph.Object, pt *geo.Point, side string) {
			if idx == nil {
				return
			}
			if obj.SQLTable == nil || *idx < 0 || *idx >= len(obj.SQLTable.Columns) {
				t.Fatalf("edge %s %s has invalid table column index %d", e.AbsID(), side, *idx)
			}
			wantY := obj.TopLeft.Y + math.Round(obj.Height/float64(1+len(obj.SQLTable.Columns))*(float64(*idx)+1.5))
			onLeftOrRight := math.Abs(pt.X-obj.TopLeft.X) <= 1.0 || math.Abs(pt.X-(obj.TopLeft.X+obj.Width)) <= 1.0
			if !onLeftOrRight || math.Abs(pt.Y-wantY) > 1.0 {
				t.Fatalf("edge %s %s endpoint %v detached from row %d (want x=%v or %v, y=%v)",
					e.AbsID(), side, pt, *idx, obj.TopLeft.X, obj.TopLeft.X+obj.Width, wantY)
			}
		}
		checkEnd(e.SrcTableColumnIndex, e.Src, e.Route[0], "src")
		checkEnd(e.DstTableColumnIndex, e.Dst, e.Route[len(e.Route)-1], "dst")
	}
}

func assertSQLRegressionRoutesClean(t *testing.T, g *d2graph.Graph) {
	t.Helper()
	const eps = 1e-3
	assertSQLRowPorts(t, g)

	// Zero orthogonal U-turns (two consecutive 90-degree turns in the same sense).
	for _, e := range g.Edges {
		var dirs []geo.Point
		for i := 0; i+1 < len(e.Route); i++ {
			dx := e.Route[i+1].X - e.Route[i].X
			dy := e.Route[i+1].Y - e.Route[i].Y
			if math.Abs(dx) < eps && math.Abs(dy) < eps {
				continue
			}
			dir := geo.Point{}
			if math.Abs(dx) >= math.Abs(dy) {
				if dx > 0 {
					dir.X = 1
				} else {
					dir.X = -1
				}
			} else {
				if dy > 0 {
					dir.Y = 1
				} else {
					dir.Y = -1
				}
			}
			if len(dirs) == 0 || dirs[len(dirs)-1] != dir {
				dirs = append(dirs, dir)
			}
		}
		for i := 0; i+2 < len(dirs); i++ {
			if dirs[i].X == -dirs[i+2].X && dirs[i].Y == -dirs[i+2].Y {
				t.Fatalf("edge %s contains a U-turn: route=%v", e.AbsID(), e.Route)
			}
		}
	}

	// Zero proper crossings between any pair of edges.
	properOrthoCross := func(a1, a2, b1, b2 *geo.Point) bool {
		aHoriz := math.Abs(a1.Y-a2.Y) < eps
		bHoriz := math.Abs(b1.Y-b2.Y) < eps
		if aHoriz == bHoriz {
			return false
		}
		h1, h2, v1, v2 := a1, a2, b1, b2
		if !aHoriz {
			h1, h2, v1, v2 = b1, b2, a1, a2
		}
		hxMin, hxMax := math.Min(h1.X, h2.X), math.Max(h1.X, h2.X)
		vyMin, vyMax := math.Min(v1.Y, v2.Y), math.Max(v1.Y, v2.Y)
		return v1.X > hxMin+eps && v1.X < hxMax-eps && h1.Y > vyMin+eps && h1.Y < vyMax-eps
	}
	for i := 0; i < len(g.Edges); i++ {
		for j := i + 1; j < len(g.Edges); j++ {
			e1, e2 := g.Edges[i], g.Edges[j]
			for s1 := 0; s1+1 < len(e1.Route); s1++ {
				for s2 := 0; s2+1 < len(e2.Route); s2++ {
					if properOrthoCross(e1.Route[s1], e1.Route[s1+1], e2.Route[s2], e2.Route[s2+1]) {
						t.Fatalf("edges %s and %s cross: r1=%v r2=%v", e1.AbsID(), e2.AbsID(), e1.Route, e2.Route)
					}
				}
			}
		}
	}
}

func TestSQLTablesSplitDatabasesLayout(t *testing.T) {
	const dsl = `
stock_db: {
  shape: cylinder

  product: {
    shape: sql-table
    id: int
    name: string
    sku: string
  }

  warehouse: {
    shape: sql-table
    id: int
    address: string
  }

  stock: {
    shape: sql-table
    sku: string
    warehouse_id: int
    quantity: int
    location: string
  }

  stock.sku -- product.sku
  stock.warehouse_id -- warehouse.id
}

shipping_db: {
  shape: cylinder
  warehouse: {
    shape: sql-table
    id: int
    address: string
  }

  carrier: {
    shape: sql-table
    id: int
    name: string
  }

  package_delivery: {
    shape: sql-table
    id: int
    carrier_id: int
    warehouse_id: int
    delivery_address: int
  }

  package: {
    shape: sql-table
    package_delivery_id: int
    sku: string
    quantity: int
  }

  package_delivery.carrier_id <-> carrier.id
  package_delivery.warehouse_id <-> warehouse.id
  package.package_delivery_id <-> package_delivery.id
}

shipping_db.package.sku <-> stock_db.product.sku
`
	g := compileAndLayoutSQLRegression(t, dsl)
	assertSQLRegressionRoutesClean(t, g)

	// Both database cylinders should stay compact/balanced instead of flattening
	// into wide 3-column strips.
	var stockDB, shippingDB *d2graph.Object
	for _, obj := range g.Objects {
		switch obj.AbsID() {
		case "stock_db":
			stockDB = obj
		case "shipping_db":
			shippingDB = obj
		}
	}
	if stockDB == nil || shippingDB == nil {
		t.Fatal("expected stock_db and shipping_db objects")
	}
	for _, cyl := range []*d2graph.Object{stockDB, shippingDB} {
		aspect := cyl.Width / cyl.Height
		if aspect > 1.5 {
			t.Fatalf("cylinder %s is too wide/flat: %.0fx%.0f (aspect=%.2f, want <= 1.5)", cyl.AbsID(), cyl.Width, cyl.Height, aspect)
		}
	}

	// Cross-database edge shipping_db.package.sku <-> stock_db.product.sku should
	// be a straight horizontal line.
	foundBridge := false
	for _, e := range g.Edges {
		if e.Src.AbsID() == "shipping_db.package" && e.Dst.AbsID() == "stock_db.product" {
			foundBridge = true
			if len(e.Route) != 2 || math.Abs(e.Route[0].Y-e.Route[1].Y) > 1.0 {
				t.Fatalf("expected straight horizontal inter-database bridge, got route=%v", e.Route)
			}
		}
	}
	if !foundBridge {
		t.Fatal("missing inter-database edge")
	}
}

func TestSQLTablesColumnToColumnLayout(t *testing.T) {
	const dsl = `
users: {
  shape: sql-table
  id: int
  name: string
  email: string
  password: string
  last_login: datetime
}
products: {
  shape: sql-table
  id: int
  price: decimal
  sku: string
  name: string
}
orders: {
  shape: sql-table
  id: int
  user_id: int
  product_id: int
}
shipments: {
  shape: sql-table
  id: int
  order_id: int
  tracking_number: string
  status: string
}
orders.user_id <-> users.id
orders.product_id <-> products.id
shipments.order_id <-> orders.id

test: {
  shape: sql-table
  id: int
  name: string
}
test2: {
  shape: sql-table
  id: int
  test_id: int
}
test2.id -> test.id

nr1 -> nr2
`
	g := compileAndLayoutSQLRegression(t, dsl)
	assertSQLRegressionRoutesClean(t, g)
}

func TestSQLTablesHierarchyWithOtherShapesLayout(t *testing.T) {
	const dsl = `
this -> is -> a -> hierarchy
this -> hierarchy
this -> some
with -> some -> levels -> to

tablea: {
  shape: sql-table
  row1: int
  row2: int
}
tableb: {
  shape: sql-table
  row1: string
  row2: string
}

is -> tableb.row1
tablea.row1 -> tableb.row2
`
	g := compileAndLayoutSQLRegression(t, dsl)
	assertSQLRegressionRoutesClean(t, g)

	foundTableLink := false
	for _, e := range g.Edges {
		if e.Src.AbsID() == "tablea" && e.Dst.AbsID() == "tableb" {
			foundTableLink = true
			if len(e.Route) != 2 || math.Abs(e.Route[0].Y-e.Route[1].Y) > 1.0 {
				t.Fatalf("expected straight horizontal tablea.row1 -> tableb.row2 route, got %v", e.Route)
			}
		}
	}
	if !foundTableLink {
		t.Fatal("missing tablea.row1 -> tableb.row2 edge")
	}
}

func TestNonOrthogonalHierarchyKeepsSQLRowPorts(t *testing.T) {
	const tables = "orders: {shape: sql_table; id: int; status: text; user_id: int}\nusers: {shape: sql_table; id: int; name: text; email: text}\n"
	const hierarchy = "shape: hierarchy {orthogonal: false}\n"
	for _, tc := range []struct{ name, source string }{
		{"right", hierarchy + "direction: right\n" + tables + "orders.user_id -> users.id: FK\nusers -> client: read"},
		{"down", hierarchy + tables + "users.id <- orders.user_id\nclient -> orders.id\nusers -> client2"},
		{"compound", hierarchy + "db: {\n" + hierarchy + tables + "}\ndb.orders.user_id -> client\nclient -> api"},
		{"nested", "db: {\n" + hierarchy + tables + "orders.user_id -> users.id\nusers -> client\n}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compileAndLayoutSQLRegression(t, tc.source)
			assertSQLRowPorts(t, g)
			// Every fixture ends with a whole-node link in the same scope.
			last := g.Edges[len(g.Edges)-1]
			if !last.IsCurve {
				t.Fatalf("unbound edge %s lost its spline", last.AbsID())
			}
			if tc.name == "right" {
				// The dense layout routes a column's connection again once
				// the shapes are placed, leaving the others as they were.
				// Layout keeps its drawing of this diagram, as the regular
				// layout's, whose column connection does not bend, is
				// taller; it is checked directly in case that changes.
				g := compileAndLayoutSQLRegressionWith(t, tc.source, layoutDense)
				assertSQLRowPorts(t, g)
				last := g.Edges[len(g.Edges)-1]
				control := compileAndLayoutSQLRegressionWith(t, strings.Replace(tc.source, "orders.user_id -> users.id", "orders -> users", 1), layoutDense)
				want := control.Edges[len(control.Edges)-1]
				if last.LabelPosition == nil || last.LabelPercentage == nil ||
					!reflect.DeepEqual(last.Route, want.Route) || !reflect.DeepEqual(last.LabelPosition, want.LabelPosition) ||
					!reflect.DeepEqual(last.LabelPercentage, want.LabelPercentage) {
					t.Fatal("rerouting a column edge moved the existing read label")
				}
			}
		})
	}
}
