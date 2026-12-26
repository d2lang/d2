// Package d2scenebuild converts D2's typed export model into the immutable
// scene consumed by d2raster.
package d2scenebuild

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/d2lang/d2/internal/d2renderers/borderplan"
	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	libcolor "github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2renderers/appendixplan"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2svgimport"
	"github.com/d2lang/d2/internal/d2renderers/fontface"
	"github.com/d2lang/d2/internal/imageasset"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

const DefaultPadding = 100

type AssetOptions struct {
	// Resolver owns bounded image loading for this scene build.
	// [imageasset.ErrUnavailable] substitutes the built-in missing-image
	// placeholder; every other error aborts the build.
	Resolver        *imageasset.Resolver
	SVGImportLimits d2svgimport.Limits
	SVGImportBudget SVGImportBudget

	// When supplied, Build records the image sources for which this board used
	// the built-in placeholder. Supply a fresh map for each board preview.
	UnavailableImages map[string]struct{}

	// OnUnavailableImage receives the resolver error once for each distinct
	// source replaced by the built-in placeholder.
	OnUnavailableImage func(error)
}

// SVGImportBudget is a document-wide ceiling on parse and emitted-scene work
// across all distinct imported SVG assets. SVGImportLimits independently
// bounds the transient parse/compile work of each asset.
type SVGImportBudget struct {
	MaxSourceBytes          int
	MaxElements             int
	MaxAttributes           int
	MaxAttributeBytes       int
	MaxPathCommands         int
	MaxTransformFunctions   int
	MaxDeclaredResources    int
	MaxExpandedUseInstances int
}

// LinkBudget is a document-wide ceiling on link/tooltip metadata and, when
// Appendix is enabled, its corresponding static badges and row strings.
// Callers rendering a diagram that contains such metadata must provide
// positive limits; diagrams without metadata require no link budget.
type LinkBudget struct {
	MaxRegions     int
	MaxStringBytes int
}

// FontFallbackOptions bounds all primary/custom and resolved fallback font
// assets retained by the scene. The resolver performs the explicit I/O phase
// for code points absent from D2's configured fonts; d2raster never receives
// it and performs no filesystem discovery while painting.
type FontFallbackOptions struct {
	Resolver          d2fonts.FallbackResolver
	MaxAssets         int
	MaxBytes          int64
	MaxRunesPerText   int
	MaxTotalRunes     int
	MaxCoverageChecks int64
	// MaxFontFacesPerText, MaxShapingRuns, and MaxShapedGlyphs bound the
	// pure-Go shaping pass that materializes renderer-independent Glyphs after
	// fallback resolution. Zero selects bounded defaults.
	MaxFontFacesPerText int
	MaxShapingRuns      int
	MaxShapedGlyphs     int
}

// SketchBudget is a document-wide ceiling on structured rough-go output.
// MaxOperationSets and MaxOperations bound the generated intermediate work;
// MaxPathCommands independently bounds the typed scene geometry retained by
// the document. Callers enabling Sketch for paintable sketch geometry must
// provide positive limits.
type SketchBudget struct {
	MaxOperationSets int
	MaxOperations    int
	MaxPathCommands  int
}

// Options configures scene construction. Scale changes the logical output
// dimensions, while the raster device scale is supplied to d2raster
// separately.
type Options struct {
	// MinimumBounds is the unpadded world-space viewport shared by animation frames.
	MinimumBounds *image.Rectangle
	// ShapeTranslations contains absolute translations of each shape's integer
	// geometry during a continuous sampled step.
	ShapeTranslations map[string]d2scene.Track
	Pad               *int64
	Scale             *float64
	Center            *bool
	ThemeID           *int64
	ThemeOverrides    *d2target.ThemeOverrides
	Background        string
	// MaxNodes and MaxPathCommands enable an early, target-level admission
	// guard when positive. The guard rejects only when the target already
	// proves that the eventual scene must exceed a downstream renderer limit;
	// d2raster remains responsible for exact accounting of expanded geometry.
	MaxNodes        int
	MaxPathCommands int
	Sketch          bool
	SketchBudget    SketchBudget
	LinkBudget      LinkBudget
	// Appendix paints the numbered tooltip/link badges and static appendix
	// rows used by PNG, GIF, PDF, and PPTX exports. Interactive SVG callers
	// leave it false and retain typed metadata without static footnotes. Its
	// work is bounded by LinkBudget.
	Appendix bool

	// Assets configures the explicit, bounded I/O phase for image and
	// icon sources. Build stores only immutable bytes or imported vector scene
	// nodes in the returned document; d2raster never receives this resolver.
	Assets *AssetOptions
	Fonts  *FontFallbackOptions
}

type builder struct {
	ctx                     context.Context
	diagram                 *d2target.Diagram
	options                 Options
	theme                   d2themes.Theme
	assets                  map[d2scene.AssetID]d2scene.Asset
	assetIDs                map[[32]byte]d2scene.AssetID
	sourceAssetIDs          map[string]d2scene.AssetID
	latexAssets             map[latexAssetKey]latexAsset
	markdownRuler           *textmeasure.Ruler
	markdownRulerErr        error
	svgSourceBytes          int
	svgElements             int
	svgAttributes           int
	svgAttributeBytes       int
	svgCommands             int
	svgTransforms           int
	svgDeclaredResources    int
	svgExpandedUseInstances int
	sketchOperationSets     int
	sketchOperations        int
	sketchPathCommands      int
	sketchStreakPatterns    map[string]d2scene.PatternPaint
	sketchStreakCommands    []d2scene.PathCommand
	idToShape               map[string]d2target.Shape
	// connectionMask is shared by every connection geometry node so every route
	// and marker is cut beneath every connection label and ordinary shape border
	// label.
	connectionMask      *d2scene.Mask
	movingLabelMasks    map[string]*d2scene.Mask
	links               []d2scene.LinkRegion
	linkBytes           int
	appendixMarkers     map[int]appendixplan.Numbers
	appendixItems       []appendixItem
	appendixMessages    appendixplan.MessageIndex
	appendixStringBytes int
	fontRunes           int
	fontCoverageChecks  int64
	fontShapeRuns       int
	fontGlyphs          int
	fontFaces           map[d2scene.AssetID]*fontface.ParsedFace
	codeTokens          codeTokenBudget
}

