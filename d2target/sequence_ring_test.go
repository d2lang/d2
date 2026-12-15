package d2target

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/lib/label"
)

func TestSequenceRingBetweenMessages(t *testing.T) {
	for _, tc := range []struct {
		role, kind string
		width      int
	}{
		{"event", ShapeDiamond, 150}, {"note", ShapePage, 240}, {"group", ShapeRectangle, 240},
	} {
		t.Run(tc.role, func(t *testing.T) {
			s := annotatedShape("Deadline", 100, 100, tc.width, 80, &Annotation{Shape: AnnotationCircle})
			s.SequenceRole, s.Type = tc.role, tc.kind
			d := &Diagram{Shapes: []Shape{s}}
			normal := d.AnnotationMarks()[0]
			before := straight("Reserve", 170, 88, 420, 88, nil)
			after := straight("Approved", 420, 192, 170, 192, nil)
			before.SequenceRole, after.SequenceRole = "message", "message"
			d.Connections = []Connection{before, after}
			l, top, r, bottom := d.AnnotationMarks()[0].Bounds()
			if l >= 100 || top >= 100 || r <= 100+float64(tc.width) || bottom <= 180 || top <= 89 || bottom >= 191 {
				t.Fatalf("ink %v,%v to %v,%v must surround the target and clear both arrows", l, top, r, bottom)
			}
			d.Connections[0].Opacity, d.Connections[1].Opacity = 0, 0
			if !slices.Equal(normal.Strokes[0], d.AnnotationMarks()[0].Strokes[0]) {
				t.Fatal("invisible messages should leave the original annotation alone")
			}
		})
	}
}

func TestSequenceRingClearsCaptionAndEnclosesFrameTitle(t *testing.T) {
	frame := annotatedShape("cache", 100, 100, 240, 80, &Annotation{Shape: AnnotationCircle})
	frame.SequenceRole, frame.Label, frame.LabelPosition = "group", "Cache", label.BorderTopCenter.String()
	frame.LabelWidth, frame.LabelHeight = 60, 22
	d := Diagram{Shapes: []Shape{frame}}
	// The reply is well below the frame. Only its caption crowds the ring.
	reply := straight("Approved", 300, 228, 140, 228, nil)
	reply.SequenceRole, reply.Label = "message", "Approved"
	reply.LabelWidth, reply.LabelHeight = 96, 22
	reply.MotionLabel = &MotionLabel{Point: Point{X: 172, Y: 192}, Opacity: 1}
	d.Connections = []Connection{reply}
	_, top, _, bottom := d.AnnotationMarks()[0].Bounds()
	if top >= 89 || bottom >= 192 {
		t.Fatalf("ring at y=%v..%v must include the frame title and stop before the reply caption", top, bottom)
	}
}

func TestSequenceRingEnclosesTallFrame(t *testing.T) {
	frame := annotatedShape("cache", 100, 100, 500, 900, &Annotation{Shape: AnnotationCircle})
	frame.SequenceRole = "group"
	call := straight("Reserve", 180, 88, 420, 88, nil)
	call.SequenceRole = "message"
	d := Diagram{Shapes: []Shape{frame}, Connections: []Connection{call}}
	ring := d.AnnotationMarks()[0]
	if _, top, _, _ := ring.Bounds(); top <= 89 {
		t.Fatal("the ring obscures the preceding message")
	}
	loop, box := ring.Strokes[0], frame.paintedBox()
	for i := 1; i < len(loop); i++ {
		if segmentCrossesBox(loop[i-1], loop[i], box) {
			t.Fatal("the tightened ring clips a frame corner")
		}
	}
}

func TestSequenceRingLeavesClearCornersAlone(t *testing.T) {
	event := annotatedShape("Deadline", 100, 100, 150, 80, &Annotation{Shape: AnnotationCircle})
	event.SequenceRole, event.Type = "event", ShapeDiamond
	d := Diagram{Shapes: []Shape{event}}
	normal := d.AnnotationMarks()[0]
	// The slant passes through the upper-left corner of the ring's
	// bounding box, well outside the stroke itself.
	call := straight("Earlier", 40, 114, 92, 62, nil)
	call.SequenceRole = "message"
	d.Connections = []Connection{call}
	if !slices.Equal(normal.Strokes[0], d.AnnotationMarks()[0].Strokes[0]) {
		t.Fatal("a message clear of the annotation changed the ring")
	}
}
