package d2target

import (
	"testing"

	"github.com/d2lang/d2/lib/label"
)

func TestTranslucentFrameKeepsItsCaptionUntilACrossing(t *testing.T) {
	frame := *BaseShape()
	frame.SequenceRole, frame.LabelFill, frame.Opacity = "group", "transparent", 0.5
	frame.Label, frame.Width, frame.Height = "Retry", 300, 160
	frame.LabelWidth, frame.LabelHeight, frame.LabelPosition = 100, 20, label.InsideTopLeft.String()
	span := *BaseShape()
	span.SequenceRole, span.Pos, span.Width, span.Height = "span", Point{X: 200}, 12, 100
	if frame.OverlaySequenceCaption([]Shape{span}, false) {
		t.Fatal("a background bar outside the title should preserve the frame's group opacity")
	}
	// Only the padded edge of the title tab overlaps the activation.
	pos := label.FromString(frame.LabelPosition)
	tl := frame.LabelTopLeft(pos, frame.LabelBox(pos, frame.Geometry()))
	span.Pos.X = int(tl.X) + frame.LabelWidth + 2
	if !frame.OverlaySequenceCaption([]Shape{span}, false) {
		t.Fatal("a crossing activation hid the translucent frame caption")
	}
}
