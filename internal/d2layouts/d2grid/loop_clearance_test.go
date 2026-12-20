package d2grid

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// A bend exactly on a face has no room for a terminal segment.
// Tracing it from the opposite face would run through the cell.
func TestGridBendOnFace(t *testing.T) {
	a := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(10, 20), 80, 60)}
	b := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(110, 120), 80, 60)}
	e := &d2graph.Edge{Src: a, Dst: b, DstArrow: true}
	plan := loopPlan{objects: []*d2graph.Object{a, b}}
	for _, v := range []struct {
		x, y       float64
		horizontal bool
	}{{10, 50, true}, {90, 50, true}, {50, 20, false}, {50, 80, false}} {
		bend := geo.NewPoint(v.x, v.y)
		if p := plan.cornerPort(e, a, bend, v.horizontal, 6, nil, nil); p != nil {
			t.Errorf("bend at %v reaches the opposite face at %v", bend, p)
		}
	}
}

// A thin row can take one straight link, but not both. The failed
// trial must leave the original bend and its backing slice alone.
func TestGridPairWithoutRoom(t *testing.T) {
	a := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(0, 0), 40, 14)}
	b := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(190, 0), 40, 14)}
	e := &d2graph.Edge{Src: a, Dst: b, SrcArrow: true, DstArrow: true, Route: geo.Route{geo.NewPoint(40, 7), geo.NewPoint(190, 7)}}
	o := &d2graph.Edge{Src: b, Dst: a, SrcArrow: true, DstArrow: true, Route: geo.Route{geo.NewPoint(190, 7), geo.NewPoint(160, 7), geo.NewPoint(160, 5), geo.NewPoint(40, 5)}}
	plan := loopPlan{inner: geo.NewBox(geo.NewPoint(0, 0), 230, 23), objects: []*d2graph.Object{a, b}, edges: []*d2graph.Edge{e, o}, final: true}
	before := geo.Points(o.Route).ToString()
	if plan.pairedOpening(e, geo.NewBox(geo.NewPoint(90, 12), 40, 11), false) || before != geo.Points(o.Route).ToString() {
		t.Errorf("failed trial changed %s to %s", before, geo.Points(o.Route).ToString())
	}
	if plan.portsTested == 0 || plan.portsTested > maxPortTrials {
		t.Errorf("unexpected number of port trials %d", plan.portsTested)
	}
}

// A trial should reserve exactly the background that will be painted,
// even when rounding one or both corners extends the route.
func TestGridCaptionOnRoundedPort(t *testing.T) {
	panel := geo.NewBox(geo.NewPoint(0, 0), 400, 400)
	for _, radius := range []string{"0", "3", "8", "14", "40", "100"} {
		a := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(10, 30), 100, 80)}
		b := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(240, 270), 88, 70)}
		a.Style.BorderRadius = &d2graph.Scalar{Value: radius}
		b.Style.BorderRadius = &d2graph.Scalar{Value: "24"}
		for _, side := range []label.Position{label.InsideMiddleCenter, label.UnlockedTop} {
			e := &d2graph.Edge{
				Src: a, Dst: b, DstArrow: true,
				LabelPosition: new(side.String()), LabelPercentage: new(.31),
				Route: geo.Route{{X: 110, Y: 31}, {X: 156, Y: 31}, {X: 156, Y: 322}, {X: 240, Y: 322}},
			}
			e.Label.Value = "serve"
			e.LabelDimensions.Width, e.LabelDimensions.Height = 54, 17
			edges := []*d2graph.Edge{e}
			m := routeLabels(edges, 1)[0]
			trial := m.place(panel, []geo.Box{m.original}, nil, edges)
			if trial.TopLeft == nil {
				t.Fatal("no alternative for the blocked label")
			}
			m.apply(trial)
			painted := routeLabels(edges, 1)[0].original
			if !trial.TopLeft.Equals(painted.TopLeft) {
				t.Errorf("radius %s, %s: reserved %v but painted %v", radius, side, trial.TopLeft, painted.TopLeft)
			}
		}
	}
}

