package sequencediagram_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
	"github.com/d2lang/d2/lib/label"
)

func TestFlightCaptionClearsExpiringCache(t *testing.T) {
	for _, order := range []string{"Client; Cache; Origin", "Origin; Cache; Client"} {
		for _, arrow := range []string{"Origin -> Client", "Client <- Origin"} {
			src := order + "\nClient -> Cache: Read\nClient -> Origin: Refresh\n" + arrow + `: Updated {height: 180; vertical-gap: -150%s}
Cache.ttl: Expired {shape: diamond}
Client -> Cache: Repopulate`
			natural := compile(t, fmt.Sprintf(src, ""))
			below := compile(t, fmt.Sprintf(src, "; label.near: outside-bottom-center"))
			above := compile(t, fmt.Sprintf(src, "; label.near: outside-top-center"))
			if natural.Root.Width != below.Root.Width || natural.Root.Width >= above.Root.Width {
				t.Errorf("%s %s: widths auto %g, above %g, below %g", order, arrow, natural.Root.Width, above.Root.Width, below.Root.Width)
			}
			for i, g := range []*d2graph.Graph{natural, below, above} {
				finiteBounds(t, g)
				e := d2exporter.ToConnection(messages(g)[2], nil)
				y := min(e.Route[0].Y, e.Route[1].Y)
				if max(e.Route[0].Y, e.Route[1].Y)-y != 180 || obj(t, g, "Cache.ttl").Center().Y-y != 30 || (e.GetLabelTopLeft().Y > y+90) != (i != 2) {
					t.Fatalf("unexpected event placement or timing, %s: %s", order, e.LabelPosition)
				}
			}
		}
	}
}

func TestFlightClearsRoundEvent(t *testing.T) {
	for _, size := range []int{50, 60} {
		for _, actor := range []string{"Client", "Server"} {
			for _, order := range []string{"Client; Server", "Server; Client"} {
				elapsed := size/2 + 18
				if actor == "Client" {
					elapsed = 180 - elapsed
				}
				src := fmt.Sprintf(`%s
Client -> Server: Watch
Server -> Client: Result {height: 180; vertical-gap: %d}
%s.ttl: TTL {shape: circle; width: %d; height: %d}
Client -> Client: Discard`, order, elapsed-180, actor, size, size)
				g := compile(t, src)
				finiteBounds(t, g)
				event := obj(t, g, actor+".ttl")
				flight := messages(g)[1]
				a, b := flight.Route[0], flight.Route[1]
				if event.Center().Y-a.Y != float64(elapsed) || b.Y-a.Y != 180 || math.Abs(a.X-b.X) > 220 {
					t.Fatalf("circle at %v expanded or moved flight %v", event.Box, flight.Route)
				}
				gap := math.Abs((b.Y-a.Y)*(event.Center().X-a.X)-(b.X-a.X)*(event.Center().Y-a.Y)) / math.Hypot(b.X-a.X, b.Y-a.Y)
				if gap <= event.Width/2+(event.StrokeWidth()+flight.StrokeWidth())/2+label.PADDING {
					t.Errorf("event %v too close to %v", event.Box, flight.Route)
				}
			}
		}
	}
}

func TestFrameTitleClearsCornerBadges(t *testing.T) {
	for _, attrs := range []string{"link: https://example.org/orders", "tooltip: Check stock", "link: https://example.org/orders; tooltip: Check stock"} {
		for _, title := range []string{"Pay", "Confirm purchase", "Confirm the purchase and deduct balance"} {
			src := fmt.Sprintf("auth: %s {shape: edge-group; %s; Shop -> API: Order}", title, attrs)
			g := compile(t, src)
			finiteBounds(t, g)
			frame := obj(t, g, "auth")
			actor := obj(t, g, "API")
			if frame.TopLeft.Y-d2target.AppendixIconRadius <= actor.TopLeft.Y+actor.Height {
				t.Errorf("badge crosses actor header in %s", src)
			}
			c := d2exporter.ToConnection(messages(g)[0], nil)
			if c.GetLabelTopLeft().Y <= frame.TopLeft.Y+d2target.AppendixIconRadius {
				t.Fatalf("badge overlaps message in %s", src)
			}
			pos := label.FromString(*frame.LabelPosition)
			w, h := float64(frame.LabelDimensions.Width), float64(frame.LabelDimensions.Height)
			pt := pos.GetPointOnBox(frame.Box, label.PADDING, w, h)
			badgeLeft := frame.TopLeft.X + frame.Width - d2target.AppendixIconRadius
			if strings.Contains(attrs, ";") {
				badgeLeft -= 2 * d2target.AppendixIconRadius
			}
			if pt.X+w+label.PADDING > badgeLeft {
				t.Errorf("%s: text ends at %.1f, icons at %.1f", src, pt.X+w, badgeLeft)
			}
			if title == "Pay" && pos != label.BorderTopCenter {
				t.Errorf("short title should still fit on border: %s", src)
			}
		}
	}
}

