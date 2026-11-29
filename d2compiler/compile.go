package d2compiler

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2ir"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/color"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

type CompileOptions struct {
	// Context stops parsing and compilation when canceled. A nil Context is treated as
	// context.Background().
	Context  context.Context
	UTF16Pos bool
	// AnimateDuration overrides the root animate-duration, in milliseconds.
	AnimateDuration *int64
	// AnimateTweens controls sampling of step transitions. Nil follows
	// the root animate-interval. False compiles only the authored endpoints.
	AnimateTweens *bool
	// MaxVariableExpansion bounds work added by variable substitutions and the
	// automatic copies they induce. Zero uses d2ir.DefaultMaxVariableExpansion.
	MaxVariableExpansion int64
	// MaxGlobExpansion bounds work performed by glob matching and
	// materialization. Zero uses d2ir.DefaultMaxGlobExpansion. Explicit source
	// fields are not counted as materialization work.
	MaxGlobExpansion int64
	// MaxEdgeExpansion bounds distinct edge-segment and endpoint combinations
	// considered by edge globs. Zero uses d2ir.DefaultMaxEdgeExpansion. Explicit
	// edges do not consume this budget.
	MaxEdgeExpansion int64
	// MaxEdgeExpansionWork bounds all endpoint-pair examinations performed by
	// edge globs, including lazy replays. Zero uses the secure compiler default.
	MaxEdgeExpansionWork int64
	// FS is the file system used for resolving imports in the D2 text. Nil
	// disables imports. Callers that accept untrusted input should prefer a
	// filesystem constrained to the intended import root; lib/localfile provides
	// rooted and explicit unrestricted host-filesystem policies.
	FS fs.FS
}

func Compile(p string, r io.Reader, opts *CompileOptions) (*d2graph.Graph, *d2target.Config, error) {
	if opts == nil {
		opts = &CompileOptions{}
	}

	ast, err := d2parser.ParseContext(opts.Context, p, r, &d2parser.ParseOptions{
		UTF16Pos: opts.UTF16Pos,
	})
	if err != nil {
		return nil, nil, err
	}

	ir, _, err := d2ir.Compile(ast, &d2ir.CompileOptions{
		Context:              opts.Context,
		UTF16Pos:             opts.UTF16Pos,
		AnimateTweens:        opts.AnimateTweens,
		AnimateDuration:      opts.AnimateDuration,
		MaxVariableExpansion: opts.MaxVariableExpansion,
		MaxGlobExpansion:     opts.MaxGlobExpansion,
		MaxEdgeExpansion:     opts.MaxEdgeExpansion,
		MaxEdgeExpansionWork: opts.MaxEdgeExpansionWork,
		FS:                   opts.FS,
	})
	if err != nil {
		return nil, nil, err
	}

	g, err := compileGraph(opts.Context, ast, ir, true)
	if err != nil {
		return nil, nil, err
	}
	if opts.Context != nil {
		if err := opts.Context.Err(); err != nil {
			return nil, nil, err
		}
	}
	g.FS = opts.FS
	g.SortObjectsByAST()
	g.SortEdgesByAST()
	if opts.Context != nil {
		if err := opts.Context.Err(); err != nil {
			return nil, nil, err
		}
	}
	config, err := compileConfig(ir)
	if err != nil {
		return nil, nil, err
	}
	if opts.AnimateDuration != nil {
		if config == nil {
			config = &d2target.Config{}
		}
		config.AnimateDuration = opts.AnimateDuration
	}
	if opts.Context != nil {
		if err := opts.Context.Err(); err != nil {
			return nil, nil, err
		}
	}
	return g, config, nil
}

func compileIR(ast *d2ast.Map, m *d2ir.Map) (*d2graph.Graph, error) {
	return compileIRContext(context.Background(), ast, m)
}

func compileIRContext(ctx context.Context, ast *d2ast.Map, m *d2ir.Map) (*d2graph.Graph, error) {
	return compileGraph(ctx, ast, m, false)
}

func compileGraph(ctx context.Context, ast *d2ast.Map, m *d2ir.Map, owned bool) (*d2graph.Graph, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &compiler{
		err:       &d2parser.ParseError{},
		ctx:       ctx,
		ownedRoot: owned,
	}

	g := d2graph.NewGraph()
	g.AST = ast
	g.BaseAST = ast
	c.compileBoard(g, m)
	if c.stopped() {
		return nil, c.fatalErr
	}
	if len(c.err.Errors) > 0 {
		return nil, c.err
	}
	c.validateBoardLinks(g)
	if c.stopped() {
		return nil, c.fatalErr
	}
	if len(c.err.Errors) > 0 {
		return nil, c.err
	}
	return g, nil
}

func (c *compiler) compileBoard(g *d2graph.Graph, ir *d2ir.Map) *d2graph.Graph {
	if c.stopped() {
		return g
	}
	// Nested boards need a local class root, and CopyBase mutates its source.
	// V2 also hoists grouped actors and rewrites their IR references. Keep
	// ordinary single-board diagrams on the read-only path.
	previousScopes, previousRefScopes := c.sequenceScopes, c.sequenceRefScopes
	c.sequenceScopes, c.sequenceRefScopes = nil, nil
	defer func() { c.sequenceScopes, c.sequenceRefScopes = previousScopes, previousRefScopes }()
	owned := c.ownedRoot && g.Parent == nil
	if !ir.Root() || hasBoardFields(ir) {
		if err := d2ir.ReserveVariableExpansionCopy(c.ctx, ir); err != nil {
			c.fatalErr = err
			return g
		}
		ir = ir.Copy(nil).(*d2ir.Map)
		owned = true
	}
	selected := make(map[*d2ir.Map]bool)
	if c.sequenceDiagramMaps(ir, selected) {
		before := len(c.err.Errors)
		c.sequenceScopes = make(map[string][]d2ast.String)
		var err error
		ir, err = d2ir.EditGraphScopes(c.ctx, ir, selected, owned, c.preprocessSequenceDiagram)
		if err != nil {
			c.fatalErr = err
			return g
		}
		if len(c.err.Errors) != before {
			// Endpoints still use their original IR paths when normalization failed.
			return g
		}
	}
	c.compileMap(g.Root, ir)
	if c.stopped() {
		return g
	}
	c.compileSequenceDiagrams(g)
	c.validateGridDimensions(g)
	if c.stopped() {
		return g
	}
	c.setDefaultShapes(g)
	if c.stopped() {
		return g
	}
	if len(c.err.Errors) == 0 {
		c.validateKeys(g.Root, ir)
	}
	if c.stopped() {
		return g
	}
	c.validateLabels(g)
	if c.stopped() {
		return g
	}
	c.validateNear(g)
	if c.stopped() {
		return g
	}
	c.validateEdges(g)
	if c.stopped() {
		return g
	}
	c.validatePositionsCompatibility(g)
	if c.stopped() {
		return g
	}

	c.compileLegend(g, ir)
	if c.stopped() {
		return g
	}

	c.compileBoardsField(g, ir, "layers")
	c.compileBoardsField(g, ir, "scenarios")
	c.compileBoardsField(g, ir, "steps")
	if c.stopped() {
		return g
	}
	if len(g.Layers) > 0 || len(g.Scenarios) > 0 || len(g.Steps) > 0 {
		if err := d2ir.ReserveVariableExpansionCopy(c.ctx, ir); err != nil {
			c.fatalErr = err
			return g
		}
		if d2ir.ParentMap(ir).CopyBase(nil).Equal(ir.CopyBase(nil)) {
			g.IsFolderOnly = true
		}
	}
	if len(g.Objects) == 0 {
		g.IsFolderOnly = true
	}
	return g
}

func (c *compiler) validateGridDimensions(g *d2graph.Graph) {
	objects := make([]*d2graph.Object, 0, len(g.Objects)+1)
	objects = append(objects, g.Root)
	objects = append(objects, g.Objects...)
	for _, obj := range objects {
		if c.stopped() {
			return
		}
		if obj.GridRows == nil || obj.GridColumns == nil {
			continue
		}
		rows, rowsErr := strconv.Atoi(obj.GridRows.Value)
		columns, columnsErr := strconv.Atoi(obj.GridColumns.Value)
		if rowsErr != nil || columnsErr != nil {
			// compileReserved reports malformed and out-of-range integers at the
			// attribute itself. Avoid adding a less specific follow-on error.
			continue
		}
		if _, err := d2graph.GridCapacity(rows, columns); err != nil {
			key := obj.GridColumns.MapKey
			if key.Range.Before(obj.GridRows.MapKey.Range) {
				key = obj.GridRows.MapKey
			}
			c.errorf(key, "%v", err)
		}
	}
}

func hasBoardFields(ir *d2ir.Map) bool {
	// Use the same lookups as compileBoardsField, including GetField's live
	// ReservedKeywords rules for distinguishing quoted and unquoted names.
	return ir.GetField(d2ast.FlatUnquotedString("layers")) != nil ||
		ir.GetField(d2ast.FlatUnquotedString("scenarios")) != nil ||
		ir.GetField(d2ast.FlatUnquotedString("steps")) != nil
}

