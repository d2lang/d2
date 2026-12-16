package d2lib

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/boardpath"
	"github.com/d2lang/d2/internal/d2layoutfeatures"
	"github.com/d2lang/d2/internal/d2layouts"
	"github.com/d2lang/d2/internal/d2layouts/d2ports"
	d2sequence2 "github.com/d2lang/d2/internal/d2layouts/d2sequence2"
	"github.com/d2lang/d2/internal/d2renderers/appendixplan"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/textmeasure"
	"github.com/d2lang/util-go/go2"
)

// SequenceAppendix describes the footnotes that will be printed after
// layout, so width diagnostics include only rows visible in that export.
type SequenceAppendix struct {
	// Enabled defaults to vars.d2-config.force-appendix.
	Enabled *bool
	// Native exports include connection metadata as well as shape badges.
	Native bool
}

type CompileOptions struct {
	UTF16Pos bool
	// Logger receives optional diagnostic logs during compilation and layout.
	// When nil and ctx has no logger attached, internal logging is silent.
	Logger *slog.Logger
	// SequenceWidth is a preferred maximum width in unscaled pixels, including
	// padding, for standalone v2 sequences. Nil keeps natural message and note widths.
	// An unachievable width produces a warning and leaves all text legible.
	SequenceWidth    *int64
	SequenceAppendix SequenceAppendix
	// SequenceTarget names one board being exported alone. When that board is
	// a v2 sequence, it gets standalone padding and width fitting. An empty
	// slice selects the root. Nil keeps the shared policy for board sets.
	// Compile still returns the whole document for Diagram.GetBoard.
	SequenceTarget []string
	// AnimateDuration overrides the root animate-duration, in milliseconds.
	AnimateDuration *int64
	// AnimateTweens controls sampling of scenario and step transitions. Nil follows
	// the root animate-interval. False compiles only the authored endpoints.
	AnimateTweens *bool
	// MaxVariableExpansion bounds work added by variable substitutions and the
	// automatic copies they induce. With zero, imports and class applications
	// have a separate default allowance. A positive value sets one shared limit.
	MaxVariableExpansion int64
	// MaxGlobExpansion bounds work performed by glob matching and
	// materialization. Zero uses the secure compiler default. Explicit source
	// fields are not counted as materialization work.
	MaxGlobExpansion int64
	// MaxEdgeExpansion bounds distinct edge-segment and endpoint combinations
	// considered by edge globs. Zero uses the secure compiler default. Explicit
	// edges do not consume this budget.
	MaxEdgeExpansion int64
	// MaxEdgeExpansionWork bounds all endpoint-pair examinations performed by
	// edge globs, including lazy replays. Zero uses the secure compiler default.
	MaxEdgeExpansionWork int64
	// FS is the file system used for resolving imports in the D2 text. Nil
	// disables imports. Callers that accept untrusted input should prefer a
	// filesystem constrained to the intended import root; lib/localfile provides
	// rooted and explicit unrestricted host-filesystem policies.
	FS            fs.FS
	MeasuredTexts []*d2target.MText
	// Ruler measures text during layout. When nil and MeasuredTexts is empty,
	// Compile automatically creates a default Ruler.
	Ruler          *textmeasure.Ruler
	RouterResolver func(engine string) (d2graph.RouteEdges, error)
	// LayoutFunc specifies a single layout engine function directly. When set
	// and LayoutResolver is nil, Compile uses LayoutFunc for all boards.
	LayoutFunc     d2graph.LayoutGraph
	LayoutResolver func(engine string) (d2graph.LayoutGraph, error)

	// LayoutReuse allows scenarios and steps whose layout inputs are unchanged
	// (or differ only in endpoint labels, via union-reserved endpoint bounds)
	// to reuse the geometry of their base board. Callers should enable this only
	// when LayoutResolver and RouterResolver return a stable built-in ELK
	// or TALA configuration for the duration of Compile. It is disabled by
	// default so custom resolvers retain their existing per-board behavior.
	LayoutReuse bool

	// LayoutCache also allows an editor to reuse recent TALA layouts between
	// calls to Compile. Requires LayoutReuse and the same built-in layout
	// and router settings for the lifetime of the cache.
	LayoutCache *LayoutCache

	// LayoutContinuations supplies optional refinements for related boards,
	// keyed by lowercase layout engine name. Independent layers start fresh.
	LayoutContinuations map[string]d2graph.LayoutContinuation
	// LayoutTweens supplies optional interstitial placement after both authored
	// boards have completed the ordinary layout and continuation pipeline.
	LayoutTweens map[string]d2graph.LayoutTween

	// Layout overrides vars.d2-config.layout-engine. Without a custom resolver,
	// Compile supports TALA (the default) and ELK.
	Layout *string

	// ThemeID, DarkThemeID, Sketch, ThemeOverrides, DarkThemeOverrides, Pad,
	// Scale, Center, Title, Description, AnimateProgress, and
	// AnimateProgressColor override the corresponding vars.d2-config settings
	// and are recorded on diagram.Config so downstream renderers (d2svg,
	// d2raster, etc.) inherit them automatically.
	ThemeID              *int64
	DarkThemeID          *int64
	Sketch               *bool
	ThemeOverrides       *d2target.ThemeOverrides
	DarkThemeOverrides   *d2target.ThemeOverrides
	Pad                  *int64
	Scale                *float64
	Center               *bool
	Title                string
	Description          string
	AnimateProgress      *bool
	AnimateProgressColor string

	// FontFamily controls the font family used for all texts that are not the following:
	// - code
	// - latex
	// - pre-measured (web setting)
	// TODO maybe some will want to configure code font too, but that's much lower priority
	FontFamily *d2fonts.FontFamily

	// MonoFontFamily controls the font family used for code/mono texts
	MonoFontFamily *d2fonts.FontFamily

	InputPath string
}

