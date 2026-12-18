// Completion implements lsp autocomplete features
// Currently handles:
// - Complete dot and inside maps for reserved keyword holders (style, labels, etc)
// - Complete ports after a dotted owner path
// - Complete discrete values for keywords like shape
// - Complete suggestions for formats for keywords like opacity
package d2lsp

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
)

type CompletionKind int

const (
	KeywordCompletion CompletionKind = iota
	StyleCompletion
	ShapeCompletion
)

type CompletionItem struct {
	Label      string
	Kind       CompletionKind
	Detail     string
	InsertText string
}

func GetCompletionItems(text string, line, column int) ([]CompletionItem, error) {
	return getCompletionItems(text, line, column, false)
}

// GetCompletionItemsUTF16 returns completions for a position whose column is
// measured in UTF-16 code units, as required by browser and LSP clients.
func GetCompletionItemsUTF16(text string, line, column int) ([]CompletionItem, error) {
	return getCompletionItems(text, line, column, true)
}

func getCompletionItems(text string, line, column int, utf16Pos bool) ([]CompletionItem, error) {
	var parseOpts *d2parser.ParseOptions
	if utf16Pos {
		parseOpts = &d2parser.ParseOptions{UTF16Pos: true}
	}

	ast, err := d2parser.Parse("", strings.NewReader(text), parseOpts)
	if err != nil {
		prefix := getTextUntilPosition(text, line, column, utf16Pos)
		// A dangling dot is a parse error. Keep the full AST for port
		// declarations that may appear below the connection.
		if ast != nil {
			if items := portCompletions(ast, line, column); len(items) > 0 {
				return items, nil
			}
		}
		ast, _ = d2parser.Parse("", strings.NewReader(prefix), parseOpts)
	} else if ast != nil {
		if items := portCompletions(ast, line, column); len(items) > 0 {
			return items, nil
		}
	}

	var layout layoutScope
	keyword := completionScope{root: ast, layout: &layout}.keywordContext(text, ast, line, column, utf16Pos)
	if owner, field, ok := strings.Cut(keyword, ".layout."); ok {
		return getLayoutOptionCompletions(owner, field, &layout), nil
	}
	if owner, field, ok := strings.Cut(keyword, ".shape."); ok {
		if field == "" {
			return getShapeOptionCompletions(owner), nil
		}
		if name, atValue := strings.CutSuffix(field, ":"); atValue {
			return getShapeOptionValueCompletions(owner, name), nil
		}
		return nil, nil
	}
	if field, ok := strings.CutPrefix(keyword, "shape."); ok {
		if name, atValue := strings.CutSuffix(field, ":"); atValue {
			return getShapeOptionValueCompletions("", name), nil
		}
	}
	switch keyword {
	case "annotation.style.font-color:", "annotation.style.stroke:":
		return []CompletionItem{{Label: "(color name or hex code)", Kind: KeywordCompletion, Detail: `e.g. blue or "#ff0000"`}}, nil
	case "layout:":
		return getLayoutCompletions(), nil
	case "style", "style.":
		return getStyleCompletions(), nil
	case "shape", "shape:", "child.shape:", "sequence-lane.shape:", "sequence-actor-group.shape:", "sequence-frame.shape:", "sequence-item.shape:":
		return getShapeCompletions(keyword), nil
	case "shadow", "3d", "multiple", "animated", "bold", "italic", "underline", "filled", "double-border",
		"shadow:", "3d:", "multiple:", "animated:", "bold:", "italic:", "underline:", "filled:", "double-border:",
		"style.shadow:", "style.3d:", "style.multiple:", "style.animated:", "style.bold:", "style.italic:", "style.underline:", "style.filled:", "style.double-border:":
		return getBooleanCompletions(), nil
	case "fill-pattern", "fill-pattern:", "style.fill-pattern:":
		return getFillPatternCompletions(), nil
	case "fill-pattern.":
		return []CompletionItem{{Label: "color", Kind: StyleCompletion, Detail: "fill pattern foreground color (dots, lines)", InsertText: "color: "}}, nil
	case "fill-pattern.color:", "style.fill-pattern.color:":
		return getValueCompletions("fill"), nil
	case "text-transform", "text-transform:", "style.text-transform:":
		return getTextTransformCompletions(), nil
	case "opacity", "stroke-width", "stroke-dash", "border-radius", "font-size",
		"stroke", "fill", "font-color":
		return getValueCompletions(keyword), nil
	case "opacity:", "stroke-width:", "stroke-dash:", "border-radius:", "font-size:",
		"stroke:", "fill:", "font-color:",
		"style.opacity:", "style.stroke-width:", "style.stroke-dash:", "style.border-radius:", "style.font-size:",
		"style.stroke:", "style.fill:", "style.font-color:":
		return getValueCompletions(strings.TrimSuffix(strings.TrimPrefix(keyword, "style."), ":")), nil
	case "grid-cell.width:", "grid-cell.height:":
		return append(getValueCompletions("width"), CompletionItem{Label: "fit", Kind: KeywordCompletion, InsertText: "fit", Detail: "Keep the measured size and center it in the cell"}), nil
	case "width", "height", "top", "left":
		return getValueCompletions(keyword), nil
	case "width:", "height:", "top:", "left:":
		return getValueCompletions(keyword[:len(keyword)-1]), nil
	case "source-arrowhead", "target-arrowhead":
		return getArrowheadCompletions(), nil
	case "source-arrowhead.shape:", "target-arrowhead.shape:":
		return getArrowheadShapeCompletions(), nil
	case "edge-group.label.":
		return frameLabelCompletions(), nil
	case "edge-group.label.style.":
		return []CompletionItem{{Label: "fill", Kind: StyleCompletion, Detail: "frame caption background", InsertText: "fill: "}}, nil
	case "label", "label.":
		return getLabelCompletions(), nil
	case "icon", "icon:":
		return getIconCompletions(), nil
	case "connection.icon.":
		return []CompletionItem{
			{Label: "near", Kind: StyleCompletion, Detail: "static icon position", InsertText: "near: "},
			{Label: "shape", Kind: StyleCompletion, Detail: "native icon", InsertText: "shape: "},
			{Label: "style", Kind: StyleCompletion, Detail: "icon animation and border radius", InsertText: "style."},
		}, nil
	case "connection.icon.near:":
		var items []CompletionItem
		for _, pos := range d2ast.LabelPositionsArray {
			if d2ast.LabelPositionsMapping[pos].IsEdgePosition() {
				items = append(items, CompletionItem{Label: pos, Kind: KeywordCompletion, InsertText: pos})
			}
		}
		return items, nil
	case "connection.icon.shape:":
		items := make([]CompletionItem, len(d2target.ConnectionIconShapes))
		for i, shape := range d2target.ConnectionIconShapes {
			items[i] = CompletionItem{Label: shape, Kind: ShapeCompletion, InsertText: shape}
		}
		return items, nil
	case "connection.icon.style.":
		return []CompletionItem{
			{Label: "animated", Kind: StyleCompletion, Detail: "loop or launch icons along the connection", InsertText: "animated: "},
			{Label: "border-radius", Kind: StyleCompletion, Detail: "round image corners", InsertText: "border-radius: "},
		}, nil
	case "connection.icon.style.animated:":
		return append(getBooleanCompletions(),
			CompletionItem{Label: "2/s", Kind: KeywordCompletion, Detail: "launch two icons per second", InsertText: "2/s"},
			CompletionItem{Label: "200ms", Kind: KeywordCompletion, Detail: "loop one icon every 200 milliseconds", InsertText: "200ms"},
		), nil
	case "icon.":
		return getLabelCompletions(), nil
	case "near", "near:":
		return getNearCompletions(), nil
	case "tooltip:", "tooltip":
		return getTooltipCompletions(), nil
	case "annotation", "annotation.":
		return getAnnotationCompletions(), nil
	case "annotation.shape:":
		return getAnnotationShapeCompletions(), nil
	case "annotation.near:":
		return getAnnotationNearCompletions(), nil
	case "direction:", "direction":
		return getDirectionCompletions(), nil
	default:
		return nil, nil
	}
}

