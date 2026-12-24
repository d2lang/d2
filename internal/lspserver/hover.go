package lspserver

import (
	"fmt"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2lsp"
	"github.com/d2lang/d2/d2target"
)

func (s *Server) keywordHover(root *d2ast.Map, pos lspPosition) *hover {
	path := nodePathAt(root, pos)
	if len(path) < 2 {
		return nil
	}
	keyPath, ok := path[len(path)-2].(*d2ast.KeyPath)
	if !ok {
		return nil
	}
	word, ok := path[len(path)-1].(d2ast.String)
	if !ok {
		return nil
	}
	keyword := d2ast.Keyword(word)
	if word.IsUnquoted() {
		parent, attribute := optionContext(path, keyPath, word)
		if keyword == "layout" && !attribute {
			return nil
		}
		option := strings.ToLower(word.ScalarString())
		switch parent {
		case "shape":
			if doc, ok := shapeOptionDocs[option]; ok {
				return s.makeHover("shape."+option, doc.group, doc.text, word.GetRange())
			}
		case "layout":
			if text, ok := layoutGapDocs[option]; ok {
				return s.makeHover("layout."+option, "layout option", text, word.GetRange())
			}
			for _, mode := range d2target.Layouts {
				if spec := d2target.FindLayoutOption(mode, option); spec != nil {
					text := spec.Detail + "."
					if values := spec.Values; values != nil && len(values.Allowed) > 0 {
						text += " Choose `" + strings.Join(values.Allowed, "` or `") + "` (default `" + values.Default + "`)."
					}
					if option == "numbered" {
						text += " `true` selects `paired` and `false` hides numbers."
					}
					return s.makeHover("layout."+option, "layout option", text, word.GetRange())
				}
			}
		}
	}
	if keyword == "" {
		if fillPatternColorHover(path, keyPath, word) {
			return s.makeHover("fill-pattern.color", "style", "Foreground color for `dots` and `lines` fill patterns. Use a CSS color name, a quoted hex code, a theme token, or a gradient.", word.GetRange())
		}
		return nil
	}
	doc, ok := keywordDocs[keyword]
	if !ok {
		return nil
	}
	if keyword == "stroke" || keyword == "font-color" {
		var scope string
		for _, n := range path {
			if key, ok := n.(*d2ast.Key); ok {
				part := key.Key
				if len(key.Edges) > 0 {
					part = key.EdgeKey
				}
				scope = d2lsp.AnnotationStylePath(scope, part)
			}
		}
		if scope == "annotation.style."+keyword {
			doc.text = "Annotation ink color. Use a CSS color name or a quoted hex code."
		}
	}
	return s.makeHover(keyword, doc.group, doc.text, word.GetRange())
}

// Follow dotted keys and nested maps using the same scopes as navigation.
// A board, class or variable named layout is not a layout declaration.
func optionContext(path []d2ast.Node, keyPath *d2ast.KeyPath, word d2ast.String) (parent string, attribute bool) {
	ctx := ctxObjects
	for _, node := range path {
		key, ok := node.(*d2ast.Key)
		if !ok {
			continue
		}
		if len(key.Edges) > 0 || key.Key == nil {
			return "", false
		}
		fields := attributePath(key)
		if key.HasKeyArray() {
			parent, attribute, ctx = "", true, ctxObjects
		}
		if fields == nil {
			continue
		}
		for _, segment := range fields.Path {
			part := segment.Unbox()
			attribute = ctx == ctxObjects || ctx == ctxClassProperties
			if fields == keyPath && part == word {
				return parent, attribute
			}
			kw := d2ast.Keyword(part)
			parent = ""
			if attribute {
				parent = kw
			}
			_, ctx = classify(ctx, kw)
		}
	}
	return "", false
}

