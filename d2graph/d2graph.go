package d2graph

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2key"
	"github.com/d2lang/d2/internal/d2renderers/d2latex"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

const INNER_LABEL_PADDING int = 5
const DEFAULT_SHAPE_SIZE = 100.
const MIN_SHAPE_SIZE = 5
const defaultEdgeLabelFontSize = 13

type Graph struct {
	FS     fs.FS  `json:"-"`
	Parent *Graph `json:"-"`
	Name   string `json:"name"`
	// BoardRange locates the board declaration in source, including dotted keys and imports.
	BoardRange d2ast.Range `json:"-"`
	// IsFolderOnly indicates a board or scenario itself makes no modifications from its
	// base. Folder only boards do not have a render and are used purely for organizing
	// the board tree.
	IsFolderOnly bool       `json:"isFolderOnly"`
	AST          *d2ast.Map `json:"ast"`
	// BaseAST is the AST of the original graph without inherited fields and edges
	BaseAST *d2ast.Map `json:"-"`

	Root    *Object   `json:"root"`
	Legend  *Legend   `json:"legend,omitempty"`
	Edges   []*Edge   `json:"edges"`
	Objects []*Object `json:"objects"`

	// Indexed connections have endpoint identities, but are never children
	// of a container or entries in Objects. Multiple references share one.
	edgeEndpoints map[*Edge]*Object
	edgeCounts    map[edgeFamily]int

	Layers    []*Graph `json:"layers,omitempty"`
	Scenarios []*Graph `json:"scenarios,omitempty"`
	Steps     []*Graph `json:"steps,omitempty"`

	// TweenFrames are the sampled incoming transition, in playback order. Each
	// frame belongs to this board and shares its navigation identity.
	TweenFrames     []*Graph `json:"-"`
	TweenDurationMS int      `json:"-"`

	Theme *d2themes.Theme `json:"theme,omitempty"`

	// Object.Level uses the location of a nested graph
	RootLevel int `json:"rootLevel,omitempty"`

	// IsPartialLayout marks a layout input whose surrounding objects or edges
	// were removed for a nested layout. RootLevel can still be zero when an
	// extraction includes its top-level container.
	IsPartialLayout bool `json:"isPartialLayout,omitempty"`

	// Data embedded from source configuration variables, including layout options.
	Data map[string]any `json:"data,omitempty"`
}

// IsWholeLayout reports whether all surrounding objects and edges are present.
// Older serialized subgraphs record their nesting only in RootLevel.
func (g *Graph) IsWholeLayout() bool {
	return g.RootLevel == 0 && !g.IsPartialLayout
}

type Legend struct {
	Label   string    `json:"label,omitempty"`
	Objects []*Object `json:"objects,omitempty"`
	Edges   []*Edge   `json:"edges,omitempty"`
}

func NewGraph() *Graph {
	d := &Graph{}
	d.Root = &Object{
		Graph:    d,
		Parent:   nil,
		Children: make(map[string]*Object),
	}
	return d
}

func (g *Graph) RootBoard() *Graph {
	for g.Parent != nil {
		g = g.Parent
	}
	return g
}

// BoardPath returns the names used by d2oracle to address this board.
// The root has an empty path. Each name is one segment, even if it contains a dot.
func (g *Graph) BoardPath() []string {
	path := []string{}
	for ; g != nil && g.Parent != nil; g = g.Parent {
		if !slices.Contains(g.Parent.TweenFrames, g) {
			path = append(path, g.Name)
		}
	}
	slices.Reverse(path)
	return path
}

func (g *Graph) IDA() []string {
	if g == nil {
		return nil
	}

	if g.Parent != nil && slices.Contains(g.Parent.TweenFrames, g) {
		return g.Parent.IDA()
	}

	var parts []string

	current := g
	for current != nil {
		if current.Name != "" {
			parts = append(parts, current.Name)
		}
		current = current.Parent
	}

	for i := 0; i < len(parts)/2; i++ {
		j := len(parts) - 1 - i
		parts[i], parts[j] = parts[j], parts[i]
	}

	if len(parts) == 0 {
		return []string{"root"}
	}

	parts = append([]string{"root"}, parts...)

	if g.Parent != nil {
		var containerName string
		if len(g.Parent.Layers) > 0 {
			for _, l := range g.Parent.Layers {
				if l == g {
					containerName = "layers"
					break
				}
			}
		}
		if len(g.Parent.Scenarios) > 0 {
			for _, s := range g.Parent.Scenarios {
				if s == g {
					containerName = "scenarios"
					break
				}
			}
		}
		if len(g.Parent.Steps) > 0 {
			for _, s := range g.Parent.Steps {
				if s == g {
					containerName = "steps"
					break
				}
			}
		}
		if containerName != "" {
			parts = append(parts[:1], append([]string{containerName}, parts[1:]...)...)
		}
	}

	return parts
}

// LayoutContinuation may refine a completed layout relative to its preceding
// board. It may change current geometry only and reports whether the boards
// share coordinates for playback. Both graphs are local to one compilation.
type LayoutContinuation func(ctx context.Context, previous, current *Graph) (bool, error)

// LayoutTween may refine the interstitial graphs of a completed transition.
// The start and end layouts are read-only. Return true when end.TweenFrames
// must be exported again to render their updated geometry.
type LayoutTween func(ctx context.Context, start, end *Graph) (bool, error)

type LayoutGraph func(context.Context, *Graph) error
type RouteEdges func(context.Context, *Graph, []*Edge) error

// TODO consider having different Scalar types
// Right now we'll hold any types in Value and just convert, e.g. floats
type Scalar struct {
	Value  string     `json:"value"`
	MapKey *d2ast.Key `json:"-"`
	// TweenOffset retains subpixel paint and pin positions while keeping Value
	// integral for measurement and layout.
	TweenOffset float64 `json:"tweenOffset,omitempty"`
	// TweenedPin is also true when an interpolated pin lands on a whole pixel.
	TweenedPin bool `json:"tweenedPin,omitempty"`
}

// TODO maybe rename to Shape
type Object struct {
	Graph  *Graph  `json:"-"`
	Parent *Object `json:"-"`

	// IDVal is the actual value of the ID whereas ID is the value in d2 syntax.
	// e.g. ID:    "yes'\""
	//      IDVal: yes'"
	//
	// ID allows joining on . naively and construct a valid D2 key path
	ID         string      `json:"id"`
	IDVal      string      `json:"id_val"`
	Map        *d2ast.Map  `json:"-"`
	References []Reference `json:"references,omitempty"`

	*geo.Box `json:"box,omitempty"`
	// MotionOffset is set by a layout that honored an interpolated pin.
	MotionOffset  *geo.Point `json:"motionOffset,omitempty"`
	LabelPosition *string    `json:"labelPosition,omitempty"`
	LabelFill     *Scalar    `json:"labelFill,omitempty"`
	IconPosition  *string    `json:"iconPosition,omitempty"`

	ContentAspectRatio *float64 `json:"contentAspectRatio,omitempty"`
	ELKLayerConstraint string   `json:"elkLayerConstraint,omitempty"`

	Class    *d2target.Class    `json:"class,omitempty"`
	SQLTable *d2target.SQLTable `json:"sql_table,omitempty"`

	Children      map[string]*Object `json:"-"`
	ChildrenArray []*Object          `json:"-"`

	Attributes `json:"attributes"`

	ZIndex int `json:"zIndex"`
	// SequenceBoundary distinguishes a create/delete endpoint from an ordinary
	// activation after the compiler has resolved references and quoting.
	SequenceBoundary bool `json:"sequenceBoundary,omitempty"`
	// Sequence badges can dock on the left to clear a label or the first message.
	SequenceAppendixLeft bool `json:"sequenceAppendixLeft,omitempty"`
	// MarkdownWrapped signals that text exports must reflow the visible label.
	MarkdownWrapped bool `json:"markdownWrapped,omitempty"`
	// WrappedLabel preserves display-only breaks without changing the note's source text.
	WrappedLabel string `json:"wrappedLabel,omitempty"`
	// An unlabeled page extending the previous note is still addressable by ID.
	SequenceNoteContinuation bool `json:"sequenceNoteContinuation,omitempty"`
	// SequenceDecisionTitle distinguishes a spoken title from a fallback ID
	// while building the pre-layout accessibility description.
	SequenceDecisionTitle bool `json:"-"`
	// SequenceCallout is the visible box of a positioned participant or event tooltip.
	SequenceCallout *d2target.TextDimensions `json:"-"`
	// SequencePath preserves an imported timeline item's address before its actor is hoisted.
	SequencePath []string `json:"sequencePath,omitempty"`
	// Retain the scalar identity and its value so a later author edit, even
	// replacing it with a new scalar of the same size, takes precedence.
	layoutFont      *Scalar
	layoutFontValue string
}

// HasLayoutFontSize reports whether the current font was assigned by layout.
func (obj *Object) HasLayoutFontSize() bool {
	f := obj.Style.FontSize
	return f != nil && f.MapKey == nil && obj.layoutFont == f && obj.layoutFontValue == f.Value
}

// MarkLayoutFontSize records the font after layout has committed the object.
func (obj *Object) MarkLayoutFontSize() {
	obj.layoutFont = obj.Style.FontSize
	obj.layoutFontValue = ""
	if obj.layoutFont != nil {
		obj.layoutFontValue = obj.layoutFont.Value
	}
}

type SequenceOptions struct {
	Branched    bool   `json:"branched,omitempty"`
	Mirrored    bool   `json:"mirrored,omitempty"`
	Numbered    bool   `json:"numbered,omitempty"`
	NumberStyle string `json:"numberStyle,omitempty"`
}

// CycleOptions control placement of a scope's immediate children. Center
// names a child by ID, never by display label or edge degree.
type CycleOptions struct {
	Center string `json:"center,omitempty"`
	Start  string `json:"start,omitempty"`
}

func (obj *Object) IsCycle() bool {
	return obj != nil && obj.Layout != nil && obj.Layout.Value == d2target.LayoutCycle
}

// InCycle reports whether a circular scope places this object or any ancestor.
func (obj *Object) InCycle() bool {
	for ; obj != nil; obj = obj.Parent {
		if obj.IsCycle() {
			return true
		}
	}
	return false
}

// HasCycles reports whether the board asks for circular placement.
func (g *Graph) HasCycles() bool {
	if g == nil {
		return false
	}
	if g.Root.IsCycle() {
		return true
	}
	for _, o := range g.Objects {
		if o.IsCycle() {
			return true
		}
	}
	return false
}

type HierarchyOptions struct {
	Orthogonal bool `json:"orthogonal"`
}

// PortOptions places a named connection endpoint on its parent's boundary.
// Marker holds shape.icon, distinct from an object's image icon.
type PortOptions struct {
	Side   string `json:"side,omitempty"`
	Marker string `json:"marker,omitempty"`
}

// IsHierarchical reports whether the children of this scope must be ranked.
// A legacy hierarchy shape also requests ranked layout.
func (obj *Object) IsHierarchical() bool {
	return obj != nil && (strings.EqualFold(obj.Shape.Value, d2target.ShapeHierarchy) || obj.Layout != nil && strings.EqualFold(obj.Layout.Value, d2target.LayoutHierarchical))
}

// IsOrthogonal reports whether this scope forces regular TALA placement.
// Hierarchical layouts can independently request orthogonal edge routing.
func (obj *Object) IsOrthogonal() bool {
	return obj != nil && obj.Layout != nil && strings.EqualFold(obj.Layout.Value, d2target.LayoutOrthogonal)
}

// IsNonOrthogonalHierarchy reports whether a hierarchy requests direct or curved routes.
func (obj *Object) IsNonOrthogonalHierarchy() bool {
	return obj.IsHierarchical() && obj.Hierarchy != nil && !obj.Hierarchy.Orthogonal
}

// ShapeOptionFlag returns the graph field for a registered boolean option.
// A default-only edge-group or hierarchy can have no allocated options struct.
func (obj *Object) ShapeOptionFlag(name string) *bool {
	switch obj.Shape.Value {
	case d2target.ShapeSequenceDiagramV2:
		if obj.Sequence == nil {
			return nil
		}
		switch name {
		case "numbered":
			return &obj.Sequence.Numbered
		case "mirrored":
			return &obj.Sequence.Mirrored
		}
	case d2target.ShapeSequenceDiagramEdgeGroup:
		if obj.Sequence == nil {
			return nil
		}
		switch name {
		case "numbered":
			return &obj.Sequence.Numbered
		case "branched":
			return &obj.Sequence.Branched
		}
	case d2target.ShapeHierarchy:
		if obj.Hierarchy == nil {
			return nil
		}
		if name == "orthogonal" {
			return &obj.Hierarchy.Orthogonal
		}
	}
	return nil
}

