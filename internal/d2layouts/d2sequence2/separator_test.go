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
	g = compile(t, "a -- a: Idle timeout")
	c := d2exporter.ToConnection(messages(g)[0], nil)
	at := c.GetLabelTopLeft()
	if at.X <= c.Route[0].X || at.X+float64(c.LabelWidth) >= c.Route[1].X || math.Abs(at.Y+float64(c.LabelHeight)/2-c.Route[0].Y) > 1 {
		t.Fatalf("self-separator hits a loop corner at %v", at)
	}
}
