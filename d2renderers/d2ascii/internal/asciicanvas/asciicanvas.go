package asciicanvas

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/charset"
)

type Canvas struct {
	grid        [][]string
	text        map[int][]edgeLabel // the lines of the captions on each row
	labelsAbove map[int][]edgeLabel
}

// Caption is a label and its cell measurement. Existing shapes and
// routes count runes. Sequence captions use terminal grapheme widths.
type Caption struct {
	Text         string
	DisplayWidth bool
}

func (c Caption) LineWidth(line string) int {
	if c.DisplayWidth {
		return uniseg.StringWidth(line)
	}
	return utf8.RuneCountInString(line)
}

func (c Caption) Size() (width, height int) {
	for line := range strings.SplitSeq(c.Text, "\n") {
		width = max(width, c.LineWidth(line))
		height++
	}
	return
}

type edgeLabel struct {
	x int
	Caption
}

func New(width, height int) *Canvas {
	grid := make([][]string, height)
	for i := range grid {
		grid[i] = make([]string, width)
		for j := range grid[i] {
			grid[i][j] = " "
		}
	}
	return &Canvas{grid: grid, text: make(map[int][]edgeLabel)}
}

func (c *Canvas) Set(x, y int, char string) {
	if c.IsInBounds(x, y) {
		c.grid[y][x] = char
	}
}

func (c *Canvas) Get(x, y int) string {
	if c.IsInBounds(x, y) {
		return c.grid[y][x]
	}
	return ""
}

func (c *Canvas) IsInBounds(x, y int) bool {
	return y >= 0 && y < len(c.grid) && x >= 0 && x < len(c.grid[y])
}

func (c *Canvas) Width() int {
	if len(c.grid) > 0 {
		return len(c.grid[0])
	}
	return 0
}

func (c *Canvas) Height() int {
	return len(c.grid)
}

func (c *Canvas) DrawLabel(x, y int, label string) {
	c.DrawCaption(x, y, Caption{Text: label})
}

func (c *Canvas) DrawCaption(x, y int, caption Caption) {
	if !c.IsInBounds(x, y) {
		return
	}
	label := edgeLabel{x: x, Caption: caption}
	for line := range strings.SplitSeq(caption.Text, "\n") {
		if y >= len(c.grid) {
			break
		}
		label.drawLine(c.grid[y], line)
		label.Text = line
		c.text[y] = append(c.text[y], label)
		y++
	}
}

// Use the same cell widths on the grid and on extra rows above a wire.
func (l edgeLabel) drawLine(row []string, line string) {
	x := l.x
	if !l.DisplayWidth {
		// Range yields byte indexes. Count runes so multi-byte characters
		// such as Vietnamese letters occupy one column each.
		for _, ch := range line {
			if x >= 0 && x < len(row) {
				row[x] = string(ch)
			}
			x++
		}
		return
	}
	// Attach zero-width marks to an adjacent cell without splitting graphemes.
	pending := line
	for state := -1; line != "" && x >= 0 && x < len(row); {
		_, rest, width, next := uniseg.FirstGraphemeClusterInString(line, state)
		line, state = rest, next
		if width == 0 {
			continue
		}
		row[x] = pending[:len(pending)-len(rest)]
		pending = rest
		x++
		// A double-width glyph consumes the next cell as well.
		for i := 1; i < width && x < len(row); i++ {
			row[x] = ""
			x++
		}
	}
	if line == "" && pending != "" && x > l.x {
		row[x-1] += pending
	}
}