func getTextUntilPosition(text string, line, column int, utf16Pos bool) string {
	lines := strings.Split(text, "\n")
	if line >= len(lines) {
		return text
	}

	result := strings.Join(lines[:line], "\n")
	if len(result) > 0 {
		result += "\n"
	}
	column = columnByteOffset(lines[line], column, utf16Pos)
	if column > len(lines[line]) {
		result += lines[line]
	} else {
		result += lines[line][:column]
	}
	return result
}

// Shape and layout declarations can live in a different block from the property being edited.
type completionScope struct {
	layout                     *layoutScope
	root                       *d2ast.Map
	path                       []*d2ast.StringBox
	edgeField, annotationField string
}

func (s completionScope) qualified(path []*d2ast.StringBox) []*d2ast.StringBox {
	return append(s.path[:len(s.path):len(s.path)], path...)
}

func (s completionScope) keywordContext(text string, m *d2ast.Map, line, column int, utf16Pos bool) string {
	if m == nil {
		return ""
	}
	lines := strings.Split(text, "\n")
	lineColumn := column
	if line >= 0 && line < len(lines) {
		lineColumn = columnByteOffset(lines[line], column, utf16Pos)
	}

	for _, n := range m.Nodes {
		if n.MapKey == nil {
			continue
		}

		var firstPart, lastPart, lastKeyword string
		edgeField := s.edgeField
		var key *d2ast.KeyPath
		if len(n.MapKey.Edges) > 0 {
			edgeField = "connection"
			key = n.MapKey.EdgeKey
		} else {
			key = n.MapKey.Key
		}
		annotationField := AnnotationStylePath(s.annotationField, key)
		if key != nil && len(key.Path) > 0 {
			edgeField = connectionIconKey(edgeField, key)
			lastKeyword = d2ast.Keyword(key.Last().Unbox())
			firstKey := key.Path[0].Unbox()
			if firstKey.IsUnquoted() {
				firstPart = strings.ToLower(firstKey.ScalarString())
			} else if len(key.Path) == 1 && n.MapKey.Value.Map == nil {
				continue
			}

			pathLen := len(key.Path)
			if pathLen > 1 {
				lastKey := key.Path[pathLen-1].Unbox()
				if lastKey.IsUnquoted() {
					lastPart = strings.ToLower(lastKey.ScalarString())
					_, isHolderLast := d2ast.ReservedKeywordHolders[lastPart]
					if !isHolderLast {
						_, isHolderLast = d2ast.CompositeReservedKeywords[lastPart]
					}
					end := lastKey.GetRange().End
					if isHolderLast && line == end.Line && column == end.Column+1 && isAfterDot(lines[line], lineColumn) {
						if edgeField == "connection.icon" || edgeField == "connection.icon.style" {
							return edgeField + "."
						}
						// A port's shape.icon is a scalar and has no .near option.
						if lastPart == "icon" && d2ast.Keyword(key.Path[pathLen-2].Unbox()) == "shape" &&
							optionPath(s.qualified(key.Path[:pathLen-1])) {
							return ""
						}
						if lastPart == "shape" || lastPart == "layout" {
							if len(n.MapKey.Edges) != 0 || s.edgeField != "" {
								return ""
							}
							return s.optionsContext(key.Path, false)
						}
						if len(n.MapKey.Edges) == 0 {
							if caption := s.captionContext(key); caption != "" {
								return caption
							}
						}
						return lastPart + "."
					}
				}
			}
		}
		if lastKeyword == "layout" && !optionPath(s.qualified(key.Path)) {
			// A variable, class or board named layout owns an ordinary map.
			lastKeyword, lastPart = "", ""
			if len(key.Path) == 1 {
				firstPart = ""
			}
		}
		if _, isBoard := d2ast.BoardKeywords[firstPart]; isBoard {
			firstPart = ""
		}
		if firstPart == "classes" {
			firstPart = ""
		}

		_, isHolder := d2ast.ReservedKeywordHolders[firstPart]
		if !isHolder {
			_, isHolder = d2ast.CompositeReservedKeywords[firstPart]
		}

		// Check nested map
		if n.MapKey.Value.Map != nil && isPositionInMap(line, column, n.MapKey.Value.Map) {
			child := completionScope{root: n.MapKey.Value.Map}
			if len(n.MapKey.Edges) == 0 && key != nil {
				child = completionScope{root: s.root, path: s.qualified(key.Path)}
			}
			child.edgeField, child.annotationField, child.layout = edgeField, annotationField, s.layout
			if lastKeyword == "shape" || lastKeyword == "layout" {
				if len(n.MapKey.Edges) != 0 || s.edgeField != "" {
					return ""
				}
				prefix := s.optionsContext(key.Path, false)
				if prefix == "" {
					return ""
				}
				nested := child.keywordContext(text, n.MapKey.Value.Map, line, column, utf16Pos)
				return prefix + strings.ToLower(nested)
			}
			nested := child.keywordContext(text, n.MapKey.Value.Map, line, column, utf16Pos)
			if len(n.MapKey.Edges) == 0 && key != nil {
				if caption := s.captionContext(key); caption != "" {
					switch nested {
					case "":
						return caption
					case "style", "style.":
						return caption + "style."
					}
				}
			}
			if nested != "" {
				holder, inHolder := firstPart, isHolder
				if strings.EqualFold(lastPart, "annotation") {
					// x.annotation: note {shape: } completes the annotation's
					// marks, not the shapes of x.
					holder, inHolder = "annotation", true
				} else if strings.EqualFold(lastPart, "fill-pattern") {
					holder, inHolder = "fill-pattern", true
				}
				if inHolder {
					// If we got a direct key completion from inside a holder's map,
					// prefix it with the holder's name
					if strings.HasSuffix(nested, ":") && !strings.Contains(nested, ".") {
						return holder + "." + strings.TrimSuffix(nested, ":") + ":"
					}
				}
				return nested
			}
			if edgeField == "connection.icon" || edgeField == "connection.icon.style" {
				return edgeField + "."
			}
			if strings.EqualFold(lastPart, "fill-pattern") || strings.EqualFold(firstPart, "fill-pattern") {
				return "fill-pattern."
			}
			return firstPart
		}

		keyRange := n.MapKey.Range
		if line != keyRange.End.Line {
			continue
		}

		// 1) Skip if cursor is well above/below this key
		if line < keyRange.Start.Line || line > keyRange.End.Line {
			continue
		}

		// 2) If on the start line, skip if before the key
		if line == keyRange.Start.Line && column < keyRange.Start.Column {
			continue
		}

		// 3) If on the end line, allow up to keyRange.End.Column + 1
		if line == keyRange.End.Line && column > keyRange.End.Column+1 {
			continue
		}

		lineText := lines[keyRange.End.Line]

		if isAfterColon(lineText, lineColumn) {
			if annotationField == "annotation.style.stroke" || annotationField == "annotation.style.font-color" {
				return annotationField + ":"
			}
			if edgeField == "connection.icon.near" || edgeField == "connection.icon.shape" || edgeField == "connection.icon.style.animated" {
				return edgeField + ":"
			}
			if lastKeyword == "layout" || lastKeyword == "grid-map" {
				if len(n.MapKey.Edges) != 0 || s.edgeField != "" {
					return ""
				}
				if lastKeyword == "layout" {
					return "layout:"
				}
				return s.optionsContext(key.Path, true)
			}
			if edgeField == "" && (lastKeyword == "width" || lastKeyword == "height") && s.gridCell(s.qualified(key.Path[:len(key.Path)-1])) {
				return "grid-cell." + lastKeyword + ":"
			}
			if len(n.MapKey.Edges) == 0 && lastKeyword == "shape" {
				return s.shapeValueContext(s.qualified(key.Path[:len(key.Path)-1]))
			}
			if key != nil && len(key.Path) > 1 {
				parent := key.Path[len(key.Path)-2].Unbox()
				if kw := d2ast.Keyword(parent); kw == "shape" || kw == "layout" {
					if len(n.MapKey.Edges) != 0 || s.edgeField != "" {
						return ""
					}
					prefix := s.optionsContext(key.Path[:len(key.Path)-1], true)
					if prefix == "" {
						return ""
					}
					return prefix + strings.ToLower(lastPart) + ":"
				}
				if isHolder && (firstPart == "source-arrowhead" || firstPart == "target-arrowhead") {
					return firstPart + "." + lastPart + ":"
				}
				if parent := key.Path[len(key.Path)-2].Unbox(); parent.IsUnquoted() && strings.EqualFold(parent.ScalarString(), "annotation") {
					return "annotation." + lastPart + ":"
				}
				if parent := key.Path[len(key.Path)-2].Unbox(); parent.IsUnquoted() && strings.EqualFold(parent.ScalarString(), "fill-pattern") {
					return "fill-pattern." + strings.ToLower(lastPart) + ":"
				}

				_, isHolder := d2ast.ReservedKeywordHolders[lastPart]
				if !isHolder {
					return lastPart
				}
			}
			return firstPart + ":"
		}

		if isAfterDot(lineText, lineColumn) && isHolder {
			if edgeField == "connection.icon" || edgeField == "connection.icon.style" {
				return edgeField + "."
			}
			if firstPart == "shape" || firstPart == "layout" {
				if len(n.MapKey.Edges) != 0 || s.edgeField != "" {
					return ""
				}
				return s.optionsContext(key.Path, false)
			}
			if len(n.MapKey.Edges) == 0 && key != nil {
				if caption := s.captionContext(key); caption != "" {
					return caption
				}
			}
			if strings.EqualFold(firstPart, "fill-pattern") {
				return "fill-pattern."
			}
			return firstPart
		}
	}

	return ""
}

