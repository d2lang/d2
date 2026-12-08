package d2talalayout_test

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestSelfLoopClearsAdjacentCircleInDirectedNFA(t *testing.T) {
	dsl := `
direction: right
q0: q0 { shape: circle }
q1: q1 { shape: circle }
q2: q2 { shape: circle }
q3: q3 { shape: circle }
q4: q4 { shape: circle }
q5: q5 { shape: circle }
q6: q6 { shape: circle; style.double-border: true }

q0 -> q1: ε
q0 -> q3: ε
q1 -> q2: a
q2 -> q1: b
q2 -> q5: ε
q3 -> q4: c
q4 -> q4: c
q4 -> q5: ε
q5 -> q0: ε
q5 -> q6: d
q5 -> q6: e
`
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	_, g, err := d2lib.Compile(context.Background(), dsl, &d2lib.CompileOptions{
		Ruler:          ruler,
		Layout:         go2.Pointer("tala"),
		LayoutResolver: func(string) (d2graph.LayoutGraph, error) { return d2talalayout.DefaultLayout, nil },
		RouterResolver: func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	var loopEdge *d2graph.Edge
	for _, e := range g.Edges {
		if e.Src.AbsID() == "q4" && e.Dst.AbsID() == "q4" {
			loopEdge = e
			break
		}
	}
	if loopEdge == nil || len(loopEdge.Route) < 2 {
		t.Fatalf("missing routed self-loop on q4")
	}

	for _, obj := range g.Objects {
		if obj.AbsID() == "q4" || obj.TopLeft == nil || obj.Width <= 0 || obj.Height <= 0 {
			continue
		}
		box := geo.Box{TopLeft: obj.TopLeft, Width: obj.Width, Height: obj.Height}
		for i := 1; i < len(loopEdge.Route); i++ {
			a, b := loopEdge.Route[i-1], loopEdge.Route[i]
			if segmentIntersectsBox(box, a, b) {
				t.Fatalf("self-loop q4->q4 segment (%v -> %v) overlaps sibling %s box %+v", a, b, obj.AbsID(), box)
			}
		}
	}
}

func segmentIntersectsBox(box geo.Box, a, b *geo.Point) bool {
	if a.X == b.X && a.Y == b.Y {
		return false
	}
	low, high := 0.0, 1.0
	for _, axis := range [][4]float64{
		{a.X, b.X - a.X, box.TopLeft.X, box.TopLeft.X + box.Width},
		{a.Y, b.Y - a.Y, box.TopLeft.Y, box.TopLeft.Y + box.Height},
	} {
		start, delta, minV, maxV := axis[0], axis[1], axis[2], axis[3]
		if delta == 0 {
			if start <= minV || start >= maxV {
				return false
			}
			continue
		}
		first, last := (minV-start)/delta, (maxV-start)/delta
		if first > last {
			first, last = last, first
		}
		low, high = math.Max(low, first), math.Min(high, last)
		if low >= high {
			return false
		}
	}
	return low < high
}
