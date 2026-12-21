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
	"github.com/d2lang/d2/internal/gridmap"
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

// ReportWarning sends a non-fatal diagnostic to the handler installed by
// WithWarningHandler. Layout can discover constraints after source compilation.
func ReportWarning(ctx context.Context, w d2ast.Error) {
	if handler, _ := ctx.Value(warningHandlerKey{}).(func(d2ast.Error)); handler != nil && ctx.Err() == nil {
		handler(w)
	}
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
	// automatic copies they induce. With zero, imports and class applications
	// have a separate default allowance. A positive value sets one shared limit.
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
	c.compileBoard(g, m, nil)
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

func (c *compiler) compileBoard(g *d2graph.Graph, ir *d2ir.Map, base *d2graph.Graph) *d2graph.Graph {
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
	if len(c.sequenceScopes) != 0 {
		g.WithEdgeIndex(func() { c.compileMap(g.Root, ir) })
	} else {
		c.compileMap(g.Root, ir)
	}
	if c.stopped() {
		return g
	}
	c.compileSequenceDiagrams(g, base)
	c.compileTooltipBreaks(g)
	// Width on a cross depends on whether its endpoint is a lifetime event.
	if c.authored != nil {
		for _, edge := range g.Edges {
			c.warnConnectionAttributes(edge)
		}
	}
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
		c.compileCellDimension(obj, &obj.WidthAttr, "width")
		c.compileCellDimension(obj, &obj.HeightAttr, "height")
		if obj.GridMap != nil {
			c.validateGridMap(obj)
			continue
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
		if capacity, err := d2graph.GridCapacity(rows, columns); err != nil {
			key := obj.GridColumns.MapKey
			if key.Range.Before(obj.GridRows.MapKey.Range) {
				key = obj.GridRows.MapKey
			}
			c.errorf(key, "%v", err)
		} else if obj.GridSizing != nil && len(obj.ChildrenArray) > capacity {
			c.validateGridOverflow(obj, capacity)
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
	c.compileTooltipBreaks(legendGraph)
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
		if edge.IsBranch() {
			c.errorf(edge.GetAstEdge(), "connection endpoints are not supported in legends")
			continue
		}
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
	// A shared note can outlive its first participant. Follow the same
	// inheritance as the IR so its surviving pages can find the source.
	var base *d2graph.Graph
	if fieldName == "steps" || fieldName == "scenarios" {
		base = g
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
		if root := g.RootBoard(); root.BaseAST != nil {
			g2.BaseAST = findFieldAST(root.BaseAST, f)
		}
		if _, authored := c.warningBoards[g]; authored {
			c.warningBoards[g2] = m
		}
		c.compileBoard(g2, m, base)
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
			c.compileBoard(frame, sample, base)
			if f.Primary() != nil {
				c.compileLabel(&frame.Root.Attributes, f)
			}
			g2.TweenFrames = append(g2.TweenFrames, frame)
		}
		if fieldName == "steps" && f.Map() != nil {
			base = g2
		}
	}
}

func findFieldAST(ast *d2ast.Map, f *d2ir.Field) *d2ast.Map {
	// The parent board need not have its own map. For example, the first
	// declaration can be layers.page.steps.detail: {a -> b}.
	var path []d2ast.String
	for curr := f; curr != nil && !curr.Root(); curr = d2ir.ParentField(curr) {
		path = append(path, curr.Name)
	}
	slices.Reverse(path)
	return _findFieldAST(ast, path)
}

func _findFieldAST(ast *d2ast.Map, path []d2ast.String) *d2ast.Map {
	if len(path) == 0 {
		return ast
	}

	for i := range ast.Nodes {
		mk := ast.Nodes[i].MapKey
		if mk == nil || mk.Key == nil || len(mk.Edges) != 0 || len(mk.Key.Path) == 0 || len(mk.Key.Path) > len(path) {
			continue
		}
		// A board can be declared as either steps: {next: {...}}
		// or steps.next: {...}. Both point at the same editable body.
		n := len(mk.Key.Path)
		if slices.EqualFunc(path[:n], mk.Key.Path, func(want d2ast.String, got *d2ast.StringBox) bool {
			name := got.Unbox()
			return strings.EqualFold(want.ScalarString(), name.ScalarString()) && d2ast.Keyword(want) == d2ast.Keyword(name)
		}) {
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

			if result := _findFieldAST(mk.Value.Map, path[n:]); result != nil {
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
	gridMaps            map[*d2ast.BlockString]*gridmap.Map
	gridDefaults        map[*d2graph.Scalar]gridPriority
	connections         map[string]connectionFamily
	sequenceEdges       []pendingSequenceEdge
	sequenceNoteSources map[*d2graph.Object]sequenceNoteSource
	sequenceNoteClears  map[*d2graph.Object]*d2ir.Map
	ownedRoot           bool
	sequenceScopes      map[string][]d2ast.String
	sequenceClassValues d2ir.SequenceShapeCache
	sequenceRefScopes   map[d2ir.Reference][]d2ast.String
	sequenceOccurrences map[d2ast.String][]d2ast.String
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
	tooltipBreaks       map[*d2graph.Scalar]bool
	activeClassMaps     map[*d2ir.Map]struct{}
	classMapsByRoot     map[*d2ir.Map]map[string]*d2ir.Map
	boardRoot           *d2ir.Map
	// classNames are the classes being applied to the object now, outermost first.
	classNames          []string
	labelRanks          map[*d2graph.Attributes]propertyRank
	edgeIconRanks       map[*d2graph.Edge]propertyRank
	implicitScalars     map[*d2graph.Scalar]bool
	implicitNears       map[*d2graph.Attributes]bool
	implicitLabels      map[*d2graph.Attributes]bool
	explicitLabelVals   map[*d2graph.Attributes]string
	implicitDirections  map[*d2graph.Attributes]bool
	implicitShapes      map[*d2graph.Attributes]bool
	implicitConstraints map[*d2graph.Attributes]bool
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

// fieldErrorNode returns where to report an error about f: the last key that
// set f, or, if none did (f was only part of longer keys, as constraint is in
// constraint.x), the last reference to it.
func fieldErrorNode(f *d2ir.Field) d2ast.Node {
	if k := f.PrimarySourceKey(); k != nil {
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
	// Only index the subtree of a map containing a connection endpoint.
	// Every path in a resolved IR edge is relative to this map.
	if c.connections == nil && slices.ContainsFunc(m.Edges, func(e *d2ir.Edge) bool { return e.ID.HasEdgeEndpoint() }) {
		c.connections = make(map[string]connectionFamily)
		first := len(obj.Graph.Edges)
		defer func() {
			restoreUnreferencedMembers(obj.Graph.Edges[first:])
			c.connections = nil
		}()
	}
	var shapeOptions, layoutOptions []shapeOptionEntry
	imageIconStyle := obj.IconStyle
	c.compileMapFields(obj, m, &shapeOptions, &layoutOptions, &imageIconStyle)
	// Sequence normalization detaches aliased maps. No timeline child
	// is a class definition, so avoid scanning the whole board per row.
	if c.stopped() || (len(c.sequenceScopes) == 0 || obj.SequenceTimelineOwner() == nil) && m.IsClass() {
		return
	}

	if m.HasSequenceDeletions() && obj.Shape.Value == d2target.ShapePage && obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
		if c.sequenceNoteClears == nil {
			c.sequenceNoteClears = make(map[*d2graph.Object]*d2ir.Map)
		}
		c.sequenceNoteClears[obj] = m
	}

	if obj.LabelFill != nil && obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup {
		if c.isImplicitScalar(obj.LabelFill) {
			obj.LabelFill = nil
		} else {
			c.errorf(obj.LabelFill.MapKey, "label.style.fill is only supported on sequence diagram edge-groups")
		}
	}
	if obj.IsSequenceDiagramV2() {
		obj.Sequence = &d2graph.SequenceOptions{Numbered: true, NumberStyle: d2target.SequenceNumberPaired}
	} else if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && len(shapeOptions) > 0 {
		obj.Sequence = &d2graph.SequenceOptions{}
	}
	if obj.Shape.Value == d2target.ShapeHierarchy && len(shapeOptions) > 0 {
		obj.Hierarchy = &d2graph.HierarchyOptions{Orthogonal: true}
	}
	switch obj.Shape.Value {
	case d2target.ShapePort:
		c.compilePort(obj, m, shapeOptions)
		shapeOptions = nil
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
	if obj.Layout != nil {
		if obj.IsCycle() {
			obj.Cycle = &d2graph.CycleOptions{}
		}
		c.compileLayoutOptions(obj, layoutOptions)
		if obj.Cycle != nil {
			c.resolveCycle(obj, m, layoutOptions)
		}
	}
	if c.stopped() {
		return
	}

	var branches []*d2ir.Edge
	for _, e := range m.Edges {
		if c.stopped() {
			return
		}
		if e.ID.HasEdgeEndpoint() {
			branches = append(branches, e)
		} else if e.SequenceKey != nil {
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
	// A host can be declared after the branch or brought in by a spread.
	for _, e := range branches {
		c.compileEdge(obj, e)
	}
}

func (c *compiler) compileMapFields(obj *d2graph.Object, m *d2ir.Map, shapeOptions, layoutOptions *[]shapeOptionEntry, imageIconStyle *d2graph.Style) {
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
					if err := d2ir.ReserveClassApplication(c.ctx, classMap); err != nil {
						c.fatalErr = err
						c.endClass(classMap)
						return
					}
					c.classNames = append(c.classNames, className)
					c.compileMapFields(obj, classMap, shapeOptions, layoutOptions, imageIconStyle)
					c.classNames = c.classNames[:len(c.classNames)-1]
					c.endClass(classMap)
					m = m.WithoutClassOverrides(classMap)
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
						*shapeOptions = append(*shapeOptions, shapeOptionEntry{field: filtered, fromClass: c.inClass()})
					}
					break
				}
			}
			*shapeOptions = append(*shapeOptions, shapeOptionEntry{field: shape, fromClass: c.inClass()})
		default:
			c.errorf(fieldErrorNode(shape), "reserved field shape does not accept composite")
		}
	}
	// Sequence layout changes how children, endpoints and timeline events
	// compile. Resolve it before visiting any child, even with a trailing
	// layout declaration. Apply the options after all fields are known.
	if layout := m.GetField(d2ast.FlatUnquotedString("layout")); layout != nil {
		*layoutOptions = append(*layoutOptions, shapeOptionEntry{field: layout, fromClass: c.inClass()})
	}
	if !c.inClass() && len(*layoutOptions) != 0 {
		*layoutOptions = c.resolveLayout(obj, *layoutOptions)
	}
	for _, f := range m.Fields {
		if c.stopped() {
			return
		}
		switch d2ast.Keyword(f.Name) {
		case "shape", "layout":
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
					if d2ast.Keyword(cf.Name) == "grid-map" || d2ast.Keyword(cf.Name) == "layout" &&
						cf.Map() != nil && cf.Map().GetField(d2ast.FlatUnquotedString("map")) != nil {
						c.errorf(cf.LastRef().AST(), "grid-map declares children and cannot appear in a class. Set it on the container instead.")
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
		if c.isImplicitField(f) {
			return
		}
		c.errorf(f.LastRef().AST(), `%#v can only be used on connections`, f.Name.ScalarString())
		return

	} else if isReserved && keyword == "elk-layer-constraint" {
		if obj.Parent == nil && !c.isImplicitPrimary(f) {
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
			if obj.Parent != nil {
				obj.ELKLayerConstraint = v
			}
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
			if c.isImplicitField(f) {
				return
			}
			c.errorf(f.LastRef().AST(), "sql-table columns cannot have children")
			return
		}
		if strings.EqualFold(obj.Parent.Shape.Value, d2target.ShapeClass) {
			if c.isImplicitField(f) {
				return
			}
			c.errorf(f.LastRef().AST(), "class fields cannot have children")
			return
		}
	}
	if f.ImplicitNonInherited() && cannotHaveChildren(obj) {
		return
	}

	parent := obj
	obj = obj.EnsureChild(([]d2ast.String{f.Name}))
	if original := c.sequenceOccurrences[f.Name]; original != nil {
		// Preserve quoting of literal names that would otherwise be keywords.
		path := &d2ast.KeyPath{}
		for _, part := range original {
			path.Path = append(path.Path, d2ast.MakeValueBox(part).StringBox())
		}
		obj.SequencePath = d2graph.Key(path)
		obj.IDVal = original[len(original)-1].ScalarString()
		obj.Label.Value = obj.IDVal
	}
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
		if parent.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && len(f.References) > 1 &&
			c.sequenceShapeValue(d2ir.ParentMap(f), true) == "true" {
			obj.SequenceOrder, obj.SequenceDeclarationIndex = d2ir.BranchDeclarationOrder(f)
		} else if len(f.References) > 1 && (obj.IsSequenceDiagramEvent() || obj.IsSequenceDiagramNote() || obj.IsSequenceDiagramActorRepeat()) {
			obj.SequenceOrder, obj.SequenceDeclarationIndex = d2ir.TimelineItemOrder(f)
		} else {
			obj.SequenceOrder, obj.SequenceDeclarationIndex = d2ir.DeclarationOrder(f)
		}
	}
	for i, fr := range f.References {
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
		if obj.SequencePath != nil && i == obj.SequenceDeclarationIndex && c.sequenceRefScopes[fr] == nil {
			// A re-declaration can use a dotted path from outside the frame.
			frame := c.sequenceScopes[sequencePathKey(c.sequenceOccurrences[f.Name])]
			r.ScopeObj = obj.Graph.Root.EnsureChild(frame)
		} else if scopeObjIDA, ok := c.sequenceScope(fr); ok {
			r.ScopeObj = obj.Graph.Root.EnsureChild(scopeObjIDA)
		}
		obj.References = append(obj.References, r)
	}
}

type propertyRank uint8

const (
	globProperty propertyRank = iota + 1
	classProperty
	directProperty
)

func (c *compiler) rank(s *d2ir.Scalar) propertyRank {
	if c.inClass() {
		return classProperty
	}
	if s.FromGlob() {
		return globProperty
	}
	return directProperty
}

func (c *compiler) compileLabel(attrs *d2graph.Attributes, f d2ir.Node) {
	// The shorthand label is a primary on the object or connection itself.
	// It competes with the label property across the same specificity tiers.
	rank := c.rank(f.Primary())
	if c.labelRanks[attrs] > rank {
		return
	}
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
	primaryKey := f.LastPrimaryKey()
	if field, ok := f.(*d2ir.Field); ok {
		primaryKey = field.PrimarySourceKey()
	}
	attrs.Label.MapKey = primaryKey
	implicit := c.inClass() || f.Primary().Implicit()
	c.setImplicitLabel(attrs, implicit)
	if !implicit {
		c.recordExplicitLabelValue(attrs, attrs.Label.Value)
	}
	if c.labelRanks == nil {
		c.labelRanks = make(map[*d2graph.Attributes]propertyRank)
	}
	c.labelRanks[attrs] = rank
}

func (c *compiler) hasExplicitLabel(attrs *d2graph.Attributes) bool {
	_, ok := c.labelRanks[attrs]
	return ok
}

// Only positioned tooltips render Markdown. Wait until classes and shared
// sequence notes have supplied both the text and its final position. Hover
// tooltips need the original plain text, including for their aria-label.
func (c *compiler) compileTooltipBreaks(g *d2graph.Graph) {
	if len(c.tooltipBreaks) == 0 {
		return
	}
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if obj.TooltipPosition != nil && c.tooltipBreaks[obj.Tooltip] {
			obj.Tooltip.Value = textmeasure.HardBreakSoftLines(obj.Tooltip.Value)
		}
	}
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
			if keyword == "label" && d2ast.Keyword(f.Name) == "style" {
				if obj.IsSequenceDiagramV2() || obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
					if attrs != &obj.Attributes {
						if c.isImplicitField(f) {
							c.compileFrameLabelStyle(&d2graph.Object{}, f)
						} else {
							c.errorf(f.LastRef().AST(), "label.style.fill is only supported on sequence diagram edge-groups")
						}
					} else {
						c.compileFrameLabelStyle(obj, f)
					}
					continue
				}
				if c.isImplicitField(f) {
					c.compileFrameLabelStyle(&d2graph.Object{}, f)
					continue
				}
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
		c.warnAt("deprecated-sequence-diagram", scalar.GetRange(), `shape "sequence_diagram" uses the legacy sequence rules and will be removed in D2 1.0. To migrate, use "layout: sequence" and mark message groups with "shape: edge-group".`)
	}
	if mode, deprecated := d2target.DeprecatedLayoutShape(shapeVal); deprecated {
		c.warnAt("deprecated-layout-shape", scalar.GetRange(), fmt.Sprintf(`shape %q is deprecated and will be removed in D2 1.0. Use "layout: %s" instead.`, scalar.ScalarString(), mode))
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
	attrs.Shape.MapKey = f.PrimarySourceKey()
	c.setImplicitShape(attrs, c.isImplicitPrimary(f))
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
		c.errorf(f.PrimarySourceKey(), `invalid "near" field`)
		return
	}
	set := &d2graph.Scalar{Value: scalar.ScalarString(), MapKey: f.PrimarySourceKey()}
	c.markImplicitScalar(set, c.isImplicitPrimary(f))
	*field = set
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
	keyword := d2ast.Keyword(f.Name)
	if keyword == "grid-map" {
		if attrs != &obj.Attributes {
			c.errorf(fieldErrorNode(f), "grid-map can only be used on a diagram or container")
			return
		}
		c.compileGridMap(obj, f)
		return
	}
	if attrs.GridMap != nil && (keyword == "grid-rows" || keyword == "grid-columns") {
		if gridSource(c.inClass(), f.Primary().FromGlob()) > c.gridDefaults[attrs.GridRows] {
			return
		}
		c.errorf(fieldErrorNode(f), mixedGridPlacement)
		return
	}
	if keyword == "layout" {
		// Object layouts are collected by compileMapFields.
		if !c.isImplicitField(f) {
			c.errorf(fieldErrorNode(f), "connections and arrowheads cannot declare a layout")
		}
		return
	}
	if keyword == "shape" && f.Composite != nil {
		registeredShape := f.Primary() != nil && len(d2target.ShapeOptions(f.Primary().String())) != 0
		if c.isImplicitField(f) && f.Map() != nil && isKnownShapeOptionMap(f.Map()) &&
			(f.Primary() == nil || shapeAcceptsOptions(f.Primary().String())) {
			return
		}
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
	if keyword == "icon" {
		c.compileIcon(attrs, nil, f, imageIconStyle)
		return
	}
	if keyword == "elk-layer-constraint" {
		if !c.isImplicitPrimary(f) {
			c.errorf(f.LastRef().AST(), "elk-layer-constraint can only be set on shapes")
			return
		}
		if f.Primary() == nil || f.Composite != nil {
			c.errorf(f.LastRef().AST(), "elk-layer-constraint expects first, last or none")
			return
		}
		value := f.Primary().Value.ScalarString()
		switch strings.ToUpper(value) {
		case "FIRST", "LAST", "NONE":
		default:
			c.errorf(f.Primary().Value, "elk-layer-constraint expects first, last or none, got %q", value)
		}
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
					c.setImplicitConstraint(attrs, c.inClass() || f.CompositeImplicit())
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
		if attrs != &obj.Attributes && d2target.CanonicalShape(scalar.ScalarString()) == d2target.ShapePort {
			c.errorf(scalar, "connections and arrowheads cannot be ports")
			return
		}
		c.compileShape(attrs, f)
	case "near":
		nearKey, err := d2parser.ParseKey(scalar.ScalarString())
		if err != nil {
			c.errorf(scalar, "bad near key %#v: %s", scalar.ScalarString(), err)
			return
		}
		nearKey.Range = scalar.GetRange()
		attrs.NearKey = nearKey
		c.setImplicitNear(attrs, c.isImplicitPrimary(f))
	case "tooltip":
		attrs.Tooltip = &d2graph.Scalar{}
		attrs.Tooltip.Value = scalar.ScalarString()
		attrs.Tooltip.MapKey = f.PrimarySourceKey()
		if _, block := scalar.(*d2ast.BlockString); !block && strings.ContainsAny(attrs.Tooltip.Value, "\r\n") {
			if c.tooltipBreaks == nil {
				c.tooltipBreaks = make(map[*d2graph.Scalar]bool)
			}
			c.tooltipBreaks[attrs.Tooltip] = true
		}

		rendered, err := textmeasure.RenderMarkdown(scalar.ScalarString())
		if err != nil {
			c.errorf(f.PrimarySourceKey(), "malformed Markdown")
		}
		rendered = "<div>" + rendered + "</div>"
		var xmlParsed interface{}
		err = xml.Unmarshal([]byte(rendered), &xmlParsed)
		if err != nil {
			switch xmlErr := err.(type) {
			case *xml.SyntaxError:
				c.errorf(f.PrimarySourceKey(), "malformed Markdown: %s", xmlErr.Msg)
			default:
				c.errorf(f.PrimarySourceKey(), "malformed Markdown: %s", err.Error())
			}
		}

		c.compilePosition(attrs, f, obj)
	case "annotation":
		c.compileAnnotation(attrs, f)
	case "width", "height":
		dst := &attrs.WidthAttr
		if keyword == "height" {
			dst = &attrs.HeightAttr
		}
		if _, null := scalar.(*d2ast.Null); null {
			*dst = nil
			return
		}
		value := scalar.ScalarString()
		if strings.EqualFold(value, "fit") {
			if attrs != &obj.Attributes {
				if !c.isImplicitPrimary(f) {
					c.errorf(scalar, "%s: fit can only be used on a grid cell", keyword)
				}
				return
			}
			value = "fit"
		} else if _, err := strconv.Atoi(value); err != nil {
			c.errorf(scalar, "non-integer %s %#v: %s", keyword, value, err)
			return
		}
		dimension := &d2graph.Scalar{Value: value, MapKey: f.PrimarySourceKey()}
		c.markImplicitScalar(dimension, c.isImplicitPrimary(f))
		*dst = dimension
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
		attrs.Top = &d2graph.Scalar{Value: scalar.ScalarString(), MapKey: f.PrimarySourceKey(),
			TweenOffset: f.Primary().TweenOffset, TweenedPin: f.Primary().NumericTween}
		c.markImplicitScalar(attrs.Top, c.isImplicitPrimary(f))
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
		attrs.Left = &d2graph.Scalar{Value: scalar.ScalarString(), MapKey: f.PrimarySourceKey(),
			TweenOffset: f.Primary().TweenOffset, TweenedPin: f.Primary().NumericTween}
		c.markImplicitScalar(attrs.Left, c.isImplicitPrimary(f))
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
		attrs.Link.MapKey = f.PrimarySourceKey()
		c.markImplicitScalar(attrs.Link, c.isImplicitPrimary(f))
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
		attrs.Direction.MapKey = f.PrimarySourceKey()
		c.setImplicitDirection(attrs, c.isImplicitPrimary(f))
	case "constraint":
		if _, ok := scalar.(d2ast.String); !ok {
			c.errorf(f.PrimarySourceKey(), "constraint value must be a string")
			return
		}
		attrs.Constraint = append(attrs.Constraint, c.compileConstraint(scalar))
		c.setImplicitConstraint(attrs, c.isImplicitPrimary(f))
	case "grid-rows", "grid-columns", "grid-gap", "vertical-gap", "horizontal-gap":
		c.compileGridAttribute(attrs, f, keyword, c.inClass())
	case "class":
		attrs.Classes = append(attrs.Classes, scalar.ScalarString())
	case "classes":
	}

	c.validateLinkText(attrs, scalar)
}

func (c *compiler) validateLinkText(attrs *d2graph.Attributes, scalar d2ast.Node) {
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
		c.compileStyleFieldInit(targets[0], f, keyword)
		err := targets[0].Apply(keyword, value)
		if err != nil {
			c.errorf(scalar, err.Error())
			return
		}
		for _, styles := range targets[1:] {
			c.compileStyleFieldInit(styles, f, keyword)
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
			implicit := c.isImplicitPrimary(ff)
			set := &d2graph.Scalar{MapKey: ff.PrimarySourceKey()}
			targets[0].FillPatternColor = set
			c.markImplicitScalar(set, implicit)
			if err := targets[0].Apply("fill-pattern.color", scalar.ScalarString()); err != nil {
				c.errorf(scalar, err.Error())
				continue
			}
			for _, styles := range targets[1:] {
				s := &d2graph.Scalar{MapKey: ff.PrimarySourceKey()}
				styles.FillPatternColor = s
				c.markImplicitScalar(s, implicit)
				_ = styles.Apply("fill-pattern.color", scalar.ScalarString())
			}
		}
	}
}

func (c *compiler) compileStyleFieldInit(styles *d2graph.Style, f *d2ir.Field, keyword string) {
	key := f.PrimarySourceKey()
	implicit := c.isImplicitPrimary(f)
	var set *d2graph.Scalar
	switch keyword {
	case "opacity":
		set = &d2graph.Scalar{MapKey: key}
		styles.Opacity = set
	case "stroke":
		set = &d2graph.Scalar{MapKey: key}
		styles.Stroke = set
	case "fill":
		set = &d2graph.Scalar{MapKey: key}
		styles.Fill = set
	case "fill-pattern":
		set = &d2graph.Scalar{MapKey: key}
		styles.FillPattern = set
	case "stroke-width":
		set = &d2graph.Scalar{MapKey: key, TweenOffset: f.Primary().TweenOffset}
		styles.StrokeWidth = set
	case "stroke-dash":
		set = &d2graph.Scalar{MapKey: key}
		styles.StrokeDash = set
	case "border-radius":
		set = &d2graph.Scalar{MapKey: key}
		styles.BorderRadius = set
	case "shadow":
		set = &d2graph.Scalar{MapKey: key}
		styles.Shadow = set
	case "3d":
		set = &d2graph.Scalar{MapKey: key}
		styles.ThreeDee = set
	case "multiple":
		set = &d2graph.Scalar{MapKey: key}
		styles.Multiple = set
	case "font":
		set = &d2graph.Scalar{MapKey: key}
		styles.Font = set
	case "font-size":
		set = &d2graph.Scalar{MapKey: key}
		styles.FontSize = set
	case "font-color":
		set = &d2graph.Scalar{MapKey: key}
		styles.FontColor = set
	case "animated":
		set = &d2graph.Scalar{MapKey: key}
		styles.Animated = set
	case "bold":
		set = &d2graph.Scalar{MapKey: key}
		styles.Bold = set
	case "italic":
		set = &d2graph.Scalar{MapKey: key}
		styles.Italic = set
	case "underline":
		set = &d2graph.Scalar{MapKey: key}
		styles.Underline = set
	case "filled":
		set = &d2graph.Scalar{MapKey: key}
		styles.Filled = set
	case "double-border":
		set = &d2graph.Scalar{MapKey: key}
		styles.DoubleBorder = set
	case "text-transform":
		set = &d2graph.Scalar{MapKey: key}
		styles.TextTransform = set
	}
	c.markImplicitScalar(set, implicit)
}

func (c *compiler) compileEdge(obj *d2graph.Object, e *d2ir.Edge) {
	if c.stopped() {
		return
	}
	var edge *d2graph.Edge
	var err error
	if e.ID.HasEdgeEndpoint() {
		edge, err = c.connectBranch(obj, e)
	} else {
		edge, err = obj.Connect(e.ID.SrcPath, e.ID.DstPath, e.ID.SrcArrow, e.ID.DstArrow, "")
	}
	if err != nil {
		c.errorf(e.References[0].AST(), err.Error())
		return
	}
	if edge == nil {
		return
	}
	if e.SequenceKey == nil {
		keepSourceAddress(obj, e, edge, c.connections != nil)
		if c.connections != nil && !edge.IsBranch() {
			c.registerConnection(obj, e.ID, edge)
		}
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
	for i, er := range e.References {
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
		// Qualified endpoints can share a frame deeper than the lexical
		// scope. Use their original common path so this also works between
		// spans of a hoisted actor. Never widen a parent-relative reference.
		if key := e.SequenceKey; key != nil && key.Key != nil &&
			i == edge.SequenceDeclarationIndex && obj != r.ScopeObj {
			owner := c.sequenceScopes[sequencePathKey(key.Key.IDA())]
			frame := obj.Graph.Root.EnsureChild(owner)
			if (frame.IsSequenceDiagramGroup() || frame.IsSequenceDiagramBranch()) && frame.IsDescendantOf(r.ScopeObj) {
				r.ScopeObj = frame
			}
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
					if err := d2ir.ReserveClassApplication(c.ctx, classMap); err != nil {
						c.fatalErr = err
						c.endClass(classMap)
						return
					}
					c.compileEdgeMap(edge, classMap)
					c.endClass(classMap)
					m = m.WithoutClassOverrides(classMap)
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

func (c *compiler) compileVerticalGap(attrs *d2graph.Attributes, f *d2ir.Field, edge *d2graph.Edge) {
	scalar := f.Primary().Value
	value := scalar.ScalarString()
	v, err := strconv.Atoi(value)
	if err != nil {
		c.errorf(scalar, "non-integer vertical-gap %#v: %s", value, err)
		return
	}
	// Height can come from a later field, a class, or an indexed edit. Check
	// the final height and the next item together on the resolved timeline.
	if v < 0 && (edge == nil || edge.Src.SequenceTimelineOwner() == nil ||
		edge.Src.SequenceTimelineOwner() != edge.Dst.SequenceTimelineOwner()) {
		c.errorf(scalar, "vertical-gap must be a non-negative integer: %#v", value)
		return
	}
	attrs.VerticalGap = &d2graph.Scalar{Value: value, MapKey: f.LastPrimaryKey()}
}

func (c *compiler) compileEdgeField(edge *d2graph.Edge, f *d2ir.Field) {
	keyword := d2ast.Keyword(f.Name)
	_, isStyleReserved := d2ast.StyleKeywords[keyword]
	if isStyleReserved {
		c.errorf(f.LastRef().AST(), "%v must be style.%v", f.Name.ScalarString(), f.Name.ScalarString())
		return
	}
	if keyword == "vertical-gap" && f.Primary() != nil {
		c.compileVerticalGap(&edge.Attributes, f, edge)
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
				if c.isImplicitField(f2) {
					continue
				}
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

// styleShape returns the shape whose styles obj takes. shape: hierarchy only
// switches on layered layout: a shape with it is drawn as a rectangle, and the
// diagram as the board, which has no shape.
func styleShape(obj *d2graph.Object) string {
	if !strings.EqualFold(obj.Shape.Value, d2target.ShapeHierarchy) {
		return obj.Shape.Value
	}
	if obj.Parent == nil {
		return ""
	}
	return d2target.ShapeRectangle
}

func (c *compiler) validateKeys(obj *d2graph.Object, m *d2ir.Map) {
	switch obj.Shape.Value {
	case d2target.ShapeCircle, d2target.ShapeSquare:
		if obj.WidthAttr != nil && obj.HeightAttr != nil && obj.WidthAttr.Value != obj.HeightAttr.Value {
			widthImplicit := c.isImplicitScalar(obj.WidthAttr)
			heightImplicit := c.isImplicitScalar(obj.HeightAttr)
			if widthImplicit || heightImplicit {
				if widthImplicit {
					obj.WidthAttr = nil
				}
				if heightImplicit {
					obj.HeightAttr = nil
				}
			}
		}
	}
	styled := styleShape(obj)
	if obj.Style.ThreeDee != nil &&
		!strings.EqualFold(styled, d2target.ShapeSquare) &&
		!strings.EqualFold(styled, d2target.ShapeRectangle) &&
		!strings.EqualFold(styled, d2target.ShapeHexagon) {
		if c.isImplicitScalar(obj.Style.ThreeDee) {
			obj.Style.ThreeDee = nil
		} else {
			c.errorf(obj.Style.ThreeDee.MapKey, `key "3d" can only be applied to squares, rectangles, and hexagons`)
		}
	}
	if obj.Style.DoubleBorder != nil && styled != "" &&
		!strings.EqualFold(styled, d2target.ShapeSquare) &&
		!strings.EqualFold(styled, d2target.ShapeRectangle) &&
		!strings.EqualFold(styled, d2target.ShapeCircle) &&
		!strings.EqualFold(styled, d2target.ShapeOval) {
		if c.isImplicitScalar(obj.Style.DoubleBorder) {
			obj.Style.DoubleBorder = nil
		} else {
			c.errorf(obj.Style.DoubleBorder.MapKey, `key "double-border" can only be applied to squares, rectangles, circles, ovals`)
		}
	}
	if len(obj.Constraint) > 0 && !strings.EqualFold(obj.Shape.Value, d2target.ShapeSQLTable) && c.isImplicitConstraint(&obj.Attributes) {
		obj.Constraint = nil
	}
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
			checkEqual := (keyword == "width" || keyword == "height") && obj.WidthAttr != nil && obj.HeightAttr != nil
			if checkEqual && obj.WidthAttr.Value != obj.HeightAttr.Value {
				c.errorf(f.PrimarySourceKey(), "width and height must be equal for %s shapes", obj.Shape.Value)
			}
		}

		switch keyword {
		case "shape":
			in := d2target.IsShape(obj.Shape.Value)
			_, arrowheadIn := d2target.Arrowheads[obj.Shape.Value]
			if !in && arrowheadIn {
				c.errorf(f.PrimarySourceKey(), fmt.Sprintf(`invalid shape, can only set "%s" for arrowheads`, obj.Shape.Value))
			}
		case "constraint":
			if !strings.EqualFold(obj.Shape.Value, d2target.ShapeSQLTable) {
				if c.isImplicitConstraint(&obj.Attributes) ||
					(f.Primary() != nil && f.PrimaryImplicit()) ||
					(f.Primary() == nil && f.Composite != nil && f.CompositeImplicit()) ||
					f.Implicit() {
					obj.Constraint = nil
				} else {
					c.errorf(fieldErrorNode(f), `"constraint" keyword can only be used in "sql-table" shapes`)
				}
			}
		}
		return
	}

	if strings.EqualFold(obj.Shape.Value, d2target.ShapeImage) && obj.OuterSequenceDiagram() == nil {
		if f.ImplicitNonInherited() {
			return
		}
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
				if c.isImplicitLabel(&obj.Attributes) {
					if prev, ok := c.explicitLabelVals[&obj.Attributes]; ok && strings.TrimSpace(prev) != "" {
						obj.Label.Value = prev
						continue
					}
					if strings.TrimSpace(obj.IDVal) != "" {
						obj.Label.Value = obj.IDVal
						continue
					}
				}
				c.errorf(obj.Label.MapKey, "shape text must have a non-empty label")
			}
		} else if strings.EqualFold(obj.Shape.Value, d2target.ShapeSQLTable) {
			if strings.Contains(obj.Label.Value, "\n") {
				if c.isImplicitLabel(&obj.Attributes) {
					if prev, ok := c.explicitLabelVals[&obj.Attributes]; ok && !strings.Contains(prev, "\n") {
						obj.Label.Value = prev
					} else if !strings.Contains(obj.IDVal, "\n") {
						obj.Label.Value = obj.IDVal
					} else {
						obj.Label.Value = strings.ReplaceAll(obj.Label.Value, "\n", " ")
					}
					continue
				}
				c.errorf(obj.Label.MapKey, "shape sql-table cannot have newlines in label")
			}
		}
	}
}

func (c *compiler) validateNear(g *d2graph.Graph) {
	// Drop invalid implicit constant nears on nested shapes first so sibling
	// near checks do not observe a stale constant near on their target.
	for _, obj := range g.Objects {
		if obj.NearKey == nil || obj.Parent == g.Root || !c.isImplicitNear(&obj.Attributes) {
			continue
		}
		if _, isKey := obj.NearTarget(); !isKey {
			if _, isConst := d2ast.NearConstants[d2graph.Key(obj.NearKey)[0]]; isConst {
				obj.NearKey = nil
			}
		}
	}
	for _, obj := range g.Objects {
		if c.stopped() {
			return
		}
		if obj.NearKey != nil {
			nearObj, isKey := obj.NearTarget()
			_, isConst := d2ast.NearConstants[d2graph.Key(obj.NearKey)[0]]
			if isKey {
				if nearObj.Port != nil {
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "near cannot target a port, use its parent shape")
					}
					continue
				}
				// Doesn't make sense to set near to an ancestor or descendant
				nearIsAncestor := false
				for curr := obj; curr != nil; curr = curr.Parent {
					if curr == nearObj {
						nearIsAncestor = true
						break
					}
				}
				if nearIsAncestor {
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "near keys cannot be set to an ancestor")
					}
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
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "near keys cannot be set to an descendant")
					}
					continue
				}
				if nearObj.OuterSequenceDiagram() != nil {
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "near keys cannot be set to an object within sequence diagrams")
					}
					continue
				}
				if nearObj.NearKey != nil {
					_, nearObjNearIsConst := d2ast.NearConstants[d2graph.Key(nearObj.NearKey)[0]]
					if nearObjNearIsConst {
						if c.isImplicitNear(&obj.Attributes) {
							obj.NearKey = nil
						} else if c.isImplicitNear(&nearObj.Attributes) {
							nearObj.NearKey = nil
						} else {
							c.errorf(obj.NearKey, "near keys cannot be set to an object with a constant near key")
						}
						continue
					}
				}
				if nearObj.ClosestGridCell() != nil {
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "near keys cannot be set to descendants of special objects, like grid cells")
					}
					continue
				}
				if nearObj.OuterSequenceDiagram() != nil {
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "near keys cannot be set to descendants of special objects, like sequence diagram actors")
					}
					continue
				}
			} else if isConst {
				if obj.Parent != g.Root {
					if c.isImplicitNear(&obj.Attributes) {
						obj.NearKey = nil
					} else {
						c.errorf(obj.NearKey, "constant near keys can only be set on root level shapes")
					}
					continue
				}
			} else {
				if c.isImplicitNear(&obj.Attributes) {
					obj.NearKey = nil
				} else {
					c.errorf(obj.NearKey, "near key %#v must be the absolute path to a shape or one of the following constants: %s", d2format.Format(obj.NearKey), strings.Join(d2ast.NearConstantsArray, ", "))
				}
				continue
			}
		}
	}

	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		if edge.Src.IsConstantNear() && edge.Dst.IsDescendantOf(edge.Src) {
			if c.isImplicitNear(&edge.Src.Attributes) {
				edge.Src.NearKey = nil
			} else {
				c.errorf(edge.GetAstEdge(), "edge from constant near %#v cannot enter itself", edge.Src.AbsID())
			}
			continue
		}
		if edge.Dst.IsConstantNear() && edge.Src.IsDescendantOf(edge.Dst) {
			if c.isImplicitNear(&edge.Dst.Attributes) {
				edge.Dst.NearKey = nil
			} else {
				c.errorf(edge.GetAstEdge(), "edge from constant near %#v cannot enter itself", edge.Dst.AbsID())
			}
			continue
		}
	}

}

