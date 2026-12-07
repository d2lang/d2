package hierarchy

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestWithAuthoredIconsReservesModifierExtrusionsAndLoops(t *testing.T) {
	makeBlock := func(is3D, isMultiple bool, topLoop, rightLoop float64) *compoundBlock {
		orig := layoutgraph.NewNode(1, 100, 60)
		orig.TopLeft = geo.NewPoint(0, 0)
		orig.Is3D = is3D
		orig.IsMultiple = isMultiple
		if topLoop > 0 || rightLoop > 0 {
			orig.LoopOffsets = map[geo.Orientation]float64{
				geo.Top:   topLoop,
				geo.Right: rightLoop,
			}
		}
		proxy := layoutgraph.NewNode(1, 100, 60)
		proxy.TopLeft = geo.NewPoint(50, 80)
		return &compoundBlock{original: orig, proxy: proxy}
	}

	// Control: plain node leaves bounds untouched.
	plain := makeBlock(false, false, 0, 0)
	tl, br := withAuthoredIcons([]*compoundBlock{plain}, geo.NewPoint(50, 80), geo.NewPoint(150, 140))
	if tl.X != 50 || tl.Y != 80 || br.X != 150 || br.Y != 140 {
		t.Fatalf("plain node changed bounds: tl=%v br=%v", tl, br)
	}

	for _, tc := range []struct {
		name             string
		is3D, isMultiple bool
		topLoop, rightLp float64
	}{
		{"3d", true, false, 0, 0},
		{"multiple", false, true, 0, 0},
		{"multiple_with_loops", false, true, 18, 22},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := makeBlock(tc.is3D, tc.isMultiple, tc.topLoop, tc.rightLp)
			dx, dy := b.original.ModifierElementAdjustments()
			if dx <= 0 || dy <= 0 {
				t.Fatalf("expected positive modifier adjustments for %s, got dx=%.1f dy=%.1f", tc.name, dx, dy)
			}
			tl, br := withAuthoredIcons([]*compoundBlock{b}, geo.NewPoint(50, 80), geo.NewPoint(150, 140))
			wantY0 := 80 - dy - tc.topLoop
			wantX1 := 150 + dx + tc.rightLp
			if tl.Y != wantY0 {
				t.Fatalf("tl.Y = %.1f, want %.1f (dy=%.1f, topLoop=%.1f)", tl.Y, wantY0, dy, tc.topLoop)
			}
			if br.X != wantX1 {
				t.Fatalf("br.X = %.1f, want %.1f (dx=%.1f, rightLoop=%.1f)", br.X, wantX1, dx, tc.rightLp)
			}
		})
	}
}

