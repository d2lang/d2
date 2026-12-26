package asciiroute

import (
	"context"
	"fmt"
	"log/slog"
	"math"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
)

func drawSegmentBetweenPoints(ctx context.Context, rd RouteDrawer, start, end *geo.Point, segmentIndex int, conn d2target.Connection,
	corners, arrows, turnDir map[string]string, frmBoundary, toBoundary Boundary, labelPos *RouteLabelPosition, label string) {

	ax, ay := start.X, start.Y
	cx, cy := end.X, end.Y

	log.Debug(ctx, "drawing segment", slog.Int("index", segmentIndex-1), slog.Float64("x1", ax), slog.Float64("y1", ay), slog.Float64("x2", cx), slog.Float64("y2", cy))

	sx := cx - ax
	sy := cy - ay
	step := math.Max(math.Abs(sx), math.Abs(sy))
	if step == 0 {
		log.Debug(ctx, "zero-length segment, skipping")
		return
	}
	sx /= step
	sy /= step

	log.Debug(ctx, "step vector", slog.Float64("x", sx), slog.Float64("y", sy), slog.Float64("steps", step))

	fx, fy := ax, ay
	// A wide arc or a long sequence caption can put a tip past
	// 200 columns. Bound the walk by the allocated grid.
	limit := MaxRouteAttempts
	if conn.SequenceRole == "message" || conn.IsCurve {
		canvas := rd.GetCanvas()
		limit = max(limit, 2+max(canvas.Width(), canvas.Height()))
	}
	attempt := 0
	x := int(math.Round(ax))
	y := int(math.Round(ay))

	// The label is drawn after the whole segment so later route characters
	// cannot overwrite it. Route drawing skips alphanumeric cells but not
	// spaces, so drawing mid-segment lets a "-" land on a space in the label.
	labelX, labelY := 0, 0
	drawLabel := false
	var arrowheads []Point

	for {
		attempt++
		if x == int(math.Round(cx)) && y == int(math.Round(cy)) || attempt == limit {
			if attempt == limit {
				log.Debug(ctx, "max route attempts reached", slog.Int("attempts", limit))
			} else {
				log.Debug(ctx, "reached segment endpoint", slog.Int("x", x), slog.Int("y", y))
			}
			break
		}
		x = int(math.Round(fx))
		y = int(math.Round(fy))

		// Skip if out of bounds or contains alphanumeric character
		if !isInBounds(rd, x, y) {
			log.Debug(ctx, "position out of bounds, skipping", slog.Int("x", x), slog.Int("y", y))
			fx += sx
			fy += sy
			continue
		}
		if containsAlphaNumeric(rd, x, y) {
			log.Debug(ctx, "position contains alphanumeric, skipping", slog.Int("x", x), slog.Int("y", y))
			fx += sx
			fy += sy
			continue
		}

		// Draw the appropriate character at this position
		arrow, drewArrow := drawRoutePoint(rd, x, y, sx, sy, segmentIndex, len(conn.Route), ax, ay, cx, cy,
			conn, corners, arrows, turnDir, frmBoundary, toBoundary)
		if drewArrow && labelPos != nil {
			arrowheads = append(arrowheads, arrow)
		}

		// Remember where the label belongs; it is drawn once the segment is done
		if labelPos != nil && labelPos.ShouldDrawAt(segmentIndex-1, x, y, ax, ay, sx, sy) {
			labelX, labelY = x, y
			drawLabel = true
		}

		fx += sx
		fy += sy
	}

	if drawLabel {
		drawConnectionLabel(rd, labelPos, label, conn.LabelPosition, labelX, labelY, sx, sy, start, end, conn, arrowheads)
	}
}

