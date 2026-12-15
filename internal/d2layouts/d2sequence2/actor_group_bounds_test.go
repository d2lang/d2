package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2graph"
)

func checkActorGroupGap(t *testing.T, g *d2graph.Graph, left, right string, want float64) {
	t.Helper()
	a, b := obj(t, g, left), obj(t, g, right)
	if gap := b.TopLeft.X - (a.TopLeft.X + a.Width); gap != want {
		t.Errorf("gap from %s to %s = %g, want %g", left, right, gap, want)
	}
}

func TestNestedActorGroupSpacing(t *testing.T) {
	g := compile(t, `horizontal-gap: 17
guest
shop: Orders {
  shape: actor-group
  api: Customer service and ticketing {shape: actor-group; web; db}
  tasks: Warehouse fulfillment service {shape: actor-group; worker}
}
bank: Settlement processing services {shape: actor-group; api; log}
audit`)
	finiteBounds(t, g)
	// A wide title belongs inside its own group. The external gap should
	// remain the same beside a group, a nested group or a lone actor.
	checkActorGroupGap(t, g, "guest", "shop", 17)
	checkActorGroupGap(t, g, "shop.api", "shop.tasks", 17)
	checkActorGroupGap(t, g, "shop", "bank", 17)
	checkActorGroupGap(t, g, "bank", "audit", 17)
	for _, id := range []string{"shop", "shop.api", "shop.tasks", "bank"} {
		group := obj(t, g, id)
		if group.Width < float64(group.LabelDimensions.Width)+20 {
			t.Errorf("%s lost its title inset", id)
		}
		for _, child := range group.ChildrenArray {
			if child.TopLeft.X < group.TopLeft.X+10 || child.TopLeft.X+child.Width > group.TopLeft.X+group.Width-10 {
				t.Errorf("%s at %v escapes the inset of %s at %v", child.ID, child.Box, id, group.Box)
			}
		}
	}
}

func TestActorGroupWithDisplacedNote(t *testing.T) {
	for _, name := range []string{"Active", "Processing order"} {
		g := compile(t, `horizontal-gap: 9
app
pool: Handle all regional settlement requests {shape: actor-group; worker}
bank: Payment {shape: actor-group; ledger}
app -> pool.worker.job
pool.worker.n: `+name+` {shape: page}
pool.worker.job -> app`)
		finiteBounds(t, g)
		pool, bank := obj(t, g, "pool"), obj(t, g, "bank")
		note, bar := obj(t, g, "pool.worker.n"), obj(t, g, "pool.worker.job")
		if note.TopLeft.X <= bar.TopLeft.X+bar.Width || note.TopLeft.X+note.Width > pool.TopLeft.X+pool.Width-10 {
			t.Fatalf("shifted note %v must clear the activation and fit inside %v", note.Box, pool.Box)
		}
		if gap := bank.TopLeft.X - (pool.TopLeft.X + pool.Width); gap < 9 {
			t.Errorf("%q displaced a wide group title into the next lane, gap = %g", name, gap)
		}
	}
}

func TestActorGroupOutsideTitles(t *testing.T) {
	g := compile(t, `horizontal-gap: 6
app
shop: Customer service and order processing {
  shape: actor-group
  label.near: outside-left-center
  start
  orders: Checkout API orders and long name {width: 62; height: 62; label.near: outside-top-left}
}
pay: {shape: actor-group; api}
app -> shop.orders: Save`)
	finiteBounds(t, g)
	app, shop, orders := obj(t, g, "app"), obj(t, g, "shop"), obj(t, g, "shop.orders")
	margin, _ := shop.Spacing()
	if gap := shop.TopLeft.X - margin.Left - app.TopLeft.X - app.Width; gap < 6 {
		t.Fatalf("outside group title ran into app, gap = %g", gap)
	}
	if end := orders.TopLeft.X + float64(orders.LabelDimensions.Width); end > shop.TopLeft.X+shop.Width {
		t.Fatal("off-center actor label extends beyond its group")
	}
	checkActorGroupGap(t, g, "shop", "pay", 6)
}

func TestActorGroupSharedNoteSpacing(t *testing.T) {
	g := compile(t, `horizontal-gap: 11
store: Shop {shape: actor-group; cart; orders}
pay: Bank {shape: actor-group; api; ledger}
store.orders.expiry: Hold {shape: page}
pay.api.expiry: {shape: page}`)
	finiteBounds(t, g)
	note := obj(t, g, "store.orders.expiry")
	orders, api := obj(t, g, "store.orders"), obj(t, g, "pay.api")
	if note.TopLeft.X != orders.TopLeft.X || note.TopLeft.X+note.Width != api.TopLeft.X+api.Width {
		t.Fatal("shared note must span the boundary between Shop and Bank")
	}
	checkActorGroupGap(t, g, "store.cart", "store.orders", 11)
	checkActorGroupGap(t, g, "store", "pay", 11)
	checkActorGroupGap(t, g, "pay.api", "pay.ledger", 11)
}

func TestActorGroupFitsSelfCall(t *testing.T) {
	g := compile(t, `horizontal-gap: 12
shop: {shape: actor-group; checkout; orders}
pay: {shape: actor-group; api; events}
shop.orders -> shop.orders: |json
  {"order": "p42", "reason": "timeout"}
|
shop.orders -> pay.api: Retry`)
	finiteBounds(t, g)
	shop := obj(t, g, "shop")
	if inset := shop.TopLeft.X + shop.Width - messages(g)[0].Route[1].X; inset != 10 {
		t.Fatalf("self-call should fit with one frame inset, got %g", inset)
	}
	checkActorGroupGap(t, g, "shop", "pay", 12)
}
