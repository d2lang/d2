package asciishapes

import (
	"fmt"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
)

func DrawPage(ctx *Context, x, y, w, h float64, label, labelPosition string, sequenceNote bool) {

	x1, y1, wC, hC := ctx.Calibrate(x, y, w, h)
	if rows := ctx.OutlineRows(label, labelPosition); hC <= rows {
		hC = rows
	} else if !sequenceNote {
		y1, hC = ctx.FitRows(y, h, y1, hC, label, labelPosition, false)
	}
	adjusted := AdjustWidthForLabel(ctx, x, y, w, h, wC, label)
	if sequenceNote {
		// Centering may cost one column. Keep the rightmost bar covered.
		adjusted = max(adjusted, wC)
	}
	wC = adjusted
	x2, y2 := x1+wC-1, y1+hC-1
	corners := map[string]string{
		fmt.Sprintf("%d_%d", x1, y1): ctx.Chars.TopLeftCorner(),
		fmt.Sprintf("%d_%d", x2, y1): ctx.Chars.TopRightCorner(),
		fmt.Sprintf("%d_%d", x1, y2): ctx.Chars.BottomLeftCorner(),
		fmt.Sprintf("%d_%d", x2, y2): ctx.Chars.BottomRightCorner(),
	}

	for xi := x1; xi <= x2; xi++ {
		for yi := y1; yi <= y2; yi++ {
			key := fmt.Sprintf("%d_%d", xi, yi)
			if val, ok := corners[key]; ok {
				ctx.Canvas.Set(xi, yi, val)
			} else if xi == x1 || xi == x2 {
				ctx.Canvas.Set(xi, yi, ctx.Chars.Vertical())
			} else if yi == y1 || yi == y2 {
				ctx.Canvas.Set(xi, yi, ctx.Chars.Horizontal())
			} else if sequenceNote {
				// Shared notes cover activation bars and actor group borders.
				ctx.Canvas.Set(xi, yi, " ")
			}
		}
	}
	// The fold
	ctx.Canvas.Set(x2, y1, " ")
	ctx.Canvas.Set(x2-1, y1, ctx.Chars.TopRightCorner())
	ctx.Canvas.Set(x2-1, y1+1, ctx.Chars.Backslash())
	ctx.Canvas.Set(x2, y1+1, ctx.Chars.TopRightCorner())

	if ctx.SequenceLabel {
		DrawShapeLabel(ctx, x1, y1, x2, y2, wC, hC, label, labelPosition)
		return
	}
	top := y1 + 1
	if columns, _ := (asciicanvas.Caption{Text: label}).Size(); x1+(wC+columns)/2 >= x2-1 {
		top++ // The label reaches the fold.
	}
	ctx.drawClearLabel(x1, y1, y2, wC, hC, top, y2-1, label, labelPosition)
}