// drawRoutePoint reports the cell occupied by an arrowhead, which can sit one
// cell back from the geometric endpoint when the route meets a shape.
func drawRoutePoint(rd RouteDrawer, x, y int, sx, sy float64, segmentIndex, routeLen int,
	ax, ay, cx, cy float64, conn d2target.Connection, corners, arrows, turnDir map[string]string,
	frmBoundary, toBoundary Boundary) (Point, bool) {

	canvas := rd.GetCanvas()
	key := fmt.Sprintf("%d_%d", x, y)
	existingChar := canvas.Get(x, y)

	// At a crossing, keep the tip of a wire drawn earlier.
	if conn.SequenceRole == "" && existingChar != " " && isArrow(rd, existingChar) {
		return Point{}, false
	}
	// Check for corners first
	if char, ok := corners[turnDir[key]]; ok {
		log.Debug(rd.GetContext(), "drawing corner", slog.Int("x", x), slog.Int("y", y), slog.String("char", char), slog.String("direction", turnDir[key]))
		// Two branches that turn onto the same port's stem share a single
		// junction. Both segments paint their corner, so retain the join.
		if (frmBoundary.port || toBoundary.port) && existingChar != " " && existingChar != char {
			c := rd.GetChars()
			for _, join := range [][3]string{
				{c.TopLeftCorner(), c.TopRightCorner(), c.TDown()},
				{c.BottomLeftCorner(), c.BottomRightCorner(), c.TUp()},
				{c.TopLeftCorner(), c.BottomLeftCorner(), c.TRight()},
				{c.TopRightCorner(), c.BottomRightCorner(), c.TLeft()},
			} {
				if (char == join[0] || char == join[1]) && (existingChar == join[0] || existingChar == join[1] || existingChar == join[2]) {
					char = join[2]
					break
				}
			}
		}
		canvas.Set(x, y, char)
		return Point{}, false
	}

	if segmentIndex == routeLen-1 && x == int(math.Round(cx)) && y == int(math.Round(cy)) {
		if conn.DstLabel != nil {
			drawEndpointLabel(rd, &conn, conn.DstLabel.Label, true, int(cx), int(cy), sx)
		}
		if conn.DstArrow != d2target.NoArrowhead {
			mark := arrowGlyph(&conn, conn.DstArrow, sx, sy, arrows)
			return drawArrowhead(rd, x, y, sx, sy, mark), true
		}
	}
	if segmentIndex == 1 && x == int(math.Round(ax)) && y == int(math.Round(ay)) {
		if conn.SrcLabel != nil {
			drawEndpointLabel(rd, &conn, conn.SrcLabel.Label, false, int(ax), int(ay), sx)
		}
		if conn.SrcArrow != d2target.NoArrowhead {
			canvas.Set(x, y, arrowGlyph(&conn, conn.SrcArrow, -sx, -sy, arrows))
			return Point{X: x, Y: y}, true
		}
	}

	// Default: draw route segment
	log.Debug(rd.GetContext(), "drawing route segment", slog.Int("x", x), slog.Int("y", y), slog.String("existing", string(existingChar)))
	drawRouteSegment(rd.GetContext(), rd, x, y, sx, sy, frmBoundary, toBoundary)
	return Point{}, false
}

func drawRouteSegment(ctx context.Context, rd RouteDrawer, x, y int, sx, sy float64, frmBoundary, toBoundary Boundary) {
	if !isInBounds(rd, x, y) {
		return
	}

	canvas := rd.GetCanvas()
	existingChar := canvas.Get(x, y)
	overWrite := existingChar != " "

	if sx == 0 { // Vertical line
		log.Debug(ctx, "drawing vertical segment", slog.Int("x", x), slog.Int("y", y), slog.Bool("overwrite", overWrite), slog.String("existing", string(existingChar)))
		drawVerticalSegment(ctx, rd, x, y, sy, overWrite, frmBoundary, toBoundary)
	} else { // Horizontal line
		log.Debug(ctx, "drawing horizontal segment", slog.Int("x", x), slog.Int("y", y), slog.Bool("overwrite", overWrite), slog.String("existing", string(existingChar)))
		drawHorizontalSegment(ctx, rd, x, y, sx, overWrite, frmBoundary, toBoundary)
	}

	newChar := canvas.Get(x, y)
	if newChar != existingChar {
		log.Debug(ctx, "character placed", slog.String("from", string(existingChar)), slog.String("to", string(newChar)), slog.Int("x", x), slog.Int("y", y))
	}
}

func drawVerticalSegment(ctx context.Context, rd RouteDrawer, x, y int, sy float64, overWrite bool, frmBoundary, toBoundary Boundary) {
	canvas := rd.GetCanvas()
	chars := rd.GetChars()

	if overWrite && shouldDrawTJunction(rd, x, y, frmBoundary, toBoundary, true) {
		if sy > 0 {
			log.Debug(ctx, "drawing T-junction down", slog.Int("x", x), slog.Int("y", y))
			canvas.Set(x, y, chars.TDown())
		} else {
			log.Debug(ctx, "drawing T-junction up", slog.Int("x", x), slog.Int("y", y))
			canvas.Set(x, y, chars.TUp())
		}
	} else if overWrite && shouldSkipOverwrite(rd, x, y, frmBoundary, toBoundary) {
		log.Debug(ctx, "skipping overwrite", slog.Int("x", x), slog.Int("y", y))
	} else {
		log.Debug(ctx, "drawing vertical line", slog.Int("x", x), slog.Int("y", y))
		canvas.Set(x, y, chars.Vertical())
	}
}