// Even a square corner exports fractional coordinates at lower precision.
// A move accepted without another clearance check must leave the
// painted caption exactly where it was.
func TestGridCaptionAtMovingBend(t *testing.T) {
	e := &d2graph.Edge{
		Src:           &d2graph.Object{Box: geo.NewBox(geo.NewPoint(10, 30), 100, 80)},
		Dst:           &d2graph.Object{Box: geo.NewBox(geo.NewPoint(240, 270), 88, 70)},
		DstArrow:      true,
		LabelPosition: new(label.OutsideTopCenter.String()),
		Route:         geo.Route{{X: 110, Y: 30.01}, {X: 156, Y: 30.01}, {X: 156, Y: 339.99}, {X: 240, Y: 339.99}},
	}
	e.Src.Style.BorderRadius = &d2graph.Scalar{Value: "0"}
	e.Dst.Style.BorderRadius = e.Src.Style.BorderRadius
	e.Label.Value = "serve"
	e.LabelDimensions.Width, e.LabelDimensions.Height = 54, 17
	edges := []*d2graph.Edge{e}
	old := routeLabels(edges, 1)[0].original
	trial := geo.Route{e.Route[0], e.Route[1], {X: 156, Y: 335.99}, {X: 240, Y: 335.99}}
	if !anchorLoopCaption(e, trial, 3) {
		if e.LabelPercentage != nil || *e.LabelPosition != label.OutsideTopCenter.String() {
			t.Error("rejected turn changed the label")
		}
		return
	}
	e.Route = trial
	if got := routeLabels(edges, 1)[0].original; !old.TopLeft.Equals(got.TopLeft) {
		t.Errorf("moving the turn shifted the caption from %v to %v", old.TopLeft, got.TopLeft)
	}
}

// Exercise the full search on a panel with no space for the label.
func BenchmarkGridBlockedCaption(b *testing.B) {
	e := &d2graph.Edge{
		Src: &d2graph.Object{Box: geo.NewBox(geo.NewPoint(0, 0), 80, 50)},
		Dst: &d2graph.Object{Box: geo.NewBox(geo.NewPoint(220, 250), 80, 50)},
		Route: geo.Route{
			geo.NewPoint(40, 50), geo.NewPoint(40, 160), geo.NewPoint(260, 160), geo.NewPoint(260, 250),
		},
	}
	e.Label.Value = "reserve"
	e.LabelDimensions.Width, e.LabelDimensions.Height = 60, 17
	e.LabelPosition = new(label.UnlockedTop.String())
	e.LabelPercentage = new(0.5)
	panel := geo.NewBox(geo.NewPoint(0, 0), 300, 300)
	occupied := []geo.Box{*panel}
	edges := []*d2graph.Edge{e}
	b.ReportAllocs()
	for b.Loop() {
		m := captionMove{edge: e}
		if m.place(panel, occupied, nil, edges).TopLeft != nil {
			b.Fatal("caption overlaps the obstruction")
		}
	}
}