func (c *compiler) compileLegend(g *d2graph.Graph, m *d2ir.Map) {
	if c.stopped() {
		return
	}
	varsField := m.GetField(d2ast.FlatUnquotedString("vars"))
	if varsField == nil || varsField.Map() == nil {
		return
	}

	legendField := varsField.Map().GetField(d2ast.FlatUnquotedString("d2-legend"))
	if legendField == nil || legendField.Map() == nil {
		return
	}

	legendGraph := d2graph.NewGraph()

	c.compileMap(legendGraph.Root, legendField.Map())
	if c.stopped() {
		return
	}
	c.setDefaultShapes(legendGraph)

	objects := make([]*d2graph.Object, 0)
	for _, obj := range legendGraph.Objects {
		if c.stopped() {
			return
		}
		if obj.Style.Opacity != nil {
			if opacity, err := strconv.ParseFloat(obj.Style.Opacity.Value, 64); err == nil && opacity == 0 {
				continue
			}
		}
		obj.Box = &geo.Box{}
		obj.TopLeft = geo.NewPoint(10, 10)
		obj.Width = 100
		obj.Height = 100
		objects = append(objects, obj)
	}

	for _, edge := range legendGraph.Edges {
		if c.stopped() {
			return
		}
		edge.Route = []*geo.Point{
			{X: 10, Y: 10},
			{X: 110, Y: 10},
		}
	}

	legend := &d2graph.Legend{
		Objects: objects,
		Edges:   legendGraph.Edges,
	}

	if legendField.Primary() != nil && legendField.Primary().Value != nil {
		legend.Label = legendField.Primary().Value.ScalarString()
	}

	if len(legend.Objects) > 0 || len(legend.Edges) > 0 {
		g.Legend = legend
	}
}

func (c *compiler) compileBoardsField(g *d2graph.Graph, ir *d2ir.Map, fieldName string) {
	if c.stopped() {
		return
	}
	boards := ir.GetField(d2ast.FlatUnquotedString(fieldName))
	if boards.Map() == nil {
		return
	}
	for _, f := range boards.Map().Fields {
		if c.stopped() {
			return
		}
		m := f.Map()
		if f.Map() == nil {
			m = &d2ir.Map{}
		}
		if g.GetBoard(f.Name.ScalarString()) != nil {
			c.errorf(f.References[0].AST(), "board name %v already used by another board", f.Name.ScalarString())
			continue
		}
		g2 := d2graph.NewGraph()
		g2.Parent = g
		g2.AST = m.AST().(*d2ast.Map)
		if g.BaseAST != nil {
			g2.BaseAST = findFieldAST(g.BaseAST, f)
		}
		c.compileBoard(g2, m)
		if c.stopped() {
			return
		}
		if f.Primary() != nil {
			c.compileLabel(&g2.Root.Attributes, f)
		}
		g2.Name = f.Name.ScalarString()
		switch fieldName {
		case "layers":
			g.Layers = append(g.Layers, g2)
		case "scenarios":
			g.Scenarios = append(g.Scenarios, g2)
		case "steps":
			g.Steps = append(g.Steps, g2)
			g2.TweenDurationMS = m.TweenDurationMS
			for _, sample := range m.TweenFrames {
				if c.stopped() {
					return
				}
				frame := d2graph.NewGraph()
				frame.Parent, frame.Name = g2, g2.Name
				frame.AST, frame.BaseAST = g2.AST, g2.BaseAST
				c.compileBoard(frame, sample)
				if f.Primary() != nil {
					c.compileLabel(&frame.Root.Attributes, f)
				}
				g2.TweenFrames = append(g2.TweenFrames, frame)
			}
		}
	}
}

func findFieldAST(ast *d2ast.Map, f *d2ir.Field) *d2ast.Map {
	path := []string{}
	curr := f
	for {
		path = append([]string{curr.Name.ScalarString()}, path...)
		boardKind := d2ir.NodeBoardKind(curr)
		if boardKind == "" {
			break
		}
		curr = d2ir.ParentField(curr)
	}

	return _findFieldAST(ast, path)
}

func _findFieldAST(ast *d2ast.Map, path []string) *d2ast.Map {
	if len(path) == 0 {
		return ast
	}

	head := path[0]
	remainingPath := path[1:]

	for i := range ast.Nodes {
		if ast.Nodes[i].MapKey == nil || ast.Nodes[i].MapKey.Key == nil || len(ast.Nodes[i].MapKey.Key.Path) != 1 {
			continue
		}

		head2 := ast.Nodes[i].MapKey.Key.Path[0].Unbox().ScalarString()
		if head == head2 {
			if ast.Nodes[i].MapKey.Value.Map == nil {
				ast.Nodes[i].MapKey.Value.Map = &d2ast.Map{
					Range: d2ast.MakeRange(",1:0:0-1:0:0"),
				}
				if ast.Nodes[i].MapKey.Value.Import != nil {
					imp := &d2ast.Import{
						Range:  d2ast.MakeRange(",1:0:0-1:0:0"),
						Spread: true,
						Pre:    ast.Nodes[i].MapKey.Value.Import.Pre,
						Path:   ast.Nodes[i].MapKey.Value.Import.Path,
					}
					ast.Nodes[i].MapKey.Value.Map.Nodes = append(ast.Nodes[i].MapKey.Value.Map.Nodes, d2ast.MapNodeBox{
						Import: imp,
					})
				}
			}

			if result := _findFieldAST(ast.Nodes[i].MapKey.Value.Map, remainingPath); result != nil {
				return result
			}
		}
	}

	return nil
}

type pendingSequenceEdge struct {
	scope *d2graph.Object
	edge  *d2ir.Edge
}

type compiler struct {
	sequenceEdges       []pendingSequenceEdge
	ownedRoot           bool
	err                 *d2parser.ParseError
	activeClassMaps     map[*d2ir.Map]struct{}
	sequenceScopes      map[string][]d2ast.String
	sequenceClassValues map[sequenceClassProperty]string
	sequenceRefScopes   map[d2ir.Reference][]d2ast.String
	classMapsByRoot     map[*d2ir.Map]map[string]*d2ir.Map
	explicitLabels      map[*d2graph.Attributes]struct{}
	ctx                 context.Context
	fatalErr            error
}

func (c *compiler) stopped() bool {
	if c.fatalErr != nil {
		return true
	}
	if c.ctx == nil {
		c.ctx = context.Background()
	}
	if err := c.ctx.Err(); err != nil {
		c.fatalErr = err
		return true
	}
	return false
}

func (c *compiler) errorf(n d2ast.Node, f string, v ...interface{}) {
	err := d2parser.Errorf(n, f, v...).(d2ast.Error)
	if c.err.ErrorsLookup == nil {
		c.err.ErrorsLookup = make(map[d2ast.Error]struct{})
	}
	if _, ok := c.err.ErrorsLookup[err]; !ok {
		c.err.Errors = append(c.err.Errors, err)
		c.err.ErrorsLookup[err] = struct{}{}
	}
}

func (c *compiler) compileMap(obj *d2graph.Object, m *d2ir.Map) {
	// Classes can supply the shape and its options independently. Apply the
	// collected options in class order once the object's final shape is known.
	var shapeOptions []*d2ir.Field
	c.compileMapFields(obj, m, &shapeOptions)
	if obj.LabelFill != nil && obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup {
		c.errorf(obj.LabelFill.MapKey, "label.style.fill is only supported on sequence diagram edge-groups")
	}
	if obj.IsSequenceDiagramV2() || (obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && len(shapeOptions) > 0) {
		obj.Sequence = &d2graph.SequenceOptions{}
	}
	for _, shape := range shapeOptions {
		if c.stopped() {
			return
		}
		if obj.Sequence == nil || shape.Map() == nil {
			c.invalidShapeOptions(shape)
			continue
		}
		c.compileSequenceOptions(obj, shape.Map())
	}
	if obj.IsSequenceDiagramV2() {
		// A frame can reference a column or class member before its actor is
		// declared. Connect after all participant types and members are known.
		for _, pending := range c.sequenceEdges {
			c.compileEdge(pending.scope, pending.edge)
		}
		c.sequenceEdges = nil
	}
}

