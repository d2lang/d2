// Package svgposter builds still alternatives for animated SVG images.
package svgposter

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Reveal recognizes a direct, unconditional reveal with an explicit visible
// endpoint. Other SMIL keeps the underlying authored value in a still image.
func Reveal(element, attribute, base string, attr func(string) string) (string, bool) {
	if attr("href") != "" || (element != "set" && (element != "animate" || attr("fill") != "freeze")) {
		return "", false
	}
	switch attr("begin") {
	case "", "0", "0s", "0ms":
	default:
		return "", false
	}
	if attr("repeatCount") == "indefinite" || attr("repeatDur") == "indefinite" {
		return "", false
	}
	to := strings.TrimSpace(attr("to"))
	if to == "" {
		values := attr("values")
		to = strings.TrimSpace(values[strings.LastIndex(values, ";")+1:])
	}
	switch attribute {
	case "opacity":
		start, e := strconv.ParseFloat(base, 64)
		end, e2 := strconv.ParseFloat(to, 64)
		if e == nil && e2 == nil && start == 0 && end > 0 && end <= 1 {
			return strconv.FormatFloat(end, 'g', -1, 64), true
		}
	case "visibility":
		if (base == "hidden" || base == "collapse") && to == "visible" {
			return to, true
		}
	case "display":
		if base == "none" && (to == "inline" || to == "block") {
			return to, true
		}
	}
	return "", false
}

type splice struct {
	from, to int
	value    string
}

// Static preserves the original XML namespaces, attributes and paint by
// copying byte ranges. Unknown encodings and malformed assets stay untouched.
func Static(ctx context.Context, data []byte) ([]byte, error) {
	css := bytes.Contains(data, []byte("animation")) || bytes.Contains(data, []byte("@keyframes"))
	if !css && !bytes.Contains(data, []byte("animate")) && !bytes.Contains(data, []byte("set")) {
		return nil, nil
	}
	type node struct {
		start, startEnd int
		attrs           []xml.Attr
	}
	var stack []node
	var edits []splice
	reveals := map[int]splice{}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	rootOpen := 0
	hasCSS := false
	attr := func(attrs []xml.Attr, k string) string {
		for _, a := range attrs {
			if a.Name.Local == k && (a.Name.Space == "" || k == "href") {
				return a.Value
			}
		}
		return ""
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		before := int(decoder.InputOffset())
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			end := int(decoder.InputOffset())
			if len(stack) == 0 {
				if t.Name.Local != "svg" || rootOpen != 0 {
					return nil, nil
				}
				rootOpen = end
			}
			if len(stack) > 0 && (t.Name.Space == "" || t.Name.Space == "http://www.w3.org/2000/svg") {
				switch t.Name.Local {
				case "animate", "animateTransform", "animateMotion", "animateColor", "set":
					parent := stack[len(stack)-1]
					name := attr(t.Attr, "attributeName")
					v, ok := Reveal(t.Name.Local, name, attr(parent.attrs, name), func(k string) string { return attr(t.Attr, k) })
					if ok {
						if sp, found := startAttribute(data[parent.start:parent.startEnd], name); found {
							from := parent.start + sp.value
							reveals[from] = splice{from, parent.start + sp.end, v}
						}
					}
					if err := decoder.Skip(); err != nil {
						return nil, nil
					}
					edits = append(edits, splice{before, int(decoder.InputOffset()), ""})
					continue
				}
			}
			if css && (t.Name.Local == "style" || strings.Contains(attr(t.Attr, "style"), "animation")) {
				hasCSS = true
			}
			stack = append(stack, node{before, end, t.Copy().Attr})
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, nil
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) != 0 || rootOpen == 0 || (len(edits) == 0 && !hasCSS) {
		return nil, nil
	}
	for _, edit := range reveals {
		edits = append(edits, edit)
	}
	if hasCSS {
		if data[rootOpen-2] == '/' {
			// An empty SVG cannot move and its root has no room for a stylesheet.
			return nil, nil
		}
		edits = append(edits, splice{rootOpen, rootOpen, `<style xmlns="http://www.w3.org/2000/svg">*{animation:none!important;transition:none!important}</style>`})
	}
	slices.SortFunc(edits, func(a, b splice) int {
		if a.from == b.from {
			return a.to - b.to
		}
		return a.from - b.from
	})
	var out bytes.Buffer
	pos := 0
	for _, s := range edits {
		out.Write(data[pos:s.from])
		out.WriteString(s.value)
		pos = s.to
	}
	out.Write(data[pos:])
	return out.Bytes(), nil
}
