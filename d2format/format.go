package d2format

import (
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/internal/d2key"
	"github.com/d2lang/d2/internal/gridmap"
)

// TODO: edges with shared path should be fmted as <rel>.(x -> y)
func Format(n d2ast.Node) string {
	var p printer
	p.node(n)
	return p.sb.String()
}

type printer struct {
	sb          strings.Builder
	indentStr   string
	inKey       bool
	keyScope    d2key.Scope
	inLayout    bool
	configScope configScope
}

type configScope int

const (
	configNone configScope = iota
	configVars
	configD2
	configLayoutEngine
)

func (p *printer) indent() {
	p.indentStr += " " + " "
}

func (p *printer) deindent() {
	p.indentStr = p.indentStr[:len(p.indentStr)-2]
}

func (p *printer) newline() {
	p.sb.WriteByte('\n')
	p.sb.WriteString(p.indentStr)
}

func (p *printer) node(n d2ast.Node) {
	p.nodeAt(n, standalone)
}

type tokenPosition int

const (
	standalone tokenPosition = iota
	arrayItem
	beforeMap
	linkValue  tokenPosition = 4 // can combine with beforeMap
	importPath tokenPosition = 8 // can combine with arrayItem and beforeMap
)

func (p *printer) nodeAt(n d2ast.Node, pos tokenPosition) {
	switch n := n.(type) {
	case *d2ast.Comment:
		p.comment(n)
	case *d2ast.BlockComment:
		p.blockComment(n)
	case *d2ast.Null:
		p.sb.WriteString("null")
	case *d2ast.Suspension:
		if n.Value {
			p.sb.WriteString("suspend")
		} else {
			p.sb.WriteString("unsuspend")
		}
	case *d2ast.Boolean:
		p.sb.WriteString(strconv.FormatBool(n.Value))
	case *d2ast.Number:
		p.sb.WriteString(n.Raw)
	case *d2ast.UnquotedString:
		p.interpolationBoxes(n.Value, false, !n.Range.OneLine(), pos)
	case *d2ast.DoubleQuotedString:
		p.sb.WriteByte('"')
		p.interpolationBoxes(n.Value, true, false, pos)
		p.sb.WriteByte('"')
	case *d2ast.SingleQuotedString:
		p.sb.WriteByte('\'')
		p.sb.WriteString(escapeSingleQuotedValue(n.Value))
		p.sb.WriteByte('\'')
	case *d2ast.BlockString:
		p.blockString(n)
	case *d2ast.Substitution:
		p.substitution(n)
	case *d2ast.Import:
		p._import(n, pos)
	case *d2ast.Array:
		p.array(n)
	case *d2ast.Map:
		p._map(n)
	case *d2ast.Key:
		p.mapKey(n)
	case *d2ast.KeyPath:
		p.key(n)
	case *d2ast.Edge:
		p.mapKey(&d2ast.Key{Edges: []*d2ast.Edge{n}})
	case *d2ast.EdgeIndex:
		p.edgeIndex(n)
	}
}

func (p *printer) comment(c *d2ast.Comment) {
	lines := strings.Split(c.Value, "\n")
	for i, line := range lines {
		p.sb.WriteString("#")
		if line != "" {
			p.sb.WriteByte(' ')
		}
		p.sb.WriteString(line)
		if i < len(lines)-1 {
			p.newline()
		}
	}
}

func (p *printer) blockComment(bc *d2ast.BlockComment) {
	p.sb.WriteString(`"""`)
	if bc.Range.OneLine() {
		p.sb.WriteByte(' ')
	}

	p.blockLines(bc.Value, bc.Range.OneLine())

	if !bc.Range.OneLine() {
		p.newline()
	} else {
		p.sb.WriteByte(' ')
	}
	p.sb.WriteString(`"""`)
}

func (p *printer) blockLines(value string, oneLine bool) {
	// With no nonblank line, the parser keeps all indentation as literal text.
	indent := strings.TrimSpace(value) != ""
	for _, line := range strings.Split(value, "\n") {
		if !oneLine {
			if line != "" && indent {
				p.newline()
			} else {
				p.sb.WriteByte('\n')
			}
		}
		p.sb.WriteString(line)
	}
}

