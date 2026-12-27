package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

// Measure the entire run using the same icon and text positions as the renderer.
func runEdges(c d2target.Connection) (left, right float64) {
	if c.HasLabel() {
		left = c.GetLabelTopLeft().X
		right = left + float64(c.LabelWidth)
	}
	if icon := c.GetIconPosition(); icon != nil {
		left = icon.X
		right = max(right, left+float64(c.IconSize()))
	}
	return left, right
}

func TestMessagesClearCrossedActivations(t *testing.T) {
	for _, tc := range []struct{ msg, options string }{
		{"Bank -> Buyer: Verify", ""},
		{"Buyer -> Bank: Code", ""},
		{"Buyer <-> Bank: Sync {icon.shape: diamond}", ""},
		{"Buyer <- Bank: OTP {style.stroke-dash: 3; icon: ./logo.svg}", "layout.numbered: inline"},
		{"Bank -> Buyer: {icon: ./logo.svg}", "layout.numbered: false"},
		{"Buyer -> Bank: {icon.shape: square}", ""},
		{"Bank -- Buyer: Wait {icon.shape: circle}", ""},
	} {
		t.Run(tc.msg, func(t *testing.T) {
			g := compile(t, tc.options+`
Buyer; Shop; Bank
Buyer -> Shop.sale: Pay
`+tc.msg+`
Shop.sale -> Buyer: Receipt`)
			c := d2exporter.ToConnection(messages(g)[1], nil)
			left, right := runEdges(c)
			bar := obj(t, g, "Shop.sale")
			if left < bar.TopLeft.X+bar.Width+label.PADDING && right > bar.TopLeft.X-label.PADDING {
				t.Errorf("caption %g..%g crosses %v", left, right, bar.Box)
			}
			x, y := c.Route[0].X, c.Route[1].X
			if left < min(x, y) || right > max(x, y) {
				t.Errorf("caption %g..%g escapes %v", left, right, c.Route)
			}
			finiteBounds(t, g)
		})
	}
}

func TestCrossingLabelFallback(t *testing.T) {
	for _, msg := range []string{
		"Buyer -> Bank: Verify {label.near: outside-top-center}",
		"Buyer -> Bank: This caption cannot fit between adjacent participants",
		"Buyer -> Bank: Verify {height: 30}",
		"Buyer -> Bank: {icon: ./logo.svg; icon.near: center-center}",
	} {
		g := compile(t, "layout.numbered: false; Buyer; Shop; Bank; Buyer -> Shop.sale; "+msg+"; Shop.sale -> Buyer")
		c := d2exporter.ToConnection(messages(g)[1], nil)
		left, right := runEdges(c)
		if math.Abs(left+right-c.Route[0].X-c.Route[1].X) > 1 {
			t.Errorf("caption %g..%g should stay centered on %v for %s", left, right, c.Route, msg)
		}
	}
}

func TestCrossingCaptionClearsSiblingAtEndpoint(t *testing.T) {
	for _, msg := range []string{
		"API.read -> Bank: Inspect",
		"API -> Bank: Go {icon.shape: circle}",
		"API.read -> Bank: {icon: ./logo.svg}",
		"API -- Bank: Retry",
	} {
		g := compile(t, `layout.numbered: false
App; API; Cache; Bank
API.save: {width: 54}
App -> API.read: Open
Cache -> API.save: Load
App -> Cache.work: Pay
`+msg+`
Cache.work -> App: Done
API.read -> App: Reply
API.save -> App: Bye`)
		left, right := runEdges(d2exporter.ToConnection(messages(g)[3], nil))
		for _, id := range []string{"API.read", "API.save", "Cache.work"} {
			bar := obj(t, g, id)
			if left < bar.TopLeft.X+bar.Width && right > bar.TopLeft.X {
				t.Errorf("%s covers %s at %v", msg, id, bar.Box)
			}
		}
	}
}

func TestMessageIconRun(t *testing.T) {
	for _, ends := range []string{"Shop -> Bank", "Bank -> Shop", "Shop <- Bank", "Bank <-> Shop", "Bank -- Shop"} {
		for _, spec := range []string{"icon: ./logo.svg", "icon.shape: square; style.stroke-dash: 3"} {
			if ends == "Shop <- Bank" {
				spec += "; height: 44"
			}
			g := compile(t, "Shop; Bank; "+ends+": Authorize {"+spec+"}")
			c := d2exporter.ToConnection(messages(g)[0], nil)
			left, right := runEdges(c)
			icon := c.GetIconPosition()
			p := c.GetLabelTopLeft()
			gap := p.X - icon.X - float64(c.IconSize())
			offset := icon.Y + float64(c.IconSize())/2 - p.Y - float64(c.LabelHeight)/2
			if math.Abs(left+right-c.Route[0].X-c.Route[1].X) > 1 ||
				math.Abs(gap-d2target.CONNECTION_ICON_LABEL_GAP) > .5 || math.Abs(offset) > .5 {
				t.Errorf("misaligned caption for %s (%s), icon %v, text %v on %v", ends, spec, icon, p, c.Route)
			}
			if inset := left - min(c.Route[0].X, c.Route[1].X); math.Abs(inset-24) > .5 {
				t.Errorf("unexpected inset %g on %s (%s)", inset, ends, spec)
			}
		}
	}
}

func TestSelfCallReservesPaintedExtent(t *testing.T) {
	for _, call := range []string{
		"Worker -> Worker: Validate order signature",
		"Worker <- Worker: Verify {icon: ./logo.svg; label.near: outside-bottom-right}",
		"Worker <-> Worker: Verify {source-arrowhead: raw; target-arrowhead: valid}",
	} {
		g := compile(t, call+"; Worker -> DB: Save")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		bend := c.Route[1].X
		if gap := obj(t, g, "DB").TopLeft.X - bend; math.Abs(gap-16) > .5 {
			t.Errorf("%s reserves %g beyond bend, expected 16", call, gap)
		}
		left, right := runEdges(c)
		if left < c.Route[0].X || right > bend {
			t.Errorf("caption %g..%g extends past %v", left, right, c.Route)
		}
	}
}

func TestInlineSelfCallWithIcon(t *testing.T) {
	for _, pin := range []string{"center-left", "center-center", "center-right"} {
		g := compile(t, "Worker -> Worker: Verify order signature {icon: ./logo.svg; label.near: "+pin+"}; Worker -> DB: Save")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		left, right := runEdges(c)
		if left <= c.Route[0].X || right >= obj(t, g, "DB").TopLeft.X {
			t.Errorf("pinned %s caption %g..%g crosses an adjacent lane", pin, left, right)
		}
		if pin == "center-center" {
			y := c.GetIconPosition().Y
			if y <= c.Route[0].Y || y+float64(c.IconSize()) >= c.Route[3].Y {
				t.Fatalf("icon at %g should fit between loop legs", y)
			}
		}
	}
}