func TestGridSlideAcrossDiagonal(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b *geo.Point
		want bool
	}{
		{"same crossing", geo.NewPoint(30, -40), geo.NewPoint(130, 60), true},
		{"shared port", geo.NewPoint(0, 0), geo.NewPoint(80, 80), false},
		{"new crossing", geo.NewPoint(20, 8), geo.NewPoint(120, 80), false},
		{"near new port", geo.NewPoint(80, -30), geo.NewPoint(-20, 50), false},
		{"near bend", geo.NewPoint(48, -40), geo.NewPoint(96, 29), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &d2graph.Edge{Route: geo.Route{geo.NewPoint(0, 0), geo.NewPoint(160, 0)}}
			other := &d2graph.Edge{Route: geo.Route{tc.a, tc.b}}
			a, b := geo.NewPoint(0, 24), geo.NewPoint(160, 24)
			got := sweepEmpty(e, []*d2graph.Edge{e, other}, loopStrip(e.Route[0], b, 1), *a, *b, false)
			if got != tc.want {
				t.Errorf("can move lane = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("bend in other connection", func(t *testing.T) {
		e := &d2graph.Edge{Route: geo.Route{geo.NewPoint(0, 0), geo.NewPoint(160, 0)}}
		bent := &d2graph.Edge{Route: geo.Route{geo.NewPoint(0, -40), geo.NewPoint(30, -40), geo.NewPoint(130, 60)}}
		a, b := geo.NewPoint(0, 24), geo.NewPoint(160, 24)
		if sweepEmpty(e, []*d2graph.Edge{e, bent}, loopStrip(e.Route[0], b, 1), *a, *b, false) {
			t.Error("kept a crossing with the last leg of a turned connection")
		}
	})
}
func TestGridLoopReservations(t *testing.T) {
	for _, mode := range []string{"available", "projected ports", "fixed path", "marker", "table", "curve", "waypoints", "missing route", "fixed label", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			g := mapGraph(t, "layout: grid {columns: 1}\na;b\nb -> b\na -> b")
			gd := gridDiagram{objects: g.Objects, rows: 2, columns: 1, rowDirected: true}
			g.Objects[0].TopLeft = geo.NewPoint(0, 0)
			g.Objects[1].TopLeft = geo.NewPoint(0, 200)
			loop, wire := g.Edges[0], g.Edges[1]
			ctx := t.Context()
			switch mode {
			case "projected ports":
				ctx = (&PortLayout{}).WithContext(ctx)
			case "fixed path":
				wire.Route = geo.Route{{X: 20, Y: 40}, {X: 20, Y: 200}}
			case "marker":
				wire.DstArrowhead = &d2graph.Attributes{}
			case "table":
				wire.SrcTableColumnIndex = new(int)
			case "fixed label":
				loop.Attributes.LabelPosition = &d2graph.Scalar{Value: "outside-top-center"}
			}
			calls := 0
			route := func(_ context.Context, _ *d2graph.Graph, selected []*d2graph.Edge) error {
				calls++
				if len(selected) != 1 {
					t.Fatalf("expected separate routing passes, got %d links", len(selected))
				}
				if selected[0] == loop {
					loop.Route = geo.Route{{X: 0, Y: 210}, {X: -30, Y: 210}, {X: -30, Y: 170}, {X: 20, Y: 170}, {X: 20, Y: 200}}
					return nil
				}
				if mode == "missing route" {
					return nil
				}
				wire.Route = geo.Route{{X: 20, Y: 40}, {X: 20, Y: 200}}
				switch mode {
				case "curve":
					wire.IsCurve = true
				case "waypoints":
					for range 1024 {
						wire.Route = append(wire.Route, wire.Route[1])
					}
				case "blocked":
					wire.Route = geo.Route{{X: 20, Y: 40}, {X: 0, Y: 40}, {X: 0, Y: 190}, {X: 80, Y: 190}, {X: 80, Y: 196}, {X: 20, Y: 196}, {X: 20, Y: 200}}
				}
				return nil
			}
			if err := gd.routeCells(ctx, g, g.Edges, route); err != nil {
				t.Fatal(err)
			}
			if calls != 2 || len(g.Edges) != 2 {
				t.Fatalf("got %d passes and %d edges", calls, len(g.Edges))
			}
			tip, elbow := loop.Route[4], loop.Route[3]
			moved := tip.X != 20
			if tip.X != elbow.X || tip.Y != 200 || elbow.Y != 170 || moved != (mode == "available") {
				t.Errorf("unexpected loop attachment at %v, turn %v", tip, elbow)
			}
			if len(wire.Route) > 0 && wire.Route[len(wire.Route)-1].X != 20 {
				t.Error("moved the reserved arrival")
			}
		})
	}
}