func (c *compiler) compileMapFields(obj *d2graph.Object, m *d2ir.Map, shapeOptions *[]*d2ir.Field) {
	if c.stopped() {
		return
	}
	class := m.GetField(d2ast.FlatUnquotedString("class"))
	if class != nil {
		var classNames []string
		if class.Primary() != nil {
			classNames = append(classNames, class.Primary().String())
		} else if class.Composite != nil {
			if arr, ok := class.Composite.(*d2ir.Array); ok {
				for _, class := range arr.Values {
					if c.stopped() {
						return
					}
					if scalar, ok := class.(*d2ir.Scalar); ok {
						classNames = append(classNames, scalar.Value.ScalarString())
					} else {
						c.errorf(class.LastPrimaryKey(), "invalid value in array")
					}
				}
			}
		}

		for _, className := range classNames {
			if c.stopped() {
				return
			}
			classMap := c.getClassMap(m, className)
			if classMap != nil {
				if c.beginClass(class, className, classMap) {
					if err := d2ir.ReserveVariableExpansionCopy(c.ctx, classMap); err != nil {
						c.fatalErr = err
						c.endClass(classMap)
						return
					}
					c.compileMapFields(obj, classMap, shapeOptions)
					c.endClass(classMap)
				}
			} else {
				if strings.Contains(className, ",") {
					split := strings.Split(className, ",")
					allFound := true
					for _, maybeClassName := range split {
						if c.stopped() {
							return
						}
						maybeClassName = strings.TrimSpace(maybeClassName)
						if c.getClassMap(m, maybeClassName) == nil {
							allFound = false
							break
						}
					}
					if allFound {
						c.errorf(class.LastRef().AST(), `class "%s" not found. Did you mean to use ";" to separate array items?`, className)
					}
				}
			}
		}
	}
	if shape := m.GetField(d2ast.FlatUnquotedString("shape")); shape != nil {
		if shape.Composite != nil {
			*shapeOptions = append(*shapeOptions, shape)
			if shape.Primary() != nil {
				c.compileShape(&obj.Attributes, shape)
			}
		} else {
			c.compileField(obj, shape)
		}
	}
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		if f.Name.ScalarString() == "shape" && f.Name.IsUnquoted() {
			continue
		}
		if _, ok := d2ast.BoardKeywords[f.Name.ScalarString()]; ok && f.Name.IsUnquoted() {
			continue
		}
		c.compileField(obj, f)
	}

	if !m.IsClass() {
		switch obj.Shape.Value {
		case d2target.ShapeClass:
			c.compileClass(obj)
		case d2target.ShapeSQLTable:
			c.compileSQLTable(obj)
		}
		if c.stopped() {
			return
		}

		for _, e := range m.Edges {
			if c.stopped() {
				return
			}
			if e.SequenceKey != nil {
				c.sequenceEdges = append(c.sequenceEdges, pendingSequenceEdge{obj, e})
			} else {
				c.compileEdge(obj, e)
			}
		}
	}
}

func (c *compiler) beginClass(class *d2ir.Field, className string, classMap *d2ir.Map) bool {
	if c.activeClassMaps == nil {
		c.activeClassMaps = make(map[*d2ir.Map]struct{})
	}
	if _, ok := c.activeClassMaps[classMap]; ok {
		c.errorf(class.LastRef().AST(), `class %q forms a reference cycle`, className)
		return false
	}
	c.activeClassMaps[classMap] = struct{}{}
	return true
}

func (c *compiler) endClass(classMap *d2ir.Map) {
	delete(c.activeClassMaps, classMap)
}

func (c *compiler) getClassMap(m *d2ir.Map, name string) *d2ir.Map {
	root := d2ir.RootMap(m)
	if c.classMapsByRoot == nil {
		c.classMapsByRoot = make(map[*d2ir.Map]map[string]*d2ir.Map)
	}
	classMaps, ok := c.classMapsByRoot[root]
	if !ok {
		classMaps = make(map[string]*d2ir.Map)
		classes := root.GetField(d2ast.FlatUnquotedString("classes"))
		if classes != nil && classes.Map() != nil {
			for _, class := range classes.Map().Fields {
				if c.stopped() {
					return nil
				}
				if class == nil || class.Name == nil {
					continue
				}
				className := class.Name.ScalarString()
				if _, reserved := d2ast.ReservedKeywords[strings.ToLower(className)]; reserved && !class.Name.IsUnquoted() {
					// GetClassMap queries with an unquoted name, so quoted
					// reserved words do not match it.
					continue
				}
				key := foldClassName(className)
				if _, exists := classMaps[key]; exists {
					continue
				}
				// Retain nil values: like GetField, the first matching
				// declaration wins even when it is not a map.
				classMaps[key] = class.Map()
			}
		}
		if c.stopped() {
			return nil
		}
		c.classMapsByRoot[root] = classMaps
	}
	return classMaps[foldClassName(name)]
}

// foldClassName produces the same Unicode simple-fold equivalence classes as
// strings.EqualFold, which is what d2ir.GetClassMap historically used.
func foldClassName(s string) string {
	ascii := true
	lower := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
		if s[i] >= 'a' && s[i] <= 'z' {
			lower = true
		}
	}
	if ascii {
		if !lower {
			return s
		}
		folded := []byte(s)
		for i := range folded {
			if folded[i] >= 'a' && folded[i] <= 'z' {
				folded[i] -= 'a' - 'A'
			}
		}
		return string(folded)
	}

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		min := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < min {
				min = next
			}
		}
		b.WriteRune(min)
	}
	return b.String()
}

func (c *compiler) compileField(obj *d2graph.Object, f *d2ir.Field) {
	if c.stopped() {
		return
	}
	keyword := strings.ToLower(f.Name.ScalarString())
	_, isStyleReserved := d2ast.StyleKeywords[keyword]
	if isStyleReserved && f.Name.IsUnquoted() {
		c.errorf(f.LastRef().AST(), "%v must be style.%v", f.Name.ScalarString(), f.Name.ScalarString())
		return
	}
	_, isReserved := d2ast.SimpleReservedKeywords[keyword]
	isReserved = isReserved && f.Name.IsUnquoted()
	if f.Name.ScalarString() == "classes" && f.Name.IsUnquoted() {
		if f.Map() != nil {
			if len(f.Map().Edges) > 0 {
				c.errorf(f.Map().Edges[0].LastRef().AST(), "classes cannot contain an edge")
			}
			for _, classesField := range f.Map().Fields {
				if c.stopped() {
					return
				}
				if classesField.Map() == nil {
					continue
				}
				for _, cf := range classesField.Map().Fields {
					if c.stopped() {
						return
					}
					if _, ok := d2ast.ReservedKeywords[cf.Name.ScalarString()]; !(ok && f.Name.IsUnquoted()) {
						c.errorf(cf.LastRef().AST(), "%s is an invalid class field, must be reserved keyword", cf.Name.ScalarString())
					}
					if cf.Name.ScalarString() == "class" && cf.Name.IsUnquoted() {
						c.errorf(cf.LastRef().AST(), `"class" cannot appear within "classes"`)
					}
				}
			}
		}
		return
	} else if f.Name.ScalarString() == "vars" && f.Name.IsUnquoted() {
		return
	} else if (f.Name.ScalarString() == "source-arrowhead" || f.Name.ScalarString() == "target-arrowhead") && f.Name.IsUnquoted() {
		c.errorf(f.LastRef().AST(), `%#v can only be used on connections`, f.Name.ScalarString())
		return

	} else if isReserved && keyword == "elk-layer-constraint" {
		if obj.Parent == nil {
			c.errorf(f.LastRef().AST(), "elk-layer-constraint can only be set on shapes")
			return
		}
		if f.Primary() == nil || f.Composite != nil {
			c.errorf(f.LastRef().AST(), "elk-layer-constraint expects first, last or none")
			return
		}
		value := f.Primary().Value.ScalarString()
		switch v := strings.ToUpper(value); v {
		case "FIRST", "LAST", "NONE":
			obj.ELKLayerConstraint = v
		default:
			c.errorf(f.Primary().Value, "elk-layer-constraint expects first, last or none, got %q", value)
		}
		return
	} else if isReserved {
		c.compileReserved(&obj.Attributes, f, obj)
		return
	} else if f.Name.ScalarString() == "style" && f.Name.IsUnquoted() {
		if f.Map() == nil || len(f.Map().Fields) == 0 {
			c.errorf(f.LastRef().AST(), `"style" expected to be set to a map of key-values, or contain an additional keyword like "style.opacity: 0.4"`)
			return
		}
		c.compileStyle(&obj.Attributes.Style, f.Map())
		return
	}

	if obj.Parent != nil {
		if strings.EqualFold(obj.Parent.Shape.Value, d2target.ShapeSQLTable) {
			c.errorf(f.LastRef().AST(), "sql_table columns cannot have children")
			return
		}
		if strings.EqualFold(obj.Parent.Shape.Value, d2target.ShapeClass) {
			c.errorf(f.LastRef().AST(), "class fields cannot have children")
			return
		}
	}

	parent := obj
	obj = obj.EnsureChild(([]d2ast.String{f.Name}))
	if f.Primary() != nil {
		c.compileLabel(&obj.Attributes, f)
	}
	if f.Map() != nil {
		c.compileMap(obj, f.Map())
		if c.stopped() {
			return
		}
	}

	if obj.Label.MapKey == nil {
		obj.Label.MapKey = f.LastPrimaryKey()
	}
	if obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
		obj.SequenceOrder, obj.SequenceDeclarationIndex = d2ir.DeclarationOrder(f)
	}
	for _, fr := range f.References {
		if c.stopped() {
			return
		}
		if fr.Primary() {
			if fr.Context_.Key.Value.Map != nil {
				obj.Map = fr.Context_.Key.Value.Map
			}
		}
		r := d2graph.Reference{
			Key:          fr.KeyPath,
			KeyPathIndex: fr.KeyPathIndex(),

			MapKey:          fr.Context_.Key,
			MapKeyEdgeIndex: fr.Context_.EdgeIndex(),
			Scope:           fr.Context_.Scope,
			ScopeAST:        fr.Context_.ScopeAST,
			ScopeObj:        parent,
			IsVar:           d2ir.IsVar(fr.Context_.ScopeMap),
		}
		if scopeObjIDA, ok := c.sequenceScope(fr); ok {
			r.ScopeObj = obj.Graph.Root.EnsureChild(scopeObjIDA)
		}
		obj.References = append(obj.References, r)
	}
}

