package d2target

import (
	"math"
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestRoundedWireWithShrinkingTerminalRun(t *testing.T) {
	for _, tc := range []struct {
		name  string
		route []*geo.Point
	}{
		{"source", []*geo.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 200}}},
		{"destination", []*geo.Point{{X: 0, Y: 0}, {X: 0, Y: 200}, {X: 1, Y: 200}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := BaseConnection()
			c.MotionCorners = true
			c.BorderRadius = 10
			c.Route = tc.route
			from, to := c.ArrowheadAdjustmentsForWidths(4, 4)
			var last geo.Point
			for cmd := range c.PathCommands(from, to) {
				if cmd.Kind != 'M' && (cmd.End.X < last.X || cmd.End.Y < last.Y) {
					t.Fatalf("rounded wire backed up from %v to %v", last, cmd.End)
				}
				last = cmd.End
			}
		})
	}
}

func TestCrowsFootCoverStopsAtTheOuterEdge(t *testing.T) {
	if got := TriangleArrowhead.CrowsFootCover(2); got != 0 {
		t.Fatalf("triangle cover = %v, want 0", got)
	}
	// width = 9 + 2*4.5 = 18, refX = 18 - 3 = 15.
	// Circle outer rear is at 2 - stroke/2 = 1, so the shaft hides 14.
	if got := CfMany.CrowsFootCover(2); got != 14 {
		t.Fatalf("cf-many cover = %v, want 14", got)
	}
	if got := CfOne.CrowsFootCover(2); got != CfMany.CrowsFootCover(2) {
		t.Fatalf("cf-one cover = %v, want the same circle edge as cf-many", got)
	}
	// Required bar sits at offset = 3 + 3.6 = 6.6, outer rear at 5.6.
	if got := CfManyRequired.CrowsFootCover(2); math.Abs(got-(15-5.6)) > 1e-9 {
		t.Fatalf("cf-many-required cover = %v, want 9.4", got)
	}
	if got := CfOneRequired.CrowsFootCover(1.5); got <= 0 || math.IsNaN(got) {
		t.Fatalf("fractional cover = %v", got)
	}
	if got := CfMany.CrowsFootCover(math.NaN()); got != 0 {
		t.Fatalf("NaN stroke cover = %v, want 0", got)
	}
}

func TestTrimPathEndsKeepsCrowsFootOffTheDash(t *testing.T) {
	line := []ConnectionPathCommand{
		{Kind: 'M', End: geo.Point{Y: 0}},
		{Kind: 'L', End: geo.Point{Y: 100}},
	}
	middle, src, dst := TrimPathEnds(line, 10, 15)
	if got := pathEnd(t, src); got != (geo.Point{Y: 10}) {
		t.Fatalf("source piece ends at %v, want (0, 10)", got)
	}
	if got := pathStart(t, middle); got != (geo.Point{Y: 10}) {
		t.Fatalf("middle starts at %v, want (0, 10)", got)
	}
	if got := pathEnd(t, middle); got != (geo.Point{Y: 85}) {
		t.Fatalf("middle ends at %v, want (0, 85)", got)
	}
	if got := pathStart(t, dst); got != (geo.Point{Y: 85}) || pathEnd(t, dst) != (geo.Point{Y: 100}) {
		t.Fatalf("destination piece = %v -> %v, want (0, 85) -> (0, 100)", pathStart(t, dst), pathEnd(t, dst))
	}

	same, noSrc, noDst := TrimPathEnds(line, 0, 0)
	if len(same) != len(line) || noSrc != nil || noDst != nil {
		t.Fatalf("zero cuts changed the centerline: %v %v %v", same, noSrc, noDst)
	}

	// A straight cubic still trims by stroke length, not by bezier parameter.
	curve := []ConnectionPathCommand{
		{Kind: 'M', End: geo.Point{X: 119, Y: 45.5}},
		{Kind: 'C', Control1: geo.Point{X: 119, Y: 84}, Control2: geo.Point{X: 119, Y: 104}, End: geo.Point{X: 119, Y: 141}},
	}
	cover := 14.5
	middle, _, dst = TrimPathEnds(curve, 0, cover)
	if got := pathEnd(t, middle); math.Abs(got.X-119) > 1e-6 || math.Abs(got.Y-(141-cover)) > 0.05 {
		t.Fatalf("curved middle ends at %v, want (119, %v)", got, 141-cover)
	}
	if got := pathStart(t, dst); math.Abs(got.Y-pathEnd(t, middle).Y) > 1e-6 || math.Abs(pathEnd(t, dst).Y-141) > 1e-6 {
		t.Fatalf("curved stub = %v -> %v", pathStart(t, dst), pathEnd(t, dst))
	}
}

func pathStart(t *testing.T, commands []ConnectionPathCommand) geo.Point {
	t.Helper()
	if len(commands) == 0 || commands[0].Kind != 'M' {
		t.Fatalf("path = %v, want a move", commands)
	}
	return commands[0].End
}

func pathEnd(t *testing.T, commands []ConnectionPathCommand) geo.Point {
	t.Helper()
	if len(commands) < 2 {
		t.Fatalf("path = %v, want a drawn end", commands)
	}
	return commands[len(commands)-1].End
}
