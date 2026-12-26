package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func outsideText(o *d2graph.Object) *geo.Box {
	w, h := float64(o.LabelDimensions.Width), float64(o.LabelDimensions.Height)
	pos := label.FromString(*o.LabelPosition)
	return geo.NewBox(pos.GetPointOnBox(o.Box, label.PADDING, w, h), w, h)
}

func TestOutsideLabelsAcrossRows(t *testing.T) {
	for _, positions := range [][2]string{
		{"outside-bottom-center", "outside-bottom-center"},
		{"outside-top-left", "outside-top-right"},
		{"outside-bottom-left", "outside-bottom-right"},
		{"border-top-left", "border-top-right"},
		{"border-bottom-left", "border-bottom-right"},
	} {
		t.Run(positions[0], func(t *testing.T) {
			shape := "shape: hexagon; width: 44; height: 32; label.near: "
			g := compile(t, `layout.mirrored: true
Shop: Merchant terminal {`+shape+positions[0]+`}
Bank: Issuing bank {`+shape+positions[1]+`}
Shop -> Bank: Pay
Shop.state: Waiting for authorization {`+shape+positions[0]+`; vertical-gap: 0}
Bank.state: Checking available balance {`+shape+positions[1]+`}
cp: {shape: sequence-diagram-checkpoint}
Bank -> Shop: Paid`)
			finiteBounds(t, g)
			for _, suffix := range []string{"", ".state", ".cp", ".mirror"} {
				left, right := obj(t, g, "Shop"+suffix), obj(t, g, "Bank"+suffix)
				l, r := outsideText(left), outsideText(right)
				if gap := r.TopLeft.X - (l.TopLeft.X + l.Width); gap < 16 || left.Center().Y != right.Center().Y {
					t.Errorf("row %q: gap %g, events at %g and %g", suffix, gap, left.Center().Y, right.Center().Y)
				}
			}
		})
	}
}