func Parse(ctx context.Context, input string, compileOpts *CompileOptions) (*d2ast.Map, error) {
	if compileOpts == nil {
		compileOpts = &CompileOptions{}
	}

	ast, err := d2parser.ParseContext(ctx, compileOpts.InputPath, strings.NewReader(input), &d2parser.ParseOptions{
		UTF16Pos: compileOpts.UTF16Pos,
	})
	return ast, err
}

func Compile(ctx context.Context, input string, compileOpts *CompileOptions) (*d2target.Diagram, *d2graph.Graph, error) {
	return compileInput(ctx, input, compileOpts)
}

func compileInput(ctx context.Context, input string, compileOpts *CompileOptions) (*d2target.Diagram, *d2graph.Graph, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if compileOpts == nil {
		compileOpts = &CompileOptions{}
	}
	// Resolving the layout or ruler for this diagram must not change defaults
	// for the next diagram compiled with the same options.
	local := *compileOpts
	compileOpts = &local
	if compileOpts.SequenceWidth != nil && *compileOpts.SequenceWidth <= 0 {
		return nil, nil, errors.New("sequenceWidth must be positive")
	}
	if compileOpts.Logger != nil {
		ctx = log.With(ctx, compileOpts.Logger)
	}
	if compileOpts.Ruler == nil && len(compileOpts.MeasuredTexts) == 0 {
		ruler, err := textmeasure.NewRuler()
		if err != nil {
			return nil, nil, err
		}
		compileOpts.Ruler = ruler
	}

	if err := d2target.ValidateAnimateProgressColor(compileOpts.AnimateProgressColor); err != nil {
		return nil, nil, fmt.Errorf("animateProgressColor: %w", err)
	}
	g, config, err := d2compiler.Compile(compileOpts.InputPath, strings.NewReader(input), &d2compiler.CompileOptions{
		Context:              ctx,
		UTF16Pos:             compileOpts.UTF16Pos,
		AnimateTweens:        compileOpts.AnimateTweens,
		AnimateDuration:      compileOpts.AnimateDuration,
		MaxVariableExpansion: compileOpts.MaxVariableExpansion,
		MaxGlobExpansion:     compileOpts.MaxGlobExpansion,
		MaxEdgeExpansion:     compileOpts.MaxEdgeExpansion,
		MaxEdgeExpansionWork: compileOpts.MaxEdgeExpansionWork,
		FS:                   compileOpts.FS,
	})
	if err != nil {
		return nil, nil, err
	}

	if config == nil {
		config = &d2target.Config{}
	}
	// One engine handles the entire board set. Honor forced modes even
	// when the only declaration is inside a container or a later board.
	if mode := forcedTALAMode(g); mode != "" {
		engine := compileOpts.Layout
		if engine == nil {
			engine = config.LayoutEngine
		}
		if engine == nil {
			compileOpts.Layout = go2.Pointer("tala")
		} else if strings.EqualFold(*engine, "dagre") || strings.EqualFold(*engine, "elk") {
			return nil, nil, fmt.Errorf("layout: %s requires TALA, but %q was selected. Remove the engine setting or use tala", mode, *engine)
		}
	}
	applyCompileConfig(config, compileOpts)
	if compileOpts.LayoutFunc == nil && compileOpts.LayoutResolver == nil {
		// Resolve once, including for empty diagrams which never call a layout.
		layout, err := builtinLayout(*compileOpts.Layout)
		if err != nil {
			return nil, nil, err
		}
		// The library owns feature validation only when it selects the engine.
		// A custom resolver may implement additional placement constraints.
		if strings.EqualFold(*compileOpts.Layout, "elk") {
			if err := checkELKBoards(g); err != nil {
				return nil, nil, err
			}
		}
		compileOpts.LayoutFunc = layout
		if strings.EqualFold(*compileOpts.Layout, "tala") {
			if compileOpts.RouterResolver == nil {
				compileOpts.RouterResolver = func(string) (d2graph.RouteEdges, error) { return d2talalayout.RouteEdges, nil }
			}
			if compileOpts.LayoutContinuations == nil {
				compileOpts.LayoutContinuations = map[string]d2graph.LayoutContinuation{"tala": d2talalayout.ContinueBoard}
			}
			if compileOpts.LayoutTweens == nil {
				compileOpts.LayoutTweens = map[string]d2graph.LayoutTween{"tala": d2talalayout.TweenResize}
			}
		}
	}
	// Resolve this once, before layout, so every renderer and language binding
	// inherits the same margin. A board set keeps a common canvas policy.
	sequence := standaloneSequence(g, compileOpts.SequenceTarget)
	if config.Pad == nil && sequence != nil {
		config.Pad = go2.Pointer(int64(24))
	}
	if config.Data != nil {
		applyGraphData(g, config.Data)
	}

	// Layout replaces authored endpoints and adds synthetic lifelines.
	var reading string
	if sequence != nil && strings.TrimSpace(config.Title) != "" && strings.TrimSpace(config.Description) == "" {
		reading = sequenceDescription(sequence)
	}
	boards := boardCompiler{
		sequence:     sequence,
		tweenPlanned: make(map[*d2target.Diagram]bool),
		prepared:     make(map[*d2graph.Graph]bool),
	}
	var base boardLayoutBase
	if compileOpts.LayoutCache != nil && compileOpts.LayoutReuse && compileOpts.Layout != nil && strings.EqualFold(*compileOpts.Layout, "tala") &&
		g.IsWholeLayout() && len(g.Layers) == 0 && len(g.Steps) == 0 && len(g.Scenarios) == 0 && len(g.TweenFrames) == 0 {
		base.cache = compileOpts.LayoutCache
	}
	d, _, err := boards.compileBoard(ctx, g, compileOpts, config, base, false)
	animated := config.AnimateInterval != nil && *config.AnimateInterval > 0
	if compileOpts.AnimateTweens != nil {
		animated = *compileOpts.AnimateTweens
	}
	if err == nil && animated && d != nil {
		duration := 0
		if config.AnimateDuration != nil {
			duration = int(*config.AnimateDuration)
		}
		// Annotations change on every step without changing the diagram under
		// them. Plan the diagram's own transitions without them, then draw them.
		annotations := liftAnnotations(d)
		if duration > 0 {
			tala := compileOpts.Layout != nil && strings.EqualFold(*compileOpts.Layout, "tala")
			if err := sampleBoardTransitionsWithPlanned(ctx, d, g, duration, d2target.MaxRenderTargetBoards, *config.Sketch, tala, boards.tweenPlanned); err != nil {
				return nil, nil, err
			}
		}
		if err := sampleAnnotations(ctx, d, annotations, duration, d2target.MaxRenderTargetBoards); err != nil {
			return nil, nil, err
		}
		alignCaptions(d)
		shareCanvas(d)
	}
	if selected := boards.renderedSequence; err == nil && selected != nil {
		// Go callers may render the selected child directly after GetBoard.
		selected.Config = config
		selected.SequenceDescription = reading
		if compileOpts.SequenceWidth != nil {
			actual, widthErr := d2svg.CanvasWidth(selected, *config.Pad)
			if widthErr != nil {
				return nil, nil, widthErr
			}
			appendix := compileOpts.SequenceAppendix
			enabled := config.ResolveForceAppendix(appendix.Enabled)
			notes, widthErr := appendixplan.FitSequence(selected, *compileOpts.SequenceWidth, *config.Pad, enabled != nil && *enabled, appendix.Native, compileOpts.Ruler)
			if widthErr != nil {
				return nil, nil, widthErr
			}
			actual = max(actual, notes)
			if actual > *compileOpts.SequenceWidth {
				r := sequence.BoardRange
				if key := sequence.Root.Shape.MapKey; sequence == g && key != nil {
					r = key.Range
				}
				d2compiler.ReportWarning(ctx, d2ast.Error{
					Code: "sequence-width-overflow", Range: r,
					Message: fmt.Sprintf("sequence diagram needs %d px including padding to keep labels legible (requested %d px)", actual, *compileOpts.SequenceWidth),
				})
			}
		}
	}
	if d != nil {
		d.Config = config
	}
	return d, g, err
}