// A partially written shape value cannot be compiled yet. Walk its authored
// ancestors, including declarations written in separate maps or dotted keys.
func (s completionScope) shapeValueContext(owner []*d2ast.StringBox) string {
	shapePath := d2ast.MakeKeyPath([]string{"shape"}).Path
	layoutPath := d2ast.MakeKeyPath([]string{"layout"}).Path
	context := "shape:"
	boardRoot := len(boardPrefixOf(owner))
	legacySequence := false
	for i := boardRoot; i < len(owner); i++ {
		part := owner[i].Unbox()
		if part.IsUnquoted() && part.ScalarString() == "annotation" {
			return "annotation.shape:"
		}
		if part.IsUnquoted() && (part.ScalarString() == "source-arrowhead" || part.ScalarString() == "target-arrowhead") {
			return part.ScalarString() + ".shape:"
		}
		path := append(owner[:i:i], shapePath...)
		var name string
		if shape := declaredScalar(s.root, path); shape != nil {
			name = strings.ToLower(shape.ScalarString())
		}
		layout := declaredScalar(s.root, append(owner[:i:i], layoutPath...))
		switch {
		case name == d2target.ShapeSequenceDiagramV2 || layout != nil && strings.EqualFold(layout.ScalarString(), d2target.LayoutSequence):
			context = "sequence-lane.shape:"
		case context == "shape:":
			legacySequence = legacySequence || name == d2target.ShapeSequenceDiagram
			if i == len(owner)-1 && i > boardRoot && !legacySequence && d2target.CanHavePorts(name) {
				return "child.shape:"
			}
			continue
		case name == d2target.ShapeSequenceDiagramActorGroup:
			context = "sequence-actor-group.shape:"
		case name == d2target.ShapeSequenceDiagramEdgeGroup:
			context = "sequence-frame.shape:"
			branched := declaredScalar(s.root, append(path, d2ast.MakeKeyPath([]string{"branched"}).Path...))
			if branched != nil && strings.EqualFold(branched.ScalarString(), "true") {
				context = "sequence-branch.shape:"
			}
		case context == "sequence-branch.shape:":
			context = "sequence-frame.shape:"
		default:
			context = "sequence-item.shape:"
		}
	}
	return context
}

