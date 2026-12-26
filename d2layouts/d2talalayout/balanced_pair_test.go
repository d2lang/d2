package d2talalayout_test

import (
	"math"
	"testing"
)

func TestBalanceNestedPanels(t *testing.T) {
	// All three seeds used to stack these two upright sequence diagrams.
	// Keep the tall panels around 274 x 715 and 274 x 802 so the
	// comparison exercises both axes with the new message spacing.
	const exchanges = `layout: sequence {numbered: false; horizontal-gap: 144; vertical-gap: 58}
  a -> b: hello
  b -> a: hello!
  a -> b: question
  b -> a: answer
  a -> b: question
  b -> a: answer`
	for _, tc := range []struct{ name, outer, inner string }{
		{"forward", "right", ""},
		{"reverse", "left", ""},
		{"local direction", "right", "direction: down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := compileWithDefaults(t, `direction: `+tc.outer+`
compare: {
  `+tc.inner+`
  early: {`+exchanges+`}
  late: {`+exchanges+`
    a -> b: goodbye
  }
  early -> late: Five\nyears\nlater
}`)
			a, b := shapeByID(t, d, "compare.early"), shapeByID(t, d, "compare.late")
			if tc.inner != "" {
				if a.Pos.Y+a.Height >= b.Pos.Y {
					t.Fatal("ignored direction inside panel group")
				}
				return
			}
			if tc.outer == "left" {
				a, b = b, a
			}
			if a.Pos.X+a.Width >= b.Pos.X || math.Abs(float64(2*a.Pos.Y+a.Height-2*b.Pos.Y-b.Height)) > 1 {
				t.Fatalf("panels should share a row: %v and %v", a.Pos, b.Pos)
			}
			frame := shapeByID(t, d, "compare")
			if frame.Height > 2*frame.Width || frame.Width > 2*frame.Height {
				t.Errorf("unbalanced frame %d x %d", frame.Width, frame.Height)
			}
			assertInsideContainers(t, d)
		})
	}
}

func TestBalancePairLeavesCompactInsetsAlone(t *testing.T) {
	// D2 lays out a constant-near inset separately from its neighbors.
	// Turning the short row into a column would stretch the entire page.
	d := compileWithDefaults(t, `c
a: {
  1 -> 2 -> 3
  near: center-right
}
b: {
  1111 -> 2222
  near: bottom-right
}`)
	l, r := shapeByID(t, d, "b.1111"), shapeByID(t, d, "b.2222")
	if l.Pos.Y != r.Pos.Y {
		t.Errorf("compact inset turned into a column: %v and %v", l.Pos, r.Pos)
	}
}

func TestBalancePairLeavesDetachedPanelPlacementAlone(t *testing.T) {
	// Constant-near panels are laid out without the rest of the page.
	// Stacking these boxes would add height but save no page width.
	d := compileWithDefaults(t, `c: {width: 850; height: 550}
b: {
  1111: Start {width: 341; height: 98}
  2222: Finish {width: 285; height: 116}
  1111 -> 2222: commit
  near: bottom-center
}`)
	left, right := shapeByID(t, d, "b.1111"), shapeByID(t, d, "b.2222")
	if left.Pos.X+left.Width >= right.Pos.X {
		t.Fatalf("detached panel no longer fits in one row: %v and %v", left.Pos, right.Pos)
	}
}
