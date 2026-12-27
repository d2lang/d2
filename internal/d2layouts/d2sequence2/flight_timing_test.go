package sequencediagram_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2renderers/d2svg"
)

func TestSequenceFlightTiming(t *testing.T) {
	for _, gap := range []int{-160, -100, -40, -1, 0, 1} {
		for _, reverse := range []bool{false, true} {
			first, second, start, end := "DB -> App", "CDN -> App", 0, 1
			if reverse {
				first, second, start, end = "App <- DB", "App <- CDN", 1, 0
			}
			g := compile(t, fmt.Sprintf(`DB; App; CDN
%s: Fresh {vertical-gap: %d; height: 160}
%s: Cached {height: 40}
App -> CDN: Done`, first, gap, second))
			finiteBounds(t, g)
			es := messages(g)
			t0 := es[0].Route[start].Y
			early, late := es[0].Route[end].Y, es[1].Route[end].Y
			if early-t0 != 160 || es[1].Route[start].Y-early != float64(gap) || late-early != float64(gap+40) {
				t.Errorf("gap=%d reverse=%v: first %v second %v", gap, reverse, es[0].Route, es[1].Route)
			}
			if es[2].Route[0].Y < max(early, late)+46 {
				t.Errorf("automatic spacing used an earlier arrival: %v, %v, %v", early, late, es[2].Route)
			}
			for i, e := range es {
				if e.SequenceNumber != i+1 {
					t.Fatalf("send %d got number %d", i+1, e.SequenceNumber)
				}
			}
		}
	}
}

func TestSequenceFlightGroupAndActivation(t *testing.T) {
	g := compile(t, `DB; App; CDN
classes.slow: {vertical-gap: -100; height: 160}
result: Results {
  shape: edge-group
  DB -> App.load: Fresh {class: slow}
  CDN -> App.load: Cached {height: 40}
}
App.load -> CDN: Done`)
	finiteBounds(t, g)
	frame, bar := obj(t, g, "result"), obj(t, g, "App.load")
	es := messages(g)
	if bar.TopLeft.Y >= es[1].Route[1].Y || bar.TopLeft.Y <= es[0].Route[0].Y ||
		frame.TopLeft.Y+frame.Height <= es[0].Route[1].Y || es[2].Route[0].Y <= frame.TopLeft.Y+frame.Height {
		t.Fatal("activation must begin at the earliest receipt and the frame must close after both receipts")
	}
}

func TestSequenceFlightChain(t *testing.T) {
	g := compile(t, `A; B; C; D
A -> B: First {height: 160; vertical-gap: -120}
B <- C: Second {height: 80; vertical-gap: -60}
C -> D: Third {height: 20; vertical-gap: 0}
D -> C: ACK
B -> A: Done`)
	finiteBounds(t, g)
	es := messages(g)
	start := es[0].Route[0].Y
	if es[1].Route[1].Y != start+40 || es[2].Route[0].Y != start+60 ||
		es[3].Route[0].Y != start+80 || es[4].Route[0].Y <= start+160 {
		t.Fatal("explicit gaps follow the previous tip, automatic gaps wait for outstanding messages")
	}
}

func TestSequenceSelfDeletionAtReceipt(t *testing.T) {
	for _, tc := range []struct{ job, end, want string }{
		{"Client -> Worker: Job {height: 240; vertical-gap: -210}", "Worker -> Worker.delete", "Worker is deleted 178 px before"},
		{"Worker <- Client: Job {height: 240; vertical-gap: -32}", "Worker.delete <- Worker", "Worker is deleted as an incoming message arrives"},
		{"Client -> Worker.work: Job {height: 240; vertical-gap: -100}", "Worker -> Worker.delete", "Worker is deleted 68 px before"},
	} {
		src := "Client; Worker\n" + tc.job + "\n" + tc.end + ": Idle timeout"
		err := layoutError(t, src)
		var d d2ast.Error
		if !errors.As(err, &d) || d.Range.Start.Line != 3 || !strings.Contains(d.Message, tc.want) {
			t.Errorf("%s: got %v, want located deletion error %q", src, err, tc.want)
		}
	}
	for _, job := range []string{
		"Client -> Worker: Job {height: 240; vertical-gap: -31}",
		"Client -> Worker: Job {height: 240; vertical-gap: -210; width: 100; target-arrowhead.shape: cross}",
		"Client -> Server: Job {height: 240; vertical-gap: -210}",
	} {
		finiteBounds(t, compile(t, "Client; Server; Worker\n"+job+"\nWorker -> Worker.delete: Idle timeout"))
	}
}