// Look up the shape belonging to the label, including declarations split
// between a dotted path and nested maps. Only frame captions expose a fill.
func (s completionScope) captionContext(key *d2ast.KeyPath) string {
	i := len(key.Path) - 1
	option := "label."
	if i >= 0 && key.Path[i].Unbox().IsUnquoted() && key.Path[i].ScalarString() == "style" {
		i--
		option = "label.style."
	}
	if i < 0 || !key.Path[i].Unbox().IsUnquoted() || key.Path[i].ScalarString() != "label" {
		return ""
	}
	// Append to a copy so the incomplete AST key still names the label.
	path := append(key.Path[:i:i], d2ast.MakeKeyPath([]string{"shape"}).Path[0])
	if shape := declaredScalar(s.root, s.qualified(path)); shape != nil && strings.EqualFold(shape.ScalarString(), d2target.ShapeSequenceDiagramEdgeGroup) {
		return "edge-group." + option
	}
	return option
}

func optionPath(full []*d2ast.StringBox) bool {
	// Skip board and class names, which can themselves be keywords.
	for len(full) >= 2 {
		kw := d2ast.Keyword(full[0].Unbox())
		if _, board := d2ast.BoardKeywords[kw]; !board {
			if kw == "classes" {
				full = full[2:]
			}
			break
		}
		full = full[2:]
	}
	if len(full) == 0 {
		return false
	}
	// Options belong to shapes and containers. A quoted keyword
	// is an ordinary name, including inside a board or a class.
	for _, seg := range full[:len(full)-1] {
		if d2ast.Keyword(seg.Unbox()) != "" {
			return false
		}
	}
	return true
}

