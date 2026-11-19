package d2compiler

import (
	"context"
	"encoding/xml"
	"fmt"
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
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/htmlentity"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/textmeasure"
)

type warningHandlerKey struct{}

// WithWarningHandler attaches a destination for non-fatal source diagnostics.
// Compilations without a handler remain silent.
func WithWarningHandler(ctx context.Context, handler func(d2ast.Error)) context.Context {
	return context.WithValue(ctx, warningHandlerKey{}, handler)
}

type CompileOptions struct {
	// Context stops parsing and compilation when canceled. A nil Context is treated as
	// context.Background().
	Context  context.Context
	UTF16Pos bool
	// CheckSourceWarnings checks directly authored declarations for likely mistakes.
	// Diagnostics go to the handler installed by WithWarningHandler.
	CheckSourceWarnings bool
	// WarnUnmatchedGlob and WarnOverwrittenStyle enable additional source checks.
	WarnUnmatchedGlob    bool
	WarnOverwrittenStyle bool
	// WarningLayout is an explicit caller override of the in-source layout engine.
	WarningLayout string
	// AnimateDuration overrides the root animate-duration, in milliseconds.
	AnimateDuration *int64
	// AnimateTweens controls sampling of step and scenario transitions. Nil follows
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
		UTF16Pos:              opts.UTF16Pos,
		FixedPositionEncoding: opts.CheckSourceWarnings,
	})
	if err != nil {
		return nil, nil, err
	}

	c := newCompiler(opts.Context)
	c.ownedRoot = true
	irOpts := &d2ir.CompileOptions{
		Context:               opts.Context,
		UTF16Pos:              opts.UTF16Pos,
		FixedPositionEncoding: opts.CheckSourceWarnings,
		AnimateTweens:         opts.AnimateTweens,
		AnimateDuration:       opts.AnimateDuration,
		MaxVariableExpansion:  opts.MaxVariableExpansion,
		MaxGlobExpansion:      opts.MaxGlobExpansion,
		MaxEdgeExpansion:      opts.MaxEdgeExpansion,
		MaxEdgeExpansionWork:  opts.MaxEdgeExpansionWork,
		FS:                    opts.FS,
	}
	if c.warn != nil {
		irOpts.ReportDeprecation = c.warnAt
	}
	if opts.CheckSourceWarnings && c.warn != nil {
		c.authored = make(map[*d2ast.Key]*d2ir.Map)
		c.warningBoards = make(map[*d2graph.Graph]*d2ir.Map)
		irOpts.ReportGlobWarning = c.warnAt
		irOpts.WarnUnmatchedGlob = opts.WarnUnmatchedGlob
	}
	ir, _, err := d2ir.Compile(ast, irOpts)
	if err != nil {
		return nil, nil, err
	}

	if c.authored != nil {
		c.indexWarningKeys(ast, ir)
		if opts.WarnOverwrittenStyle {
			c.warnOverwrittenStyles(ast)
		}
		c.warningLayout = opts.WarningLayout
		if c.warningLayout == "" {
			layout := ir.GetField(d2ast.FlatUnquotedString("vars"), d2ast.FlatUnquotedString("d2-config"), d2ast.FlatUnquotedString("layout-engine"))
			if layout != nil && layout.Primary() != nil {
				c.warningLayout = layout.Primary().Value.ScalarString()
			}
		}
	}
	g, err := c.compileIR(ast, ir)
	if err != nil {
		if err == c.err && c.ctx.Err() == nil {
			c.emitWarnings(c.err.Errors)
		}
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
	c.emitWarnings(nil)
	return g, config, nil
}

func compileIR(ast *d2ast.Map, m *d2ir.Map) (*d2graph.Graph, error) {
	return compileIRContext(context.Background(), ast, m)
}

func compileIRContext(ctx context.Context, ast *d2ast.Map, m *d2ir.Map) (*d2graph.Graph, error) {
	c := newCompiler(ctx)
	g, err := c.compileIR(ast, m)
	if err == nil {
		c.emitWarnings(nil)
	}
	return g, err
}

func newCompiler(ctx context.Context) *compiler {
	if ctx == nil {
		ctx = context.Background()
	}
	warn, _ := ctx.Value(warningHandlerKey{}).(func(d2ast.Error))
	return &compiler{err: &d2parser.ParseError{}, ctx: ctx, warn: warn}
}