type Attributes struct {
	// Layout selects how to place this object's children. Nil leaves the choice to the engine.
	Layout    *Scalar           `json:"layout,omitempty"`
	Sequence  *SequenceOptions  `json:"sequence,omitempty"`
	Hierarchy *HierarchyOptions `json:"hierarchy,omitempty"`
	Cycle     *CycleOptions     `json:"cycle,omitempty"`
	Port      *PortOptions      `json:"port,omitempty"`
	// SequenceOrder orders v2 timeline items at their import or spread occurrence.
	SequenceOrder []uint64 `json:"sequenceOrder,omitempty"`
	// SequenceDeclarationIndex identifies the reference that introduced this timeline item.
	SequenceDeclarationIndex int `json:"sequenceDeclarationIndex,omitempty"`

	Label           Scalar                  `json:"label"`
	LabelDimensions d2target.TextDimensions `json:"labelDimensions"`

	Style         Style                  `json:"style"`
	Icon          *url.URL               `json:"icon,omitempty"`
	IconStyle     Style                  `json:"iconStyle"`
	ImageFit      d2target.ImageFit      `json:"imageFit,omitempty"`
	ImagePosition d2target.ImagePosition `json:"imagePosition,omitempty"`
	Tooltip       *Scalar                `json:"tooltip,omitempty"`
	Link          *Scalar                `json:"link,omitempty"`
	// Annotation is drawn over the object for the length of its board. On a
	// board's root it is the board's caption.
	Annotation *Annotation `json:"annotation,omitempty"`

	WidthAttr  *Scalar `json:"width,omitempty"`
	HeightAttr *Scalar `json:"height,omitempty"`

	Top  *Scalar `json:"top,omitempty"`
	Left *Scalar `json:"left,omitempty"`

	// TODO consider separate Attributes struct for shape-specific and edge-specific
	// Shapes only
	NearKey  *d2ast.KeyPath `json:"near_key"`
	Language string         `json:"language,omitempty"`
	// TODO: default to ShapeRectangle instead of empty string
	Shape Scalar `json:"shape"`

	Direction  Scalar   `json:"direction"`
	Constraint []string `json:"constraint"`

	// GridMap holds explicit cell positions by case-folded child IDVal. Its
	// dimensions are also stored in GridRows and GridColumns.
	GridSizing  *GridSizing         `json:"gridSizing,omitempty"`
	GridMap     map[string]GridArea `json:"gridMap,omitempty"`
	GridRows    *Scalar             `json:"gridRows,omitempty"`
	GridColumns *Scalar             `json:"gridColumns,omitempty"`
	// GridRowsFirst selects row-major placement. Legacy grids infer it from declaration order.
	GridRowsFirst *bool   `json:"gridRowsFirst,omitempty"`
	GridGap       *Scalar `json:"gridGap,omitempty"`
	VerticalGap   *Scalar `json:"verticalGap,omitempty"`
	HorizontalGap *Scalar `json:"horizontalGap,omitempty"`

	LabelPosition   *Scalar `json:"labelPosition,omitempty"`
	IconPosition    *Scalar `json:"iconPosition,omitempty"`
	TooltipPosition *Scalar `json:"tooltipPosition,omitempty"`

	// These names are attached to the rendered elements in SVG
	// so that users can target them however they like outside of D2
	Classes []string `json:"classes,omitempty"`
}

// Annotation is a mark and a short Markdown note that point at one object or
// connection. It takes no part in layout.
type Annotation struct {
	Label           Scalar                  `json:"label"`
	LabelDimensions d2target.TextDimensions `json:"labelDimensions"`
	// Shape is the mark. Unset, the renderer picks one that suits the target.
	Shape *Scalar `json:"shape,omitempty"`
	// Position is the side of the target the note sits on. Unset, the renderer
	// picks the side with the most room.
	Position *Scalar `json:"position,omitempty"`
	Stroke   *Scalar `json:"stroke,omitempty"`
	// FontColor colors the text alone. Unset, the text is written in the pen.
	FontColor *Scalar `json:"fontColor,omitempty"`
	// Group names the class or glob that gave the shape a lasso. Shapes with
	// the same group share one loop. Empty, the lasso holds this shape alone.
	Group string `json:"group,omitempty"`
	// Cues are the objects a board's caption links to, by absolute ID, in the
	// order the caption names them. Text is that caption as painted, with each
	// cue link replaced by emphasis.
	Cues []string `json:"cues,omitempty"`
	Text string   `json:"text,omitempty"`
}

// Markdown returns the text the annotation paints.
func (a *Annotation) Markdown() string {
	if a.Text != "" {
		return a.Text
	}
	return a.Label.Value
}

// takesThemeCaps reports whether a theme like `terminal` may capitalize the
// label. Code and formulas mean something else in capitals.
func (a *Attributes) takesThemeCaps() bool {
	return !a.Style.NoneTextTransform() && (a.Language == "" || a.Language == "markdown")
}

// ApplyTextTransform will alter the `Label.Value` of the current object based
// on the specification of the `text-transform` styling option. This function
// has side-effects!
func (a *Attributes) ApplyTextTransform() {
	if a.Style.NoneTextTransform() {
		return
	}

	if a.Style.TextTransform != nil && a.Style.TextTransform.Value == "uppercase" {
		a.Label.Value = strings.ToUpper(a.Label.Value)
	}
	if a.Style.TextTransform != nil && a.Style.TextTransform.Value == "lowercase" {
		a.Label.Value = strings.ToLower(a.Label.Value)
	}
	if a.Style.TextTransform != nil && a.Style.TextTransform.Value == "capitalize" {
		a.Label.Value = titleCase(a.Label.Value)
	}
}

// Arrowheads returns the markers at the authored source and destination.
func (e *Edge) Arrowheads() (d2target.Arrowhead, d2target.Arrowhead) {
	marker := func(enabled bool, attrs *Attributes) d2target.Arrowhead {
		if !enabled {
			return d2target.NoArrowhead
		}
		// A dashed one-way sequence message uses an open tip. Endpoint
		// labels alone do not override it, but a shape or fill choice does.
		if e.SrcArrow != e.DstArrow && e.Style.StrokeDash != nil &&
			(attrs == nil || attrs.Shape.Value == "" && attrs.Style.Filled == nil) && e.isSequenceMessage() {
			if dash, _ := strconv.ParseFloat(e.Style.StrokeDash.Value, 64); dash > 0 {
				return d2target.LineArrowhead
			}
		}
		if attrs == nil {
			return d2target.DefaultArrowhead
		}
		return attrs.ToArrowhead()
	}
	return marker(e.SrcArrow, e.SrcArrowhead), marker(e.DstArrow, e.DstArrowhead)
}

// EndpointStrokeWidths includes the subpixel width of tweened shapes.
func (e *Edge) EndpointStrokeWidths() (float64, float64) {
	return e.Src.StrokeWidth(), e.Dst.StrokeWidth()
}

func (a *Attributes) ToArrowhead() d2target.Arrowhead {
	var filled *bool
	if a.Style.Filled != nil {
		v, _ := strconv.ParseBool(a.Style.Filled.Value)
		filled = go2.Pointer(v)
	}
	return d2target.ToArrowhead(a.Shape.Value, filled)
}

type Reference struct {
	Key          *d2ast.KeyPath `json:"key"`
	KeyPathIndex int            `json:"key_path_index"`

	ArrayKey        *d2ast.Key       `json:"-"` // Original array declaration, if shared.
	ArrayItem       *d2key.ArrayItem `json:"-"` // Set in the array and its block.
	MapKey          *d2ast.Key       `json:"-"`
	MapKeyEdgeIndex int              `json:"map_key_edge_index"`
	Scope           *d2ast.Map       `json:"-"`
	ScopeObj        *Object          `json:"-"`
	ScopeAST        *d2ast.Map       `json:"-"`
	IsVar           bool             `json:"-"`
}

func (r Reference) MapKeyEdgeDest() bool {
	return r.Key == r.MapKey.Edges[r.MapKeyEdgeIndex].Dst
}

func (r Reference) InEdge() bool {
	return r.Key != r.MapKey.Key
}

type Style struct {
	Opacity          *Scalar `json:"opacity,omitempty"`
	Stroke           *Scalar `json:"stroke,omitempty"`
	Fill             *Scalar `json:"fill,omitempty"`
	FillPattern      *Scalar `json:"fillPattern,omitempty"`
	FillPatternColor *Scalar `json:"fillPatternColor,omitempty"`
	StrokeWidth      *Scalar `json:"strokeWidth,omitempty"`
	StrokeDash       *Scalar `json:"strokeDash,omitempty"`
	BorderRadius     *Scalar `json:"borderRadius,omitempty"`
	Shadow           *Scalar `json:"shadow,omitempty"`
	ThreeDee         *Scalar `json:"3d,omitempty"`
	Multiple         *Scalar `json:"multiple,omitempty"`
	Font             *Scalar `json:"font,omitempty"`
	FontSize         *Scalar `json:"fontSize,omitempty"`
	FontColor        *Scalar `json:"fontColor,omitempty"`
	Animated         *Scalar `json:"animated,omitempty"`
	Bold             *Scalar `json:"bold,omitempty"`
	Italic           *Scalar `json:"italic,omitempty"`
	Underline        *Scalar `json:"underline,omitempty"`
	Filled           *Scalar `json:"filled,omitempty"`
	DoubleBorder     *Scalar `json:"doubleBorder,omitempty"`
	TextTransform    *Scalar `json:"textTransform,omitempty"`
}

// NoneTextTransform will return a boolean if the text should not have any
// transformation applied. This should overwrite theme specific transformations
// like `CapsLock` from the `terminal` theme.
func (s Style) NoneTextTransform() bool {
	return s.TextTransform != nil && s.TextTransform.Value == "none"
}

func (s *Style) Apply(key, value string) error {
	switch key {
	case "opacity":
		if s.Opacity == nil {
			break
		}
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1 {
			return errors.New(`expected "opacity" to be a number between 0.0 and 1.0`)
		}
		s.Opacity.Value = value
	case "stroke":
		if s.Stroke == nil {
			break
		}
		if !color.ValidColor(value) {
			return errors.New(`expected "stroke" to be a valid named color ("orange"), a hex code ("#f0ff3a"), or a gradient ("linear-gradient(red, blue)")`)
		}
		s.Stroke.Value = value
	case "fill":
		if s.Fill == nil {
			break
		}
		if !color.ValidColor(value) {
			return errors.New(`expected "fill" to be a valid named color ("orange"), a hex code ("#f0ff3a"), or a gradient ("linear-gradient(red, blue)")`)
		}
		s.Fill.Value = value
	case "fill-pattern":
		if s.FillPattern == nil {
			break
		}
		if !go2.Contains(d2ast.FillPatterns, strings.ToLower(value)) {
			return fmt.Errorf(`expected "fill-pattern" to be one of: %s`, strings.Join(d2ast.FillPatterns, ", "))
		}
		s.FillPattern.Value = value
	case "fill-pattern.color":
		if s.FillPatternColor == nil {
			break
		}
		if !color.ValidColor(value) {
			return errors.New(`expected "fill-pattern.color" to be a valid named color ("orange"), a hex code ("#f0ff3a"), or a gradient ("linear-gradient(red, blue)")`)
		}
		s.FillPatternColor.Value = value
	case "stroke-width":
		if s.StrokeWidth == nil {
			break
		}
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || strings.ContainsAny(value, "_xXpP") || f < 0 || f > 15 {
			return errors.New(`expected "stroke-width" to be a number between 0 and 15`)
		}
		s.StrokeWidth.Value = value
	case "stroke-dash":
		if s.StrokeDash == nil {
			break
		}
		f, err := strconv.Atoi(value)
		if err != nil || (f < 0 || f > 10) {
			return errors.New(`expected "stroke-dash" to be a number between 0 and 10`)
		}
		s.StrokeDash.Value = value
	case "border-radius":
		if s.BorderRadius == nil {
			break
		}
		f, err := strconv.Atoi(value)
		if err != nil || (f < 0) {
			return errors.New(`expected "border-radius" to be a number greater or equal to 0`)
		}
		s.BorderRadius.Value = value
	case "shadow":
		if s.Shadow == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "shadow" to be true or false`)
		}
		s.Shadow.Value = value
	case "3d":
		if s.ThreeDee == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "3d" to be true or false`)
		}
		s.ThreeDee.Value = value
	case "multiple":
		if s.Multiple == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "multiple" to be true or false`)
		}
		s.Multiple.Value = value
	case "font":
		if s.Font == nil {
			break
		}
		if _, ok := d2fonts.LookupFamily(value); !ok {
			return fmt.Errorf(`"%v" is not a valid font in our system`, value)
		}
		s.Font.Value = strings.ToLower(value)
	case "font-size":
		if s.FontSize == nil {
			break
		}
		f, err := strconv.Atoi(value)
		if err != nil || (f < 8 || f > 100) {
			return errors.New(`expected "font-size" to be a number between 8 and 100`)
		}
		s.FontSize.Value = value
	case "font-color":
		if s.FontColor == nil {
			break
		}
		if !color.ValidColor(value) {
			return errors.New(`expected "font-color" to be a valid named color ("orange"), a hex code ("#f0ff3a"), or a gradient ("linear-gradient(red, blue)")`)
		}
		s.FontColor.Value = value
	case "animated":
		if s.Animated == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "animated" to be true or false`)
		}
		s.Animated.Value = value
	case "bold":
		if s.Bold == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "bold" to be true or false`)
		}
		s.Bold.Value = value
	case "italic":
		if s.Italic == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "italic" to be true or false`)
		}
		s.Italic.Value = value
	case "underline":
		if s.Underline == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "underline" to be true or false`)
		}
		s.Underline.Value = value
	case "filled":
		if s.Filled == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "filled" to be true or false`)
		}
		s.Filled.Value = value
	case "double-border":
		if s.DoubleBorder == nil {
			break
		}
		_, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New(`expected "double-border" to be true or false`)
		}
		s.DoubleBorder.Value = value
	case "text-transform":
		if s.TextTransform == nil {
			break
		}
		if !go2.Contains(d2ast.TextTransforms, strings.ToLower(value)) {
			return fmt.Errorf(`expected "text-transform" to be one of (%s)`, strings.Join(d2ast.TextTransforms, ", "))
		}
		s.TextTransform.Value = value
	default:
		return fmt.Errorf("unknown style key: %s", key)
	}

	return nil
}

type ContainerLevel int

func (l ContainerLevel) LabelSize() int {
	// Largest to smallest
	if l == 1 {
		return d2fonts.FONT_SIZE_XXL
	} else if l == 2 {
		return d2fonts.FONT_SIZE_XL
	} else if l == 3 {
		return d2fonts.FONT_SIZE_L
	}
	return d2fonts.FONT_SIZE_M
}