func TestSequencePipeline(t *testing.T) {
	for _, lanes := range []string{"App; Store", "Store; App"} {
		g := compile(t, lanes+`
upload: Upload {
 shape: edge-group
 App.read -> Store.put: Part A {height: 120; vertical-gap: -46}
 Store.put <- App.read: Part B {height: 130; vertical-gap: -55}
 App.read -> Store.put: Part C {height: 135; vertical-gap: 0}
 Store.put -> App.read: Saved
}`)
		finiteBounds(t, g)
		es := messages(g)
		start := es[0].Route[0].Y
		for i, pair := range [][2]float64{{0, 120}, {204, 74}, {149, 284}, {284, 284}} {
			e := es[i]
			if e.SequenceNumber != i+1 || e.Route[0].Y != start+pair[0] || e.Route[1].Y != start+pair[1] {
				t.Errorf("%s part %d: %v, want offsets %v from %v", lanes, i, e.Route, pair, start)
			}
		}
	}
}

func TestSequencePipelineClearance(t *testing.T) {
	for _, w := range []int64{0, 260} {
		g, _ := lostMessageLayout(t, `User; Site
User -> Site: Orders list payload 1 {height: 90; vertical-gap: -20}
Site <- User: Orders list payload 2 {height: 90; vertical-gap: -20}
User -> Site: Orders list payload 3 {height: 90}
Site -> User: OK`, w)
		es := messages(g)
		if es[2].Route[1].Y-es[0].Route[0].Y != 230 || es[3].Route[0].Y <= es[2].Route[1].Y {
			t.Errorf("width %d changed delivery times", w)
		}
	}
	err := layoutError(t, `A -> B: One {height: 90; vertical-gap: -70}
A -> B: Two {height: 90; vertical-gap: -70}
A -> B: Three {height: 90}`)
	var d d2ast.Error
	if !errors.As(err, &d) || d.Range.Start.Line != 2 || !strings.Contains(d.Message, "pipelined messages overlap") {
		t.Fatalf("expected located pipeline error, got %v", err)
	}
}

func TestSequencePipelineStrokeClearance(t *testing.T) {
	for _, widths := range [][2]int{{10, 1}, {1, 10}} {
		err := layoutError(t, fmt.Sprintf(`App -> DB: First {height: 100; vertical-gap: -88; style.stroke-width: %d}
DB <- App: Second {height: 100; style.stroke-width: %d}`, widths[0], widths[1]))
		if err == nil || !strings.Contains(err.Error(), "pipelined messages overlap") {
			t.Errorf("overlapping arrowheads with widths %v: got %v", widths, err)
		}
	}
	g := compile(t, `layout.numbered: false
App -> DB: {height: 360; vertical-gap: -357; style.stroke-width: 2}
App -> DB: {height: 400; style.stroke-width: 2}`)
	finiteBounds(t, g)
	first := messages(g)[0].Route
	if first[1].X-first[0].X < 322 {
		t.Fatal("steep strokes touch at dispatch")
	}
}

func TestSequencePipelineAtEarlierReceipt(t *testing.T) {
	g := compile(t, `A -> B: Part A {height: 120; vertical-gap: -60}
A -> B: Part B {height: 120; vertical-gap: -60}
A -> B: Part C {height: 120}`)
	es := messages(g)
	if es[0].Route[1].Y != es[2].Route[0].Y {
		t.Fatal("the third send should line up with the first receipt")
	}
}

func TestSequencePipelineFitsIntermediateWrap(t *testing.T) {
	const width = 700
	g, _ := lostMessageLayout(t, `App -> Store: Payment receipt for the next batch of stock orders 1 {height: 120; vertical-gap: -20}
App -> Store: Payment receipt for the next batch of stock orders 2 {height: 120; vertical-gap: -20}
App -> Store: Payment receipt for the next batch of stock orders 3 {height: 120}`, width)
	d, err := d2exporter.Export(t.Context(), g, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w, err := d2svg.CanvasWidth(d, 24)
	if err != nil || w > width {
		t.Fatalf("two lines fit within %d px, got width %d, error %v", width, w, err)
	}
}