func (c *compiler) validatePositionsCompatibility(g *d2graph.Graph) {
	for _, o := range g.Objects {
		if c.stopped() {
			return
		}
		if o.Parent == nil {
			continue
		}
		inHierarchy := o.Parent.IsHierarchical()
		seqDiagram := o.OuterSequenceDiagram()
		inGrid := o.Parent.IsGridDiagram()
		if o.Parent.IsCycle() && o.NearKey != nil {
			if !c.isImplicitNear(&o.Attributes) {
				c.errorf(o.NearKey, `near cannot be used on a direct child of a cycle layout`)
			}
			o.NearKey = nil
		}
		if !inHierarchy && !o.Parent.IsCycle() && seqDiagram == nil && !inGrid {
			continue
		}
		for _, field := range []**d2graph.Scalar{&o.Top, &o.Left} {
			if c.stopped() {
				return
			}
			pos := *field
			if pos == nil {
				continue
			}
			if c.isImplicitScalar(pos) {
				*field = nil
				continue
			}
			if o.Parent.IsCycle() {
				c.errorf(pos.MapKey, "position keywords cannot be used with cycle layout")
			}
			if inHierarchy {
				if o.Parent.Layout != nil {
					c.errorf(pos.MapKey, "position keywords cannot be used with hierarchical layout")
				} else {
					c.errorf(pos.MapKey, `position keywords cannot be used with shape "hierarchy"`)
				}
			}
			if seqDiagram != nil {
				c.errorf(pos.MapKey, "position keywords cannot be used inside shape %q", seqDiagram.Shape.Value)
			}
			if inGrid {
				c.errorf(pos.MapKey, `position keywords cannot be used with grids`)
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
			if c.isImplicitScalar(pos) {
				edge.IconPosition = nil
			} else {
				c.errorf(pos.MapKey, "connection icon.near must be a position on the connection, such as center-center or outside-top-center")
			}
		}
	}
}

func (c *compiler) validateEdges(g *d2graph.Graph) {
	for _, edge := range g.Edges {
		if c.stopped() {
			return
		}
		if edge.IsBranch() && (edge.Src.OuterSequenceDiagram() != nil || edge.Dst.OuterSequenceDiagram() != nil) {
			c.errorf(edge.GetAstEdge(), sequenceBranchError)
			continue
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
				if c.warn != nil && link.MapKey != nil && (c.authored == nil || (c.boardRoot != nil && c.authored[link.MapKey] != nil)) {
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
	if key := link.MapKey; key != nil && c.warn != nil && !c.isImplicitScalar(link) && !c.validBoardLinks[key] && (c.authored == nil || c.directKey(key)) {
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

	f = configMap.GetField(d2ast.FlatUnquotedString("title"))
	if f != nil && f.Primary() != nil {
		config.Title = f.Primary().Value.ScalarString()
	}

	f = configMap.GetField(d2ast.FlatUnquotedString("description"))
	if f != nil && f.Primary() != nil {
		config.Description = f.Primary().Value.ScalarString()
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
		if f.Primary() == nil {
			err.Errors = append(err.Errors, d2parser.Errorf(fieldErrorNode(f), "theme override %q needs a color", f.Name.ScalarString()).(d2ast.Error))
			continue
		}
		value := f.Primary().Value.ScalarString()
		switch strings.ToUpper(f.Name.ScalarString()) {
		case "N1":
			themeOverrides.N1 = &value
		case "N2":
			themeOverrides.N2 = &value
		case "N3":
			themeOverrides.N3 = &value
		case "N4":
			themeOverrides.N4 = &value
		case "N5":
			themeOverrides.N5 = &value
		case "N6":
			themeOverrides.N6 = &value
		case "N7":
			themeOverrides.N7 = &value
		case "B1":
			themeOverrides.B1 = &value
		case "B2":
			themeOverrides.B2 = &value
		case "B3":
			themeOverrides.B3 = &value
		case "B4":
			themeOverrides.B4 = &value
		case "B5":
			themeOverrides.B5 = &value
		case "B6":
			themeOverrides.B6 = &value
		case "AA2":
			themeOverrides.AA2 = &value
		case "AA4":
			themeOverrides.AA4 = &value
		case "AA5":
			themeOverrides.AA5 = &value
		case "AB4":
			themeOverrides.AB4 = &value
		case "AB5":
			themeOverrides.AB5 = &value
		default:
			err.Errors = append(err.Errors, d2parser.Errorf(fieldErrorNode(f), `"%s" is not a valid theme code`, f.Name.ScalarString()).(d2ast.Error))
			continue FOR
		}
		if !go2.Contains(color.NamedColors, strings.ToLower(value)) && !color.ColorHexRegex.MatchString(value) {
			err.Errors = append(err.Errors, d2parser.Errorf(fieldErrorNode(f), `expected "%s" to be a valid named color ("orange") or a hex code ("#f0ff3a")`, f.Name.ScalarString()).(d2ast.Error))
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