func standaloneSequence(g *d2graph.Graph, path []string) *d2graph.Graph {
	if path != nil {
		g, _ = boardpath.Resolve(g, path, func(b *d2graph.Graph) (string, []*d2graph.Graph, []*d2graph.Graph, []*d2graph.Graph) {
			return b.Name, b.Layers, b.Scenarios, b.Steps
		})
	} else if len(g.Layers) != 0 || len(g.Scenarios) != 0 || len(g.Steps) != 0 {
		return nil
	}
	if g == nil || !g.Root.IsSequenceDiagramV2() {
		return nil
	}
	return g
}

func forcedTALAMode(g *d2graph.Graph) string {
	requiresTALA := func(l *d2graph.Scalar) bool {
		if l == nil {
			return false
		}
		switch l.Value {
		case d2target.LayoutHierarchical, d2target.LayoutOrthogonal, d2target.LayoutCycle:
			return true
		}
		return false
	}
	if requiresTALA(g.Root.Layout) {
		return g.Root.Layout.Value
	}
	for _, obj := range g.Objects {
		if requiresTALA(obj.Layout) {
			return obj.Layout.Value
		}
	}
	for _, boards := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps, g.TweenFrames} {
		for _, board := range boards {
			if mode := forcedTALAMode(board); mode != "" {
				return mode
			}
		}
	}
	return ""
}

