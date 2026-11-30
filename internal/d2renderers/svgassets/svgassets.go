package svgassets

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/d2lang/d2/internal/svg"
)

//go:embed tooltip.svg
var TooltipIcon string

//go:embed link.svg
var LinkIcon string

// RenderText escapes text and splits multiline strings into SVG <tspan> lines.
func RenderText(text string, x, height float64) string {
	return RenderTextVisit(text, x, height, nil)
}

// RenderTextVisit renders SVG text while invoking visit for each rendered line.
func RenderTextVisit(text string, x, height float64, visit func(string)) string {
	if !strings.Contains(text, "\n") {
		if visit != nil {
			visit(text)
		}
		return svg.EscapeText(text)
	}
	rendered := []string{}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		dy := height / float64(len(lines))
		if i == 0 {
			dy = 0
		}
		if line == "" {
			// if there are multiple newlines in a row we still need text for the tspan to render
			line = " "
		}
		if visit != nil {
			visit(line)
		}
		escaped := svg.EscapeText(line)
		rendered = append(rendered, fmt.Sprintf(`<tspan x="%s" dy="%s">%s</tspan>`, svg.FormatFloat(x), svg.FormatFloat(dy), escaped))
	}
	return strings.Join(rendered, "")
}
