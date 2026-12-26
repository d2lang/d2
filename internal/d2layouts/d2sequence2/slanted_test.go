package sequencediagram_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// Compare the actual label masks, including number badges and endpoint
// labels. All of these gaps and delivery times must survive reflow.
func TestMixedFlightCaptions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int64
		src   string
		gaps  []int
	}{
		{"return to pipeline", 0, `layout.numbered: tinted
App; Relay; Store
App.in -> Store: {height: 287; vertical-gap: 6; target-arrowhead: ID}
App -> Store: Reply {height: 47; vertical-gap: 3}
Store -> App: A short note {height: 248; vertical-gap: -222}
Store -> App: Reply {height: 246}`, []int{6, 3, -222}},
		{"number and endpoint", 0, `layout.numbered: inline
App; Relay; Store
App -> Store: A short note {height: 6; vertical-gap: 10; target-arrowhead: ID}
App.in -> Store: x {height: 8; vertical-gap: 5}
App -> Store: x {height: 22}`, []int{10, 5}},
		{"adjacent endpoint labels", 0, `layout.numbered: filled
App; Relay; Store
App -> Store: Reply {height: 14; vertical-gap: 2; style.stroke-dash: 3; target-arrowhead: ID}
App -> Store.out: {height: 22; vertical-gap: 3; target-arrowhead: ID}
App -> Store: x {height: 171; style.stroke-width: 2}`, []int{2, 3}},
		{"short horizontal turn", 0, `layout.numbered: filled
App; Relay; Store
App -> Store: {height: 10; vertical-gap: 21}
App -> Store: A short note {height: 0; vertical-gap: 7}
Store -> App: x {height: 38; vertical-gap: 24; style.stroke-width: 7}
App -> Store: Reply {height: 0; label.near: outside-top-right}`, []int{21, 7, 24}},
		{"fit across activation", 235, `layout.numbered: false
App; Relay; Store
App -> Store: Confirmed {height: 1; vertical-gap: 21; target-arrowhead: ID}
App -> Store: Send new request {height: 19; vertical-gap: 18}
App.in -> Store: Send new request {height: 11; vertical-gap: 19; style.stroke-width: 6; style.stroke-dash: 3}
App -> Store: Reply {height: 11; vertical-gap: 28}
App -> Relay: Confirmed {height: 4}`, []int{21, 18, 19, 28}},
		{"reversed arrow", 0, `layout.numbered: tinted
App; Relay; Store
App -> Store: Send new request {height: 6; vertical-gap: 19}
Store <- App: Reply {height: 32; vertical-gap: 13}
App -> Store: x {height: 1; vertical-gap: 16; style.stroke-width: 2}
Store <- App: A short note {height: 8; vertical-gap: 15}
Store -> App: {height: 8; vertical-gap: 10}
App -> Relay: Send new request {height: 39; vertical-gap: 38; style.stroke-width: 5}
App -> Store: Send new request {height: 20; vertical-gap: 41; style.stroke-dash: 3; label.near: outside-top-right}
App.in -> Store: x {height: 39}`, []int{19, 13, 16, 15, 10, 38, 41}},
		{"same wire label and endpoint", 0, `layout.numbered: tinted
App; Relay; Store
App -> Store: A short note {height: 9; vertical-gap: 38; style.stroke-dash: 3; label.near: outside-bottom-center}
App -> Store: Reply {height: 0; vertical-gap: 7; target-arrowhead: ID}
App -> Store: Confirmed {height: 40}`, []int{38, 7}},
		{"another activation before the reply", 0, `layout.numbered: filled
App; Relay; Store
App -> Store.out: Confirmed {height: 0; vertical-gap: 10; style.stroke-dash: 3}
App -> Store: x {height: 35; vertical-gap: 14}
App -> Store.out: Confirmed {height: 6; vertical-gap: 9; style.stroke-width: 3; style.stroke-dash: 3}
Store -> App: Confirmed {height: 3; vertical-gap: 40}
App -> Store: Confirmed {height: 1}`, []int{10, 14, 9, 40}},
		{"pinned across an endpoint", 0, `layout.numbered: inline
App; Relay; Store
App -> Store: A short note {height: 13; vertical-gap: 18; style.stroke-width: 6; label.near: outside-bottom-center}
App -> Relay: x {height: 0; vertical-gap: 25; style.stroke-dash: 3; target-arrowhead: ID}
App.in -> Store: Reply {height: 30; label.near: outside-top-right}`, []int{18, 25}},
		{"distinct pinned anchors", 0, `layout.numbered: false
App; Relay; Store
App -> Store: {height: 6; vertical-gap: 28; style.stroke-dash: 3; label.near: outside-top-left}
App -> Relay: A short note {height: 12; vertical-gap: 7; style.stroke-width: 2; label.near: outside-bottom-center; target-arrowhead: ID}
App -> Store: A short note {height: 21; label.near: outside-top-left}`, []int{28, 7}},
		{"concurrent sends", 0, `layout.numbered: inline
App; Relay; Store
App -> Store: Confirmed {height: 273; vertical-gap: -203; style.stroke-dash: 3}
Store -> App: {height: 47; vertical-gap: 4; style.stroke-dash: 3}
App -> Store: Send new request {height: 176; vertical-gap: -135; style.stroke-dash: 3}
App -> Store: x {height: 183; vertical-gap: -10; style.stroke-dash: 3}
App -> Store: {height: 123; label.near: outside-top-left}`, []int{-203, 4, -135, -10}},
		{"crossing with tag", 0, `layout.numbered: filled
App; Relay; Store
App -> Store: x {height: 71; vertical-gap: -64}
Store -> App: A short note {height: 90; vertical-gap: -44; style.stroke-width: 6; target-arrowhead: ID}
App -> Store: Reply {height: 183; vertical-gap: -126}
Store -> App: x {height: 296}`, []int{-64, -44, -126}},
		{"fractional turn clearance", 0, `layout.numbered: filled
App; Relay; Store
App -> Store: Reply {height: 12; vertical-gap: 10; style.stroke-dash: 3}
App -> Store: Confirmed {height: 16; vertical-gap: 15}
Store -> App: Confirmed {height: 8; vertical-gap: 14; style.stroke-width: 7}
App -> Store.out: x {height: 27; style.stroke-width: 2}`, []int{10, 15, 14}},
		{"inline caption and own endpoint label", 1124, `layout.numbered: false
App; Relay; Store
App -> Store: Send new request {height: 9; vertical-gap: 6}
Store <- App:  {height: 11; vertical-gap: 30}
Store <- App: A short note {height: 12; vertical-gap: 14}
App.in -> Store: x {height: 9; vertical-gap: 6}
App -> Relay: A short note {height: 0; vertical-gap: 29; style.stroke-dash: 3; target-arrowhead: ID}
Store <- App: x {height: 41; vertical-gap: 35}
App -> Store: Reply {height: 20; style.stroke-width: 6}`, []int{6, 30, 14, 6, 29, 35}},
		{"wrapped neighbor with endpoint label", 412, `layout.numbered: false
App; Relay; Store
App -> Store:  {height: 2; vertical-gap: 15; style.stroke-dash: 3}
App -> Relay: A short note {height: 34; vertical-gap: 23; style.stroke-width: 4; target-arrowhead: ID}
App.in -> Store: A short note {height: 10; vertical-gap: 8}
App -> Store: Reply {height: 1; vertical-gap: 9; style.stroke-width: 3; target-arrowhead: ID}
App.in -> Store: Send new request {height: 29; vertical-gap: 16}
App -> Store:  {height: 34}`, []int{15, 23, 8, 9, 16}},
		{"pinned captions on overlapping replies", 912, `layout.numbered: tinted
App; Relay; Store
App -> Store:  {height: 25; vertical-gap: 8; style.stroke-dash: 3}
App -> Store: A short note {height: 36; vertical-gap: -12; style.stroke-dash: 3}
App -> Store: Send new request {height: 121; vertical-gap: 1; style.stroke-dash: 3; target-arrowhead: ID}
Store -> App: Send new request {height: 61; vertical-gap: -3; label.near: center-center}
Store -> App: Send new request {height: 102; vertical-gap: -36; label.near: outside-top-right}
App -> Store: Reply {height: 88; vertical-gap: -79}
App -> Store: x {height: 260; vertical-gap: -115; style.stroke-width: 6; target-arrowhead: ID}
Store -> App: Send new request {height: 83}`, []int{8, -12, 1, -3, -36, -79, -115}},
		{"caption between tight horizontal sends", 0, `layout.numbered: tinted
App; Relay; Store
App -> Store: {height: 12; vertical-gap: 41; style.stroke-width: 3}
App -> Relay: {height: 0; vertical-gap: 26}
App.in -> Store: Send new request {height: 0; vertical-gap: 7}
App.in -> Store: Send new request {height: 0; vertical-gap: 11}
App -> Store: Send new request {height: 17; vertical-gap: 6; style.stroke-width: 3}
App -> Store: A short note {height: 25; vertical-gap: 30; style.stroke-width: 6}
App -> Store.out: Send new request {height: 19; vertical-gap: 28}
Store -> App: A short note {height: 16; style.stroke-width: 7; label.near: outside-bottom-center}`, []int{41, 26, 7, 11, 6, 30, 28}},
		{"endpoint tags in a mixed run", 0, `layout.numbered: inline
App; Relay; Store
App -> Relay: Send new request {height: 8; vertical-gap: 30}
App.in -> Store: x {height: 15; vertical-gap: 41; target-arrowhead: ID}
App -> Store: A short note {height: 17; vertical-gap: 25; target-arrowhead: ID}
App -> Store: Send new request {height: 10; vertical-gap: 8; style.stroke-dash: 3; target-arrowhead: ID}
App -> Store: Send new request {height: 41; vertical-gap: 24; target-arrowhead: ID}
Store -> App: Send new request {height: 35}`, []int{30, 41, 25, 8, 24}},
		{"badge beside a pinned caption", 441, `layout.numbered: tinted
App; Relay; Store
App.in -> Store: x {height: 9; vertical-gap: 7}
App -> Relay: {height: 8; vertical-gap: 7}
App -> Store: Send new request {height: 22; style.stroke-width: 3; label.near: outside-top-left}`, []int{7, 7}},
		{"opposing endpoint docks", 0, `layout.numbered: inline
App; Relay; Store
App -> Store: Send new request {height: 41; vertical-gap: 18}
App -> Store: x {height: 41; vertical-gap: 24}
App -> Store: Reply {height: 19; vertical-gap: 20}
App -> Store.out: {height: 0; vertical-gap: 19; target-arrowhead: ID}
App -> Store: {height: 2; vertical-gap: 35; target-arrowhead: ID}
App -> Store: A short note {height: 17}`, []int{18, 24, 20, 19, 35}},
		{"caption blocking the other dock", 0, `layout.numbered: tinted
App; Relay; Store
App -> Store: Confirmed {height: 34; vertical-gap: 22; target-arrowhead: ID}
App -> Store: Reply {height: 29; vertical-gap: 27; style.stroke-width: 4; target-arrowhead: ID}
App -> Relay: x {height: 9; vertical-gap: 15; style.stroke-width: 7}
App -> Store: {height: 1; vertical-gap: 26; style.stroke-dash: 3; target-arrowhead: ID}
App.in -> Store: Send new request {height: 5}`, []int{22, 27, 15, 26}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, warnings := lostMessageLayout(t, tc.src, tc.width)
			for _, w := range warnings {
				if w.Code == "sequence-label-overlap" {
					t.Fatalf("discarded placement produced a warning: %v", w)
				}
			}
			edges := messages(g)
			if len(edges) != len(tc.gaps)+1 {
				t.Fatalf("got %d messages", len(edges))
			}
			var labels []*geo.Box
			check := func(i int, box *geo.Box) {
				t.Helper()
				for _, other := range labels {
					if box.Overlaps(*other) {
						t.Errorf("label of message %d at %v (%gx%g) covers label at %v (%gx%g)", i+1, box.TopLeft, box.Width, box.Height, other.TopLeft, other.Width, other.Height)
					}
				}
				labels = append(labels, box)
			}
			for i, e := range edges {
				if i > 0 {
					_, a := flightEnds(edges[i-1])
					b, _ := flightEnds(e)
					if got := b.Y - a.Y; math.Abs(got-float64(tc.gaps[i-1])) > .01 {
						t.Errorf("gap before message %d is %g, want %d", i+1, got, tc.gaps[i-1])
					}
				}
				c := d2exporter.ToConnection(e, nil)
				if c.HasLabel() {
					p := c.GetLabelTopLeft()
					x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
					check(i, geo.NewBox(geo.NewPoint(x, y), w, h))
				}
				for k, tag := range []*d2target.Text{c.SrcLabel, c.DstLabel} {
					if tag != nil {
						check(i, geo.NewBox(c.GetArrowheadLabelPosition(k == 1), float64(tag.LabelWidth), float64(tag.LabelHeight)))
					}
				}
			}
		})
	}
}

