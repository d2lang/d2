package d2talalayout

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func crossingExit() (*layoutgraph.Graph, *layoutgraph.Edge) {
	g := layoutgraph.NewGraph()
	start := clearanceNode(g, -30, -190, 60, 60)
	fork := clearanceNode(g, -30, -30, 60, 60)
	fork.SetShape(shape.DIAMOND_TYPE)
	retry := clearanceNode(g, -30, 130, 60, 60)
	tip := clearanceNode(g, 170, 130, 60, 60)
	g.Connect(start, fork).Points = geo.Route{{Y: -130}, {Y: -30}}
	g.Connect(fork, retry).Points = geo.Route{{Y: 30}, {Y: 130}}
	g.Connect(retry, start).Points = geo.Route{{X: 30, Y: 160}, {X: 100, Y: 160}, {X: 100, Y: -160}, {X: 30, Y: -160}}
	e := g.Connect(fork, tip)
	e.Points = geo.Route{{X: 30}, {X: 200}, {X: 200, Y: 130}}
	e.Label = &layoutgraph.Label{Width: 24, Height: 14, Text: "end", Position: label.OutsideTopCenter}
	return g, e
}

func TestUncrossTerminal(t *testing.T) {
	for _, horizontal := range []bool{false, true} {
		g, e := crossingExit()
		if horizontal {
			g.Directions[nil] = geo.Right
			for _, n := range g.Nodes {
				n.TopLeft.Transpose()
			}
			for _, w := range g.Edges {
				for _, p := range w.Points {
					p.Transpose()
				}
			}
		}
		length := e.Length()
		move := uncrossTerminal(g)
		if move == nil {
			t.Fatal("missed crossing")
		}
		if ok, err := move(t.Context(), g); !ok || err != nil || e.Length() != length || uncrossTerminal(g) != nil || e.Label.Position != label.OutsideBottomCenter {
			t.Fatalf("bad move %v %v %v", e.Points, ok, err)
		}
	}
	g, _ := crossingExit()
	clearanceNode(g, -230, 130, 60, 60)
	if ok, err := uncrossTerminal(g)(t.Context(), g); ok || err != nil {
		t.Fatal("accepted blocked destination")
	}
	g, e := crossingExit()
	e.Label.FixPosition()
	if uncrossTerminal(g) != nil {
		t.Fatal("changed fixed label")
	}
}

func BenchmarkUncrossTerminalProbe(b *testing.B) {
	g, _ := crossingExit()
	for b.Loop() {
		_ = uncrossTerminal(g)
	}
}

func BenchmarkUncrossTerminalClear(b *testing.B) {
	g, e := crossingExit()
	e.Points[1].X, e.Points[2].X = 70, 70
	for b.Loop() {
		_ = uncrossTerminal(g)
	}
}

func BenchmarkUncrossTerminalMove(b *testing.B) {
	g, e := crossingExit()
	before, points, pos := e.To.TopLeft, e.Points, e.Label.Position
	for b.Loop() {
		e.To.TopLeft, e.Points, e.Label.Position = before, points, pos
		move := uncrossTerminal(g)
		if ok, err := move(b.Context(), g); err != nil || !ok {
			b.Fatal(err)
		}
	}
}

func TestShortenTerminal(t *testing.T) {
	g, e := crossingExit()
	clearanceNode(g, -220, -25, 45, 50)
	before := e.Length()
	if ok, err := uncrossTerminal(g)(t.Context(), g); !ok || err != nil || e.Length() >= before {
		t.Fatalf("failed short side: %v %v", ok, err)
	}
}

func TestTerminalAfterBandCompaction(t *testing.T) {
	g, e := crossingExit()
	// Add room for empty-band compaction ahead of the entire branch.
	clearanceNode(g, -490, -30, 60, 60)
	e.To.TopLeft.X -= 11
	move := uncrossTerminal(g)
	if move == nil {
		t.Fatal("missing exit")
	}
	old := e.TargetPort().X
	if ok, err := compactEmptyBands(t.Context(), g); err != nil || !ok || old == e.TargetPort().X {
		t.Fatalf("no compaction %v", err)
	}
	offset := e.TargetPort().X - e.To.TopLeft.X
	ok, err := move(t.Context(), g)
	if err != nil || !ok {
		t.Fatalf("no reflected branch %v", err)
	}
	if got := e.TargetPort().X - e.To.TopLeft.X; got != offset {
		t.Fatalf("port offset changed from %v to %v", offset, got)
	}
}

func TestCompactTerminalCaptionAndOffCenterPort(t *testing.T) {
	for _, horizontal := range []bool{false, true} {
		for _, pos := range []label.Position{label.OutsideTopCenter, label.OutsideBottomCenter, label.UnlockedTop, label.UnlockedMiddle, label.UnlockedBottom} {
			g, e := crossingExit()
			e.From.SetShape(shape.SQUARE_TYPE)
			e.Points[0].Y, e.Points[1].Y = 8, 8
			e.To.TopLeft.X -= 11
			e.Label.Position = pos
			e.LabelPercentage = .25
			clearanceNode(g, -220, -25, 45, 50)
			axis := 0
			width := e.Label.Width
			if horizontal {
				g.Directions[nil] = geo.Right
				axis = 1
				width = e.Label.Height
				for _, n := range g.Nodes {
					n.TopLeft.Transpose()
					n.Width, n.Height = n.Height, n.Width
				}
				for _, w := range g.Edges {
					for _, p := range w.Points {
						p.Transpose()
					}
				}
			}
			move := uncrossTerminal(g)
			if move == nil {
				t.Fatalf("no trial %v, %v", horizontal, pos)
			}
			if ok, err := move(t.Context(), g); !ok || err != nil {
				t.Fatalf("rejected %v, %v: %v", horizontal, pos, err)
			}
			_, along := runPoint(e.SourcePort(), axis)
			tip, _ := runPoint(e.To.TopLeft, axis)
			dest, _ := runPoint(e.TargetPort(), axis)
			if along != 8 || dest-tip != 41 {
				t.Fatalf("port moved relative to its owner %v, %v", horizontal, pos)
			}
			a, _ := runPoint(e.Points[0], axis)
			b, _ := runPoint(e.Points[1], axis)
			c, _ := runPoint(e.RenderedLabelTopLeft(), axis)
			if !e.Label.Position.IsUnlocked() || math.Abs(c+width/2-(a+b)/2) > .5 {
				t.Fatalf("caption not centered %v, %v: %v vs %v", horizontal, pos, c+width/2, (a+b)/2)
			}
		}
	}
}

func TestUncrossTerminalExplicit(t *testing.T) {
	for name, set := range map[string]func(*layoutgraph.Edge){
		"explicit":      func(e *layoutgraph.Edge) { e.KeepExplicit = true },
		"fixed label":   func(e *layoutgraph.Edge) { e.Label.FixPosition() },
		"source anchor": func(e *layoutgraph.Edge) { e.FromAnchor.Valid = true },
		"target anchor": func(e *layoutgraph.Edge) { e.ToAnchor.Valid = true },
		"table column":  func(e *layoutgraph.Edge) { e.ToTableColumnIndex = new(int) },
		"arrow label":   func(e *layoutgraph.Edge) { e.TargetArrowheadLabel = &layoutgraph.Label{} },
	} {
		g, e := crossingExit()
		set(e)
		if uncrossTerminal(g) != nil {
			t.Errorf("moved %s", name)
		}
	}
}
