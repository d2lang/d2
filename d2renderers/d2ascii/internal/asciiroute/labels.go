package asciiroute

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
)

// RouteLabelPosition holds calculated position for route label
type RouteLabelPosition struct {
	I       int     // Index of route segment
	X       int     // X coordinate for label
	Y       int     // Y coordinate offset
	MaxDiff float64 // Maximum difference for the segment
}

func (pos *RouteLabelPosition) ShouldDrawAt(currentIndex, x, y int, ax, ay, sx, sy float64) bool {
	if pos.I != currentIndex {
		return false
	}

	if sy != 0 {
		return int(math.Round(ay))+int(math.Round(pos.MaxDiff/2))*geo.Sign(sy) == y
	}

	if sx != 0 {
		return int(math.Round(ax))+int(math.Round(pos.MaxDiff/2))*geo.Sign(sx) == x
	}

	return false
}

func calculateBestLabelPosition(rd RouteDrawer, routes []*geo.Point, label string) *RouteLabelPosition {
	if len(routes) < 2 {
		return nil
	}

	fw := rd.GetFontWidth()
	fh := rd.GetFontHeight()

	maxDiff := 0.0
	bestIndex := -1
	bestX := 0.0
	scaleOld := 0.0

	for i := 0; i < len(routes)-1; i++ {
		diffY := math.Abs(routes[i].Y - routes[i+1].Y)
		diffX := math.Abs(routes[i].X - routes[i+1].X)
		diff := math.Max(diffY, diffX)
		scale := (math.Abs(float64(geo.Sign(diffX)))*fw + math.Abs(float64(geo.Sign(diffY)))*fh)

		if diff*scale > maxDiff*scaleOld {
			maxDiff = diff
			bestIndex = i
			bestX = routes[i].X

			// Center label on horizontal segments
			if diff == diffX && i+1 < len(routes) {
				direction := geo.Sign(routes[i+1].X - routes[i].X)
				bestX = routes[i].X + (float64(direction) * diff / 2)
			}
		}
		scaleOld = scale
	}

	if bestIndex == -1 {
		return nil
	}

	lines := strings.Split(label, "\n")
	maxLineLen := 0
	for _, line := range lines {
		if utf8.RuneCountInString(line) > maxLineLen {
			maxLineLen = utf8.RuneCountInString(line)
		}
	}

	return &RouteLabelPosition{
		I:       bestIndex,
		X:       int(math.Round(bestX)) - maxLineLen/2,
		Y:       int(math.Round(maxDiff / 2)),
		MaxDiff: maxDiff,
	}
}

func drawConnectionLabel(rd RouteDrawer, labelPos *RouteLabelPosition, label string, conn *d2target.Connection, x, y int, sx, sy float64, arrowheads []Point) {
	canvas := rd.GetCanvas()
	lines := strings.Split(label, "\n")
	routes, labelPosition := conn.Route, conn.LabelPosition

	if sy != 0 {
		xPos := labelPos.X
		if conn.SequenceRole == "" {
			caption := asciicanvas.Caption{Text: label}
			width, height := caption.Size()
			boxes := captionObstacles(rd, conn)
			if !captionFits(xPos, y, width, height, boxes) {
				if placed, ok := nearestCaptionColumn(xPos, y, width, height, canvas.Width(), boxes); ok {
					xPos = placed
				} else {
					// No slot at the crossing: insert a caption row by
					// the nearest clear row, leaving the painted grid intact.
					for delta := 1; delta < canvas.Height(); delta++ {
						for _, row := range [...]int{y - delta, y + delta} {
							if row < 0 || row >= canvas.Height() {
								continue
							}
							if placed, ok := nearestCaptionColumn(xPos, row, width, height, canvas.Width(), boxes); ok {
								canvas.DrawCaptionAbove(placed, row, caption)
								return
							}
						}
					}
					canvas.DrawCaptionAbove(max(0, min(xPos, canvas.Width()-width)), 0, caption)
					return
				}
			}
		}
		for row, line := range lines {
			col := xPos
			for _, ch := range line {
				canvas.Set(col, y+row, string(ch))
				col++
			}
		}
	} else if sx != 0 {
		// Horizontal segment - draw label above or below

		// Adjust X position based on LEFT/RIGHT preference
		xPos := labelPos.X
		if strings.Contains(labelPosition, "LEFT") {
			xPos = int(routes[labelPos.I+absInt((geo.Sign(sx)-1)/2)].X)
		} else if strings.Contains(labelPosition, "RIGHT") {
			maxLineLen := 0
			for _, line := range lines {
				if utf8.RuneCountInString(line) > maxLineLen {
					maxLineLen = utf8.RuneCountInString(line)
				}
			}
			xPos = int(routes[labelPos.I+((geo.Sign(sx)+1)/2)].X) - maxLineLen/2
		}

		labelY := y + horizontalCaptionOffset(labelPosition, len(lines))
		for _, arrow := range arrowheads {
			row := arrow.Y - labelY
			if row >= 0 && row < len(lines) && arrow.X >= xPos && arrow.X-xPos < utf8.RuneCountInString(lines[row]) {
				canvas.DrawLabelAbove(xPos, y, label)
				return
			}
		}
		for lineIdx, line := range lines {
			col := 0
			for _, ch := range line {
				if isInBounds(rd, xPos+col, labelY+lineIdx) {
					canvas.Set(xPos+col, labelY+lineIdx, string(ch))
				}
				col++
			}
		}
	}
}