// Follow declarations across nested maps and dotted keys. When the layout
// is unknown, offer the options of all layouts.
func (s completionScope) optionsContext(path []*d2ast.StringBox, atValue bool) string {
	full := s.qualified(path)
	if !optionPath(full) {
		return ""
	}
	keyword := d2ast.Keyword(path[len(path)-1].Unbox())
	if keyword == "layout" || keyword == "grid-map" {
		owner := full[:len(full)-1]
		*s.layout = layoutAt(s.root, owner)
		value := s.layout.value("layout")
		if keyword == "grid-map" {
			// Resolve the flat spelling in the same scope as layout.map.
			if value != nil && !strings.EqualFold(value.ScalarString(), d2target.LayoutGrid) {
				return ""
			}
			return "grid.layout.map:"
		}
		if value == nil {
			return ".layout."
		}
		return strings.ToLower(value.ScalarString()) + ".layout."
	}
	value := declaredScalar(s.root, full)
	if value == nil {
		if atValue {
			return "shape."
		}
		return ""
	}
	name := d2target.CanonicalShape(value.ScalarString())
	if hasShapeOptions(name) {
		return name + ".shape."
	}
	return ""
}

func hasShapeOptions(shape string) bool {
	switch shape {
	case d2target.ShapeImage, d2target.ShapeSQLTable:
		return true
	default:
		return len(d2target.ShapeOptions(shape)) != 0
	}
}

// Scenarios and steps can inherit their layout and shape from the base
// board. A layer starts a fresh scope.
func declaredScalar(m *d2ast.Map, path []*d2ast.StringBox) d2ast.Scalar {
	if k, _ := declaredKey(m, path); k != nil {
		return keyScalar(k)
	}
	return nil
}

// A nil key with found=true marks a mode change. It stops lookup of
// earlier grid options, including those on a parent board.
func declaredKey(m *d2ast.Map, path []*d2ast.StringBox) (*d2ast.Key, bool) {
	for {
		if value, found := localKey(m, path); found {
			return value, true
		}
		board := boardPrefixOf(path)
		if len(board) == 0 || d2ast.Keyword(board[len(board)-2].Unbox()) == "layers" {
			return nil, false
		}
		n := len(board) - 2
		path = append(path[:n:n], path[n+2:]...)
	}
}

// A declaration for a.b.shape may be split across maps or dotted keys.
func localKey(m *d2ast.Map, path []*d2ast.StringBox) (*d2ast.Key, bool) {
	for i := len(m.Nodes) - 1; i >= 0; i-- {
		k := m.Nodes[i].MapKey
		if k == nil || len(k.Edges) != 0 || k.NotAmpersand || k.Key == nil {
			continue
		}
		n := len(k.Key.Path)
		if n == 0 || n > len(path) || k.Key.Edge != nil || !slices.EqualFunc(k.Key.Path, path[:n], sameOwnerPart) {
			continue
		}
		if n < len(path) {
			if k.Value.Map != nil {
				if value, found := localKey(k.Value.Map, path[n:]); found {
					return value, true
				}
			}
			// Repeating the same layout keeps its options.
			if n+1 == len(path) && d2ast.Keyword(k.Key.Last().Unbox()) == "layout" {
				if mode := keyScalar(k); mode != nil && !strings.EqualFold(mode.ScalarString(), d2target.LayoutGrid) {
					return nil, true
				}
			}
			continue
		}
		if !k.Key.Last().Unbox().IsUnquoted() {
			continue
		}
		if keyScalar(k) != nil || k.Value.Array != nil {
			return k, true
		}
	}
	return nil, false
}

func keyScalar(k *d2ast.Key) d2ast.Scalar {
	if primary := k.Primary.Unbox(); primary != nil {
		return primary
	}
	return k.Value.ScalarBox().Unbox()
}

// AnnotationStylePath tracks annotation color keys across dotted and nested maps.
func AnnotationStylePath(parent string, key *d2ast.KeyPath) string {
	if key == nil {
		return ""
	}
	for _, part := range key.Path {
		word := d2ast.Keyword(part.Unbox())
		switch {
		case word == "annotation":
			parent = word
		case parent == "annotation" && word == "style", parent == "annotation.style" && (word == "stroke" || word == "font-color"):
			parent += "." + word
		default:
			parent = ""
		}
	}
	return parent
}

// Follow only the connection icon's property path. Shape maps and arrowhead
// attributes use their own existing completion contexts.
func connectionIconKey(parent string, key *d2ast.KeyPath) string {
	if parent == "" {
		return ""
	}
	for _, part := range key.Path {
		switch path := parent + "." + d2ast.Keyword(part.Unbox()); path {
		case "connection.icon", "connection.icon.style", "connection.icon.near", "connection.icon.shape", "connection.icon.style.animated":
			parent = path
		default:
			return ""
		}
	}
	return parent
}

func columnByteOffset(text string, column int, utf16Pos bool) int {
	if column <= 0 {
		return 0
	}
	if !utf16Pos {
		return column
	}

	units := 0
	for byteOffset, r := range text {
		if units >= column {
			return byteOffset
		}
		runeUnits := utf16.RuneLen(r)
		if units+runeUnits > column {
			return byteOffset
		}
		units += runeUnits
	}
	return len(text)
}

func isAfterDot(text string, pos int) bool {
	return pos > 0 && pos <= len(text) && text[pos-1] == '.'
}

