package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/label"
)

func TestSequenceSeparatorCaption(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"short", "a -> b.work: Start; a -- c: Wait 2 seconds; b.work -> c: End"},
		{"long", "a -> b.work: Start; a -- c: Wait for the email to arrive; b.work -> c: End"},
		{"reverse", "a; b; c; a -> b.work: Start; c -- a: Wait 2 seconds; b.work -> c: End"},
		{"reversed spans", "a; b; c; a.call -> b.work: A longer caption; c.job -- a.call: Timeout; b.work -> c.job: Another long one"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compile(t, tc.source)
			finiteBounds(t, g)
			e := messages(g)[1]
			if !e.IsSequenceSeparator() {
				t.Fatal("missing separator")
			}
			c := d2exporter.ToConnection(e, nil)
			at := c.GetLabelTopLeft()
			x, y, w, h := c.LabelFillBounds(at.X, at.Y)
			a, b := c.Route[0], c.Route[1]
			if x <= min(a.X, b.X) || x+w >= max(a.X, b.X) || math.Abs(y+h/2-a.Y) > 1 {
				t.Fatalf("caption is not on rule: x=%v, w=%v, route=%v", x, w, c.Route)
			}
			bar := obj(t, g, "b.work")
			if x < bar.TopLeft.X+bar.Width && x+w > bar.TopLeft.X {
				t.Fatalf("caption %v..%v covers %v", x, x+w, bar.Box)
			}
		})
	}
}

func TestSeparatorPlacementOverrides(t *testing.T) {
	g := compile(t, "a -> b.work: Start; a -- c: Hold {label.near: center-center}; b.work -> c: End")
	if pos := *messages(g)[1].LabelPosition; pos != label.InsideMiddleCenter.String() {
		t.Fatalf("lost explicit placement: %s", pos)
	}
	g = compile(t, "a -- a: Idle timeout {label.near: outside-bottom-left; style.stroke-dash: 0; style.stroke-width: 3}")
	c := d2exporter.ToConnection(messages(g)[0], nil)
	at := c.GetLabelTopLeft()
	if c.StrokeDash != 0 || c.StrokeWidth != 3 || at.Y <= c.Route[0].Y || at.X <= c.Route[0].X || at.X+float64(c.LabelWidth)/2 >= obj(t, g, "a").Center().X {
		t.Fatalf("lost local wait styling or bottom-left placement at %v", at)
	}
}

func TestSequenceLocalWait(t *testing.T) {
	for _, wait := range []string{
		"b -- b: Retry in 5s",
		"b -- b",
		"b.job -- b.job: Wait for a very long running transaction to finish",
	} {
		t.Run(wait, func(t *testing.T) {
			g := compile(t, "a; b; c\na -> b.job: Start\n"+wait+" {vertical-gap: 52}\nb.job -> c: End")
			finiteBounds(t, g)
			es := messages(g)
			c := d2exporter.ToConnection(es[1], nil)
			if len(c.Route) != 2 || c.StrokeDash != 2 || c.SequenceNumber != 0 || es[0].SequenceNumber != 1 || es[2].SequenceNumber != 2 {
				t.Fatalf("expected one unnumbered dotted rule between messages 1 and 2")
			}
			left, right := c.Route[0], c.Route[1]
			x := obj(t, g, "b").Center().X
			if left.Y != right.Y || (left.X+right.X)/2 != x || left.X >= right.X || es[2].Route[0].Y-left.Y != 52 {
				t.Fatalf("local wait %v must be centered on %v without a return leg", c.Route, x)
			}
			a, next := obj(t, g, "a"), obj(t, g, "c")
			if left.X <= a.TopLeft.X+a.Width || right.X >= next.TopLeft.X {
				t.Fatalf("wait %v reaches a neighboring lane", c.Route)
			}
			if c.HasLabel() {
				p := c.GetLabelTopLeft()
				if math.Abs(p.X+float64(c.LabelWidth)/2-x) > .5 || math.Abs(p.Y+float64(c.LabelHeight)/2-left.Y) > .5 {
					t.Fatalf("wait label at %v is off center", p)
				}
			}
		})
	}
}

func TestWaitOnConcurrentActivation(t *testing.T) {
	for _, order := range []string{"User; API; Bank", "Bank; API; User"} {
		for _, bars := range [][2]string{{"API.pay", "API.refund"}, {"API.job.pay", "API.job.refund"}, {"API.job.pay", "API.refund"}} {
			for _, wait := range []string{bars[0], bars[1], "API"} {
				src := order + "\nUser -> " + bars[0] + ": Pay\nBank -> " + bars[1] + ": Refund\n" +
					wait + " -- " + wait + ": Wait for settlement\n" + bars[1] + " -> Bank: OK\n" + bars[0] + " -> User: Failed"
				g := compile(t, src)
				finiteBounds(t, g)
				es := messages(g)
				c := d2exporter.ToConnection(es[2], nil)
				a, b := c.Route[0], c.Route[1]
				if c.SequenceNumber != 0 || es[3].SequenceNumber != 3 || a.Y != b.Y || a.X >= b.X {
					t.Fatalf("%s: invalid local wait %v", src, c.Route)
				}
				if wait == "API" {
					if (a.X+b.X)/2 != obj(t, g, "API").Center().X {
						t.Fatalf("%s: actor-wide wait moved off center", src)
					}
					continue
				}
				bar := obj(t, g, wait)
				if a.X != bar.TopLeft.X+bar.Width && b.X != bar.TopLeft.X {
					t.Fatalf("%s: wait %v detached from %v", src, c.Route, bar.Box)
				}
				for _, id := range []string{"User", "Bank", bars[0], bars[1]} {
					o := obj(t, g, id)
					if a.X < o.TopLeft.X+o.Width && b.X > o.TopLeft.X {
						t.Fatalf("%s: wait %v crosses %s", src, c.Route, id)
					}
				}
				p := c.GetLabelTopLeft()
				if p.X <= a.X || p.X+float64(c.LabelWidth) >= b.X {
					t.Fatalf("%s: wait label extends beyond %v", src, c.Route)
				}
			}
		}
	}
}

func TestWaitTrackClearance(t *testing.T) {
	g := compile(t, `User -> API.one: Pay
Bank -> API.two: Refund
Bank -> API.three: Audit
API.one -- API.one: Wait 2s
API.two -- API.two: Wait for settlement
API.three -> Bank: End
API.two -> Bank: OK
API.one -- API.one: Wait 2s
API.one -> User: Failed`)
	es := messages(g)
	third := obj(t, g, "API.three")
	for _, wait := range es[3:5] {
		if wait.Route[0].X < third.TopLeft.X+third.Width && wait.Route[1].X > third.TopLeft.X {
			t.Fatalf("later track %v covers wait %v", third.Box, wait.Route)
		}
	}
	if last := es[7].Route; (last[0].X+last[1].X)/2 != obj(t, g, "API").Center().X {
		t.Fatalf("wait %v stayed docked after both siblings closed", last)
	}
}
