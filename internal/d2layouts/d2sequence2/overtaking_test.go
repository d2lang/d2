package sequencediagram_test

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/lib/geo"
)

func flightEnds(e *d2graph.Edge) (*geo.Point, *geo.Point) {
	if e.SrcArrow {
		return e.Route[1], e.Route[0]
	}
	return e.Route[0], e.Route[1]
}

// Check the painted label masks against the wires, including the part of
// a diagonal that passes beneath a corner rather than the label center.
func checkDeliveryRun(t *testing.T, g *d2graph.Graph, times [][2]int) {
	t.Helper()
	finiteBounds(t, g)
	es := messages(g)
	start, end := flightEnds(es[0])
	var latest float64
	for i, want := range times {
		a, b := flightEnds(es[i])
		latest = max(latest, b.Y)
		if a.X != start.X || b.X != end.X || a.Y-start.Y != float64(want[0]) || b.Y-start.Y != float64(want[1]) || es[i].SequenceNumber != i+1 {
			t.Fatalf("message %d: got %v -> %v from %v, want offsets %v in send order", i+1, a, b, start, want)
		}
		c := d2exporter.ToConnection(es[i], nil)
		p := c.GetLabelTopLeft()
		x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
		for j, e := range es {
			if j == i {
				continue
			}
			from, to := flightEnds(e)
			slope := (to.Y - from.Y) / (to.X - from.X)
			u, v := from.Y+(x-from.X)*slope, from.Y+(x+w-from.X)*slope
			pad := e.StrokeWidth() / 2 * math.Hypot(1, slope)
			if min(u, v)-pad < y+h && max(u, v)+pad > y {
				t.Errorf("caption %d overlaps wire %d", i+1, j+1)
			}
		}
		for _, e := range es[:i] {
			other := d2exporter.ToConnection(e, nil)
			q := other.GetLabelTopLeft()
			l, top, width, height := other.LabelFillBounds(math.Round(q.X), math.Round(q.Y))
			if l < x+w && x < l+width && top < y+h && y < top+height {
				t.Errorf("caption %d overlaps %q", i+1, other.Label)
			}
		}
	}
	if next := es[len(times)].Route[0].Y; next < latest+46 {
		t.Fatalf("automatic reply at %g should wait for the last receipt at %g", next, latest)
	}
}

func TestOvertakingDelivery(t *testing.T) {
	for _, order := range []string{"App; Store", "Store; App"} {
		for _, second := range []string{"App.read -> Store.put.save", "Store.put.save <- App.read"} {
			for _, height := range []int{0, 40, 70} {
				src := fmt.Sprintf(`%s
upload: Upload {
  shape: edge-group
  Store.put.save <- App.read: Slow {height: 160; vertical-gap: -100}
  %s: Fast {height: %d}
}
Store -> App: Done`, order, second, height)
				g := compile(t, src)
				checkDeliveryRun(t, g, [][2]int{{0, 160}, {60, 60 + height}})
				frame, outer, bar := obj(t, g, "upload"), obj(t, g, "Store.put"), obj(t, g, "Store.put.save")
				es := messages(g)
				_, late := flightEnds(es[0])
				_, early := flightEnds(es[1])
				if bar.TopLeft.Y >= early.Y || bar.TopLeft.Y+bar.Height <= late.Y ||
					outer.TopLeft.Y+outer.Height >= frame.TopLeft.Y+frame.Height || es[2].Route[0].Y <= frame.TopLeft.Y+frame.Height {
					t.Fatalf("receiving activation must cover both receipts inside its frame: %s", src)
				}
			}
		}
	}
}

