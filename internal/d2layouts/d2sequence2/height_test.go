package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestMessageHeightAndArrival(t *testing.T) {
	g := compile(t, `classes.flight: {height: 64}
a; b; c
a -> b.work: Request {class: flight; vertical-gap: 0}
b.work -> c: Forward {height: 36; vertical-gap: 15}
b.work <- c: Confirm {height: 80}
b.work -> a: Done
`)
	finiteBounds(t, g)
	es := messages(g)
	for i, want := range []float64{64, 36, -80, 0} {
		if got := es[i].Route[1].Y - es[i].Route[0].Y; got != want {
			t.Errorf("message %d has signed drop %g, want %g", i, got, want)
		}
	}
	if es[1].Route[0].Y != es[0].Route[1].Y || es[2].Route[1].Y != es[1].Route[1].Y+15 || es[3].Route[0].Y <= es[2].Route[0].Y {
		t.Fatal("a subsequent row did not follow the arrival time")
	}
	span := obj(t, g, "b.work")
	if span.TopLeft.Y <= es[0].Route[0].Y || span.TopLeft.Y >= es[0].Route[1].Y || span.TopLeft.Y+span.Height <= es[3].Route[0].Y {
		t.Fatal("activation did not start at receipt and cover the reply")
	}
}

func TestHeightOnlyChangesDirectedInterActorMessages(t *testing.T) {
	g := compile(t, `classes.flight: {height: 60}
a -> b: flat {class: flight; height: 0}
a -- b: wait {height: 150}
a <-> b: sync {height: 150}
a -> a: self {height: 150}
a -> a: self`)
	finiteBounds(t, g)
	es := messages(g)
	for _, e := range es[:3] {
		if e.Route[0].Y != e.Route[1].Y {
			t.Errorf("%s should stay horizontal", e.AbsID())
		}
	}
	if es[3].Route[3].Y-es[3].Route[0].Y != es[4].Route[3].Y-es[4].Route[0].Y {
		t.Fatal("height changed a self-call's return leg")
	}
}

func TestMessageHeightIndependentOfLaneWidth(t *testing.T) {
	const source = `layout.numbered: true
classes.flight: {height: 36}
a -> b: Request {class: flight}
b -> a: Reply {height: 24; style.stroke-dash: 3}
`
	narrow, wide := compile(t, source), compile(t, "horizontal-gap: 400\n"+source)
	if obj(t, wide, "b").Center().X <= obj(t, narrow, "b").Center().X {
		t.Fatal("expected wider lanes")
	}
	baseline := messages(narrow)
	for i, e := range messages(wide) {
		c := d2exporter.ToConnection(e, nil)
		other := baseline[i].Route
		if e.Route[0].Y != other[0].Y || e.Route[1].Y != other[1].Y {
			t.Fatal("wider lanes changed message timing")
		}
		if c.SequenceNumber != i+1 || i == 1 && c.StrokeDash == 0 {
			t.Fatal("height changed the reply style or numbering")
		}
	}
}

func TestSlantedWireClearsActivationCaption(t *testing.T) {
	g := compile(t, `api.work: Load
api.work -> db: {height: 250}
db -> api.work`)
	checkActivationCaption(t, g, "api.work", label.OutsideRightMiddle)
}

func TestMessageHeightAtActorBoundaries(t *testing.T) {
	g := compile(t, `queue; worker
queue -> worker.create: Start {height: 48}
worker -> queue: Ready
worker.delete <- queue: Stop {height: 96}`)
	finiteBounds(t, g)
	es := messages(g)
	if p := es[0].Route[1]; p.Y != es[0].Route[0].Y+48 || p.Y != obj(t, g, "worker").Center().Y {
		t.Fatal("created actor must start at message arrival")
	}
	if p := es[2].Route[0]; p.Y != es[2].Route[1].Y+96 || p.Y != obj(t, g, "worker.delete").Center().Y {
		t.Fatal("deletion must land at message arrival")
	}
}