func (c *compiler) compileIR(ast *d2ast.Map, m *d2ir.Map) (*d2graph.Graph, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	// Building each authored board's AST materializes any aliased subtrees.
	// Bound those extra occurrences before traversing the multiboard IR.
	if hasBoardFields(m) {
		if err := d2ir.ReserveVariableExpansionAliases(c.ctx, m); err != nil {
			return nil, err
		}
	}
	g := d2graph.NewGraph()
	if c.warningBoards != nil {
		c.warningBoards[g] = m
	}
	g.AST = ast
	g.BaseAST = ast
	if ast != nil {
		g.BoardRange = ast.Range
	}
	c.compileBoard(g, m)
	if c.stopped() {
		return nil, c.fatalErr
	}
	if len(c.err.Errors) > 0 {
		return nil, c.err
	}
	c.validateBoardLinks(g, g, "")
	if c.stopped() {
		return nil, c.fatalErr
	}
	if len(c.err.Errors) > 0 {
		return nil, c.err
	}
	if c.authored != nil {
		c.indexUsedSettings()
		for graph, board := range c.warningBoards {
			c.boardRoot = board
			c.warnObjectSettings(graph, board)
			c.warnLabels(graph, board)
			if c.stopped() {
				return nil, c.fatalErr
			}
		}
	}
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
	// Class lookup follows the board being rendered, including for aliased
	// maps. Descending into a child board does not require copying its IR.
	previousBoard := c.boardRoot
	c.boardRoot = ir
	defer func() { c.boardRoot = previousBoard }()
	previousScopes, previousRefScopes := c.sequenceScopes, c.sequenceRefScopes
	c.sequenceScopes, c.sequenceRefScopes = nil, nil
	defer func() { c.sequenceScopes, c.sequenceRefScopes = previousScopes, previousRefScopes }()
	owned := c.ownedRoot && g.Parent == nil && !hasBoardFields(ir)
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
		c.boardRoot = ir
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
	c.validateAnnotations(g)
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
	// Authored board groups add no objects to their parent's graph.
	// A quoted shape named "layers", "scenarios", or "steps" does.
	g.IsFolderOnly = len(g.Objects) == 0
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

	before := c.errorCount
	c.compileMap(legendGraph.Root, legendField.Map())
	if c.stopped() {
		return
	}
	c.setDefaultShapes(legendGraph)
	if c.stopped() {
		return
	}
	if c.errorCount == before {
		c.validateKeys(legendGraph.Root, legendField.Map())
	}
	if c.stopped() {
		return
	}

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
			m = (&d2ir.Map{}).Copy(nil).(*d2ir.Map)
		}
		if g.GetBoard(f.Name.ScalarString()) != nil {
			c.errorf(f.References[0].AST(), "board name %v already used by another board", f.Name.ScalarString())
			continue
		}
		g2 := d2graph.NewGraph()
		g2.Parent = g
		g2.BoardRange = f.Name.GetRange()
		ast, err := m.BoardAST(c.ctx)
		if err != nil {
			c.fatalErr = fmt.Errorf("%s: %w", g2.BoardRange, err)
			return
		}
		g2.AST = ast
		if g.BaseAST != nil {
			g2.BaseAST = findFieldAST(g.BaseAST, f)
		}
		if _, authored := c.warningBoards[g]; authored {
			c.warningBoards[g2] = m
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
		}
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

func findFieldAST(ast *d2ast.Map, f *d2ir.Field) *d2ast.Map {
	var path []d2ast.String
	curr := f
	for {
		path = append([]d2ast.String{curr.Name}, path...)
		boardKind := d2ir.NodeBoardKind(curr)
		if boardKind == "" {
			break
		}
		curr = d2ir.ParentField(curr)
	}

	return _findFieldAST(ast, path)
}