// Build preflights diagram features and returns a fully resolved, network-free
// scene. It never emits a partial scene on error.
func Build(ctx context.Context, diagram *d2target.Diagram, options Options) (*d2scene.Document, error) {
	if diagram == nil {
		return nil, fmt.Errorf("scene: nil diagram")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if options.Scale != nil && (!finite(*options.Scale) || *options.Scale <= 0) {
		return nil, invalidField("options", "scale", *options.Scale, "must be finite and greater than zero")
	}
	if err := d2target.ValidateBackground(diagram.Config.ResolveBackground(options.Background)); err != nil {
		return nil, fmt.Errorf("scene: background: %w", err)
	}
	if options.MaxNodes < 0 {
		return nil, invalidField("options", "maxNodes", options.MaxNodes, "must be non-negative")
	}
	if options.MaxPathCommands < 0 {
		return nil, invalidField("options", "maxPathCommands", options.MaxPathCommands, "must be non-negative")
	}
	if options.Sketch {
		if err := validateSketchBudget(options.SketchBudget); err != nil {
			return nil, err
		}
	}
	if len(diagram.Layers) != 0 || len(diagram.Scenarios) != 0 || len(diagram.Steps) != 0 {
		return nil, unsupported("diagram", "nested boards in a single scene")
	}

	themeID := d2themescatalog.NeutralDefault.ID
	if options.ThemeID != nil {
		themeID = *options.ThemeID
	}
	theme := d2themescatalog.Find(themeID)
	if theme == (d2themes.Theme{}) {
		return nil, fmt.Errorf("scene: unknown theme %d", themeID)
	}
	theme.ApplyOverrides(options.ThemeOverrides)
	if err := admitSceneWork(ctx, diagram, options); err != nil {
		return nil, err
	}
	diagram = diagram.WithIconLabelInsets()

	b := &builder{
		ctx:            ctx,
		diagram:        diagram,
		options:        options,
		theme:          theme,
		assets:         make(map[d2scene.AssetID]d2scene.Asset),
		assetIDs:       make(map[[32]byte]d2scene.AssetID),
		sourceAssetIDs: make(map[string]d2scene.AssetID),
		latexAssets:    make(map[latexAssetKey]latexAsset),
		idToShape:      make(map[string]d2target.Shape, len(diagram.Shapes)),
		fontFaces:      make(map[d2scene.AssetID]*fontface.ParsedFace),
		codeTokens:     newCodeTokenBudget(options.MaxNodes),
	}
	for _, targetShape := range diagram.Shapes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.idToShape[targetShape.ID] = targetShape
	}

	if err := b.preflight(); err != nil {
		return nil, err
	}
	if err := b.preflightAssets(); err != nil {
		return nil, err
	}
	document, err := b.buildDocument()
	if err != nil {
		return nil, err
	}
	return document, nil
}

// Every built document has a root and background; every target shape has a
// group; and every connection has both a group and route node. Checking that
// allocation-free lower bound, together with each route's minimum command
// count, keeps giant targets out of the shape index and the later diagramObject
// allocation/sort. More elaborate scene features are deliberately left to
// d2raster's exact traversal.
func admitSceneWork(ctx context.Context, diagram *d2target.Diagram, options Options) error {
	if options.MaxNodes > 0 {
		remaining := options.MaxNodes
		for _, count := range [...]int{2, len(diagram.Shapes), len(diagram.Connections), len(diagram.Connections)} {
			if count > remaining {
				return fmt.Errorf("scene: node count exceeds limit %d", options.MaxNodes)
			}
			remaining -= count
		}
	}
	if options.MaxPathCommands == 0 {
		return nil
	}
	remaining := options.MaxPathCommands
	for connectionIndex := range diagram.Connections {
		if err := ctx.Err(); err != nil {
			return err
		}
		connection := &diagram.Connections[connectionIndex]
		// Leave malformed route structure to the detailed preflight below. A
		// valid straight route emits at least one command per point; a valid
		// cubic route emits one move plus one command per three controls.
		if len(connection.Route) < 2 || connection.IsCurve && (len(connection.Route)-1)%3 != 0 {
			continue
		}
		commands := len(connection.Route)
		if connection.IsCurve {
			commands = 1 + (len(connection.Route)-1)/3
		}
		if commands > remaining {
			return fmt.Errorf("scene: path command count exceeds limit %d", options.MaxPathCommands)
		}
		remaining -= commands
	}
	return nil
}

func (b *builder) preflight() error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	root := b.diagram.Root
	if err := validateShapeNumbers("root", root); err != nil {
		return err
	}
	if err := validateFillPattern("root", root.FillPattern); err != nil {
		return err
	}
	if _, err := b.paint(root.FillPatternColor, "root fill pattern color"); err != nil {
		return err
	}
	if root.ThreeDee {
		return unsupported("root", "3d effect")
	}
	if root.Multiple {
		return unsupported("root", "multiple effect")
	}
	if root.Shadow || root.Animated || root.Blend {
		return unsupported("root", "effect")
	}
	if root.Link != "" || root.Tooltip != "" || root.PrettyLink != "" || root.TooltipPosition != "" {
		return unsupported("root", "link/tooltip metadata")
	}
	for _, targetShape := range b.diagram.Shapes {
		if err := b.preflightShape(targetShape); err != nil {
			return err
		}
	}
	for _, connection := range b.diagram.Connections {
		if err := b.preflightConnection(connection); err != nil {
			return err
		}
	}
	if err := b.preflightLegend(); err != nil {
		return err
	}
	if err := b.preflightAppendix(); err != nil {
		return err
	}
	return b.compileLinkRegions()
}