func (c *compiler) compileLabel(attrs *d2graph.Attributes, f d2ir.Node) {
	scalar := f.Primary().Value
	switch scalar := scalar.(type) {
	case *d2ast.BlockString:
		if strings.TrimSpace(scalar.ScalarString()) == "" {
			c.errorf(f.LastPrimaryKey(), "block string cannot be empty")
		}
		attrs.Language = scalar.Tag
		fullTag, ok := ShortToFullLanguageAliases[scalar.Tag]
		if ok {
			attrs.Language = fullTag
		}
		switch attrs.Language {
		case "markdown":
			rendered, err := textmeasure.RenderMarkdown(scalar.ScalarString())
			if err != nil {
				c.errorf(f.LastPrimaryKey(), "malformed Markdown")
			}
			rendered = "<div>" + rendered + "</div>"
			var xmlParsed interface{}
			err = xml.Unmarshal([]byte(rendered), &xmlParsed)
			if err != nil {
				switch xmlErr := err.(type) {
				case *xml.SyntaxError:
					c.errorf(f.LastPrimaryKey(), "malformed Markdown: %s", xmlErr.Msg)
				default:
					c.errorf(f.LastPrimaryKey(), "malformed Markdown: %s", err.Error())
				}
			}
		}
		attrs.Label.Value = scalar.ScalarString()
	default:
		attrs.Label.Value = scalar.ScalarString()
	}
	attrs.Label.MapKey = f.LastPrimaryKey()
	if c.explicitLabels == nil {
		c.explicitLabels = make(map[*d2graph.Attributes]struct{})
	}
	c.explicitLabels[attrs] = struct{}{}
}

func (c *compiler) hasExplicitLabel(attrs *d2graph.Attributes) bool {
	_, ok := c.explicitLabels[attrs]
	return ok
}

func (c *compiler) compilePosition(attrs *d2graph.Attributes, f *d2ir.Field, obj *d2graph.Object) {
	if c.stopped() {
		return
	}
	name := f.Name
	if f.Map() != nil {
		for _, f := range f.Map().Fields {
			if c.stopped() {
				return
			}
			if name.ScalarString() == "label" && f.Name.IsUnquoted() && f.Name.ScalarString() == "style" &&
				(obj.IsSequenceDiagramV2() || obj.OuterSequenceDiagram().IsSequenceDiagramV2()) {
				if attrs != &obj.Attributes {
					c.errorf(f.LastRef().AST(), "label.style.fill is only supported on sequence diagram edge-groups")
				} else {
					c.compileFrameLabelStyle(obj, f)
				}
				continue
			}
			if f.Name.ScalarString() == "near" && f.Name.IsUnquoted() {
				if f.Primary() == nil {
					c.errorf(f.LastPrimaryKey(), `invalid "near" field`)
				} else {
					scalar := f.Primary().Value
					switch scalar := scalar.(type) {
					case *d2ast.Null:
						switch name.ScalarString() {
						case "label":
							attrs.LabelPosition = nil
						case "icon":
							attrs.IconPosition = nil
						case "tooltip":
							attrs.TooltipPosition = nil
						}
					default:
						switch name.ScalarString() {
						case "label", "icon":
							if _, ok := d2ast.LabelPositions[scalar.ScalarString()]; !ok {
								c.errorf(f.LastPrimaryKey(), `invalid "near" field`)
							} else {
								switch name.ScalarString() {
								case "label":
									attrs.LabelPosition = &d2graph.Scalar{}
									attrs.LabelPosition.Value = scalar.ScalarString()
									attrs.LabelPosition.MapKey = f.LastPrimaryKey()
								case "icon":
									attrs.IconPosition = &d2graph.Scalar{}
									attrs.IconPosition.Value = scalar.ScalarString()
									attrs.IconPosition.MapKey = f.LastPrimaryKey()
								}
							}
						case "tooltip":
							if _, ok := d2ast.TooltipPositions[scalar.ScalarString()]; !ok {
								c.errorf(f.LastPrimaryKey(), `invalid "near" field`)
							} else {
								attrs.TooltipPosition = &d2graph.Scalar{}
								attrs.TooltipPosition.Value = scalar.ScalarString()
								attrs.TooltipPosition.MapKey = f.LastPrimaryKey()
							}
						}
					}
				}
			} else {
				if f.LastPrimaryKey() != nil {
					c.errorf(f.LastPrimaryKey(), `unexpected field %s`, f.Name.ScalarString())
				}
			}
		}
		if len(f.Map().Edges) > 0 {
			c.errorf(f.LastPrimaryKey(), "unexpected edges in map")
		}
	}
}

func (c *compiler) compileFrameLabelStyle(obj *d2graph.Object, style *d2ir.Field) {
	m := style.Map()
	if style.Primary() != nil || m == nil || len(m.Fields) != 1 || len(m.Edges) != 0 {
		c.errorf(style.LastRef().AST(), "label.style expects a fill color")
		return
	}
	fill := m.GetField(d2ast.FlatUnquotedString("fill"))
	if fill == nil || fill.Primary() == nil || fill.Composite != nil {
		c.errorf(style.LastRef().AST(), "label.style expects a fill color")
		return
	}
	if _, ok := fill.Primary().Value.(*d2ast.Null); ok {
		obj.LabelFill = nil
		return
	}
	var labelStyle d2graph.Style
	c.compileStyleField(&labelStyle, fill)
	obj.LabelFill = labelStyle.Fill
}

func (c *compiler) compileShape(attrs *d2graph.Attributes, f *d2ir.Field) {
	scalar := f.Primary().Value
	shapeVal := strings.ToLower(scalar.ScalarString())
	_, isArrowhead := d2target.Arrowheads[shapeVal]
	if !d2target.IsShape(shapeVal) && !isArrowhead {
		c.errorf(scalar, "unknown shape %q", scalar.ScalarString())
		return
	}
	attrs.Shape.Value = shapeVal
	if shapeVal == d2target.ShapeCode {
		// Explicit code shape is plaintext.
		attrs.Language = d2target.ShapeText
	}
	attrs.Shape.MapKey = f.LastPrimaryKey()
}

