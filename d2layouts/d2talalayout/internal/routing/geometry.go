package routing

import (
	"math"

	"github.com/d2lang/d2/lib/geo"
)

func segmentIntersectsBoxBounds(x1, y1, x2, y2, left, top, right, bottom float64) bool {
	if math.Max(x1, x2) < left || right < math.Min(x1, x2) ||
		math.Max(y1, y2) < top || bottom < math.Min(y1, y2) {
		return false
	}
	if (left <= x1 && x1 <= right && top <= y1 && y1 <= bottom) ||
		(left <= x2 && x2 <= right && top <= y2 && y2 <= bottom) {
		return true
	}
	tEnter, tExit := 0.0, 1.0
	dx := x2 - x1
	if dx == 0 {
		if !(left <= x1 && x1 <= right) {
			return false
		}
	} else {
		one := (left - x1) / dx
		two := (right - x1) / dx
		if one > two {
			one, two = two, one
		}
		tEnter = math.Max(tEnter, one)
		tExit = math.Min(tExit, two)
		if tEnter > tExit {
			return false
		}
	}
	dy := y2 - y1
	if dy == 0 {
		if !(top <= y1 && y1 <= bottom) {
			return false
		}
	} else {
		one := (top - y1) / dy
		two := (bottom - y1) / dy
		if one > two {
			one, two = two, one
		}
		tEnter = math.Max(tEnter, one)
		tExit = math.Min(tExit, two)
		if tEnter > tExit {
			return false
		}
	}
	return tEnter < tExit
}

func segmentIntersectsBox(first, second *geo.Point, box *geo.Box) bool {
	if first == nil || second == nil || box == nil || box.TopLeft == nil {
		return false
	}
	left := math.Min(box.TopLeft.X, box.TopLeft.X+box.Width)
	right := math.Max(box.TopLeft.X, box.TopLeft.X+box.Width)
	top := math.Min(box.TopLeft.Y, box.TopLeft.Y+box.Height)
	bottom := math.Max(box.TopLeft.Y, box.TopLeft.Y+box.Height)
	return segmentIntersectsBoxBounds(first.X, first.Y, second.X, second.Y, left, top, right, bottom)
}

func orientation(first, second, third *geo.Point) float64 {
	firstSecondX := second.X - first.X
	firstSecondY := second.Y - first.Y
	firstThirdX := third.X - first.X
	firstThirdY := third.Y - first.Y
	return firstSecondY*firstThirdX - firstSecondX*firstThirdY
}

func intersects(firstStart, firstEnd, secondStart, secondEnd *geo.Point) bool {
	secondStartSide := orientation(firstStart, firstEnd, secondStart)
	secondEndSide := orientation(firstStart, firstEnd, secondEnd)
	firstStartSide := orientation(secondStart, secondEnd, firstStart)
	firstEndSide := orientation(secondStart, secondEnd, firstEnd)
	if secondStartSide == 0 && secondEndSide == 0 && firstStartSide == 0 && firstEndSide == 0 {
		return closedIntervalsOverlap(firstStart.X, firstEnd.X, secondStart.X, secondEnd.X) &&
			closedIntervalsOverlap(firstStart.Y, firstEnd.Y, secondStart.Y, secondEnd.Y)
	}
	return straddlesLine(secondStartSide, secondEndSide) && straddlesLine(firstStartSide, firstEndSide)
}

func straddlesLine(first, second float64) bool {
	return first == 0 || second == 0 || (first < 0) != (second < 0)
}

func closedIntervalsOverlap(firstStart, firstEnd, secondStart, secondEnd float64) bool {
	firstMin, firstMax := math.Min(firstStart, firstEnd), math.Max(firstStart, firstEnd)
	secondMin, secondMax := math.Min(secondStart, secondEnd), math.Max(secondStart, secondEnd)
	return firstMin <= secondMax && secondMin <= firstMax
}