func isAfterColon(text string, pos int) bool {
	if pos < 1 || pos > len(text) {
		return false
	}
	i := pos - 1
	for i >= 0 && unicode.IsSpace(rune(text[i])) {
		i--
	}
	return i >= 0 && text[i] == ':'
}

func isPositionInMap(line, column int, m *d2ast.Map) bool {
	if m == nil {
		return false
	}

	mapRange := m.Range
	if line < mapRange.Start.Line || line > mapRange.End.Line {
		return false
	}

	if line == mapRange.Start.Line && column < mapRange.Start.Column {
		return false
	}
	if line == mapRange.End.Line && column > mapRange.End.Column {
		return false
	}
	return true
}

func getShapeCompletions(context string) []CompletionItem {
	items := make([]CompletionItem, 0, len(d2target.Shapes))
	for _, shape := range d2target.Shapes {
		if _, deprecated := d2target.DeprecatedLayoutShape(shape); deprecated || shape == d2target.ShapeSequenceDiagram {
			continue
		}
		switch shape {
		case d2target.ShapePort:
			if context != "child.shape:" {
				continue
			}
		case d2target.ShapeSequenceDiagramActor:
			if context != "sequence-item.shape:" {
				continue
			}
		case d2target.ShapeSequenceDiagramEdgeGroup, d2target.ShapeSequenceDiagramCheckpoint:
			if context != "sequence-lane.shape:" && context != "sequence-frame.shape:" {
				continue
			}
		case d2target.ShapeSequenceDiagramActorGroup:
			if context != "sequence-lane.shape:" && context != "sequence-frame.shape:" && context != "sequence-actor-group.shape:" {
				continue
			}
		}
		item := CompletionItem{
			Label:      shape,
			Kind:       ShapeCompletion,
			Detail:     "shape",
			InsertText: shape,
		}
		if shape == d2target.ShapePort {
			item.Detail = "Named connection point on the parent border. Set shape.side and shape.icon."
		}
		items = append(items, item)
	}
	return items
}

func getLayoutCompletions() []CompletionItem {
	items := make([]CompletionItem, 0, len(d2target.Layouts))
	for _, layout := range d2target.Layouts {
		var detail string
		switch layout {
		case d2target.LayoutAuto:
			detail = "Choose a layout automatically (default)"
		case d2target.LayoutHierarchical:
			detail = "Arrange children in ranks along the direction of flow"
		case d2target.LayoutOrthogonal:
			detail = "Use standard TALA placement with right-angle routes"
		case d2target.LayoutCycle:
			detail = "Arrange peers clockwise, optionally around a central child"
		case d2target.LayoutGrid:
			detail = "Arrange children in rows and columns"
		case d2target.LayoutSequence:
			detail = "Show actors and messages in sequence"
		}
		items = append(items, CompletionItem{Label: layout, Kind: KeywordCompletion, Detail: detail, InsertText: layout})
	}
	return items
}

func getLayoutOptionCompletions(owner, field string, scope *layoutScope) []CompletionItem {
	var items []CompletionItem
	for _, layout := range d2target.Layouts {
		if owner != "" && owner != layout {
			continue
		}
		var mapped, canMap bool
		if layout == d2target.LayoutGrid {
			mapped, canMap = scope.gridPlacement()
		}
		for _, option := range d2target.LayoutOptions(layout) {
			if layout == d2target.LayoutGrid {
				switch option.Name {
				case "padding":
					if scope.boardRoot {
						continue
					}
				case "map":
					if !canMap {
						continue
					}
				case "rows", "columns", "flow":
					if mapped {
						continue
					}
				}
			}
			if field == "" {
				// An unknown mode can offer the same option from multiple layouts.
				if owner == "" && slices.ContainsFunc(items, func(item CompletionItem) bool { return item.Label == option.Name }) {
					continue
				}
				items = append(items, CompletionItem{Label: option.Name, Kind: KeywordCompletion, Detail: option.Detail, InsertText: option.Name + ": "})
			} else if field == option.Name+":" {
				if option.Values != nil && option.Values.Type == "grid tracks" {
					return gridTrackCompletions(scope.trackCount(option.Name))
				}
				if option.Values != nil && option.Values.Type == "block" {
					return []CompletionItem{{Label: "(grid map)", Kind: KeywordCompletion, Detail: option.Detail, InsertText: "|\n  a a\n  b _\n|"}}
				}
				if option.Values != nil && option.Values.Type == "integer" {
					label := "(nonnegative pixels)"
					if option.Name == "rows" || option.Name == "columns" {
						label = "(positive integer)"
					}
					return []CompletionItem{{Label: label, Kind: KeywordCompletion, Detail: option.Detail}}
				}
				return getShapeOptionValues(option.Values)
			}
		}
	}
	return items
}

func getShapeOptionCompletions(owner string) []CompletionItem {
	switch owner {
	case d2target.ShapeImage:
		return []CompletionItem{
			{Label: "src", Kind: KeywordCompletion, Detail: "image URL or file path", InsertText: "src: "},
			{Label: "fit", Kind: KeywordCompletion, Detail: "how the image fits its shape", InsertText: "fit: "},
			{Label: "position", Kind: KeywordCompletion, Detail: "anchor position for the fitted image", InsertText: "position: "},
		}
	case d2target.ShapeSQLTable:
		return []CompletionItem{
			{Label: "primary-key", Kind: KeywordCompletion, Detail: "composite primary key columns", InsertText: "primary-key: "},
		}
	}
	var items []CompletionItem
	for _, option := range d2target.ShapeOptions(owner) {
		items = append(items, CompletionItem{Label: option.Name, Kind: KeywordCompletion, Detail: option.Detail, InsertText: option.Name + ": "})
	}
	return items
}