func _findFieldAST(ast *d2ast.Map, path []d2ast.String) *d2ast.Map {
	if len(path) == 0 {
		return ast
	}

	head := path[0]
	remainingPath := path[1:]

	for i := range ast.Nodes {
		if ast.Nodes[i].MapKey == nil || ast.Nodes[i].MapKey.Key == nil || len(ast.Nodes[i].MapKey.Key.Path) != 1 {
			continue
		}

		head2 := ast.Nodes[i].MapKey.Key.Path[0].Unbox()
		if strings.EqualFold(head.ScalarString(), head2.ScalarString()) && d2ast.Keyword(head) == d2ast.Keyword(head2) {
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
	sequenceScopes      map[string][]d2ast.String
	sequenceClassValues d2ir.SequenceShapeCache
	sequenceRefScopes   map[d2ir.Reference][]d2ast.String
	err                 *d2parser.ParseError
	errorCount          int
	warn                func(d2ast.Error)
	authored            map[*d2ast.Key]*d2ir.Map
	warningBoards       map[*d2graph.Graph]*d2ir.Map
	warningLayout       string
	usedSettings        map[*d2ast.Key]bool
	objectWarningFields map[*d2graph.Attributes]objectWarningFields
	findings            map[warningLocation]string
	replacements        map[d2ast.Range]d2ast.Range // the later assignment for an overwritten-style warning
	validBoardLinks     map[*d2ast.Key]bool
	boardLinkSources    map[*d2graph.Scalar]string
	activeClassMaps     map[*d2ir.Map]struct{}
	classMapsByRoot     map[*d2ir.Map]map[string]*d2ir.Map
	boardRoot           *d2ir.Map
	// classNames are the classes being applied to the object now, outermost first.
	classNames     []string
	explicitLabels map[*d2graph.Attributes]struct{}
	ctx            context.Context
	fatalErr       error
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

// fieldErrorNode returns where to report an error about f: the last key that
// set f, or, if none did (f was only part of longer keys, as constraint is in
// constraint.x), the last reference to it.
func fieldErrorNode(f *d2ir.Field) d2ast.Node {
	if k := f.LastPrimaryKey(); k != nil {
		return k
	}
	return f.LastRef().AST()
}

func (c *compiler) errorf(n d2ast.Node, f string, v ...interface{}) {
	c.errorCount++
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
	var shapeOptions []*d2ir.Field
	imageIconStyle := obj.IconStyle
	c.compileMapFields(obj, m, &shapeOptions, &imageIconStyle)
	if c.stopped() || m.IsClass() {
		return
	}

	if obj.LabelFill != nil && obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup {
		c.errorf(obj.LabelFill.MapKey, "label.style.fill is only supported on sequence diagram edge-groups")
	}
	if obj.IsSequenceDiagramV2() || (obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && len(shapeOptions) > 0) {
		obj.Sequence = &d2graph.SequenceOptions{}
	}
	switch obj.Shape.Value {
	case d2target.ShapeImage:
		obj.IconStyle = imageIconStyle
		if len(shapeOptions) != 0 {
			c.compileImageShapeOptions(obj, shapeOptions)
			shapeOptions = nil
		}
	case d2target.ShapeClass:
		c.compileClass(obj)
	case d2target.ShapeSQLTable:
		c.compileSQLTable(obj)
		if len(shapeOptions) != 0 {
			c.compileSQLTableShapeOptions(obj, shapeOptions)
			shapeOptions = nil
		}
	}
	for _, options := range shapeOptions {
		c.compileShapeOptions(obj, options)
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
	if obj.IsSequenceDiagramV2() {
		// A frame can name a table column or class member before its actor is declared.
		for _, pending := range c.sequenceEdges {
			c.compileEdge(pending.scope, pending.edge)
		}
		c.sequenceEdges = nil
	}
}

func (c *compiler) compileMapFields(obj *d2graph.Object, m *d2ir.Map, shapeOptions *[]*d2ir.Field, imageIconStyle *d2graph.Style) {
	if c.stopped() {
		return
	}
	if c.authored != nil && len(c.classNames) == 0 && obj.Parent != nil {
		c.recordObjectWarningFields(obj, m)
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
				if c.authored != nil && class.Map() != nil {
					c.warnClassApplicationMap(obj, class, className)
				}
				if c.beginClass(class, className, classMap) {
					if err := d2ir.ReserveVariableExpansionCopy(c.ctx, classMap); err != nil {
						c.fatalErr = err
						c.endClass(classMap)
						return
					}
					c.classNames = append(c.classNames, className)
					c.compileMapFields(obj, classMap, shapeOptions, imageIconStyle)
					c.classNames = c.classNames[:len(c.classNames)-1]
					c.endClass(classMap)
				}
			} else if c.commaSeparatedClasses(m, className) != nil {
				c.errorf(class.LastRef().AST(), `class "%s" not found. Did you mean to use ";" to separate array items?`, className)
			}
		}
	}
	shape := m.GetField(d2ast.FlatUnquotedString("shape"))
	if shape != nil {
		prevShape := obj.Shape.Value
		switch {
		case shape.Composite == nil:
			c.compileField(obj, shape, imageIconStyle)
			if prevShape != "" && obj.Shape.Value != prevShape {
				*shapeOptions = nil
			}
		case shape.Map() != nil:
			if shape.Primary() != nil {
				if !c.compileShape(&obj.Attributes, shape) {
					break
				}
				if prevShape != "" && obj.Shape.Value != prevShape {
					*shapeOptions = nil
					if filtered := shape.ShapeOptionsAfterPrimary(); filtered != nil {
						*shapeOptions = append(*shapeOptions, filtered)
					}
					break
				}
			}
			*shapeOptions = append(*shapeOptions, shape)
		default:
			c.errorf(fieldErrorNode(shape), "reserved field shape does not accept composite")
		}
	}
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		if d2ast.Keyword(f.Name) == "shape" {
			continue
		}
		if _, ok := d2ast.BoardKeywords[d2ast.Keyword(f.Name)]; ok {
			continue
		}
		c.compileField(obj, f, imageIconStyle)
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
	root := c.boardRoot
	if root == nil {
		root = d2ir.RootMap(m)
	}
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

func (c *compiler) compileField(obj *d2graph.Object, f *d2ir.Field, imageIconStyle *d2graph.Style) {
	if c.stopped() {
		return
	}
	keyword := d2ast.Keyword(f.Name)
	_, isStyleReserved := d2ast.StyleKeywords[keyword]
	if isStyleReserved {
		c.errorf(f.LastRef().AST(), "%v must be style.%v", f.Name.ScalarString(), f.Name.ScalarString())
		return
	}
	_, isReserved := d2ast.SimpleReservedKeywords[keyword]
	if keyword == "classes" {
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
					if d2ast.Keyword(cf.Name) == "" {
						c.errorf(cf.LastRef().AST(), "%s is an invalid class field, must be reserved keyword", cf.Name.ScalarString())
					}
					if d2ast.Keyword(cf.Name) == "class" {
						c.errorf(cf.LastRef().AST(), `"class" cannot appear within "classes"`)
					}
				}
			}
		}
		return
	} else if keyword == "vars" {
		return
	} else if keyword == "source-arrowhead" || keyword == "target-arrowhead" {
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
		c.compileReserved(&obj.Attributes, f, obj, imageIconStyle)
		return
	} else if keyword == "style" {
		if f.Map() == nil || len(f.Map().Fields) == 0 {
			c.errorf(f.LastRef().AST(), `"style" expected to be set to a map of key-values, or contain an additional keyword like "style.opacity: 0.4"`)
			return
		}
		c.compileStyle(&obj.Attributes.Style, f.Map())
		return
	}

	if obj.Parent != nil {
		if strings.EqualFold(obj.Parent.Shape.Value, d2target.ShapeSQLTable) {
			c.errorf(f.LastRef().AST(), "sql-table columns cannot have children")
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
			if fr.Context().Key.Value.Map != nil {
				obj.Map = fr.Context().Key.Value.Map
			}
		}
		r := d2graph.Reference{
			Key:          fr.KeyPath,
			KeyPathIndex: fr.KeyPathIndex(),

			MapKey:          fr.Context().Key,
			MapKeyEdgeIndex: fr.Context().EdgeIndex(),
			Scope:           fr.Context().Scope,
			ScopeAST:        fr.Context().ScopeAST,
			ScopeObj:        parent,
			IsVar:           d2ir.IsVar(fr.Context().ScopeMap),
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
		fullTag, ok := shortToFullLanguageAliases[scalar.Tag]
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
	keyword := d2ast.Keyword(f.Name)
	if f.Map() != nil {
		for _, f := range f.Map().Fields {
			if c.stopped() {
				return
			}
			if keyword == "label" && d2ast.Keyword(f.Name) == "style" &&
				(obj.IsSequenceDiagramV2() || obj.OuterSequenceDiagram().IsSequenceDiagramV2()) {
				if attrs != &obj.Attributes {
					c.errorf(f.LastRef().AST(), "label.style.fill is only supported on sequence diagram edge-groups")
				} else {
					c.compileFrameLabelStyle(obj, f)
				}
				continue
			}
			if d2ast.Keyword(f.Name) == "near" {
				c.compileNear(attrs, keyword, f)
			} else {
				if f.LastPrimaryKey() != nil {
					c.errorf(f.LastPrimaryKey(), `unexpected field %s`, f.Name.ScalarString())
				}
			}
		}
		if len(f.Map().Edges) > 0 {
			c.errorf(fieldErrorNode(f), "unexpected edges in map")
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

func (c *compiler) compileShape(attrs *d2graph.Attributes, f *d2ir.Field) bool {
	scalar := f.Primary().Value
	shapeVal := d2target.CanonicalShape(scalar.ScalarString())
	if shapeVal == d2target.ShapeSequenceDiagram {
		c.warnAt("deprecated-sequence-diagram", scalar.GetRange(), `shape "sequence_diagram" uses the legacy sequence rules and will be removed in D2 1.0. To migrate, use "sequence-diagram" and mark message groups with "shape: edge-group".`)
	}
	if canonical, deprecated := d2target.DeprecatedShapeName(scalar.ScalarString()); deprecated {
		c.warnAt("deprecated-shape-name", scalar.GetRange(), fmt.Sprintf(`shape %q is deprecated and will be removed in D2 1.0. Use %q instead.`, scalar.ScalarString(), canonical))
	}
	_, isArrowhead := d2target.Arrowheads[shapeVal]
	if !d2target.IsShape(shapeVal) && !isArrowhead {
		c.errorf(scalar, "unknown shape %q", scalar.ScalarString())
		return false
	}
	attrs.Shape.Value = shapeVal
	if shapeVal == d2target.ShapeCode {
		// Explicit code shape is plaintext.
		attrs.Language = d2target.ShapeText
	}
	attrs.Shape.MapKey = f.LastPrimaryKey()
	return true
}

func (c *compiler) compileNear(attrs *d2graph.Attributes, keyword string, f *d2ir.Field) {
	if f.Primary() == nil {
		c.errorf(fieldErrorNode(f), `invalid "near" field`)
		return
	}
	var field **d2graph.Scalar
	positions := d2ast.LabelPositions
	switch keyword {
	case "label":
		field = &attrs.LabelPosition
	case "icon":
		field = &attrs.IconPosition
	case "tooltip":
		field = &attrs.TooltipPosition
		positions = d2ast.TooltipPositions
	}
	scalar := f.Primary().Value
	if _, null := scalar.(*d2ast.Null); null {
		*field = nil
		return
	}
	if _, ok := positions[scalar.ScalarString()]; !ok {
		c.errorf(f.LastPrimaryKey(), `invalid "near" field`)
		return
	}
	*field = &d2graph.Scalar{Value: scalar.ScalarString(), MapKey: f.LastPrimaryKey()}
}

// compileConstraint returns the canonical name of an SQL column constraint,
// warning about deprecated underscore spellings.
func (c *compiler) compileConstraint(scalar d2ast.Scalar) string {
	value := scalar.ScalarString()
	if canonical, deprecated := d2target.DeprecatedSQLConstraint(value); deprecated {
		c.warnAt("deprecated-constraint-name", scalar.GetRange(), fmt.Sprintf(`constraint %q is deprecated and will be removed in D2 1.0. Use %q instead.`, value, canonical))
		return canonical
	}
	return value
}

func (c *compiler) compileReserved(attrs *d2graph.Attributes, f *d2ir.Field, obj *d2graph.Object, imageIconStyle *d2graph.Style) {
	if f.Name.ScalarString() == "shape" && f.Composite != nil {
		registeredShape := f.Primary() != nil && len(d2target.ShapeOptions(f.Primary().String())) != 0
		if registeredShape || obj.IsSequenceDiagramV2() || obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
			c.errorf(f.LastRef().AST(), "connections and arrowheads cannot declare object shape options")
			return
		}
		if f.Primary() == nil {
			c.invalidShapeOptions(f)
			return
		}
		c.errorf(fieldErrorNode(f), "reserved field shape does not accept composite")
		return
	}
	keyword := d2ast.Keyword(f.Name)
	if keyword == "icon" {
		c.compileIcon(attrs, nil, f, imageIconStyle)
		return
	}
	if keyword == "elk-layer-constraint" {
		c.errorf(f.LastRef().AST(), "elk-layer-constraint can only be set on shapes")
		return
	}
	if f.Primary() == nil {
		if f.Composite != nil {
			switch keyword {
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
								attrs.Constraint = append(attrs.Constraint, c.compileConstraint(scalar.Value))
							}
						}
					}
				}
			case "label", "tooltip":
				c.compilePosition(attrs, f, obj)
			case "annotation":
				c.compileAnnotation(attrs, f)
			default:
				c.errorf(fieldErrorNode(f), "reserved field %v does not accept composite", f.Name.ScalarString())
			}
		} else {
			c.errorf(f.LastRef().AST(), `reserved field "%v" must have a value`, f.Name.ScalarString())
		}
		return
	}
	scalar := f.Primary().Value
	switch keyword {
	case "label":
		c.compileLabel(attrs, f)
		c.compilePosition(attrs, f, obj)
	case "shape":
		c.compileShape(attrs, f)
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
	case "annotation":
		c.compileAnnotation(attrs, f)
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
		attrs.Top = &d2graph.Scalar{Value: scalar.ScalarString(), MapKey: f.LastPrimaryKey(),
			TweenOffset: f.Primary().TweenOffset, TweenedPin: f.Primary().NumericTween}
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
		attrs.Left = &d2graph.Scalar{Value: scalar.ScalarString(), MapKey: f.LastPrimaryKey(),
			TweenOffset: f.Primary().TweenOffset, TweenedPin: f.Primary().NumericTween}
	case "link":
		if textmeasure.IsDangerousLink(scalar.ScalarString()) {
			c.errorf(scalar, "link uses an unsafe URL scheme")
			return
		}
		if err := boardLinkSyntax(scalar.ScalarString()); err != nil {
			c.errorf(scalar, "invalid board link: %v", err)
			return
		}
		attrs.Link = &d2graph.Scalar{}
		attrs.Link.Value = scalar.ScalarString()
		attrs.Link.MapKey = f.LastPrimaryKey()
		if source := f.Primary().BoardLinkSource; source != "" {
			if c.boardLinkSources == nil {
				c.boardLinkSources = make(map[*d2graph.Scalar]string)
			}
			c.boardLinkSources[attrs.Link] = source
		}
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
		attrs.Constraint = append(attrs.Constraint, c.compileConstraint(scalar))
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
	c.compileStyleFieldTargets(f, styles)
}

func (c *compiler) compileStyleFieldTargets(f *d2ir.Field, targets ...*d2graph.Style) {
	keyword := d2ast.Keyword(f.Name)
	if _, ok := d2ast.StyleKeywords[keyword]; !ok {
		c.errorf(f.LastRef().AST(), `invalid style keyword: "%s"`, f.Name.ScalarString())
		return
	}
	if len(targets) == 0 {
		return
	}
	if f.Primary() != nil {
		scalar := f.Primary().Value
		value := scalar.ScalarString()
		if keyword == "opacity" && f.Primary().TweenOffset != 0 {
			// A variable can also be used in a counter with coarser precision.
			// Opacity is continuous, including during the zero-visibility check.
			rounded, _ := strconv.ParseFloat(value, 64)
			value = strconv.FormatFloat(rounded+f.Primary().TweenOffset, 'g', -1, 64)
		}
		compileStyleFieldInit(targets[0], f, keyword)
		err := targets[0].Apply(keyword, value)
		if err != nil {
			c.errorf(scalar, err.Error())
			return
		}
		for _, styles := range targets[1:] {
			compileStyleFieldInit(styles, f, keyword)
			_ = styles.Apply(keyword, value)
		}
	}
	if keyword == "fill-pattern" && f.Map() != nil {
		for _, ff := range f.Map().Fields {
			if c.stopped() {
				return
			}
			if !strings.EqualFold(ff.Name.ScalarString(), "color") || !ff.Name.IsUnquoted() {
				c.errorf(ff.LastRef().AST(), `invalid fill-pattern subfield: "%s"`, ff.Name.ScalarString())
				continue
			}
			if ff.Map() != nil && len(ff.Map().Fields) > 0 {
				c.errorf(ff.LastRef().AST(), `"color" cannot have subfields`)
				continue
			}
			if ff.Primary() == nil {
				c.errorf(ff.LastRef().AST(), `missing value for fill-pattern "color"`)
				continue
			}
			scalar := ff.Primary().Value
			targets[0].FillPatternColor = &d2graph.Scalar{MapKey: ff.LastPrimaryKey()}
			if err := targets[0].Apply("fill-pattern.color", scalar.ScalarString()); err != nil {
				c.errorf(scalar, err.Error())
				continue
			}
			for _, styles := range targets[1:] {
				styles.FillPatternColor = &d2graph.Scalar{MapKey: ff.LastPrimaryKey()}
				_ = styles.Apply("fill-pattern.color", scalar.ScalarString())
			}
		}
	}
}

func compileStyleFieldInit(styles *d2graph.Style, f *d2ir.Field, keyword string) {
	switch keyword {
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
	if c.authored != nil && obj.Shape.Value == d2target.ShapeClass {
		c.warnGenericMethodEdge(e)
	}

	if e.Primary() != nil {
		c.compileLabel(&edge.Attributes, e)
	}
	if e.Map() != nil {
		c.compileEdgeMap(edge, e.Map())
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
			IsVar:           er.Context().ScopeMap != nil && d2ir.IsVar(er.Context().ScopeMap),
			Edge:            er.Context().Edge,
			MapKey:          er.Context().Key,
			MapKeyEdgeIndex: er.Context().EdgeIndex(),
			Scope:           er.Context().Scope,
			ScopeAST:        er.Context().ScopeAST,
			ScopeObj:        obj,
		}
		if scopeObjIDA, ok := c.sequenceScope(er); ok {
			r.ScopeObj = edge.Src.Graph.Root.EnsureChild(scopeObjIDA)
		}
		edge.References = append(edge.References, r)
	}
	if c.authored != nil {
		c.warnConnectionAttributes(edge)
	}
}

func (c *compiler) compileEdgeMap(edge *d2graph.Edge, m *d2ir.Map) {
	if c.stopped() {
		return
	}
	class := m.GetField(d2ast.FlatUnquotedString("class"))
	if class != nil {
		if c.authored != nil {
			c.warnCommaInEdgeClassList(m, class)
		}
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
		if d2ast.Keyword(f.Name) == "" {
			c.errorf(f.References[0].AST(), `edge map keys must be reserved keywords`)
			continue
		}
		c.compileEdgeField(edge, f)
	}
}

func (c *compiler) compileEdgeField(edge *d2graph.Edge, f *d2ir.Field) {
	keyword := d2ast.Keyword(f.Name)
	_, isStyleReserved := d2ast.StyleKeywords[keyword]
	if isStyleReserved {
		c.errorf(f.LastRef().AST(), "%v must be style.%v", f.Name.ScalarString(), f.Name.ScalarString())
		return
	}
	if keyword == "icon" {
		c.compileIcon(&edge.Attributes, edge, f, nil)
		return
	}
	_, isReserved := d2ast.SimpleReservedKeywords[keyword]
	if isReserved {
		c.compileReserved(&edge.Attributes, f, edge.Src, nil)
		return
	} else if keyword == "style" {
		if f.Map() == nil {
			return
		}
		c.compileStyle(&edge.Attributes.Style, f.Map())
		return
	}

	if keyword == "source-arrowhead" || keyword == "target-arrowhead" {
		c.compileArrowheads(edge, f)
	}
}

func (c *compiler) compileArrowheads(edge *d2graph.Edge, f *d2ir.Field) {
	if c.stopped() {
		return
	}
	var attrs *d2graph.Attributes
	if d2ast.Keyword(f.Name) == "source-arrowhead" {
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
			keyword := d2ast.Keyword(f2.Name)
			_, isReserved := d2ast.SimpleReservedKeywords[keyword]
			if keyword == "annotation" {
				c.errorf(f2.LastRef().AST(), `an arrowhead cannot be annotated; annotate its connection`)
				continue
			} else if isReserved {
				c.compileReserved(attrs, f2, edge.Src, nil)
				continue
			} else if keyword == "style" {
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
var shortToFullLanguageAliases = map[string]string{
	"md":  "markdown",
	"tex": "latex",
	"js":  "javascript",
	"go":  "golang",
	"py":  "python",
	"rb":  "ruby",
	"ts":  "typescript",
}
var fullToShortLanguageAliases map[string]string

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
		if c.authored != nil && c.directLiteralSetting(col.Style.Fill) != nil {
			c.warnAt("discarded-column-style", col.Style.Fill.MapKey.Range, fmt.Sprintf("SQL column %q cannot display its own fill. Remove style.fill from the column, or set it on the table to color its header.", col.AbsID()))
		}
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
		if _, ok := d2ast.BoardKeywords[d2ast.Keyword(f.Name)]; ok {
			continue
		}
		c.validateKey(obj, f)
	}
	c.validateImageSource(obj, m)
}

func (c *compiler) validateKey(obj *d2graph.Object, f *d2ir.Field) {
	keyword := d2ast.Keyword(f.Name)
	if keyword != "" {
		switch obj.Shape.Value {
		case d2target.ShapeCircle, d2target.ShapeSquare:
			checkEqual := (keyword == "width" && obj.HeightAttr != nil) || (keyword == "height" && obj.WidthAttr != nil)
			if checkEqual && obj.WidthAttr.Value != obj.HeightAttr.Value {
				c.errorf(f.LastPrimaryKey(), "width and height must be equal for %s shapes", obj.Shape.Value)
			}
		}

		switch keyword {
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
			in := d2target.IsShape(obj.Shape.Value)
			_, arrowheadIn := d2target.Arrowheads[obj.Shape.Value]
			if !in && arrowheadIn {
				c.errorf(f.LastPrimaryKey(), fmt.Sprintf(`invalid shape, can only set "%s" for arrowheads`, obj.Shape.Value))
			}
		case "constraint":
			if !strings.EqualFold(obj.Shape.Value, d2target.ShapeSQLTable) {
				c.errorf(fieldErrorNode(f), `"constraint" keyword can only be used in "sql-table" shapes`)
			}
		}
		return
	}

	if strings.EqualFold(obj.Shape.Value, d2target.ShapeImage) && obj.OuterSequenceDiagram() == nil {
		c.errorf(f.LastRef().AST(), "image shapes cannot have children.")
		return
	}

	if f.Map() != nil {
		id := d2format.FormatKeyPath([]d2ast.String{f.Name})
		if child := obj.Children[strings.ToLower(id)]; child != nil {
			c.validateKeys(child, f.Map())
		}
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
				c.errorf(obj.Label.MapKey, "shape sql-table cannot have newlines in label")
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
			nearObj, isKey := obj.NearTarget()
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
					if diagram := o.OuterSequenceDiagram(); diagram != nil {
						c.errorf(pos.MapKey, "position keywords cannot be used inside shape %q", diagram.Shape.Value)
					}
					if o.Parent.GridColumns != nil || o.Parent.GridRows != nil {
						c.errorf(pos.MapKey, `position keywords cannot be used with grids`)
					}
				}
			}
		}
	}
}

