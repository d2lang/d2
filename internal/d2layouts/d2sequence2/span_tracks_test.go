package sequencediagram_test

import (
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func TestConcurrentSpanEndpoints(t *testing.T) {
	for _, order := range []string{"API.save; API.read", "API.read; API.save"} {
		g := compile(t, "Web; API; Mobile\n"+order+`
Web -> API.read: Read profile
Mobile -> API.save: Change avatar
API.read -> Web: Profile
API.save -> Mobile: Saved`)
		read, save := obj(t, g, "API.read"), obj(t, g, "API.save")
		center := obj(t, g, "API").Center().X
		if read.TopLeft.X+read.Width >= center || save.TopLeft.X <= center {
			t.Fatalf("expected read and save either side of x=%g, got %v and %v", center, read.Box, save.Box)
		}
		for i, e := range messages(g) {
			want := read.TopLeft.X
			if i%2 == 1 {
				want = save.TopLeft.X + save.Width
			}
			if got := e.Route[1-i/2].X; got != want {
				t.Errorf("message %q attaches at x=%g, want %g", e.Label.Value, got, want)
			}
		}
		finiteBounds(t, g)
	}
}

func TestConcurrentSpanClearance(t *testing.T) {
	g := compile(t, `horizontal-gap: 0
a; b; c
b.first: {width: 34}
b.second: {width: 66}
a -> b.first.inner: first request {vertical-gap: 0}
c -> b.second: second request
b.note: Both operations are running {shape: page}
b.first.inner -> a: reply
b.second -> c: done`)
	first, inner := obj(t, g, "b.first"), obj(t, g, "b.first.inner")
	second, note := obj(t, g, "b.second"), obj(t, g, "b.note")
	if first.Width != 34 || second.Width != 66 || inner.Center().X != first.Center().X+5 {
		t.Fatalf("lost width or nesting: %v, %v, %v", first.Box, inner.Box, second.Box)
	}
	if first.TopLeft.X+first.Width >= second.TopLeft.X || second.TopLeft.X+second.Width >= note.TopLeft.X {
		t.Fatalf("overlap: %v, %v, %v", first.Box, second.Box, note.Box)
	}
	es := messages(g)
	if es[0].Route[0].Y != es[1].Route[0].Y {
		t.Fatal("moving spans split a simultaneous row")
	}
	for _, e := range es {
		c := d2exporter.ToConnection(e, nil)
		x := c.GetLabelTopLeft().X
		a, b := e.Route[0].X, e.Route[1].X
		if x < min(a, b) || x+float64(c.LabelWidth) > max(a, b) {
			t.Errorf("message %q extends beyond its route", c.Label)
		}
	}
	finiteBounds(t, g)
}

func TestSpanTrackReuse(t *testing.T) {
	g := compile(t, `a; b; c
a -> b.pre
a -> b.long
c -> b.one
b.one -> c
c -> b.two
b.two -> c
b.long -> a
b.post -> a`)
	center := obj(t, g, "b").Center().X
	for _, id := range []string{"b.pre", "b.post"} {
		if obj(t, g, id).Center().X != center {
			t.Errorf("independent activation %s was displaced", id)
		}
	}
	one, two := obj(t, g, "b.one"), obj(t, g, "b.two")
	if one.Center().X != two.Center().X || one.TopLeft.X <= center {
		t.Errorf("expected non-overlapping bars to share the right side: %v, %v", one.Box, two.Box)
	}
	finiteBounds(t, g)
}

func TestConcurrentSpanLabelsClearBars(t *testing.T) {
	for _, order := range []string{"web; api; mobile", "mobile; api; web"} {
		for _, calls := range []string{
			"web -> api.save: Change account avatar",
			"web -> api.save: Write {target-arrowhead: alpha}",
			"mobile -> api.save: Write\napi -> web: Check current status",
			"mobile -> api.save: Write\napi.read -> api.read: Inspect {source-arrowhead: raw; target-arrowhead: valid}",
		} {
			g := compile(t, order+`
api.read: {width: 40}
api.save: {width: 40}
web -> api.read: Load
`+calls+`
api.read -> web: Done
api.save -> web: Saved`)
			check := func(text string, box *geo.Box) {
				for _, id := range []string{"api.read", "api.save"} {
					if box.Overlaps(*obj(t, g, id).Box) {
						t.Errorf("%q covers %s in %s with %s", text, id, order, calls)
					}
				}
			}
			for _, e := range messages(g) {
				c := d2exporter.ToConnection(e, nil)
				check(c.Label, geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight)))
				for i, end := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
					if end != nil {
						check(end.Label, geo.NewBox(c.GetArrowheadLabelPosition(i == 1), float64(end.LabelWidth), float64(end.LabelHeight)))
					}
				}
			}
			finiteBounds(t, g)
		}
	}
}
