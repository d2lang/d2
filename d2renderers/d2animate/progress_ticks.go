package d2animate

import "math"

// ProgressTrackOpacity is the fraction of the automatic progress color shown
// in the unplayed part of the bar.
const ProgressTrackOpacity = 0.24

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

// ProgressBoardGap returns a cut at a board boundary. Leave at least one
// gap-width of track between cuts and at the ends so a densely repeated tour
// can still show how much time has elapsed. Coordinates are relative to the bar.
func ProgressBoardGap(center, width, lineHeight, previousEnd int) (left, right int, ok bool) {
	gap := min(lineHeight, 4) + 2
	left = center - gap/2
	if lineHeight <= 0 || left-previousEnd < gap || width-left < 2*gap {
		return 0, 0, false
	}
	return left, left + gap, true
}