func (c *compiler) hasPendingLinkLabel(edge *d2graph.Edge) bool {
	return edge.Link != nil && edge.Label.Value == "" && !c.hasExplicitLabel(&edge.Attributes)
}

func (c *compiler) defaultEdgeLinkLabel(edge *d2graph.Edge) {
	if c.hasPendingLinkLabel(edge) {
		edge.Label.Value = edge.Link.Value
	}
}

func (c *compiler) validateEdgeIconPosition(edge *d2graph.Edge) {
	// A static icon without a caption is positioned on the connection itself.
	// A caption supplies its own icon position, and moving icons follow the route.
	if pos := edge.IconPosition; pos != nil && edge.Label.Value == "" && !d2ast.LabelPositionsMapping[pos.Value].IsEdgePosition() {
		var icon d2target.Connection
		edge.ExportIcon(&icon)
		if icon.HasStaticIcon() {
			c.errorf(pos.MapKey, "connection icon.near must be a position on the connection, such as center-center or outside-top-center")
		}
	}
}

func (c *compiler) validateEdges(g *d2graph.Graph) {
	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		if !c.hasPendingLinkLabel(edge) {
			c.validateEdgeIconPosition(edge)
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

// Board links and URLs share the link attribute. Only check D2 syntax for
// paths beginning with an unquoted board namespace, root, or a parent step.
func boardLinkSyntax(value string) error {
	head, _, dotted := strings.Cut(value, ".")
	head = strings.TrimSpace(head)
	_, board := d2ast.BoardKeywords[strings.ToLower(head)]
	if !dotted || (!board && head != "root" && head != "_") {
		return nil
	}
	_, err := d2parser.ParseKey(value)
	if err == nil || strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return err
	}
	// A URI such as layers.html#intro or layers.example:open can also
	// start with a board namespace.
	u, urlErr := url.Parse(htmlentity.Unescape(value))
	if urlErr == nil && (u.Scheme != "" || strings.ContainsAny(value, "/?#")) {
		return nil
	}
	return err
}

func (c *compiler) validateBoardLinks(g, owner *d2graph.Graph, boardKind string) {
	c.boardRoot = c.warningBoards[g]
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		obj.Link = c.resolveBoardLink(owner, boardKind, obj.Link, false)
	}
	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		edge.Link = c.resolveBoardLink(owner, boardKind, edge.Link, true)
		c.defaultEdgeLinkLabel(edge)
		c.validateEdgeIconPosition(edge)
		c.validateEdgeHighlight(edge)
	}
	if g.Legend != nil {
		for _, obj := range g.Legend.Objects {
			if c.stopped() {
				return
			}
			obj.Link = c.resolveBoardLink(owner, boardKind, obj.Link, false)
		}
		for _, edge := range g.Legend.Edges {
			if c.stopped() {
				return
			}
			edge.Link = c.resolveBoardLink(owner, boardKind, edge.Link, true)
			c.defaultEdgeLinkLabel(edge)
		}
	}
	if c.boardRoot != nil {
		c.warnConnectionDeclarations(g, c.boardRoot)
	}
	for _, group := range []struct {
		kind   string
		boards []*d2graph.Graph
	}{{"layers", g.Layers}, {"scenarios", g.Scenarios}, {"steps", g.Steps}} {
		for _, b := range group.boards {
			if c.stopped() {
				return
			}
			c.validateBoardLinks(b, b, group.kind)
		}
	}
	for _, sample := range g.TweenFrames {
		if c.stopped() {
			return
		}
		c.validateBoardLinks(sample, owner, boardKind)
	}
}