func TestTimedActivationsKeepMasksClear(t *testing.T) {
	// Enough rows to use the indexes for both the activation bars and
	// the moving captions. Consecutive activations overlap by eight pixels.
	var src strings.Builder
	src.WriteString("layout.numbered: paired\n")
	for i := 0; i < 64; i++ {
		fmt.Fprintf(&src, "App -> API.job%d: Read step %d {height: 8; vertical-gap: 16}\n", i, i)
	}
	g := compile(t, src.String())
	finiteBounds(t, g)
	var masks []*geo.Box
	edges := messages(g)
	if len(edges) != 64 {
		t.Fatalf("got %d edges", len(edges))
	}
	for i, e := range edges {
		if i > 0 && e.Route[0].Y-edges[0].Route[0].Y != float64(24*i) {
			t.Fatalf("message %d moved from its scheduled time", i)
		}
		c := d2exporter.ToConnection(e, nil)
		p := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		box := geo.NewBox(geo.NewPoint(x, y), w, h)
		for j, other := range masks {
			if box.Overlaps(*other) {
				t.Fatalf("caption %d overlaps caption %d", i, j)
			}
		}
		masks = append(masks, box)
	}
}

func TestShortLegClearsPinnedReply(t *testing.T) {
	g := compile(t, `layout.numbered: tinted
App; Relay; Store
App -> Store: Send new request {height: 32; vertical-gap: 12}
App -> Store: x {height: 5; vertical-gap: 41; style.stroke-dash: 3}
Store -> App: Reply {height: 11; vertical-gap: 13}
App -> Relay: Send new request {height: 30; vertical-gap: 14}
Store -> App: x {height: 22; vertical-gap: 39; style.stroke-width: 7; label.near: outside-top-right}
App.in -> Store: Confirmed {height: 34; vertical-gap: 38}
App.in -> Store: x {height: 25}`)
	edges := messages(g)
	_, tip := flightEnds(edges[3])
	c := d2exporter.ToConnection(edges[4], nil)
	if p := c.GetLabelTopLeft(); p.X <= tip.X {
		t.Fatalf("pinned caption at %v overlaps the preceding tip at %v", p, tip)
	}
}