func (obj *Object) GetFill() string {
	level := int(obj.Level())
	shape := obj.Shape.Value

	if strings.EqualFold(shape, d2target.ShapeSQLTable) || strings.EqualFold(shape, d2target.ShapeClass) {
		return color.N1
	}

	if diagram := obj.OuterSequenceDiagram(); diagram.IsSequenceDiagramV2() {
		switch {
		case obj.IsSequenceDiagramGroup():
			// Alternate theme fills so nested frames remain distinct in
			// both palettes without blending the fills of overlapping groups.
			depth := 0
			for p := obj.Parent; p != diagram; p = p.Parent {
				if p.IsSequenceDiagramGroup() {
					depth++
				}
			}
			if depth%2 == 0 {
				return color.B6
			}
			return color.N5
		case obj.isRectangularSequenceActor():
			return color.B6
		case obj.IsSequenceDiagramActorGroup() && (level-int(diagram.Level()))%2 == 0:
			// Alternate the canvas and group fills to distinguish nested
			// participants without drawing a border across their messages.
			return color.N7
		case obj.IsSequenceDiagramActor(), obj.IsSequenceDiagramActorGroup(), obj.IsSequenceDiagramEvent():
			return color.B5

		}
	}

	if obj.IsSequenceDiagramNote() {
		return color.N7
	} else if obj.IsSequenceDiagramGroup() {
		return color.N5
	} else if obj.Parent.IsSequenceDiagram() {
		return color.B5
	}

	// fill for spans
	sd := obj.OuterSequenceDiagram()
	if sd != nil {
		level -= int(sd.Level())
		if obj.IsSequenceDiagramSpan() {
			level = 1 + int(obj.Level()-obj.SequenceDiagramActor().Level())
		}
		if level == 1 {
			return color.B3
		} else if level == 2 {
			return color.B4
		} else if level == 3 {
			return color.B5
		} else if level == 4 {
			return color.N6
		}
		return color.N7
	}

	if obj.IsSequenceDiagram() {
		return color.N7
	}

	if shape == "" || strings.EqualFold(shape, d2target.ShapeSquare) || strings.EqualFold(shape, d2target.ShapeCircle) || strings.EqualFold(shape, d2target.ShapeOval) || strings.EqualFold(shape, d2target.ShapeRectangle) || strings.EqualFold(shape, d2target.ShapeHierarchy) {
		if level == 1 {
			if !obj.IsContainer() {
				return color.B6
			}
			return color.B4
		} else if level == 2 {
			return color.B5
		} else if level == 3 {
			return color.B6
		}
		return color.N7
	}

	if strings.EqualFold(shape, d2target.ShapeCylinder) || strings.EqualFold(shape, d2target.ShapeStoredData) || strings.EqualFold(shape, d2target.ShapePackage) {
		if level == 1 {
			return color.AA4
		}
		return color.AA5
	}

	if strings.EqualFold(shape, d2target.ShapeStep) || strings.EqualFold(shape, d2target.ShapePage) || strings.EqualFold(shape, d2target.ShapeDocument) {
		if level == 1 {
			return color.AB4
		}
		return color.AB5
	}

	if strings.EqualFold(shape, d2target.ShapePerson) || strings.EqualFold(shape, d2target.ShapeC4Person) {
		return color.B3
	}
	if strings.EqualFold(shape, d2target.ShapeDiamond) {
		return color.N4
	}
	if strings.EqualFold(shape, d2target.ShapeCloud) || strings.EqualFold(shape, d2target.ShapeCallout) {
		return color.N7
	}
	if strings.EqualFold(shape, d2target.ShapeQueue) || strings.EqualFold(shape, d2target.ShapeParallelogram) || strings.EqualFold(shape, d2target.ShapeHexagon) {
		return color.N5
	}

	return color.N7
}

// ParseStrokeWidth returns an authored stroke-width scalar (integer or decimal)
// combined with any subpixel tween offset.
func ParseStrokeWidth(stroke *Scalar) float64 {
	if stroke == nil {
		return 0
	}
	f, err := strconv.ParseFloat(stroke.Value, 64)
	if err != nil {
		return stroke.TweenOffset
	}
	return f + stroke.TweenOffset
}

// StrokeWidth gives the rendered width of a shape stroke.
func (obj *Object) StrokeWidth() float64 {
	if stroke := obj.Style.StrokeWidth; stroke != nil {
		return ParseStrokeWidth(stroke)
	}
	if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup || obj.isSequenceActivationBar() {
		return 1
	}
	if obj.isRectangularSequenceActor() {
		return 1.5
	}
	if obj.Shape.Value == d2target.ShapeSequenceDiagramActorGroup && obj.Style.Stroke == nil && obj.Style.StrokeDash == nil {
		return 0
	}
	if obj.HasSequenceFrame() {
		return 1
	}
	if obj.IsSequenceDiagram() || obj.IsSequenceDiagramGroup() {
		return 0
	}
	if obj.OuterSequenceDiagram() != nil {
		return d2target.DEFAULT_SHAPE_STROKE_WIDTH
	}
	if obj.IsContainer() {
		return 1
	}
	return 1.5
}

func (obj *Object) GetStroke(dashGapSize any) string {
	if obj.isSequenceActivationBar() {
		return color.B1
	}
	shape := obj.Shape.Value
	if shape == d2target.ShapeSequenceDiagramEdgeGroup {
		return color.N3
	}
	if strings.EqualFold(shape, d2target.ShapeCode) ||
		strings.EqualFold(shape, d2target.ShapeText) {
		return color.N1
	}
	if strings.EqualFold(shape, d2target.ShapeClass) ||
		strings.EqualFold(shape, d2target.ShapeSQLTable) {
		return color.N7
	}
	if dashGapSize != 0.0 {
		return color.B2
	}
	return color.B1
}

func (obj *Object) Level() ContainerLevel {
	if obj.Parent == nil {
		return ContainerLevel(obj.Graph.RootLevel)
	}
	return 1 + obj.Parent.Level()
}

// IsContainer reports whether the object has children other than ports.
func (obj *Object) IsContainer() bool {
	return len(obj.Children) != 0 && obj.hasNonPortChild()
}

// Share the map iteration across layout and rendering. Keep the
// common empty case in the caller.
//
//go:noinline
func (obj *Object) hasNonPortChild() bool {
	// A shape with only ports keeps the appearance of a leaf.
	for _, child := range obj.Children {
		if child == nil || child.Shape.Value != d2target.ShapePort {
			return true
		}
	}
	return false
}

func (obj *Object) HasOutsideBottomLabel() bool {
	if obj == nil {
		return false
	}
	switch obj.Shape.Value {
	case d2target.ShapeImage, d2target.ShapePerson:
		return true
	default:
		return false
	}
}

func (obj *Object) HasLabel() bool {
	if obj == nil {
		return false
	}
	switch obj.Shape.Value {
	case d2target.ShapeText, d2target.ShapeClass, d2target.ShapeSQLTable, d2target.ShapeCode:
		return false
	default:
		return obj.Label.Value != ""
	}
}

func (obj *Object) HasIcon() bool {
	return obj.Icon != nil && obj.Shape.Value != d2target.ShapeImage
}

func (obj *Object) AbsID() string {
	if obj.SequencePath != nil {
		return strings.Join(obj.SequencePath, ".")
	}
	if obj.Parent != nil && obj.Parent.ID != "" {
		return obj.Parent.AbsID() + "." + obj.ID
	}
	return obj.ID
}

func (obj *Object) AbsIDArray() []string {
	if obj.SequencePath != nil {
		return slices.Clone(obj.SequencePath)
	}
	if obj.Parent == nil {
		return nil
	}
	return append(obj.Parent.AbsIDArray(), obj.ID)
}

func (obj *Object) Text() *d2target.MText {
	isBold := !obj.IsContainer() && obj.Shape.Value != "text" && obj.Shape.Value != d2target.ShapePort
	isItalic := false
	if obj.Style.Bold != nil {
		if b, err := strconv.ParseBool(obj.Style.Bold.Value); err == nil {
			isBold = b
		}
	}
	if obj.Style.Italic != nil && obj.Style.Italic.Value == "true" {
		isItalic = true
	}
	fontSize := d2fonts.FONT_SIZE_M
	if obj.Shape.Value == d2target.ShapePort {
		fontSize = 15
	}

	if obj.Class != nil || obj.SQLTable != nil {
		fontSize = d2fonts.FONT_SIZE_L
	}

	if obj.OuterSequenceDiagram() == nil {
		// Note: during grid layout when children are temporarily removed `IsContainer` is false
		if (obj.IsContainer() || obj.IsGridDiagram()) && obj.Shape.Value != "text" {
			fontSize = obj.Level().LabelSize()
		}
	} else {
		isBold = false
		if obj.SequenceTimelineOwner() != nil {
			switch {
			case obj.IsSequenceDiagramActor() && obj.Class == nil && obj.SQLTable == nil:
				isBold = true
				if obj.Language != "" || !obj.isRectangularSequenceActor() {
					fontSize = sequenceFontSize
				}
			case obj.IsSequenceDiagramGroup(), obj.IsSequenceDiagramActorGroup():
				isBold = true
			case obj.IsSequenceDiagramBranch():
				fontSize, isBold = 15, true
			}
		}
	}
	if obj.Style.FontSize != nil {
		fontSize, _ = strconv.Atoi(obj.Style.FontSize.Value)
	}
	// Class and Table objects have Label set to header
	if obj.Class != nil || obj.SQLTable != nil {
		fontSize += d2target.HeaderFontAdd
	}
	if obj.Class != nil {
		isBold = false
	}
	if obj.Style.Bold != nil && obj.OuterSequenceDiagram() != nil && (obj.Class == nil || obj.SequenceTimelineOwner() != nil) {
		isBold, _ = strconv.ParseBool(obj.Style.Bold.Value)
	}
	return &d2target.MText{
		Text:     obj.Label.Value,
		FontSize: fontSize,
		IsBold:   isBold,
		IsItalic: isItalic,
		Language: obj.Language,
		Shape:    obj.Shape.Value,

		Dimensions: obj.LabelDimensions,
	}
}

func objectID(name d2ast.String) string {
	id := d2format.FormatKeyPath([]d2ast.String{name})
	// Formatting an unquoted key folds reserved words. A quoted object keeps
	// its spelling, while IDs containing syntax still need their usual escapes.
	value := name.ScalarString()
	if !name.IsUnquoted() && id != value {
		if _, reserved := d2ast.ReservedKeywords[id]; reserved && id == strings.ToLower(value) {
			return value
		}
	}
	return id
}

func (obj *Object) newObject(id string) *Object {
	idval := id
	k, _ := d2parser.ParseKey(id)
	if k != nil && len(k.Path) > 0 {
		idval = k.Path[0].Unbox().ScalarString()
	}
	child := &Object{
		ID:    id,
		IDVal: idval,
		Attributes: Attributes{
			Label: Scalar{
				Value: idval,
			},
		},

		Graph:  obj.Graph,
		Parent: obj,

		Children: make(map[string]*Object),
	}

	obj.Children[strings.ToLower(id)] = child
	obj.ChildrenArray = append(obj.ChildrenArray, child)

	if obj.Graph != nil {
		obj.Graph.Objects = append(obj.Graph.Objects, child)
	}

	return child
}

func (obj *Object) HasChild(ids []string) (*Object, bool) {
	return obj.hasChild(ids, false)
}

func (obj *Object) hasChild(ids []string, near bool) (*Object, bool) {
	if len(ids) == 0 {
		return obj, true
	}
	if len(ids) == 1 && ids[0] != "style" {
		_, reserved := d2ast.ReservedKeywords[ids[0]]
		_, board := d2ast.BoardKeywords[ids[0]]
		if reserved && (!board || obj.Parent == nil || (near && obj.Children[ids[0]] == nil)) {
			return obj, true
		}
	}

	id := ids[0]
	ids = ids[1:]

	child, ok := obj.Children[strings.ToLower(id)]
	if !ok && len(id) > 1 && id[0] == '"' {
		// Key preserves quotes when a literal would otherwise name a property.
		if value, err := strconv.Unquote(id); err == nil {
			key := strings.ToLower(value)
			if _, reserved := d2ast.ReservedKeywords[key]; reserved {
				child, ok = obj.Children[key]
			}
		}
	}
	if child != nil && child.SequencePath != nil {
		// The frame-qualified index is not a literal child of this actor.
		child, ok = nil, false
	}
	if !ok && !near && obj.OuterSequenceDiagram().IsSequenceDiagramV2() {
		// Imported timeline items have a source address within their frame
		// and a physical parent on the shared lifeline.
		if (obj.IsSequenceDiagramGroup() || obj.IsSequenceDiagramBranch()) && len(ids) != 0 {
			parent := append([]string{id}, ids[:len(ids)-1]...)
			if actor, found := obj.OuterSequenceDiagram().hasChild(parent, false); found {
				path := append(append(obj.AbsIDArray(), id), ids...)
				candidate := actor.Children[strings.ToLower(strings.Join(path, "."))]
				if candidate != nil && slices.EqualFunc(path, candidate.SequencePath, strings.EqualFold) {
					return candidate, true
				}
			}
		} else if len(ids) == 0 {
			// Preserve unqualified lookup for a single imported declaration.
			for _, candidate := range obj.ChildrenArray {
				path := candidate.SequencePath
				if len(path) != 0 && strings.EqualFold(path[len(path)-1], id) {
					if child != nil {
						return nil, false
					}
					child, ok = candidate, true
				}
			}
		}
	}
	if !ok {
		return nil, false
	}

	if len(ids) >= 1 {
		return child.hasChild(ids, near)
	}
	return child, true
}

func (obj *Object) HasEdge(mk *d2ast.Key) (*Edge, bool) {
	ea, ok := obj.FindEdges(mk)
	if !ok {
		return nil, false
	}
	for _, e := range ea {
		if e.SourceIndex() == *mk.EdgeIndex.Int {
			return e, true
		}
	}
	return nil, false
}

// TODO: remove once not used anywhere
func ResolveUnderscoreKey(ida []string, obj *Object) (resolvedObj *Object, resolvedIDA []string, _ error) {
	if len(ida) > 0 && !obj.IsSequenceDiagram() {
		objSD := obj.OuterSequenceDiagram()
		if objSD != nil && !objSD.IsSequenceDiagramV2() {
			referencesActor := false
			for _, c := range objSD.ChildrenArray {
				if c.ID == ida[0] {
					referencesActor = true
					break
				}
			}
			if referencesActor {
				obj = objSD
			}
		}
	}

	resolvedObj = obj
	resolvedIDA = ida

	for i, id := range ida {
		if id != "_" {
			continue
		}
		if i != 0 && ida[i-1] != "_" {
			return nil, nil, errors.New(`parent "_" can only be used in the beginning of paths, e.g. "_.x"`)
		}
		if resolvedObj == obj.Graph.Root {
			return nil, nil, errors.New(`parent "_" cannot be used in the root scope`)
		}
		if i == len(ida)-1 {
			return nil, nil, errors.New(`invalid use of parent "_"`)
		}
		resolvedObj = resolvedObj.Parent
		resolvedIDA = resolvedIDA[1:]
	}

	return resolvedObj, resolvedIDA, nil
}

