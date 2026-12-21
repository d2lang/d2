// Package svgpaint resolves private paint IDs after D2 has chosen its final
// artwork. The animation planners still see the full content keys.
package svgpaint

import (
	"bytes"
	"encoding/xml"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Scope returns the same fragments in document order. A fragment is a board,
// a shared definitions block or the output of native motion. Keep the first
// copy of identical paint in place so its ancestors and lookup order survive.
// Bind different definitions of the same ID to their own board.
func Scope(hash string, parts ...[]byte) [][]byte {
	n, err := strconv.ParseUint(strings.TrimPrefix(hash, "d2-"), 10, 32)
	if err != nil {
		return parts
	}
	prefix := "d2p" + strconv.FormatUint(n, 36) + "-"
	frames := make([]frame, len(parts))
	first := make(map[string]*definition)
	reserved := make(map[string]bool)
	for i, part := range parts {
		if !frames[i].read(part, hash, prefix, reserved) {
			// Wrap also accepts caller-provided fragments. Never partially
			// rewrite a document we couldn't read.
			return parts
		}
		for _, e := range frames[i].edits {
			if e.def == nil {
				continue
			}
			if prior := first[e.id]; prior == nil {
				e.def.board = i
				first[e.id] = e.def
			} else if prior.context != e.def.context || !bytes.Equal(prior.body, e.def.body) {
				prior.ambiguous = true
			}
		}
	}
	if len(first) == 0 {
		return parts
	}

	next := 0
	newID := func() string {
		for {
			// Delimit both fields, including the end for whole-ID find/replace.
			id := prefix + strconv.FormatInt(int64(next), 36) + "_"
			next++
			if !reserved[id] {
				return id
			}
		}
	}
	for i := range frames {
		f := &frames[i]
		for j := range f.edits {
			e := &f.edits[j]
			if e.def == nil {
				continue
			}
			d := first[e.id]
			if d == e.def {
				d.name = e.id
				if strings.HasPrefix(e.id, "grad-") {
					d.name = newID()
				}
			} else if !d.ambiguous && f.sameTargets(e.def, first) {
				// A projection can put href before id. Discard the whole
				// definition before splicing any of its attributes.
				f.edits[e.def.editStart] = edit{e.def.start, e.def.end, e.id, e.def}
				continue
			} else {
				e.def.name = newID()
			}
			// As in the DOM, the first definition in a board wins even
			// if malformed input declares the same ID twice there.
			if d.board != i && f.local[e.id] == "" {
				if f.local == nil {
					f.local = make(map[string]string)
				}
				f.local[e.id] = e.def.name
			}
		}
	}
	out := slices.Clone(parts)
	for i, f := range frames {
		out[i] = f.write(parts[i], first)
	}
	return out
}

type frame struct {
	edits []edit
	local map[string]string
}

type edit struct {
	start, end int
	id         string
	def        *definition // nil for a reference
}

type definition struct {
	start, end         int
	body               []byte
	context            string
	name               string
	board              int
	ambiguous          bool
	editStart, editEnd int
}

// Projected gradients can have identical markup while referring to different
// stops. Never pool such paints just because their href strings match.
func (f *frame) sameTargets(d *definition, first map[string]*definition) bool {
	for _, e := range f.edits[d.editStart:d.editEnd] {
		if e.def == d {
			continue
		}
		if e.def != nil || first[e.id] == nil || first[e.id].ambiguous {
			return false
		}
	}
	return true
}

func (f *frame) write(src []byte, first map[string]*definition) []byte {
	var b bytes.Buffer
	pos := 0
	for _, e := range f.edits {
		if e.start < pos {
			continue // Reference inside a discarded definition.
		}
		name := ""
		if e.def != nil {
			name = e.def.name
		} else if name = f.local[e.id]; name == "" {
			if d := first[e.id]; d != nil {
				name = d.name
			} else {
				continue
			}
		}
		if name == e.id {
			continue
		}
		if pos == 0 {
			b.Grow(len(src))
		}
		b.Write(src[pos:e.start])
		b.WriteString(name)
		pos = e.end
	}
	if pos == 0 {
		return src
	}
	b.Write(src[pos:])
	return b.Bytes()
}

// Read XML for structure, then splice only literal ID bytes. Re-encoding SVG
// would also change CDATA, namespace prefixes, entities and empty elements.
func (f *frame) read(src []byte, hash, prefix string, reserved map[string]bool) bool {
	type parent struct {
		open []byte
		def  *definition
	}
	var stack []parent
	dec := xml.NewDecoder(bytes.NewReader(src))
	for {
		start := int(dec.InputOffset())
		t, err := dec.Token()
		if err != nil {
			return err == io.EOF && len(stack) == 0
		}
		end := int(dec.InputOffset())
		switch el := t.(type) {
		case xml.StartElement:
			tag := src[start:end]
			p := parent{open: tag}
			// The outer frame is a sizing wrapper. Its viewBox can change
			// while its inherited paint stays the same.
			if len(stack) == 0 && frameWrapper(el, hash) {
				p.open = nil
			}
			if !bytes.Contains(tag, []byte("id")) && !bytes.Contains(tag, []byte("#")) {
				stack = append(stack, p)
				continue
			}
			editStart := len(f.edits)
			cursor := 0
			for _, a := range el.Attr {
				// The decoder returns attributes in input order. Walk the
				// matching quoted values, skipping quoted text in other fields.
				q := bytes.IndexAny(tag[cursor:], "'\"")
				if q < 0 {
					return false
				}
				from := cursor + q + 1
				length := bytes.IndexByte(tag[from:], tag[from-1])
				if length < 0 {
					return false
				}
				cursor = from + length + 1
				if a.Name.Local == "id" && a.Name.Space == "" {
					id := a.Value
					if strings.HasPrefix(id, prefix) {
						reserved[id] = true
					}
					if !owned(el.Name.Local, id, hash) || string(tag[from:cursor-1]) != id {
						continue
					}
					d := &definition{start: start, editStart: editStart}
					// D2 gradients use explicit stops or a projection of those
					// stops. The shadow filter also has explicit colors. Other
					// resources can inherit paint from a tagged object.
					if !strings.HasPrefix(id, "grad-") && id != hash+"-shadow" {
						var context strings.Builder
						for _, ancestor := range stack {
							context.Write(ancestor.open)
						}
						d.context = context.String()
					}
					p.def = d
					f.edits = append(f.edits, edit{start + from, start + cursor - 1, id, d})
				} else if id := target(el.Name.Local, a); id != "" {
					if offset := bytes.Index(tag[from:cursor-1], []byte("#"+id)); offset >= 0 {
						at := start + from + offset + 1
						f.edits = append(f.edits, edit{at, at + len(id), id, nil})
					}
				}
			}
			stack = append(stack, p)
		case xml.EndElement:
			d := stack[len(stack)-1].def
			stack = stack[:len(stack)-1]
			if d != nil {
				d.end, d.editEnd = end, len(f.edits)
				d.body = src[d.start:end]
				if bytes.HasSuffix(src[:d.start], []byte("<defs>")) && bytes.HasPrefix(src[end:], []byte("</defs>")) {
					d.start -= len("<defs>")
					d.end += len("</defs>")
				}
			}
		}
	}
}

func frameWrapper(el xml.StartElement, hash string) bool {
	if el.Name.Local != "g" {
		return false
	}
	match := false
	for _, a := range el.Attr {
		switch a.Name.Local {
		case "class":
			match = strings.TrimSpace(a.Value) == hash
		case "width", "height", "viewBox":
		default:
			return false
		}
	}
	return match
}

// A board can have its own numeric hash in addition to the master hash.
func diagramID(id string) bool {
	return strings.HasPrefix(id, "d2-") && len(id) > 3 && id[3] >= '0' && id[3] <= '9'
}

func owned(tag, id, hash string) bool {
	switch tag {
	case "linearGradient", "radialGradient":
		return len(id) == 45 && strings.HasPrefix(id, "grad-") && strings.Trim(id[5:], "0123456789abcdef") == ""
	case "filter":
		return id == hash+"-shadow"
	case "marker":
		rest, ok := strings.CutPrefix(id, "mk-")
		return ok && diagramID(rest) || strings.HasPrefix(id, "mk-legend-"+hash+"-")
	case "mask", "clipPath", "pattern":
		return diagramID(strings.TrimPrefix(id, "border-mask-")) || strings.Contains(id, "-"+hash)
	case "g", "path":
		return diagramID(id) && strings.Contains(id, "-flow-")
	}
	return false
}

func target(tag string, a xml.Attr) string {
	switch a.Name.Local {
	case "href":
		if tag != "a" && strings.HasPrefix(a.Value, "#") {
			return a.Value[1:]
		}
	case "fill", "stroke", "filter", "mask", "clip-path", "marker-start", "marker-end", "marker-mid":
		if v, ok := strings.CutPrefix(a.Value, "url("); ok && strings.HasSuffix(v, ")") {
			v = strings.Trim(v[:len(v)-1], "'\" ")
			if strings.HasPrefix(v, "#") {
				return v[1:]
			}
		}
	}
	return ""
}