func (b *builder) preflightShape(targetShape d2target.Shape) error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	object := fmt.Sprintf("shape %q", targetShape.ID)
	if err := validateShapeNumbers(object, targetShape); err != nil {
		return err
	}
	if err := validateFillPattern(object, targetShape.FillPattern); err != nil {
		return err
	}
	if _, err := b.paint(targetShape.FillPatternColor, object+" fill pattern color"); err != nil {
		return err
	}
	if err := validateShapeEffects(object, targetShape); err != nil {
		return err
	}
	if targetShape.Type == d2target.ShapeImage && targetShape.Icon == nil {
		return invalidField(object, "icon", nil, "must identify an image source for an image shape")
	}
	// Keep every source-independent layout error ahead of preflightAssets. A
	// malformed target must not trigger local file or network reads merely
	// because it also carries an icon.
	if targetShape.Opacity != 0 {
		switch targetShape.Type {
		case d2target.ShapeClass, d2target.ShapeSQLTable:
			if err := validateStructuredShape(targetShape); err != nil {
				return err
			}
		case d2target.ShapeCode:
			if err := validateCodeShape(targetShape); err != nil {
				return err
			}
		}
		if targetShape.Icon != nil && targetShape.Type != d2target.ShapeImage {
			position := label.FromString(targetShape.IconPosition)
			if !position.IsShapePosition() && !targetShape.HasSequenceTitleIcon() {
				return invalidField(object, "iconPosition", targetShape.IconPosition, "must identify a supported icon position")
			}
		}
	}
	if shapeAssetIsEmitted(targetShape) && (b.options.Assets == nil || b.options.Assets.Resolver == nil) {
		return unsupported(object, "image/icon asset without a configured resolver")
	}
	if targetShape.TooltipPosition != "" {
		if targetShape.Tooltip == "" {
			return invalidField(object, "tooltipPosition", targetShape.TooltipPosition, "requires a non-empty tooltip")
		}
		if err := validateMarkdownLabel(object+" positioned tooltip", targetShape.Tooltip, d2fonts.FONT_SIZE_M, 1, 1); err != nil {
			return err
		}
	}
	if targetShape.Language != "" {
		switch targetShape.Language {
		case "latex":
			if targetShape.Type == d2target.ShapeCode || targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable {
				return unsupported(object, "label language latex on a structured or code shape")
			}
			if err := b.validateLatexInput(object, targetShape.Label); err != nil {
				return err
			}
			if err := b.validateLatexImportOptions(object); err != nil {
				return err
			}
		case "markdown":
			if targetShape.Type == d2target.ShapeCode || targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable {
				return unsupported(object, "label language markdown on a structured or code shape")
			}
			if err := validateMarkdownLabel(object, targetShape.Label, targetShape.FontSize, targetShape.LabelWidth, targetShape.LabelHeight); err != nil {
				return err
			}
		default:
			if targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable {
				return unsupported(object, "label language "+targetShape.Language+" on a structured shape")
			}
			if err := validateCodeText(object, targetShape.Text); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *builder) preflightConnection(connection d2target.Connection) error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	object := fmt.Sprintf("connection %q", connection.ID)
	if err := connection.ValidateIconMotion(object); err != nil {
		return err
	}
	if schedule := connection.IconSchedule; schedule != nil && int64(schedule.FilmMS) > math.MaxInt64/int64(time.Millisecond) {
		return invalidField(object, "iconSchedule.filmMS", schedule.FilmMS, "must fit the native playback clock")
	}
	if err := validateConnectionNumbers(object, connection); err != nil {
		return err
	}
	if len(connection.Route) < 2 {
		return invalidField(object, "route", len(connection.Route), "must contain at least two points")
	}
	if connection.IsCurve && (len(connection.Route)-1)%3 != 0 {
		return invalidField(object, "route", len(connection.Route), "must contain 1+3n points for a cubic connection")
	}
	for i, point := range connection.Route {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		field := fmt.Sprintf("route[%d]", i)
		if point == nil {
			return fmt.Errorf("scene: %s field %q must not be nil", object, field)
		}
		if !finite(point.X) {
			return invalidField(object, field+".x", point.X, "must be finite")
		}
		if !finite(point.Y) {
			return invalidField(object, field+".y", point.Y, "must be finite")
		}
		if err := validateRouteCoordinate(object, field+".x", point.X, connection.StrokeWidth); err != nil {
			return err
		}
		if err := validateRouteCoordinate(object, field+".y", point.Y, connection.StrokeWidth); err != nil {
			return err
		}
		if i > 0 {
			previous := connection.Route[i-1]
			dx, dy := point.X-previous.X, point.Y-previous.Y
			if !finite(dx) || !finite(dy) || !finite(geo.NewVector(dx, dy).Length()) {
				return invalidField(object, fmt.Sprintf("route[%d:%d]", i-1, i), nil, "must have a finite segment length")
			}
		}
	}
	if connection.SrcArrow != d2target.NoArrowhead && connection.Route[0].VectorTo(connection.Route[1]).Length() == 0 {
		return invalidField(object, "route", nil, "must have a non-zero source arrowhead tangent")
	}
	last := len(connection.Route) - 1
	if connection.DstArrow != d2target.NoArrowhead && connection.Route[last-1].VectorTo(connection.Route[last]).Length() == 0 {
		return invalidField(object, "route", nil, "must have a non-zero destination arrowhead tangent")
	}
	if connection.Animated {
		if err := validateAnimatedConnection(object, connection); err != nil {
			return err
		}
	}
	if connection.HasLabel() {
		position := label.FromString(connection.LabelPosition)
		if !position.IsEdgePosition() {
			return invalidField(object, "labelPosition", connection.LabelPosition, "must identify a connection label position")
		}
		zeroMarkdownViewport := connection.Language == "markdown" && (connection.LabelWidth == 0 || connection.LabelHeight == 0)
		if connection.Language != "latex" && connection.FontSize <= 0 && !zeroMarkdownViewport {
			return invalidField(object, "fontSize", connection.FontSize, "must be positive for a connection with a label")
		}
		if connection.Language != "markdown" && (connection.LabelWidth <= 0 || connection.LabelHeight <= 0) {
			return invalidField(object, "labelDimensions", fmt.Sprintf("%dx%d", connection.LabelWidth, connection.LabelHeight), "must be positive for a connection with a label")
		}
	}
	if connection.HasStaticIcon() {
		if !connection.HasLabel() && !label.FromString(connection.IconPosition).IsEdgePosition() {
			return invalidField(object, "iconPosition", connection.IconPosition, "must identify a connection icon position")
		}
		topLeft := connection.GetIconPosition()
		if topLeft == nil || !finite(topLeft.X) || !finite(topLeft.Y) {
			return invalidField(object, "iconPosition", connection.IconPosition, "must resolve to a finite point on the route")
		}
	}
	if connection.Icon != nil && (b.options.Assets == nil || b.options.Assets.Resolver == nil) {
		return unsupported(object, "icon asset without a configured resolver")
	}
	for _, endpoint := range []struct {
		name string
		text *d2target.Text
	}{{name: "srcLabel", text: connection.SrcLabel}, {name: "dstLabel", text: connection.DstLabel}} {
		arrowLabel := endpoint.text
		if err := arrowLabel.ValidateEndpointLabelPosition(object + "." + endpoint.name); err != nil {
			return err
		}
		if arrowLabel == nil || arrowLabel.Label == "" {
			continue
		}
		fontSize := arrowLabel.FontSize
		if fontSize <= 0 {
			fontSize = connection.FontSize
		}
		if fontSize <= 0 {
			return invalidField(object, "fontSize", fontSize, "must be positive for an arrowhead label")
		}
		if arrowLabel.LabelWidth <= 0 || arrowLabel.LabelHeight <= 0 {
			return invalidField(object, endpoint.name+"Dimensions", fmt.Sprintf("%dx%d", arrowLabel.LabelWidth, arrowLabel.LabelHeight), "must be positive for an arrowhead label")
		}
	}
	if connection.Language == "latex" {
		if err := b.validateLatexInput(object, connection.Label); err != nil {
			return err
		}
		if err := b.validateLatexImportOptions(object); err != nil {
			return err
		}
	} else if connection.Language == "markdown" {
		if err := validateMarkdownLabel(object, connection.Label, connection.FontSize, connection.LabelWidth, connection.LabelHeight); err != nil {
			return err
		}
	} else if connection.Language != "" {
		if err := validateCodeText(object, connection.Text); err != nil {
			return err
		}
	}
	for _, arrowhead := range []d2target.Arrowhead{connection.SrcArrow, connection.DstArrow} {
		switch arrowhead {
		case d2target.NoArrowhead,
			d2target.ArrowArrowhead,
			d2target.TriangleArrowhead,
			d2target.UnfilledTriangleArrowhead,
			d2target.LineArrowhead,
			d2target.FilledDiamondArrowhead,
			d2target.DiamondArrowhead,
			d2target.FilledCircleArrowhead,
			d2target.CircleArrowhead,
			d2target.CrossArrowhead,
			d2target.FilledBoxArrowhead,
			d2target.BoxArrowhead,
			d2target.CfOne,
			d2target.CfMany,
			d2target.CfOneRequired,
			d2target.CfManyRequired:
		default:
			return unsupported(object, "arrowhead "+string(arrowhead))
		}
	}
	return nil
}