func TestGuardLaneClearance(t *testing.T) {
	const src = `Shop.sale -> API.auth: Pay
result: Decision {
 shape: edge-group {branched: true}
 approved: Verified by the issuer {API.auth -> Shop.sale: Ship}
 failed: Declined {API.auth -> Shop.sale: Retry}
}
API.auth -> Shop.sale: Done`
	for _, tc := range []struct {
		prefix    string
		width     int64
		wantClear bool
	}{
		{"", 0, true}, {"", 400, true}, {"", 260, false}, {"horizontal-gap: 112\n", 0, true}, {"horizontal-gap: 90\n", 0, false}, {"layout.gap: 0\n", 0, false},
	} {
		g, _ := lostMessageLayout(t, tc.prefix+src, tc.width)
		left, right := obj(t, g, "Shop.sale"), obj(t, g, "API.auth")
		long, short := obj(t, g, "result.approved"), obj(t, g, "result.failed")
		clear := long.TopLeft.X >= left.TopLeft.X+left.Width+label.PADDING && long.TopLeft.X+long.Width+label.PADDING <= right.TopLeft.X
		if clear != tc.wantClear || long.TopLeft.X != short.TopLeft.X {
			t.Errorf("options %+v: guards %v, %v and bars %v, %v", tc, long.Box, short.Box, left.Box, right.Box)
		}
		if tc.prefix == "" && tc.width == 0 && right.TopLeft.X-left.TopLeft.X-left.Width != long.Width+2*label.PADDING {
			t.Error("automatic lane clearance should add only the missing amount")
		}
	}
}

func TestHiddenEventKeepsLifelineIntact(t *testing.T) {
	for _, shared := range []bool{false, true} {
		var lastY float64
		for _, opacity := range []string{"0", "0.0", "0.5", "1"} {
			src := "User -> API: Save\nAPI.hold: Wait for approval {shape: page; style.opacity: " + opacity + "}\n"
			if shared {
				src += "User.hold: {shape: page}\n"
			}
			g := compile(t, src+"API -> User: Accepted")
			y := messages(g)[1].Route[0].Y
			if lastY != 0 && lastY != y {
				t.Fatalf("opacity moved a message from y=%g to y=%g", lastY, y)
			}
			lastY = y
			for _, lane := range []string{"API", "User"} {
				segments := 0
				for _, e := range g.Edges {
					if e.Src.ID == lane && d2sequence.IsLifelineEnd(e.Dst) {
						segments++
					}
				}
				want := 1
				if (shared || lane == "API") && (opacity == "0.5" || opacity == "1") {
					want = 2
				}
				if segments != want {
					t.Fatalf("%s opacity %s shared=%v: got %d lifeline segments, want %d", lane, opacity, shared, segments, want)
				}
			}
		}
	}
}

func TestPinnedFrameTitleClearsCornerBadges(t *testing.T) {
	for _, kind := range []string{"edge-group", "actor-group"} {
		for _, anchor := range []string{"top-right", "outside-top-right", "top-left", "border-top-center", "top-center"} {
			body := "User -> API: Ship}"
			if kind == "actor-group" {
				body = "User; API}\nstage.User -> stage.API: Ship"
			}
			src := fmt.Sprintf("stage: Checkout and confirm sale {shape: %s; link: https://example.org; tooltip: Checkout; label.near: %s; %s", kind, anchor, body)
			g := compile(t, src)
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range d.Shapes {
				if s.ID != "stage" {
					continue
				}
				pos := label.FromString(s.LabelPosition)
				p := s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry()))
				tip, link, ok := s.SequenceAppendixCenters()
				const r = d2target.AppendixIconRadius
				if !ok || tip.X-link.X != 2*r || p.X+float64(s.LabelWidth) > float64(link.X-r) && p.X < float64(tip.X+r) {
					t.Fatalf("badges %v, %v cover title at %v for %s", tip, link, p, src)
				}
			}
		}
	}
}

func TestNestedGuardClearanceWithWrapping(t *testing.T) {
	const src = `User; Shop; API
User -> Shop: Send a request that needs to wrap in a narrow column
Shop.sale -> API.auth: Pay
Shop.sale.card -> API.auth.token: Sign
result: Decision {
 shape: edge-group {branched: true}
 approved: Verified by the issuer {API.auth.token -> Shop.sale.card: Ship}
 pending: Pending confirmation {API.auth.token -> Shop.sale.card: Check}
 failed: Declined {API.auth.token -> Shop.sale.card: Retry}
}
API.auth.token -> Shop.sale.card: Done
API.auth -> Shop.sale: Done`
	g, _ := lostMessageLayout(t, src, 500)
	if messages(g)[0].WrappedLabel == "" {
		t.Fatal("expected the first message to wrap")
	}
	for _, name := range []string{"result.approved", "result.pending", "result.failed"} {
		guard := obj(t, g, name)
		if guard.TopLeft.X != obj(t, g, "result.approved").TopLeft.X {
			t.Errorf("guard %s did not share left edge", name)
		}
		for _, id := range []string{"Shop.sale", "Shop.sale.card", "API.auth", "API.auth.token"} {
			if bar := obj(t, g, id); bar.Box.Overlaps(*guard.Box) {
				t.Errorf("guard %s overlaps %s (%v and %v)", name, id, guard.Box, bar.Box)
			}
		}
	}
}

