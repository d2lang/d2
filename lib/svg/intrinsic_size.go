package svg

import (
	"encoding/xml"
	"io"
	"math"
	"strconv"
	"strings"
)

// IntrinsicSize reads the root viewport of an SVG without parsing its
// drawing. For missing absolute dimensions it uses the viewBox proportions,
// or the viewBox dimensions when both are absent.
func IntrinsicSize(r io.Reader) (width, height float64, ok bool) {
	decoder := xml.NewDecoder(io.LimitReader(r, 64<<10))
	for {
		token, err := decoder.Token()
		if err != nil {
			return 0, 0, false
		}
		root, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if root.Name.Local != "svg" || (root.Name.Space != "" && root.Name.Space != "http://www.w3.org/2000/svg") {
			return 0, 0, false
		}

		var viewWidth, viewHeight float64
		for _, attribute := range root.Attr {
			if attribute.Name.Space != "" {
				continue
			}
			switch attribute.Name.Local {
			case "width":
				width = positiveLength(attribute.Value)
			case "height":
				height = positiveLength(attribute.Value)
			case "viewBox":
				fields := strings.FieldsFunc(attribute.Value, func(r rune) bool {
					return r == ',' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
				})
				if len(fields) == 4 {
					viewWidth = positiveLength(fields[2])
					viewHeight = positiveLength(fields[3])
				}
			}
		}
		if viewWidth > 0 && viewHeight > 0 {
			switch {
			case width == 0 && height == 0:
				width, height = viewWidth, viewHeight
			case width == 0:
				width = height * (viewWidth / viewHeight)
			case height == 0:
				height = width * (viewHeight / viewWidth)
			}
		}
		return width, height, width > 0 && height > 0 && !math.IsInf(width, 0) && !math.IsInf(height, 0)
	}
}

func positiveLength(s string) float64 {
	value, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "px"), 64)
	if err != nil || !(value > 0) || math.IsInf(value, 0) {
		return 0
	}
	return value
}