func (b *builder) buildDocument() (*d2scene.Document, error) {
	diagramTL, diagramBR := b.diagram.BoundingBox()
	tl, br := b.visualBoundingBox()
	if b.options.Appendix {
		// On-shape badges are part of the base viewbox before the appendix block
		// is appended.
		tl, br = diagramTL, diagramBR
	}
	if err := b.ctx.Err(); err != nil {
		return nil, err
	}
	// Legend placement uses the unfiltered diagram bounds. visualBoundingBox
	// removes appendix-only metadata because scenes do not paint those icons.
	if bounds := b.options.MinimumBounds; bounds != nil {
		tl.X, tl.Y = min(tl.X, bounds.Min.X), min(tl.Y, bounds.Min.Y)
		br.X, br.Y = max(br.X, bounds.Max.X), max(br.Y, bounds.Max.Y)
		// Keep the legend and appendix anchored to the shared diagram as cells move.
		diagramTL.X, diagramTL.Y = min(diagramTL.X, bounds.Min.X), min(diagramTL.Y, bounds.Min.Y)
		diagramBR.X, diagramBR.Y = max(diagramBR.X, bounds.Max.X), max(diagramBR.Y, bounds.Max.Y)
	}
	legendLayout, err := b.measureLegend(diagramTL, diagramBR)
	if err != nil {
		return nil, err
	}
	pad := int64(DefaultPadding)
	if b.options.Pad != nil {
		pad = *b.options.Pad
	}
	left, top, width, height, err := dimensions(tl, br, pad)
	if err != nil {
		return nil, err
	}
	left, top, width, height, err = legendLayout.expandViewBox(left, top, width, height, pad)
	if err != nil {
		return nil, err
	}

	strokePadding := int(math.Ceil(b.diagram.Root.StrokeWidth / 2))
	backgroundLeft, backgroundTop, backgroundWidth, backgroundHeight, ok := expandDimensions(left, top, width, height, strokePadding)
	if !ok {
		return nil, invalidPaddingError(pad)
	}
	canvasFill := b.diagram.CanvasFill(b.options.Background)
	rootFill, err := b.paint(libcolor.GradientForBox(canvasFill, float64(backgroundWidth), float64(backgroundHeight)), "root fill")
	if err != nil {
		return nil, err
	}
	rootStroke, err := b.stroke(libcolor.GradientForBox(b.diagram.Root.Stroke, float64(backgroundWidth), float64(backgroundHeight)), b.diagram.Root.StrokeWidth, b.diagram.Root.StrokeDash, d2scene.CapButt, d2scene.JoinMiter, "root stroke")
	if err != nil {
		return nil, err
	}
	left, top, width, height, ok = expandDimensions(backgroundLeft, backgroundTop, backgroundWidth, backgroundHeight, strokePadding)
	if !ok || width < 0 || height < 0 {
		return nil, invalidPaddingError(pad)
	}
	rootPattern, err := b.builtinPatternWithColor(b.diagram.Root.FillPattern, b.diagram.Root.FillPatternColor)
	if err != nil {
		return nil, fmt.Errorf("scene: root fill pattern: %w", err)
	}

	root := d2scene.NewNode(nil)
	root.ID = "root"
	backgroundFill := rootFill
	var appendixBackground *d2scene.Node
	if b.diagram.Root.DoubleBorder {
		outerLeft, outerTop, outerWidth, outerHeight, ok := expandDimensions(left, top, width, height, strokePadding+d2target.INNER_BORDER_OFFSET)
		if !ok {
			return nil, invalidPaddingError(pad)
		}
		left, top, width, height, ok = expandDimensions(outerLeft, outerTop, outerWidth, outerHeight, strokePadding)
		if !ok || width < 0 || height < 0 {
			return nil, invalidPaddingError(pad)
		}
		appendixBackground, err = b.addRootRect(root, "root:double-border:outer", outerLeft, outerTop, outerWidth, outerHeight, rootFill, rootStroke, rootPattern)
		if err != nil {
			return nil, err
		}
		backgroundFill, err = b.paint("transparent", "root double-border inner fill")
		if err != nil {
			return nil, err
		}
	}

	background, err := b.addRootRect(root, "root:background", backgroundLeft, backgroundTop, backgroundWidth, backgroundHeight, backgroundFill, rootStroke, rootPattern)
	if err != nil {
		return nil, err
	}
	if appendixBackground == nil {
		appendixBackground = background
	}

	viewBox := d2scene.Box{X: float64(left), Y: float64(top), Width: float64(width), Height: float64(height)}
	connectionMask, err := b.buildConnectionMask(viewBox)
	if err != nil {
		return nil, err
	}
	b.connectionMask = connectionMask
	paintVisible := svgtheme.PaintVisibleIn(b.theme)
	crossings := d2target.ConnectionCrossings(b.diagram.Connections, b.idToShape, b.options.Sketch, paintVisible)
	lifelineGaps, activationGaps := b.diagram.SequenceLabelGaps(b.options.Sketch, paintVisible)
	sharedShafts, sharedBorders := b.sharedStrokes(crossings, lifelineGaps)

	objects := make([]diagramObject, 0, len(b.diagram.Shapes)+len(b.diagram.Connections))
	for i, targetShape := range b.diagram.Shapes {
		rank := 0
		if targetShape.PortMarker != "" && targetShape.PortMarker != "none" {
			rank = 2
		}
		objects = append(objects, diagramObject{shape: &b.diagram.Shapes[i], z: targetShape.ZIndex, rank: rank, level: targetShape.Level, order: i})
	}
	for i, connection := range b.diagram.Connections {
		objects = append(objects, diagramObject{connection: &b.diagram.Connections[i], z: connection.ZIndex, rank: 1, order: len(b.diagram.Shapes) + i})
	}
	sort.SliceStable(objects, func(i, j int) bool {
		if objects[i].z != objects[j].z {
			return objects[i].z < objects[j].z
		}
		if objects[i].rank != objects[j].rank {
			return objects[i].rank < objects[j].rank
		}
		if objects[i].level != objects[j].level {
			return objects[i].level < objects[j].level
		}
		return objects[i].order < objects[j].order
	})

	// Build ordinary objects before measuring the appendix. Markdown rendering
	// discovers link-title regions while it constructs its typed primitives;
	// delaying appendix measurement is what makes those titles part of the
	// static raster rather than silently dropping them from paged formats.
	renderedObjects := make([]*d2scene.Node, 0, len(objects))
	hasActivations := b.diagram.HasSequenceActivations()
	var captions []*d2scene.Node
	var maskedShaftGroup *d2scene.Node
	positionedTooltips := make([]*d2scene.Node, len(objects))
	for index, object := range objects {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		if object.z > d2target.SequenceActivationZIndex && len(captions) > 0 {
			renderedObjects = append(renderedObjects, captions...)
			captions = nil
		}
		var node *d2scene.Node
		var sharedCommands []d2scene.PathCommand
		var clip *d2target.MotionClip
		var shape *d2target.Shape
		if object.shape != nil {
			shape, clip = object.shape, object.shape.MotionClip
			firstLink := len(b.links)
			if hasActivations && shape.OverlaySequenceCaption(b.diagram.Shapes, b.options.Sketch) {
				var caption *d2scene.Node
				node, err = b.buildShapeWithCaption(*shape, sharedBorders[shape.ID], &caption)
				if caption != nil {
					captions = append(captions, b.placeMotionNode(caption, clip, shape))
				}
			} else {
				node, err = b.buildShape(*shape, sharedBorders[shape.ID])
			}
			if offset := shape.MotionOffset; offset != nil {
				// Rich labels can add separate link regions while building their artwork.
				for i := firstLink; i < len(b.links); i++ {
					b.links[i].Box.X += offset.X
					b.links[i].Box.Y += offset.Y
				}
			}
		} else {
			clip = object.connection.MotionClip
			i := object.order - len(b.diagram.Shapes)
			sharedCommands = sharedShafts[i]
			node, err = b.buildConnection(*object.connection, connectionStrokeMask(viewBox, crossings[i], lifelineGaps[i]), sharedCommands)
		}
		if err != nil {
			return nil, err
		}
		node = b.placeMotionNode(node, clip, shape)
		if shape != nil && len(activationGaps[shape.ID]) > 0 {
			masked := d2scene.NewNode(nil)
			masked.Mask = connectionStrokeMask(viewBox, nil, activationGaps[shape.ID])
			masked.Children = []*d2scene.Node{node}
			node = masked
		}
		if sharedCommands != nil && b.connectionMask != nil {
			// As for one ordinary connection, composite its shafts and
			// markers before applying the shared label mask. Applying the
			// mask twice darkens their join under a translucent label.
			if len(sharedCommands) != 0 {
				maskedShaftGroup = d2scene.NewNode(nil)
				maskedShaftGroup.Mask = b.connectionMask
				renderedObjects = append(renderedObjects, maskedShaftGroup)
			}
			maskedShaftGroup.Children = append(maskedShaftGroup.Children, node)
		} else {
			renderedObjects = append(renderedObjects, node)
		}
		if object.shape != nil {
			positionedTooltips[index], err = b.buildPositionedTooltip(*object.shape)
			if err != nil {
				return nil, err
			}
		}
	}

	appendixLayout, err := b.measureAppendix(diagramTL, diagramBR, pad)
	if err != nil {
		return nil, err
	}
	left, top, width, height, err = appendixLayout.expandViewBox(left, top, width, height)
	if err != nil {
		return nil, err
	}
	if appendixLayout != nil {
		// appendix.Append rewrites only the first rendered background rectangle's
		// width and height. Preserve its x/y and the svg double-border/pattern
		// quirk instead of resizing every root paint layer.
		backgroundRect, ok := appendixBackground.Primitive.(d2scene.Rect)
		if !ok {
			return nil, fmt.Errorf("scene: appendix background is not a rectangle")
		}
		backgroundRect.Box.Width = float64(width)
		backgroundRect.Box.Height = float64(height)
		appendixBackground.Primitive = backgroundRect
	}

	root.Children = append(root.Children, renderedObjects...)
	root.Children = append(root.Children, captions...)
	var metadataNodes []*d2scene.Node
	for index, object := range objects {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		if object.shape != nil {
			n := b.appendixMarkers[object.order]
			icons, err := b.buildAppendixIcons(
				appendixLayout, *object.shape, object.order,
				n.Tooltip, n.Link,
			)
			if err != nil {
				return nil, err
			}
			if tooltip := positionedTooltips[index]; tooltip != nil {
				tooltip.Opacity = object.shape.Opacity
				metadataNodes = append(metadataNodes, b.placeMotionNode(tooltip, object.shape.MotionClip, object.shape))
			}
			for _, icon := range icons {
				icon.Opacity = object.shape.Opacity
				metadataNodes = append(metadataNodes, b.placeMotionNode(icon, object.shape.MotionClip, object.shape))
			}
		}
	}
	// Paint positioned tooltips and appendix badges above every ordinary object,
	// preserving sorted shape order and each shape's tooltip-before-link order.
	root.Children = append(root.Children, metadataNodes...)
	annotations, err := b.buildAnnotations()
	if err != nil {
		return nil, err
	}
	root.Children = append(root.Children, annotations...)
	legendNode, err := b.buildLegend(legendLayout)
	if err != nil {
		return nil, err
	}
	if legendNode != nil {
		// Paint the complete legend after ordinary objects and appendix visuals,
		// independently of object z-index.
		root.Children = append(root.Children, legendNode)
	}
	appendixNode, err := b.buildAppendix(appendixLayout)
	if err != nil {
		return nil, err
	}
	if appendixNode != nil {
		// Paint the appendix separator and rows above both badges and the legend.
		root.Children = append(root.Children, appendixNode)
	}
	textReferences, err := b.sceneTextReferences(root)
	if err != nil {
		return nil, err
	}
	if err := b.resolveFontFallbacks(textReferences); err != nil {
		return nil, err
	}
	if err := b.shapeTextRuns(textReferences); err != nil {
		return nil, err
	}

	document := d2scene.NewDocument(d2scene.Box{
		X: float64(left), Y: float64(top), Width: float64(width), Height: float64(height),
	}, root)
	// The PNG encoder must choose its color model before the first band.
	// Resolve the actual canvas paint once, including any theme override.
	if solid, ok := rootFill.(d2scene.SolidPaint); ok {
		document.TransparentBackground = solid.Color.A < 255
	} else if strings.EqualFold(canvasFill, libcolor.None) {
		document.TransparentBackground = true
	}
	document.Assets = b.assets
	document.Links = append([]d2scene.LinkRegion(nil), b.links...)
	document.ViewportFit = d2scene.ViewportMeet
	if b.options.Center != nil && *b.options.Center {
		document.ViewportAlign = d2scene.ViewportAlignXMidYMid
	}
	logicalScale := 1.0
	if b.options.Scale != nil {
		logicalScale = *b.options.Scale
	}
	scaledWidth := logicalScale * float64(width)
	scaledHeight := logicalScale * float64(height)
	if !finite(scaledWidth) || !finite(scaledHeight) || scaledWidth <= 0 || scaledHeight <= 0 {
		return nil, invalidField("options", "scale", logicalScale, "produces non-finite or non-positive logical dimensions")
	}
	document.LogicalWidth = math.Ceil(scaledWidth)
	document.LogicalHeight = math.Ceil(scaledHeight)
	return document, nil
}