// Resolve connection references through their host, so reversing the inner
// arrow or spelling a shared scope on the two shapes finds the same branch.
func (obj *Object) endpointID(kp *d2ast.KeyPath) (string, bool) {
	if kp == nil {
		return "", false
	}
	if ref := kp.Edge; ref != nil {
		scope := obj
		if ref.Key != nil {
			path := Key(ref.Key)
			for len(path) > 0 && path[0] == "_" {
				if scope.Parent == nil {
					return "", false
				}
				scope, path = scope.Parent, path[1:]
			}
			var ok bool
			scope, ok = scope.HasChild(path)
			if !ok {
				return "", false
			}
		}
		host, ok := scope.HasEdge(ref)
		if !ok {
			return "", false
		}
		return host.AbsID(), true
	}
	ids := graphKey(kp, false)
	// A quoted "_" is a literal object, not a parent traversal.
	for i, part := range kp.Path {
		if ids[i] == "_" && !part.Unbox().IsUnquoted() {
			ids[i] = `"_"`
		}
	}
	scope, path, err := ResolveUnderscoreKey(ids, obj)
	if err != nil {
		return "", false
	}
	for i, id := range path {
		if id == `"_"` {
			path[i] = "_"
		}
	}
	id := strings.Join(path, ".")
	if scope.Parent != nil {
		id = scope.AbsID() + "." + id
	}
	return id, true
}

// TODO: remove edges []edge and scope each edge inside Object.
func (obj *Object) FindEdges(mk *d2ast.Key) ([]*Edge, bool) {
	if len(mk.Edges) != 1 || mk.EdgeIndex == nil || mk.EdgeIndex.Int == nil {
		return nil, false
	}
	ae := mk.Edges[0]
	if obj.Parent == nil && mk.Key != nil {
		scope, ok := obj.HasChild(Key(mk.Key))
		if !ok {
			// A participant can have been hoisted out of this frame.
			var messages []*Edge
			for _, e := range obj.Graph.Edges {
				if k := e.sequenceSourceKey(); k != nil && k.SameEdgeFamily(mk) {
					messages = append(messages, e)
				}
			}
			return messages, len(messages) > 0
		}
		obj = scope
	}
	src, ok := obj.endpointID(ae.Src)
	if !ok {
		return nil, false
	}
	dst, ok := obj.endpointID(ae.Dst)
	if !ok {
		return nil, false
	}

	var ea []*Edge
	srcArrow := ae.SrcArrow == "<"
	dstArrow := ae.DstArrow == ">"
	sourceKey := *mk
	if sourceKey.Key == nil && obj.Parent != nil {
		sourceKey.Key, _ = d2parser.ParseKey(obj.AbsID())
	}
	for _, e := range obj.Graph.Edges {
		if key := e.sequenceSourceKey(); key != nil {
			if key.SameEdgeFamily(&sourceKey) {
				ea = append(ea, e)
			}
			continue
		}
		from, to := e.Src.AbsID(), e.Dst.AbsID()
		if address := e.sourceAddress(); address != nil {
			from += address.Src
			to += address.Dst
		}
		direct := strings.EqualFold(src, from) &&
			srcArrow == e.SrcArrow &&
			strings.EqualFold(dst, to) &&
			dstArrow == e.DstArrow
		flipped := strings.EqualFold(src, to) &&
			srcArrow == e.DstArrow &&
			strings.EqualFold(dst, from) &&
			dstArrow == e.SrcArrow
		if direct || flipped {
			ea = append(ea, e)
		}
	}
	return ea, true
}

func (obj *Object) ensureChildEdge(ida []d2ast.String) *Object {
	for i, id := range ida {
		if obj.Shape.Value == d2target.ShapeClass || obj.Shape.Value == d2target.ShapeSQLTable {
			// A member or column connects to its enclosing shape.
			return obj
		}
		if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup || obj.IsSequenceDiagramBranch() {
			// An outside edge written in a frame is stored in the enclosing
			// graph with its original path. Its participant is now a header.
			key := strings.ToLower(objectID(id))
			if diagram := obj.OuterSequenceDiagram(); diagram.IsSequenceDiagramV2() && obj.Children[key] == nil {
				if header := diagram.Children[key]; header.IsSequenceDiagramActor() || header.IsSequenceDiagramActorGroup() {
					obj = header
					continue
				}
			}
		}
		obj = obj.EnsureChild(ida[i : i+1])
	}
	return obj
}

// EnsureChild grabs the child by ids or creates it if it does not exist including all
// intermediate nodes.
func (obj *Object) EnsureChild(ida []d2ast.String) *Object {
	if len(ida) == 0 {
		return obj
	}
	seq := obj.OuterSequenceDiagram()
	if seq != nil && !seq.IsSequenceDiagramV2() && len(ida) > 0 {
		for _, c := range seq.ChildrenArray {
			if c.ID == ida[0].ScalarString() {
				if obj.ID == ida[0].ScalarString() {
					// In cases of a.a where EnsureChild is called on the parent a, the second a should
					// be created as a child of a and not as a child of the diagram. This is super
					// unfortunate code but alas.
					break
				}
				obj = seq
				break
			}
		}
	}

	id := ida[0]
	keyword := d2ast.Keyword(id)
	_, board := d2ast.BoardKeywords[keyword]
	literalBoardName := board && obj.Parent != nil
	if len(ida) == 1 && keyword != "" && !literalBoardName {
		if _, holder := d2ast.ReservedKeywordHolders[keyword]; !holder {
			return obj
		}
	}

	ida = ida[1:]

	if id.ScalarString() == "_" && id.IsUnquoted() {
		return obj.Parent.EnsureChild(ida)
	}

	head := objectID(id)
	if literalBoardName {
		head = id.ScalarString()
	}
	if obj.Children == nil {
		// A compiled class or sql_table: its children became its fields and
		// methods or columns (compileClass, compileSQLTable), so a path into
		// it ends at it.
		return obj
	}
	child, ok := obj.Children[strings.ToLower(head)]
	if !ok {
		child = obj.newObject(head)
	}

	if len(ida) >= 1 {
		return child.EnsureChild(ida)
	}
	return child
}

func (obj *Object) AppendReferences(ida []string, ref Reference, unresolvedObj *Object) {
	ref.ScopeObj = unresolvedObj
	numUnderscores := 0
	for i := range ida {
		if ida[i] == "_" {
			numUnderscores++
			continue
		}
		child, ok := obj.HasChild(ida[numUnderscores : i+1])
		if !ok {
			return
		}
		ref.KeyPathIndex = i
		child.References = append(child.References, ref)
	}
}

func resolveStyleFont(styleFont *Scalar, effectiveFontFamily, defaultFontFamily, monoFontFamily *d2fonts.FontFamily) *d2fonts.FontFamily {
	if styleFont == nil {
		return effectiveFontFamily
	}
	if strings.EqualFold(styleFont.Value, "default") {
		return defaultFontFamily
	}
	if strings.EqualFold(styleFont.Value, "mono") {
		if monoFontFamily != nil {
			return monoFontFamily
		}
		f := d2fonts.SourceCodePro
		return &f
	}
	if f, ok := d2fonts.LookupFamily(styleFont.Value); ok {
		return &f
	}
	return effectiveFontFamily
}

func (obj *Object) GetLabelSize(mtexts []*d2target.MText, ruler *textmeasure.Ruler, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily) (*d2target.TextDimensions, error) {
	shapeType := strings.ToLower(obj.Shape.Value)

	fontFamily = resolveStyleFont(obj.Style.Font, fontFamily, fontFamily, monoFontFamily)

	var dims *d2target.TextDimensions
	switch shapeType {
	case d2target.ShapeClass:
		classFont := monoFontFamily
		if classFont == nil {
			classFont = go2.Pointer(d2fonts.SourceCodePro)
		}
		dims = GetTextDimensionsWithMono(mtexts, ruler, obj.Text(), classFont, monoFontFamily)
	default:
		if obj.Language == "latex" {
			width, height, err := d2latex.Measure(obj.Text().Text)
			if err != nil {
				return nil, err
			}
			dims = d2target.NewTextDimensions(width, height)
		} else if obj.Language != "" && obj.Language != "markdown" && shapeType != d2target.ShapeCode && shapeType != d2target.ShapePort {
			dims = GetTextDimensionsWithMono(mtexts, ruler, obj.Text(), fontFamily, monoFontFamily)
			if dims != nil {
				// A code snippet inside another shape has a half-em inset on each side.
				insets := obj.Text().FontSize
				dims = d2target.NewTextDimensions(dims.Width+insets, dims.Height+insets)
			}
		} else if obj.Language == "markdown" && shapeType != d2target.ShapeCode {
			var err error
			var md markdownSizer
			dims, _, err = md.measure(mtexts, ruler, obj.Text(), fontFamily, monoFontFamily, obj.markdownLabelWidth(md.boxWidth(obj)), false)
			if err != nil {
				return nil, err
			}
		} else {
			dims = GetTextDimensionsWithMono(mtexts, ruler, obj.Text(), fontFamily, monoFontFamily)
		}
	}

	if shapeType == d2target.ShapeSQLTable && obj.Label.Value == "" {
		// measure with placeholder text to determine height
		placeholder := *obj.Text()
		placeholder.Text = "Table"
		dims = GetTextDimensions(mtexts, ruler, &placeholder, fontFamily)
	}

	if dims == nil {
		if obj.Text().Text == "" {
			return d2target.NewTextDimensions(0, 0), nil
		}
		if shapeType == d2target.ShapeImage {
			dims = d2target.NewTextDimensions(0, 0)
		} else {
			return nil, fmt.Errorf("dimensions for object label %#v not found", obj.Text())
		}
	}

	return dims, nil
}

func (obj *Object) GetDefaultSize(mtexts []*d2target.MText, ruler *textmeasure.Ruler, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily, labelDims d2target.TextDimensions, withLabelPadding bool) (*d2target.TextDimensions, error) {
	dims := d2target.TextDimensions{}
	dslShape := strings.ToLower(obj.Shape.Value)

	if dslShape == d2target.ShapeCode {
		fontSize := obj.Text().FontSize
		// 0.5em padding on each side
		labelDims.Width += fontSize
		labelDims.Height += fontSize
	} else if withLabelPadding {
		labelDims.Width += INNER_LABEL_PADDING
		labelDims.Height += INNER_LABEL_PADDING
	}

	switch dslShape {
	default:
		return d2target.NewTextDimensions(labelDims.Width, labelDims.Height), nil
	case d2target.ShapeText:
		w := labelDims.Width
		if w < MIN_SHAPE_SIZE {
			w = MIN_SHAPE_SIZE
		}
		h := labelDims.Height
		if h < MIN_SHAPE_SIZE {
			h = MIN_SHAPE_SIZE
		}
		return d2target.NewTextDimensions(w, h), nil

	case d2target.ShapeImage:
		return d2target.NewTextDimensions(128, 128), nil

	case d2target.ShapeClass:
		maxWidth := go2.Max(12, labelDims.Width)
		classFont := monoFontFamily
		if classFont == nil {
			classFont = go2.Pointer(d2fonts.SourceCodePro)
		}

		fontSize := d2fonts.FONT_SIZE_L
		if obj.Style.FontSize != nil {
			fontSize, _ = strconv.Atoi(obj.Style.FontSize.Value)
		}

		for _, f := range obj.Class.Fields {
			var fdims *d2target.TextDimensions
			fdims = GetTextDimensionsWithMono(mtexts, ruler, f.Text(fontSize), classFont, monoFontFamily)
			if fdims == nil {
				return nil, fmt.Errorf("dimensions for class field %#v not found", f.Text(fontSize))
			}
			maxWidth = go2.Max(maxWidth, fdims.Width)
		}
		for _, m := range obj.Class.Methods {
			var mdims *d2target.TextDimensions
			mdims = GetTextDimensionsWithMono(mtexts, ruler, m.Text(fontSize), classFont, monoFontFamily)
			if mdims == nil {
				return nil, fmt.Errorf("dimensions for class method %#v not found", m.Text(fontSize))
			}
			maxWidth = go2.Max(maxWidth, mdims.Width)
		}
		//    ┌─PrefixWidth ┌─CenterPadding
		// ┌─┬─┬───────┬──────┬───┬──┐
		// │ + getJobs()      Job[]  │
		// └─┴─┴───────┴──────┴───┴──┘
		//  └─PrefixPadding        └──TypePadding
		//     ├───────┤   +  ├───┤  = maxWidth
		dims.Width = d2target.PrefixPadding + d2target.PrefixWidth + maxWidth + d2target.CenterPadding + d2target.TypePadding

		// All rows should be the same height
		var anyRowText *d2target.MText
		if len(obj.Class.Fields) > 0 {
			anyRowText = obj.Class.Fields[0].Text(fontSize)
		} else if len(obj.Class.Methods) > 0 {
			anyRowText = obj.Class.Methods[0].Text(fontSize)
		}
		if anyRowText != nil {
			var rowTextDims *d2target.TextDimensions
			rowTextDims = GetTextDimensionsWithMono(mtexts, ruler, anyRowText, classFont, monoFontFamily)
			rowHeight := rowTextDims.Height + d2target.VerticalPadding
			dims.Height = rowHeight*(len(obj.Class.Fields)+len(obj.Class.Methods)) + go2.Max(2*rowHeight, labelDims.Height+2*label.PADDING)
		} else {
			dims.Height = 2*go2.Max(12, labelDims.Height) + d2target.VerticalPadding
		}

	case d2target.ShapeSQLTable:
		maxNameWidth := 0
		maxTypeWidth := 0
		maxConstraintWidth := 0
		keyLayout := obj.SQLTable.PrimaryKeyLayout()

		colFontSize := d2fonts.FONT_SIZE_L
		if obj.Style.FontSize != nil {
			colFontSize, _ = strconv.Atoi(obj.Style.FontSize.Value)
		}

		for i := range obj.SQLTable.Columns {
			// Note: we want to set dimensions of actual column not the for loop copy of the struct
			c := &obj.SQLTable.Columns[i]

			ctexts := c.Texts(colFontSize)
			constraint, span := keyLayout.Constraint(i, ctexts[2].Text)
			ctexts[2].Text = constraint

			nameDims := GetTextDimensions(mtexts, ruler, ctexts[0], fontFamily)
			if nameDims == nil {
				return nil, fmt.Errorf("dimensions for sql-table name %#v not found", ctexts[0].Text)
			}
			c.Name.LabelWidth = nameDims.Width
			c.Name.LabelHeight = nameDims.Height
			maxNameWidth = go2.Max(maxNameWidth, nameDims.Width)

			typeDims := GetTextDimensions(mtexts, ruler, ctexts[1], fontFamily)
			if typeDims == nil {
				return nil, fmt.Errorf("dimensions for sql-table type %#v not found", ctexts[1].Text)
			}
			c.Type.LabelWidth = typeDims.Width
			c.Type.LabelHeight = typeDims.Height
			maxTypeWidth = go2.Max(maxTypeWidth, typeDims.Width)

			if len(c.Constraint) > 0 || constraint != "" {
				constraintDims := GetTextDimensions(mtexts, ruler, ctexts[2], fontFamily)
				if constraintDims == nil {
					return nil, fmt.Errorf("dimensions for sql-table constraint %#v not found", ctexts[2].Text)
				}
				maxConstraintWidth = go2.Max(maxConstraintWidth, constraintDims.Width)
				if span > 1 {
					obj.SQLTable.PrimaryKeyLabelWidth = constraintDims.Width
				}
			}
		}

		// The rows get padded a little due to header font being larger than row font
		dims.Height = go2.Max(12, labelDims.Height*(len(obj.SQLTable.Columns)+1))
		headerWidth := d2target.HeaderPadding + labelDims.Width + d2target.HeaderPadding
		rowsWidth := d2target.NamePadding + maxNameWidth + d2target.TypePadding + maxTypeWidth + d2target.TypePadding + maxConstraintWidth
		if maxConstraintWidth != 0 {
			rowsWidth += d2target.ConstraintPadding
		}
		dims.Width = go2.Max(12, go2.Max(headerWidth, rowsWidth))
	}

	return &dims, nil
}