func (c *compiler) compileReserved(attrs *d2graph.Attributes, f *d2ir.Field, obj *d2graph.Object) {
	if f.Name.ScalarString() == "shape" && f.Composite != nil {
		sequenceShape := f.Primary() != nil && strings.EqualFold(f.Primary().String(), d2target.ShapeSequenceDiagramV2)
		if sequenceShape || obj.IsSequenceDiagramV2() || obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
			c.errorf(f.LastRef().AST(), "shape options can only be used on sequence-diagram objects")
			return
		}
		if f.Primary() == nil {
			c.invalidShapeOptions(f)
			return
		}
		// Ordinary connections and arrowheads have historically ignored shape's map.
	}
	if strings.EqualFold(f.Name.ScalarString(), "elk-layer-constraint") {
		c.errorf(f.LastRef().AST(), "elk-layer-constraint can only be set on shapes")
		return
	}
	if f.Primary() == nil {
		if f.Composite != nil {
			switch f.Name.ScalarString() {
			case "class":
				if arr, ok := f.Composite.(*d2ir.Array); ok {
					for _, class := range arr.Values {
						if c.stopped() {
							return
						}
						if scalar, ok := class.(*d2ir.Scalar); ok {
							attrs.Classes = append(attrs.Classes, scalar.Value.ScalarString())
						}
					}
				}
			case "constraint":
				if arr, ok := f.Composite.(*d2ir.Array); ok {
					for _, constraint := range arr.Values {
						if c.stopped() {
							return
						}
						if scalar, ok := constraint.(*d2ir.Scalar); ok {
							switch scalar.Value.(type) {
							case *d2ast.Null:
								attrs.Constraint = append(attrs.Constraint, "null")
							default:
								attrs.Constraint = append(attrs.Constraint, scalar.Value.ScalarString())
							}
						}
					}
				}
			case "label", "icon", "tooltip":
				c.compilePosition(attrs, f, obj)
			default:
				c.errorf(f.LastPrimaryKey(), "reserved field %v does not accept composite", f.Name.ScalarString())
			}
		} else {
			c.errorf(f.LastRef().AST(), `reserved field "%v" must have a value`, f.Name.ScalarString())
		}
		return
	}
	scalar := f.Primary().Value
	switch f.Name.ScalarString() {
	case "label":
		c.compileLabel(attrs, f)
		c.compilePosition(attrs, f, obj)
	case "shape":
		c.compileShape(attrs, f)
	case "icon":
		iconURL, err := url.Parse(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "bad icon url %#v: %s", scalar.ScalarString(), err)
			return
		}
		attrs.Icon = iconURL
		c.compilePosition(attrs, f, obj)
		if f.Map() != nil {
			for _, ff := range f.Map().Fields {
				if c.stopped() {
					return
				}
				if ff.Name.ScalarString() == "style" && ff.Name.IsUnquoted() {
					if ff.Map() == nil || len(ff.Map().Fields) == 0 {
						c.errorf(f.LastRef().AST(), `"style" expected to be set to a map of key-values, or contain an additional keyword like "style.opacity: 0.4"`)
						return
					}
					c.compileStyle(&attrs.IconStyle, ff.Map())
				}
			}
		}
	case "near":
		nearKey, err := d2parser.ParseKey(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "bad near key %#v: %s", scalar.ScalarString(), err)
			return
		}
		nearKey.Range = scalar.GetRange()
		attrs.NearKey = nearKey
	case "tooltip":
		attrs.Tooltip = &d2graph.Scalar{}
		attrs.Tooltip.Value = scalar.ScalarString()
		attrs.Tooltip.MapKey = f.LastPrimaryKey()

		rendered, err := textmeasure.RenderMarkdown(scalar.ScalarString())
		if err != nil {
			c.errorf(f.LastPrimaryKey(), "malformed Markdown")
		}
		rendered = "<div>" + rendered + "</div>"
		var xmlParsed interface{}
		err = xml.Unmarshal([]byte(rendered), &xmlParsed)
		if err != nil {
			switch xmlErr := err.(type) {
			case *xml.SyntaxError:
				c.errorf(f.LastPrimaryKey(), "malformed Markdown: %s", xmlErr.Msg)
			default:
				c.errorf(f.LastPrimaryKey(), "malformed Markdown: %s", err.Error())
			}
		}

		c.compilePosition(attrs, f, obj)
	case "width":
		_, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer width %#v: %s", scalar.ScalarString(), err)
			return
		}
		attrs.WidthAttr = &d2graph.Scalar{}
		attrs.WidthAttr.Value = scalar.ScalarString()
		attrs.WidthAttr.MapKey = f.LastPrimaryKey()
	case "height":
		_, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer height %#v: %s", scalar.ScalarString(), err)
			return
		}
		attrs.HeightAttr = &d2graph.Scalar{}
		attrs.HeightAttr.Value = scalar.ScalarString()
		attrs.HeightAttr.MapKey = f.LastPrimaryKey()
	case "top":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer top %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v < 0 {
			c.errorf(scalar, "top must be a non-negative integer: %#v", scalar.ScalarString())
			return
		}
		attrs.Top = &d2graph.Scalar{}
		attrs.Top.Value = scalar.ScalarString()
		attrs.Top.MapKey = f.LastPrimaryKey()
	case "left":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer left %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v < 0 {
			c.errorf(scalar, "left must be a non-negative integer: %#v", scalar.ScalarString())
			return
		}
		attrs.Left = &d2graph.Scalar{}
		attrs.Left.Value = scalar.ScalarString()
		attrs.Left.MapKey = f.LastPrimaryKey()
	case "link":
		if textmeasure.IsDangerousLink(scalar.ScalarString()) {
			c.errorf(scalar, "link uses an unsafe URL scheme")
			return
		}
		attrs.Link = &d2graph.Scalar{}
		attrs.Link.Value = scalar.ScalarString()
		attrs.Link.MapKey = f.LastPrimaryKey()
	case "direction":
		dirs := []string{"up", "down", "right", "left"}
		val := strings.ToLower(scalar.ScalarString())
		if !go2.Contains(dirs, val) {
			c.errorf(scalar, `direction must be one of %v, got %q`, strings.Join(dirs, ", "), scalar.ScalarString())
			return
		}
		attrs.Direction.Value = val
		attrs.Direction.MapKey = f.LastPrimaryKey()
	case "constraint":
		if _, ok := scalar.(d2ast.String); !ok {
			c.errorf(f.LastPrimaryKey(), "constraint value must be a string")
			return
		}
		attrs.Constraint = append(attrs.Constraint, scalar.ScalarString())
	case "grid-rows":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer grid-rows %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v <= 0 {
			c.errorf(scalar, "grid-rows must be a positive integer: %#v", scalar.ScalarString())
			return
		}
		if v > d2graph.MaxGridDimension {
			c.errorf(scalar, "grid-rows %d exceeds the maximum of %d", v, d2graph.MaxGridDimension)
			return
		}
		if attrs.GridRows == nil && attrs.GridColumns != nil {
			attrs.GridRowsFirst = go2.Pointer(false)
		}
		attrs.GridRows = &d2graph.Scalar{}
		attrs.GridRows.Value = scalar.ScalarString()
		attrs.GridRows.MapKey = f.LastPrimaryKey()
	case "grid-columns":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer grid-columns %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v <= 0 {
			c.errorf(scalar, "grid-columns must be a positive integer: %#v", scalar.ScalarString())
			return
		}
		if v > d2graph.MaxGridDimension {
			c.errorf(scalar, "grid-columns %d exceeds the maximum of %d", v, d2graph.MaxGridDimension)
			return
		}
		if attrs.GridColumns == nil && attrs.GridRows != nil {
			attrs.GridRowsFirst = go2.Pointer(true)
		}
		attrs.GridColumns = &d2graph.Scalar{}
		attrs.GridColumns.Value = scalar.ScalarString()
		attrs.GridColumns.MapKey = f.LastPrimaryKey()
	case "grid-gap":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer grid-gap %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v < 0 {
			c.errorf(scalar, "grid-gap must be a non-negative integer: %#v", scalar.ScalarString())
			return
		}
		attrs.GridGap = &d2graph.Scalar{}
		attrs.GridGap.Value = scalar.ScalarString()
		attrs.GridGap.MapKey = f.LastPrimaryKey()
	case "vertical-gap":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer vertical-gap %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v < 0 {
			c.errorf(scalar, "vertical-gap must be a non-negative integer: %#v", scalar.ScalarString())
			return
		}
		attrs.VerticalGap = &d2graph.Scalar{}
		attrs.VerticalGap.Value = scalar.ScalarString()
		attrs.VerticalGap.MapKey = f.LastPrimaryKey()
	case "horizontal-gap":
		v, err := strconv.Atoi(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "non-integer horizontal-gap %#v: %s", scalar.ScalarString(), err)
			return
		}
		if v < 0 {
			c.errorf(scalar, "horizontal-gap must be a non-negative integer: %#v", scalar.ScalarString())
			return
		}
		attrs.HorizontalGap = &d2graph.Scalar{}
		attrs.HorizontalGap.Value = scalar.ScalarString()
		attrs.HorizontalGap.MapKey = f.LastPrimaryKey()
	case "class":
		attrs.Classes = append(attrs.Classes, scalar.ScalarString())
	case "classes":
	}

	if attrs.Link != nil && attrs.Label.Value != "" {
		u, err := url.ParseRequestURI(attrs.Label.Value)
		if err == nil && u.Host != "" {
			c.errorf(scalar, "Label cannot be set to URL when link is also set (for security)")
		}
	}

	if attrs.Link != nil && attrs.Tooltip != nil {
		u, err := url.ParseRequestURI(attrs.Tooltip.Value)
		if err == nil && u.Host != "" {
			c.errorf(scalar, "Tooltip cannot be set to URL when link is also set (for security)")
		}
	}
}

func (c *compiler) compileStyle(styles *d2graph.Style, m *d2ir.Map) {
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		c.compileStyleField(styles, f)
	}
}

func (c *compiler) compileStyleField(styles *d2graph.Style, f *d2ir.Field) {
	if _, ok := d2ast.StyleKeywords[strings.ToLower(f.Name.ScalarString())]; !(ok && f.Name.IsUnquoted()) {
		c.errorf(f.LastRef().AST(), `invalid style keyword: "%s"`, f.Name.ScalarString())
		return
	}
	if f.Primary() == nil {
		return
	}
	compileStyleFieldInit(styles, f)
	scalar := f.Primary().Value
	err := styles.Apply(f.Name.ScalarString(), scalar.ScalarString())
	if err != nil {
		c.errorf(scalar, err.Error())
		return
	}
}

func compileStyleFieldInit(styles *d2graph.Style, f *d2ir.Field) {
	switch f.Name.ScalarString() {
	case "opacity":
		styles.Opacity = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "stroke":
		styles.Stroke = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "fill":
		styles.Fill = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "fill-pattern":
		styles.FillPattern = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "stroke-width":
		styles.StrokeWidth = &d2graph.Scalar{MapKey: f.LastPrimaryKey(), TweenOffset: f.Primary().TweenOffset}
	case "stroke-dash":
		styles.StrokeDash = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "border-radius":
		styles.BorderRadius = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "shadow":
		styles.Shadow = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "3d":
		styles.ThreeDee = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "multiple":
		styles.Multiple = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "font":
		styles.Font = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "font-size":
		styles.FontSize = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "font-color":
		styles.FontColor = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "animated":
		styles.Animated = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "bold":
		styles.Bold = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "italic":
		styles.Italic = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "underline":
		styles.Underline = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "filled":
		styles.Filled = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "double-border":
		styles.DoubleBorder = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	case "text-transform":
		styles.TextTransform = &d2graph.Scalar{MapKey: f.LastPrimaryKey()}
	}
}

