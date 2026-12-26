// Package svgframe reads the outer group emitted by d2svg for an animation.
package svgframe

import (
	"bytes"
	"encoding/xml"
	"image"
	"math"
	"strconv"
	"strings"
)

type Frame struct {
	MasterID string
	ViewBox  image.Rectangle
}

// Read inspects only the opening group. Icons inside a frame can have their
// own SVG viewports and identifiers.
func Read(fragment []byte) (Frame, bool) {
	token, err := xml.NewDecoder(bytes.NewReader(fragment)).Token()
	group, ok := token.(xml.StartElement)
	if err != nil || !ok || group.Name.Local != "g" {
		return Frame{}, false
	}
	var frame Frame
	var viewBox string
	for _, attr := range group.Attr {
		switch attr.Name.Local {
		case "class":
			frame.MasterID, _, _ = strings.Cut(attr.Value, " ")
		case "viewBox":
			viewBox = attr.Value
		}
	}
	// Not fmt.Sscanf: it would be the only scan in the CLI and in D2.js, and it
	// links a scanner for every type.
	fields := strings.Fields(viewBox)
	if len(fields) != 4 {
		return Frame{}, false
	}
	var box [4]int
	for i, field := range fields {
		if box[i], err = strconv.Atoi(field); err != nil {
			return Frame{}, false
		}
	}
	x, y, w, h := box[0], box[1], box[2], box[3]
	if w < 0 || h < 0 || x > math.MaxInt-w || y > math.MaxInt-h {
		return Frame{}, false
	}
	frame.ViewBox = image.Rect(x, y, x+w, y+h)
	return frame, true
}