func (c *Canvas) ContainsAlphaNumeric(x, y int) bool {
	char := c.Get(x, y)
	for _, r := range char {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// InText reports whether one of the cells from x on belongs to a caption, be it
// a letter, a sign or the space between two words.
func (c *Canvas) InText(x, y, width int) bool {
	for _, line := range c.text[y] {
		if x+width > line.x && x < line.x+line.LineWidth(line.Text) {
			return true
		}
	}
	return false
}

// TouchesText includes a cell on either side so independently placed
// captions never run together into one word. An empty cell within the
// canvas continues a wide glyph, while an unused cell holds a space.
func (c *Canvas) TouchesText(x, y, width int) bool {
	if width <= 0 || y < 0 || y >= len(c.grid) {
		return false
	}
	for i := max(0, x-1); i <= min(x+width, len(c.grid[y])-1); i++ {
		if c.grid[y][i] == "" || c.ContainsAlphaNumeric(i, y) {
			return true
		}
	}
	return false
}

// DrawLabelAbove reserves output rows above an edge. Inserting them during
// serialization preserves the grid coordinates used to draw other routes.
func (c *Canvas) DrawLabelAbove(x, y int, text string) {
	c.DrawCaptionAbove(x, y, Caption{Text: text})
}

func (c *Canvas) DrawCaptionAbove(x, y int, caption Caption) {
	if c.labelsAbove == nil {
		c.labelsAbove = make(map[int][]edgeLabel)
	}
	c.labelsAbove[y] = append(c.labelsAbove[y], edgeLabel{x: x, Caption: caption})
}

// VerticalGuide reports whether a stroke continues through a row inserted above y.
func (c *Canvas) VerticalGuide(x, y int, vertical string) bool {
	cell := c.Get(x, y)
	return cell == vertical || (cell != " " && c.Get(x, y-1) == vertical)
}

func (c *Canvas) rowsWithLabels(chars charset.Set) ([][]string, map[int]bool) {
	if len(c.labelsAbove) == 0 {
		return c.grid, nil
	}
	vertical := chars.Vertical()
	labelRows := make(map[int]bool)
	rows := make([][]string, 0, len(c.grid))
	for y, row := range c.grid {
		if labels := c.labelsAbove[y]; len(labels) > 0 {
			// Continue vertical strokes through the extra rows.
			guides := make([]string, len(row))
			for x := range row {
				guides[x] = " "
				if c.VerticalGuide(x, y, vertical) {
					guides[x] = vertical
				}
			}
			for _, label := range labels {
				for line := range strings.SplitSeq(label.Text, "\n") {
					caption := slices.Clone(guides)
					label.drawLine(caption, line)
					labelRows[len(rows)] = true
					rows = append(rows, caption)
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, labelRows
}

func (c *Canvas) ToByteArray(chars charset.Set) []byte {
	out, _ := c.ToByteArrayContext(context.Background(), chars, 0)
	return out
}

// ToByteArrayContext serializes the canvas, including the rows added for
// connection labels. A positive maxCells bounds the expanded grid.
func (c *Canvas) ToByteArrayContext(ctx context.Context, chars charset.Set, maxCells int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if maxCells > 0 && c.Width() > 0 {
		remainingRows := maxCells/c.Width() - c.Height()
		if remainingRows < 0 {
			return nil, fmt.Errorf("text canvas exceeds limit of %d cells", maxCells)
		}
		for y, labels := range c.labelsAbove {
			if y < 0 || y >= c.Height() {
				continue
			}
			for _, label := range labels {
				remainingRows -= 1 + strings.Count(label.Text, "\n")
				if remainingRows < 0 {
					return nil, fmt.Errorf("text canvas exceeds limit of %d cells", maxCells)
				}
			}
		}
	}
	grid, labelRows := c.rowsWithLabels(chars)
	var buf bytes.Buffer
	startRow := 0
	endRow := len(grid) - 1

	for i, row := range grid {
		if strings.TrimSpace(strings.Join(row, "")) != "" {
			startRow = i
			break
		}
	}

	for i := len(grid) - 1; i >= 0; i-- {
		if strings.TrimSpace(strings.Join(grid[i], "")) != "" {
			endRow = i
			break
		}
	}

	startCol := 0
	endCol := 0
	if len(grid) > 0 {
		// Find leftmost column with content
		for col := 0; col < len(grid[0]); col++ {
			hasContent := false
			for row := startRow; row <= endRow; row++ {
				if col < len(grid[row]) && grid[row][col] != " " {
					hasContent = true
					break
				}
			}
			if hasContent {
				startCol = col
				break
			}
		}

		// Find rightmost column with content
		for col := len(grid[0]) - 1; col >= 0; col-- {
			hasContent := false
			for row := startRow; row <= endRow; row++ {
				if col < len(grid[row]) && grid[row][col] != " " {
					hasContent = true
					break
				}
			}
			if hasContent {
				endCol = col
				break
			}
		}
	}

	var prevRouteColumns []int
	var prevRouteType rune
	for i := startRow; i <= endRow; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rowData := grid[i]
		if startCol < len(rowData) {
			rowData = rowData[startCol:]
		}
		if endCol-startCol+1 < len(rowData) {
			rowData = rowData[:endCol-startCol+1]
		}
		line := strings.Join(rowData, "")

		var routeColumns []int
		var routeType rune
		// Preserve label lines even when they contain only spaces or route glyphs.
		isOnlyRouteChars := !labelRows[i]

		verticalChar := []rune(chars.Vertical())[0]
		horizontalChar := []rune(chars.Horizontal())[0]

		for pos, char := range line {
			if char == verticalChar || char == horizontalChar {
				routeColumns = append(routeColumns, pos)
				if routeType == 0 {
					routeType = char
				} else if routeType != char {
					isOnlyRouteChars = false
					break
				}
			} else if char != ' ' {
				isOnlyRouteChars = false
			}
		}

		hasRoutes := len(routeColumns) > 0
		samePattern := len(routeColumns) == len(prevRouteColumns) && routeType == prevRouteType
		if samePattern {
			for j, col := range routeColumns {
				if j >= len(prevRouteColumns) || col != prevRouteColumns[j] {
					samePattern = false
					break
				}
			}
		}

		if isOnlyRouteChars && hasRoutes && samePattern && len(prevRouteColumns) > 0 {
			continue
		}

		if isOnlyRouteChars && hasRoutes {
			prevRouteColumns = routeColumns
			prevRouteType = routeType
		} else {
			prevRouteColumns = nil
			prevRouteType = 0
		}

		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}