func (c *compiler) compileEdge(obj *d2graph.Object, e *d2ir.Edge) {
	if c.stopped() {
		return
	}
	edge, err := obj.Connect(e.ID.SrcPath, e.ID.DstPath, e.ID.SrcArrow, e.ID.DstArrow, "")
	if err != nil {
		c.errorf(e.References[0].AST(), err.Error())
		return
	}

	if e.Primary() != nil {
		c.compileLabel(&edge.Attributes, e)
	}
	if e.Map() != nil {
		c.compileEdgeMap(edge, e.Map())
	}
	if edge.Link != nil && edge.Label.Value == "" && edge.Label.MapKey == nil {
		edge.Label.Value = edge.Link.Value
	}

	edge.Label.MapKey = e.LastPrimaryKey()
	if e.SequenceKey != nil {
		edge.SequenceKey = e.SequenceKey
		edge.SequenceGraphOrder = len(obj.Graph.Edges) - 1
	}
	if obj.IsSequenceDiagramV2() || obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
		edge.SequenceOrder, edge.SequenceDeclarationIndex = d2ir.DeclarationOrder(e)
	}
	for _, er := range e.References {
		if c.stopped() {
			return
		}
		r := d2graph.EdgeReference{
			IsVar:           er.Context_.ScopeMap != nil && d2ir.IsVar(er.Context_.ScopeMap),
			Edge:            er.Context_.Edge,
			MapKey:          er.Context_.Key,
			MapKeyEdgeIndex: er.Context_.EdgeIndex(),
			Scope:           er.Context_.Scope,
			ScopeAST:        er.Context_.ScopeAST,
			ScopeObj:        obj,
		}
		if scopeObjIDA, ok := c.sequenceScope(er); ok {
			r.ScopeObj = edge.Src.Graph.Root.EnsureChild(scopeObjIDA)
		}
		edge.References = append(edge.References, r)
	}
}

func (c *compiler) compileEdgeMap(edge *d2graph.Edge, m *d2ir.Map) {
	if c.stopped() {
		return
	}
	class := m.GetField(d2ast.FlatUnquotedString("class"))
	if class != nil {
		var classNames []string
		if class.Primary() != nil {
			classNames = append(classNames, class.Primary().String())
		} else if class.Composite != nil {
			if arr, ok := class.Composite.(*d2ir.Array); ok {
				for _, class := range arr.Values {
					if c.stopped() {
						return
					}
					if scalar, ok := class.(*d2ir.Scalar); ok {
						classNames = append(classNames, scalar.Value.ScalarString())
					} else {
						c.errorf(class.LastPrimaryKey(), "invalid value in array")
					}
				}
			}
		}

		for _, className := range classNames {
			if c.stopped() {
				return
			}
			classMap := c.getClassMap(m, className)
			if classMap != nil {
				if c.beginClass(class, className, classMap) {
					if err := d2ir.ReserveVariableExpansionCopy(c.ctx, classMap); err != nil {
						c.fatalErr = err
						c.endClass(classMap)
						return
					}
					c.compileEdgeMap(edge, classMap)
					c.endClass(classMap)
				}
			}
		}
	}
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		_, ok := d2ast.ReservedKeywords[f.Name.ScalarString()]
		if !(ok && f.Name.IsUnquoted()) {
			c.errorf(f.References[0].AST(), `edge map keys must be reserved keywords`)
			continue
		}
		c.compileEdgeField(edge, f)
	}
}

func (c *compiler) compileEdgeField(edge *d2graph.Edge, f *d2ir.Field) {
	keyword := strings.ToLower(f.Name.ScalarString())
	_, isStyleReserved := d2ast.StyleKeywords[keyword]
	isStyleReserved = isStyleReserved && f.Name.IsUnquoted()
	if isStyleReserved {
		c.errorf(f.LastRef().AST(), "%v must be style.%v", f.Name.ScalarString(), f.Name.ScalarString())
		return
	}
	_, isReserved := d2ast.SimpleReservedKeywords[keyword]
	if isReserved {
		c.compileReserved(&edge.Attributes, f, edge.Src)
		return
	} else if f.Name.ScalarString() == "style" {
		if f.Map() == nil {
			return
		}
		c.compileStyle(&edge.Attributes.Style, f.Map())
		return
	}

	if (f.Name.ScalarString() == "source-arrowhead" || f.Name.ScalarString() == "target-arrowhead") && f.Name.IsUnquoted() {
		c.compileArrowheads(edge, f)
	}
}

func (c *compiler) compileArrowheads(edge *d2graph.Edge, f *d2ir.Field) {
	if c.stopped() {
		return
	}
	var attrs *d2graph.Attributes
	if f.Name.ScalarString() == "source-arrowhead" {
		if edge.SrcArrowhead == nil {
			edge.SrcArrowhead = &d2graph.Attributes{}
		}
		attrs = edge.SrcArrowhead
	} else {
		if edge.DstArrowhead == nil {
			edge.DstArrowhead = &d2graph.Attributes{}
		}
		attrs = edge.DstArrowhead
	}

	if f.Primary() != nil {
		c.compileLabel(attrs, f)
	}

	if f.Map() != nil {
		for _, f2 := range f.Map().Fields {
			if c.stopped() {
				return
			}
			keyword := strings.ToLower(f2.Name.ScalarString())
			_, isReserved := d2ast.SimpleReservedKeywords[keyword]
			isReserved = isReserved && f2.Name.IsUnquoted()
			if isReserved {
				c.compileReserved(attrs, f2, edge.Src)
				continue
			} else if f2.Name.ScalarString() == "style" && f2.Name.IsUnquoted() {
				if f2.Map() == nil {
					continue
				}
				c.compileStyle(&attrs.Style, f2.Map())
				continue
			} else {
				c.errorf(f2.LastRef().AST(), `source-arrowhead/target-arrowhead map keys must be reserved keywords`)
				continue
			}
		}
	}
}

// TODO add more, e.g. C, bash
var ShortToFullLanguageAliases = map[string]string{
	"md":  "markdown",
	"tex": "latex",
	"js":  "javascript",
	"go":  "golang",
	"py":  "python",
	"rb":  "ruby",
	"ts":  "typescript",
}
var FullToShortLanguageAliases map[string]string

func (c *compiler) compileClass(obj *d2graph.Object) {
	if c.stopped() {
		return
	}
	obj.Class = &d2target.Class{}
	for _, f := range obj.ChildrenArray {
		if c.stopped() {
			return
		}
		if sequenceStructuredTimelineItem(obj, f) {
			continue
		}
		visibility := "public"
		name := f.IDVal
		// See https://www.uml-diagrams.org/visibility.html
		if name != "" {
			switch name[0] {
			case '+':
				name = name[1:]
			case '-':
				visibility = "private"
				name = name[1:]
			case '#':
				visibility = "protected"
				name = name[1:]
			}
		}

		// A field or method without an explicit label defaults it to its ID, which is not a type.
		if !strings.Contains(f.IDVal, "(") {
			typ := f.Label.Value
			if !c.hasExplicitLabel(&f.Attributes) && typ == f.IDVal {
				typ = ""
			}
			underline := f.Attributes.Style.Underline != nil && f.Attributes.Style.Underline.Value == "true"
			obj.Class.Fields = append(obj.Class.Fields, d2target.ClassField{
				Name:       name,
				Type:       typ,
				Visibility: visibility,
				Underline:  underline,
			})
		} else {
			returnType := f.Label.Value
			if !c.hasExplicitLabel(&f.Attributes) && returnType == f.IDVal {
				returnType = "void"
			}
			underline := f.Attributes.Style.Underline != nil && f.Attributes.Style.Underline.Value == "true"
			obj.Class.Methods = append(obj.Class.Methods, d2target.ClassMethod{
				Name:       name,
				Return:     returnType,
				Visibility: visibility,
				Underline:  underline,
			})
		}
	}

	c.removeStructuredMembers(obj)
}

func (c *compiler) compileSQLTable(obj *d2graph.Object) {
	if c.stopped() {
		return
	}
	obj.SQLTable = &d2target.SQLTable{}
	for _, col := range obj.ChildrenArray {
		if c.stopped() {
			return
		}
		if sequenceStructuredTimelineItem(obj, col) {
			continue
		}
		typ := col.Label.Value
		// A column without an explicit label defaults it to its ID, which is not a type.
		if !c.hasExplicitLabel(&col.Attributes) && typ == col.IDVal {
			typ = ""
		}
		d2Col := d2target.SQLColumn{
			Name:       d2target.Text{Label: col.IDVal},
			Type:       d2target.Text{Label: typ},
			Constraint: col.Constraint,
		}
		obj.SQLTable.Columns = append(obj.SQLTable.Columns, d2Col)
	}

	c.removeStructuredMembers(obj)
}

// Explicit shapes under structured v2 actors are timeline items. Unshaped
// children retain the normal class-member and SQL-column syntax.
func sequenceStructuredTimelineItem(actor, child *d2graph.Object) bool {
	return actor.IsSequenceDiagramActor() && child.Shape.Value != ""
}

func (c *compiler) removeStructuredMembers(obj *d2graph.Object) {
	members := make(map[*d2graph.Object]bool)
	var timeline []*d2graph.Object
	for _, child := range obj.ChildrenArray {
		if c.stopped() {
			return
		}
		if sequenceStructuredTimelineItem(obj, child) {
			timeline = append(timeline, child)
		} else {
			members[child] = true
			delete(obj.Children, strings.ToLower(child.ID))
		}
	}
	obj.Graph.Objects = slices.DeleteFunc(obj.Graph.Objects, func(child *d2graph.Object) bool {
		return members[child]
	})
	obj.ChildrenArray = timeline
	if len(timeline) == 0 {
		obj.Children = nil
	}
}

func (c *compiler) validateKeys(obj *d2graph.Object, m *d2ir.Map) {
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		if _, ok := d2ast.BoardKeywords[f.Name.ScalarString()]; ok && f.Name.IsUnquoted() {
			continue
		}
		c.validateKey(obj, f)
	}
}

