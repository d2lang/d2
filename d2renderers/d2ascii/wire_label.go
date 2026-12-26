package d2ascii

import (
	"strings"

	"github.com/d2lang/d2/d2renderers/d2ascii/internal/asciicanvas"
)

type wireLabel struct {
	x, y   int
	text   string
	insert bool // the label needs a separate row
}

func (r *routeDrawer) QueueWireLabel(x, y int, text string, insert bool) {
	r.wireLabels = append(r.wireLabels, wireLabel{x, y, text, insert})
}

func (a *ASCIIartist) drawWireLabel(label wireLabel) {
	c, vertical := a.canvas, a.chars.Vertical()
	x := max(0, min(label.x, c.Width()-1))
	y := max(0, min(label.y, c.Height()-1))
	caption := asciicanvas.Caption{Text: label.text, DisplayWidth: true}
	width, height := caption.Size()

	// Only the gap containing this wire can belong to its caption. Look
	// at most one label width to either side, including a cell for padding.
	gap := func(blocked func(int) bool) (int, int) {
		left, right := x, x+1
		for left > max(0, x-width) && !blocked(left-1) {
			left--
		}
		for right < min(c.Width(), x+width+1) && !blocked(right) {
			right++
		}
		return left, right
	}
	center := func(left, right, size int) int {
		// Leave a blank next to each neighbor when there is room.
		if left > 0 && left < x && right-left > size {
			left++
		}
		if right < c.Width() && right > x+1 && right-left > size {
			right--
		}
		return max(left, min(x-size/2, right-size))
	}

	// A multiline caption needs a clear rectangle across all its rows.
	blocked := func(col int) bool {
		want := " "
		if col == x {
			want = vertical
		}
		for row := y; row < y+height; row++ {
			if c.Get(col, row) != want {
				return true
			}
		}
		return false
	}
	if !label.insert && !blocked(x) {
		left, right := gap(blocked)
		if right-left >= width {
			start := center(left, right, width)
			// Don't let adjacent captions run together.
			clear := true
			for row := y; row < y+height; row++ {
				if c.TouchesText(start, row, width) {
					clear = false
					break
				}
			}
			if clear {
				c.DrawCaption(start, y, caption)
				return
			}
		}
	}

	// Insert on the clearer side of the row. A bottom border, for example,
	// still has two walls above it, but neither below. Keep the original
	// wire to join the new rows and wrap only in a narrow gap.
	space := func(row int) (int, int) {
		return gap(func(col int) bool { return c.VerticalGuide(col, row, vertical) })
	}
	left, right := space(y)
	if !label.insert && right-left < width && y+1 < c.Height() {
		if l, r := space(y + 1); r-l > right-left {
			left, right, y = l, r, y+1
		}
	}
	if width > right-left {
		caption.Text = wrapCaption(label.text, "", right-left)
	}
	for line := range strings.SplitSeq(caption.Text, "\n") {
		caption.Text = line
		c.DrawCaptionAbove(center(left, right, caption.LineWidth(line)), y, caption)
	}
}
