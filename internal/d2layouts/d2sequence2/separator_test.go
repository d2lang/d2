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
