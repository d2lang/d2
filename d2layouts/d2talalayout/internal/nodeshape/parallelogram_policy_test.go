package nodeshape

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestParallelogramLabelPolicyPrefersCenteredOutsideSlots(t *testing.T) {
	t.Parallel()

	box := geo.Box{TopLeft: geo.NewPoint(0, 0), Width: 160, Height: 80}
	s, _, ok := New(shape.PARALLELOGRAM_TYPE, &box)
	if !ok {
		t.Fatal("expected parallelogram shape")
	}

	good := s.LabelPositionPreferences(Good)
	okTier := s.LabelPositionPreferences(OK)

	if !good.Has(label.OutsideTopCenter) || !good.Has(label.OutsideBottomCenter) {
		t.Fatalf("expected OutsideTopCenter and OutsideBottomCenter in Good tier")
	}
	if good.Has(label.OutsideTopRight) || good.Has(label.OutsideBottomLeft) {
		t.Fatalf("did not expect corner-overhanging OutsideTopRight/OutsideBottomLeft in Good tier")
	}
	if !okTier.Has(label.OutsideTopRight) || !okTier.Has(label.OutsideBottomLeft) {
		t.Fatalf("expected OutsideTopRight and OutsideBottomLeft in OK tier")
	}
}
