package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestPinnedMiddleCaptionGaps(t *testing.T) {
	const intro = "App; API; Cache\nApp -> API.job: Store\n"
	for _, tc := range []struct {
		name, pin, row string
		position       label.Position
	}{
		{"right", "outside-right-center", "API.job -> Cache: Read", label.OutsideRightMiddle},
		{"left", "outside-left-center", "API.job -> App: Read", label.OutsideLeftMiddle},
		{"center", "center-center", "App -> Cache: Read", label.InsideMiddleCenter},
		{"wait", "center-center", "API -- API: 2 seconds", label.InsideMiddleCenter},
		{"icon", "center-center", "API -- API: {icon.shape: diamond}", label.InsideMiddleCenter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := compile(t, intro+"API.job: Processing {label.near: "+tc.pin+"}\n"+tc.row+"\nAPI.job -> App: Done")
			box := checkActivationCaption(t, g, "API.job", tc.position)
			checkCaptionClearance(t, g, "API.job")
			c := d2exporter.ToConnection(messages(g)[1], nil)
			if icon := c.GetIconPosition(); icon != nil && icon.Y < box.TopLeft.Y+box.Height && icon.Y+float64(c.IconSize()) > box.TopLeft.Y {
				t.Fatalf("pinned caption %v overlaps icon at %v", box, icon)
			}
		})
	}
}

func TestPinnedCaptionClearsNestedSelfCalls(t *testing.T) {
	g := compile(t, `App -> API.s: Begin
API.s: Processing {label.near: center-center}
API.s -> API.s.child: Read
API.s.child -> API.s: Done
API.s -> App: Done`)
	box := checkActivationCaption(t, g, "API.s", label.InsideMiddleCenter)
	child := obj(t, g, "API.s.child")
	if box.Overlaps(*child.Box) {
		t.Fatalf("nested activation %v covers the caption %v", child.Box, box)
	}
	checkCaptionClearance(t, g, "API.s")
}

func TestPinnedMiddleCaptionClearsEndpointLabel(t *testing.T) {
	for _, pin := range []string{"center-left", "center-center"} {
		g := compile(t, `App; Bank
App.job: Write order {label.near: `+pin+`}
Bank -> App.job.write: Pay {target-arrowhead: 1}
App.job.write -> Bank: Done {source-arrowhead: 2}
Bank -> App: Next`)
		box := checkActivationCaption(t, g, "App.job", label.FromString(*obj(t, g, "App.job").LabelPosition))
		c := d2exporter.ToConnection(messages(g)[1], nil)
		tag := geo.NewBox(c.GetArrowheadLabelPosition(false), float64(c.SrcLabel.LabelWidth), float64(c.SrcLabel.LabelHeight))
		if box.Overlaps(*tag) || box.Overlaps(*obj(t, g, "App.job.write").Box) {
			t.Errorf("%s: caption %v is covered by the endpoint label %v or the nested bar", pin, box, tag)
		}
	}
}

func TestPinnedEndCaptionClearsSelfMessage(t *testing.T) {
	for _, tc := range []struct{ pin, rows string }{
		{"top-left", "App -> App.job: Start\nApp.job -> Bank: Pay"},
		{"top-center", "App -> App.job: Start"},
		{"bottom-right", "Bank -> App.job: Start\nApp.job -> App: Done"},
	} {
		t.Run(tc.pin, func(t *testing.T) {
			g := compile(t, "App; Bank\n"+tc.rows+"\nApp.job: Write order {label.near: "+tc.pin+"}")
			checkCaptionClearance(t, g, "App.job")
		})
	}
}

func TestPinnedCaptionRespectsSharedRow(t *testing.T) {
	g := compile(t, `App; API; Cache; Log; Metrics
App -> API.job: Begin {vertical-gap: 60}
API.job: Processing {label.near: center-center}
API -- API: 2 seconds {vertical-gap: 0}
Cache -> Log: Audit {vertical-gap: 0}
Log -> Metrics: Count
API.job -> App: Done`)
	es := messages(g)
	y := es[1].Route[0].Y
	if y-es[0].Route[0].Y != 60 || y != es[2].Route[0].Y || y != es[3].Route[0].Y {
		t.Fatal("wait, audit and count must stay together 60 px below Begin")
	}
	checkActivationCaption(t, g, "API.job", label.InsideMiddleCenter)
}

