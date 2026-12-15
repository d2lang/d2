package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/lib/label"
)

func TestMessageClearsPinnedParent(t *testing.T) {
	const caption = `"Check session\nand restore cart"`
	for _, order := range []string{"App; API", "API; App"} {
		for _, call := range []string{"App -> API.job.cache", "API.job.cache <- App"} {
			head := order + "\nAPI.job: Load customer profile {label.near: top-left}\n" + call + ": " + caption
			const end = "\nAPI.job.cache -> App: Session found\nAPI.job -> App: Ready"
			g := compile(t, head+end)
			checkActivationCaption(t, g, "API.job", label.InsideTopLeft)
			parent, child := obj(t, g, "API.job"), obj(t, g, "API.job.cache")
			client := obj(t, g, "App").Center().X
			near, tip := parent.TopLeft.X, child.TopLeft.X
			if client > near {
				near += parent.Width
				tip += child.Width
			}
			for _, e := range messages(g)[:2] {
				c := d2exporter.ToConnection(e, nil)
				p := c.GetLabelTopLeft()
				if p.X <= min(client, near) || p.X+float64(c.LabelWidth) >= max(client, near) || p.Y >= e.Route[0].Y {
					t.Errorf("%q does not fit above the exposed wire from %v to %v", c.Label, client, near)
				}
				if e.Route[0].X != tip && e.Route[1].X != tip {
					t.Errorf("%q lost the nested endpoint at %v", c.Label, tip)
				}
			}
			pinned := compile(t, head+" {label.near: outside-top-center}"+end)
			checkActivationCaption(t, pinned, "API.job", label.InsideTopLeft)
			fixed := messages(pinned)
			c := d2exporter.ToConnection(fixed[0], nil)
			mid := (fixed[0].Route[0].X + fixed[0].Route[1].X) / 2
			if math.Abs(c.GetLabelTopLeft().X+float64(c.LabelWidth)/2-mid) > .5 {
				t.Fatal("explicitly centered message moved")
			}
			if g.Root.Width >= pinned.Root.Width {
				t.Fatal("automatic placement should use less space than a pinned midpoint")
			}
			for i, e := range messages(g) {
				if e.Route[0].Y != fixed[i].Route[0].Y || e.Label.Value != fixed[i].Label.Value {
					t.Fatalf("moving %q changed the caption or its timing", e.Label.Value)
				}
			}
		}
	}
}

func TestMessageClearsBothPinnedAncestors(t *testing.T) {
	g := compile(t, `App; API
App.job: Check local storage {label.near: top-left}
API.job: Read customer preferences {label.near: top-left}
App.job.read -> API.job.read.cache: Load account details`)
	checkActivationCaption(t, g, "App.job", label.InsideTopLeft)
	checkActivationCaption(t, g, "API.job", label.InsideTopLeft)
	left, right := obj(t, g, "App.job"), obj(t, g, "API.job")
	c := d2exporter.ToConnection(messages(g)[0], nil)
	p := c.GetLabelTopLeft()
	a, b := p.X-left.TopLeft.X-left.Width, right.TopLeft.X-p.X-float64(c.LabelWidth)
	if min(a, b) < label.PADDING || math.Abs(a-b) > 1 {
		t.Fatalf("unbalanced clearances between parent bars: %v, %v", a, b)
	}
}
