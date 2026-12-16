package d2lib

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestGridParallelCaptions(t *testing.T) {
	const exchange = `orders: Orders
bank: Payments
orders -> bank: authorize
bank -> orders: reference ID
orders -> bank: capture funds
bank -> orders: receipt`
	for _, tc := range []struct{ name, src string }{
		{"requests and responses", "layout: grid {columns: 2; gap: 8}\n" + exchange},
		{"vertical", "layout: grid {columns: 1; gap: 8}\n" + exchange},
		{"between spans", `layout: grid {gap: 0; map: |
ingress orders queues audit
ingress bank   jobs   audit
|}
` + exchange},
		{"shared service", `layout: grid {gap: 0; map: |
trace trace trace
auth  logs  cache
auth  user  events
audit audit audit
|}
auth -> user: get profile
user -> auth: signed claim
auth <-> user: renew session
auth <- user: revoke tokens`},
		{"mixed", `layout: grid {gap: 0; columns: 2}
api -> db
api <- db
api -> db: update order
api -> db: query history
db -> api
db -> api: return records`},
		{"unlabeled", `layout: grid {gap: 0; rows: 2; flow: column}
a <-> b
a <-> b
a <-> b
a <-> b`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g := compileSizedGrid(t, tc.src)
			var ports []*geo.Point
			var captions []*geo.Box
			for i, c := range d.Connections {
				if len(c.Route) != 2 {
					t.Fatalf("connection %d did not use the open face: %v", i, c.Route)
				}
				a, b := c.Route[0], c.Route[1]
				if a.X != b.X && a.Y != b.Y {
					t.Errorf("connection %d is diagonal", i)
				}
				for _, p := range c.Route {
					for _, q := range ports {
						if math.Hypot(p.X-q.X, p.Y-q.Y) < 14 {
							t.Errorf("crowded attachment points %v and %v", p, q)
						}
					}
					ports = append(ports, p)
				}
				if c.Label == "" {
					continue
				}
				p := c.GetLabelTopLeft()
				x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
				box := geo.NewBox(geo.NewPoint(x, y), w, h)
				for _, o := range g.Objects {
					if box.Overlaps(*o.Box) {
						t.Errorf("%q covers %s", c.Label, o.ID)
					}
				}
				for _, prior := range captions {
					if box.Overlaps(*prior) {
						t.Errorf("%q covers another caption", c.Label)
					}
				}
				for j, other := range d.Connections {
					if j == i || len(other.Route) != 2 {
						continue
					}
					u, v := other.Route[0], other.Route[1]
					if min(u.X, v.X) < p.X+float64(c.LabelWidth) && max(u.X, v.X) > p.X && min(u.Y, v.Y) < p.Y+float64(c.LabelHeight) && max(u.Y, v.Y) > p.Y {
						t.Errorf("%q covers connection %d", c.Label, j)
					}
				}
				captions = append(captions, box)
			}
		})
	}
}

func TestGridParallelLocality(t *testing.T) {
	const pair = `layout: grid {columns: 3; gap: 16}
a; b; c; d; e; f; g; h; i
a -> b: submit order
b -> a: status`
	d, _ := compileSizedGrid(t, pair)
	more, _ := compileSizedGrid(t, pair+"\nh -> i: event")
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		before, after := shapeByID(t, d, id), shapeByID(t, more, id)
		if before.Width != after.Width || before.Height != after.Height {
			t.Errorf("unrelated link resized %q", id)
		}
	}
}