func getShapeOptionValueCompletions(owner, name string) []CompletionItem {
	switch strings.ToLower(name) {
	case "src":
		if owner == "" || owner == d2target.ShapeImage {
			return []CompletionItem{{
				Label:  "(image URL or file path)",
				Kind:   KeywordCompletion,
				Detail: "e.g. ./image.png or https://example.com/image.svg",
			}}
		}
		return nil
	case "fit":
		if owner == "" || owner == d2target.ShapeImage {
			return getImageFitCompletions()
		}
		return nil
	case "position":
		if owner == "" || owner == d2target.ShapeImage {
			return getImagePositionCompletions()
		}
		return nil
	case "primary-key":
		if owner == "" || owner == d2target.ShapeSQLTable {
			return []CompletionItem{{
				Label:  "(array of column names)",
				Kind:   KeywordCompletion,
				Detail: "e.g. [col_a; col_b] or []",
			}}
		}
		return nil
	}
	if owner == "" {
		return getShapeOptionValues(d2target.UnqualifiedShapeOptionValues(name))
	}
	if spec := d2target.FindShapeOption(owner, name); spec != nil {
		return getShapeOptionValues(spec.Values)
	}
	return nil
}

func getImageFitCompletions() []CompletionItem {
	fits := []d2target.ImageFit{
		d2target.ImageContain,
		d2target.ImageCover,
		d2target.ImageFill,
		d2target.ImageNone,
		d2target.ImageScaleDown,
	}
	items := make([]CompletionItem, len(fits))
	for i, fit := range fits {
		items[i] = CompletionItem{
			Label:      string(fit),
			Kind:       KeywordCompletion,
			Detail:     "image fit",
			InsertText: string(fit),
		}
	}
	return items
}

func getImagePositionCompletions() []CompletionItem {
	positions := []string{
		"center",
		"top-left", "top-center", "top-right",
		"center-left", "center-center", "center-right",
		"bottom-left", "bottom-center", "bottom-right",
	}
	items := make([]CompletionItem, len(positions))
	for i, pos := range positions {
		items[i] = CompletionItem{
			Label:      pos,
			Kind:       KeywordCompletion,
			Detail:     "image position",
			InsertText: pos,
		}
	}
	return items
}

func getShapeOptionValues(values *d2target.ShapeOptionValues) []CompletionItem {
	if values == nil {
		return nil
	}
	if values.Type == "child ID" {
		return []CompletionItem{{Label: "(child ID)", Kind: KeywordCompletion, Detail: "ID of the direct child to place at the center"}}
	}
	items := make([]CompletionItem, len(values.Allowed))
	for i, value := range values.Allowed {
		items[i] = CompletionItem{Label: value, Kind: KeywordCompletion, Detail: values.Type, InsertText: value}
	}
	return items
}

func getValueCompletions(property string) []CompletionItem {
	switch property {
	case "opacity":
		return []CompletionItem{{
			Label:      "(number between 0.0 and 1.0)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. 0.4",
			InsertText: "",
		}}
	case "stroke-width":
		return []CompletionItem{{
			Label:      "(number between 0 and 15)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. 2",
			InsertText: "",
		}}
	case "font-size":
		return []CompletionItem{{
			Label:      "(number between 8 and 100)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. 14",
			InsertText: "",
		}}
	case "stroke-dash":
		return []CompletionItem{{
			Label:      "(number between 0 and 10)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. 5",
			InsertText: "",
		}}
	case "border-radius":
		return []CompletionItem{{
			Label:      "(number greater than or equal to 0)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. 4",
			InsertText: "",
		}}
	case "font-color", "stroke", "fill":
		return []CompletionItem{{
			Label:      "(color name, hex code, or gradient)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. blue, \"#ff0000\", \"linear-gradient(red, blue)\"",
			InsertText: "",
		}}
	case "width", "height", "top", "left":
		return []CompletionItem{{
			Label:      "(pixels)",
			Kind:       KeywordCompletion,
			Detail:     "e.g. 400",
			InsertText: "",
		}}
	}
	return nil
}

func getStyleCompletions() []CompletionItem {
	items := make([]CompletionItem, 0, len(d2ast.StyleKeywords))
	for keyword := range d2ast.StyleKeywords {
		item := CompletionItem{
			Label:      keyword,
			Kind:       StyleCompletion,
			Detail:     "style property",
			InsertText: keyword + ": ",
		}
		items = append(items, item)
	}
	return items
}

func getBooleanCompletions() []CompletionItem {
	return []CompletionItem{
		{
			Label:      "true",
			Kind:       KeywordCompletion,
			Detail:     "boolean",
			InsertText: "true",
		},
		{
			Label:      "false",
			Kind:       KeywordCompletion,
			Detail:     "boolean",
			InsertText: "false",
		},
	}
}

func getFillPatternCompletions() []CompletionItem {
	items := make([]CompletionItem, 0, len(d2ast.FillPatterns))
	for _, pattern := range d2ast.FillPatterns {
		item := CompletionItem{
			Label:      pattern,
			Kind:       KeywordCompletion,
			Detail:     "fill pattern",
			InsertText: pattern,
		}
		items = append(items, item)
	}
	return items
}

