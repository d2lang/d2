package asciishapes

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
	"github.com/d2lang/d2/d2renderers/d2ascii/internal/charset"
	"github.com/d2lang/d2/internal/log"
)

type Context struct {
	Canvas        *asciicanvas.Canvas
	Chars         charset.Set
	FW            float64
	FH            float64
	Scale         float64
	Ctx           context.Context
	SequenceLabel bool
	MarkdownLabel bool
	SideWires     [3]float64 // the nearest to the middle of the shape, highest and lowest connection at its sides
}

const (
	MinLabelPadding     = 2
	LabelOffsetX        = 2
	LabelOffsetY        = 1
	HeadHeight          = 2
	MinCylinderHeight   = 5
	MinStoredDataHeight = 5
	MaxCurveHeight      = 3
)

func (ctx *Context) Calibrate(x, y, w, h float64) (int, int, int, int) {
	xC := int(math.Round((x / ctx.FW) * ctx.Scale))
	yC := int(math.Round((y / ctx.FH) * ctx.Scale))
	wC := int(math.Round((w / ctx.FW) * ctx.Scale))
	hC := int(math.Round((h / ctx.FH) * ctx.Scale))

	log.Debug(ctx.Ctx, "calibrate", slog.Float64("origX", x), slog.Float64("origY", y), slog.Float64("origW", w), slog.Float64("origH", h), slog.Int("x", xC), slog.Int("y", yC), slog.Int("w", wC), slog.Int("h", hC), slog.Float64("FW", ctx.FW), slog.Float64("FH", ctx.FH), slog.Float64("Scale", ctx.Scale))

	return xC, yC, wC, hC
}

// FitRows adjusts the top row and the height of a shape to its label. A label
// in the middle is centered in an odd height. A rectangle less than three rows
// high gets one row between its borders, which is all that a single line needs.
// Place it by its middle, the row where connections meet its sides.
func (ctx *Context) FitRows(y, h float64, y1, hC int, label, labelPosition string, rect bool) (int, int) {
	switch {
	case rect && hC > 1 && h/ctx.FH*ctx.Scale < 3 && !strings.Contains(label, "\n"):
		row := func(y float64) int { return int(math.Round(y / ctx.FH * ctx.Scale)) }
		middle := row(y + h/2 + ctx.SideWires[0])
		top, bottom := middle, middle
		if ctx.SideWires[1] != 0 {
			top = min(top, max(row(y)+1, row(y+h/2+ctx.SideWires[1])))
		}
		if ctx.SideWires[2] != 0 {
			bottom = max(bottom, min(row(y+h)-1, row(y+h/2+ctx.SideWires[2])))
		}
		return top - 1, bottom + 2 - top
	case ctx.MarkdownLabel || label == "" || hC%2 != 0 || !strings.Contains(labelPosition, "INSIDE_MIDDLE"):
	case hC > 2:
		return y1 + 1, hC - 1
	default:
		hC++
	}
	return y1, hC
}

func LabelY(ctx context.Context, y1, y2, h int, label, labelPosition string) int {
	ly := -1
	log.Debug(ctx, "label Y calculation", slog.Int("y1", y1), slog.Int("y2", y2), slog.Int("height", h), slog.String("position", labelPosition))

	if strings.Contains(labelPosition, "OUTSIDE") {
		if strings.Contains(labelPosition, "BOTTOM") {
			ly = y2 + 1
			log.Debug(ctx, "label position outside bottom", slog.Int("y", ly))
		} else if strings.Contains(labelPosition, "TOP") {
			ly = y1 - 1
			log.Debug(ctx, "label position outside top", slog.Int("y", ly))
		}
	} else {
		if strings.Contains(labelPosition, "TOP") {
			ly = y1 + 1
			log.Debug(ctx, "label position inside top", slog.Int("y", ly))
		} else if strings.Contains(labelPosition, "MIDDLE") {
			ly = y1 + h/2
			log.Debug(ctx, "label position inside middle", slog.Int("y", ly))
		} else if strings.Contains(labelPosition, "BOTTOM") {
			ly = y2 - 1
			log.Debug(ctx, "label position inside bottom", slog.Int("y", ly))
		}
	}
	return ly
}

// OutlineRows returns the rows that a page, a package or a document needs to
// draw its label clear of the outline. A fold or a tab takes two rows above
// the label and the curve of a document two rows below it. The layout of a
// sequence diagram fixes the rows of its headers and notes.
func (ctx *Context) OutlineRows(label, labelPosition string) int {
	if ctx.SequenceLabel || label == "" || strings.Contains(labelPosition, "OUTSIDE") {
		return 0
	}
	return 4 + strings.Count(label, "\n")
}