func TestOvertakingChains(t *testing.T) {
	for _, tc := range []struct {
		source string
		times  [][2]int
	}{
		// Three diagonals intersect at the same point.
		{`App -> Store: Part A {height: 240; vertical-gap: -200}
Store <- App: Part B {height: 160; vertical-gap: -120}
App -> Store: Part C {height: 80}`, [][2]int{{0, 240}, {40, 200}, {80, 160}}},
		// The third part starts at the second receipt. The first is still live.
		{`App -> Store: Part A {height: 230; vertical-gap: -175}
Store <- App: Part B {height: 90; vertical-gap: 0}
App -> Store: Part C {height: 130}`, [][2]int{{0, 230}, {55, 145}, {145, 275}}},
		// The third part overtakes B, but A gets there first.
		{`App -> Store: Part A {height: 150; vertical-gap: -90}
App -> Store: Part B {height: 150; vertical-gap: -100}
Store <- App: Part C {height: 70}`, [][2]int{{0, 150}, {60, 210}, {110, 180}}},
		// B is already delivered, but C's caption can still cover it.
		{`Store; App
App.io -> Store.in: PartA {height: 191; vertical-gap: -134}
Store.in <- App.io: PartB {vertical-gap: 14}
Store.in <- App.io: PartC {height: 20}`, [][2]int{{0, 191}, {57, 57}, {71, 91}}},
		// C passes B just after A arrives. A is outside the active pair.
		{`Store; App
App -> Store: PartA {height: 100; vertical-gap: -31}
App -> Store: PartB {height: 210; vertical-gap: -169}
Store <- App: PartC {height: 20}`, [][2]int{{0, 100}, {69, 279}, {110, 130}}},
		// C's caption moves below its wire. Leave space for D's above it.
		{`App -> Store: PartA {height: 297; vertical-gap: -211}
App -> Store: PartB {height: 20; vertical-gap: 14}
Store <- App: PartC {height: 20; vertical-gap: 42}
App -> Store: PartD {height: 40}`, [][2]int{{0, 297}, {86, 106}, {120, 140}, {182, 222}}},
	} {
		g := compile(t, tc.source+"\nStore -> App: Saved")
		checkDeliveryRun(t, g, tc.times)
	}
}

func TestDenseOvertakingRun(t *testing.T) {
	// All nine messages pass through one point. Separate the captions
	// by widening the lanes without spreading the sends or receipts.
	const parts = 9
	var src strings.Builder
	var times [][2]int
	for i := range parts {
		h := 100 * (parts - i)
		times = append(times, [2]int{50 * i, 50*i + h})
		fmt.Fprintf(&src, "App -> Store: Job%03d {height: %d", i, h)
		if i+1 != parts {
			fmt.Fprintf(&src, "; vertical-gap: %d", 50-h)
		}
		src.WriteString("}\n")
	}
	src.WriteString("Store -> App: Saved")
	checkDeliveryRun(t, compile(t, src.String()), times)
}

func TestOvertakingSharedReceipt(t *testing.T) {
	for _, order := range []string{"App; Store; Backup", "Backup; Store; App"} {
		g := compile(t, order+`
App -> Store.a: Slow {height: 240; vertical-gap: -180}
App -> Store.a: Fast {height: 100; vertical-gap: -40}
Backup -> Store.b: Other {height: 120}`)
		es := messages(g)
		a, b := obj(t, g, "Store.a"), obj(t, g, "Store.b")
		if es[0].Route[1].Y != es[2].Route[1].Y || (a.Center().X < b.Center().X) != (obj(t, g, "App").Center().X < obj(t, g, "Backup").Center().X) {
			t.Errorf("simultaneous arrivals must use the activation facing each sender: %s", order)
		}
	}
}

func TestReplyAtEitherReceipt(t *testing.T) {
	for _, tc := range []struct {
		gap, drop, receipt int
	}{
		{0, 150, 1}, // Reply to Fast while Slow is still in flight.
		{90, 0, 0},  // Reply as soon as Slow arrives.
	} {
		g := compile(t, fmt.Sprintf(`App -> Store: Slow {height: 220; vertical-gap: -140}
App -> Store: Fast {height: 50; vertical-gap: %d}
Store -> App: Ack {height: %d}`, tc.gap, tc.drop))
		es := messages(g)
		_, at := flightEnds(es[tc.receipt])
		a, b := flightEnds(es[2])
		if *at != *a || b.Y-a.Y != float64(tc.drop) {
			t.Errorf("reply missed receipt %d: %v, got %v -> %v", tc.receipt, at, a, b)
		}
	}
}

func TestOvertakingEndpointLabels(t *testing.T) {
	for _, order := range []string{"App; Store", "Store; App"} {
		g := compile(t, order+`
App.get -> Store.put: Slow {height: 190; vertical-gap: -120; source-arrowhead: sent; target-arrowhead: late}
Store.put <- App.get: Fast {height: 80; source-arrowhead: early; target-arrowhead: start}
Store -> App: Done`)
		checkDeliveryRun(t, g, [][2]int{{0, 190}, {70, 150}})
		c := d2exporter.ToConnection(messages(g)[1], nil)
		// In the written reverse arrow the receiving end is the source.
		if c.GetArrowheadLabelPosition(false).Y+float64(c.SrcLabel.LabelHeight) >= c.Route[0].Y ||
			c.GetArrowheadLabelPosition(true).Y <= c.Route[1].Y {
			t.Errorf("endpoint labels should face away from the crossing: %s", order)
		}
	}
}