func (c *compiler) validateKey(obj *d2graph.Object, f *d2ir.Field) {
	keyword := strings.ToLower(f.Name.ScalarString())
	_, isReserved := d2ast.ReservedKeywords[keyword]
	isReserved = isReserved && f.Name.IsUnquoted()
	if isReserved {
		switch obj.Shape.Value {
		case d2target.ShapeCircle, d2target.ShapeSquare:
			checkEqual := (keyword == "width" && obj.HeightAttr != nil) || (keyword == "height" && obj.WidthAttr != nil)
			if checkEqual && obj.WidthAttr.Value != obj.HeightAttr.Value {
				c.errorf(f.LastPrimaryKey(), "width and height must be equal for %s shapes", obj.Shape.Value)
			}
		}

		switch f.Name.ScalarString() {
		case "style":
			if obj.Style.ThreeDee != nil {
				if !strings.EqualFold(obj.Shape.Value, d2target.ShapeSquare) && !strings.EqualFold(obj.Shape.Value, d2target.ShapeRectangle) && !strings.EqualFold(obj.Shape.Value, d2target.ShapeHexagon) {
					c.errorf(obj.Style.ThreeDee.MapKey, `key "3d" can only be applied to squares, rectangles, and hexagons`)
				}
			}
			if obj.Style.DoubleBorder != nil {
				if obj.Shape.Value != "" && !strings.EqualFold(obj.Shape.Value, d2target.ShapeSquare) && !strings.EqualFold(obj.Shape.Value, d2target.ShapeRectangle) && !strings.EqualFold(obj.Shape.Value, d2target.ShapeCircle) && !strings.EqualFold(obj.Shape.Value, d2target.ShapeOval) {
					c.errorf(obj.Style.DoubleBorder.MapKey, `key "double-border" can only be applied to squares, rectangles, circles, ovals`)
				}
			}
		case "shape":
			if strings.EqualFold(obj.Shape.Value, d2target.ShapeImage) && obj.Icon == nil {
				c.errorf(f.LastPrimaryKey(), `image shape must include an "icon" field`)
			}

			in := d2target.IsShape(obj.Shape.Value)
			_, arrowheadIn := d2target.Arrowheads[obj.Shape.Value]
			if !in && arrowheadIn {
				c.errorf(f.LastPrimaryKey(), fmt.Sprintf(`invalid shape, can only set "%s" for arrowheads`, obj.Shape.Value))
			}
		case "constraint":
			if !strings.EqualFold(obj.Shape.Value, d2target.ShapeSQLTable) {
				c.errorf(f.LastPrimaryKey(), `"constraint" keyword can only be used in "sql_table" shapes`)
			}
		}
		return
	}

	if strings.EqualFold(obj.Shape.Value, d2target.ShapeImage) && obj.OuterSequenceDiagram() == nil {
		c.errorf(f.LastRef().AST(), "image shapes cannot have children.")
		return
	}

	obj, ok := obj.HasChild([]string{f.Name.ScalarString()})
	if ok && f.Map() != nil {
		c.validateKeys(obj, f.Map())
	}
}

func (c *compiler) validateLabels(g *d2graph.Graph) {
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if strings.EqualFold(obj.Shape.Value, d2target.ShapeText) {
			if obj.Attributes.Language != "" {
				// blockstrings have already been validated
				continue
			}
			if strings.TrimSpace(obj.Label.Value) == "" {
				c.errorf(obj.Label.MapKey, "shape text must have a non-empty label")
			}
		} else if strings.EqualFold(obj.Shape.Value, d2target.ShapeSQLTable) {
			if strings.Contains(obj.Label.Value, "\n") {
				c.errorf(obj.Label.MapKey, "shape sql_table cannot have newlines in label")
			}
		}
	}
}

func (c *compiler) validateNear(g *d2graph.Graph) {
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if obj.NearKey != nil {
			nearObj, isKey := g.Root.HasChild(d2graph.Key(obj.NearKey))
			_, isConst := d2ast.NearConstants[d2graph.Key(obj.NearKey)[0]]
			if isKey {
				// Doesn't make sense to set near to an ancestor or descendant
				nearIsAncestor := false
				for curr := obj; curr != nil; curr = curr.Parent {
					if curr == nearObj {
						nearIsAncestor = true
						break
					}
				}
				if nearIsAncestor {
					c.errorf(obj.NearKey, "near keys cannot be set to an ancestor")
					continue
				}
				nearIsDescendant := false
				for curr := nearObj; curr != nil; curr = curr.Parent {
					if curr == obj {
						nearIsDescendant = true
						break
					}
				}
				if nearIsDescendant {
					c.errorf(obj.NearKey, "near keys cannot be set to an descendant")
					continue
				}
				if nearObj.OuterSequenceDiagram() != nil {
					c.errorf(obj.NearKey, "near keys cannot be set to an object within sequence diagrams")
					continue
				}
				if nearObj.NearKey != nil {
					_, nearObjNearIsConst := d2ast.NearConstants[d2graph.Key(nearObj.NearKey)[0]]
					if nearObjNearIsConst {
						c.errorf(obj.NearKey, "near keys cannot be set to an object with a constant near key")
						continue
					}
				}
				if nearObj.ClosestGridCell() != nil {
					c.errorf(obj.NearKey, "near keys cannot be set to descendants of special objects, like grid cells")
					continue
				}
				if nearObj.OuterSequenceDiagram() != nil {
					c.errorf(obj.NearKey, "near keys cannot be set to descendants of special objects, like sequence diagram actors")
					continue
				}
			} else if isConst {
				if obj.Parent != g.Root {
					c.errorf(obj.NearKey, "constant near keys can only be set on root level shapes")
					continue
				}
			} else {
				c.errorf(obj.NearKey, "near key %#v must be the absolute path to a shape or one of the following constants: %s", d2format.Format(obj.NearKey), strings.Join(d2ast.NearConstantsArray, ", "))
				continue
			}
		}
	}

	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		if edge.Src.IsConstantNear() && edge.Dst.IsDescendantOf(edge.Src) {
			c.errorf(edge.GetAstEdge(), "edge from constant near %#v cannot enter itself", edge.Src.AbsID())
			continue
		}
		if edge.Dst.IsConstantNear() && edge.Src.IsDescendantOf(edge.Dst) {
			c.errorf(edge.GetAstEdge(), "edge from constant near %#v cannot enter itself", edge.Dst.AbsID())
			continue
		}
	}

}

func (c *compiler) validatePositionsCompatibility(g *d2graph.Graph) {
	for _, o := range g.Objects {
		if c.stopped() {
			return
		}
		for _, pos := range []*d2graph.Scalar{o.Top, o.Left} {
			if c.stopped() {
				return
			}
			if pos != nil {
				if o.Parent != nil {
					if strings.EqualFold(o.Parent.Shape.Value, d2target.ShapeHierarchy) {
						c.errorf(pos.MapKey, `position keywords cannot be used with shape "hierarchy"`)
					}
					if o.OuterSequenceDiagram() != nil {
						c.errorf(pos.MapKey, `position keywords cannot be used inside shape "sequence_diagram"`)
					}
					if o.Parent.GridColumns != nil || o.Parent.GridRows != nil {
						c.errorf(pos.MapKey, `position keywords cannot be used with grids`)
					}
				}
			}
		}
	}
}

func (c *compiler) validateEdges(g *d2graph.Graph) {
	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		// edges from a grid to something outside is ok
		//   grid -> outside : ok
		//   grid -> grid.cell : not ok
		//   grid -> grid.cell.inner : not ok
		// A loop stays on the object's boundary. Only connections to strict
		// descendants enter a grid or cell.
		if edge.Src == edge.Dst && !edge.Src.IsSequenceDiagram() {
			continue
		}
		if edge.Src.IsGridDiagram() && edge.Dst.IsDescendantOf(edge.Src) {
			c.errorf(edge.GetAstEdge(), "edge from grid diagram %#v cannot enter itself", edge.Src.AbsID())
			continue
		}
		if edge.Dst.IsGridDiagram() && edge.Src.IsDescendantOf(edge.Dst) {
			c.errorf(edge.GetAstEdge(), "edge from grid diagram %#v cannot enter itself", edge.Dst.AbsID())
			continue
		}
		if edge.Src.Parent.IsGridDiagram() && edge.Dst.IsDescendantOf(edge.Src) {
			c.errorf(edge.GetAstEdge(), "edge from grid cell %#v cannot enter itself", edge.Src.AbsID())
			continue
		}
		if edge.Dst.Parent.IsGridDiagram() && edge.Src.IsDescendantOf(edge.Dst) {
			c.errorf(edge.GetAstEdge(), "edge from grid cell %#v cannot enter itself", edge.Dst.AbsID())
			continue
		}
		if edge.Src.IsSequenceDiagram() && edge.Dst.IsDescendantOf(edge.Src) {
			c.errorf(edge.GetAstEdge(), "edge from sequence diagram %#v cannot enter itself", edge.Src.AbsID())
			continue
		}
		if edge.Dst.IsSequenceDiagram() && edge.Src.IsDescendantOf(edge.Dst) {
			c.errorf(edge.GetAstEdge(), "edge from sequence diagram %#v cannot enter itself", edge.Dst.AbsID())
			continue
		}
	}
}