func (p *printer) interpolationBoxes(boxes []d2ast.InterpolationBox, isDoubleString, continued bool, pos tokenPosition) {
	wholeToken := len(boxes) == 1
	for i, b := range boxes {
		if b.Substitution != nil {
			p.substitution(b.Substitution)
			continue
		}

		var text string
		switch {
		case isDoubleString && (!wholeToken || b.StringRaw == nil):
			// In parsed double-quoted strings, the raw suffix can include text
			// from before a substitution. Each decoded fragment is independent.
			text = escapeDoubledQuotedValue(*b.String, p.inKey)
		case b.StringRaw != nil && (wholeToken || matchesUnquotedFragment(*b.StringRaw, *b.String, i == len(boxes)-1)):
			text = *b.StringRaw
			if continued {
				text = escapeFoldedToken(text, p.inKey, i == 0)
			}
			if !isDoubleString {
				text = escapeRawInContext(text, pos, i == 0 && !p.inKey, i == len(boxes)-1)
			}
		default:
			text = escapeUnquotedValue(*b.String, p.inKey, wholeToken)
		}
		// A separator after a literal leading bracket can look like the
		// start of an endpoint array when a key is moved to another line.
		if p.inKey && !isDoubleString && i == 0 && strings.HasPrefix(text, "[") {
			if !strings.Contains(text, "]") || strings.ContainsAny(text, `"'|(`) {
				text = `\` + escapeRawInContext(text, arrayItem, false, false)
			}
		}
		if p.inKey && (p.keyScope == d2key.BoardFields || p.keyScope == d2key.ShapeFields) && wholeToken && !isDoubleString {
			lower := strings.ToLower(text)
			_, board := d2ast.BoardKeywords[lower]
			if _, ok := d2ast.ReservedKeywords[lower]; ok && (!board || p.keyScope == d2key.BoardFields) {
				text = lower
			}
		}
		p.sb.WriteString(text)
	}
}

func (p *printer) blockString(bs *d2ast.BlockString) {
	quote := bs.Quote
	extend := '|'
	if quote != "" {
		extend, _ = utf8.DecodeLastRuneInString(quote)
	}
	for strings.Contains(bs.Value, "|"+quote) || strings.Contains(bs.Value, quote+"|") {
		quote += string(extend)
	}

	value, oneLine := bs.Value, bs.Range.OneLine()
	if bs.Range == (d2ast.Range{}) {
		oneLine = !strings.Contains(value, "\n")
		value = strings.TrimSpace(value)
	}

	p.sb.WriteString("|" + quote)
	p.sb.WriteString(bs.Tag)
	if !oneLine {
		p.indent()
	} else {
		p.sb.WriteByte(' ')
	}

	p.blockLines(value, oneLine)

	if !oneLine {
		p.deindent()
		p.newline()
	} else if value != "" {
		p.sb.WriteByte(' ')
	}
	p.sb.WriteString(quote + "|")
}

func (p *printer) path(els []*d2ast.StringBox, pos tokenPosition) {
	for i, s := range els {
		p.nodeAt(s.Unbox(), pos)
		if i < len(els)-1 {
			p.sb.WriteByte('.')
		}
	}
}

func (p *printer) substitution(s *d2ast.Substitution) {
	if s.Spread {
		p.sb.WriteString("...")
	}
	p.sb.WriteString("${")
	p.path(s.Path, standalone)
	p.sb.WriteByte('}')
}

func (p *printer) _import(i *d2ast.Import, pos tokenPosition) {
	if i.Spread {
		p.sb.WriteString("...")
	}
	p.sb.WriteString("@")
	pre := path.Clean(i.Pre)
	if pre != "." {
		p.sb.WriteString(pre)
		p.sb.WriteRune('/')
	}
	if len(i.Path) == 0 {
		return
	}
	filename := path.Clean(i.Path[0].ScalarString())
	selectsD2 := len(i.Path) > 1 && i.Path[1].UnquotedString != nil && i.Path[1].ScalarString() == "d2"
	if selectsD2 || strings.EqualFold(filename, "null") {
		// Quoting preserves filename case and distinguishes a .d2 field from a file extension.
		p.node(d2ast.FlatDoubleQuotedString(filename))
	} else {
		p.node(d2ast.RawString(filename, true))
	}
	if len(i.Path) > 1 {
		p.sb.WriteByte('.')
		p.path(i.Path[1:], pos|importPath)
	}
}

func (p *printer) array(a *d2ast.Array) {
	p.sb.WriteByte('[')
	if !a.Range.OneLine() {
		p.indent()
	}

	prev := d2ast.Node(a)
	for i := 0; i < len(a.Nodes); i++ {
		nb := a.Nodes[i]
		n := nb.Unbox()

		// Only a line comment can follow an item without a separator.
		if i > 0 && nb.Comment != nil {
			if n.GetRange().Start.Line == prev.GetRange().End.Line && n.GetRange().OneLine() {
				p.sb.WriteByte(' ')
				p.node(n)
				continue
			}
		}

		if !a.Range.OneLine() {
			if prev != a {
				if n.GetRange().Start.Line-prev.GetRange().End.Line > 1 {
					p.sb.WriteByte('\n')
				}
			}
			p.newline()
		} else if i > 0 {
			p.sb.WriteString("; ")
		}

		p.nodeAt(n, arrayItem)
		prev = n
	}

	// Keep a singleton endpoint array distinct from a literal [name].
	if a.Range.OneLine() && len(a.Nodes) == 1 && a.Nodes[0].KeyPath != nil {
		p.sb.WriteByte(';')
	}
	if !a.Range.OneLine() {
		p.deindent()
		p.newline()
	}
	p.sb.WriteByte(']')
}

func (p *printer) _map(m *d2ast.Map) {
	oneLine := !m.IsFileMap() && (len(m.Nodes) == 0 || m.Range.OneLine())
	if !m.IsFileMap() {
		p.sb.WriteByte('{')
		if !oneLine {
			p.indent()
		}
	}

	prev := d2ast.Node(m)
	for i := 0; i < len(m.Nodes); i++ {
		nb := m.Nodes[i]
		n := nb.Unbox()
		// A line comment can follow an entry without a separator.
		if i > 0 && nb.Comment != nil {
			if n.GetRange().Start.Line == prev.GetRange().End.Line && n.GetRange().OneLine() {
				p.sb.WriteByte(' ')
				p.node(n)
				continue
			}
		}

		if !oneLine {
			if prev != m {
				// Scenarios and steps inherit the state at their declaration.
				// Separate board sections visually without changing their order.
				if n.GetRange().Start.Line-prev.GetRange().End.Line > 1 || (p.keyScope == d2key.BoardFields && nb.IsBoardNode()) {
					p.sb.WriteByte('\n')
				}
			}
			if !m.IsFileMap() || i > 0 {
				p.newline()
			}
		} else if i > 0 {
			p.sb.WriteString("; ")
		}

		p.node(n)
		prev = n
	}

	if !m.IsFileMap() {
		if !oneLine {
			p.deindent()
			p.newline()
		}
		p.sb.WriteByte('}')
	} else if len(m.Nodes) > 0 {
		// Always write a trailing newline for nonempty file maps.
		p.sb.WriteByte('\n')
	}
}

func (p *printer) mapKey(mk *d2ast.Key) {
	if mk.Ampersand {
		p.sb.WriteByte('&')
	} else if mk.NotAmpersand {
		p.sb.WriteByte('!')
		p.sb.WriteByte('&')
	}
	valueScope, link := p.keyScope.Assignment(mk)
	valueCS := p.assignmentConfigScope(mk)
	var layout, gridMap bool
	if mk.HasKeyArray() {
		p.key(mk.Key)
		if mk.EdgeKey != nil {
			p.sb.WriteByte('.')
			parent := p.keyScope
			p.keyScope = d2key.ShapeFields
			layout, gridMap = p.fieldPath(mk.EdgeKey)
			p.keyScope = parent
		}
	} else if mk.Key != nil {
		layout, gridMap = p.fieldPath(mk.Key)
		if len(mk.Edges) != 0 || mk.Ampersand || mk.NotAmpersand {
			layout, gridMap = false, false
		}
	}

	if len(mk.Edges) > 0 {
		if mk.Key != nil {
			p.sb.WriteByte('.')
		}

		// A leading * arrow is only recognized inside an edge group.
		grouped := mk.Key != nil || mk.EdgeIndex != nil || mk.EdgeKey != nil || mk.Edges[0].SrcArrow == "*"
		if grouped {
			p.sb.WriteByte('(')
		}
		// Shape paths in endpoints use shape keyword rules, including in nested references.
		parent := p.keyScope
		p.keyScope = d2key.ShapeFields
		if mk.Edges[0].Src != nil {
			p.key(mk.Edges[0].Src)
			p.sb.WriteByte(' ')
		}
		for i, e := range mk.Edges {
			p.edgeArrowAndDst(e)
			if i < len(mk.Edges)-1 {
				p.sb.WriteByte(' ')
			}
		}
		p.keyScope = parent
		if grouped {
			p.sb.WriteByte(')')
		}

		if mk.EdgeIndex != nil {
			p.edgeIndex(mk.EdgeIndex)
		}
		if mk.EdgeKey != nil {
			p.sb.WriteByte('.')
			p.key(mk.EdgeKey)
		}
	}

	var valuePos tokenPosition
	if link {
		valuePos = linkValue
	}
	if mk.Primary.Unbox() != nil {
		p.sb.WriteString(": ")
		if valueCS != configLayoutEngine || !p.printRetiredLayoutValue(mk.Primary.Unbox()) {
			p.nodeAt(mk.Primary.Unbox(), beforeMap|valuePos)
		}
	}
	if mk.Value.Unbox() != nil {
		if mk.Primary.Unbox() == nil {
			p.sb.WriteString(": ")
		} else {
			p.sb.WriteByte(' ')
		}
		value := mk.Value.Unbox()
		if block := mk.Value.BlockString; block != nil && (block.ImplicitTag || block.Tag == "") {
			// A bare block in vars may be passed to grid-map, even by an
			// importing file. Preserve its omitted tag and original spacing.
			if gridMap || valueScope == d2key.VariableFields {
				bare := *block
				bare.Tag = ""
				if gridMap {
					bare.Value = gridmap.Align(block)
				}
				value = &bare
			}
		}
		parent, parentLayout, parentCS := p.keyScope, p.inLayout, p.configScope
		p.keyScope, p.inLayout = valueScope, layout
		if _, isMap := value.(*d2ast.Map); isMap && valueCS != configLayoutEngine {
			p.configScope = valueCS
		} else {
			p.configScope = configNone
		}
		if valueCS != configLayoutEngine || mk.Primary.Unbox() != nil || !p.printRetiredLayoutValue(value) {
			p.nodeAt(value, valuePos)
		}
		p.keyScope, p.inLayout, p.configScope = parent, parentLayout, parentCS
	}
}

func (p *printer) assignmentConfigScope(mk *d2ast.Key) configScope {
	if mk.Ampersand || mk.NotAmpersand || len(mk.Edges) != 0 || mk.Key == nil {
		return configNone
	}
	ks := p.keyScope
	cs := p.configScope
	for _, segment := range mk.Key.Path {
		s := segment.Unbox()
		keyword := d2ast.Keyword(s)
		switch {
		case ks == d2key.BoardFields && keyword == "vars":
			cs = configVars
		case cs == configVars && isPlainStringFold(s, "d2-config"):
			cs = configD2
		case cs == configD2 && isPlainStringExact(s, "layout-engine"):
			cs = configLayoutEngine
		default:
			cs = configNone
		}
		ks = ks.Child(keyword)
	}
	return cs
}

func (p *printer) printRetiredLayoutValue(n d2ast.Node) bool {
	switch v := n.(type) {
	case *d2ast.UnquotedString:
		if s, ok := plainInterpolation(v.Value); ok && isRetiredLayout(s) {
			p.sb.WriteString("tala")
			return true
		}
	case *d2ast.DoubleQuotedString:
		if s, ok := plainInterpolation(v.Value); ok && isRetiredLayout(s) {
			p.sb.WriteString(`"tala"`)
			return true
		}
	case *d2ast.SingleQuotedString:
		if isRetiredLayout(v.Value) {
			p.sb.WriteString("'tala'")
			return true
		}
	case *d2ast.BlockString:
		if isRetiredLayout(v.Value) {
			cloned := *v
			cloned.Value = "tala"
			p.blockString(&cloned)
			return true
		}
	}
	return false
}

// isRetiredLayout reports whether name selects a layout engine that D2 no
// longer ships. The formatter rewrites those to TALA.
func isRetiredLayout(name string) bool {
	return strings.EqualFold(name, "dagre") || strings.EqualFold(name, "elk")
}

func plainInterpolation(boxes []d2ast.InterpolationBox) (string, bool) {
	if len(boxes) != 1 || boxes[0].String == nil {
		return "", false
	}
	return *boxes[0].String, true
}

func plainStringValue(s d2ast.String) (string, bool) {
	switch v := s.(type) {
	case *d2ast.UnquotedString:
		return plainInterpolation(v.Value)
	case *d2ast.DoubleQuotedString:
		return plainInterpolation(v.Value)
	case *d2ast.SingleQuotedString:
		return v.Value, true
	case *d2ast.BlockString:
		return v.Value, true
	default:
		return "", false
	}
}

func isPlainStringFold(s d2ast.String, target string) bool {
	v, ok := plainStringValue(s)
	return ok && strings.EqualFold(v, target)
}

func isPlainStringExact(s d2ast.String, target string) bool {
	v, ok := plainStringValue(s)
	return ok && v == target
}

// fieldPath follows scopes through dotted assignments just as through nested maps.
// The name "map" denotes a grid block only directly under the layout keyword.
func (p *printer) fieldPath(k *d2ast.KeyPath) (layout, gridMap bool) {
	parent := p.keyScope
	layout = p.inLayout
	p.inKey = true
	for i, part := range k.Path {
		if i > 0 {
			p.sb.WriteByte('.')
		}
		s := part.Unbox()
		p.node(s)
		keyword := d2ast.Keyword(s)
		field := p.keyScope == d2key.BoardFields || p.keyScope == d2key.ShapeFields
		gridMap = field && keyword == "grid-map" || layout && s != nil && strings.EqualFold(s.ScalarString(), "map")
		layout = field && keyword == "layout"
		p.keyScope = p.keyScope.Child(keyword)
	}
	p.inKey = false
	p.keyScope = parent
	return layout, gridMap
}

func (p *printer) key(k *d2ast.KeyPath) {
	if k != nil && k.Array != nil {
		p.array(k.Array)
		return
	}
	if k != nil && k.Edge != nil {
		p.mapKey(k.Edge)
		return
	}
	p.inKey = true
	if k != nil {
		p.path(k.Path, standalone)
	}
	p.inKey = false
}

func (p *printer) edgeArrowAndDst(e *d2ast.Edge) {
	if e.SrcArrow == "" {
		p.sb.WriteByte('-')
	} else {
		p.sb.WriteString(e.SrcArrow)
	}
	if e.DstArrow == "" {
		p.sb.WriteByte('-')
	} else {
		if e.SrcArrow != "" {
			p.sb.WriteByte('-')
		}
		p.sb.WriteString(e.DstArrow)
	}
	if e.Dst != nil {
		p.sb.WriteByte(' ')
		p.key(e.Dst)
	}
}

func (p *printer) edgeIndex(ei *d2ast.EdgeIndex) {
	p.sb.WriteByte('[')
	if ei.Glob {
		p.sb.WriteByte('*')
	} else {
		p.sb.WriteString(strconv.Itoa(*ei.Int))
	}
	p.sb.WriteByte(']')
}

func KeyPath(kp *d2ast.KeyPath) (ida []string) {
	if kp.Edge != nil || kp.Array != nil {
		return []string{Format(kp)}
	}
	for _, s := range kp.Path {
		// We format each string of the key to ensure the resulting strings can be parsed
		// correctly.
		n := &d2ast.KeyPath{
			Path: []*d2ast.StringBox{d2ast.MakeValueBox(d2ast.RawString(s.Unbox().ScalarString(), true)).StringBox()},
		}
		ida = append(ida, Format(n))
	}
	return ida
}