func TestOvertakingCaptions(t *testing.T) {
	for _, tc := range []struct {
		order, anchor string
		fraction      float64
	}{
		{"App; Store", "left", .25},
		{"App; Store", "center", .5},
		{"Store; App", "center", .5},
		{"Store; App", "right", .25},
	} {
		g := compile(t, fmt.Sprintf(`%s
App -> Store: Part A {height: 160; vertical-gap: -100; label.near: outside-top-%s}
Store <- App: Part B {height: 40; label.near: outside-bottom-%s}
Store -> App: Saved`, tc.order, tc.anchor, tc.anchor))
		checkDeliveryRun(t, g, [][2]int{{0, 160}, {60, 100}})
		for i, e := range messages(g)[:2] {
			c := d2exporter.ToConnection(e, nil)
			p := c.GetLabelTopLeft()
			a, b := flightEnds(e)
			x, y := a.X+(b.X-a.X)*tc.fraction, a.Y+(b.Y-a.Y)*tc.fraction
			if math.Abs(p.X+float64(c.LabelWidth)/2-x) > 1 || (p.Y > y) != (i == 1) ||
				math.Abs(c.SequenceLabelOffsetY) > float64(c.LabelHeight) {
				t.Errorf("pinned %s caption %d detached from its message: %v", tc.anchor, i, p)
			}
		}
	}
}

func TestOvertakingFollowedByShortGap(t *testing.T) {
	// A crossing chooses its captions together. The next pair still
	// needs the ordinary short-row pass to move its endpoint labels.
	g := compile(t, `App -> Store: Slow {height: 160; vertical-gap: -100}
App -> Store: Fast {height: 40}
Store -> App: Saved {target-arrowhead: first; vertical-gap: 24}
Store -> App: Saved {target-arrowhead: second}`)
	checkDeliveryRun(t, g, [][2]int{{0, 160}, {60, 100}})
	es := messages(g)
	a, b := d2exporter.ToConnection(es[2], nil), d2exporter.ToConnection(es[3], nil)
	if b.Route[0].Y-a.Route[0].Y != 24 || a.GetArrowheadLabelPosition(true).Y+float64(a.DstLabel.LabelHeight) >= a.Route[1].Y ||
		b.GetArrowheadLabelPosition(true).Y <= b.Route[1].Y || b.GetLabelTopLeft().Y <= b.Route[0].Y {
		t.Fatal("the short replies must keep their gap with captions and tags on opposite sides")
	}
}

func TestOvertakingWrappedCaptions(t *testing.T) {
	const width = 460
	g, _ := lostMessageLayout(t, `App -> Store: Release package for network delivery {height: 230; vertical-gap: -135}
App -> Store: A faster replacement with a new checksum {height: 40}
Store -> App: Both received`, width)
	checkDeliveryRun(t, g, [][2]int{{0, 230}, {95, 135}})
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := d2svg.CanvasWidth(d, 24); err != nil || w > width {
		t.Fatalf("wrapped width %d, error %v", w, err)
	}
}

func TestOvertakingCrowdedEndpoints(t *testing.T) {
	for _, tc := range []struct {
		source string
		line   int
	}{
		{"A -> B {height: 120; vertical-gap: -119}\nB <- A {height: 40}", 2},
		{"A -> B {height: 100; vertical-gap: -70}\nB <- A {height: 60}", 2},
		{"A -> B {height: 100; vertical-gap: -20}\nB <- A {style.stroke-width: 10}", 2},
		// Both inline masks are pinned directly on the crossing.
		{"A -> B: Slow {height: 160; vertical-gap: -100; label.near: center-center}\nA -> B: Fast {height: 40; label.near: center-center}", 2},
		// Only the non-adjacent tips collide.
		{"A -> B {height: 260; vertical-gap: -210}\nA -> B {height: 100; vertical-gap: -50}\nA -> B {height: 165}", 3},
	} {
		err := layoutError(t, "layout.numbered: false\n"+tc.source)
		var located d2ast.Error
		if !errors.As(err, &located) || located.Code != "sequence-clearance" || located.Range.Start.Line != tc.line+1 || !strings.Contains(err.Error(), "arrowhead") {
			t.Errorf("expected a located clearance error for %s, got %v", tc.source, err)
		}
	}
}