func applyGraphData(g *d2graph.Graph, data map[string]interface{}) {
	if g == nil {
		return
	}
	g.Data = cloneGraphData(data)
	for _, boards := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps, g.TweenFrames} {
		for _, board := range boards {
			applyGraphData(board, data)
		}
	}
}

func cloneGraphData(data map[string]interface{}) map[string]interface{} {
	if data == nil {
		return nil
	}
	clone := make(map[string]interface{}, len(data))
	for key, value := range data {
		clone[key] = cloneGraphDataValue(value)
	}
	return clone
}

func cloneGraphDataValue(value interface{}) interface{} {
	switch value := value.(type) {
	case map[string]interface{}:
		return cloneGraphData(value)
	case []interface{}:
		clone := make([]interface{}, len(value))
		for i, entry := range value {
			clone[i] = cloneGraphDataValue(entry)
		}
		return clone
	default:
		return value
	}
}

type boardCompiler struct {
	sequence         *d2graph.Graph
	renderedSequence *d2target.Diagram
	tweenPlanned     map[*d2target.Diagram]bool
	prepared         map[*d2graph.Graph]bool
}

// Scenarios keep their parent's coordinate frame even as their paint moves
// between alternatives. Steps can carry layout forward through their samples.
type boardLayoutBase struct {
	cache          *LayoutCache // Only set on the root of an independent single-board compile.
	graph          *d2graph.Graph
	tweenFrom      *d2graph.Graph // Playback predecessor of g.TweenFrames.
	geometry       *layoutGeometry
	remainingSteps []*d2graph.Graph // Subsequent sibling steps for union endpoint-label lookahead.
	cumulative     bool
}

