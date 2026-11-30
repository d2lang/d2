// Package svgposter builds still alternatives for animated SVG images.
package svgposter

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Reveal recognizes a direct, unconditional reveal with an explicit visible
// endpoint. Other SMIL keeps the underlying authored value in a still image.
func Reveal(element, attribute, base string, attr func(string) string) (string, bool) {
	if attr("href") != "" || (element != "set" && (element != "animate" || strings.TrimSpace(attr("fill")) != "freeze")) {
		return "", false
	}
	switch strings.TrimSpace(attr("begin")) {
	case "", "0", "0s", "0ms":
	default:
		return "", false
	}
	if strings.TrimSpace(attr("repeatCount")) == "indefinite" || strings.TrimSpace(attr("repeatDur")) == "indefinite" {
		return "", false
	}
	var to string
	if values := strings.TrimSpace(attr("values")); element == "animate" && values != "" {
		to = lastSMILValue(values)
	} else {
		to = strings.TrimSpace(attr("to"))
	}
	base = strings.TrimSpace(base)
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

// lastSMILValue returns the final item in a SMIL semicolon-separated values
// list, ignoring trailing semicolons and surrounding whitespace per SMIL
// Animation §3.2.2.
func lastSMILValue(values string) string {
	values = strings.TrimRightFunc(values, func(r rune) bool {
		return r == ';' || unicode.IsSpace(r)
	})
	if values == "" {
		return ""
	}
	return strings.TrimSpace(values[strings.LastIndex(values, ";")+1:])
}

type splice struct {
	from, to int
	value    string
}

// Static preserves the original XML namespaces, attributes and paint by
// copying byte ranges. Unknown encodings and malformed assets stay untouched.
func Static(ctx context.Context, data []byte) ([]byte, error) {
	if !bytes.Contains(data, []byte("style")) && !bytes.Contains(data, []byte("animate")) && !bytes.Contains(data, []byte("set")) {
		return nil, nil
	}
	type node struct {
		start, startEnd int
		attrs           []xml.Attr
		style           bool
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
			if style := strings.ToLower(attr(t.Attr, "style")); strings.Contains(style, "animation") {
				hasCSS = true
			}
			stack = append(stack, node{before, end, t.Copy().Attr, t.Name.Local == "style"})
		case xml.CharData:
			if len(stack) == 0 || !stack[len(stack)-1].style {
				continue
			}
			if text, changed := disableKeyframes(t); changed {
				var escaped bytes.Buffer
				_ = xml.EscapeText(&escaped, []byte(text))
				edits = append(edits, splice{before, int(decoder.InputOffset()), escaped.String()})
				hasCSS = true
			}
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
	sort.Slice(edits, func(i, j int) bool {
		a, b := edits[i], edits[j]
		if a.from == b.from {
			return a.to < b.to
		}
		return a.from < b.from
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

// An unknown at-rule leaves its entire block inactive, even when an author
// sets an inline !important animation. Keep strings, URLs and paint selectors.
func disableKeyframes(css []byte) (string, bool) {
	var out strings.Builder
	last, parens := 0, 0
	atRuleStart := true
	for i := 0; i < len(css); {
		c := css[i]
		i++
		switch c {
		case ' ', '\t', '\n', '\r', '\f':
			continue
		case '/':
			if i < len(css) && css[i] == '*' {
				n := bytes.Index(css[i+1:], []byte("*/"))
				if n < 0 {
					i = len(css)
				} else {
					i += n + 3
				}
				continue
			}
		case '\'', '"':
			for i < len(css) {
				ch := css[i]
				i++
				if ch == '\\' && i < len(css) {
					i++
				} else if ch == c {
					break
				}
			}
		case '\\':
			if i < len(css) {
				i++
			}
		case '(':
			parens++
		case ')':
			if parens > 0 {
				parens--
			}
		case '{', '}', ';':
			if parens == 0 {
				atRuleStart = true
				continue
			}
		case '@':
			if atRuleStart {
				end := i
				for end < len(css) && (css[end] == '-' || css[end] >= 'A' && css[end] <= 'Z' || css[end] >= 'a' && css[end] <= 'z') {
					end++
				}
				name := css[i:end]
				if bytes.EqualFold(name, []byte("keyframes")) || bytes.EqualFold(name, []byte("-webkit-keyframes")) {
					out.Write(css[last:i])
					out.WriteString("d2-static-")
					last = i
				}
			}
		}
		atRuleStart = false
	}
	if last == 0 {
		return "", false
	}
	out.Write(css[last:])
	return out.String(), true
}