func fillPatternColorHover(path []d2ast.Node, keyPath *d2ast.KeyPath, word d2ast.String) bool {
	if !word.IsUnquoted() || !strings.EqualFold(word.ScalarString(), "color") {
		return false
	}
	var segments []d2ast.String
	for _, n := range path {
		key, ok := n.(*d2ast.Key)
		if !ok {
			continue
		}
		part := attributePath(key)
		if part == nil && key.HasKeyArray() {
			continue
		}
		if part == nil {
			return false
		}
		if part == keyPath {
			found := false
			for _, seg := range part.Path {
				s := seg.Unbox()
				if s == word {
					found = true
					break
				}
				segments = append(segments, s)
			}
			if !found {
				return false
			}
			break
		}
		for _, seg := range part.Path {
			segments = append(segments, seg.Unbox())
		}
	}
	return len(segments) >= 2 &&
		d2ast.Keyword(segments[len(segments)-1]) == "fill-pattern" &&
		d2ast.Keyword(segments[len(segments)-2]) == "style"
}

func (s *Server) makeHover(name, group, text string, r d2ast.Range) *hover {
	kind := "plaintext"
	if s.hoverMarkdown {
		name = "**" + name + "**"
		kind = "markdown"
	}
	rng := toLSPRange(r)
	return &hover{
		Contents: markupContent{Kind: kind, Value: fmt.Sprintf("%s (%s)\n\n%s", name, group, text)},
		Range:    &rng,
	}
}

func (s *Server) symbolHover(doc document, snap *snapshot, pos lspPosition) *hover {
	sym := snap.symbolAt(doc.path, pos)
	if sym == nil || sym.hit.field == nil {
		return nil
	}
	field := sym.hit.field
	name := field.Name.ScalarString()
	var group string
	var lines []string
	switch sym.hit.kind {
	case kindObject:
		group = "shape"
		label := name
		if value := field.Primary(); value != nil {
			label = value.Value.ScalarString()
		}
		if m := field.Map(); m != nil {
			if attr := m.GetField(d2ast.FlatUnquotedString("label")); attr != nil && attr.Primary() != nil {
				label = attr.Primary().Value.ScalarString()
			}
		}
		name = shapePath(field)
		lines = append(lines, "label: "+label)
		if m := field.Map(); m != nil {
			if layout := m.GetField(d2ast.FlatUnquotedString("layout")); layout != nil && layout.Primary() != nil {
				lines = append(lines, "layout: "+layout.Primary().Value.ScalarString())
			}
			if shape := m.GetField(d2ast.FlatUnquotedString("shape")); shape != nil && shape.Primary() != nil {
				kind := shape.Primary().Value.ScalarString()
				lines = append(lines, "shape: "+kind)
				if strings.EqualFold(kind, d2target.ShapePort) && shape.Map() != nil {
					for _, option := range d2target.ShapeOptions(kind) {
						if f := shape.Map().GetField(d2ast.FlatUnquotedString(option.Name)); f != nil && f.Primary() != nil {
							lines = append(lines, "shape."+option.Name+": "+f.Primary().Value.ScalarString())
						}
					}
				}
			}
		}
	case kindClass:
		group = "class"
	case kindVariable:
		group = "variable"
		if value := field.Primary(); value != nil {
			lines = append(lines, "value: "+value.Value.ScalarString())
		}
	case kindBoard:
		group = "board"
	default:
		return nil
	}

	count := len(sym.occurrences)
	references := "1 reference"
	if count != 1 {
		references = fmt.Sprintf("%d references", count)
	}
	lines = append(lines, references)
	return s.makeHover(name, group, strings.Join(lines, "\n"), sym.hit.rng)
}

func shapePath(field *d2ir.Field) string {
	var path []d2ast.String
	for field != nil {
		path = append(path, field.Name)
		m, ok := field.Parent().(*d2ir.Map)
		if !ok || m.Root() || d2ir.NodeBoardKind(m) != "" {
			break
		}
		field, _ = m.Parent().(*d2ir.Field)
	}
	slices.Reverse(path)
	return d2format.FormatKeyPath(path)
}