// LabelDecorationPadding is the room an auto-sized shape reserves for
// an icon, link or tooltip, in addition to its ordinary shape padding.
// Recompute it when line wrapping changes the measured label height.
func (obj *Object) LabelDecorationPadding(shapeType string) (x, y float64) {
	switch shapeType {
	case shape.TABLE_TYPE, shape.CLASS_TYPE, shape.CODE_TYPE:
		return 0, 0
	}
	if obj.Icon != nil && shapeType != shape.TEXT_TYPE {
		y = float64(obj.LabelDimensions.Height + INNER_LABEL_PADDING)
		x = y
	}
	if obj.Link != nil && obj.Tooltip != nil {
		x += 64
	}
	return x, y
}

// resizes the object to fit content of the given width and height in its inner box with the given padding.
// this accounts for the shape of the object, and if there is a desired width or height set for the object
func (obj *Object) SizeToContent(contentWidth, contentHeight, paddingX, paddingY float64) {
	var desiredWidth int
	if obj.WidthAttr != nil {
		desiredWidth, _ = strconv.Atoi(obj.WidthAttr.Value)
	}
	obj.sizeToContent(contentWidth, contentHeight, paddingX, paddingY, desiredWidth)
}

func (obj *Object) sizeToContent(contentWidth, contentHeight, paddingX, paddingY float64, desiredWidth int) {
	dslShape := strings.ToLower(obj.Shape.Value)
	shapeType := d2target.DSL_SHAPE_TO_SHAPE_TYPE[dslShape]
	s := shape.NewShape(shapeType, geo.NewBox(geo.NewPoint(0, 0), contentWidth, contentHeight))

	var fitWidth, fitHeight float64
	fixedContents := (obj.IsGridDiagram() || obj.IsSequenceDiagramV2() || obj.IsCycle()) && len(obj.ChildrenArray) > 0
	if fixedContents {
		fitWidth, fitHeight = shape.GridDimensionsToFit(s, contentWidth, contentHeight, paddingX, paddingY)
	} else if shapeType == shape.PERSON_TYPE {
		fitWidth = contentWidth + paddingX
		fitHeight = contentHeight + paddingY
	} else {
		fitWidth, fitHeight = s.GetDimensionsToFit(contentWidth, contentHeight, paddingX, paddingY)
	}

	if obj.WidthAttr != nil {
		obj.Width = float64(desiredWidth)
	} else {
		obj.Width = fitWidth
	}

	var desiredHeight int
	if obj.HeightAttr != nil {
		desiredHeight, _ = strconv.Atoi(obj.HeightAttr.Value)
		obj.Height = float64(desiredHeight)
	} else {
		obj.Height = fitHeight
	}

	// Fixed layouts need space for their children even when an authored
	// dimension is smaller than the shape needed to enclose them.
	if obj.SQLTable != nil || obj.Class != nil || obj.Language != "" || fixedContents {
		obj.Width = math.Max(float64(desiredWidth), fitWidth)
		obj.Height = math.Max(float64(desiredHeight), fitHeight)
	}

	if fixedContents && shapeType == shape.C4_PERSON_TYPE {
		obj.Width, obj.Height = shape.FitC4PersonBody(obj.Width, obj.Height, contentHeight+paddingY)
	}

	if s.AspectRatio1() {
		sideLength := math.Max(obj.Width, obj.Height)
		obj.Width = sideLength
		obj.Height = sideLength
	} else if desiredHeight == 0 || desiredWidth == 0 {
		switch shapeType {
		case shape.PERSON_TYPE:
			obj.Width, obj.Height = shape.LimitAR(obj.Width, obj.Height, shape.PERSON_AR_LIMIT)
		case shape.OVAL_TYPE:
			obj.Width, obj.Height = shape.LimitAR(obj.Width, obj.Height, shape.OVAL_AR_LIMIT)
		}
	}
	if shapeType == shape.CLOUD_TYPE {
		innerBox := s.GetInnerBoxForContent(contentWidth, contentHeight)
		obj.ContentAspectRatio = go2.Pointer(innerBox.Width / innerBox.Height)
	}
}

func (obj *Object) OuterNearContainer() *Object {
	for obj != nil {
		if obj.NearKey != nil {
			return obj
		}
		obj = obj.Parent
	}
	return nil
}

// NearTarget resolves an object-relative near placement. Historically an absent
// unquoted board name at the end of a near key resolved to its container.
func (obj *Object) NearTarget() (*Object, bool) {
	if obj.NearKey == nil {
		return nil, false
	}
	return obj.Graph.Root.hasChild(Key(obj.NearKey), true)
}

func (obj *Object) IsConstantNear() bool {
	if obj.NearKey == nil {
		return false
	}
	// interesting if there is a shape with id=top-left, then top-left isn't treated a constant near
	_, isKey := obj.NearTarget()
	if isKey {
		return false
	}
	_, isConst := d2ast.NearConstants[Key(obj.NearKey)[0]]
	return isConst
}

// EdgeAddress records the index in the source family and any member path
// suffixes lost when connecting to an enclosing table or class.
type EdgeAddress struct {
	Src, Dst string
	Index    int
}

// MemberAddress is the address retained in a graph ID for a member
// connection referenced by a branch.
type MemberAddress = EdgeAddress

type Edge struct {
	// For a connection endpoint, Src or Dst carries its scoped identity
	// and SrcEdge or DstEdge points to the original, unsplit connection.
	SrcEdge         *Edge          `json:"-"`
	DstEdge         *Edge          `json:"-"`
	SrcEdgePosition float64        `json:"srcEdgePosition,omitempty"`
	DstEdgePosition float64        `json:"dstEdgePosition,omitempty"`
	MemberAddress   *MemberAddress `json:"memberAddress,omitempty"`

	// SourceAddress overrides the graph address for editing only. A graph can
	// compact a sparse family or route several members via one object pair.
	SourceAddress *EdgeAddress `json:"sourceAddress,omitempty"`

	SequenceNumber      int    `json:"sequenceNumber,omitempty"`
	SequenceNumberText  string `json:"sequenceNumberText,omitempty"`
	SequenceNumberStyle string `json:"sequenceNumberStyle,omitempty"`
	// SequenceNumberWidth includes the gap after a badge or a separate rich-label ordinal.
	SequenceNumberWidth int `json:"sequenceNumberWidth,omitempty"`

	// SequenceEndpointSide keeps arrowhead captions outside an immediate turn.
	SequenceEndpointSide string `json:"sequenceEndpointSide,omitempty"`
	// SequenceReplyInset trims the bare tail of a reply at a shared receipt.
	SequenceReplyInset float64 `json:"sequenceReplyInset,omitempty"`
	// SequenceLabelOffsetY clears neighboring captions and wires on shallow turns.
	SequenceLabelOffsetY float64 `json:"sequenceLabelOffsetY,omitempty"`

	// WrappedLabel holds optional display-only breaks in a plain sequence label.
	WrappedLabel string `json:"wrappedLabel,omitempty"`

	// SequenceKey is the v2 source address before participant hoisting and graph indexing.
	SequenceKey *d2ast.Key `json:"-"`
	// A legacy group can use actors declared outside the group. Its
	// selector retains the group, while its graph ID uses those actors.
	LegacySequenceKey *d2ast.Key `json:"-"`
	// SequenceGraphOrder is the insertion order that assigns graph edge indexes,
	// before the diagram's edges are sorted by their source locations.
	SequenceGraphOrder int `json:"-"`

	IconShape *Scalar `json:"iconShape,omitempty"`
	Index     int     `json:"index"`

	SrcTableColumnIndex *int `json:"srcTableColumnIndex,omitempty"`
	DstTableColumnIndex *int `json:"dstTableColumnIndex,omitempty"`

	LabelPosition   *string  `json:"labelPosition,omitempty"`
	LabelPercentage *float64 `json:"labelPercentage,omitempty"`

	IsCurve bool         `json:"isCurve"`
	Route   []*geo.Point `json:"route,omitempty"`

	Src *Object `json:"-"`
	// SrcArrow records whether the authored operator has a source arrow.
	// SrcArrowhead holds optional attributes. Use Arrowheads for the rendered markers.
	SrcArrow     bool        `json:"src_arrow"`
	SrcArrowhead *Attributes `json:"srcArrowhead,omitempty"`
	Dst          *Object     `json:"-"`
	// DstArrow records whether the authored operator has a destination arrow.
	// DstArrowhead holds optional attributes. Use Arrowheads for the rendered markers.
	DstArrow     bool        `json:"dst_arrow"`
	DstArrowhead *Attributes `json:"dstArrowhead,omitempty"`
	// FlipEndpointLabels uses the opposite side of the route when the
	// ordinary endpoint label lane is occupied.
	FlipEndpointLabels bool `json:"flipEndpointLabels,omitempty"`

	References []EdgeReference `json:"references,omitempty"`
	Attributes `json:"attributes,omitempty"`

	ZIndex int `json:"zIndex"`
}

type EdgeReference struct {
	ArrayKey  *d2ast.Key       `json:"-"` // Original array declaration or selector, if shared.
	ArrayItem *d2key.ArrayItem `json:"-"` // Set in the block of a shape array.
	IsVar     bool             `json:"isVar,omitempty"`
	Edge      *d2ast.Edge      `json:"-"`

	MapKey          *d2ast.Key `json:"-"`
	MapKeyEdgeIndex int        `json:"map_key_edge_index"`
	Scope           *d2ast.Map `json:"-"`
	ScopeObj        *Object    `json:"-"`
	ScopeAST        *d2ast.Map `json:"-"`
}

func (e *Edge) GetAstEdge() *d2ast.Edge {
	return e.References[0].Edge
}

func (e *Edge) GetStroke(dashGapSize any) string {
	if dashGapSize != 0.0 {
		return color.B2
	}
	return color.B1
}

func (e *Edge) ArrowString() string {
	if e.SrcArrow && e.DstArrow {
		return "<->"
	}
	if e.SrcArrow {
		return "<-"
	}
	if e.DstArrow {
		return "->"
	}
	return "--"
}

// StrokeWidth keeps the stroke used for label placement and painting in sync.
func (e *Edge) StrokeWidth() float64 {
	if e.Style.StrokeWidth != nil {
		return ParseStrokeWidth(e.Style.StrokeWidth)
	}
	if e.IsSequenceSeparator() {
		return 1
	}
	return 1.5
}

func (e *Edge) Text() *d2target.MText {
	text := e.labelText()
	return &text
}

// Keep the value on the caller's stack during repeated layout exports.
func (e *Edge) labelText() d2target.MText {
	fontSize := defaultEdgeLabelFontSize
	isItalic, isBold := false, false
	switch {
	case e.IsSequenceSeparator():
		fontSize, isBold = 16, true
	case e.isSequenceMessage():
		fontSize = sequenceFontSize
	}
	if e.Style.Italic != nil {
		isItalic, _ = strconv.ParseBool(e.Style.Italic.Value)
	}
	if e.Style.FontSize != nil {
		fontSize, _ = strconv.Atoi(e.Style.FontSize.Value)
	}
	if e.Style.Bold != nil {
		isBold, _ = strconv.ParseBool(e.Style.Bold.Value)
	}
	return d2target.MText{
		Text:     e.Label.Value,
		FontSize: fontSize,
		IsBold:   isBold,
		IsItalic: isItalic,
		Language: e.Language,

		Dimensions: e.LabelDimensions,
	}
}

// ArrowheadText returns the measurement text for a source or target endpoint
// label. Endpoint labels default to upright regular text and honor explicit
// typography overrides on the arrowhead.
func (e *Edge) ArrowheadText(attrs *Attributes) *d2target.MText {
	t := e.Text()
	t.Language = ""
	t.IsBold = false
	t.IsItalic = false
	if attrs == nil {
		t.Text = ""
		return t
	}
	t.Text = attrs.Label.Value
	t.Dimensions = attrs.LabelDimensions
	if attrs.Style.FontSize != nil {
		t.FontSize, _ = strconv.Atoi(attrs.Style.FontSize.Value)
	}
	if attrs.Style.Bold != nil {
		t.IsBold, _ = strconv.ParseBool(attrs.Style.Bold.Value)
	}
	if attrs.Style.Italic != nil {
		t.IsItalic, _ = strconv.ParseBool(attrs.Style.Italic.Value)
	}
	return t
}

