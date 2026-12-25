package asciiroute

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
	"github.com/d2lang/d2/d2renderers/d2ascii/internal/charset"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/geo"
)

const (
	MaxRouteAttempts = 200
	LabelOffsetX     = 2
)

type Point struct {
	X int
	Y int
}

type Boundary struct {
	TL   Point
	BR   Point
	port bool
}

func (b *Boundary) Contains(x int, y int) bool {
	return x >= b.TL.X && x <= b.BR.X && y >= b.TL.Y && y <= b.BR.Y
}

func (b *Boundary) onEdge(x, y int) bool {
	return b.Contains(x, y) && (x == b.TL.X || x == b.BR.X || y == b.TL.Y || y == b.BR.Y)
}

func NewBoundary(tl, br Point) *Boundary {
	return &Boundary{
		TL: tl,
		BR: br,
	}
}

type RouteDrawer interface {
	GetCanvas() *asciicanvas.Canvas
	GetChars() charset.Set
	GetDiagram() *d2target.Diagram
	GetFontWidth() float64
	GetFontHeight() float64
	GetScale() float64
	GetBoundaryForShape(s d2target.Shape) (Point, Point)
	CalibrateXY(x, y float64) (float64, float64)
	GetContext() context.Context
}

func (g *Grid) DrawRoute(rd RouteDrawer, conn d2target.Connection) {
	routes := conn.Route
	label := conn.Label
	ctx := rd.GetContext()

	log.Debug(ctx, "starting edge route", slog.String("src", conn.Src), slog.String("dst", conn.Dst))
	log.Debug(ctx, "initial route points", slog.Int("count", len(routes)))
	for i, pt := range routes {
		log.Debug(ctx, "route point", slog.Int("index", i), slog.Float64("x", pt.X), slog.Float64("y", pt.Y))
	}

	frmShapeBoundary, toShapeBoundary := getConnectionBoundaries(rd, conn.Src, conn.Dst)
	log.Debug(ctx, "boundaries", slog.Int("srcTLX", frmShapeBoundary.TL.X), slog.Int("srcTLY", frmShapeBoundary.TL.Y), slog.Int("srcBRX", frmShapeBoundary.BR.X), slog.Int("srcBRY", frmShapeBoundary.BR.Y), slog.Int("dstTLX", toShapeBoundary.TL.X), slog.Int("dstTLY", toShapeBoundary.TL.Y), slog.Int("dstBRX", toShapeBoundary.BR.X), slog.Int("dstBRY", toShapeBoundary.BR.Y))

	grid := g.gridRoute(rd, &conn, frmShapeBoundary, toShapeBoundary)
	if grid != nil {
		// Inserting an elbow changes both the last segment and label indices.
		routes, conn.Route = slices.Clone(grid), grid
		if _, ok := g.hosts[conn.ID]; ok {
			g.hosts[conn.ID] = grid
		}
	} else {
		routes = processRoute(ctx, rd, routes, frmShapeBoundary, toShapeBoundary)
	}
	if n := len(routes); n > 1 {
		routes[0] = leaveText(rd, routes[0], routes[1])
		routes[n-1] = leaveText(rd, routes[n-1], routes[n-2])
	}

	turnDir := calculateTurnDirections(routes)
	log.Debug(ctx, "turn directions calculated", slog.Int("count", len(turnDir)))
	for key, dir := range turnDir {
		log.Debug(ctx, "turn direction", slog.String("key", key), slog.String("dir", dir))
	}

	var labelPos *RouteLabelPosition
	if strings.TrimSpace(label) != "" {
		labelPos = calculateBestLabelPosition(rd, routes, label)
		if grid != nil && labelPos != nil {
			i := labelPos.I
			width, height := (asciicanvas.Caption{Text: label}).Size()
			if math.Abs(grid[i].X-grid[i+1].X) <= float64(width) || height > 1 {
				// A vertical or short span has no caption space. Inserting
				// a row also keeps parallel captions out of one another.
				y := int(math.Round((grid[i].Y + grid[i+1].Y) / 2))
				x := max(0, min(labelPos.X, rd.GetCanvas().Width()-width))
				rd.GetCanvas().DrawLabelAbove(x, y, label)
				labelPos = nil
			}
		}
		if grid == nil && labelPos == nil && len(routes) > 0 {
			// The whole wire rounds to one cell, so its label needs a row.
			width, _ := (asciicanvas.Caption{Text: label}).Size()
			rd.GetCanvas().DrawLabelAbove(max(0, int(math.Round(routes[0].X))-width/2), int(math.Round(routes[0].Y)), label)
		}
		if labelPos != nil {
			log.Debug(ctx, "label position calculated", slog.Int("segmentIndex", labelPos.I), slog.Int("x", labelPos.X), slog.Int("y", labelPos.Y), slog.Float64("maxDiff", labelPos.MaxDiff))
		}
	}

	corners, arrows := getCharacterMaps(rd)

	log.Debug(ctx, "drawing segments", slog.Int("count", len(routes)-1))
	// Merging or splitting legs changes which one is the last.
	drawn := conn
	drawn.Route = routes
	for i := 1; i < len(routes); i++ {
		log.Debug(ctx, "drawing segment", slog.Int("index", i-1), slog.Float64("x1", routes[i-1].X), slog.Float64("y1", routes[i-1].Y), slog.Float64("x2", routes[i].X), slog.Float64("y2", routes[i].Y))
		drawSegmentBetweenPoints(ctx, rd, routes[i-1], routes[i], i, drawn, corners, arrows, turnDir, frmShapeBoundary, toShapeBoundary, labelPos, label)
	}
	drawShortLegs(rd, &conn, routes, corners, arrows, frmShapeBoundary, toShapeBoundary)
	log.Debug(ctx, "edge route completed", slog.String("src", conn.Src), slog.String("dst", conn.Dst))
}

