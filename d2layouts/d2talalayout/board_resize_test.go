package d2talalayout

import (
	"strconv"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestResizeSwitchKeepsAVisibleAnchor(t *testing.T) {
	makeBoard := func(end bool) *d2graph.Graph {
		g := d2graph.NewGraph()
		server := appendD2Object(g.Root, "server")
		hooks := appendD2Object(g.Root, "hooks")
		worker := appendD2Object(hooks, "worker")
		db := appendD2Object(g.Root, "db")
		shard := appendD2Object(server, "shard")
		server.Box = geo.NewBox(geo.NewPoint(0, 200), 100, 100)
		hooks.Box = geo.NewBox(geo.NewPoint(0, 0), 130, 100)
		if end {
			server.TopLeft.Y, hooks.TopLeft.Y = 0, 200
			hooks.Width = 200
		}
		worker.Box = geo.NewBox(geo.NewPoint(10, hooks.TopLeft.Y+20), hooks.Width-20, 30)
		worker.WidthAttr = &d2graph.Scalar{Value: strconv.Itoa(int(worker.Width))}
		shard.Box = geo.NewBox(geo.NewPoint(10, server.TopLeft.Y+10), 30, 30)
		shard.Style.Opacity = &d2graph.Scalar{Value: "0"}
		server.Style.Opacity = &d2graph.Scalar{Value: "0.6"}
		db.Box = geo.NewBox(geo.NewPoint(400, 100), 60, 60)
		g.Edges = []*d2graph.Edge{{Src: server, Dst: db}, {Src: worker, Dst: db}}
		return g
	}
	start, end := makeBoard(false), makeBoard(true)
	first, last := resizeObjectIndex(start), resizeObjectIndex(end)
	staged := resizeCrossings(start, last, 20)
	if _, ok := staged["server"]; !ok || len(staged) != 1 {
		t.Fatalf("got switching subtrees %v; want only server", staged)
	}
	previousServerY := 200.
	previousAlpha := 0.6
	for i := 0; i < 20; i++ {
		f := makeBoard(false)
		n := f.Root.Children["server"]
		authored := n.Style.Opacity
		tick := float64(i) / 20
		boxes := resizeSamplePlan(f, first, last, staged, tick, i, 20)
		alpha, _ := strconv.ParseFloat(n.Style.Opacity.Value, 64)
		if alpha < 0 || alpha > 0.6 || authored.Value != "0.6" {
			t.Fatal("mutated or amplified authored opacity")
		}
		if boxes[n].TopLeft.Y != previousServerY && alpha != 0 && previousAlpha != 0 {
			t.Fatal("server switched positions while visible")
		}
		if f.Root.Children["hooks"].Style.Opacity != nil || f.Edges[1].Style.Opacity != nil {
			t.Fatal("the visible anchor or its connection faded")
		}
		if v := n.Children["shard"].Style.Opacity.Value; v != "0" {
			t.Fatalf("revealed an authored hidden object: opacity %s", v)
		}
		if value := f.Edges[0].Style.Opacity; value != nil {
			e, _ := strconv.ParseFloat(value.Value, 64)
			if e == 0 && alpha != 0 || e > 0 && alpha == 0 {
				t.Fatal("incident connection and subtree disagree on visibility")
			}
		}
		previousServerY, previousAlpha = boxes[n].TopLeft.Y, alpha
	}
}

func TestResizeTrackRollbackOnLateRouteFailure(t *testing.T) {
	scene := func(x, width int) *d2graph.Graph {
		g, e := newD2TransactionGraph(false)
		e.Src.Box = geo.NewBox(geo.NewPoint(float64(x), 20), float64(width), 60)
		e.Src.WidthAttr = &d2graph.Scalar{Value: strconv.Itoa(width)}
		e.Dst.TopLeft.X = float64(x) + 300
		e.Route = []*geo.Point{geo.NewPoint(float64(x+width), 50), geo.NewPoint(e.Dst.TopLeft.X, 50)}
		return g
	}
	start, end := scene(100, 100), scene(400, 180)
	first, second, bad := scene(15, 100), scene(20, 120), scene(0, 29900)
	end.TweenFrames = []*d2graph.Graph{first, second, bad}
	// The ordinary sample is within bounds. Its endpoint-guided placement
	// would extend past the coordinate limit only at the third sample.
	if !validBoardGeometry(bad, true) {
		t.Fatal("expected a valid input frame")
	}
	snapshots := map[*d2graph.Graph]d2GraphSnapshot{}
	for _, g := range []*d2graph.Graph{start, end, first, second, bad} {
		snapshots[g] = snapshotD2Graph(t, g)
	}
	if ok, err := TweenResize(t.Context(), start, end); err != nil || ok {
		t.Fatalf("late out-of-bounds layout returned %t, %v", ok, err)
	}
	for g, snapshot := range snapshots {
		snapshot.assertUnchanged(t, g)
	}
	for _, frames := range [][]*d2graph.Graph{{first, start}, {first, end}, {first, first}} {
		end.TweenFrames = frames
		if ok, err := TweenResize(t.Context(), start, end); err != nil || ok {
			t.Fatalf("aliased track returned %t, %v", ok, err)
		}
	}
}

func TestResizeAcceptsUnlaidOutSamples(t *testing.T) {
	makeHeld := func(width float64) *d2graph.Graph {
		g, e := newD2TransactionGraph(false)
		e.Src.Box = geo.NewBox(geo.NewPoint(40, 20), width, 60)
		e.Src.WidthAttr = &d2graph.Scalar{Value: strconv.Itoa(int(width))}
		e.Dst.Box = geo.NewBox(geo.NewPoint(40+width+120, 20), 100, 60)
		e.Route = []*geo.Point{geo.NewPoint(40+width, 50), geo.NewPoint(40+width+120, 50)}
		return g
	}
	makeUnlaid := func(width float64) *d2graph.Graph {
		g, e := newD2TransactionGraph(false)
		// Simulate SetDimensions without running TALA Layout: Width/Height are
		// populated, while TopLeft and Edge.Route remain nil.
		e.Src.Box = geo.NewBox(nil, width, 60)
		e.Src.WidthAttr = &d2graph.Scalar{Value: strconv.Itoa(int(width))}
		e.Dst.Box = geo.NewBox(nil, 100, 60)
		e.Route = nil
		return g
	}
	start, end := makeHeld(100), makeHeld(260)
	end.TweenFrames = []*d2graph.Graph{makeUnlaid(100), makeUnlaid(140), makeUnlaid(200), makeUnlaid(240)}
	ok, err := TweenResize(t.Context(), start, end)
	if err != nil || !ok {
		t.Fatalf("TweenResize failed on un-laid-out samples: ok=%t err=%v", ok, err)
	}
	for i, f := range end.TweenFrames {
		if !validBoardGeometry(f, true) {
			t.Fatalf("sample %d has invalid layout geometry after TweenResize", i)
		}
		if len(f.Edges[0].Route) < 2 {
			t.Fatalf("sample %d missing route", i)
		}
	}
}

func TestResizeTrackRejectsNewContainerSiblingOverlap(t *testing.T) {
	// Two sibling containers are well separated on both start and end, while
	// their interpolated positions pass through each other mid-transition
	// (no shared edge forces crossing-stage opacity fading).
	makeBoard := func(ax, aw, bx float64, laidOut bool) *d2graph.Graph {
		g := d2graph.NewGraph()
		left := appendD2Object(g.Root, "left")
		child := appendD2Object(left, "child")
		right := appendD2Object(g.Root, "right")
		if laidOut {
			left.Box = geo.NewBox(geo.NewPoint(ax, 20), aw+40, 100)
			child.Box = geo.NewBox(geo.NewPoint(ax+20, 40), aw, 60)
			right.Box = geo.NewBox(geo.NewPoint(bx, 20), 100, 100)
		} else {
			left.Box = geo.NewBox(nil, aw+40, 100)
			child.Box = geo.NewBox(nil, aw, 60)
			right.Box = geo.NewBox(nil, 100, 100)
		}
		child.WidthAttr = &d2graph.Scalar{Value: strconv.Itoa(int(aw))}
		return g
	}
	// On start: left is [0..140], right is [220..320] (clear).
	// On end: left expanded to width 300 at [0..340], right shifted right to [380..480] (clear).
	// On the mid sample, force child's sampled width huge (360) so left's expanded
	// parent box reaches X=400 while right is still interpolated around X=300!
	start := makeBoard(0, 100, 220, true)
	end := makeBoard(0, 300, 380, true)
	mid := makeBoard(0, 360, 300, false)
	end.TweenFrames = []*d2graph.Graph{makeBoard(0, 100, 220, false), mid}
	ok, err := TweenResize(t.Context(), start, end)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("TweenResize accepted a frame where an expanded container overlapped its sibling")
	}
}