// HasEndpointLabelPill reports whether a non-empty arrowhead label will render
// with a pill background or border and therefore needs pill padding reserved.
func (a *Attributes) HasEndpointLabelPill() bool {
	if a == nil || a.Label.Value == "" {
		return false
	}
	isTransparent := func(v string) bool {
		return v == "" || strings.EqualFold(v, color.None) || strings.EqualFold(v, "transparent")
	}
	if a.Style.Fill != nil && isTransparent(a.Style.Fill.Value) {
		if a.Style.Stroke == nil || isTransparent(a.Style.Stroke.Value) {
			return false
		}
		if a.Style.StrokeWidth != nil && ParseStrokeWidth(a.Style.StrokeWidth) <= 0 {
			return false
		}
	}
	return true
}

func (e *Edge) SequenceOrdinal() string {
	return d2target.SequenceOrdinal(e.SequenceNumber, e.SequenceNumberText)
}

func (e *Edge) hasSequenceBadge() bool {
	return e.SequenceNumber > 0 && d2target.IsSequenceBadge(e.SequenceNumberStyle)
}

// Only inline plain-text numbers are measured as part of the caption.
func (e *Edge) measurementText() *d2target.MText {
	t := e.Text()
	if t.Language == "" && !e.hasSequenceBadge() {
		t.Text = d2target.SequenceCaption(e.SequenceOrdinal(), t.Text)
	}
	return t
}

func (e *Edge) ordinalText() *d2target.MText {
	t := e.Text()
	t.Text = e.SequenceOrdinal() + "."
	t.Language = ""
	return t
}

func (e *Edge) Move(dx, dy float64) {
	for _, p := range e.Route {
		p.X += dx
		p.Y += dy
	}
}

func (e *Edge) sourceAddress() *EdgeAddress {
	if e.SourceAddress != nil {
		return e.SourceAddress
	}
	return e.MemberAddress
}

func (e *Edge) sequenceSourceKey() *d2ast.Key {
	if e.SequenceKey != nil {
		return e.SequenceKey
	}
	return e.LegacySequenceKey
}

// SourceIndex gives the index within the address an author can use in D2.
// Graph indices may compact removed edges or span multiple members or frames.
func (e *Edge) SourceIndex() int {
	if key := e.sequenceSourceKey(); key != nil {
		return *key.EdgeIndex.Int
	}
	if address := e.sourceAddress(); address != nil {
		return address.Index
	}
	return e.Index
}

// SourceID returns the indexed D2 selector for this edge within its board.
// Use this for edits. AbsID identifies the edge in the rendered graph.
// Generated connections and edges introduced only by variable expansion
// have no independent declaration when indexed edits are resolved.
func (e *Edge) SourceID() string {
	if e.Src != nil {
		if g := e.Src.Graph; g != nil && g.Parent != nil && slices.Contains(g.Parent.TweenFrames, g) {
			return ""
		}
	}
	for _, ref := range e.References {
		if ref.IsVar || (ref.MapKey != nil && ref.MapKey.EdgeIndex != nil) {
			continue
		}
		if key := e.sequenceSourceKey(); key != nil {
			return sequenceSelector(key)
		}
		return e.absID(true)
	}
	return ""
}

// A materialized frame path can lose quotes around a literal keyword.
// Never change the sequence key shared by the renderer and compiler.
func sequenceSelector(key *d2ast.Key) string {
	if key.Key == nil {
		return d2format.Format(key)
	}
	copy := *key
	for i, part := range key.Key.Path {
		name := part.Unbox().ScalarString()
		if sourceSegment(name) == name {
			continue
		}
		if copy.Key == key.Key {
			copy.Key = key.Key.Copy()
		}
		copy.Key.Path[i] = d2ast.MakeValueBox(d2ast.FlatDoubleQuotedString(name)).StringBox()
	}
	return d2format.Format(&copy)
}

func sourceSegment(id string) string {
	if _, reserved := d2ast.ReservedKeywords[strings.ToLower(id)]; reserved || id == "_" {
		return strconv.Quote(id)
	}
	return id
}

// The graph stores a connection endpoint as an object named after its
// host's render ID. Rebuild the relative host selector for source edits.
func sourceEndpoint(path []string, host *Edge) {
	for i, id := range path {
		path[i] = sourceSegment(id)
	}
	if host != nil {
		last := len(path) - 1
		ref := host.absID(true)
		if last > 0 {
			ref = strings.TrimPrefix(ref, strings.Join(path[:last], ".")+".")
		}
		path[last] = ref
	}
}

// AbsID returns the materialized source address for v2 messages. Other edges use
// "<common>(<src> <arrow> <dst>)[<index>]": the ID paths
// (AbsIDArray) of the endpoints joined with ".", without the leading IDs they
// share (compared with strings.EqualFold, spelled as in the source; each
// path keeps at least its last ID), which form <common>, each followed by ".".
func (e *Edge) AbsID() string {
	return e.absID(false)
}

func (e *Edge) absID(source bool) string {
	if e.SequenceKey != nil {
		return d2format.Format(e.SequenceKey)
	}
	// The paths live on the stack unless an endpoint is deeply nested.
	var srcBuf, dstBuf [16]string
	srcIDA := appendAbsIDArray(srcBuf[:0], e.Src)
	dstIDA := appendAbsIDArray(dstBuf[:0], e.Dst)
	address := e.MemberAddress
	if source {
		address = e.sourceAddress()
		sourceEndpoint(srcIDA, e.SrcEdge)
		sourceEndpoint(dstIDA, e.DstEdge)
	}
	idx := e.Index
	if address != nil {
		suffix := func(s string) string {
			if source && s != "" {
				return "." + sourceSegment(s[1:])
			}
			return s
		}
		srcIDA[len(srcIDA)-1] += suffix(address.Src)
		dstIDA[len(dstIDA)-1] += suffix(address.Dst)
		idx = address.Index
	}

	common := 0
	for len(srcIDA)-common > 1 && len(dstIDA)-common > 1 {
		if !strings.EqualFold(srcIDA[common], dstIDA[common]) {
			break
		}
		common++
	}
	arrow := e.ArrowString()
	var indexBuf [20]byte
	index := strconv.AppendInt(indexBuf[:0], int64(idx), 10)

	size := len(arrow) + len(index) + 5
	for _, id := range srcIDA {
		size += len(id) + 1
	}
	for _, id := range dstIDA[common:] {
		size += len(id) + 1
	}
	var b strings.Builder
	b.Grow(size)
	for _, id := range srcIDA[:common] {
		b.WriteString(id)
		b.WriteByte('.')
	}
	b.WriteByte('(')
	for i, id := range srcIDA[common:] {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(id)
	}
	b.WriteByte(' ')
	b.WriteString(arrow)
	b.WriteByte(' ')
	for i, id := range dstIDA[common:] {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(id)
	}
	b.WriteString(")[")
	b.Write(index)
	b.WriteByte(']')
	return b.String()
}

// appendAbsIDArray appends obj.AbsIDArray() to ids.
func appendAbsIDArray(ids []string, obj *Object) []string {
	depth := 0
	for o := obj; o.Parent != nil; o = o.Parent {
		depth++
		if depth > 1<<16 {
			// A cycle of parents: fail as AbsIDArray does.
			return append(ids, obj.AbsIDArray()...)
		}
	}
	n := len(ids)
	ids = slices.Grow(ids, depth)[:n+depth]
	i := n + depth
	for o := obj; o.Parent != nil; o = o.Parent {
		i--
		ids[i] = o.ID
	}
	return ids
}

func (obj *Object) Connect(srcID, dstID []d2ast.String, srcArrow, dstArrow bool, label string) (*Edge, error) {
	return obj.ConnectEndpoints(srcID, dstID, nil, nil, srcArrow, dstArrow, label)
}

// ConnectEndpoints takes either an object path or an existing connection
// on each side. Only the new branch receives a new edge index.
func (obj *Object) ConnectEndpoints(srcID, dstID []d2ast.String, srcEdge, dstEdge *Edge, srcArrow, dstArrow bool, label string) (*Edge, error) {
	if srcEdge != nil || dstEdge != nil {
		if srcEdge == dstEdge {
			return nil, errors.New("a branch must reference two different connections")
		}
		if srcEdge == nil && len(srcID) == 0 || dstEdge == nil && len(dstID) == 0 {
			return nil, errors.New("a branch requires two endpoints")
		}
		if srcEdge != nil && len(srcID) != 0 || dstEdge != nil && len(dstID) != 0 {
			return nil, errors.New("an endpoint cannot be both a shape and a connection")
		}
		for _, host := range []*Edge{srcEdge, dstEdge} {
			if host != nil && (host.IsBranch() || host.Src == nil || host.Dst == nil || host.Src.Graph != obj.Graph || host.Dst.Graph != obj.Graph) {
				return nil, errors.New("expected a connection between shapes on this board")
			}
		}
	}
	for _, id := range [][]d2ast.String{srcID, dstID} {
		scope := obj
		for len(id) > 0 && id[0].IsUnquoted() && id[0].ScalarString() == "_" {
			scope = scope.Parent
			if scope == nil {
				return nil, errors.New("invalid underscore: no parent")
			}
			id = id[1:]
		}
		for i, p := range id {
			if keyword := d2ast.Keyword(p); keyword != "" {
				if _, board := d2ast.BoardKeywords[keyword]; !board || (scope.Parent == nil && i == 0) {
					return nil, errors.New("cannot connect to reserved keyword")
				}
			}
		}
	}

	var src, dst *Object
	if srcEdge == nil {
		src = obj.ensureChildEdge(srcID)
	} else {
		src = obj.Graph.edgeEndpoint(srcEdge)
	}
	if dstEdge == nil {
		dst = obj.ensureChildEdge(dstID)
	} else {
		dst = obj.Graph.edgeEndpoint(dstEdge)
	}

	e := &Edge{
		Attributes: Attributes{
			Label: Scalar{
				Value: label,
			},
		},
		Src:      src,
		SrcEdge:  srcEdge,
		SrcArrow: srcArrow,
		Dst:      dst,
		DstEdge:  dstEdge,
		DstArrow: dstArrow,
	}
	e.initIndex()

	addSQLTableColumnIndices(e, srcID, dstID, obj, src, dst)

	obj.Graph.Edges = append(obj.Graph.Edges, e)
	return e, nil
}

func (e *Edge) IsBranch() bool { return e.SrcEdge != nil || e.DstEdge != nil }

// HasEdgeEndpoints reports whether layout must resolve references to wires.
func (g *Graph) HasEdgeEndpoints() bool { return g != nil && len(g.edgeEndpoints) != 0 }

// edgeEndpoint uses the same common scope as Edge.AbsID. A scoped branch
// therefore formats as rack.((a -> b)[0] -> c)[0], even across serde.
func (g *Graph) edgeEndpoint(host *Edge) *Object {
	if g.edgeEndpoints == nil {
		g.edgeEndpoints = make(map[*Edge]*Object)
	}
	if o := g.edgeEndpoints[host]; o != nil {
		return o
	}
	parent := host.Src.Parent
	for parent != nil && parent != g.Root && (host.Dst == parent || !host.Dst.IsDescendantOf(parent)) {
		parent = parent.Parent
	}
	if parent == nil {
		parent = g.Root
	}
	id := host.AbsID()
	if parent != g.Root {
		id = strings.TrimPrefix(id, parent.AbsID()+".")
	}
	o := &Object{Graph: g, Parent: parent, ID: id, IDVal: id, Box: geo.NewBox(geo.NewPoint(0, 0), 0, 0)}
	g.edgeEndpoints[host] = o
	return o
}

func addSQLTableColumnIndices(e *Edge, srcID, dstID []d2ast.String, obj, src, dst *Object) {
	if src.Shape.Value == d2target.ShapeSQLTable && src.SQLTable != nil {
		objAbsID := obj.AbsIDArray()
		srcAbsID := src.AbsIDArray()
		if len(objAbsID)+len(srcID) > len(srcAbsID) {
			for i, d2col := range src.SQLTable.Columns {
				if d2col.Name.Label == srcID[len(srcID)-1].ScalarString() {
					d2col.Reference = dst.AbsID()
					e.SrcTableColumnIndex = new(int)
					*e.SrcTableColumnIndex = i
					break
				}
			}
		}
	}
	if dst.Shape.Value == d2target.ShapeSQLTable && dst.SQLTable != nil {
		objAbsID := obj.AbsIDArray()
		dstAbsID := dst.AbsIDArray()
		if len(objAbsID)+len(dstID) > len(dstAbsID) {
			for i, d2col := range dst.SQLTable.Columns {
				if d2col.Name.Label == dstID[len(dstID)-1].ScalarString() {
					d2col.Reference = dst.AbsID()
					e.DstTableColumnIndex = new(int)
					*e.DstTableColumnIndex = i
					break
				}
			}
		}
	}
}

type edgeFamily struct {
	src, dst           *Object
	srcArrow, dstArrow bool
}

// WithEdgeIndex assigns parallel edge indexes during append-only construction.
// Build must add edges through Connect or ConnectEndpoints. Discard the counts
// afterwards because callers may freely edit Edges and their endpoints.
func (g *Graph) WithEdgeIndex(build func()) {
	g.edgeCounts = make(map[edgeFamily]int)
	defer func() { g.edgeCounts = nil }()
	for _, e := range g.Edges {
		e.countFamily(g.edgeCounts)
	}
	build()
}

func (e *Edge) countFamily(counts map[edgeFamily]int) int {
	key := edgeFamily{e.Src, e.Dst, e.SrcArrow, e.DstArrow}
	n, ok := counts[key]
	if !ok {
		reverse := edgeFamily{e.Dst, e.Src, e.DstArrow, e.SrcArrow}
		if count, found := counts[reverse]; found {
			key, n = reverse, count
		}
	}
	counts[key] = n + 1
	return n
}