// fitOutline grows a package or a document to hold its label.
func (ctx *Context) fitOutline(width, height int, label, labelPosition string) (int, int) {
	rows := ctx.OutlineRows(label, labelPosition)
	if rows > 0 {
		columns, _ := (asciicanvas.Caption{Text: label}).Size()
		width = max(width, columns+MinLabelPadding)
	}
	return width, max(height, rows)
}

// drawClearLabel draws the label of a shape within the rows top to bottom,
// which the outline leaves free.
func (ctx *Context) drawClearLabel(x1, y1, y2, width, height, top, bottom int, label, labelPosition string) {
	columns, rows := (asciicanvas.Caption{Text: label}).Size()
	ly := LabelY(ctx.Ctx, y1, y2, height, label, labelPosition)
	if !ctx.SequenceLabel && !strings.Contains(labelPosition, "OUTSIDE") {
		ly = max(top, min(ly, bottom+1-rows))
	}
	ctx.Canvas.DrawLabel(x1+(width-columns)/2, ly, label)
}

func DrawShapeLabel(ctx *Context, x1, y1, x2, y2, width, height int, label, labelPosition string) {
	if label == "" {
		log.Debug(ctx.Ctx, "no label to draw")
		return
	}
	log.Debug(ctx.Ctx, "drawing shape label", slog.String("label", label), slog.Int("x1", x1), slog.Int("y1", y1), slog.Int("x2", x2), slog.Int("y2", y2), slog.Int("width", width), slog.Int("height", height))

	ly := LabelY(ctx.Ctx, y1, y2, height, label, labelPosition)

	if ctx.SequenceLabel || ctx.MarkdownLabel {
		caption := asciicanvas.Caption{Text: label, DisplayWidth: true}
		columns, rows := caption.Size()
		if strings.Contains(labelPosition, "MIDDLE") {
			ly = y1 + (y2-y1+1-rows)/2
		} else if strings.Contains(labelPosition, "BOTTOM") && !strings.Contains(labelPosition, "OUTSIDE") {
			ly -= rows - 1
		}
		ctx.Canvas.DrawCaption(x1+(width-columns)/2, ly, caption)
		return
	}
	lines := strings.Split(label, "\n")
	maxLineLen := 0
	for _, line := range lines {
		if utf8.RuneCountInString(line) > maxLineLen {
			maxLineLen = utf8.RuneCountInString(line)
		}
	}

	lx := x1 + (width-maxLineLen)/2
	log.Debug(ctx.Ctx, "label position calculated", slog.Int("x", lx), slog.Int("y", ly))
	ctx.Canvas.DrawLabel(lx, ly, label)
}

// DrawBoxLabel draws the label of a rectangle. The layout moves a title to one
// side to clear a port or a connection that enters in the middle.
func DrawBoxLabel(ctx *Context, x1, y1, x2, y2 int, label, labelPosition string) {
	left, width := x1, x2-x1
	if columns, _ := (asciicanvas.Caption{Text: label}).Size(); columns+4 < width && !ctx.SequenceLabel {
		if strings.Contains(labelPosition, "LEFT") {
			width = columns + 4
		} else if strings.Contains(labelPosition, "RIGHT") {
			left, width = x2-columns-3, columns+3
		}
	}
	DrawShapeLabel(ctx, left, y1, x2, y2, width, y2-y1, label, labelPosition)
}

func AdjustWidthForLabel(ctx *Context, x, y, w, h float64, width int, label string) int {
	if label == "" {
		log.Debug(ctx.Ctx, "no label, keeping width", slog.Int("width", width))
		return width
	}

	columns, _ := (asciicanvas.Caption{Text: label, DisplayWidth: ctx.SequenceLabel || ctx.MarkdownLabel}).Size()
	originalWidth := width
	availableSpace := width - columns
	log.Debug(ctx.Ctx, "width adjustment for label", slog.String("label", label), slog.Int("chars", columns), slog.Int("width", width), slog.Int("available", availableSpace))

	if availableSpace < MinLabelPadding {
		width = columns + MinLabelPadding
		log.Debug(ctx.Ctx, "insufficient space, expanding width", slog.Int("original", originalWidth), slog.Int("new", width), slog.Int("minPadding", MinLabelPadding))
		return width
	}

	if availableSpace%2 == 1 {
		width = width - 1
		log.Debug(ctx.Ctx, "odd spacing, adjusting for centering", slog.Int("original", originalWidth), slog.Int("new", width))
		return width
	}

	log.Debug(ctx.Ctx, "width unchanged", slog.Int("width", width))
	return width
}
