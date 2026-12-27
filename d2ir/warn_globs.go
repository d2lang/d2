package d2ir

import (
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2key"
)

// A selector can run repeatedly during IR compilation. Observe successful
// matches after filters pass, even if another declaration already set the value.
type globWarningObserver struct {
	entry     *d2ast.Map
	report    func(string, d2ast.Range, string)
	unmatched bool
	byKey     map[*d2ast.Key]*observedGlob
	inOrder   []*observedGlob
}

type observedGlob struct {
	key             *d2ast.Key
	selector        d2ast.Node
	matched         bool
	first, opposite *d2ast.Key
}

func (w *globWarningObserver) register(k *d2ast.Key, scope *Map) {
	if w.byKey[k] != nil || k.Ampersand || k.NotAmpersand {
		return
	}
	var first, opposite *d2ast.Key
	if k.SupportsGlobFilters() {
		first, opposite = oppositeFilters(k.Value.Map)
	}
	var selector d2ast.Node
	if opposite == nil {
		if !w.unmatched || k.HasTripleGlob() {
			return
		}
		for f := ParentField(scope); f != nil && NodeBoardKind(f) == ""; f = ParentField(f) {
			// Vars, classes and other reserved values are templates or data.
			if d2ast.Keyword(f.Name) != "" {
				return
			}
		}
		selector = globStyleSelector(k, NodeBoardKind(scope) != "")
		if selector == nil {
			return
		}
	}
	glob := &observedGlob{key: k, selector: selector, first: first, opposite: opposite}
	w.byKey[k] = glob
	w.inOrder = append(w.inOrder, glob)
}

func (w *globWarningObserver) recordMatch(k *d2ast.Key) {
	if g := w.byKey[k]; g != nil {
		g.matched = true
	}
}

func (w *globWarningObserver) finish(m *Map) {
	if len(w.inOrder) == 0 {
		return
	}
	checkUnmatched := w.unmatched && hasDiagramObjects(m)
	for _, g := range w.inOrder {
		if second := g.opposite; second != nil {
			w.report("contradictory-glob-filters", second.Range, fmt.Sprintf("This glob both requires and excludes %s %q. Remove one of the filters. The first is at %s.", d2format.Format(second.Key), second.Value.ScalarBox().ScalarString(), g.first.Range))
			continue
		}
		if checkUnmatched && !g.matched {
			kind := "shapes"
			if len(g.key.Edges) != 0 {
				kind = "connections"
			}
			w.report("unmatched-glob", g.selector.GetRange(), fmt.Sprintf("The selector %q did not match any %s while compiling this diagram.", d2format.Format(g.selector), kind))
		}
	}
}

// A standalone style pack without any diagram objects has no concrete targets.
func hasDiagramObjects(m *Map) bool {
	if m == nil {
		return false
	}
	for _, f := range m.Fields {
		keyword := d2ast.Keyword(f.Name)
		if keyword == "" {
			return true
		}
		if _, group := d2ast.BoardKeywords[keyword]; group && f.Map() != nil {
			for _, b := range f.Map().Fields {
				if hasDiagramObjects(b.Map()) {
					return true
				}
			}
		}
	}
	return len(m.Edges) != 0
}

func globStyleSelector(k *d2ast.Key, atBoardRoot bool) d2ast.Node {
	if len(k.Edges) != 0 {
		if len(k.Edges) != 1 || k.EdgeIndex == nil || !globStyleValue(k.EdgeKey, k.Primary, k.Value, false) {
			return nil
		}
		if k.Key != nil && k.Key.HasGlob() {
			return nil
		}
		r := k.Range
		r.End = k.EdgeIndex.Range.End
		return &d2ast.Key{Range: r, Key: k.Key, Edges: k.Edges, EdgeIndex: k.EdgeIndex}
	}
	if k.Key == nil {
		return nil
	}
	// The selector includes every shape ID before the style property.
	var path []*d2ast.StringBox
	if fields := d2key.FieldPath(k); fields != nil {
		path = fields.Path
	}
	array := k.Key.Array
	atBoardRoot = atBoardRoot && array == nil
	cut := len(path)
	for i := 0; i < len(path); i++ {
		keyword := d2ast.Keyword(path[i].Unbox())
		_, boardGroup := d2ast.BoardKeywords[keyword]
		if boardGroup && atBoardRoot {
			// Only a named board can qualify an ordinary shape selector.
			if i+1 >= len(path) || path[i+1].UnquotedString != nil && len(path[i+1].UnquotedString.Pattern) != 0 {
				return nil
			}
			i++
			continue
		}
		if keyword != "" && !boardGroup {
			cut = i
			break
		}
		atBoardRoot = false
	}
	if !(&d2ast.KeyPath{Path: path[:cut], Array: array}).HasGlob() {
		return nil
	}
	if !globStyleValue(&d2ast.KeyPath{Path: path[cut:]}, k.Primary, k.Value, false) {
		return nil
	}
	r := k.Key.Range
	if cut != 0 {
		r.End = path[cut-1].Unbox().GetRange().End
	}
	shapes := &d2ast.KeyPath{Range: r, Path: path[:cut]}
	if array == nil {
		return shapes
	}
	selector := &d2ast.Key{Range: r, Key: k.Key}
	if cut != 0 {
		selector.EdgeKey = shapes
	}
	return selector
}