// leaveText returns the first cell on the leg from an end of a wire to the next
// point that no title covers, or the end if there is none. An arrowhead under
// the title of its box or of a container would be missing.
func leaveText(rd RouteDrawer, end, next *geo.Point) *geo.Point {
	dx, dy := float64(geo.Sign(next.X-end.X)), float64(geo.Sign(next.Y-end.Y))
	for p := *end; ; p.X, p.Y = p.X+dx, p.Y+dy {
		if !rd.GetCanvas().InText(int(math.Round(p.X)), int(math.Round(p.Y)), 1) {
			return &p
		}
		if p == *next {
			return end
		}
	}
}

// drawShortLegs completes a wire whose first or last leg has no length: its
// box leaves a single free cell, so both points of the leg round into it.
// That cell still has to show the arrowhead or, without one, the corner or
// the stroke that joins the box.
func drawShortLegs(rd RouteDrawer, conn *d2target.Connection, routes []*geo.Point, corners, arrows map[string]string, from, to Boundary) {
	n, raw, canvas := len(routes), conn.Route, rd.GetCanvas()
	if n < 2 || len(raw) < 2 {
		return
	}
	for _, dst := range []bool{false, true} {
		at, bend, next := 0, 1, 2
		end, inner, head, text := raw[0], raw[1], conn.SrcArrow, conn.SrcLabel
		if dst {
			at, bend, next = n-1, n-2, n-3
			end, inner, head, text = raw[len(raw)-1], raw[len(raw)-2], conn.DstArrow, conn.DstLabel
		}
		p := *routes[at]
		if p != *routes[bend] {
			continue
		}
		x, y := int(math.Round(p.X)), int(math.Round(p.Y))
		// The rounded leg has no direction. Take it from the layout's route.
		dx, dy := end.X-inner.X, end.Y-inner.Y
		glyph := rd.GetChars().Vertical()
		if math.Abs(dx) > math.Abs(dy) {
			dy, glyph = 0, rd.GetChars().Horizontal()
		} else {
			dx = 0
		}
		if text != nil {
			labelX, labelY := x, y
			if dx == 0 {
				// The row above is the border of a box. Write beside the
				// wire: the source label to its left, the other to its right.
				labelY++
				if !dst {
					width, _ := (asciicanvas.Caption{Text: text.Label}).Size()
					labelX -= width + 2
				}
			}
			drawEndpointLabel(rd, conn, text.Label, dst, labelX, labelY, dx)
		}
		// If both ends share the cell, it shows the arrowhead of the destination.
		if !dst && conn.DstArrow != d2target.NoArrowhead && p == *routes[n-1] ||
			isArrow(rd, canvas.Get(x, y)) || containsAlphaNumeric(rd, x, y) || from.onEdge(x, y) || to.onEdge(x, y) {
			continue
		}
		if head != d2target.NoArrowhead {
			glyph = arrowGlyph(conn, head, dx, dy, arrows)
		} else if n > 2 {
			turn := fmt.Sprintf("%d%d%d%d", geo.Sign(-dx), geo.Sign(-dy), geo.Sign(routes[next].X-p.X), geo.Sign(routes[next].Y-p.Y))
			if corner, ok := corners[turn]; ok {
				glyph = corner
			}
		}
		if glyph != "" {
			canvas.Set(x, y, glyph)
		}
	}
}

func getCharacterMaps(rd RouteDrawer) (corners, arrows map[string]string) {
	chars := rd.GetChars()
	corners = map[string]string{
		"-100-1": chars.BottomLeftCorner(), "0110": chars.BottomLeftCorner(),
		"-1001": chars.TopLeftCorner(), "0-110": chars.TopLeftCorner(),
		"0-1-10": chars.TopRightCorner(), "1001": chars.TopRightCorner(),
		"01-10": chars.BottomRightCorner(), "100-1": chars.BottomRightCorner(),
	}
	arrows = map[string]string{
		"0-1": chars.ArrowUp(), "10": chars.ArrowRight(), "01": chars.ArrowDown(), "-10": chars.ArrowLeft(),
	}
	return
}

func absInt(a int) int {
	return int(math.Abs(float64(a)))
}
