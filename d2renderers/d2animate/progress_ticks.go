package d2animate

import "math"

// ProgressTickX places a board boundary on the output clock. An internal
// boundary stays inside the canvas even if its time rounds to an edge.
func ProgressTickX(elapsed, total int64, width int) int {
	if width < 2 || total <= 0 || elapsed <= 0 {
		return 0
	}
	if elapsed >= total {
		return width
	}
	x := math.Round(float64(elapsed) / float64(total) * float64(width))
	if x >= float64(width) {
		return width - 1
	}
	return max(1, int(x))
}

// ProgressTickSize returns the marker width and how far it rises above the
// fill. Its tip remains visible after the fill reaches that board.
func ProgressTickSize(lineHeight int) (width, rise int) {
	if lineHeight <= 0 {
		return 0, 0
	}
	return 1 + min(lineHeight, ProgressHeight)/2, min(4, max(3, lineHeight))
}