func TestMessageHeightCaptionClearance(t *testing.T) {
	g := compile(t, `a; b
frame: Transfer {shape: edge-group
  a -> b: Long request text {height: 400; source-arrowhead: Send; target-arrowhead: Receive}
  b -> a: Return {height: 36; label.near: outside-bottom-left}
  a <- b: Reversed {height: 120}
  b <- a: Arrived {height: 54}
}`)
	finiteBounds(t, g)
	frame := obj(t, g, "frame")
	for i, e := range messages(g) {
		c := d2exporter.ToConnection(e, nil)
		a, b := c.Route[0], c.Route[1]
		p := c.GetLabelTopLeft()
		center := p.X + float64(c.LabelWidth)/2
		want := (a.X + b.X) / 2
		if i == 1 {
			want = b.X + (a.X-b.X)/4
		}
		if math.Abs(center-want) > .5 {
			t.Errorf("message %d caption at %g, want %g", i, center, want)
		}
		check := func(p *geo.Point, w, h int, below bool) {
			t.Helper()
			if !frame.Box.Contains(p) || !frame.Box.Contains(geo.NewPoint(p.X+float64(w), p.Y+float64(h))) {
				t.Errorf("message %d caption escapes frame", i)
			}
			for _, x := range []float64{p.X, p.X + float64(w)} {
				y := a.Y + (b.Y-a.Y)*(x-a.X)/(b.X-a.X)
				if below && p.Y < y+label.PADDING || !below && p.Y+float64(h) > y-label.PADDING {
					t.Errorf("message %d caption touches its wire", i)
				}
			}
		}
		check(p, c.LabelWidth, c.LabelHeight, i == 1)
		for j, caption := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
			if caption != nil {
				check(c.GetArrowheadLabelPosition(j == 1), caption.LabelWidth, caption.LabelHeight, true)
			}
		}
	}
}

func TestFlatMessageClearsStaticIcon(t *testing.T) {
	g := compile(t, `a; b; c
a -> b.work: In {vertical-gap: 0}
b.work -> c: Pay {icon: ./logo.svg}
c -> b.work: Done {icon: ./logo.svg; label.near: outside-bottom-center}
b.work -> c: {icon: ./logo.svg}
`)
	for i, e := range messages(g)[1:] {
		c := d2exporter.ToConnection(e, nil)
		p, size := c.GetIconPosition(), float64(c.IconSize())
		if p.X < min(c.Route[0].X, c.Route[1].X) {
			t.Errorf("message %d icon overlaps the activation", i)
		}
		gap := c.Route[0].Y - (p.Y + size)
		if i == 1 {
			gap = p.Y - c.Route[0].Y
		}
		if gap < label.PADDING+c.StrokeWidth/2 {
			t.Errorf("message %d icon clears the wire by only %g px", i, gap)
		}
	}
}

func TestSlantedMessageClearsStaticIcon(t *testing.T) {
	g := compile(t, `layout.numbered: paired
a; b
frame: Transfer {shape: edge-group
  a -> b.work: Handshake {height: 240; icon.shape: square}
  b.work -> a: Reply {height: 240; icon: ./logo.svg; label.near: outside-bottom-left}
  b.work <- a: {height: 80; icon.shape: diamond}
}`)
	frame := obj(t, g, "frame")
	for i, e := range messages(g) {
		c := d2exporter.ToConnection(e, nil)
		a, b := c.Route[0], c.Route[1]
		p, size := c.GetIconPosition(), float64(c.IconSize())
		if p.X < min(a.X, b.X) {
			t.Errorf("message %d icon extends past the left lane", i)
		}
		if !frame.Box.Contains(p) || !frame.Box.Contains(geo.NewPoint(p.X+size, p.Y+size)) {
			t.Errorf("message %d icon escapes frame", i)
		}
		slope := (b.Y - a.Y) / (b.X - a.X)
		for _, x := range []float64{p.X, p.X + size} {
			y := a.Y + slope*(x-a.X)
			clearance := y - (p.Y + size)
			if i == 1 {
				clearance = p.Y - y
			}
			if clearance < (label.PADDING+c.StrokeWidth/2)*math.Hypot(1, slope)-1e-6 {
				t.Errorf("message %d icon touches its wire", i)
			}
		}
	}
}

func TestHeightFrameClearsReplyTip(t *testing.T) {
	g := compile(t, `a; b
pay: {shape: edge-group; a <- b: Approved {height: 24; style.stroke-dash: 3}}`)
	frame := obj(t, g, "pay")
	reply := messages(g)[0]
	tip, _ := reply.Arrowheads()
	_, h := tip.Dimensions(reply.StrokeWidth())
	if clearance := frame.TopLeft.Y + frame.Height - reply.Route[0].Y - h/2; clearance < 10 {
		t.Fatalf("only %gpx between open tip and closing rule", clearance)
	}
}

func TestFrameClearsSingleMessageActivation(t *testing.T) {
	for _, message := range []string{
		"a -> b.work: Start",
		"a -> b.work: Start {height: 24}",
		"b.work <- a: Start {height: 24}",
		"a -> b.work.inner: Start {height: 24}",
		"b.work -> a: Start {height: 4}",
		"b -> b.work: Start",
	} {
		t.Run(message, func(t *testing.T) {
			g := compile(t, "a; b\nf: Payment {shape: edge-group; "+message+"}")
			frame, bar := obj(t, g, "f"), obj(t, g, "b.work")
			clearance := frame.TopLeft.Y + frame.Height - bar.TopLeft.Y - bar.Height
			if clearance != 10 {
				t.Fatalf("got %gpx between activation and closing rule, want 10", clearance)
			}
		})
	}
}
