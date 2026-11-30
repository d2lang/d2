package asciishapes

import (
	"log/slog"
	"strconv"
	"unicode/utf8"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/log"
)

func DrawSQLTable(ctx *Context, x, y, w, h float64, shape d2target.Shape) {
	log.Debug(ctx.Ctx, "drawing sql table", slog.Float64("x", x), slog.Float64("y", y), slog.Float64("w", w), slog.Float64("h", h), slog.String("label", shape.Label))

	x1, y1, wC, hC := ctx.Calibrate(x, y, w, h)
	x2, y2 := x1+wC, y1+hC

	DrawBorder(ctx, x1, y1, x2, y2)

	if len(shape.Columns) == 0 {
		DrawShapeLabel(ctx, x1, y1, x2, y2, wC, hC, shape.Label, shape.LabelPosition)
		return
	}

	currentY := y1 + 1

	if shape.Label != "" {
		currentY = DrawHeader(ctx, x1, currentY, x2, wC, shape.Label)
	}

	var keyOrdinals map[int]int
	badgeWidth := 0
	if len(shape.PrimaryKey) > 0 {
		// There is no row divider or shared cell in a text table.
		keyOrdinals = make(map[int]int, len(shape.PrimaryKey))
		for index, row := range shape.PrimaryKey {
			keyOrdinals[row] = index + 1
		}
		badgeWidth = len("PK") + len(strconv.Itoa(len(shape.PrimaryKey))) + 1
		for _, column := range shape.Columns {
			if wC-badgeWidth < utf8.RuneCountInString(column.Name.Label)+utf8.RuneCountInString(column.Type.Label)+3 {
				badgeWidth = 0
				break
			}
		}
	}
	for index, column := range shape.Columns {
		if currentY >= y2 {
			break
		}

		if ordinal := keyOrdinals[index]; ordinal != 0 && badgeWidth > 0 {
			badge := "PK" + strconv.Itoa(ordinal)
			ctx.Canvas.DrawLabel(x2-len(badge)-1, currentY, badge)
		}
		DrawFieldWithType(ctx, x1, x2-badgeWidth, currentY, wC-badgeWidth, column.Name.Label, column.Type.Label)
		currentY++
	}
}