// looksLikeResizeTween checks cheaply before running layout on interstitial
// samples whether (start, end) is an automatic leaf resize that LayoutTweens
// can place directly from the two held layouts, avoiding N wasted full layouts.
func looksLikeResizeTween(start, end *d2graph.Graph) bool {
	if start == nil || end == nil || start.Root == nil || end.Root == nil || start.Root == end.Root ||
		len(end.TweenFrames) == 0 || len(end.TweenFrames) > d2target.MaxTweenFrames ||
		!start.IsWholeLayout() || !end.IsWholeLayout() ||
		start.Root.Direction.Value != end.Root.Direction.Value ||
		len(start.Objects) == 0 || len(start.Objects) > 256 || len(start.Edges) > 256 ||
		len(start.Objects) != len(end.Objects) || len(start.Edges) != len(end.Edges) ||
		start.Root.Top != nil || start.Root.Left != nil || end.Root.Top != nil || end.Root.Left != nil ||
		start.Root.IsGridDiagram() || start.Root.IsSequenceDiagram() ||
		end.Root.IsGridDiagram() || end.Root.IsSequenceDiagram() ||
		start.Legend != nil || end.Legend != nil {
		return false
	}
	byID := make(map[string]*d2graph.Object, len(start.Objects))
	for _, o := range start.Objects {
		if o.Top != nil || o.Left != nil || o.IsGridDiagram() || o.IsSequenceDiagram() || o.Is3D() || o.IsMultiple() {
			return false
		}
		byID[o.AbsID()] = o
	}
	resized := false
	for _, b := range end.Objects {
		if b.Top != nil || b.Left != nil || b.IsGridDiagram() || b.IsSequenceDiagram() || b.Is3D() || b.IsMultiple() {
			return false
		}
		a := byID[b.AbsID()]
		if a == nil || a.IsContainer() != b.IsContainer() {
			return false
		}
		wChanged := (a.WidthAttr == nil) != (b.WidthAttr == nil) || a.WidthAttr != nil && a.WidthAttr.Value != b.WidthAttr.Value
		hChanged := (a.HeightAttr == nil) != (b.HeightAttr == nil) || a.HeightAttr != nil && a.HeightAttr.Value != b.HeightAttr.Value
		if wChanged || hChanged {
			if b.IsContainer() {
				return false
			}
			resized = true
		}
	}
	return resized
}

