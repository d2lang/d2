package gridmap

import (
	"strings"

	"github.com/rivo/uniseg"

	"github.com/d2lang/d2/d2ast"
)

// Align preserves the source spelling of every token. Leave malformed maps
// alone, so an edit in progress never silently changes the shape of the grid.
func Align(block *d2ast.BlockString) string {
	type cell struct {
		raw   string
		width int
	}
	var cells []cell
	var widths []int
	m, err := parse(block, func(column int, raw string) {
		if column == len(widths) {
			widths = append(widths, 0)
		}
		w := uniseg.StringWidth(raw)
		widths[column] = max(widths[column], w)
		cells = append(cells, cell{raw, w})
	})
	if err != nil {
		return block.Value
	}

	// An outlier in every column can turn a small file into hundreds of MB.
	// Limit new whitespace before building any padded lines.
	budget := max(4096, len(block.Value)*2)
	var out strings.Builder
	for i, cell := range cells {
		out.WriteString(cell.raw)
		col := i % m.Columns
		if col == m.Columns-1 {
			if i+1 != len(cells) {
				out.WriteByte('\n')
			}
			continue
		}
		pad := widths[col] - cell.width + 2
		budget -= pad
		if budget < 0 {
			return block.Value
		}
		out.WriteString(strings.Repeat(" ", pad))
	}
	return out.String()
}
