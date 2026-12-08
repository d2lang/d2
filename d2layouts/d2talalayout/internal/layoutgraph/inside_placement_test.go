package layoutgraph

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestInsidePlacementCentersChildrenInLabelWidenedRectangularContainer(t *testing.T) {
	t.Parallel()

	pad := Spacing{top: 60, bottom: 60, left: 60, right: 60}
	contentW, contentH := 300.0, 60.0

	t.Run("auto-sized label-widened container centers children horizontally", func(t *testing.T) {
		n := NewNode(1, 900, 180)
		n.TopLeft = geo.NewPoint(0, 0)
		n.Label = &Label{Text: "Long Container Title", Width: 880, Height: 20, Position: label.InsideTopCenter}

		p := n.InsidePlacement(contentW, contentH, pad)
		// Width 900, contentW 300 => centered left margin = (900 - 300) / 2 = 300.
		if p.X != 300 {
			t.Fatalf("InsidePlacement.X = %v, want 300", p.X)
		}
	})

	t.Run("authored DesiredWidth does not shift inside placement", func(t *testing.T) {
		n := NewNode(2, 900, 180)
		n.TopLeft = geo.NewPoint(0, 0)
		n.DesiredWidth = new(900.0)
		n.Label = &Label{Text: "Long Container Title", Width: 880, Height: 20, Position: label.InsideTopCenter}

		p := n.InsidePlacement(contentW, contentH, pad)
		if p.X != 60 {
			t.Fatalf("InsidePlacement.X with DesiredWidth = %v, want 60", p.X)
		}
	})

	t.Run("fixed container does not shift inside placement", func(t *testing.T) {
		n := NewNode(3, 900, 180)
		n.TopLeft = geo.NewPoint(0, 0)
		n.FixedTopLeft = geo.NewPoint(0, 0)
		n.Label = &Label{Text: "Long Container Title", Width: 880, Height: 20, Position: label.InsideTopCenter}

		p := n.InsidePlacement(contentW, contentH, pad)
		if p.X != 60 {
			t.Fatalf("InsidePlacement.X with FixedTopLeft = %v, want 60", p.X)
		}
	})

	t.Run("outside label does not shift inside placement", func(t *testing.T) {
		n := NewNode(4, 900, 180)
		n.TopLeft = geo.NewPoint(0, 0)
		n.Label = &Label{Text: "Long Container Title", Width: 880, Height: 20, Position: label.OutsideTopCenter}

		p := n.InsidePlacement(contentW, contentH, pad)
		if p.X != 60 {
			t.Fatalf("InsidePlacement.X with OutsideTopCenter = %v, want 60", p.X)
		}
	})
}