func (boards *boardCompiler) compileBoard(ctx context.Context, g *d2graph.Graph, compileOpts *CompileOptions, config *d2target.Config, base boardLayoutBase, captureForCaller bool) (*d2target.Diagram, *layoutGeometry, error) {
	prepareGraph := func(board *d2graph.Graph) error {
		if boards.prepared[board] {
			return nil
		}
		if err := board.ApplyTheme(*config.ThemeID); err != nil {
			return err
		}
		if len(board.Objects) > 0 {
			if err := board.SetDimensions(compileOpts.MeasuredTexts, compileOpts.Ruler, compileOpts.FontFamily, compileOpts.MonoFontFamily); err != nil {
				return err
			}
		}
		boards.prepared[board] = true
		return nil
	}

	var adjust d2graph.LayoutContinuation
	var tween d2graph.LayoutTween
	if compileOpts.Layout != nil {
		key := strings.ToLower(*compileOpts.Layout)
		adjust = compileOpts.LayoutContinuations[key]
		tween = compileOpts.LayoutTweens[key]
	}
	// A whole-graph adjustment cannot move individual ports independently
	// of their owners. Exact geometry replay still keeps both together.
	if (base.graph != nil || base.tweenFrom != nil) && (d2ports.NeedsProjection(g) || d2ports.NeedsProjection(base.graph) || d2ports.NeedsProjection(base.tweenFrom)) {
		adjust, tween = nil, nil
	}
	// When a layout tween planner can generate interstitial geometry directly
	// from the two held layouts, skip laying out the N interstitial samples
	// upfront and only fall back to ordinary per-sample layout if it declines.
	deferSamples := tween != nil && base.tweenFrom != nil && len(g.TweenFrames) > 0 && looksLikeResizeTween(base.tweenFrom, g)

	// Without a continuation, identical layout inputs can reuse any sample's
	// geometry. With one, a scenario's samples must all start at its parent.
	reuseSamples := base.cumulative || adjust == nil
	var frames []*d2target.Diagram
	transitionContinuous := true
	compileSamples := func(sampleBase *boardLayoutBase) error {
		frames = make([]*d2target.Diagram, 0, len(g.TweenFrames))
		transitionContinuous = true
		var sampleRemainingSteps []*d2graph.Graph
		if reuseSamples && len(g.TweenFrames) > 0 {
			sampleRemainingSteps = make([]*d2graph.Graph, 0, len(g.TweenFrames)+1+len(sampleBase.remainingSteps))
			sampleRemainingSteps = append(sampleRemainingSteps, g.TweenFrames...)
			sampleRemainingSteps = append(sampleRemainingSteps, g)
			sampleRemainingSteps = append(sampleRemainingSteps, sampleBase.remainingSteps...)
		}
		for i, sample := range g.TweenFrames {
			if err := ctx.Err(); err != nil {
				return err
			}
			sampleCallBase := *sampleBase
			if len(sampleRemainingSteps) > 0 {
				sampleCallBase.remainingSteps = sampleRemainingSteps[i+1:]
			} else {
				sampleCallBase.remainingSteps = nil
			}
			frame, sampleGeom, err := boards.compileBoard(ctx, sample, compileOpts, config, sampleCallBase, reuseSamples)
			if err != nil {
				return err
			}
			frames = append(frames, frame)
			transitionContinuous = transitionContinuous && frame.LayoutContinuity
			if sampleBase.cumulative {
				sampleBase.graph = sample
			}
			if reuseSamples {
				sampleBase.geometry = sampleGeom
			}
		}
		return nil
	}
	if !deferSamples {
		if err := compileSamples(&base); err != nil {
			return nil, nil, err
		}
	}

	if err := prepareGraph(g); err != nil {
		return nil, nil, err
	}

	var geometry *layoutGeometry
	var continuity bool
	if len(g.Objects) > 0 {
		needsGeometry := compileOpts.LayoutReuse && (base.geometry != nil || captureForCaller || len(g.Scenarios) > 0 || len(g.Steps) > 0 || len(base.remainingSteps) > 0)
		var exactSig, unionSig layoutInputSignature
		engine := ""
		if compileOpts.Layout != nil {
			engine = *compileOpts.Layout
		}
		reusable, allowUnion := false, false
		if needsGeometry {
			var err error
			exactSig, reusable, err = newLayoutInputSignature(g, engine, false)
			if err != nil {
				return nil, nil, err
			}
			if reusable {
				unionSig, allowUnion, err = newLayoutInputSignature(g, engine, true)
				if err != nil {
					return nil, nil, err
				}
			}
		}
		// A built-in layout may surface context cancellation at the start of
		// every board. Do not let geometry replay bypass that error path.
		reused := ctx.Err() == nil && reusable && compileOpts.LayoutReuse && base.geometry.apply(g, exactSig, unionSig)
		var reservation *endpointLabelReservation
		var reservedEndpoints []endpointLabelBounds
		usedUnionReservation := false
		if !reused {
			if allowUnion && ctx.Err() == nil {
				var err error
				reservation, reservedEndpoints, usedUnionReservation, err = reserveUnionEndpointLabels(ctx, g, base.remainingSteps, engine, unionSig, prepareGraph)
				if err != nil {
					return nil, nil, err
				}
			}
			coreLayout, err := getLayout(compileOpts)
			if err != nil {
				reservation.restore()
				return nil, nil, err
			}
			edgeRouter, err := getEdgeRouter(compileOpts)
			if err != nil {
				reservation.restore()
				return nil, nil, err
			}
			graphInfo := d2layouts.NestedGraphInfo(g.Root)
			graphInfo.LayoutEngine = engine
			if compileOpts.SequenceWidth != nil && boards.sequence == g {
				graphInfo.SequenceWidth = &d2sequence2.FitOptions{
					Width: *compileOpts.SequenceWidth, Pad: *config.Pad,
					MeasuredTexts: compileOpts.MeasuredTexts, Ruler: compileOpts.Ruler,
					FontFamily: compileOpts.FontFamily, MonoFontFamily: compileOpts.MonoFontFamily,
				}
			}
			layout := func(ctx context.Context, board *d2graph.Graph) error {
				return d2layouts.LayoutNested(ctx, board, graphInfo, coreLayout, edgeRouter)
			}
			if base.cache != nil {
				if d2ports.NeedsProjection(g) {
					// Each projected scope is a different graph. Replay the
					// original board with its placed ports and routed wires.
					layout = base.cache.wrap(g, layout)
				} else {
					coreLayout = base.cache.wrap(g, coreLayout)
				}
			}
			err = layout(ctx, g)
			if err != nil {
				reservation.restore()
				return nil, nil, err
			}
		}
		if base.graph != nil && adjust != nil {
			var err error
			continuity, err = adjust(ctx, base.graph, g)
			if err != nil {
				reservation.restore()
				return nil, nil, err
			}
		}
		reservation.restore()
		if reusable && (captureForCaller || len(g.Scenarios) > 0 || len(g.Steps) > 0 || len(base.remainingSteps) > 0) {
			if reused {
				geometry = base.geometry
			} else if usedUnionReservation {
				geometry = captureLayoutGeometry(g, unionSig, true, reservedEndpoints)
			} else {
				geometry = captureLayoutGeometry(g, exactSig, false, nil)
			}
		}
	}

	d, err := d2exporter.Export(ctx, g, compileOpts.FontFamily, compileOpts.MonoFontFamily)
	if err != nil {
		return nil, nil, err
	}

	if g == boards.sequence {
		boards.renderedSequence = d
	}

	if tween != nil && base.tweenFrom != nil && len(g.TweenFrames) > 0 {
		if deferSamples {
			for _, sample := range g.TweenFrames {
				if err := ctx.Err(); err != nil {
					return nil, nil, err
				}
				if err := prepareGraph(sample); err != nil {
					return nil, nil, err
				}
			}
		}
		changed, err := tween(ctx, base.tweenFrom, g)
		if err != nil {
			return nil, nil, err
		}
		if changed {
			frames = make([]*d2target.Diagram, 0, len(g.TweenFrames))
			for _, sample := range g.TweenFrames {
				if err := ctx.Err(); err != nil {
					return nil, nil, err
				}
				frame, err := d2exporter.Export(ctx, sample, compileOpts.FontFamily, compileOpts.MonoFontFamily)
				if err != nil {
					return nil, nil, err
				}
				frames = append(frames, frame)
			}
			transitionContinuous = true
			boards.tweenPlanned[d] = true
		} else if deferSamples {
			fallbackBase := base
			if err := compileSamples(&fallbackBase); err != nil {
				return nil, nil, err
			}
		}
	}

	// The endpoint is related to its authored predecessor only if every
	// sampled hop, including the final hop to the endpoint, kept that frame.
	d.LayoutContinuity = continuity && transitionContinuous
	d.TweenFrames = frames
	d.TweenDurationMS = g.TweenDurationMS

	for _, l := range g.Layers {
		// Layers are independent boards rather than overlays of their parent, so
		// retain their existing always-layout behavior.
		ld, _, err := boards.compileBoard(ctx, l, compileOpts, config, boardLayoutBase{}, false)
		if err != nil {
			return nil, nil, err
		}
		d.Layers = append(d.Layers, ld)
	}
	scenarioFrom := g
	for _, l := range g.Scenarios {
		scenarioBase := boardLayoutBase{graph: g, tweenFrom: scenarioFrom, geometry: geometry}
		ld, _, err := boards.compileBoard(ctx, l, compileOpts, config, scenarioBase, false)
		if err != nil {
			return nil, nil, err
		}
		d.Scenarios = append(d.Scenarios, ld)
		if len(l.Layers) != 0 || len(l.Scenarios) != 0 || len(l.Steps) != 0 {
			scenarioFrom = nil
		} else if !ld.IsFolderOnly {
			scenarioFrom = l
		}
	}
	childBase := boardLayoutBase{graph: g, tweenFrom: g, geometry: geometry, cumulative: true}
	for i, l := range g.Steps {
		childBase.remainingSteps = g.Steps[i+1:]
		ld, stepGeometry, err := boards.compileBoard(ctx, l, compileOpts, config, childBase, i+1 < len(g.Steps))
		if err != nil {
			return nil, nil, err
		}
		matchBoardIconStreams(childBase.graph, l, ld, false)
		d.Steps = append(d.Steps, ld)
		childBase.graph, childBase.tweenFrom, childBase.geometry = l, l, stepGeometry
	}
	return d, geometry, nil
}

