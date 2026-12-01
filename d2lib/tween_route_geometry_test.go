package d2lib

import (
	"context"
	"math"
	"reflect"
	"testing"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

func tweenTestBox(x, y, w, h int) *d2target.Shape {
	return &d2target.Shape{Type: d2target.ShapeRectangle, Pos: d2target.NewPoint(x, y), Width: w, Height: h}
}

func TestTransportTweenRoute(t *testing.T) {
	held := tweenRouteShapePair{tweenTestBox(251, 57, 98, 78), tweenTestBox(44, 196, 164, 78)}
	current := tweenRouteShapePair{tweenTestBox(143, 112, 310, 78), held.dst}
	edge := d2target.Connection{Route: []*geo.Point{{X: 300, Y: 135}, {X: 300, Y: 235}, {X: 208, Y: 235}}}
	want := []*geo.Point{{X: 298, Y: 190}, {X: 298, Y: 235}, {X: 208, Y: 235}}
	got := transportTweenRoute(tweenRouteSample{edge: &edge, nodes: held}, tweenRouteSample{nodes: current})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("transported elbow %v, want %v", got, want)
	}
	if edge.Route[0].Y != 135 {
		t.Fatal("source template was modified")
	}
}

func TestTransportOrthogonalRouteKeepsDirection(t *testing.T) {
	held := tweenRouteShapePair{tweenTestBox(0, 0, 20, 20), tweenTestBox(100, 0, 20, 20)}
	edge := d2target.Connection{Route: []*geo.Point{{X: 20, Y: 10}, {X: 100, Y: 10}}}
	for _, dst := range []*d2target.Shape{tweenTestBox(100, 40, 20, 20), tweenTestBox(-100, 0, 20, 20)} {
		r := transportTweenRoute(tweenRouteSample{edge: &edge, nodes: held}, tweenRouteSample{nodes: tweenRouteShapePair{held.src, dst}})
		if r != nil {
			t.Fatalf("transport created a diagonal or inverted a terminal: %v", r)
		}
	}
}

func TestTransportNativeDirectDiagonal(t *testing.T) {
	held := tweenRouteShapePair{tweenTestBox(0, 0, 20, 20), tweenTestBox(100, 50, 20, 20)}
	edge := d2target.Connection{Route: []*geo.Point{{X: 20, Y: 15}, {X: 100, Y: 55}}}
	now := tweenRouteShapePair{held.src, tweenTestBox(90, 80, 20, 20)}
	r := transportTweenRoute(tweenRouteSample{edge: &edge, nodes: held}, tweenRouteSample{nodes: now})
	if len(r) != 2 || math.Hypot(r[0].X-20, r[0].Y-(10+80./9)) > 1e-6 || math.Hypot(r[1].X-90, r[1].Y-(90-80./9)) > 1e-6 {
		t.Fatalf("straight link failed to face its moving destination: %v", r)
	}
}

func TestTweenRouteRejectsFoldedPaths(t *testing.T) {
	for _, route := range [][]*geo.Point{
		{{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 20, Y: 0}},
		{{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 20}, {X: 10, Y: 20}, {X: 10, Y: -20}},
	} {
		if tweenRouteSimple(route) {
			t.Fatalf("accepted crossing or reversal: %v", route)
		}
	}
}

func TestTweenRouteShortRoundedElbowHasForwardPaintedTangents(t *testing.T) {
	nodes := tweenRouteShapePair{tweenTestBox(143, 110, 300, 78), tweenTestBox(44, 196, 164, 78)}
	nodes.src.StrokeWidth, nodes.dst.StrokeWidth = 2, 2
	c := d2target.BaseConnection()
	c.DstArrow = d2target.TriangleArrowhead
	c.Route = []*geo.Point{{X: 186, Y: 188}, {X: 186, Y: 191}, {X: 180, Y: 191}, {X: 180, Y: 196}}
	c.BorderRadius = tweenRouteCornerRadius(c, c.Route, nodes)
	src, dst := c.ArrowheadAdjustmentsForWidths(2, 2)
	var lines []d2target.ConnectionPathCommand
	for command := range c.PathCommands(src, dst) {
		lines = append(lines, command)
	}
	first, second := lines[0].End, lines[1].End
	p, last := lines[len(lines)-2].End, lines[len(lines)-1].End
	if second.Y <= first.Y || last.Y <= p.Y || c.BorderRadius <= 0 {
		t.Fatalf("inset and rounding reversed a terminal tangent: radius %g, commands %+v", c.BorderRadius, lines)
	}
}

