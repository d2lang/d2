package sequencediagram_test

import (
	"strings"
	"testing"

	"github.com/d2lang/d2/d2exporter"
)

func TestMixedHeaderRows(t *testing.T) {
	for _, group := range []bool{false, true} {
		actors := "User: {shape: person}; API; DB: {shape: cylinder}"
		prefix := ""
		if group {
			actors = "User: {shape: person}; service: {shape: actor-group; API; DB: {shape: cylinder}}"
			prefix = "service."
		}
		g := compile(t, "layout.mirrored: true\n"+actors+"\nUser -> "+prefix+"API: Open\n"+prefix+"API -> "+prefix+"DB: Read")
		finiteBounds(t, g)
		for _, suffix := range []string{"", ".mirror"} {
			want := obj(t, g, prefix+"DB"+suffix).Center().Y
			for _, id := range []string{"User", prefix + "API"} {
				h := obj(t, g, id+suffix)
				m, _ := h.Spacing()
				if y := h.Center().Y + (m.Bottom-m.Top)/2; y != want {
					t.Errorf("%s visible center = %g, want %g", id+suffix, y, want)
				}
			}
		}
		api := obj(t, g, prefix+"API")
		bottom := obj(t, g, prefix+"API.mirror")
		var line bool
		for _, e := range g.Edges {
			if e.Src == api && e.Route[0].Y == api.TopLeft.Y+api.Height && e.Route[1].Y == bottom.TopLeft.Y {
				line = true
			}
		}
		if !line {
			t.Fatal("lifeline should join both centered API headers")
		}
	}
}

func TestMixedHeadersIgnoreAbsentActors(t *testing.T) {
	g := compile(t, `layout.mirrored: true
Queue
Worker: {height: 190}
Queue -> Worker.create: Start
Queue -> Worker.delete: Exit`)
	finiteBounds(t, g)
	q, w, last := obj(t, g, "Queue"), obj(t, g, "Worker"), obj(t, g, "Queue.mirror")
	if q.TopLeft.Y != 24 || w.Center().Y != messages(g)[0].Route[1].Y {
		t.Fatalf("creation should leave the opening row unchanged: %v, %v", q.Box, w.Box)
	}
	if last.TopLeft.Y-obj(t, g, "Worker.delete").TopLeft.Y > 40 {
		t.Fatal("deleted worker should not contribute to the height of the mirrored row")
	}
}

func TestCompactLanesIndependentOfMessageOrder(t *testing.T) {
	const title = "authorize account and return permissions"
	for _, script := range []string{
		"a -> c: " + title + "\na -> b: " + title,
		"a -> b: " + title + "\na -> c: " + title,
		"c -> a: " + title + "\nb -> a: " + title,
	} {
		g := compile(t, "a; b; c\n"+script)
		a, b, c := obj(t, g, "a"), obj(t, g, "b"), obj(t, g, "c")
		if got, want := b.Center().X-a.Center().X, float64(g.Edges[0].LabelDimensions.Width)+48; got != want {
			t.Errorf("first gap = %v, want label run %v", got, want)
		}
		if got := c.Center().X - b.Center().X; got != 122 {
			t.Errorf("second gap = %v, want the default 122", got)
		}
		if g.Edges[0].Route[0].Y >= g.Edges[1].Route[0].Y {
			t.Fatal("reordering lane constraints changed the timeline")
		}
		finiteBounds(t, g)
	}
}

func TestOverlappingLaneConstraints(t *testing.T) {
	const head = `horizontal-gap: 7
group: {shape: actor-group; inner: {shape: actor-group; a; b}}
c; d
c.work: {width: 60}
group.inner.b -> c.work: begin
c.note: Check the account {shape: page}
`
	calls := []string{
		"group.inner.a -> d: " + strings.Repeat("outer ", 28),
		"group.inner.b -> d: " + strings.Repeat("inner ", 20),
		"c.work -> group.inner.a: " + strings.Repeat("check ", 13),
		"group.inner.b -> c.work: " + strings.Repeat("update ", 8),
		"group.inner.a -> group.inner.a: Confirm",
	}
	var centers []float64
	for i := range calls {
		g := compile(t, head+strings.Join(calls, "\n")+"\nc.work -> group.inner.b: done")
		if note, span := obj(t, g, "c.note"), obj(t, g, "c.work"); note.TopLeft.X <= span.TopLeft.X+span.Width {
			t.Fatal("note overlaps its activation")
		}
		for j, id := range []string{"group.inner.a", "group.inner.b", "c", "d"} {
			x := obj(t, g, id).Center().X
			if i == 0 {
				centers = append(centers, x)
			} else if centers[j] != x {
				t.Errorf("permutation %d moved %s from %v to %v", i, id, centers[j], x)
			}
		}
		for _, e := range messages(g) {
			if len(e.Route) != 2 {
				continue
			}
			c := d2exporter.ToConnection(e, nil)
			x := c.GetLabelTopLeft().X
			a, b := e.Route[0].X, e.Route[1].X
			if x < min(a, b) || x+float64(c.LabelWidth) > max(a, b) {
				t.Errorf("label %q outside its endpoints", c.Label)
			}
		}
		finiteBounds(t, g)
		calls = append(calls[1:], calls[0])
	}
}

func TestLongMessagesBalanceOnlyAutomaticGaps(t *testing.T) {
	for _, request := range []string{"Bank -> App", "App -> Bank"} {
		const actors = "App; Shop; Bank\n"
		src := actors + "App -> Shop: Pay\nShop -> Bank: Hold\n" + request + ": Confirm that the card belongs to you"
		for _, setting := range []string{"", "horizontal-gap: 20", "layout.gap: 20"} {
			g := compile(t, src+"\n"+setting)
			app, shop, bank := obj(t, g, "App"), obj(t, g, "Shop"), obj(t, g, "Bank")
			a, b := shop.Center().X-app.Center().X, bank.Center().X-shop.Center().X
			if setting == "" && (a-b > 1 || b-a > 1) {
				t.Fatalf("unbalanced lanes %g and %g", a, b)
			}
			if setting != "" && a >= b {
				t.Fatalf("overrode %s: gaps %g and %g", setting, a, b)
			}
			finiteBounds(t, g)
		}
	}
}