// A segment can lie entirely inside the extension of a loop, without
// intersecting any of its borders. Keep even that short run free.
func TestGridLoopCollinearTurn(t *testing.T) {
	g := mapGraph(t, "layout: grid {columns: 2}\na;b\na -> a\nb -> a")
	loop, wire := g.Edges[0], g.Edges[1]
	loop.Route = geo.Route{{X: 0, Y: 10}, {X: -30, Y: 10}, {X: -30, Y: -30}, {X: 20, Y: -30}, {X: 20, Y: 0}}
	wire.Route = geo.Route{{X: 30, Y: -30}, {X: 36, Y: -30}}
	plan := loopPlan{edges: g.Edges, final: true}
	turn := tipTurn{node: loop.Src, old: loop.Route[3], next: loop.Route[2]}
	if plan.clear(loop, geo.NewPoint(50, 0), geo.NewPoint(50, -30), turn, 6) {
		t.Fatal("extended loop would cover a wire")
	}
	if !plan.clear(loop, geo.NewPoint(6, 0), geo.NewPoint(6, -30), turn, 6) {
		t.Fatal("shortening the loop should leave the wire clear")
	}

	// Sharing a bend allows a move away from an existing segment,
	// never an extension over the top of it.
	wire.Route = geo.Route{{X: 60, Y: -30}, {X: 20, Y: -30}, {X: 20, Y: 0}}
	if !plan.clear(loop, geo.NewPoint(6, 0), geo.NewPoint(6, -30), turn, 6) {
		t.Fatal("the shared bend prevented the two arrivals from separating")
	}
	if plan.clear(loop, geo.NewPoint(50, 0), geo.NewPoint(50, -30), turn, 6) {
		t.Fatal("the two routes would overlap along the extension")
	}
}

func TestGridDistantOvalPorts(t *testing.T) {
	g := mapGraph(t, "layout: grid {columns: 1}\nnode.shape: oval")
	n := g.Objects[0]
	for _, offset := range []float64{0, 1e8, -1e8} {
		n.Box = geo.NewBox(geo.NewPoint(offset+3, offset+7), 50, 30)
		for _, horizontal := range []bool{true, false} {
			want, from := geo.Point{X: offset + 53, Y: offset + 22}, geo.Point{X: offset + 100, Y: offset + 22}
			if !horizontal {
				want, from = geo.Point{X: offset + 28, Y: offset + 37}, geo.Point{X: offset + 28, Y: offset + 100}
			}
			pt := slideHit(n, want.Copy(), &from, horizontal)
			if pt == nil || *pt != want {
				t.Errorf("from %v got %v, want %v", from, pt, want)
			}
		}
	}
}

// Two incoming paths almost share a lane. Separating their tips can
// turn a junction into a crossing if the other lane lies just in front.
func TestGridFinalHalfPixelLane(t *testing.T) {
	turn := tipTurn{old: geo.NewPoint(40, 40)}
	tip, bend := geo.NewPoint(20, 0), geo.NewPoint(20, 40)
	marker := geo.Box{TopLeft: geo.NewPoint(14, 0), Width: 12, Height: 12}
	for _, y := range []float64{39.5, 40, 40.5} {
		lane := geo.Segment{Start: geo.NewPoint(0, y), End: geo.NewPoint(40, y)}
		if turn.preservesCrossing(lane, tip, bend, marker, true, false, true) != (y >= 40) {
			t.Errorf("unexpected crossing check on lane at %v", y)
		}
	}
}

func oppositeCalls(replyWidth int) loopPlan {
	a := &d2graph.Object{ID: "a", Box: geo.NewBox(geo.NewPoint(0, 0), 70, 120)}
	b := &d2graph.Object{ID: "b", Box: geo.NewBox(geo.NewPoint(240, 0), 70, 120)}
	e := &d2graph.Edge{Src: a, Dst: b, DstArrow: true, Route: geo.Route{{X: 70, Y: 50}, {X: 240, Y: 50}}, LabelPosition: new(label.UnlockedMiddle.String())}
	o := &d2graph.Edge{Src: b, Dst: a, DstArrow: true, Route: geo.Route{{X: 240, Y: 52}, {X: 70, Y: 52}}, LabelPosition: new(label.UnlockedTop.String())}
	e.Label.Value = "read"
	e.LabelDimensions.Width, e.LabelDimensions.Height = 35, 17
	o.Label.Value = "query result"
	o.LabelDimensions.Width, o.LabelDimensions.Height = replyWidth, 17
	return loopPlan{inner: geo.NewBox(geo.NewPoint(0, 0), 310, 120), objects: []*d2graph.Object{a, b}, edges: []*d2graph.Edge{e, o}, final: true}
}