func checkELKBoards(g *d2graph.Graph) error {
	if err := d2layoutfeatures.Check("elk", g); err != nil {
		return err
	}
	for _, children := range [][]*d2graph.Graph{g.Layers, g.Scenarios, g.Steps} {
		for _, child := range children {
			if err := checkELKBoards(child); err != nil {
				return fmt.Errorf("board %q: %w", child.Name, err)
			}
		}
	}
	return nil
}

func builtinLayout(name string) (d2graph.LayoutGraph, error) {
	switch strings.ToLower(name) {
	case "tala":
		return d2talalayout.DefaultLayout, nil
	case "elk":
		return builtinELKLayout()
	case "dagre":
		return nil, errors.New(d2layoutfeatures.RemovedDagreMessage)
	default:
		return nil, fmt.Errorf("unknown layout engine %q; use tala or elk, or supply CompileOptions.LayoutResolver", name)
	}
}

func getLayout(opts *CompileOptions) (d2graph.LayoutGraph, error) {
	name := d2target.DefaultLayoutEngine
	if opts.Layout != nil {
		name = *opts.Layout
	}
	if opts.LayoutResolver != nil {
		return opts.LayoutResolver(name)
	}
	if opts.LayoutFunc != nil {
		return opts.LayoutFunc, nil
	}
	return builtinLayout(name)
}