func (e *Edge) initIndex() {
	if counts := e.Src.Graph.edgeCounts; counts != nil {
		e.Index = e.countFamily(counts)
		return
	}
	for _, e2 := range e.Src.Graph.Edges {
		if e2.IsEquivalent(e.Src, e.SrcArrow, e.Dst, e.DstArrow) {
			e.Index++
		}
	}
}

// IsEquivalent reports whether the given endpoints describe the same edge. Arrowheads
// are attached to endpoints, so reversing the endpoint order also reverses the arrow
// fields.
func (e *Edge) IsEquivalent(src *Object, srcArrow bool, dst *Object, dstArrow bool) bool {
	direct := e.Src == src &&
		e.SrcArrow == srcArrow &&
		e.Dst == dst &&
		e.DstArrow == dstArrow
	if direct {
		return true
	}
	return e.Src == dst &&
		e.SrcArrow == dstArrow &&
		e.Dst == src &&
		e.DstArrow == srcArrow
}

func findMeasured(mtexts []*d2target.MText, t1 *d2target.MText) *d2target.TextDimensions {
	for i, t2 := range mtexts {
		if t1.Text != t2.Text {
			continue
		}
		if t1.FontSize != t2.FontSize {
			continue
		}
		if t1.IsBold != t2.IsBold {
			continue
		}
		if t1.IsItalic != t2.IsItalic {
			continue
		}
		if t1.Language != t2.Language {
			continue
		}
		return &mtexts[i].Dimensions
	}
	return nil
}

func GetTextDimensions(mtexts []*d2target.MText, ruler *textmeasure.Ruler, t *d2target.MText, fontFamily *d2fonts.FontFamily) *d2target.TextDimensions {
	return GetTextDimensionsWithMono(mtexts, ruler, t, fontFamily, nil)
}

func GetTextDimensionsWithMono(mtexts []*d2target.MText, ruler *textmeasure.Ruler, t *d2target.MText, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily) *d2target.TextDimensions {
	if dims := findMeasured(mtexts, t); dims != nil {
		return dims
	}

	if ruler != nil {
		var w int
		var h int
		if t.Language != "" {
			originalLineHeight := ruler.LineHeightFactor
			ruler.LineHeightFactor = textmeasure.CODE_LINE_HEIGHT
			defer func() {
				ruler.LineHeightFactor = originalLineHeight
			}()
			if monoFontFamily != nil {
				w, h = ruler.MeasureMono(monoFontFamily.Font(t.FontSize, d2fonts.FONT_STYLE_REGULAR), t.Text)
			} else {
				w, h = ruler.MeasureMono(d2fonts.SourceCodePro.Font(t.FontSize, d2fonts.FONT_STYLE_REGULAR), t.Text)
			}

			// count empty leading and trailing lines since ruler will not be able to measure it
			normalized := strings.ReplaceAll(t.Text, "\r\n", "\n")
			normalized = strings.ReplaceAll(normalized, "\r", " ")
			lines := strings.Split(normalized, "\n")
			hasLeading := false
			if len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
				hasLeading = true
			}
			numTrailing := 0
			for i := len(lines) - 1; i >= 0; i-- {
				// MeasureMono sets boundsWithDot=true, so a trailing line containing
				// spaces, tabs, or normalized bare '\r' already extends bounds to its
				// Dot.Y; only truly empty trailing lines are unmeasured.
				if lines[i] == "" {
					numTrailing++
				} else {
					break
				}
			}
			if hasLeading && numTrailing < len(lines) {
				h += t.FontSize
			}
			h += int(math.Ceil(textmeasure.CODE_LINE_HEIGHT * float64(t.FontSize*numTrailing)))
		} else {
			style := d2fonts.FONT_STYLE_REGULAR
			if t.IsBold {
				style = d2fonts.FONT_STYLE_BOLD
			} else if t.IsItalic {
				style = d2fonts.FONT_STYLE_ITALIC
			}
			if fontFamily == nil {
				fontFamily = go2.Pointer(d2fonts.SourceSansPro)
			}
			w, h = ruler.Measure(fontFamily.Font(t.FontSize, style), t.Text)
		}
		return d2target.NewTextDimensions(w, h)
	}

	return nil
}

func appendTextDedup(texts []*d2target.MText, t *d2target.MText) []*d2target.MText {
	if GetTextDimensions(texts, nil, t, nil) == nil {
		return append(texts, t)
	}
	return texts
}

func (g *Graph) effectiveFontFamily(fontFamily, monoFontFamily *d2fonts.FontFamily) *d2fonts.FontFamily {
	if g.Theme != nil && g.Theme.SpecialRules.Mono {
		if monoFontFamily != nil {
			return monoFontFamily
		}
		mono := d2fonts.SourceCodePro
		return &mono
	}
	return fontFamily
}

// LabelFont resolves the same theme and style overrides used by SetDimensions
// when remeasuring a label after line breaking.
func (g *Graph) LabelFont(styleFont *Scalar, fontFamily, monoFontFamily *d2fonts.FontFamily) *d2fonts.FontFamily {
	return resolveStyleFont(styleFont, g.effectiveFontFamily(fontFamily, monoFontFamily), fontFamily, monoFontFamily)
}

func (g *Graph) SetDimensions(mtexts []*d2target.MText, ruler *textmeasure.Ruler, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily) error {
	if ruler != nil && fontFamily != nil {
		if ok := ruler.HasFontFamilyLoaded(fontFamily); !ok {
			return fmt.Errorf("ruler does not have entire font family %s loaded, is a style missing?", *fontFamily)
		}
	}
	if ruler != nil && monoFontFamily != nil {
		if ok := ruler.HasFontFamilyLoaded(monoFontFamily); !ok {
			return fmt.Errorf("ruler does not have entire mono font family %s loaded, is a style missing?", *monoFontFamily)
		}
	}

	baseFontFamily := fontFamily
	fontFamily = g.effectiveFontFamily(fontFamily, monoFontFamily)

	boardFont := resolveStyleFont(g.Root.Style.Font, fontFamily, baseFontFamily, monoFontFamily)
	if err := g.setAnnotationDimensions(mtexts, ruler, boardFont, monoFontFamily); err != nil {
		return err
	}

	var md markdownSizer
	for _, obj := range g.Objects {
		obj.Box = &geo.Box{}
		obj.MarkdownWrapped = false

		obj.SequenceCallout = nil
		if obj.Tooltip != nil && obj.Tooltip.Value != "" && obj.TooltipPosition != nil && obj.TooltipPosition.Value != "" &&
			obj.SequenceTimelineOwner() != nil && obj.SequenceDiagramActor() != nil && !obj.IsSequenceDiagramSpan() && ruler != nil {
			font := resolveStyleFont(obj.Style.Font, fontFamily, baseFontFamily, monoFontFamily)
			layout, err := textmeasure.LayoutMarkdownCallout(obj.Tooltip.Value, ruler, font, monoFontFamily, d2fonts.FONT_SIZE_M)
			if err == nil {
				obj.SequenceCallout = &d2target.TextDimensions{Width: layout.Width + 20, Height: layout.Height + 20}
			}
		}

		// user-specified label/icon positions
		if obj.HasLabel() && obj.Attributes.LabelPosition != nil {
			scalar := *obj.Attributes.LabelPosition
			position := d2ast.LabelPositionsMapping[scalar.Value]
			obj.LabelPosition = go2.Pointer(position.String())
		}
		if obj.Icon != nil && obj.Attributes.IconPosition != nil {
			scalar := *obj.Attributes.IconPosition
			position := d2ast.LabelPositionsMapping[scalar.Value]
			obj.IconPosition = go2.Pointer(position.String())
		}

		var desiredWidth int
		var desiredHeight int
		if obj.WidthAttr != nil {
			desiredWidth, _ = strconv.Atoi(obj.WidthAttr.Value)
		}
		if obj.HeightAttr != nil {
			desiredHeight, _ = strconv.Atoi(obj.HeightAttr.Value)
		}

		dslShape := strings.ToLower(obj.Shape.Value)
		compactHeader := obj.Icon == nil && obj.isRectangularSequenceActor()

		if obj.Label.Value == "" &&
			dslShape != d2target.ShapeImage &&
			dslShape != d2target.ShapeSQLTable &&
			dslShape != d2target.ShapeClass {

			if dslShape == d2target.ShapeCircle || dslShape == d2target.ShapeSquare {
				sideLength := DEFAULT_SHAPE_SIZE
				if desiredWidth != 0 || desiredHeight != 0 {
					sideLength = float64(go2.Max(desiredWidth, desiredHeight))
				}
				obj.Width = sideLength
				obj.Height = sideLength
			} else {
				obj.Width = DEFAULT_SHAPE_SIZE
				obj.Height = DEFAULT_SHAPE_SIZE
				if compactHeader {
					obj.Width, obj.Height = 34, 34
				}
				if desiredWidth != 0 {
					obj.Width = float64(desiredWidth)
				}
				if desiredHeight != 0 {
					obj.Height = float64(desiredHeight)
				}
			}

			continue
		}

		if g.Theme != nil && g.Theme.SpecialRules.CapsLock && !strings.EqualFold(obj.Shape.Value, d2target.ShapeCode) && obj.takesThemeCaps() {
			obj.Label.Value = strings.ToUpper(obj.Label.Value)
		}
		obj.ApplyTextTransform()

		objFontFamily := resolveStyleFont(obj.Style.Font, fontFamily, baseFontFamily, monoFontFamily)
		var labelDims *d2target.TextDimensions
		var err error
		if obj.Language == "markdown" && dslShape != d2target.ShapeCode && dslShape != d2target.ShapeClass {
			width := md.boxWidth(obj)
			if desiredWidth > 0 && !obj.IsContainer() {
				desiredWidth = width
			}
			labelDims, obj.MarkdownWrapped, err = md.measure(mtexts, ruler, obj.Text(), objFontFamily, monoFontFamily, obj.markdownLabelWidth(width), false)
		} else {
			labelDims, err = obj.GetLabelSize(mtexts, ruler, objFontFamily, monoFontFamily)
		}
		if err != nil {
			return err
		}
		obj.LabelDimensions = *labelDims

		// if there is a desired width or height, fit to content box without inner label padding for smallest minimum size
		withInnerLabelPadding := desiredWidth == 0 && desiredHeight == 0 && !compactHeader &&
			dslShape != d2target.ShapeText && obj.Label.Value != ""
		defaultDims, err := obj.GetDefaultSize(mtexts, ruler, objFontFamily, monoFontFamily, *labelDims, withInnerLabelPadding)
		if err != nil {
			return err
		}

		if dslShape == d2target.ShapeImage {
			if desiredWidth == 0 {
				desiredWidth = defaultDims.Width
			}
			if desiredHeight == 0 {
				desiredHeight = defaultDims.Height
			}
			obj.Width = float64(go2.Max(MIN_SHAPE_SIZE, desiredWidth))
			obj.Height = float64(go2.Max(MIN_SHAPE_SIZE, desiredHeight))
			// images don't need further processing
			continue
		}

		contentBox := geo.NewBox(geo.NewPoint(0, 0), float64(defaultDims.Width), float64(defaultDims.Height))
		shapeType := d2target.DSL_SHAPE_TO_SHAPE_TYPE[dslShape]
		if shapeType == shape.SQUARE_TYPE && obj.isOriginalSequenceNote() {
			// The layout draws these notes as pages. Leave room for the
			// folded corner.
			shapeType = shape.PAGE_TYPE
			obj.Shape.Value = d2target.ShapePage
		}
		s := shape.NewShape(shapeType, contentBox)
		paddingX, paddingY := s.GetDefaultPadding()
		if compactHeader {
			if sizing := obj.sequenceHeaderSizingText(obj.Text()); sizing != nil {
				family := resolveStyleFont(obj.Style.Font, fontFamily, baseFontFamily, monoFontFamily)
				if dims := GetTextDimensionsWithMono(mtexts, ruler, sizing, family, monoFontFamily); dims != nil {
					contentBox.Width, contentBox.Height = float64(dims.Width), float64(dims.Height)
				}
			}
			// Sequence headers repeat along a lifeline. Size their boxes to
			// the measured name, including multiline and custom font sizes.
			paddingX, paddingY = 32, 11
		}
		extraX, extraY := obj.LabelDecorationPadding(shapeType)
		paddingX += extraX
		paddingY += extraY
		if desiredWidth != 0 {
			paddingX = 0
		}
		if desiredHeight != 0 {
			paddingY = 0
			if obj.MarkdownWrapped && shapeType != shape.TEXT_TYPE {
				// Even a short explicit height must fit the wrapped label
				// with the clearance required for an inside placement.
				paddingY = 2 * label.PADDING
			}
		}
		obj.sizeToContent(contentBox.Width, contentBox.Height, paddingX, paddingY, desiredWidth)
	}
	for _, edge := range g.Edges {
		usedFont := resolveStyleFont(edge.Style.Font, fontFamily, baseFontFamily, monoFontFamily)

		measureArrowhead := func(attrs *Attributes) error {
			if attrs == nil || attrs.Label.Value == "" {
				return nil
			}
			if g.Theme != nil && g.Theme.SpecialRules.CapsLock && !attrs.Style.NoneTextTransform() {
				attrs.Label.Value = strings.ToUpper(attrs.Label.Value)
			}
			attrs.ApplyTextTransform()
			arrowFont := resolveStyleFont(attrs.Style.Font, fontFamily, baseFontFamily, monoFontFamily)
			t := edge.ArrowheadText(attrs)
			dims := GetTextDimensionsWithMono(mtexts, ruler, t, arrowFont, monoFontFamily)
			if dims == nil {
				return fmt.Errorf("dimensions for arrowhead label %#v not found", t)
			}
			if attrs.HasEndpointLabelPill() {
				dims = d2target.NewTextDimensions(
					dims.Width+2*d2target.ENDPOINT_LABEL_PAD_X,
					dims.Height+2*d2target.ENDPOINT_LABEL_PAD_Y,
				)
			}
			attrs.LabelDimensions = *dims
			return nil
		}
		if err := measureArrowhead(edge.SrcArrowhead); err != nil {
			return err
		}
		if err := measureArrowhead(edge.DstArrowhead); err != nil {
			return err
		}

		edge.SequenceNumberWidth = 0
		if edge.Label.Value == "" && edge.SequenceNumber == 0 {
			continue
		}

		var numberHeight int
		if edge.hasSequenceBadge() {
			edge.SequenceNumberWidth, numberHeight = d2target.SequenceBadgeTextSize(edge.SequenceOrdinal(), edge.Text().FontSize, edge.Label.Value != "")
			// A stand-alone badge needs neither a gap nor a measured text run.
			if edge.Label.Value == "" {
				edge.LabelDimensions = d2target.TextDimensions{Width: edge.SequenceNumberWidth, Height: numberHeight}
				continue
			}
		} else if edge.SequenceNumber > 0 && edge.Language != "" {
			ordinal := GetTextDimensions(mtexts, ruler, edge.ordinalText(), usedFont)
			if ordinal == nil {
				return fmt.Errorf("dimensions for sequence number %d not found", edge.SequenceNumber)
			}
			edge.SequenceNumberWidth = ordinal.Width + d2target.SequenceNumberGap
			numberHeight = ordinal.Height
		}

		if g.Theme != nil && g.Theme.SpecialRules.CapsLock && edge.takesThemeCaps() && !edge.isRichMessage() {
			edge.Label.Value = strings.ToUpper(edge.Label.Value)
		}
		edge.ApplyTextTransform()

		var dims *d2target.TextDimensions
		if edge.Language == "latex" {
			width, height, err := d2latex.Measure(edge.Text().Text)
			if err != nil {
				return err
			}
			dims = d2target.NewTextDimensions(width, height)
		} else if edge.Language == "markdown" {
			var err error
			dims, _, err = md.measure(mtexts, ruler, edge.Text(), usedFont, monoFontFamily, 0, edge.isRichMessage())
			if err != nil {
				return err
			}
		} else {
			dims = GetTextDimensionsWithMono(mtexts, ruler, edge.measurementText(), usedFont, monoFontFamily)
		}
		if dims == nil {
			return fmt.Errorf("dimensions for edge label %#v not found", edge.Text())
		}

		edge.LabelDimensions = *dims
		if edge.isRichMessage() && edge.Language != "markdown" {
			edge.LabelDimensions.Width, edge.LabelDimensions.Height = textmeasure.CodeBlockSize(
				dims.Width, edge.Text().FontSize, 1+strings.Count(edge.Label.Value, "\n"))
		}
		edge.LabelDimensions.Width += edge.SequenceNumberWidth
		edge.LabelDimensions.Height = max(edge.LabelDimensions.Height, numberHeight)
	}
	return nil
}