func TestWaitIconClearance(t *testing.T) {
	for _, name := range []string{"Wait two minutes", ""} {
		for _, ends := range []string{"App -- Bank", "Bank -- App"} {
			t.Run(ends+"/"+name, func(t *testing.T) {
				g := compile(t, "App; API; Bank\nApp -> API.pay: Pay\nAPI.pay -> Bank: Hold\n"+ends+": "+name+" {icon.shape: diamond}\nBank -> API.pay: Held\nAPI.pay -> App: Paid")
				finiteBounds(t, g)
				c := d2exporter.ToConnection(messages(g)[2], nil)
				left := c.GetIconPosition().X
				right := left + float64(c.IconSize())
				if c.HasLabel() {
					right = c.GetLabelTopLeft().X + float64(c.LabelWidth)
				}
				bar := obj(t, g, "API.pay")
				lo, hi := c.Route[0].X, c.Route[1].X
				if hi < lo {
					lo, hi = hi, lo
				}
				const clearance = 15 // 16 px of dots with one pixel of rounding tolerance.
				if left < lo+clearance || right > hi-clearance || left < bar.TopLeft.X+bar.Width+clearance && right > bar.TopLeft.X-clearance {
					t.Fatalf("wait %v..%v must clear bar %v and endpoints %v", left, right, bar.Box, c.Route)
				}
			})
		}
	}
}

func TestWaitCaptionClearsItsEndpointLabels(t *testing.T) {
	for _, wait := range []string{
		"App -- Support: Fetch the latest profile {target-arrowhead: valid}",
		"Support -- App: Fetch the latest profile {source-arrowhead: from cache; target-arrowhead: valid}",
		"App -- Support: Hold {icon.shape: diamond; target-arrowhead: until tomorrow}",
		"App -- Support: {icon.shape: diamond; source-arrowhead: until tomorrow or so}",
		"App -- Support: {icon.shape: diamond; target-arrowhead: after the nightly settlement run}",
	} {
		g := compile(t, "App; Bank; Support: Customer service\nBank.job -> App: Start\n"+wait+"\nBank.job -> App: End")
		c := d2exporter.ToConnection(messages(g)[1], nil)
		caption := geo.NewBox(c.GetIconPosition(), float64(c.IconSize()), float64(c.IconSize()))
		if c.HasLabel() {
			caption = geo.NewBox(c.GetLabelTopLeft(), float64(c.LabelWidth), float64(c.LabelHeight))
		}
		if caption.Overlaps(*obj(t, g, "Bank.job").Box) {
			t.Errorf("%s: caption %v covers the bar", wait, caption)
		}
		for i, end := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
			if end != nil && caption.Overlaps(*geo.NewBox(c.GetArrowheadLabelPosition(i == 1), float64(end.LabelWidth), float64(end.LabelHeight))) {
				t.Errorf("%s: caption %v touches %q", wait, caption, end.Label)
			}
		}
	}
}

func TestWaitIconWithoutBars(t *testing.T) {
	for _, ends := range []string{"App -- Bank", "Bank -- App"} {
		g := compile(t, "App; Bank\n"+ends+": Retry {icon: ./logo.svg}")
		c := d2exporter.ToConnection(messages(g)[0], nil)
		left, right := c.GetIconPosition().X, c.GetLabelTopLeft().X+float64(c.LabelWidth)
		if math.Abs(left+right-c.Route[0].X-c.Route[1].X) > 1 {
			t.Fatalf("icon and caption %v..%v off-center on %v", left, right, c.Route)
		}
	}
	g := compile(t, "App -> API.job: Start; App -- Bank: {icon.shape: diamond; icon.near: outside-top-left}; API.job -> App: Done")
	c := d2exporter.ToConnection(messages(g)[1], nil)
	if c.IconPosition != label.OutsideTopLeft.String() {
		t.Fatalf("explicit icon position lost: %s", c.IconPosition)
	}
}