func TestTweenRouteSwitchKeepsHeldCornerRadius(t *testing.T) {
	nodes := tweenRouteShapePair{tweenTestBox(0, 0, 40, 40), tweenTestBox(100, 100, 40, 40)}
	nodes.src.StrokeWidth, nodes.dst.StrokeWidth = 2, 2
	edge := d2target.BaseConnection()
	edge.BorderRadius = 10
	edge.DstArrow = d2target.TriangleArrowhead
	route := []*geo.Point{{X: 20, Y: 40}, {X: 20, Y: 81}, {X: 120, Y: 81}, {X: 120, Y: 100}}
	if radius := tweenRouteCornerRadius(edge, route, nodes); radius != edge.BorderRadius {
		t.Fatalf("a clear 19-unit terminal leg changed an authored corner radius from %v to %v", edge.BorderRadius, radius)
	}
}

func TestTransportStraightLaneWithMovingFace(t *testing.T) {
	from := tweenRouteShapePair{tweenTestBox(0, 0, 100, 30), tweenTestBox(0, 80, 100, 30)}
	now := tweenRouteShapePair{from.src, tweenTestBox(40, 80, 100, 30)}
	edge := d2target.Connection{Route: []*geo.Point{{X: 50, Y: 30}, {X: 50, Y: 80}}}
	r := transportTweenRoute(tweenRouteSample{edge: &edge, nodes: from}, tweenRouteSample{nodes: now})
	if !reflect.DeepEqual(r, edge.Route) {
		t.Fatalf("the stationary port's rail still fits both faces: %v", r)
	}
}

func TestReorderLaneSwitchPreservesConnectionOpacity(t *testing.T) {
	// One long wire changes corridors at full opacity, then again during an
	// endpoint fade. The route pass must preserve both kinds of samples.
	var panels []*d2target.Diagram
	opacities := []float64{.8, .8, .8, .8, .4, 0, .4, .8}
	for i, opacity := range opacities {
		a, b := tweenTestBox(0, 0, 100, 100), tweenTestBox(400, 0, 100, 100)
		a.ID, b.ID = "a", "b"
		a.Opacity, b.Opacity = opacity/.8, 1
		lane := []*geo.Point{{X: 100, Y: 50}, {X: 400, Y: 50}}
		if i >= 2 && i < 5 {
			lane = []*geo.Point{{X: 50, Y: 100}, {X: 50, Y: 750}, {X: 450, Y: 750}, {X: 450, Y: 100}}
		}
		block := tweenTestBox(180, 680, 80, 140)
		if i >= 2 && i < 5 {
			block.Pos.Y = 0
		}
		block.ID, block.Opacity = "moving obstacle", 1
		panels = append(panels, &d2target.Diagram{Shapes: []d2target.Shape{*a, *b, *block}, Connections: []d2target.Connection{
			{ID: "wire", Src: "a", Dst: "b", Route: lane, Opacity: opacity},
		}})
	}
	end := panels[len(panels)-1]
	end.TweenFrames = panels[1 : len(panels)-1]
	budget := maxBoardSampleElements
	if err := stabilizeTweenRoutes(context.Background(), panels[0], end, &budget, true); err != nil {
		t.Fatal(err)
	}
	for i, panel := range panels {
		edge := panel.Connections[0]
		if edge.Opacity != opacities[i] || (len(edge.Route) == 4) != (i >= 2 && i < 5) {
			t.Errorf("sample %d has %d route points and opacity %g", i, len(edge.Route), edge.Opacity)
		}
	}
}

func TestSetRouteUsesMotionCornersWithoutFlatteningBorderRadius(t *testing.T) {
	nodes := tweenRouteShapePair{tweenTestBox(143, 110, 300, 78), tweenTestBox(44, 196, 164, 78)}
	nodes.src.StrokeWidth, nodes.dst.StrokeWidth = 2, 2
	edge := d2target.BaseConnection()
	edge.BorderRadius = 10
	edge.DstArrow = d2target.TriangleArrowhead
	edge.Route = []*geo.Point{{X: 186, Y: 188}, {X: 186, Y: 230}, {X: 208, Y: 230}}
	short := []*geo.Point{{X: 186, Y: 188}, {X: 186, Y: 191}, {X: 120, Y: 191}, {X: 120, Y: 196}}

	sample := tweenRouteSample{edge: edge, nodes: nodes}
	sample.setRoute(short)
	if !edge.MotionCorners {
		t.Fatal("expected MotionCorners to be enabled for short terminal leg")
	}
	if edge.BorderRadius != 10 {
		t.Fatalf("setRoute flattened authored BorderRadius from 10 to %v", edge.BorderRadius)
	}
	src, dst := edge.ArrowheadAdjustmentsForWidths(2, 2)
	var cmds []d2target.ConnectionPathCommand
	for cmd := range edge.PathCommands(src, dst) {
		cmds = append(cmds, cmd)
	}
	if len(cmds) < 4 || cmds[1].End.Y <= cmds[0].End.Y || cmds[len(cmds)-1].End.Y <= cmds[len(cmds)-2].End.Y {
		t.Fatalf("MotionCorners failed to preserve forward terminal tangents: %+v", cmds)
	}
}

