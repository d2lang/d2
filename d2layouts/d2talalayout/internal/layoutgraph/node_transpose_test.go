package layoutgraph

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
)

func TestNodeTransposeSwapsLoopOffsets(t *testing.T) {
	t.Parallel()

	n := NewNode(1, 120, 60)
	n.TopLeft = geo.NewPoint(10, 20)
	n.LoopOffsets = map[geo.Orientation]float64{
		geo.Top:   45,
		geo.Right: 15,
	}

	n.Transpose()
	if n.Width != 60 || n.Height != 120 {
		t.Fatalf("transposed size = %.0fx%.0f, want 60x120", n.Width, n.Height)
	}
	if got := n.LoopOffsets[geo.Left]; got != 45 {
		t.Fatalf("transposed LoopOffsets[Left] = %.0f, want 45 (from Top)", got)
	}
	if got := n.LoopOffsets[geo.Bottom]; got != 15 {
		t.Fatalf("transposed LoopOffsets[Bottom] = %.0f, want 15 (from Right)", got)
	}
	if _, hasTop := n.LoopOffsets[geo.Top]; hasTop {
		t.Fatalf("transposed LoopOffsets unexpectedly retained Top entry: %v", n.LoopOffsets)
	}
	if _, hasRight := n.LoopOffsets[geo.Right]; hasRight {
		t.Fatalf("transposed LoopOffsets unexpectedly retained Right entry: %v", n.LoopOffsets)
	}

	// Double transpose must be an exact identity.
	n.Transpose()
	if n.Width != 120 || n.Height != 60 {
		t.Fatalf("restored size = %.0fx%.0f, want 120x60", n.Width, n.Height)
	}
	if n.LoopOffsets[geo.Top] != 45 || n.LoopOffsets[geo.Right] != 15 || len(n.LoopOffsets) != 2 {
		t.Fatalf("restored LoopOffsets = %v, want {Top:45, Right:15}", n.LoopOffsets)
	}
}