func TestEndpointBetweenCloseStrokes(t *testing.T) {
	g := compile(t, `layout.numbered: filled
App; Relay; Store
App -> Store: Send new request {height: 17; vertical-gap: 21; style.stroke-width: 6; style.stroke-dash: 3}
App -> Store: Send new request {height: 12; vertical-gap: 23; target-arrowhead: ID}
App -> Store.out: Reply {height: 16}`)
	edges := messages(g)
	c := d2exporter.ToConnection(edges[1], nil)
	p := c.GetArrowheadLabelPosition(true)
	_, arrival := flightEnds(edges[1])
	_, reply := flightEnds(edges[2])
	if p.Y < arrival.Y || p.Y+float64(c.DstLabel.LabelHeight) > reply.Y {
		t.Fatalf("endpoint tag at %v must fit between arrivals %v and %v", p, arrival, reply)
	}
}

func TestPackedReplyClearsActor(t *testing.T) {
	g := compile(t, `layout.numbered: false
App; Relay; Store
Store -> App: {height: 12; vertical-gap: 7; style.stroke-dash: 3}
Store -> App: A short note {height: 30; vertical-gap: 11; target-arrowhead: ID}
App -> Store: x {height: 21; vertical-gap: 38; label.near: outside-top-left}
App -> Store: x {height: 31; vertical-gap: 35}
App -> Relay: A short note {height: 17; vertical-gap: 7; style.stroke-width: 8}
Store <- App: x {height: 35; vertical-gap: 36}
App.in -> Store: Reply {height: 31; style.stroke-width: 2}`)
	actor := obj(t, g, "Relay")
	c := d2exporter.ToConnection(messages(g)[1], nil)
	if p := c.GetLabelTopLeft(); p.Y < actor.TopLeft.Y+actor.Height {
		t.Fatalf("caption at %v intrudes into header ending at %v", p, actor.TopLeft.Y+actor.Height)
	}
}

func TestTimedLabelWarning(t *testing.T) {
	const script = `layout.numbered: tinted
App; Relay; Store
Store -> App: {height: 18; vertical-gap: 8; style.stroke-dash: 3}
App -> Store: Send request {height: 10; vertical-gap: 7; label.near: outside-bottom-center}
App -> Store: Confirm order {height: 23; label.near: center-center}
Store -> App: Ready {height: 13}`
	for _, width := range []int64{0, 310, 950} {
		g, warnings := lostMessageLayout(t, script, width)
		if len(messages(g)) != 4 || len(warnings) != 1 || warnings[0].Code != "sequence-label-overlap" || warnings[0].Range.Start.Line != 5 || !strings.Contains(warnings[0].Message, "vertical-gap") {
			t.Fatalf("width %d: expected one warning on the second pinned message, got %+v", width, warnings)
		}
		spaced := strings.Replace(script, "vertical-gap: 7;", "vertical-gap: 46;", 1)
		if _, warnings = lostMessageLayout(t, spaced, width); len(warnings) > 0 {
			t.Fatalf("width %d: unexpected warning after adding room: %v", width, warnings)
		}
	}
}