// addRootRect appends a root border rectangle with the root's corner radius,
// followed by its fill pattern overlay.
func (b *builder) addRootRect(root *d2scene.Node, id string, left, top, width, height int, fill d2scene.Paint, stroke *d2scene.Stroke, pattern *builtinPattern) (*d2scene.Node, error) {
	radius := clampBorderRadius(float64(b.diagram.Root.BorderRadius), float64(width), float64(height))
	node := d2scene.NewNode(d2scene.Rect{
		Box:     d2scene.Box{X: float64(left), Y: float64(top), Width: float64(width), Height: float64(height)},
		RadiusX: radius,
		RadiusY: radius,
		Fill:    fill,
		Stroke:  stroke,
	})
	node.ID = id
	root.Children = append(root.Children, node)
	if pattern != nil {
		overlay, err := overlayPatternNode(node, pattern, id+":fill-pattern")
		if err != nil {
			return nil, err
		}
		root.Children = append(root.Children, overlay)
	}
	return node, nil
}

func (b *builder) placeMotionNode(node *d2scene.Node, clip *d2target.MotionClip, shape *d2target.Shape) *d2scene.Node {
	if shape != nil {
		track, animated := b.options.ShapeTranslations[shape.ID]
		p := shape.MotionOffset
		if animated || p != nil && (p.X != 0 || p.Y != 0) {
			// The shape's bounce can override its own transform. Give its
			// fractional position a separate parent so both effects compose.
			wrapper := d2scene.NewNode(nil)
			wrapper.Children = []*d2scene.Node{node}
			if animated {
				wrapper.Animations = []d2scene.Track{track}
			} else {
				wrapper.Transform = d2scene.Translate(p.X, p.Y)
			}
			node = wrapper
		}
	}
	if clip != nil {
		wrapper := d2scene.NewNode(nil)
		wrapper.Clip = boxClip(d2scene.Box{X: float64(clip.X), Y: float64(clip.Y), Width: float64(clip.Width), Height: float64(clip.Height)})
		wrapper.Children = []*d2scene.Node{node}
		node = wrapper
	}
	return node
}

type diagramObject struct {
	shape      *d2target.Shape
	connection *d2target.Connection
	z          int
	rank       int // like in SVG: shapes, connections, visible markers of ports
	level      int
	order      int
}

func (b *builder) buildShape(targetShape d2target.Shape, borders borderplan.ShapeBorderPlan) (*d2scene.Node, error) {
	return b.buildShapeWithCaption(targetShape, borders, nil)
}