func getEdgeRouter(opts *CompileOptions) (d2graph.RouteEdges, error) {
	if opts.Layout != nil && opts.RouterResolver != nil {
		router, err := opts.RouterResolver(*opts.Layout)
		if err != nil {
			return nil, err
		}
		if router != nil {
			return router, nil
		}
	}
	return d2layouts.DefaultRouter, nil
}

// applyCompileConfig merges explicit CompileOptions overrides over vars.d2-config
// and applies compile defaults so diagram.Config reflects the resolved appearance.
func applyCompileConfig(config *d2target.Config, compileOpts *CompileOptions) {
	if compileOpts.Layout == nil {
		compileOpts.Layout = config.LayoutEngine
	}
	if compileOpts.Layout == nil {
		compileOpts.Layout = go2.Pointer(d2target.DefaultLayoutEngine)
	}
	config.LayoutEngine = compileOpts.Layout

	if compileOpts.ThemeID != nil {
		config.ThemeID = compileOpts.ThemeID
	}
	if config.ThemeID == nil {
		config.ThemeID = &d2themescatalog.NeutralDefault.ID
	}
	if compileOpts.DarkThemeID != nil {
		config.DarkThemeID = compileOpts.DarkThemeID
	}
	if compileOpts.Sketch != nil {
		config.Sketch = compileOpts.Sketch
	}
	if config.Sketch == nil {
		config.Sketch = go2.Pointer(false)
	}
	if *config.Sketch && compileOpts.FontFamily == nil {
		compileOpts.FontFamily = go2.Pointer(d2fonts.HandDrawn)
	}
	if compileOpts.AnimateProgress != nil {
		config.AnimateProgress = compileOpts.AnimateProgress
	}
	config.AnimateProgressColor = config.ResolveAnimateProgressColor(compileOpts.AnimateProgressColor)
	if compileOpts.Pad != nil {
		config.Pad = compileOpts.Pad
	}
	if compileOpts.Scale != nil {
		config.Scale = compileOpts.Scale
	}
	if compileOpts.Center != nil {
		config.Center = compileOpts.Center
	}
	config.Title = config.ResolveTitle(compileOpts.Title)
	config.Description = config.ResolveDescription(compileOpts.Description)
	if compileOpts.ThemeOverrides != nil {
		config.ThemeOverrides = compileOpts.ThemeOverrides
	}
	if compileOpts.DarkThemeOverrides != nil {
		config.DarkThemeOverrides = compileOpts.DarkThemeOverrides
	}
}