// The first caption fits, but the return label is wider than the
// entire panel. A failed pair search must leave both edges alone.
func TestGridFailedParallelLabels(t *testing.T) {
	plan := oppositeCalls(500)
	e, o := plan.edges[0], plan.edges[1]
	routes := []string{geo.Points(e.Route).ToString(), geo.Points(o.Route).ToString()}
	positions := []*string{e.LabelPosition, o.LabelPosition}
	if plan.spreadPair(e, o, 6) {
		t.Fatal("accepted an oversized label")
	}
	if plan.portsTested == 0 || plan.portsTested > maxPortTrials || plan.searches < 2 || plan.searches > 64 {
		t.Fatalf("unexpected trial counts: %d routes, %d captions", plan.portsTested, plan.searches)
	}
	for i, edge := range plan.edges {
		if geo.Points(edge.Route).ToString() != routes[i] || edge.LabelPercentage != nil || edge.LabelPosition != positions[i] {
			t.Errorf("failed placement changed edge %d", i)
		}
	}
}

// The return call needs the reverse order of the same two faces.
func TestGridOppositeParallelCalls(t *testing.T) {
	p := oppositeCalls(70)
	e, o := p.edges[0], p.edges[1]
	if !p.spreadPair(e, o, 6) {
		t.Fatal("could not place two calls on an open face")
	}
	if e.Route[0].X != 70 || e.Route[1].X != 240 || o.Route[0].X != 240 || o.Route[1].X != 70 || e.Route[0].Y == o.Route[1].Y {
		t.Errorf("unexpected forward and return paths: %v, %v", geo.Points(e.Route), geo.Points(o.Route))
	}
	captions := p.labels()
	if len(captions) != 2 || captions[0].original.Overlaps(captions[1].original) {
		t.Fatal("the calls need separate labels")
	}
}

func TestGridInlineCallsRollback(t *testing.T) {
	for _, locked := range []bool{false, true} {
		plan := oppositeCalls(500)
		e, o := plan.edges[0], plan.edges[1]
		if locked {
			o.LabelDimensions.Width = 70
			o.Attributes.LabelPosition = &d2graph.Scalar{Value: *o.LabelPosition}
		}
		paths := [2]geo.Route{e.Route, o.Route}
		sides := [2]*string{e.LabelPosition, o.LabelPosition}
		plan.labels()
		if plan.alignStraight(linkPair(e.Src, e.Dst), 6, captionObstacles(plan.objects, plan.edges, nil, 0), true) {
			t.Fatalf("moved a fixed or oversized label (locked=%t)", locked)
		}
		for j, edge := range plan.edges {
			if edge.Route[0] != paths[j][0] || edge.Route[1] != paths[j][1] || edge.LabelPosition != sides[j] || edge.LabelPercentage != nil {
				t.Errorf("failed group placement changed edge %d (locked=%t)", j, locked)
			}
		}
	}
}

func BenchmarkGridParallelTrials(b *testing.B) {
	plan := oppositeCalls(500)
	b.ReportAllocs()
	for b.Loop() {
		trial := plan
		if trial.spreadPair(trial.edges[0], trial.edges[1], 6) {
			b.Fatal("accepted an oversized label")
		}
	}
}

// A reversed route can put an arrow on the short end, or leave too
// little room for the second label. The router can still hold references
// to both slices even after a failed trial.
func TestGridExchangeRollback(t *testing.T) {
	for _, short := range []bool{false, true} {
		p := oppositeCalls(500)
		e, o := p.edges[0], p.edges[1]
		e.Route = geo.Route{{X: 70, Y: 24}, {X: 240, Y: 24}}
		o.Route = geo.Route{{X: 240, Y: 92}, {X: 70, Y: 92}}
		if short {
			o.LabelDimensions.Width = 55
			o.Route = geo.Route{{X: 240, Y: 92}, {X: 236, Y: 92}, {X: 236, Y: 70}, {X: 70, Y: 70}}
		}
		paths := [2]string{geo.Points(e.Route).ToString(), geo.Points(o.Route).ToString()}
		labels := [2]*string{e.LabelPosition, o.LabelPosition}
		search := callExchange{loopPlan: p}
		if search.exchange(e, o, nil, 6) {
			t.Fatalf("accepted an unsafe exchange (short=%t)", short)
		}
		if (search.searches == 0) != short {
			t.Fatalf("unexpected label searches %d (short=%t)", search.searches, short)
		}
		for i, edge := range p.edges {
			if geo.Points(edge.Route).ToString() != paths[i] || edge.LabelPosition != labels[i] || edge.LabelPercentage != nil {
				t.Errorf("failed exchange changed edge %d", i)
			}
		}
	}
}

