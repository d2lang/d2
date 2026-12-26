package lspserver

import (
	"math"
	"strconv"
	"strings"

	"github.com/mazznoer/csscolorparser"

	"github.com/d2lang/d2/d2ast"
)

func colors(root *d2ast.Map) []colorInformation {
	out := []colorInformation{}
	var visit func(n d2ast.Node, parent string)
	visit = func(n d2ast.Node, parent string) {
		switch n := n.(type) {
		case *d2ast.Map, *d2ast.Array:
			for _, child := range n.Children() {
				visit(child, parent)
			}
		case *d2ast.Key:
			path := attributePath(n)
			last, isColor := "", false
			if path != nil && len(path.Path) > 0 {
				i := len(path.Path) - 1
				name := path.Path[i].Unbox()
				last = d2ast.Keyword(name)
				if i > 0 {
					parent = d2ast.Keyword(path.Path[i-1].Unbox())
				}
				switch parent {
				case "style":
					isColor = last == "fill" || last == "stroke" || last == "font-color"
				case "fill-pattern":
					// "color" is not a keyword.
					isColor = name.IsUnquoted() && strings.EqualFold(name.ScalarString(), "color")
				}
			}
			if isColor {
				if c := colorValue(n); c != nil {
					out = append(out, *c)
				}
			}
			if n.Value.Map == nil {
				last = ""
			}
			visit(n.Value.Unbox(), last)
		}
	}
	if root != nil {
		visit(root, "")
	}
	return out
}

func colorValue(key *d2ast.Key) *colorInformation {
	value := literalStringValue(key)
	if value == nil {
		return nil
	}
	c, err := csscolorparser.Parse(value.ScalarString())
	if err != nil {
		return nil
	}
	c = c.Clamp()
	// Relative CSS color functions can compute NaN, which JSON cannot represent.
	if math.IsNaN(c.R + c.G + c.B + c.A) {
		return nil
	}
	return &colorInformation{
		Range: toLSPRange(value.GetRange()),
		Color: lspColor{Red: c.R, Green: c.G, Blue: c.B, Alpha: c.A},
	}
}

func presentColor(p colorPresentationParams) []colorPresentation {
	rgb := csscolorparser.Color{R: p.Color.Red, G: p.Color.Green, B: p.Color.Blue, A: 1}
	label := strconv.Quote(rgb.HexString())
	if p.Color.Alpha == 0 {
		label = "transparent"
	}
	return []colorPresentation{{Label: label, TextEdit: &textEdit{Range: p.Range, NewText: label}}}
}