func (g *Graph) Texts() []*d2target.MText {
	var texts []*d2target.MText

	capsLock := g.Theme != nil && g.Theme.SpecialRules.CapsLock

	for _, obj := range g.Objects {
		if obj.Label.Value != "" {
			obj.ApplyTextTransform()
			text := obj.Text()
			if capsLock && !strings.EqualFold(obj.Shape.Value, d2target.ShapeCode) && obj.takesThemeCaps() {
				text.Text = strings.ToUpper(text.Text)
			}
			texts = appendTextDedup(texts, text)
			if sizing := obj.sequenceHeaderSizingText(text); sizing != nil {
				texts = appendTextDedup(texts, sizing)
			}
		}
		if obj.Class != nil {
			fontSize := d2fonts.FONT_SIZE_L
			if obj.Style.FontSize != nil {
				fontSize, _ = strconv.Atoi(obj.Style.FontSize.Value)
			}
			for _, field := range obj.Class.Fields {
				texts = appendTextDedup(texts, field.Text(fontSize))
			}
			for _, method := range obj.Class.Methods {
				texts = appendTextDedup(texts, method.Text(fontSize))
			}
		} else if obj.SQLTable != nil {
			colFontSize := d2fonts.FONT_SIZE_L
			if obj.Style.FontSize != nil {
				colFontSize, _ = strconv.Atoi(obj.Style.FontSize.Value)
			}
			keyLayout := obj.SQLTable.PrimaryKeyLayout()
			for index, column := range obj.SQLTable.Columns {
				columnTexts := column.Texts(colFontSize)
				columnTexts[2].Text, _ = keyLayout.Constraint(index, columnTexts[2].Text)
				for _, t := range columnTexts {
					texts = appendTextDedup(texts, t)
				}
			}
		}
	}
	if a := g.Root.Annotation; a != nil && a.Markdown() != "" {
		texts = appendTextDedup(texts, a.MText(d2target.CaptionFontSize))
	}
	for _, obj := range g.Objects {
		if a := obj.Annotation; a != nil && a.Markdown() != "" {
			texts = appendTextDedup(texts, a.MText(d2target.AnnotationFontSize))
		}
	}
	for _, edge := range g.Edges {
		if a := edge.Annotation; a != nil && a.Markdown() != "" {
			texts = appendTextDedup(texts, a.MText(d2target.AnnotationFontSize))
		}
		inline := edge.SequenceNumber > 0 && !edge.hasSequenceBadge()
		if inline && edge.Language != "" {
			texts = appendTextDedup(texts, edge.ordinalText())
		}
		if edge.Label.Value != "" || inline {
			edge.ApplyTextTransform()
			text := edge.measurementText()
			if capsLock && edge.takesThemeCaps() && !edge.isRichMessage() {
				text.Text = strings.ToUpper(text.Text)
			}
			texts = appendTextDedup(texts, text)
		}
		for _, attrs := range []*Attributes{edge.SrcArrowhead, edge.DstArrowhead} {
			if attrs != nil && attrs.Label.Value != "" {
				t := edge.ArrowheadText(attrs)
				if capsLock && !attrs.Style.NoneTextTransform() {
					t.Text = strings.ToUpper(t.Text)
				}
				if attrs.Style.TextTransform != nil && !attrs.Style.NoneTextTransform() {
					switch attrs.Style.TextTransform.Value {
					case "uppercase":
						t.Text = strings.ToUpper(t.Text)
					case "lowercase":
						t.Text = strings.ToLower(t.Text)
					case "capitalize":
						t.Text = titleCase(t.Text)
					}
				}
				texts = appendTextDedup(texts, t)
			}
		}
	}

	for _, group := range [][]*Graph{g.Layers, g.Scenarios, g.Steps, g.TweenFrames} {
		for _, board := range group {
			for _, t := range board.Texts() {
				texts = appendTextDedup(texts, t)
			}
		}
	}

	return texts
}

func Key(k *d2ast.KeyPath) []string {
	return graphKey(k, true)
}

func graphKey(k *d2ast.KeyPath, quoteKeywords bool) []string {
	if k == nil {
		return nil
	}
	var ids []string
	if k.Edge != nil {
		ref := *k.Edge
		if ref.Key != nil {
			ids = graphKey(ref.Key, quoteKeywords)
			ref.Key = nil
		}
		return append(ids, d2format.Format(&ref))
	}
	for _, box := range k.Path {
		name := box.Unbox()
		id := objectID(name)
		if quoteKeywords && !name.IsUnquoted() && id == name.ScalarString() {
			if _, reserved := d2ast.ReservedKeywords[strings.ToLower(id)]; reserved {
				id = strconv.Quote(id)
			}
		}
		ids = append(ids, id)
	}
	return ids
}

func (g *Graph) GetBoard(name string) *Graph {
	for _, l := range g.Layers {
		if l.Name == name {
			return l
		}
	}
	for _, l := range g.Scenarios {
		if l.Name == name {
			return l
		}
	}
	for _, l := range g.Steps {
		if l.Name == name {
			return l
		}
	}
	return nil
}

func (g *Graph) SortObjectsByAST() {
	objects := append([]*Object(nil), g.Objects...)
	sort.Slice(objects, func(i, j int) bool {
		o1 := objects[i]
		o2 := objects[j]
		if len(o1.References) == 0 || len(o2.References) == 0 {
			return i < j
		}
		r1 := o1.References[0]
		r2 := o2.References[0]
		// If they are variable substitutions, leave them alone, as their
		// references reflect where the variable is, not where the substitution is
		if r1.IsVar || r2.IsVar {
			return i < j
		}
		return r1.ArrayItem.Compare(r1.Key.Path[r1.KeyPathIndex].Unbox().GetRange(),
			r2.ArrayItem, r2.Key.Path[r2.KeyPathIndex].Unbox().GetRange()) < 0
	})
	g.Objects = objects
}

func (g *Graph) SortEdgesByAST() {
	edges := append([]*Edge(nil), g.Edges...)
	sort.Slice(edges, func(i, j int) bool {
		e1 := edges[i]
		e2 := edges[j]
		if len(e1.References) == 0 || len(e2.References) == 0 {
			return i < j
		}
		r1, r2 := e1.References[0], e2.References[0]
		a, b := r1.Edge, r2.Edge
		if order := r1.ArrayItem.Compare(a.Range, r2.ArrayItem, b.Range); order != 0 {
			return order < 0
		}
		// Pairs from an array share the written segment's range, even
		// when they were compiled into different container scopes.
		if a != b && r1.ArrayKey != nil && r2.ArrayKey != nil {
			if a.Src.Range.Start == b.Src.Range.Start {
				return a.Dst.Range.Before(b.Dst.Range)
			}
			return a.Src.Range.Before(b.Src.Range)
		}
		return false
	})
	g.Edges = edges
}

func (obj *Object) IsDescendantOf(ancestor *Object) bool {
	if obj == ancestor {
		return true
	}
	if obj.Parent == nil {
		return false
	}
	return obj.Parent.IsDescendantOf(ancestor)
}

// ApplyTheme applies themes on the graph level
// This is different than on the render level, which only changes colors
// A theme applied on the graph level applies special rules that change the graph
func (g *Graph) ApplyTheme(themeID int64) error {
	theme := d2themescatalog.Find(themeID)
	if theme == (d2themes.Theme{}) {
		return fmt.Errorf("theme %d not found", themeID)
	}
	g.Theme = &theme
	return nil
}

func (g *Graph) PrintString() string {
	buf := &bytes.Buffer{}
	fmt.Fprint(buf, "Objects: [")
	for _, obj := range g.Objects {
		fmt.Fprintf(buf, "%v, ", obj.AbsID())
	}
	fmt.Fprint(buf, "]")
	return buf.String()
}

func (obj *Object) IterDescendants(apply func(parent, child *Object)) {
	for _, c := range obj.ChildrenArray {
		apply(obj, c)
		c.IterDescendants(apply)
	}
}

func (obj *Object) IsMultiple() bool {
	return obj.Style.Multiple != nil && obj.Style.Multiple.Value == "true"
}

func (obj *Object) Is3D() bool {
	return obj.Style.ThreeDee != nil && obj.Style.ThreeDee.Value == "true"
}

func (obj *Object) Spacing() (margin, padding geo.Spacing) {
	return obj.SpacingOpt(2*label.PADDING, 2*label.PADDING, true)
}

func (obj *Object) SpacingOpt(labelPadding, iconPadding float64, maxIconSize bool) (margin, padding geo.Spacing) {
	if obj.HasLabel() {
		var position label.Position
		if obj.LabelPosition != nil {
			position = label.FromString(*obj.LabelPosition)
		}

		var labelWidth, labelHeight float64
		if obj.LabelDimensions.Width > 0 {
			labelWidth = float64(obj.LabelDimensions.Width) + labelPadding
		}
		if obj.LabelDimensions.Height > 0 {
			labelHeight = float64(obj.LabelDimensions.Height) + labelPadding
		}

		switch position {
		case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
			margin.Top = labelHeight
		case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
			margin.Bottom = labelHeight
		case label.OutsideLeftTop, label.OutsideLeftMiddle, label.OutsideLeftBottom:
			margin.Left = labelWidth
		case label.OutsideRightTop, label.OutsideRightMiddle, label.OutsideRightBottom:
			margin.Right = labelWidth
		case label.OutsideCornerNW:
			margin.Top = labelHeight
			margin.Left = labelWidth
		case label.OutsideCornerNE:
			margin.Top = labelHeight
			margin.Right = labelWidth
		case label.OutsideCornerSE:
			margin.Bottom = labelHeight
			margin.Right = labelWidth
		case label.OutsideCornerSW:
			margin.Bottom = labelHeight
			margin.Left = labelWidth
		case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight:
			padding.Top = labelHeight
		case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight:
			padding.Bottom = labelHeight
		case label.InsideMiddleLeft:
			padding.Left = labelWidth
		case label.InsideMiddleRight:
			padding.Right = labelWidth
		}
	}

	if obj.HasIcon() {
		var position label.Position
		if obj.IconPosition != nil {
			position = label.FromString(*obj.IconPosition)
		}

		iconSize := float64(d2target.MAX_ICON_SIZE + iconPadding)
		if !maxIconSize {
			iconSize = float64(d2target.GetIconSize(obj.Box, position.String())) + iconPadding
		}
		switch position {
		case label.OutsideTopLeft, label.OutsideTopCenter, label.OutsideTopRight:
			margin.Top = math.Max(margin.Top, iconSize)
		case label.OutsideBottomLeft, label.OutsideBottomCenter, label.OutsideBottomRight:
			margin.Bottom = math.Max(margin.Bottom, iconSize)
		case label.OutsideLeftTop, label.OutsideLeftMiddle, label.OutsideLeftBottom:
			margin.Left = math.Max(margin.Left, iconSize)
		case label.OutsideRightTop, label.OutsideRightMiddle, label.OutsideRightBottom:
			margin.Right = math.Max(margin.Right, iconSize)
		case label.InsideTopLeft, label.InsideTopCenter, label.InsideTopRight:
			padding.Top = math.Max(padding.Top, iconSize)
		case label.InsideBottomLeft, label.InsideBottomCenter, label.InsideBottomRight:
			padding.Bottom = math.Max(padding.Bottom, iconSize)
		case label.InsideMiddleLeft:
			padding.Left = math.Max(padding.Left, iconSize)
		case label.InsideMiddleRight:
			padding.Right = math.Max(padding.Right, iconSize)
		}
	}

	dx, dy := obj.GetModifierElementAdjustments()
	margin.Right += dx
	margin.Top += dy

	return
}