func TestCornerBadgesLeaveThePreviousRowClear(t *testing.T) {
	const r = d2target.AppendixIconRadius
	for _, meta := range []string{"link: https://example.org", "tooltip: Info", "link: https://example.org; tooltip: Info"} {
		g := compile(t, fmt.Sprintf(`layout.mirrored: true
App; API: Service {%[1]s}; Log
API -> Log: Sent
API.echo: {shape: actor}
API -> Log: Check
again: {shape: sequence-diagram-checkpoint}
API.one: First {shape: page}
API.two: Second {shape: page; %[1]s}
API -> Log: Done`, meta))
		finiteBounds(t, g)
		first, second := obj(t, g, "API.one"), obj(t, g, "API.two")
		if first.TopLeft.Y+first.Height >= second.TopLeft.Y-r {
			t.Fatal("second note's badge overlaps the first note")
		}
		for i, suffix := range []string{"echo", "again", "mirror"} {
			h := obj(t, g, "API."+suffix)
			e := messages(g)[i]
			if e.Route[0].Y >= h.TopLeft.Y-r {
				t.Errorf("badge on %s covers the preceding arrow", suffix)
			}
			if suffix != "echo" && h.Center().Y != obj(t, g, "Log."+suffix).Center().Y {
				t.Errorf("badges moved a participant off the %s row", suffix)
			}
		}
		header := obj(t, g, "API")
		mirror := obj(t, g, "API.mirror")
		if header.Center().Y != obj(t, g, "App").Center().Y {
			t.Error("badges moved the opening header")
		}
		var end float64
		for _, e := range g.Edges {
			if e.Src == header && d2sequence.IsLifelineEnd(e.Dst) {
				end = max(end, e.Route[1].Y)
			}
		}
		if end != mirror.TopLeft.Y {
			t.Fatalf("lifeline stops at %g, header starts at %g", end, mirror.TopLeft.Y)
		}
	}
}

func TestPageNotesRespectTheFold(t *testing.T) {
	for _, content := range []string{"Confirm", "|md **Confirm** |", `|json {"paid":true} |`} {
		for _, anchor := range []string{"top-right", "top-center", "top-left"} {
			src := fmt.Sprintf("App -> API: Send\nAPI.status: %s {shape: page; label.near: %s}\nAPI -> App: Done", content, anchor)
			g := compile(t, src)
			d, err := d2exporter.Export(t.Context(), g, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range d.Shapes {
				if s.SequenceRole != "note" {
					continue
				}
				pos := label.FromString(s.LabelPosition)
				at := s.LabelTopLeft(pos, s.LabelBox(pos, s.Geometry()))
				p := obj(t, g, "API.status").GetLabelTopLeft()
				if math.Abs(at.Y-p.Y) >= 1 || math.Abs(at.X-p.X) >= 1 {
					t.Fatalf("page label anchor changed during export: %v vs %v", at, p)
				}
				x, y := at.X-float64(s.Pos.X)+float64(s.LabelWidth), at.Y-float64(s.Pos.Y)
				if x > float64(s.Width-21) && y < 21 || y+float64(s.LabelHeight) > float64(s.Height) {
					t.Fatalf("label crosses the page fold or outline: %s, %v", src, at)
				}
				if anchor == "top-left" && x <= float64(s.Width-21) && y != label.PADDING {
					t.Fatalf("moved an already-clear caption: %s, %v", src, at)
				}
			}
		}
	}
}

func TestPinnedSequenceNameKeepsItsCorner(t *testing.T) {
	for _, anchor := range []string{"top-right", "outside-top-right", "border-top-right", "center-right", "top-center"} {
		g := compile(t, fmt.Sprintf(`layout.mirrored: true
App
API: Customer {link: https://example.org; tooltip: Account; label.near: %[1]s}
App -> API: Open
API.help: Balance {shape: page; link: https://example.org; tooltip: Status; label.near: %[1]s}
API.echo: {shape: actor}
API.s: Review {shape: rectangle; link: https://example.org; tooltip: Review; label.near: %[1]s}
API -> App: Closed`, anchor))
		d, err := d2exporter.Export(t.Context(), g, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, s := range d.Shapes {
			if s.Link == "" {
				continue
			}
			checked++
			tip, link, ok := s.SequenceAppendixCenters()
			if anchor == "top-center" && s.SequenceRole != "note" {
				if ok {
					t.Fatalf("moved an unobstructed badge on %s", s.ID)
				}
				continue
			}
			p := label.FromString(s.LabelPosition)
			at := s.LabelTopLeft(p, s.LabelBox(p, s.Geometry()))
			if !ok || link.X != s.Pos.X || float64(tip.X+d2target.AppendixIconRadius-1) > at.X {
				t.Fatalf("%s %s: badges %v %v cover the label at %v", s.ID, anchor, link, tip, at)
			}
		}
		if checked != 5 {
			t.Fatalf("checked %d linked shapes", checked)
		}
	}
}