func TestGridExchangeBounds(t *testing.T) {
	p := oppositeCalls(70)
	// The first cell fits its content inside a wider track.
	p.inner = geo.NewBox(geo.NewPoint(-80, 0), 390, 120)
	b := p.visibleBounds()
	if b.TopLeft.X != 0 || b.Width != 310 || b.TopLeft.Y != 0 || b.Height != 120 {
		t.Fatalf("unused track space enlarged root bounds to %v", b)
	}
	// An existing outside path, including its label, is usable.
	e := p.edges[0]
	e.Route = geo.Route{{X: 35, Y: 0}, {X: 35, Y: -30}, {X: 275, Y: -30}, {X: 275, Y: 0}}
	b = p.visibleBounds()
	if b.TopLeft.Y >= -30 || b.TopLeft.Y+b.Height != 120 || b.TopLeft.X != 0 || b.Width != 310 {
		t.Fatalf("missing outside label in %v", b)
	}
}

// The next set of trials must not overwrite the positions from an
// earlier successful exchange on the same panel.
func TestGridExchangeKeepsAcceptedCaptions(t *testing.T) {
	p, q := oppositeCalls(70), oppositeCalls(500)
	for _, o := range q.objects {
		o.TopLeft.Y += 160
	}
	p.objects = append(p.objects, q.objects...)
	p.edges = append(p.edges, q.edges...)
	p.inner.Height += 160
	for i, e := range p.edges {
		for _, pt := range e.Route {
			pt.Y = float64(24 + 68*(i%2) + 160*(i/2))
		}
	}
	x := callExchange{loopPlan: p}
	a, b := p.edges[0], p.edges[1]
	if !x.exchange(a, b, nil, 6) {
		t.Fatal("missed an available exchange")
	}
	if a.LabelPercentage == nil || b.LabelPercentage == nil {
		t.Fatal("missing accepted positions")
	}
	side, at := *a.LabelPosition, *a.LabelPercentage
	reply, rt := *b.LabelPosition, *b.LabelPercentage
	if x.exchange(q.edges[0], q.edges[1], nil, 6) {
		t.Fatal("accepted an oversized label")
	}
	if *a.LabelPosition != side || *a.LabelPercentage != at || *b.LabelPosition != reply || *b.LabelPercentage != rt {
		t.Fatal("overwrote an accepted position")
	}
}

// The first label cannot fit even before placing its partner. Reversing
// the label order only adds obstacles to that same path.
func TestGridExchangeImpossibleFirstLabel(t *testing.T) {
	p := oppositeCalls(500)
	e, o := p.edges[0], p.edges[1]
	e.Route = geo.Route{{X: 70, Y: 24}, {X: 240, Y: 24}}
	o.Route = geo.Route{{X: 240, Y: 92}, {X: 70, Y: 92}}
	search := callExchange{loopPlan: p}
	if search.exchange(o, e, nil, 6) || search.searches != 1 {
		t.Fatalf("wanted one failed caption search, got %d", search.searches)
	}
}

// Both calls initially run through the middle cell. Moving the first
// one is safe only if the other path and its label also fit.
func TestGridDetourPairRollback(t *testing.T) {
	for _, width := range []int{500, 35} {
		plan := oppositeCalls(width)
		plan.detourCalls = 2
		block := &d2graph.Object{ID: "c", Box: geo.NewBox(geo.NewPoint(130, 40), 50, 32)}
		plan.objects = append(plan.objects, block)
		e, o := plan.edges[0], plan.edges[1]
		routes := []string{geo.Points(e.Route).ToString(), geo.Points(o.Route).ToString()}
		positions := []*string{e.LabelPosition, o.LabelPosition}
		ok := plan.tryPair(o, e, block.Box, pairLane, openLane, false)
		if ok != (width == 35) {
			t.Errorf("reply width %d gave success %v", width, ok)
		}
		if plan.portsTested == 0 || plan.portsTested > 2*maxPortTrials || plan.searches < 2 || plan.searches > maxCaptionSearches {
			t.Errorf("unexpected trial counts %d ports and %d captions", plan.portsTested, plan.searches)
		}
		for i, edge := range plan.edges {
			if ok {
				if _, hit := plan.blockedCell(edge); hit || geo.Route(edge.Route).Length() > 3*170 {
					t.Errorf("invalid replacement for edge %d", i)
				}
			} else if geo.Points(edge.Route).ToString() != routes[i] || edge.LabelPercentage != nil || edge.LabelPosition != positions[i] {
				t.Errorf("failed placement changed edge %d", i)
			}
		}
	}
}