func drawHorizontalSegment(ctx context.Context, rd RouteDrawer, x, y int, sx float64, overWrite bool, frmBoundary, toBoundary Boundary) {
	canvas := rd.GetCanvas()
	chars := rd.GetChars()

	if overWrite && shouldDrawTJunction(rd, x, y, frmBoundary, toBoundary, false) {
		if sx > 0 {
			log.Debug(ctx, "drawing T-junction right", slog.Int("x", x), slog.Int("y", y))
			canvas.Set(x, y, chars.TRight())
		} else {
			log.Debug(ctx, "drawing T-junction left", slog.Int("x", x), slog.Int("y", y))
			canvas.Set(x, y, chars.TLeft())
		}
	} else {
		log.Debug(ctx, "drawing horizontal line", slog.Int("x", x), slog.Int("y", y))
		canvas.Set(x, y, chars.Horizontal())
	}
}

// A sequence cross can stop in transit or reach the actor. Choose the
// mark per endpoint so the other end of a two-way call keeps its arrow.
func arrowGlyph(conn *d2target.Connection, head d2target.Arrowhead, sx, sy float64, arrows map[string]string) string {
	if conn.SequenceLost || conn.SequenceRole == "message" && head == d2target.CrossArrowhead {
		return "X"
	}
	return arrows[fmt.Sprintf("%d%d", geo.Sign(sx), geo.Sign(sy))]
}

func isArrow(rd RouteDrawer, ch string) bool {
	chars := rd.GetChars()
	switch ch {
	case chars.ArrowDown(), chars.ArrowUp(), chars.ArrowLeft(), chars.ArrowRight():
		return true
	}
	return false
}

func drawArrowhead(rd RouteDrawer, x, y int, sx, sy float64, mark string) Point {
	canvas := rd.GetCanvas()
	dx, dy := int(math.Round(sx)), int(math.Round(sy))

	// Check if we're about to place arrow on a shape boundary character.
	// In front of a title it is the border of a container that the wire enters.
	if canvas.IsInBounds(x, y) &&
		isShapeBoundaryChar(rd, canvas.Get(x, y)) && !canvas.InText(x+dx, y+dy, 1) {
		// Place arrow one step back to avoid touching boundary
		arrowX := x - dx
		arrowY := y - dy
		if canvas.IsInBounds(arrowX, arrowY) {
			x, y = arrowX, arrowY
		}
	}
	canvas.Set(x, y, mark)
	return Point{X: x, Y: y}
}

// Drawing helper functions

func isInBounds(rd RouteDrawer, x, y int) bool {
	return rd.GetCanvas().IsInBounds(x, y)
}

func containsAlphaNumeric(rd RouteDrawer, x, y int) bool {
	return rd.GetCanvas().ContainsAlphaNumeric(x, y)
}

func isShapeBoundaryChar(rd RouteDrawer, char string) bool {
	chars := rd.GetChars()
	return char == chars.Horizontal() || char == chars.Vertical() ||
		char == chars.TopLeftCorner() || char == chars.TopRightCorner() ||
		char == chars.BottomLeftCorner() || char == chars.BottomRightCorner() ||
		char == chars.TopLeftArc() || char == chars.TopRightArc() ||
		char == chars.BottomLeftArc() || char == chars.BottomRightArc()
}

func shouldDrawTJunction(rd RouteDrawer, x, y int, frmBoundary, toBoundary Boundary, isVertical bool) bool {
	canvas := rd.GetCanvas()
	chars := rd.GetChars()
	if isVertical {
		// Check if we're crossing a horizontal boundary line
		if (y == frmBoundary.BR.Y || y == frmBoundary.TL.Y) &&
			canvas.Get(x, y) == chars.Horizontal() {
			return true
		}
		if (y == toBoundary.BR.Y || y == toBoundary.TL.Y) &&
			canvas.Get(x, y) == chars.Horizontal() {
			return true
		}
	} else {
		// Check if we're crossing a vertical boundary line
		if (x == frmBoundary.BR.X-1 || x == frmBoundary.TL.X-1) &&
			canvas.Get(x, y) == chars.Vertical() {
			return true
		}
		if (x == toBoundary.BR.X-1 || x == toBoundary.TL.X-1) &&
			canvas.Get(x, y) == chars.Vertical() {
			return true
		}
	}
	return false
}

func shouldSkipOverwrite(rd RouteDrawer, x, y int, frmBoundary, toBoundary Boundary) bool {
	canvas := rd.GetCanvas()
	chars := rd.GetChars()
	if (canvas.Get(x, y) == chars.Underscore() && (y == frmBoundary.BR.Y || y == toBoundary.BR.Y)) ||
		(canvas.Get(x, y) == chars.Overline() && (y == frmBoundary.TL.Y || y == toBoundary.TL.Y)) {
		return true
	}
	return false
}