// Use the same terminal bounds as route drawing, rather than layout pixels.
func captionObstacles(rd RouteDrawer, conn *d2target.Connection) []Boundary {
	var boxes []Boundary
	for _, shape := range rd.GetDiagram().Shapes {
		if shape.SequenceRole == "branch" || shape.SequenceRole != "" && shape.Opacity == 0 {
			continue
		}
		tl, br := rd.GetBoundaryForShape(shape)
		if tl == br {
			continue
		}
		if prefix := shape.ID + "."; strings.HasPrefix(conn.Src, prefix) && strings.HasPrefix(conn.Dst, prefix) {
			// Wires inside a common container may use its interior, but
			// must still preserve the container's four walls.
			boxes = append(boxes, Boundary{TL: tl, BR: Point{tl.X, br.Y}}, Boundary{TL: Point{br.X, tl.Y}, BR: br},
				Boundary{TL: tl, BR: Point{br.X, tl.Y}}, Boundary{TL: Point{tl.X, br.Y}, BR: br})
		} else {
			boxes = append(boxes, Boundary{TL: tl, BR: br})
		}
	}
	return boxes
}

func captionFits(x, y, width, height int, boxes []Boundary) bool {
	for _, box := range boxes {
		if y <= box.BR.Y && y+height > box.TL.Y && x <= box.BR.X && x+width > box.TL.X {
			return false
		}
	}
	return true
}

// A box blocks every starting column that would put part of the caption
// inside it. Search the gaps between those intervals for the closest fit.
func nearestCaptionColumn(preferred, y, width, height, columns int, boxes []Boundary) (int, bool) {
	type interval struct{ lo, hi int }
	var blocked []interval
	for _, box := range boxes {
		if y <= box.BR.Y && y+height > box.TL.Y {
			blocked = append(blocked, interval{box.TL.X - width, box.BR.X + 1})
		}
	}
	slices.SortFunc(blocked, func(a, b interval) int { return cmp.Compare(a.lo, b.lo) })
	x, found := 0, false
	consider := func(lo, hi int) {
		if lo > hi {
			return
		}
		candidate := max(lo, min(preferred, hi))
		if !found || absInt(candidate-preferred) < absInt(x-preferred) {
			x, found = candidate, true
		}
	}
	start, last := 0, columns-width
	for _, span := range blocked {
		consider(start, min(last, span.lo-1))
		start = max(start, span.hi+1)
	}
	consider(start, last)
	return x, found
}

func horizontalCaptionOffset(position string, height int) int {
	switch {
	case strings.Contains(position, "TOP"):
		return -height
	case strings.Contains(position, "BOTTOM"):
		return 1
	default:
		return 0
	}
}

func drawEndpointLabel(rd RouteDrawer, conn *d2target.Connection, text string, dst bool, x, y int, sx float64) {
	caption := asciicanvas.Caption{Text: text, DisplayWidth: conn.SequenceRole == "message"}
	width, height := caption.Size()
	if sx != 0 && conn.SequenceEndpointSide != "" {
		// A turnaround reuses the endpoint. Reserve a separate caption
		// row on its open side so neither adjacent leg can cross it.
		above := conn.SequenceEndpointSide == "top" || conn.SequenceEndpointSide == "split" && dst == (conn.DstArrow != d2target.NoArrowhead)
		if !above {
			y++
		}
		if dst == (sx > 0) {
			x -= width + 1
		} else {
			x++
		}
		rd.GetCanvas().DrawCaptionAbove(max(x, 0), y, caption)
		return
	}
	if sx != 0 {
		// Horizontal endpoint labels use the lower row unless the grid
		// actually draws the connection caption there.
		captionHeight := 1 + strings.Count(conn.Label, "\n")
		lastCaptionRow := horizontalCaptionOffset(conn.LabelPosition, captionHeight) + captionHeight - 1
		if conn.HasLabel() && lastCaptionRow > 0 {
			y -= height
		} else {
			y++
		}
		if dst == (sx > 0) {
			x -= width + 1
		}
	} else {
		x++
		y--
	}
	if dst {
		x += LabelOffsetX
	}
	if caption.DisplayWidth {
		// After rounding to cells, two endpoint labels can touch even
		// when their measured SVG bounds are clear. Retain both labels.
		canvas := rd.GetCanvas()
		x = max(0, min(x, canvas.Width()-width))
		for i, line := range strings.Split(text, "\n") {
			if canvas.TouchesText(x, y+i, caption.LineWidth(line)) {
				canvas.DrawCaptionAbove(x, y, caption)
				return
			}
		}
		canvas.DrawCaption(x, y, caption)
		return
	}
	for i, line := range strings.Split(text, "\n") {
		for j, ch := range []rune(line) {
			rd.GetCanvas().Set(x+j, y+i, string(ch))
		}
	}
}