func getTextTransformCompletions() []CompletionItem {
	items := make([]CompletionItem, 0, len(d2ast.TextTransforms))
	for _, transform := range d2ast.TextTransforms {
		item := CompletionItem{
			Label:      transform,
			Kind:       KeywordCompletion,
			Detail:     "text transform",
			InsertText: transform,
		}
		items = append(items, item)
	}
	return items
}

func frameLabelCompletions() []CompletionItem {
	return append(getLabelCompletions(), CompletionItem{Label: "style.fill", Kind: StyleCompletion, Detail: "frame caption background", InsertText: "style.fill: "})
}

func getLabelCompletions() []CompletionItem {
	return []CompletionItem{{
		Label:      "near",
		Kind:       StyleCompletion,
		Detail:     "label position",
		InsertText: "near: ",
	}}
}

func getNearCompletions() []CompletionItem {
	items := make([]CompletionItem, 0, len(d2ast.LabelPositionsArray)+1)

	items = append(items, CompletionItem{
		Label:      "(object ID)",
		Kind:       KeywordCompletion,
		Detail:     "e.g. container.inner_shape",
		InsertText: "",
	})

	for _, pos := range d2ast.LabelPositionsArray {
		item := CompletionItem{
			Label:      pos,
			Kind:       KeywordCompletion,
			Detail:     "label position",
			InsertText: pos,
		}
		items = append(items, item)
	}
	return items
}

func getTooltipCompletions() []CompletionItem {
	return []CompletionItem{
		{
			Label:      "(markdown)",
			Kind:       KeywordCompletion,
			Detail:     "markdown formatted text",
			InsertText: "|md\n  # Tooltip\n  Hello world\n|",
		},
	}
}

func getAnnotationCompletions() []CompletionItem {
	completions := []struct{ label, detail string }{
		{"shape", "the mark to draw"},
		{"near", "side of the target for the note"},
		{"style.stroke", "color of the mark and its note"},
		{"style.font-color", "color of the note alone"},
	}
	items := make([]CompletionItem, len(completions))
	for i, c := range completions {
		items[i] = CompletionItem{
			Label:      c.label,
			Kind:       StyleCompletion,
			Detail:     c.detail,
			InsertText: c.label + ": ",
		}
	}
	return items
}

func getAnnotationShapeCompletions() []CompletionItem {
	details := map[string]string{
		"circle":    "ring around a shape (default)",
		"box":       "frame around a shape",
		"underline": "line under the shape's label (default for text)",
		"brace":     "curly brace along one side (default for containers)",
		"cross":     "strike a shape or connection out",
		"trace":     "follow a connection's route (default for connections)",
		"highlight": "highlighter over the label of a shape or connection",
		"arrow":     "arrow from the note to the shape or connection",
		"lasso":     "one loop round every shape a class or glob gives it to",
	}
	items := make([]CompletionItem, len(d2ast.AnnotationShapesArray))
	for i, shape := range d2ast.AnnotationShapesArray {
		items[i] = CompletionItem{
			Label:      shape,
			Kind:       ShapeCompletion,
			Detail:     details[shape],
			InsertText: shape,
		}
	}
	return items
}

func getAnnotationNearCompletions() []CompletionItem {
	items := make([]CompletionItem, len(d2ast.AnnotationPositionsArray))
	for i, position := range d2ast.AnnotationPositionsArray {
		items[i] = CompletionItem{
			Label:      position,
			Kind:       KeywordCompletion,
			InsertText: position,
		}
	}
	return items
}

func getIconCompletions() []CompletionItem {
	return []CompletionItem{
		{
			Label:      "(URL, e.g. https://icons.d2lang.com/xyz.svg)",
			Kind:       KeywordCompletion,
			Detail:     "icon URL",
			InsertText: "https://icons.d2lang.com/essentials%2F073-add.svg",
		},
	}
}

func getDirectionCompletions() []CompletionItem {
	directions := []string{"up", "down", "right", "left"}
	items := make([]CompletionItem, len(directions))
	for i, dir := range directions {
		items[i] = CompletionItem{
			Label:      dir,
			Kind:       KeywordCompletion,
			Detail:     "direction",
			InsertText: dir,
		}
	}
	return items
}

func getArrowheadShapeCompletions() []CompletionItem {
	arrowheads := []string{
		"triangle",
		"arrow",
		"diamond",
		"circle",
		"cf-one", "cf-one-required",
		"cf-many", "cf-many-required",
	}

	items := make([]CompletionItem, len(arrowheads))
	details := map[string]string{
		"triangle":         "default",
		"arrow":            "like triangle but pointier",
		"cf-one":           "crows foot one",
		"cf-one-required":  "crows foot one (required)",
		"cf-many":          "crows foot many",
		"cf-many-required": "crows foot many (required)",
	}

	for i, shape := range arrowheads {
		detail := details[shape]
		if detail == "" {
			detail = "arrowhead shape"
		}
		items[i] = CompletionItem{
			Label:      shape,
			Kind:       ShapeCompletion,
			Detail:     detail,
			InsertText: shape,
		}
	}
	return items
}

func getArrowheadCompletions() []CompletionItem {
	completions := []string{
		"shape",
		"label",
		"style.filled",
	}

	items := make([]CompletionItem, len(completions))

	for i, shape := range completions {
		items[i] = CompletionItem{
			Label:      shape,
			Kind:       ShapeCompletion,
			InsertText: shape,
		}
	}
	return items
}