func TestClearIconRanksSeparatesModifierExtrusionsAcrossRanks(t *testing.T) {
	t.Run("vertical Bottom flow clears top extrusion on lower rank and opposing bottom loop", func(t *testing.T) {
		run := func(isMultiple bool, upperBottomLoop float64) float64 {
			h := layoutgraph.NewHierarchy()
			h.LevelCount = 2
			topOrig := layoutgraph.NewNode(1, 100, 60)
			if upperBottomLoop > 0 {
				topOrig.LoopOffsets = map[geo.Orientation]float64{geo.Bottom: upperBottomLoop}
			}
			botOrig := layoutgraph.NewNode(2, 100, 60)
			botOrig.IsMultiple = isMultiple
			topProxy := layoutgraph.NewNode(1, 100, 60)
			botProxy := layoutgraph.NewNode(2, 100, 60)
			topProxy.TopLeft = geo.NewPoint(0, 0)
			botProxy.TopLeft = geo.NewPoint(0, 60+upperBottomLoop+15)
			topProxy.Hierarchy, botProxy.Hierarchy = h, h
			h.Levels()[topProxy] = 0
			h.Levels()[botProxy] = 1
			clearIconRanks([]*compoundBlock{
				{original: topOrig, proxy: topProxy},
				{original: botOrig, proxy: botProxy},
			}, geo.Bottom)
			return botProxy.TopLeft.Y - (topProxy.TopLeft.Y + topProxy.Height)
		}
		_, dy := (&layoutgraph.Node{IsMultiple: true}).ModifierElementAdjustments()
		if got := run(false, 0); got != 15 {
			t.Fatalf("plain control gap changed unexpectedly: %.1f", got)
		}
		if got := run(false, 40); got != 55 {
			t.Fatalf("pure-loop control gap changed unexpectedly: %.1f", got)
		}
		if got := run(true, 0); got < dy+layoutgraph.MinPortClearance {
			t.Fatalf("modifier Bottom gap = %.1f, want >= %.1f", got, dy+layoutgraph.MinPortClearance)
		}
		if got := run(true, 40); got < 40+dy+layoutgraph.MinPortClearance {
			t.Fatalf("opposing loop+modifier Bottom gap = %.1f, want >= %.1f", got, 40+dy+layoutgraph.MinPortClearance)
		}
	})

	t.Run("vertical Top reverse flow clears top extrusion on earlier rank against upper bottom loop", func(t *testing.T) {
		run := func(is3D bool, upperBottomLoop float64) float64 {
			h := layoutgraph.NewHierarchy()
			h.LevelCount = 2
			// Under geo.Top, rank 0 is below rank 1.
			r0Orig := layoutgraph.NewNode(1, 100, 60)
			r0Orig.Is3D = is3D
			r1Orig := layoutgraph.NewNode(2, 100, 60)
			if upperBottomLoop > 0 {
				r1Orig.LoopOffsets = map[geo.Orientation]float64{geo.Bottom: upperBottomLoop}
			}
			r0Proxy := layoutgraph.NewNode(1, 100, 60)
			r1Proxy := layoutgraph.NewNode(2, 100, 60)
			r0Proxy.TopLeft = geo.NewPoint(0, 120)
			r1Proxy.TopLeft = geo.NewPoint(0, 120-upperBottomLoop-15-60)
			r0Proxy.Hierarchy, r1Proxy.Hierarchy = h, h
			h.Levels()[r0Proxy] = 0
			h.Levels()[r1Proxy] = 1
			clearIconRanks([]*compoundBlock{
				{original: r0Orig, proxy: r0Proxy},
				{original: r1Orig, proxy: r1Proxy},
			}, geo.Top)
			return r0Proxy.TopLeft.Y - (r1Proxy.TopLeft.Y + r1Proxy.Height)
		}
		_, dy := (&layoutgraph.Node{Is3D: true}).ModifierElementAdjustments()
		if got := run(false, 40); got != 55 {
			t.Fatalf("pure-loop Top control gap changed unexpectedly: %.1f", got)
		}
		if got := run(true, 40); got < 40+dy+layoutgraph.MinPortClearance {
			t.Fatalf("opposing loop+modifier Top gap = %.1f, want >= %.1f", got, 40+dy+layoutgraph.MinPortClearance)
		}
	})

	t.Run("horizontal Right flow clears right extrusion on earlier rank and opposing left loop", func(t *testing.T) {
		run := func(is3D bool, rightLeftLoop float64) float64 {
			h := layoutgraph.NewHierarchy()
			h.LevelCount = 2
			leftOrig := layoutgraph.NewNode(1, 100, 60)
			leftOrig.Is3D = is3D
			rightOrig := layoutgraph.NewNode(2, 100, 60)
			if rightLeftLoop > 0 {
				rightOrig.LoopOffsets = map[geo.Orientation]float64{geo.Left: rightLeftLoop}
			}
			leftProxy := layoutgraph.NewNode(1, 100, 60)
			rightProxy := layoutgraph.NewNode(2, 100, 60)
			leftProxy.TopLeft = geo.NewPoint(0, 0)
			rightProxy.TopLeft = geo.NewPoint(100+rightLeftLoop+15, 0)
			leftProxy.Hierarchy, rightProxy.Hierarchy = h, h
			h.Levels()[leftProxy] = 0
			h.Levels()[rightProxy] = 1
			clearIconRanks([]*compoundBlock{
				{original: leftOrig, proxy: leftProxy},
				{original: rightOrig, proxy: rightProxy},
			}, geo.Right)
			return rightProxy.TopLeft.X - (leftProxy.TopLeft.X + leftProxy.Width)
		}
		dx, _ := (&layoutgraph.Node{Is3D: true}).ModifierElementAdjustments()
		if got := run(false, 0); got != 15 {
			t.Fatalf("plain Right control gap changed unexpectedly: %.1f", got)
		}
		if got := run(true, 0); got < dx+layoutgraph.MinPortClearance {
			t.Fatalf("modifier Right gap = %.1f, want >= %.1f", got, dx+layoutgraph.MinPortClearance)
		}
		if got := run(true, 35); got < 35+dx+layoutgraph.MinPortClearance {
			t.Fatalf("opposing loop+modifier Right gap = %.1f, want >= %.1f", got, 35+dx+layoutgraph.MinPortClearance)
		}
	})

	t.Run("horizontal Left reverse flow clears right extrusion on later rank and opposing left loop", func(t *testing.T) {
		run := func(isMultiple bool, r0LeftLoop float64) float64 {
			h := layoutgraph.NewHierarchy()
			h.LevelCount = 2
			// Under geo.Left, rank 0 is to the right of rank 1.
			r0Orig := layoutgraph.NewNode(1, 100, 60)
			if r0LeftLoop > 0 {
				r0Orig.LoopOffsets = map[geo.Orientation]float64{geo.Left: r0LeftLoop}
			}
			r1Orig := layoutgraph.NewNode(2, 100, 60)
			r1Orig.IsMultiple = isMultiple
			r0Proxy := layoutgraph.NewNode(1, 100, 60)
			r1Proxy := layoutgraph.NewNode(2, 100, 60)
			r0Proxy.TopLeft = geo.NewPoint(200, 0)
			r1Proxy.TopLeft = geo.NewPoint(200-r0LeftLoop-15-100, 0)
			r0Proxy.Hierarchy, r1Proxy.Hierarchy = h, h
			h.Levels()[r0Proxy] = 0
			h.Levels()[r1Proxy] = 1
			clearIconRanks([]*compoundBlock{
				{original: r0Orig, proxy: r0Proxy},
				{original: r1Orig, proxy: r1Proxy},
			}, geo.Left)
			return r0Proxy.TopLeft.X - (r1Proxy.TopLeft.X + r1Proxy.Width)
		}
		dx, _ := (&layoutgraph.Node{IsMultiple: true}).ModifierElementAdjustments()
		if got := run(false, 35); got != 50 {
			t.Fatalf("pure-loop Left control gap changed unexpectedly: %.1f", got)
		}
		if got := run(true, 35); got < 35+dx+layoutgraph.MinPortClearance {
			t.Fatalf("opposing loop+modifier Left gap = %.1f, want >= %.1f", got, 35+dx+layoutgraph.MinPortClearance)
		}
	})
}