func (b *builder) buildShapeWithCaption(targetShape d2target.Shape, borders borderplan.ShapeBorderPlan, caption **d2scene.Node) (*d2scene.Node, error) {
	targetShape.ResolveSequenceFrameFill()
	targetShape.ResolveGradientAngles()
	fillValue, strokeValue := svgtheme.ShapeTheme(targetShape)
	fill, err := b.paint(fillValue, fmt.Sprintf("shape %q fill", targetShape.ID))
	if err != nil {
		return nil, err
	}
	stroke, err := b.stroke(strokeValue, targetShape.StrokeWidth, targetShape.StrokeDash, d2scene.CapButt, d2scene.JoinRound, fmt.Sprintf("shape %q stroke", targetShape.ID))
	if err != nil {
		return nil, err
	}
	if stroke != nil {
		stroke.Paint = scalePaintOpacity(stroke.Paint, targetShape.StrokeOpacity)
	}

	group := d2scene.NewNode(nil)
	group.ID = targetShape.ID
	group.Classes = append([]string(nil), targetShape.Classes...)
	group.Opacity = targetShape.Opacity
	if targetShape.Opacity == 0 {
		return group, nil
	}
	if targetShape.Animated {
		configureAnimatedShape(group)
	}
	if targetShape.Type == d2target.ShapeCode {
		children, err := b.buildCodeShape(targetShape, stroke)
		if err != nil {
			return nil, err
		}
		b.appendShapeGeometry(group, targetShape, nil)
		icon, err := b.buildShapeIcon(targetShape, false)
		if err != nil {
			return nil, err
		}
		if icon != nil {
			group.Children = append(group.Children, icon)
		}
		group.Children = append(group.Children, children...)
		return b.finishShape(group, targetShape)
	}
	if targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable {
		var children []*d2scene.Node
		if b.options.Sketch {
			children, err = b.buildSketchStructuredShape(targetShape, fill, stroke)
		} else {
			children, err = b.buildStructuredShape(targetShape, fill, stroke)
		}
		if err != nil {
			return nil, err
		}
		if !b.options.Sketch {
			pattern, err := b.builtinPatternWithColor(targetShape.FillPattern, targetShape.FillPatternColor)
			if err != nil {
				return nil, fmt.Errorf("scene: shape %q fill pattern: %w", targetShape.ID, err)
			}
			children, err = b.interleaveShapePaint(children, borders, pattern, targetShape.ID, structuredPatternNode(targetShape.ID))
			if err != nil {
				return nil, err
			}
		}
		icon, err := b.buildShapeIcon(targetShape, true)
		if err != nil {
			return nil, err
		}
		if icon != nil {
			children = append(children, icon)
		}
		b.appendShapeGeometry(group, targetShape, children)
		return b.finishShape(group, targetShape)
	}

	var geometryChildren []*d2scene.Node
	if targetShape.SequenceRole == "delete" && targetShape.Type == d2target.ShapeText {
		if stroke != nil {
			stroke.Cap = d2scene.CapRound
			path, err := scenePath(targetShape.SequenceDeletePath(), nil, stroke)
			if err != nil {
				return nil, err
			}
			geometryChildren = append(geometryChildren, d2scene.NewNode(path))
		}
	} else if targetShape.Type == d2target.ShapeImage {
		imageNode, err := b.buildShapeImage(targetShape)
		if err != nil {
			return nil, err
		}
		geometryChildren = append(geometryChildren, imageNode)
	} else if targetShape.ThreeDee || targetShape.Multiple || targetShape.DoubleBorder {
		var effectNodes []*d2scene.Node
		if b.options.Sketch {
			effectNodes, err = b.buildSketchShapeEffects(targetShape, fill, stroke)
		} else {
			effectNodes, err = b.buildShapeEffects(targetShape, fill, stroke)
		}
		if err != nil {
			return nil, err
		}
		if !b.options.Sketch {
			pattern, err := b.builtinPatternWithColor(targetShape.FillPattern, targetShape.FillPatternColor)
			if err != nil {
				return nil, fmt.Errorf("scene: shape %q fill pattern: %w", targetShape.ID, err)
			}
			effectNodes, err = b.interleaveShapePaint(effectNodes, nil, pattern, targetShape.ID, effectPatternNode(targetShape))
			if err != nil {
				return nil, err
			}
		}
		geometryChildren = append(geometryChildren, effectNodes...)
	} else {
		var outlineNodes []*d2scene.Node
		if b.options.Sketch {
			outlineNodes, err = b.buildSketchOrdinaryShape(targetShape, "")
		} else {
			outlineNodes, err = b.buildOrdinaryShapeOutline(targetShape, fill, stroke, "")
		}
		if err != nil {
			return nil, err
		}
		if len(outlineNodes) != 0 && !b.options.Sketch {
			pattern, err := b.builtinPatternWithColor(targetShape.FillPattern, targetShape.FillPatternColor)
			if err != nil {
				return nil, fmt.Errorf("scene: shape %q fill pattern: %w", targetShape.ID, err)
			}
			outlineNodes, err = b.interleaveShapePaint(outlineNodes, borders, pattern, targetShape.ID, ordinaryPatternNode)
			if err != nil {
				return nil, err
			}
		}
		geometryChildren = append(geometryChildren, outlineNodes...)
	}
	b.appendShapeGeometry(group, targetShape, geometryChildren)
	icon, err := b.buildShapeIcon(targetShape, false)
	if err != nil {
		return nil, err
	}
	if icon != nil && (targetShape.Label == "" || !targetShape.HasSequenceTitleIcon()) {
		group.Children = append(group.Children, icon)
	}

	if targetShape.Label != "" {
		var textNodes []*d2scene.Node
		if targetShape.Language != "" && targetShape.Language != "latex" && targetShape.Language != "markdown" {
			textNodes, err = b.buildCodeShape(targetShape, stroke)
		} else {
			textNodes, err = b.buildShapeText(targetShape)
		}
		if err != nil {
			return nil, err
		}
		if targetShape.LabelFill != "" && (targetShape.Language == "" || targetShape.SequenceRole == "group") {
			fill, err := b.paint(targetShape.LabelFill, fmt.Sprintf("shape %q label fill", targetShape.ID))
			if err != nil {
				return nil, err
			}
			pos := label.FromString(targetShape.LabelPosition)
			tab := targetShape.LabelFillBox(targetShape.LabelTopLeft(pos, targetShape.LabelBox(pos, targetShape.Geometry())))
			backdrop := d2scene.NewNode(d2scene.Rect{
				Box:  d2scene.Box{X: tab.TopLeft.X, Y: tab.TopLeft.Y, Width: tab.Width, Height: tab.Height},
				Fill: fill,
			})
			backdrop.ID = targetShape.ID + ":label-fill"
			textNodes = append([]*d2scene.Node{backdrop}, textNodes...)
		}
		if targetShape.HasSequenceTitleIcon() {
			textNodes = append(textNodes, icon)
		}
		if caption == nil {
			group.Children = append(group.Children, textNodes...)
		} else {
			foreground := *group
			foreground.ID += ":caption"
			foreground.Children = textNodes
			if *caption, err = b.finishShape(&foreground, targetShape); err != nil {
				return nil, err
			}
		}
	}
	return b.finishShape(group, targetShape)
}

