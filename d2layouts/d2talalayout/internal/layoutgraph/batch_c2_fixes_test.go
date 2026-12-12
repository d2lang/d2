package layoutgraph

import (
	"testing"

	"github.com/d2lang/d2/lib/label"
)

func TestUpdateSpacingIsIdempotentForModifierAndLabelChanges(t *testing.T) {
	n := NewNode(1, 100, 60)
	n.Is3D = true
	n.Label = &Label{Width: 80, Height: 20, Position: label.OutsideBottomCenter}
	n.Label.FixPosition()

	n.UpdateSpacing()
	m1 := n.margin
	if m1.top <= 0 || m1.right <= 0 || m1.bottom <= 0 {
		t.Fatalf("expected non-zero 3D + outside-bottom-label margins, got %+v", m1)
	}

	// Repeating UpdateSpacing must not double 3D modifier offsets.
	n.UpdateSpacing()
	m2 := n.margin
	if m2 != m1 {
		t.Fatalf("repeated UpdateSpacing mutated margins: first=%+v, second=%+v", m1, m2)
	}

	// Clearing the fixed outside label must clear its stale bottom margin while keeping 3D margins.
	n.Label = nil
	n.UpdateSpacing()
	m3 := n.margin
	if m3.bottom != 0 || m3.top != m1.top || m3.right != m1.right || m3.left != 0 {
		t.Fatalf("clearing label left stale margins: got %+v, want {top:%.1f right:%.1f bottom:0 left:0}",
			m3, m1.top, m1.right)
	}
}
