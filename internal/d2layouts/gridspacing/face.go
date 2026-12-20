// Package gridspacing shares the space needed for parallel grid links
// between track measurement and routing.
package gridspacing

import "github.com/d2lang/d2/lib/label"

// Face returns the shared length needed on two facing sides. Caption is
// the largest label height for horizontal links, width for vertical links.
func Face(horizontal bool, count int, pitch, caption float64) float64 {
	n := float64(count)
	if horizontal {
		return n * max(pitch, caption+3*label.PADDING)
	}
	span := n * pitch
	if count > 2 && caption > 0 {
		// Outer captions face out. Stagger the inner ones so successive
		// wires need only half a caption width between them.
		span = max(span, max(pitch, 24)+(caption/2+2*label.PADDING)*(n-1))
	}
	return span
}