func (c *compiler) resolveBoardLink(owner *d2graph.Graph, boardKind string, link *d2graph.Scalar, connection bool) *d2graph.Scalar {
	if link == nil {
		return nil
	}
	source, board := c.boardLinkSources[link]
	if !board {
		// Bare connection links have always been relative URLs. A shape's bare
		// sibling name is a common shorthand error; suggest its qualified path.
		if connection || boardKind == "" {
			return link
		}
		key, err := d2parser.ParseKey(link.Value)
		if err != nil || len(key.Path) != 1 || !key.Path[0].Unbox().IsUnquoted() {
			return link
		}
		if lookupLinkBoard(owner.Parent, []d2ast.String{d2ast.FlatUnquotedString(boardKind), key.Path[0].Unbox()}) == nil {
			return link
		}
		source = link.Value
	} else {
		key, err := d2parser.ParseKey(link.Value)
		if err == nil && key.Path[0].Unbox().ScalarString() == "root" {
			if target := lookupLinkBoard(owner.RootBoard(), key.IDA()[1:]); target != nil {
				// An inherited link may resolve in another authored board.
				if c.boardRoot != nil && c.authored[link.MapKey] != nil {
					if c.validBoardLinks == nil {
						c.validBoardLinks = make(map[*d2ast.Key]bool)
					}
					c.validBoardLinks[link.MapKey] = true
					delete(c.findings, warningLocation{"unresolved-board-link", link.MapKey.Range})
				}
				if target == owner {
					return nil
				}
				return link
			}
		}
		// A URL may begin with a board namespace, e.g. layers.html?download=1.
		// An existing board takes precedence. Otherwise retain the original URL.
		if !strings.HasPrefix(source, "_.") && strings.ContainsAny(source, "/?#") && !strings.ContainsAny(source, "\"'") {
			u, err := url.Parse(htmlentity.Unescape(source))
			if err == nil && !u.IsAbs() && u.Host == "" && !textmeasure.IsDangerousLink(source) {
				copy := *link
				copy.Value = source
				return &copy
			}
		}
	}
	if key := link.MapKey; key != nil && c.warn != nil && (c.authored == nil || (c.directKey(key) && !c.validBoardLinks[key])) {
		msg := fmt.Sprintf("board link %q has no matching board", source)
		if scalar := key.Value.ScalarBox().Unbox(); scalar != nil {
			if expression := d2format.Format(scalar); strings.Contains(expression, "${") && expression != source {
				msg += " (from " + expression + ")"
			}
		}
		if boardKind != "" {
			name := strings.TrimPrefix(source, "_.")
			if !strings.Contains(name, ".") && name != "_" {
				msg += fmt.Sprintf("; use _.%s.%s for a sibling board", boardKind, name)
			}
		}
		msg += fmt.Sprintf("; use ./%s for a relative file", source)
		c.warnAt("unresolved-board-link", key.Range, msg)
	}
	return nil
}

