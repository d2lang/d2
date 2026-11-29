package d2target

import (
	"slices"

	"github.com/d2lang/d2/lib/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// ResolveSequenceFrameFill selects adaptive paint on the renderer's shape
// copy. Exported diagrams retain the ordinary N5 palette entry used by older
// readers. An actor group has no frame caption backdrop.
func (s *Shape) ResolveSequenceFrameFill() {
	if s.SequenceRole != "group" || s.Blend || s.Fill != color.N5 || s.LabelFill == "" {
		return
	}
	s.Fill = color.NestedFrameFill
	if s.LabelFill == color.N5 {
		s.LabelFill = color.NestedFrameFill
	}
}

// SequenceActivationZIndex is the layer for activation bars. Frame captions
// are painted immediately above it and below the messages.
const SequenceActivationZIndex = 4

func (d *Diagram) HasSequenceActivations() bool {
	return slices.ContainsFunc(d.Shapes, func(s Shape) bool { return s.SequenceRole == "span" && s.Opacity > 0 })
}

// OverlaySequenceCaption reports whether to move a frame title or branch guard
// into the foreground when the diagram has activations.
func (s *Shape) OverlaySequenceCaption(shapes []Shape, sketch bool) bool {
	// Actor groups and message frames both have the group role. Only message
	// frames have a caption fill (including an explicitly transparent fill).
	if s.Label == "" || s.Opacity <= 0 || !(s.SequenceRole == "branch" || s.SequenceRole == "group" && s.LabelFill != "") {
		return false
	}
	if s.Opacity == 1 || s.SequenceRole == "branch" {
		return true
	}
	// A translucent frame normally composites its body and its text together
	// before applying opacity. Split that group only where a bar crosses it.
	position := label.FromString(s.LabelPosition)
	tl := s.LabelTopLeft(position, s.LabelBox(position, s.Geometry()))
	if p := s.MotionOffset; p != nil {
		tl.X += p.X
		tl.Y += p.Y
	}
	caption := geo.NewBox(tl, float64(s.LabelWidth), float64(s.LabelHeight))
	for i := range shapes {
		bar := &shapes[i]
		if bar.SequenceRole != "span" || bar.Opacity <= 0 {
			continue
		}
		box := bar.renderedBox()
		r := bar.RenderedStrokeWidth() / 2
		if sketch {
			r += sketchLineDeviation(box.Height, bar.Animated)
		}
		box.TopLeft.X -= r
		box.TopLeft.Y -= r
		box.Width += 2 * r
		box.Height += 2 * r
		if caption.Overlaps(*box) {
			return true
		}
	}
	return false
}