func (b *builder) buildShapeText(targetShape d2target.Shape) ([]*d2scene.Node, error) {
	targetShape.Label = targetShape.VisualLabel()
	if targetShape.Language == "latex" {
		topLeft := latexShapeLabelTopLeft(targetShape)
		node, err := b.buildLatexLabelNode(
			fmt.Sprintf("shape %q", targetShape.ID), targetShape.ID+":label:0",
			targetShape.Label, targetShape.GetFontColor(), topLeft, targetShape.MotionScale,
		)
		if err != nil {
			return nil, err
		}
		return []*d2scene.Node{node}, nil
	}
	if targetShape.Language == "markdown" {
		return b.buildShapeMarkdown(targetShape)
	}
	_, topLeft := shapeLabelPlacement(targetShape)
	font, err := b.font(targetShape.Text)
	if err != nil {
		return nil, fmt.Errorf("scene: shape %q: %w", targetShape.ID, err)
	}
	fill, err := b.paint(targetShape.GetFontColor(), fmt.Sprintf("shape %q label color", targetShape.ID))
	if err != nil {
		return nil, err
	}
	lines := strings.Split(normalizeLabelCarriageReturns(targetShape.Label), "\n")
	if len(lines) > 1 {
		fill = labelGradient(fill, topLeft.X, topLeft.Y, targetShape.LabelWidth, targetShape.LabelHeight)
	}
	nodes := make([]*d2scene.Node, 0, len(lines)+1)
	lineAdvance := float64(targetShape.LabelHeight) / float64(len(lines))
	for i, line := range lines {
		baseline := topLeft.Y + float64(targetShape.FontSize)
		if i > 0 {
			baseline += float64(i) * lineAdvance
		}
		run := d2scene.TextRun{
			Text:              line,
			Origin:            d2scene.Point{X: topLeft.X + float64(targetShape.LabelWidth)/2, Y: baseline},
			Anchor:            d2scene.AnchorMiddle,
			Font:              font,
			Fill:              fill,
			Underline:         targetShape.Underline,
			UnderlineProgress: copyUnderlineProgress(targetShape.UnderlineProgress),
			Ink:               d2scene.NewBounds(topLeft.X, topLeft.Y+float64(i)*lineAdvance, topLeft.X+float64(targetShape.LabelWidth), topLeft.Y+float64(i+1)*lineAdvance),
		}
		textNode := d2scene.NewNode(run)
		textNode.ID = fmt.Sprintf("%s:label:%d", targetShape.ID, i)
		nodes = append(nodes, textNode)
	}
	return appendPlainStrikes(nodes, targetShape.Text, topLeft, fill), nil
}

func targetGeometry(targetShape d2target.Shape) shape.Shape {
	return targetShape.Geometry()
}

func scenePath(commands []svg.PathCommand, fill d2scene.Paint, stroke *d2scene.Stroke) (d2scene.Path, error) {
	path := d2scene.Path{Fill: fill, Stroke: stroke}
	path.Commands = make([]d2scene.PathCommand, 0, len(commands))
	for commandIndex, command := range commands {
		switch command.Kind {
		case svg.PathCommandMove:
			path.Commands = append(path.Commands, d2scene.MoveTo(command.End.X, command.End.Y))
		case svg.PathCommandLine:
			path.Commands = append(path.Commands, d2scene.LineTo(command.End.X, command.End.Y))
		case svg.PathCommandCubic:
			path.Commands = append(path.Commands, d2scene.CubicTo(
				command.Control1.X, command.Control1.Y,
				command.Control2.X, command.Control2.Y,
				command.End.X, command.End.Y,
			))
		case svg.PathCommandClose:
			path.Commands = append(path.Commands, d2scene.ClosePath())
		default:
			return d2scene.Path{}, fmt.Errorf("unknown typed command %d at index %d", command.Kind, commandIndex)
		}
	}
	return path, nil
}

func (b *builder) font(text d2target.Text) (d2scene.Font, error) {
	family := b.diagram.ResolveFontFamily(text.FontFamily)
	style := d2fonts.FONT_STYLE_REGULAR
	if text.Bold {
		style = d2fonts.FONT_STYLE_BOLD
	} else if text.Italic {
		style = d2fonts.FONT_STYLE_ITALIC
	}
	fontSpec := d2fonts.Font{Family: family, Style: style}
	fontBytes, ok := d2fonts.LookupFace(fontSpec)
	if !ok {
		return d2scene.Font{}, fmt.Errorf("font %s/%s is not loaded", family, style)
	}
	assetID := d2scene.AssetID("font:" + string(family) + ":" + string(style))
	if _, exists := b.assets[assetID]; !exists {
		b.assets[assetID] = d2scene.FontAsset{MIMEType: "font/ttf", Data: retainedFontBytes(fontBytes)}
	}
	weight := 400
	if style == d2fonts.FONT_STYLE_BOLD {
		weight = 700
	} else if style == d2fonts.FONT_STYLE_SEMIBOLD {
		weight = 600
	}
	return d2scene.Font{Family: string(family), Style: string(style), Weight: weight, Size: float64(text.FontSize), Asset: assetID}, nil
}

func retainedFontBytes(data []byte) []byte {
	return append([]byte(nil), data...)
}