func (c *compiler) validateBoardLinks(g *d2graph.Graph) {
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if obj.Link == nil {
			continue
		}

		linkKey, err := d2parser.ParseKey(obj.Link.Value)
		if err != nil {
			continue
		}

		u, err := url.Parse(html.UnescapeString(obj.Link.Value))
		isRemote := err == nil && (u.Scheme != "" || strings.HasPrefix(u.Path, "/"))
		if isRemote {
			continue
		}

		if linkKey.Path[0].Unbox().ScalarString() != "root" {
			obj.Link = nil
			continue
		}

		if !hasBoard(g.RootBoard(), linkKey.IDA()) {
			obj.Link = nil
			continue
		}

		if slices.Equal(linkKey.StringIDA(), obj.Graph.IDA()) {
			obj.Link = nil
			continue
		}
	}
	for _, group := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps, g.TweenFrames} {
		for _, b := range group {
			if c.stopped() {
				return
			}
			c.validateBoardLinks(b)
		}
	}
}

func hasBoard(root *d2graph.Graph, ida []d2ast.String) bool {
	if len(ida) == 0 {
		return true
	}
	if ida[0].ScalarString() == "root" && ida[0].IsUnquoted() {
		return hasBoard(root, ida[1:])
	}
	id := ida[0]
	if len(ida) == 1 {
		return root.Name == id.ScalarString()
	}
	nextID := ida[1]
	switch id.ScalarString() {
	case "layers":
		for _, b := range root.Layers {
			if b.Name == nextID.ScalarString() {
				return hasBoard(b, ida[2:])
			}
		}
	case "scenarios":
		for _, b := range root.Scenarios {
			if b.Name == nextID.ScalarString() {
				return hasBoard(b, ida[2:])
			}
		}
	case "steps":
		for _, b := range root.Steps {
			if b.Name == nextID.ScalarString() {
				return hasBoard(b, ida[2:])
			}
		}
	}
	return false
}

func init() {
	FullToShortLanguageAliases = make(map[string]string, len(ShortToFullLanguageAliases))
	for k, v := range ShortToFullLanguageAliases {
		FullToShortLanguageAliases[v] = k
	}
}

func compileConfig(ir *d2ir.Map) (*d2target.Config, error) {
	f := ir.GetField(d2ast.FlatUnquotedString("vars"), d2ast.FlatUnquotedString("d2-config"))
	if f == nil || f.Map() == nil {
		return nil, nil
	}

	configMap := f.Map()

	config := &d2target.Config{}

	f = configMap.GetField(d2ast.FlatUnquotedString("animate-duration"))
	if f != nil {
		val, _ := d2ir.ParseAnimateInterval(f.Primary().Value.ScalarString())
		config.AnimateDuration = &val
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("animate-interval"))
	if f != nil {
		val, _ := d2ir.ParseAnimateInterval(f.Primary().Value.ScalarString())
		config.AnimateInterval = &val
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("sketch"))
	if f != nil {
		val, _ := strconv.ParseBool(f.Primary().Value.ScalarString())
		config.Sketch = &val
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("scale"))
	if f != nil {
		val, _ := strconv.ParseFloat(f.Primary().Value.ScalarString(), 64)
		if val != -1 {
			config.Scale = &val
		}
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("force-appendix"))
	if f != nil {
		val, _ := strconv.ParseBool(f.Primary().Value.ScalarString())
		config.ForceAppendix = &val
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("isometric"))
	if f != nil {
		val, _ := strconv.ParseBool(f.Primary().Value.ScalarString())
		config.Isometric = &val
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("theme-id"))
	if f != nil {
		val, _ := strconv.Atoi(f.Primary().Value.ScalarString())
		config.ThemeID = go2.Pointer(int64(val))
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("dark-theme-id"))
	if f != nil {
		val, _ := strconv.Atoi(f.Primary().Value.ScalarString())
		config.DarkThemeID = go2.Pointer(int64(val))
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("pad"))
	if f != nil {
		val, _ := strconv.Atoi(f.Primary().Value.ScalarString())
		config.Pad = go2.Pointer(int64(val))
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("layout-engine"))
	if f != nil {
		config.LayoutEngine = go2.Pointer(f.Primary().Value.ScalarString())
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("center"))
	if f != nil {
		val, _ := strconv.ParseBool(f.Primary().Value.ScalarString())
		config.Center = &val
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("theme-overrides"))
	if f != nil {
		overrides, err := compileThemeOverrides(f.Map())
		if err != nil {
			return nil, err
		}
		config.ThemeOverrides = overrides
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("dark-theme-overrides"))
	if f != nil {
		overrides, err := compileThemeOverrides(f.Map())
		if err != nil {
			return nil, err
		}
		config.DarkThemeOverrides = overrides
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("data"))
	if f != nil && f.Map() != nil {
		config.Data = make(map[string]interface{})
		for _, f := range f.Map().Fields {
			if f.Primary() != nil {
				config.Data[f.Name.ScalarString()] = f.Primary().Value.ScalarString()
			} else if f.Composite != nil {
				var arr []interface{}
				switch c := f.Composite.(type) {
				case *d2ir.Array:
					for _, f := range c.Values {
						switch c := f.(type) {
						case *d2ir.Scalar:
							arr = append(arr, c.String())
						}
					}
				}
				config.Data[f.Name.ScalarString()] = arr
			}
		}
	}

	return config, nil
}

func compileThemeOverrides(m *d2ir.Map) (*d2target.ThemeOverrides, error) {
	if m == nil {
		return nil, nil
	}
	themeOverrides := d2target.ThemeOverrides{}

	err := &d2parser.ParseError{}
FOR:
	for _, f := range m.Fields {
		switch strings.ToUpper(f.Name.ScalarString()) {
		case "N1":
			themeOverrides.N1 = go2.Pointer(f.Primary().Value.ScalarString())
		case "N2":
			themeOverrides.N2 = go2.Pointer(f.Primary().Value.ScalarString())
		case "N3":
			themeOverrides.N3 = go2.Pointer(f.Primary().Value.ScalarString())
		case "N4":
			themeOverrides.N4 = go2.Pointer(f.Primary().Value.ScalarString())
		case "N5":
			themeOverrides.N5 = go2.Pointer(f.Primary().Value.ScalarString())
		case "N6":
			themeOverrides.N6 = go2.Pointer(f.Primary().Value.ScalarString())
		case "N7":
			themeOverrides.N7 = go2.Pointer(f.Primary().Value.ScalarString())
		case "B1":
			themeOverrides.B1 = go2.Pointer(f.Primary().Value.ScalarString())
		case "B2":
			themeOverrides.B2 = go2.Pointer(f.Primary().Value.ScalarString())
		case "B3":
			themeOverrides.B3 = go2.Pointer(f.Primary().Value.ScalarString())
		case "B4":
			themeOverrides.B4 = go2.Pointer(f.Primary().Value.ScalarString())
		case "B5":
			themeOverrides.B5 = go2.Pointer(f.Primary().Value.ScalarString())
		case "B6":
			themeOverrides.B6 = go2.Pointer(f.Primary().Value.ScalarString())
		case "AA2":
			themeOverrides.AA2 = go2.Pointer(f.Primary().Value.ScalarString())
		case "AA4":
			themeOverrides.AA4 = go2.Pointer(f.Primary().Value.ScalarString())
		case "AA5":
			themeOverrides.AA5 = go2.Pointer(f.Primary().Value.ScalarString())
		case "AB4":
			themeOverrides.AB4 = go2.Pointer(f.Primary().Value.ScalarString())
		case "AB5":
			themeOverrides.AB5 = go2.Pointer(f.Primary().Value.ScalarString())
		default:
			err.Errors = append(err.Errors, d2parser.Errorf(f.LastPrimaryKey(), fmt.Sprintf(`"%s" is not a valid theme code`, f.Name.ScalarString())).(d2ast.Error))
			continue FOR
		}
		if !go2.Contains(color.NamedColors, strings.ToLower(f.Primary().Value.ScalarString())) && !color.ColorHexRegex.MatchString(f.Primary().Value.ScalarString()) {
			err.Errors = append(err.Errors, d2parser.Errorf(f.LastPrimaryKey(), fmt.Sprintf(`expected "%s" to be a valid named color ("orange") or a hex code ("#f0ff3a")`, f.Name.ScalarString())).(d2ast.Error))
		}
	}

	if !err.Empty() {
		return nil, err
	}

	if themeOverrides != (d2target.ThemeOverrides{}) {
		return &themeOverrides, nil
	}
	return nil, nil
}

func (c *compiler) setDefaultShapes(g *d2graph.Graph) {
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if obj.Shape.Value == "" {
			if obj.IsSequenceDiagramSpan() {
				continue
			} else if obj.OuterSequenceDiagram() != nil {
				obj.Shape.Value = d2target.ShapeRectangle
			} else if obj.Language == "latex" {
				obj.Shape.Value = d2target.ShapeText
			} else if obj.Language == "markdown" {
				obj.Shape.Value = d2target.ShapeText
			} else if obj.Language != "" {
				obj.Shape.Value = d2target.ShapeCode
			} else {
				obj.Shape.Value = d2target.ShapeRectangle
			}
		}
	}
}