func TestChooseTweenGroupRoutesChargesUnpinnedFrameZeroSwitch(t *testing.T) {
	// Prior board used startID (['T', 'R']). Frame 0 is unpinned and has both
	// startID and endID (['R', 'B']) available, with endID slightly closer to
	// frame 0's native route. Frame 1 allows only startID (e.g. obstacle blocks
	// endID), and frame 2 is held endID. Without frame-0 prior cost, starting on
	// endID at frame 0 would appear to cost 0 at frame 0 (tie or win); with fair
	// prior accounting, staying on startID through frames 0-1 has 1 switch vs 2.
	a, b := tweenTestBox(0, 0, 40, 40), tweenTestBox(100, 100, 40, 40)
	startRoute := []*geo.Point{{X: 20, Y: 0}, {X: 20, Y: -20}, {X: 140, Y: -20}, {X: 140, Y: 120}}
	endRoute := []*geo.Point{{X: 40, Y: 20}, {X: 120, Y: 20}, {X: 120, Y: 140}}
	mkSample := func(r []*geo.Point) tweenRouteSample {
		e := d2target.BaseConnection()
		e.Route = r
		return tweenRouteSample{edge: e, nodes: tweenRouteShapePair{a, b}}
	}
	tracks := [][]tweenRouteSample{{mkSample(endRoute), mkSample(startRoute), mkSample(endRoute)}}
	const startID, endID = -2, -1
	choices := [][]tweenRouteGroupChoice{
		{
			{routes: [][]*geo.Point{startRoute}, template: startID, faces: [][2]byte{{'T', 'R'}}, deviation: 50},
			{routes: [][]*geo.Point{endRoute}, template: endID, faces: [][2]byte{{'R', 'B'}}, deviation: 0},
		},
		{
			{routes: [][]*geo.Point{startRoute}, template: startID, faces: [][2]byte{{'T', 'R'}}, deviation: 0},
		},
		{
			{routes: [][]*geo.Point{endRoute}, template: endID, faces: [][2]byte{{'R', 'B'}}, deviation: 0},
		},
	}
	chooseTweenGroupRoutes(tracks, choices, startID, [][2]byte{{'T', 'R'}})
	if !reflect.DeepEqual(tracks[0][0].edge.Route, startRoute) {
		t.Fatalf("unpinned frame 0 snapped immediately to endID instead of holding prior startID: got %v", tracks[0][0].edge.Route)
	}
}

func TestTransportTweenRouteUnshearsMotionOffset(t *testing.T) {
	srcFrom := tweenTestBox(200, 70, 98, 78)
	srcFrom.MotionOffset = geo.NewPoint(-0.25, 0.35)
	dst := tweenTestBox(44, 196, 164, 78)
	// Simulate d2exporter linear blend of srcFrom.MotionOffset across a 3-point elbow.
	sheared := d2target.Connection{Route: []*geo.Point{
		geo.NewPoint(249-0.25, 148+0.35),
		geo.NewPoint(249-0.125, 259+0.175),
		geo.NewPoint(208, 259),
	}}
	srcTo := tweenTestBox(187, 80, 98, 78)
	srcTo.MotionOffset = geo.NewPoint(0.2, -0.1)
	got := transportTweenRoute(
		tweenRouteSample{edge: &sheared, nodes: tweenRouteShapePair{srcFrom, dst}},
		tweenRouteSample{nodes: tweenRouteShapePair{srcTo, dst}},
	)
	if len(got) != 3 {
		t.Fatalf("expected 3-point route, got %v", got)
	}
	if math.Abs(got[0].X-got[1].X) > 1e-7 || math.Abs(got[1].Y-got[2].Y) > 1e-7 {
		t.Fatalf("transport amplified MotionOffset shear into slanted route: %v", got)
	}
	wantStartX := srcTo.RenderedPosition().X + 49
	wantStartY := srcTo.RenderedPosition().Y + 78
	if math.Abs(got[0].X-wantStartX) > 1e-6 || math.Abs(got[0].Y-wantStartY) > 1e-6 {
		t.Fatalf("start port %v detached from rendered box (want %.3f,%.3f)", got[0], wantStartX, wantStartY)
	}
}