// Accept style.fill, style: {fill: ...} and filtered maps of directly
// written style assignments. Exclude style libraries that create shapes.
func globStyleValue(kp *d2ast.KeyPath, primary d2ast.ScalarBox, val d2ast.ValueBox, inStyle bool) bool {
	var path []*d2ast.StringBox
	if kp != nil {
		path = kp.Path
	}
	if !inStyle && len(path) > 0 {
		if d2ast.Keyword(path[0].Unbox()) != "style" {
			return false
		}
		path, inStyle = path[1:], true
	}
	if len(path) > 0 {
		if !inStyle {
			return false
		}
		first := d2ast.Keyword(path[0].Unbox())
		if len(path) == 2 && first == "fill-pattern" && primary.Unbox() == nil && path[1].Unbox().IsUnquoted() && strings.EqualFold(path[1].Unbox().ScalarString(), "color") {
			return val.ScalarBox().Unbox() != nil && val.Null == nil && val.Suspension == nil
		}
		if len(path) == 1 && first == "fill-pattern" && val.Map != nil {
			hasColor := false
			for _, n := range val.Map.Nodes {
				if n.Comment != nil || n.BlockComment != nil {
					continue
				}
				k := n.MapKey
				if k == nil || k.Key == nil || len(k.Edges) != 0 || k.Primary.Unbox() != nil || len(k.Key.Path) != 1 {
					return false
				}
				sub := k.Key.Path[0].Unbox()
				if !sub.IsUnquoted() || !strings.EqualFold(sub.ScalarString(), "color") {
					return false
				}
				if k.Value.ScalarBox().Unbox() == nil || k.Value.Null != nil || k.Value.Suspension != nil {
					return false
				}
				hasColor = true
			}
			return hasColor
		}
		if primary.Unbox() != nil {
			return false
		}
		_, ok := d2ast.StyleKeywords[first]
		return len(path) == 1 && ok && val.ScalarBox().Unbox() != nil && val.Null == nil && val.Suspension == nil
	}
	if primary.Unbox() != nil || val.Map == nil {
		return false
	}
	hasStyle := false
	for _, n := range val.Map.Nodes {
		if n.Comment != nil || n.BlockComment != nil {
			continue
		}
		k := n.MapKey
		if k == nil || k.Key == nil || len(k.Edges) != 0 {
			return false
		}
		if k.Ampersand || k.NotAmpersand {
			if k.Primary.Unbox() != nil {
				return false
			}
			continue
		}
		if !globStyleValue(k.Key, k.Primary, k.Value, inStyle) {
			return false
		}
		hasStyle = true
	}
	return hasStyle
}

func oppositeFilters(m *d2ast.Map) (first, second *d2ast.Key) {
	if m == nil {
		return nil, nil
	}
	type predicate struct{ property, value string }
	var seen map[predicate]*d2ast.Key
	for _, n := range m.Nodes {
		k := n.MapKey
		if k == nil || (!k.Ampersand && !k.NotAmpersand) || k.Key == nil || len(k.Edges) != 0 || k.Key.HasGlob() {
			continue
		}
		value := k.Value.ScalarBox().Unbox()
		if value == nil || hasSubstitution(value) || strings.Contains(value.ScalarString(), "*") {
			continue
		}
		val := value.ScalarString()
		if p := k.Key.Path; len(p) >= 2 && d2ast.Keyword(p[len(p)-2].Unbox()) == "layout" {
			val = strings.ToLower(val)
			if strings.EqualFold(p[len(p)-1].ScalarString(), "numbered") {
				val = canonicalLayoutNumbering(val)
			}
		}
		property := d2format.Format(k.Key)
		switch field := globFilterKey(k.Key.Last().Unbox()); field {
		case "src", "dst":
			if len(k.Key.Path) == 1 {
				property = field
				path := endpointFilterPath(value)
				if len(path) == 0 {
					continue
				}
				val = foldString(d2format.FormatKeyPath(path))
			}
		case "shape":
			val = d2target.CanonicalShape(val)
		case "constraint":
			val = d2target.CanonicalSQLConstraint(val)
		default:
			if foldedFilterValue(k.Key) {
				val = strings.ToLower(val)
			}
		}
		p := predicate{property, val}
		if prior := seen[p]; prior != nil {
			if prior.NotAmpersand != k.NotAmpersand {
				return prior, k
			}
			continue
		}
		if seen == nil {
			seen = make(map[predicate]*d2ast.Key)
		}
		seen[p] = k
	}
	return nil, nil
}