func unsupported(object, feature string) error {
	return fmt.Errorf("scene: %s uses unsupported %s", object, feature)
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func clampBorderRadius(radius, width, height float64) float64 {
	return math.Max(0, math.Min(radius, math.Min(width/2, height/2)))
}

func invalidField(object, field string, value any, requirement string) error {
	if value == nil {
		return fmt.Errorf("scene: %s field %q %s", object, field, requirement)
	}
	return fmt.Errorf("scene: %s field %q has invalid value %v: %s", object, field, value, requirement)
}

func validateShapeNumbers(object string, targetShape d2target.Shape) error {
	if !d2target.ValidMotionOffset(targetShape.MotionOffset) {
		return invalidField(object, "motionOffset", targetShape.MotionOffset, "must be a finite subpixel translation")
	}
	if p := targetShape.OutlineProgress; p != nil && !(*p >= 0 && *p <= 1) {
		return fmt.Errorf("scene: %s outlineProgress must be finite and within [0,1]", object)
	}
	for _, field := range []struct {
		name  string
		value int
	}{
		{name: "width", value: targetShape.Width},
		{name: "height", value: targetShape.Height},
		{name: "borderRadius", value: targetShape.BorderRadius},
		{name: "iconBorderRadius", value: targetShape.IconBorderRadius},
	} {
		if field.value < 0 {
			return invalidField(object, field.name, field.value, "must be non-negative")
		}
	}
	if !d2target.ValidStrokeWidth(targetShape.StrokeWidth) {
		return invalidField(object, "strokeWidth", targetShape.StrokeWidth, "must be finite, non-negative, and in range")
	}
	if err := validateOpacity(object, targetShape.Opacity); err != nil {
		return err
	}
	if err := validateDash(object, targetShape.StrokeDash, targetShape.StrokeWidth); err != nil {
		return err
	}
	if targetShape.ContentAspectRatio != nil && (!finite(*targetShape.ContentAspectRatio) || *targetShape.ContentAspectRatio <= 0) {
		return invalidField(object, "contentAspectRatio", *targetShape.ContentAspectRatio, "must be finite and greater than zero")
	}
	if err := validateTextNumbers(object, "", targetShape.Text); err != nil {
		return err
	}
	return validateShapeIntegerBounds(object, targetShape)
}

func validateConnectionNumbers(object string, connection d2target.Connection) error {
	if !d2target.ValidStrokeWidth(connection.StrokeWidth) {
		return invalidField(object, "strokeWidth", connection.StrokeWidth, "must be finite, non-negative, and in range")
	}
	if err := validateOpacity(object, connection.Opacity); err != nil {
		return err
	}
	if err := validateDash(object, connection.StrokeDash, connection.StrokeWidth); err != nil {
		return err
	}
	if !finite(connection.BorderRadius) || connection.BorderRadius < 0 {
		return invalidField(object, "borderRadius", connection.BorderRadius, "must be finite and non-negative")
	}
	if !finite(connection.IconBorderRadius) || connection.IconBorderRadius < 0 {
		return invalidField(object, "iconBorderRadius", connection.IconBorderRadius, "must be finite and non-negative")
	}
	if !finite(connection.LabelPercentage) || connection.LabelPercentage < 0 || connection.LabelPercentage > 1 {
		return invalidField(object, "labelPercentage", connection.LabelPercentage, "must be finite and within [0,1]")
	}
	if err := validateTextNumbers(object, "", connection.Text); err != nil {
		return err
	}
	if connection.SrcLabel != nil {
		if err := validateTextNumbers(object, "srcLabel.", *connection.SrcLabel); err != nil {
			return err
		}
	}
	if connection.DstLabel != nil {
		if err := validateTextNumbers(object, "dstLabel.", *connection.DstLabel); err != nil {
			return err
		}
	}
	return nil
}

func validateOpacity(object string, opacity float64) error {
	if !finite(opacity) || opacity < 0 || opacity > 1 {
		return invalidField(object, "opacity", opacity, "must be finite and within [0,1]")
	}
	return nil
}

func validateDash(object string, dash, strokeWidth float64) error {
	if !finite(dash) || dash < 0 {
		return invalidField(object, "strokeDash", dash, "must be finite and non-negative")
	}
	if dash > 0 && strokeWidth > 0 {
		dashSize, gapSize := svg.GetStrokeDashAttributes(strokeWidth, dash)
		if !finite(dashSize) || !finite(gapSize) || dashSize < 0 || gapSize < 0 {
			return invalidField(object, "strokeDash", dash, "must produce finite non-negative dash lengths with strokeWidth")
		}
	}
	return nil
}

func validateTextNumbers(object, prefix string, text d2target.Text) error {
	if text.FontSize < 0 {
		return invalidField(object, prefix+"fontSize", text.FontSize, "must be non-negative")
	}
	if text.LabelWidth < 0 {
		return invalidField(object, prefix+"labelWidth", text.LabelWidth, "must be non-negative")
	}
	if text.LabelHeight < 0 {
		return invalidField(object, prefix+"labelHeight", text.LabelHeight, "must be non-negative")
	}
	if !d2target.ValidStrokeWidth(text.LabelStrokeWidth) {
		return invalidField(object, prefix+"labelStrokeWidth", text.LabelStrokeWidth, "must be finite and non-negative")
	}
	if r := text.LabelBorderRadius; r != nil && (!finite(*r) || *r < 0) {
		return invalidField(object, prefix+"labelBorderRadius", *r, "must be finite and non-negative")
	}
	if o := text.LabelOpacity; o != nil && (!finite(*o) || *o < 0 || *o > 1) {
		return invalidField(object, prefix+"labelOpacity", *o, "must be finite and within [0,1]")
	}
	return nil
}

func validateShapeIntegerBounds(object string, targetShape d2target.Shape) error {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	extent := d2target.StrokeWidthExtent(targetShape.StrokeWidth)
	halfStroke := int64(extent/2 + extent%2)
	dx, dy := 0., 0.
	if offset := targetShape.MotionOffset; offset != nil {
		dx, dy = offset.X, offset.Y
	}
	for _, axis := range []struct {
		offset    float64
		name      string
		position  int
		dimension int
	}{
		{offset: dx, name: "pos.x", position: targetShape.Pos.X, dimension: targetShape.Width},
		{offset: dy, name: "pos.y", position: targetShape.Pos.Y, dimension: targetShape.Height},
	} {
		if _, ok := checkedSub(int64(axis.position), halfStroke-int64(math.Floor(axis.offset)), minInt, maxInt); !ok {
			return invalidField(object, axis.name, axis.position, "must fit raster bounds arithmetic with strokeWidth")
		}
		end, ok := checkedAdd(int64(axis.position), int64(axis.dimension), minInt, maxInt)
		if !ok {
			return invalidField(object, axis.name, axis.position, "must fit raster bounds arithmetic with its dimension")
		}
		if _, ok := checkedAdd(end, halfStroke+int64(math.Ceil(axis.offset)), minInt, maxInt); !ok {
			return invalidField(object, axis.name, axis.position, "must fit raster bounds arithmetic with strokeWidth")
		}
	}
	return nil
}

func validateRouteCoordinate(object, field string, coordinate, strokeWidth float64) error {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	halfStroke := math.Ceil(strokeWidth / 2)
	// BoundingBox floors/ceils route coordinates and converts them to int.
	// Strict comparisons avoid the rounded float64 representation of MaxInt.
	if math.Floor(coordinate)-halfStroke <= float64(minInt) || math.Ceil(coordinate)+halfStroke >= float64(maxInt) {
		return invalidField(object, field, coordinate, "must fit raster integer bounds arithmetic")
	}
	return nil
}

func invalidPaddingError(pad int64) error {
	return fmt.Errorf("padding %d produces invalid scene dimensions", pad)
}

func dimensions(tl, br d2target.Point, pad int64) (left, top, width, height int, err error) {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	if pad < minInt || pad > maxInt {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	doublePad, ok := checkedAdd(pad, pad, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	left64, ok := checkedSub(int64(tl.X), pad, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	top64, ok := checkedSub(int64(tl.Y), pad, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	width64, ok := checkedSub(int64(br.X), int64(tl.X), minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	width64, ok = checkedAdd(width64, doublePad, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	height64, ok := checkedSub(int64(br.Y), int64(tl.Y), minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	height64, ok = checkedAdd(height64, doublePad, minInt, maxInt)
	if !ok || width64 < 0 || height64 < 0 {
		return 0, 0, 0, 0, invalidPaddingError(pad)
	}
	return int(left64), int(top64), int(width64), int(height64), nil
}

func checkedAdd(a, value, minInt, maxInt int64) (int64, bool) {
	if value > 0 && a > maxInt-value || value < 0 && a < minInt-value {
		return 0, false
	}
	return a + value, true
}

func checkedSub(a, value, minInt, maxInt int64) (int64, bool) {
	if value > 0 && a < minInt+value || value < 0 && a > maxInt+value {
		return 0, false
	}
	return a - value, true
}

func expandDimensions(left, top, width, height, amount int) (int, int, int, int, bool) {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	amount64 := int64(amount)
	doubleAmount, ok := checkedAdd(amount64, amount64, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	left64, ok := checkedSub(int64(left), amount64, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	top64, ok := checkedSub(int64(top), amount64, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	width64, ok := checkedAdd(int64(width), doubleAmount, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	height64, ok := checkedAdd(int64(height), doubleAmount, minInt, maxInt)
	if !ok {
		return 0, 0, 0, 0, false
	}
	return int(left64), int(top64), int(width64), int(height64), true
}

func (b *builder) stroke(raw string, width, dash float64, cap d2scene.LineCap, join d2scene.LineJoin, description string) (*d2scene.Stroke, error) {
	paint, err := b.paint(raw, description)
	if err != nil {
		return nil, err
	}
	if paint == nil || width <= 0 {
		return nil, nil
	}
	stroke := &d2scene.Stroke{Paint: paint, Width: width, Cap: cap, Join: join, MiterLimit: 4}
	if dash != 0 {
		dashSize, gapSize := svg.GetStrokeDashAttributes(width, dash)
		stroke.Dashes = []float64{dashSize, gapSize}
	}
	return stroke, nil
}
