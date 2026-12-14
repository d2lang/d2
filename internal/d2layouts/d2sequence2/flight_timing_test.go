package sequencediagram_test

import (
	"fmt"
	"testing"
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