func TestResizeHybridFrameRepairsLabelCollision(t *testing.T) {
	// Two edges cross at (200, 150). Edge e1 has an automatic label placed right
	// at (200, 150) where e2's vertical wire passes through it. In a hybrid frame
	// combining routes from different endpoint references, repairHybridLabels
	// must relocate e1's label clear of e2's wire.
	g := d2graph.NewGraph()
	a := appendD2Object(g.Root, "a")
	b := appendD2Object(g.Root, "b")
	c := appendD2Object(g.Root, "c")
	d := appendD2Object(g.Root, "d")
	a.Box = geo.NewBox(geo.NewPoint(0, 120), 80, 60)
	b.Box = geo.NewBox(geo.NewPoint(320, 120), 80, 60)
	c.Box = geo.NewBox(geo.NewPoint(160, 0), 80, 60)
	d.Box = geo.NewBox(geo.NewPoint(160, 240), 80, 60)
	e1 := &d2graph.Edge{
		Src: a, Dst: b,
		Attributes: d2graph.Attributes{Label: d2graph.Scalar{Value: "transfer"}},
		Route:      []*geo.Point{geo.NewPoint(80, 150), geo.NewPoint(320, 150)},
	}
	e1.LabelDimensions = d2target.TextDimensions{Width: 64, Height: 20}
	midPos := label.InsideMiddleCenter.String()
	midPct := 0.5
	e1.LabelPosition, e1.LabelPercentage = &midPos, &midPct
	e2 := &d2graph.Edge{
		Src: c, Dst: d,
		Route: []*geo.Point{geo.NewPoint(200, 60), geo.NewPoint(200, 240)},
	}
	g.Edges = []*d2graph.Edge{e1, e2}

	// Build baseline where e2 runs to the right (X=300), so e1's center label is clear.
	base := d2graph.NewGraph()
	ba := appendD2Object(base.Root, "a")
	bb := appendD2Object(base.Root, "b")
	bc := appendD2Object(base.Root, "c")
	bd := appendD2Object(base.Root, "d")
	ba.Box = a.Box.Copy()
	bb.Box = b.Box.Copy()
	bc.Box = geo.NewBox(geo.NewPoint(260, 0), 80, 60)
	bd.Box = geo.NewBox(geo.NewPoint(260, 240), 80, 60)
	be1 := &d2graph.Edge{
		Src: ba, Dst: bb,
		Attributes: d2graph.Attributes{
			Label:           d2graph.Scalar{Value: "transfer"},
			LabelDimensions: e1.LabelDimensions,
		},
		LabelPosition:   new(midPos),
		LabelPercentage: new(midPct),
		Route:           []*geo.Point{geo.NewPoint(80, 150), geo.NewPoint(320, 150)},
	}
	be2 := &d2graph.Edge{
		Src: bc, Dst: bd,
		Route: []*geo.Point{geo.NewPoint(300, 60), geo.NewPoint(300, 240)},
	}
	base.Edges = []*d2graph.Edge{be1, be2}

	ref := newResizeReference(t.Context(), base)
	if ref == nil {
		t.Fatal("failed to build baseline reference")
	}
	solver := newResizeSolver(t.Context(), g)
	if solver == nil {
		t.Fatal("failed to build resize solver")
	}
	plan := map[*d2graph.Object]*geo.Box{a: a.Box, b: b.Box, c: c.Box, d: d.Box}
	poses := map[string]resizeWirePose{
		e1.AbsID(): {route: e1.Route, label: new(midPos), percentage: new(midPct)},
		e2.AbsID(): {route: e2.Route},
	}
	if !solver.repairHybridLabels(t.Context(), ref.baseline, ref, g, plan, resizeObjectIndex(g), poses) {
		t.Fatal("repairHybridLabels returned false")
	}
	repaired := poses[e1.AbsID()]
	if repaired.percentage != nil && *repaired.percentage == 0.5 && repaired.label != nil && *repaired.label == midPos {
		t.Fatalf("repairHybridLabels left e1's label colliding with crossing wire e2 at pct=%.2f pos=%s", *repaired.percentage, *repaired.label)
	}
}