func TestEventLabelAndIconDefaults(t *testing.T) {
	for _, tc := range []struct {
		attrs      string
		text, icon label.Position
	}{
		{"shape: person", label.OutsideBottomCenter, label.Unset},
		{"shape: image; icon: ./logo.svg; width: 54; height: 54", label.OutsideBottomCenter, label.Unset},
		{"shape: person; label.near: outside-top-right", label.OutsideTopRight, label.Unset},
		{"shape: rectangle; icon: ./logo.svg", label.OutsideTopCenter, label.InsideMiddleCenter},
		{"shape: rectangle; icon: ./logo.svg; label.near: center-center", label.InsideMiddleCenter, label.OutsideTopCenter},
		{"shape: rectangle; icon: ./logo.svg; icon.near: outside-top-center", label.InsideMiddleCenter, label.OutsideTopCenter},
		{"shape: rectangle; icon: ./logo.svg; icon.near: border-top-center", label.OutsideBottomCenter, label.BorderTopCenter},
		{"shape: rectangle; icon: ./logo.svg; label.near: border-top-center", label.BorderTopCenter, label.OutsideBottomCenter},
		{"shape: page; icon: ./logo.svg", label.InsideBottomCenter, label.InsideTopCenter},
	} {
		t.Run(tc.attrs, func(t *testing.T) {
			g := compile(t, "App -> API: Submit\nAPI.ready: Verified {"+tc.attrs+"}\nAPI -> App: Accepted")
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range d.Shapes {
				if s.ID != "API.ready" {
					continue
				}
				if s.LabelPosition != tc.text.String() {
					t.Fatalf("unexpected event label at %s", s.LabelPosition)
				}
				box := geo.NewBox(s.LabelTopLeft(tc.text, s.LabelBox(tc.text, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
				if tc.icon != label.Unset {
					if s.IconPosition != tc.icon.String() || box.Overlaps(*s.IconBounds(s.Geometry())) {
						t.Fatalf("event label %v conflicts with icon %v at %s", box, s.IconBounds(s.Geometry()), s.IconPosition)
					}
				} else if box.Overlaps(*s.Geometry().GetBox()) {
					t.Fatalf("event text %v overlaps body %v", box, s.Geometry().GetBox())
				}
				next := d2exporter.ToConnection(messages(g)[1], nil)
				if box.TopLeft.Y <= messages(g)[0].Route[0].Y || box.TopLeft.Y+box.Height >= next.GetLabelTopLeft().Y {
					t.Fatal("event label overlaps a neighboring message")
				}
				return
			}
			t.Fatal("missing event")
		})
	}
}

func TestHeaderCenterOnEveryRepeat(t *testing.T) {
	g := compile(t, `layout.mirrored: true
Customer: {shape: person}
Shop
Bank: {shape: hexagon; label.near: outside-top-center; width: 58; height: 52}
Customer -> Shop: Buy
Customer.again: {shape: actor; vertical-gap: 0}
Shop.again: {shape: actor; vertical-gap: 0}
Bank.again: {shape: actor}
Shop -> Bank: Pay
now: {shape: sequence-diagram-checkpoint}
Bank -> Shop: Paid`)
	finiteBounds(t, g)
	for _, suffix := range []string{"", ".again", ".now", ".mirror"} {
		want := obj(t, g, "Shop"+suffix).Center().Y
		for _, id := range []string{"Customer", "Bank"} {
			a := obj(t, g, id+suffix)
			b := outsideText(a)
			top := min(a.TopLeft.Y, b.TopLeft.Y-label.PADDING)
			end := max(a.TopLeft.Y+a.Height, b.TopLeft.Y+b.Height+label.PADDING)
			if (top+end)/2 != want {
				t.Errorf("%s%s spans %g..%g, want center %g", id, suffix, top, end, want)
			}
		}
	}
}

func TestSharedEventsClearPreviousMessage(t *testing.T) {
	for _, near := range []string{"outside-left-bottom", "outside-right-top", "border-top-center", "outside-top-center"} {
		t.Run(near, func(t *testing.T) {
			g := compile(t, `App -> Bank: Pay
App.short: A {shape: diamond; height: 32; vertical-gap: 0}
Bank.status: "Credit\ncheck\nunder\nreview" {shape: diamond; width: 32; height: 32; label.near: `+near+`}
Bank -> App: Ready`)
			a, b := obj(t, g, "App.short"), obj(t, g, "Bank.status")
			box := outsideText(b)
			next := d2exporter.ToConnection(messages(g)[1], nil)
			if a.Center().Y != b.Center().Y || box.TopLeft.Y <= messages(g)[0].Route[0].Y || box.TopLeft.Y+box.Height >= next.GetLabelTopLeft().Y {
				t.Fatalf("shared row failed to reserve %v", box)
			}
		})
	}
}

func TestCreationClearsOverhangingName(t *testing.T) {
	for _, script := range []string{"App; Worker\nApp -> Worker.create", "Worker; App\nWorker.create <- App"} {
		g := compile(t, script+`: Start {height: 90}
Worker: Invoice delivery worker {shape: hexagon; label.near: outside-top-center; width: 42; height: 44}
Worker -> App: OK`)
		header := obj(t, g, "Worker")
		name := outsideText(header)
		e := messages(g)[0]
		start, tip := e.Route[0], e.Route[1]
		if e.SrcArrow {
			start, tip = tip, start
		}
		corner := name.TopLeft.X
		if start.X > tip.X {
			corner += name.Width
		}
		rise := math.Abs((tip.Y - start.Y) * (corner - tip.X) / (tip.X - start.X))
		if tip.Y != header.Center().Y || tip.Y-rise < name.TopLeft.Y+name.Height+label.PADDING {
			t.Fatalf("creation arrow %v..%v versus name %v: gap %g", start, tip, name.TopLeft, tip.Y-rise-name.TopLeft.Y-name.Height)
		}
	}
}

func TestActivationIconClearance(t *testing.T) {
	for _, tc := range []struct {
		style string
		icon  label.Position
	}{
		{"", label.InsideTopCenter},
		{"; label.near: top-right", label.InsideBottomCenter},
		{"; label.near: border-top-center", label.InsideBottomCenter},
		{"; label.near: center-center", label.InsideTopCenter},
		{"; label.near: bottom-left", label.InsideTopCenter},
		{"; icon.near: bottom-center", label.InsideBottomCenter},
		{"; width: 10", label.OutsideTopCenter},
	} {
		for _, extra := range []string{"", "\nAPI.job -> Mail: Send\nAPI.job -> App: Done"} {
			g := compile(t, "App; API: Notification service; Mail\nAPI.job: Outbox {icon: ./envelope.svg; link: https://example.org"+tc.style+"}\nApp -> API.job: Queue"+extra)
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, s := range d.Shapes {
				if s.ID != "API.job" {
					continue
				}
				found = true
				icon := s.IconBounds(s.Geometry())
				pos := label.FromString(s.LabelPosition)
				text := geo.NewBox(s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry())), float64(s.LabelWidth), float64(s.LabelHeight))
				if s.IconPosition != tc.icon.String() || icon.Width <= 0 || icon.Height <= 0 || text.Overlaps(*icon) {
					t.Fatalf("activation %s icon %v at %s conflicts with caption %v", tc.style, icon, s.IconPosition, text)
				}
				api := obj(t, g, "API")
				if api.TopLeft.Y+api.Height >= icon.TopLeft.Y {
					t.Fatalf("icon overlaps participant header: %s", tc.style)
				}
				if tc.icon.IsOutside() && s.Width != 10 {
					t.Fatalf("changed explicit width to %d", s.Width)
				}
				_, badge, ok := s.SequenceAppendixCenters()
				if !ok || float64(badge.Y-d2target.AppendixIconRadius) <= api.TopLeft.Y+api.Height {
					t.Fatalf("link badge overlaps participant header: %s", tc.style)
				}
			}
			if !found {
				t.Fatal("missing activation")
			}
		}
	}
}

func TestBranchTitleIcons(t *testing.T) {
	for _, title := range []string{"Approved", "Long condition that spans the whole frame", `|md **Paid** |`, `""`} {
		for _, badges := range []string{"", "link: https://example.org; tooltip: Receipt;"} {
			g := compile(t, `App; API
choice: Status {shape: edge-group {branched: true}
  ok: `+title+` {icon: ./envelope.svg; `+badges+` App -> API: Read}
  other: Try again {API -> App: Later}
}`)
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			frame := obj(t, g, "choice")
			found := false
			for _, s := range d.Shapes {
				if s.ID != "choice.ok" {
					continue
				}
				found = true
				icon := s.IconBounds(s.Geometry())
				p := label.FromString(s.LabelPosition)
				at := s.LabelTopLeft(p, s.LabelBox(p, s.Geometry()))
				if !s.HasSequenceTitleIcon() || icon.Width <= 0 || icon.TopLeft.X < frame.TopLeft.X ||
					(s.Label != "" && icon.TopLeft.X+icon.Width >= at.X) {
					t.Fatalf("%s: guard at %v overlaps icon %v or frame %v", title, at, icon, frame.Box)
				}
				right := icon.TopLeft.X + icon.Width
				if s.Label != "" {
					right = at.X + float64(s.LabelWidth)
				}
				if tip, link, ok := s.SequenceAppendixCenters(); ok {
					if float64(link.X-d2target.AppendixIconRadius) < right {
						t.Fatalf("%s: badge covers guard", title)
					}
					right = float64(tip.X + d2target.AppendixIconRadius)
				} else if badges != "" {
					t.Fatal("missing guard badges")
				}
				if right > frame.TopLeft.X+frame.Width {
					t.Fatalf("%s: guard protrudes from its frame", title)
				}
			}
			if !found {
				t.Fatal("missing branch guard")
			}
		}
	}
}