// Canonical board paths alternate an unquoted namespace and a (possibly quoted) name.
func lookupLinkBoard(board *d2graph.Graph, path []d2ast.String) *d2graph.Graph {
	for len(path) >= 2 && board != nil {
		var children []*d2graph.Graph
		switch d2ast.Keyword(path[0]) {
		case "layers":
			children = board.Layers
		case "scenarios":
			children = board.Scenarios
		case "steps":
			children = board.Steps
		}
		board = nil
		for _, child := range children {
			if child.Name == path[1].ScalarString() {
				board = child
				break
			}
		}
		path = path[2:]
	}
	if len(path) != 0 {
		return nil
	}
	return board
}

func init() {
	fullToShortLanguageAliases = make(map[string]string, len(shortToFullLanguageAliases))
	for k, v := range shortToFullLanguageAliases {
		fullToShortLanguageAliases[v] = k
	}
}

func compileConfig(ir *d2ir.Map) (*d2target.Config, error) {
	f := ir.GetField(d2ast.FlatUnquotedString("vars"), d2ast.FlatUnquotedString("d2-config"))
	if f == nil || f.Map() == nil {
		return nil, nil
	}

	configMap := f.Map()

	config := &d2target.Config{}

	f = configMap.GetField(d2ast.FlatUnquotedString("animate-progress-color"))
	if f != nil {
		config.AnimateProgressColor = f.Primary().Value.ScalarString()
	}
	f = configMap.GetField(d2ast.FlatUnquotedString("animate-progress"))
	if f != nil {
		val, _ := strconv.ParseBool(f.Primary().Value.ScalarString())
		config.AnimateProgress = &val
	}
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

	f = d2ir.LatestPrimary(
		configMap.GetField(d2ast.FlatUnquotedString("theme")),
		configMap.GetField(d2ast.FlatUnquotedString("theme-id")),
	)
	if f != nil {
		theme, _ := d2themescatalog.Resolve(f.Primary().Value.ScalarString())
		config.ThemeID = go2.Pointer(theme.ID)
	}

	f = d2ir.LatestPrimary(
		configMap.GetField(d2ast.FlatUnquotedString("dark-theme")),
		configMap.GetField(d2ast.FlatUnquotedString("dark-theme-id")),
	)
	if f != nil {
		theme, _ := d2themescatalog.Resolve(f.Primary().Value.ScalarString())
		config.DarkThemeID = go2.Pointer(theme.ID)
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
