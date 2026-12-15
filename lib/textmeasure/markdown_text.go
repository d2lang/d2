package textmeasure

import (
	"strings"

	"golang.org/x/net/html"
)

// MarkdownText returns the visible text of a Markdown label. Use the same
// parser and whitespace handling as SVG, but retain block and hard breaks
// instead of styling or link destinations.
func MarkdownText(source string) (string, error) {
	body, err := markdownBody(source)
	if err != nil || body == nil {
		return "", err
	}
	normalized := normalizedMarkdownText(body)
	var out strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			out.WriteString(normalized[n].String())
			return
		}
		if n.Type != html.ElementNode {
			return
		}
		switch n.Data {
		case "br":
			out.WriteByte('\n')
			return
		case "pre":
			code := normalizeCarriageReturns(markdownNodeText(n))
			for line := range strings.SplitSeq(strings.TrimSuffix(code, "\n"), "\n") {
				out.WriteString(expandMarkdownTabs(line))
				out.WriteByte('\n')
			}
			return
		case "li":
			marker := markdownListMarker(n)
			if marker == "" {
				marker = "-"
			}
			out.WriteString(marker + " ")
		case "td", "th":
			if hasPrev(n) {
				out.WriteString(" | ")
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
		if isBlockElement(n.Data) && n.Data != "td" && n.Data != "th" && !strings.HasSuffix(out.String(), "\n") {
			out.WriteByte('\n')
		}
	}
	walk(body)
	return strings.TrimSuffix(out.String(), "\n"), nil
}