// A slot can face two sides of the same shape. Reuse the outline hit
// only on the same side, and always recheck clearance up to the new bend.
func TestGridBendPortReuse(t *testing.T) {
	plan := oppositeCalls(35)
	e := plan.edges[0]
	a := e.Src
	a.Shape.Value = "oval"
	plan.edges = plan.edges[:1]
	plan.objects = append(plan.objects, &d2graph.Object{Box: geo.NewBox(geo.NewPoint(160, 45), 20, 10)})
	var slot [2]*geo.Point
	port := func(x float64) *geo.Point {
		return plan.cornerPort(e, a, geo.NewPoint(x, 50), true, 6, &slot, nil)
	}
	first := port(106)
	if first == nil || first.X < 60 || port(137) != first || port(195) != nil {
		t.Fatal("an open slot must still check for a later obstruction")
	}
	if other := port(-40); other == nil || other.X > 10 {
		t.Fatal("opposite approach reused the original side")
	}
}

// Both faces are shorter than the obstruction. They can reach a lane
// above or below it only by turning once on each side of that lane.
func TestGridFacingDetour(t *testing.T) {
	for _, tc := range []struct {
		name             string
		labelWidth, used int
		limit            float64
		ok               bool
	}{
		{"clear", 35, 0, 510, true},
		{"too long", 35, 0, 172, false},
		{"oversized caption", 500, 0, 510, false},
		{"last port", 35, maxPortTrials - 1, 510, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := oppositeCalls(tc.labelWidth)
			plan.detourCalls, plan.detourLimit, plan.portsTested = 1, tc.limit, tc.used
			// Neighbors above and below rule out the two-turn shortcut.
			for _, n := range plan.objects {
				n.TopLeft.Y, n.Height = 35, 50
				for _, y := range []float64{0, 90} {
					box := geo.NewBox(geo.NewPoint(n.TopLeft.X, y), n.Width, 30)
					plan.objects = append(plan.objects, &d2graph.Object{Box: box})
				}
			}
			block := &d2graph.Object{Box: geo.NewBox(geo.NewPoint(130, 30), 50, 60)}
			plan.objects = append(plan.objects, block)
			plan.edges = plan.edges[1:]
			e := plan.edges[0]
			before, position := geo.Points(e.Route).ToString(), e.LabelPosition
			if plan.parallelTurns(e, block.Box, 6, false) != tc.ok {
				t.Fatalf("unexpected detour %s", geo.Points(e.Route).ToString())
			}
			if plan.portsTested > maxPortTrials || plan.searches > maxCaptionSearches {
				t.Fatalf("exceeded budget with %d ports and %d captions", plan.portsTested, plan.searches)
			}
			if !tc.ok {
				if geo.Points(e.Route).ToString() != before || e.LabelPosition != position || e.LabelPercentage != nil {
					t.Fatal("failed detour changed the route or its label")
				}
				return
			}
			if _, blocked := plan.blockedCell(e); blocked || len(e.Route) != 6 || geo.Route(e.Route).Length() > tc.limit {
				t.Fatalf("invalid detour %s", geo.Points(e.Route).ToString())
			}
			for i, v := range e.Route[1:] {
				u := e.Route[i]
				if !plan.inner.Contains(v) || u.X != v.X && u.Y != v.Y || u.X == v.X && u.Y == v.Y {
					t.Errorf("invalid segment %v to %v", u, v)
				}
			}
		})
	}
}
