package d2exporter

import (
	"context"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/d2lang/util-go/go2"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/d2layouts/d2sequence"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// defaultAnnotationMark is the mark a person would reach for when the author
// names none: a brace to gather a container, a line under bare text, and a
// ring around anything else.
func defaultAnnotationMark(obj *d2graph.Object) string {
	// The children of a sequence participant belong to its timeline.
	if obj.IsContainer() && (obj.SequenceTimelineOwner() == nil || !obj.IsSequenceDiagramActor()) {
		return d2target.AnnotationBrace
	}
	if strings.EqualFold(obj.Shape.Value, d2target.ShapeText) {
		return d2target.AnnotationUnderline
	}
	return d2target.AnnotationCircle
}

// groupLassos joins the shapes that were given a lasso by one declaration,
// which is what a class or a glob does for every shape it applies to. The
// first of them carries the annotation and names the others; one loop is
// drawn round them all. A lasso declared on a shape itself holds that shape.
// It returns the IDs of every shape a lasso holds.
func groupLassos(objects []*d2graph.Object, diagram *d2target.Diagram) (held map[string]struct{}) {
	owners := make(map[string]*d2target.Annotation)
	for i, obj := range objects {
		a := obj.Annotation
		mark := diagram.Shapes[i].Annotation
		if a == nil || mark == nil || mark.Shape != d2target.AnnotationLasso {
			continue
		}
		if held == nil {
			held = make(map[string]struct{})
		}
		held[diagram.Shapes[i].ID] = struct{}{}
		if a.Group == "" {
			continue
		}
		owner, ok := owners[a.Group]
		if !ok {
			owners[a.Group] = mark
			continue
		}
		owner.Members = append(owner.Members, diagram.Shapes[i].ID)
		// The loop has one note and one pen. Each comes from the first of its
		// shapes to set one.
		if owner.Label == "" {
			owner.Label, owner.LabelWidth, owner.LabelHeight = mark.Label, mark.LabelWidth, mark.LabelHeight
		}
		if owner.Stroke == "" {
			owner.Stroke = mark.Stroke
		}
		if owner.FontColor == "" {
			owner.FontColor = mark.FontColor
		}
		if owner.Position == "" {
			owner.Position = mark.Position
		}
		diagram.Shapes[i].Annotation = nil
	}
	return held
}

// toAnnotation resolves an annotation for rendering. defaultShape is the mark
// used when the author named none; a caption has no mark.
func toAnnotation(a *d2graph.Annotation, defaultShape string) *d2target.Annotation {
	if a == nil {
		return nil
	}
	out := &d2target.Annotation{
		Label:       a.Markdown(),
		LabelWidth:  a.LabelDimensions.Width,
		LabelHeight: a.LabelDimensions.Height,
		Shape:       defaultShape,
		Cues:        a.Cues,
	}
	if a.Shape != nil {
		out.Shape = a.Shape.Value
	}
	if a.Position != nil {
		out.Position = a.Position.Value
	}
	if a.Stroke != nil {
		out.Stroke = a.Stroke.Value
	}
	if a.FontColor != nil {
		out.FontColor = a.FontColor.Value
	}
	if out.Label == "" && out.Shape == "" {
		return nil
	}
	return out
}

func Export(ctx context.Context, g *d2graph.Graph, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily) (*d2target.Diagram, error) {
	var diagram d2target.Diagram
	err := ExportInto(ctx, &diagram, g, fontFamily, monoFontFamily)
	return &diagram, err
}

// ExportInto replaces diagram with the current render target. Callers
// measuring successive layouts can reuse the two large output slices.
// Results must not be retained across calls using the same destination.
func ExportInto(ctx context.Context, diagram *d2target.Diagram, g *d2graph.Graph, fontFamily *d2fonts.FontFamily, monoFontFamily *d2fonts.FontFamily) error {
	shapes, connections := diagram.Shapes, diagram.Connections
	*diagram = *d2target.NewDiagram()
	if g.Root.Style.StrokeWidth != nil {
		diagram.Root.StrokeWidth = g.Root.StrokeWidth()
	}
	// The theme selects a role for board text. Keep the primary family
	// available for labels that explicitly select style.font: default.
	if g.Theme != nil && g.Theme.SpecialRules.Mono {
		diagram.Root.FontFamily = "mono"
	}
	applyStyles(&diagram.Root, g.Root)
	if g.Root.IsSequenceDiagramV2() {
		diagram.Root.SequenceRole = "container"
	}
	if g.Root.Label.MapKey == nil {
		diagram.Root.Label = g.Name
	} else {
		diagram.Root.Label = g.Root.Label.Value
	}
	diagram.Name = g.Name
	diagram.IsFolderOnly = g.IsFolderOnly
	diagram.HasCycleLayout = g.Root.IsCycle()
	diagram.Root.Annotation = toAnnotation(g.Root.Annotation, "")
	if fontFamily == nil {
		fontFamily = go2.Pointer(d2fonts.SourceSansPro)
	}
	diagram.FontFamily = fontFamily
	if monoFontFamily == nil {
		diagram.MonoFontFamily = go2.Pointer(d2fonts.SourceCodePro)
	} else {
		diagram.MonoFontFamily = monoFontFamily
	}

	// Keep the authored checkpoint addressable in the graph. Its visible
	// output consists of the repeated participant headers.
	// A create endpoint is the actor header itself, not a second painted shape.
	// A shared note is painted once, using the first page's ID and appearance.
	skip := func(o *d2graph.Object) bool {
		return o.SequenceNoteContinuation || o.IsSequenceDiagramCheckpoint() || o.SequenceLifetimeEvent() == "create"
	}
	objects := g.Objects
	if slices.ContainsFunc(objects, skip) {
		objects = slices.DeleteFunc(slices.Clone(objects), skip)
	}
	diagram.Shapes = outputSlice(shapes, len(objects))
	var obstacles []captionObstacle
	for i, obj := range objects {
		diagram.Shapes[i] = toShape(obj, g)
		diagram.HasCycleLayout = diagram.HasCycleLayout || obj.IsCycle()
		s := &diagram.Shapes[i]
		// Preserve the text backdrop on author-tinted and C4 frames. Their
		// fill can be much darker than the theme's normal sequence fill.
		customFill := obj.Style.Fill != nil && !isTransparentPaint(obj.Style.Fill.Value)
		customFrame := s.SequenceRole == "group" && (customFill || g.Theme != nil && g.Theme.SpecialRules.C4) ||
			s.SequenceRole == "container" && customFill
		if (s.SequenceRole == "span" || customFrame) && s.Opacity > 0 {
			p, r := s.RenderedPosition(), s.StrokeWidth/2
			obstacles = append(obstacles, captionObstacle{
				left: p.X - r, right: p.X + float64(s.Width) + r,
				top: p.Y - r, bottom: p.Y + float64(s.Height) + r,
			})
		}
	}
	if len(obstacles) > 0 {
		indexCaptionObstacles(obstacles)
	}

	lassoed := groupLassos(objects, diagram)

	// A caption that links to an object points at it, even when nothing else
	// on the board annotates that object. The caption draws that mark, so it
	// is drawn in the caption's pen.
	if caption := g.Root.Annotation; caption != nil {
		pen := ""
		if caption.Stroke != nil {
			pen = caption.Stroke.Value
		}
		for _, id := range caption.Cues {
			for i, obj := range objects {
				// A shape in a lasso is already marked, whichever shape carries the loop.
				if _, held := lassoed[id]; held {
					continue
				}
				if diagram.Shapes[i].Annotation == nil && obj.AbsID() == id {
					diagram.Shapes[i].Annotation = &d2target.Annotation{Shape: defaultAnnotationMark(obj), Stroke: pen}
				}
			}
		}
	}

	diagram.Connections = outputSlice(connections, len(g.Edges))
	for i := range g.Edges {
		diagram.Connections[i] = ToConnection(g.Edges[i], g.Theme)
		c := &diagram.Connections[i]
		// Off-wire captions sit directly on a plain frame unless an
		// activation crosses the text.
		if c.SequenceRole == "message" && g.Root.Style.Fill == nil && g.Edges[i].Style.Fill == nil && c.Fill != "" &&
			!label.FromString(c.LabelPosition).IsOnEdge() && !overlapsCaption(c, obstacles) {
			c.Fill, c.FillOpacity = "", 0
		}
	}

	if g.Legend != nil {
		legend := &d2target.Legend{
			Label: g.Legend.Label,
		}

		if len(g.Legend.Objects) > 0 {
			legend.Shapes = make([]d2target.Shape, len(g.Legend.Objects))
			for i, obj := range g.Legend.Objects {
				legend.Shapes[i] = toShape(obj, g)
			}
		}

		if len(g.Legend.Edges) > 0 {
			legend.Connections = make([]d2target.Connection, len(g.Legend.Edges))
			for i, edge := range g.Legend.Edges {
				legend.Connections[i] = ToConnection(edge, g.Theme)
			}
		}

		diagram.Legend = legend
	}

	return nil
}

// Every live slot is overwritten by the caller. Release any references
// beyond the new length and preserve the non-nil empty output of Export.
func outputSlice[T any](prev []T, n int) []T {
	if prev == nil || cap(prev) < n {
		return make([]T, n)
	}
	if n < len(prev) {
		clear(prev[n:])
	}
	return prev[:n]
}

func applyTheme(shape *d2target.Shape, obj *d2graph.Object, theme *d2themes.Theme) {
	shape.Stroke = obj.GetStroke(shape.StrokeDash)
	shape.Fill = obj.GetFill()
	if obj.Shape.Value == d2target.ShapeText {
		shape.Color = color.N1
	}
	if obj.Shape.Value == d2target.ShapeSQLTable || obj.Shape.Value == d2target.ShapeClass {
		shape.PrimaryAccentColor = color.B2
		shape.SecondaryAccentColor = color.AA2
		shape.NeutralAccentColor = color.N2
	}

	// Theme options that change more than color
	if theme != nil {
		if theme.SpecialRules.C4 && obj.IsSequenceDiagramActorGroup() {
			// C4's transparent containers rely on their dashed outlines.
			// Use its light background for the borderless group instead.
			if shape.Fill == color.B5 {
				shape.Fill = color.AA5
			}
			return
		}
		if theme.SpecialRules.OuterContainerDoubleBorder {
			if obj.Level() == 1 && obj.IsContainer() {
				shape.DoubleBorder = true
			}
		}
		if theme.SpecialRules.ContainerDots {
			if obj.IsContainer() {
				shape.FillPattern = "dots"
			}
		} else if theme.SpecialRules.AllPaper {
			shape.FillPattern = "paper"
		}
		if theme.SpecialRules.Mono {
			shape.FontFamily = "mono"
		}
		// A sequence frame encloses its messages even when it holds no shapes.
		container := obj.IsContainer() || obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup
		if theme.SpecialRules.C4 && container {
			if obj.Style.Fill == nil {
				shape.Fill = "transparent"
			}
			if obj.Style.Stroke == nil {
				shape.Stroke = color.AA2
			}
			if obj.Style.StrokeDash == nil {
				shape.StrokeDash = 5
			}
			if obj.Style.FontColor == nil {
				shape.Color = color.N1
			}
		}
		if theme.SpecialRules.C4 && obj.Level() == 1 && !container &&
			obj.Shape.Value != d2target.ShapePerson && obj.Shape.Value != d2target.ShapeC4Person {
			if obj.Style.Fill == nil {
				shape.Fill = color.B6
			}
			if obj.Style.Stroke == nil {
				shape.Stroke = color.B5
			}
		}
		if theme.SpecialRules.C4 && (obj.Shape.Value == d2target.ShapePerson || obj.Shape.Value == d2target.ShapeC4Person) {
			if obj.Style.Fill == nil {
				shape.Fill = color.B2
			}
			if obj.Style.Stroke == nil {
				shape.Stroke = color.B1
			}
		}
		if theme.SpecialRules.C4 && obj.Level() > 1 && !container &&
			obj.Shape.Value != d2target.ShapePerson && obj.Shape.Value != d2target.ShapeC4Person {
			if obj.Style.Fill == nil {
				shape.Fill = color.B4
			}
			if obj.Style.Stroke == nil {
				shape.Stroke = color.B3
			}
		}
	}
}

func applyStyles(shape *d2target.Shape, obj *d2graph.Object) {
	if obj.Style.Opacity != nil {
		shape.Opacity, _ = strconv.ParseFloat(obj.Style.Opacity.Value, 64)
	}
	if obj.Style.StrokeDash != nil {
		shape.StrokeDash, _ = strconv.ParseFloat(obj.Style.StrokeDash.Value, 64)
	}
	if obj.Style.Fill != nil {
		shape.Fill = obj.Style.Fill.Value
	} else if obj.Shape.Value == d2target.ShapeText {
		shape.Fill = "transparent"
	}
	if obj.Style.FillPattern != nil {
		shape.FillPattern = obj.Style.FillPattern.Value
	}
	if obj.Style.FillPatternColor != nil {
		shape.FillPatternColor = obj.Style.FillPatternColor.Value
	}
	if obj.Style.Stroke != nil {
		shape.Stroke = obj.Style.Stroke.Value
	}
	if obj.Style.Shadow != nil {
		shape.Shadow, _ = strconv.ParseBool(obj.Style.Shadow.Value)
	}
	if obj.Style.ThreeDee != nil {
		shape.ThreeDee, _ = strconv.ParseBool(obj.Style.ThreeDee.Value)
	}
	if obj.Style.Multiple != nil {
		shape.Multiple, _ = strconv.ParseBool(obj.Style.Multiple.Value)
	}
	if obj.Style.BorderRadius != nil {
		shape.BorderRadius, _ = strconv.Atoi(obj.Style.BorderRadius.Value)
	}

	if obj.Style.FontColor != nil {
		shape.Color = obj.Style.FontColor.Value
	}
	if obj.Style.Italic != nil {
		shape.Italic, _ = strconv.ParseBool(obj.Style.Italic.Value)
	}
	if obj.Style.Bold != nil {
		shape.Bold, _ = strconv.ParseBool(obj.Style.Bold.Value)
	}
	if obj.Style.Underline != nil {
		shape.Underline, _ = strconv.ParseBool(obj.Style.Underline.Value)
	}
	if obj.Style.Font != nil {
		shape.FontFamily = obj.Style.Font.Value
	}
	if obj.Style.DoubleBorder != nil {
		shape.DoubleBorder, _ = strconv.ParseBool(obj.Style.DoubleBorder.Value)
	}
	if obj.IconStyle.BorderRadius != nil {
		shape.IconBorderRadius, _ = strconv.Atoi(obj.IconStyle.BorderRadius.Value)
	}
}

func usesSyntaxHighlighting(language string) bool {
	return language != "" && language != "latex" && language != "markdown"
}

// A port keeps its own ID and connection endpoints. Its box and caption have
// already been placed on the owner's boundary, so all renderers can use the
// ordinary rectangle or text primitives, including a zero-size bare anchor.
func applyPort(shape *d2target.Shape, obj *d2graph.Object, theme *d2themes.Theme) {
	shape.PortMarker = "square"
	if obj.Port != nil && obj.Port.Marker != "" {
		shape.PortMarker = obj.Port.Marker
	}
	shape.SetType(d2target.ShapeRectangle)
	if shape.PortMarker == "tab" {
		shape.BorderRadius = 6
		if theme == nil || !theme.SpecialRules.C4 {
			shape.Fill = color.B5
		}
		return
	}
	if shape.PortMarker == "none" {
		shape.SetType(d2target.ShapeText)
		shape.Fill, shape.Stroke = "transparent", "transparent"
	} else {
		shape.BorderRadius = 2
		shape.Fill = color.N7
	}
	// These captions sit on the owner's fill, unlike text inside a tab.
	if obj.Parent.Style.FontColor != nil {
		shape.Color = obj.Parent.Style.FontColor.Value
	} else if theme != nil && theme.SpecialRules.C4 && obj.Parent.IsContainer() {
		shape.Color = color.N1
	}
}

const (
	defaultLeafRadius      = 6
	defaultContainerRadius = 10
)

func toShape(obj *d2graph.Object, g *d2graph.Graph) d2target.Shape {
	sequence := obj.SequenceTimelineOwner()
	if obj.SequenceLifetimeEvent() == "delete" {
		mark := d2target.BaseShape()
		mark.SetType(d2target.ShapeText)
		mark.ID, mark.SequenceRole = obj.AbsID(), "delete"
		mark.Pos = d2target.NewPoint(int(obj.TopLeft.X), int(obj.TopLeft.Y))
		mark.Width, mark.Height = int(obj.Width), int(obj.Height)
		mark.ZIndex, mark.Level = obj.ZIndex, int(obj.Level())
		mark.Fill, mark.Stroke, mark.StrokeWidth = "transparent", color.B1, 2
		if stroke := obj.Parent.Style.Stroke; stroke != nil {
			mark.Stroke = stroke.Value
		}
		if opacity := obj.Parent.Style.Opacity; opacity != nil {
			mark.Opacity, _ = strconv.ParseFloat(opacity.Value, 64)
		}
		return *mark
	}
	if sequence != nil && obj.IsSequenceDiagramActorRepeat() {
		// Resolve the appearance against the original participant so defaults
		// derived from its theme, nesting, or structured content stay identical.
		actor := obj.SequenceDiagramActor()
		repeated := toShape(actor, g)
		repeated.ID = obj.AbsID()
		repeated.Pos = d2target.NewPoint(int(obj.TopLeft.X), int(obj.TopLeft.Y))
		repeated.Width, repeated.Height = int(obj.Width), int(obj.Height)
		repeated.ZIndex, repeated.Level = obj.ZIndex, int(obj.Level())
		repeated.SequenceRole = "repeat"
		if repeated.Tooltip != "" || repeated.Link != "" {
			repeated.SequenceRepeatOf = actor.AbsID()
		}
		return repeated
	}
	if sequence != nil && obj.IsSequenceDiagramActor() && len(obj.ChildrenArray) > 0 {
		// The actor's children belong to the timeline. Theme its header as
		// a leaf, even when it has notes, activations or repeated headers.
		appearance := *obj
		appearance.Children = nil
		appearance.ChildrenArray = nil
		obj = &appearance
	}
	shape := d2target.BaseShape()
	shape.SetType(obj.Shape.Value)
	// Sequence v2 containers use ordinary rectangle geometry in every renderer.
	switch obj.Shape.Value {
	case d2target.ShapeSequenceDiagramV2, d2target.ShapeSequenceDiagramEdgeGroup, d2target.ShapeSequenceDiagramActorGroup:
		shape.SetType(d2target.ShapeRectangle)
	}
	if obj.IsSequenceDiagramV2() {
		shape.SequenceRole = "container"
	} else if sequence != nil {
		shape.SequenceAppendixLeft = obj.SequenceAppendixLeft
		switch {
		case obj.IsSequenceDiagramBranch():
			shape.SetType(d2target.ShapeText)
			shape.SequenceRole = "branch"
		case obj.IsSequenceDiagramActorGroup(), obj.IsSequenceDiagramGroup():
			shape.SequenceRole = "group"
			if obj.IsSequenceDiagramGroup() {
				shape.BorderRadius = d2target.SequenceFrameRadius
			} else {
				shape.BorderRadius = 12
			}
		case obj.IsSequenceDiagramActor():
			shape.SequenceRole = "actor"
			if shape.Type == "" || shape.Type == d2target.ShapeRectangle {
				shape.BorderRadius = 6
			}
		case obj.IsSequenceDiagramSpan():
			shape.SequenceRole = "span"
			shape.BorderRadius = 2
		case obj.IsSequenceDiagramNote():
			shape.SequenceRole = "note"
			shape.WrappedLabel = obj.WrappedLabel
		default:
			shape.SequenceRole = "event"
		}
	}
	shape.ID = obj.AbsID()
	shape.Classes = obj.Classes
	shape.ZIndex = obj.ZIndex
	shape.Level = int(obj.Level())
	shape.Pos = d2target.NewPoint(int(obj.TopLeft.X), int(obj.TopLeft.Y))
	if obj.MotionOffset != nil {
		shape.MotionOffset = obj.MotionOffset.Copy()
	}
	shape.Width = int(obj.Width)
	shape.Height = int(obj.Height)
	shape.Language = obj.Language
	shape.CodeFontColor = obj.Style.FontColor != nil && usesSyntaxHighlighting(obj.Language)

	text := obj.Text()
	shape.Bold = text.IsBold
	shape.Italic = text.IsItalic
	shape.FontSize = text.FontSize

	if !obj.IsSequenceDiagram() && obj.OuterSequenceDiagram() == nil {
		if obj.IsContainer() {
			if shape.Type == "" || shape.Type == d2target.ShapeRectangle {
				shape.BorderRadius = defaultContainerRadius
			}
			if obj.Shape.Value != d2target.ShapeSequenceDiagramEdgeGroup && obj.Style.Stroke == nil && obj.Style.Opacity == nil {
				shape.StrokeOpacity = 0.30
			}
		} else {
			if shape.Type == "" || shape.Type == d2target.ShapeRectangle {
				shape.BorderRadius = defaultLeafRadius
			}
		}
	}

	shape.StrokeWidth = obj.StrokeWidth()
	if obj.IsSequenceDiagramGroup() {
		// An authored frame fill tints the participant groups beneath it.
		// Unstyled v2 frames use a solid, theme-appropriate shade by depth.
		shape.Blend = obj.Style.Fill != nil || !obj.OuterSequenceDiagram().IsSequenceDiagramV2()
	}

	applyStyles(shape, obj)
	applyTheme(shape, obj, g.Theme)
	if g.Theme != nil && ((g.Theme.SpecialRules.OuterContainerDoubleBorder && obj.Level() == 1 && obj.IsContainer()) || g.Theme.SpecialRules.C4) {
		shape.StrokeOpacity = 0
	}
	shape.Color = text.GetColor(shape.Italic)
	if g.Theme != nil && g.Theme.SpecialRules.C4 {
		if obj.Style.FontColor == nil {
			// Plain text, a name beside its shape and any text of a transparent
			// shape sit on the page or on a container, not on a box. Markdown
			// beside a shape brings the fill along, as does the title of a
			// frame, and a port's caption sits on its owner.
			fill := obj.Style.Fill
			onPage := obj.Shape.Value != d2target.ShapePort && obj.LabelFill == nil &&
				(fill == nil && obj.Shape.Value == d2target.ShapeText ||
					fill != nil && isTransparentPaint(fill.Value) ||
					obj.LabelPosition != nil && label.FromString(*obj.LabelPosition).IsOutside() &&
						!obj.IsSequenceDiagramGroup() && (obj.Language == "" || obj.Language == "latex"))
			if obj.IsContainer() || onPage && !onDarkFill(obj) {
				shape.Color = color.N1
			} else {
				shape.Color = color.N7
			}
		}
	}
	if obj.Shape.Value == d2target.ShapePort {
		applyPort(shape, obj, g.Theme)
	}
	if g.Theme != nil && g.Theme.SpecialRules.NoCornerRadius && obj.Style.BorderRadius == nil {
		shape.BorderRadius = 0
	}
	applyStyles(shape, obj)
	if obj.Shape.Value == d2target.ShapePort && shape.PortMarker == "none" {
		shape.Fill, shape.Stroke = "transparent", "transparent"
		shape.StrokeWidth = 0
		shape.StrokeDash = 0
		shape.BorderRadius = 0
		shape.Shadow = false
		shape.DoubleBorder = false
		shape.ThreeDee = false
		shape.Multiple = false
		shape.FillPattern = ""
	}

	switch strings.ToLower(obj.Shape.Value) {
	case d2target.ShapeClass:
		shape.Class = *obj.Class
		// The label is the header for classes and tables, which is set in client to be 4 px larger than the object's set font size
		shape.FontSize -= d2target.HeaderFontAdd
	case d2target.ShapeSQLTable:
		shape.SQLTable = *obj.SQLTable
		shape.FontSize -= d2target.HeaderFontAdd
	case d2target.ShapeCloud:
		if obj.ContentAspectRatio != nil {
			shape.ContentAspectRatio = go2.Pointer(*obj.ContentAspectRatio)
		}
	}
	// The usual backdrops of frame titles and branch captions are box fills in
	// C4, too dark for its container text. A light one suits dark themes too.
	c4Caption := g.Theme != nil && g.Theme.SpecialRules.C4 && obj.Style.FontColor == nil
	if obj.IsSequenceDiagramBranch() {
		shape.StrokeWidth = 0
		// The caption paints above activations. Keep its small backdrop on
		// that same layer, instead of filling the entire branch compartment.
		if obj.Style.Fill == nil {
			shape.Fill = "transparent"
			shape.LabelFill = obj.Parent.GetFill()
			if obj.Parent.Style.Fill != nil {
				shape.LabelFill = obj.Parent.Style.Fill.Value
			} else if c4Caption {
				shape.LabelFill, shape.Color = color.AA5, color.N1
			}
		} else {
			shape.LabelFill = shape.Fill
		}
	}
	shape.Label = text.Text
	shape.LabelWidth = text.Dimensions.Width
	shape.MarkdownWrapped = obj.MarkdownWrapped

	shape.LabelHeight = text.Dimensions.Height
	if obj.LabelPosition != nil {
		shape.LabelPosition = *obj.LabelPosition
		if shape.HasSequenceFrameTitle() && obj.Attributes.LabelPosition == nil {
			// A border title sits partly on the diagram background, including
			// in C4 where an ordinary node can have white text.
			if obj.Style.FontColor == nil {
				shape.Color = color.B1
			}
		} else if obj.IsSequenceDiagramGroup() {
			shape.LabelFill = shape.Fill
			if obj.LabelFill != nil {
				shape.LabelFill = obj.LabelFill.Value
			} else if obj.Shape.Value == d2target.ShapeSequenceDiagramEdgeGroup && obj.Style.Fill == nil {
				shape.LabelFill = color.B4
				if c4Caption {
					shape.LabelFill, shape.Color = color.AA5, color.N1
				}
			}
		}
	}

	if obj.Tooltip != nil {
		shape.Tooltip = obj.Tooltip.Value
	}
	if obj.TooltipPosition != nil {
		shape.TooltipPosition = obj.TooltipPosition.Value
	}
	shape.Annotation = toAnnotation(obj.Annotation, defaultAnnotationMark(obj))
	if obj.Style.Animated != nil {
		shape.Animated, _ = strconv.ParseBool(obj.Style.Animated.Value)
	}
	if obj.Link != nil {
		shape.Link = obj.Link.Value
		shape.PrettyLink = toPrettyLink(g, obj.Link.Value)
	}
	shape.Icon = obj.Icon
	shape.ImageFit = obj.ImageFit
	shape.ImagePosition = obj.ImagePosition
	if obj.IconPosition != nil {
		shape.IconPosition = *obj.IconPosition
	}

	return *shape
}

func toPrettyLink(g *d2graph.Graph, link string) string {
	u, err := url.ParseRequestURI(link)
	if err == nil && u.Host != "" && len(u.RawPath) > 30 {
		return u.Scheme + "://" + u.Host + u.RawPath[:10] + "..." + u.RawPath[len(u.RawPath)-10:]
	} else if err != nil {
		linkKey, err := d2parser.ParseKey(link)
		if err != nil {
			return link
		}
		rootG := g
		for rootG.Parent != nil {
			rootG = rootG.Parent
		}
		var prettyLink []string
	FOR:
		for i := 0; i < len(linkKey.Path); i++ {
			p := linkKey.Path[i].Unbox().ScalarString()
			if i > 0 {
				switch p {
				case "layers", "scenarios", "steps":
					continue FOR
				}
				rootG = rootG.GetBoard(p)
				if rootG == nil {
					return link
				}
			}
			if rootG.Root.Label.MapKey != nil {
				prettyLink = append(prettyLink, rootG.Root.Label.Value)
			} else {
				prettyLink = append(prettyLink, rootG.Name)
			}
		}
		for _, l := range prettyLink {
			// If any part of it is blank, "x > > y" looks stupid, so just use the last
			if l == "" {
				return prettyLink[len(prettyLink)-1]
			}
		}
		return strings.Join(prettyLink, " > ")
	}
	return link
}

// Re-sample a moving host at the same fraction of its painted path.
// Long runs and tight bends need not move by the same amount.
func attachmentOffset(host *d2graph.Edge, at float64, theme *d2themes.Theme) geo.Point {
	if host.Src.MotionOffset == nil && host.Dst.MotionOffset == nil {
		return geo.Point{}
	}
	moved := ToConnection(host, theme)
	path := moved.EndpointMotionPath(host.EndpointStrokeWidths())
	q := path.PointAt(at * path.Length())
	static, src, dst := *host, *host.Src, *host.Dst
	src.MotionOffset, dst.MotionOffset = nil, nil
	static.Src, static.Dst = &src, &dst
	base := ToConnection(&static, theme)
	path = base.EndpointMotionPath(host.EndpointStrokeWidths())
	p := path.PointAt(at * path.Length())
	return geo.Point{X: q.X - p.X, Y: q.Y - p.Y}
}

// ToConnection builds the render-target representation of a routed edge.
func ToConnection(edge *d2graph.Edge, theme *d2themes.Theme) d2target.Connection {
	var connection d2target.Connection
	ExportConnectionForLayout(&connection, edge, theme)
	connection.ID = edge.AbsID()
	connection.Src = edge.Src.AbsID()
	connection.Dst = edge.Dst.AbsID()
	// Retain the authored ID, but attach creation to the real header.
	if edge.Src.SequenceLifetimeEvent() == "create" {
		connection.Src = edge.Src.Parent.AbsID()
	}
	if edge.Dst.SequenceLifetimeEvent() == "create" {
		connection.Dst = edge.Dst.Parent.AbsID()
	}
	return connection
}

// ExportConnectionForLayout writes the same geometry and styles as ToConnection,
// omitting the three formatted IDs. A clearance check may try several
// positions for the same edge before the diagram is exported. Use
// the returned adjustment to try a different layout label fraction.
func ExportConnectionForLayout(connection *d2target.Connection, edge *d2graph.Edge, theme *d2themes.Theme) LabelAdjustment {
	*connection = *d2target.BaseConnection()
	if scope := edge.Src.SequenceTimelineOwner(); scope != nil {
		switch {
		case edge.Dst.IsSequenceDiagramBranch() && edge.Dst.Parent == edge.Src:
			connection.SequenceRole = "divider"
		case d2sequence.IsLifelineEnd(edge.Dst):
			connection.SequenceRole = "lifeline"
		case edge.Dst.SequenceTimelineOwner() == scope:
			connection.SequenceRole = "message"
			connection.SequenceLost = edge.IsLostSequenceMessage()
		}
	}
	connection.SequenceNumber = edge.SequenceNumber
	connection.SequenceNumberText = edge.SequenceNumberText
	connection.SequenceNumberStyle = edge.SequenceNumberStyle
	connection.WrappedLabel = edge.WrappedLabel
	connection.SequenceNumberWidth = edge.SequenceNumberWidth
	connection.SequenceEndpointSide = edge.SequenceEndpointSide
	connection.FlipEndpointLabels = edge.FlipEndpointLabels
	connection.SequenceLabelOffsetY = edge.SequenceLabelOffsetY
	connection.SequenceReplyInset = edge.SequenceReplyInset
	connection.SrcIsConnection = edge.SrcEdge != nil
	connection.DstIsConnection = edge.DstEdge != nil
	connection.Classes = edge.Classes
	connection.ZIndex = edge.ZIndex
	// Keep even a forward reference above its host. Otherwise the host
	// stroke would run through the middle of a hollow circle.
	if edge.SrcEdge != nil {
		connection.ZIndex = max(connection.ZIndex, edge.SrcEdge.ZIndex+1)
	}
	if edge.DstEdge != nil {
		connection.ZIndex = max(connection.ZIndex, edge.DstEdge.ZIndex+1)
	}
	text := edge.Text()

	connection.SrcArrow, connection.DstArrow = edge.Arrowheads()
	if edge.SrcArrowhead != nil && edge.SrcArrowhead.Label.Value != "" {
		connection.SrcLabel = exportArrowheadLabel(edge, edge.SrcArrowhead, theme)
	}
	if edge.DstArrowhead != nil && edge.DstArrowhead.Label.Value != "" {
		connection.DstLabel = exportArrowheadLabel(edge, edge.DstArrowhead, theme)
	}
	if theme != nil && theme.SpecialRules.NoCornerRadius {
		connection.BorderRadius = 0
	}
	if edge.Style.BorderRadius != nil {
		connection.BorderRadius, _ = strconv.ParseFloat(edge.Style.BorderRadius.Value, 64)
	}

	if edge.Style.Opacity != nil {
		connection.Opacity, _ = strconv.ParseFloat(edge.Style.Opacity.Value, 64)
	}

	if edge.Style.StrokeDash != nil {
		connection.StrokeDash, _ = strconv.ParseFloat(edge.Style.StrokeDash.Value, 64)
	} else if edge.IsSequenceSeparator() {
		connection.StrokeDash = 2
	}
	connection.Stroke = edge.GetStroke(connection.StrokeDash)
	if connection.SequenceRole == "divider" {
		connection.Stroke = edge.Src.GetStroke(connection.StrokeDash)
		if connection.Stroke == color.N3 && theme != nil && !theme.SpecialRules.C4 && theme.Colors.Neutrals.N3 == theme.Colors.Neutrals.N7 {
			// Origami uses the canvas color for N3. Take the lifelines' N5
			// at full opacity. C4 has its own line color below.
			connection.Stroke = color.N5
		} else if edge.Style.Stroke == nil && edge.Style.Opacity == nil {
			connection.Opacity = 0.65
		}
	}
	// Generated lines follow the visibility of their actor or frame.
	// Preserve the theme's relative tint on lifelines and branch dividers.
	if (connection.SequenceRole == "lifeline" || connection.SequenceRole == "divider") && edge.Src.Style.Opacity != nil {
		alpha, _ := strconv.ParseFloat(edge.Src.Style.Opacity.Value, 64)
		connection.Opacity *= alpha
	}
	if edge.Style.Stroke != nil {
		connection.Stroke = edge.Style.Stroke.Value
	}

	connection.StrokeWidth = edge.StrokeWidth()

	if edge.Style.Fill != nil {
		if !isTransparentPaint(edge.Style.Fill.Value) {
			connection.Fill = edge.Style.Fill.Value
		} else if connection.SequenceRole == "message" && edge.Language != "" && edge.Language != "latex" {
			// Distinguish an explicit transparent code panel from the default.
			connection.Fill = color.None
		}
	} else if (edge.Language == "" && connection.SequenceRole != "divider" && connection.SequenceRole != "lifeline" ||
		(edge.Language == "markdown" || edge.Language == "latex") && connection.SequenceRole == "message") && !isRootFillTransparent(edge) {
		if connection.Fill = labelWash(edge, theme); connection.Fill != "" {
			connection.FillOpacity = d2target.DEFAULT_LABEL_FILL_OPACITY
		}
	}

	connection.FontSize = text.FontSize
	connection.Italic = text.IsItalic

	if edge.Style.Animated != nil {
		connection.Animated, _ = strconv.ParseBool(edge.Style.Animated.Value)
	}

	if edge.Tooltip != nil {
		connection.Tooltip = edge.Tooltip.Value
	}
	connection.Annotation = toAnnotation(edge.Annotation, d2target.AnnotationTrace)
	edge.ExportIcon(connection)

	if edge.Style.Italic != nil {
		connection.Italic, _ = strconv.ParseBool(edge.Style.Italic.Value)
	}

	connection.Color = color.N2
	if connection.SequenceRole == "message" && connection.StrokeDash == 0 && !edge.IsSequenceSeparator() && edge.Language == "" {
		connection.Color = color.N1
	}
	if edge.Style.FontColor != nil {
		connection.Color = edge.Style.FontColor.Value
	}
	connection.Bold = text.IsBold
	if edge.Style.Underline != nil {
		connection.Underline, _ = strconv.ParseBool(edge.Style.Underline.Value)
	}
	if theme != nil && theme.SpecialRules.Mono {
		connection.FontFamily = "mono"
	}
	if edge.Style.Font != nil {
		connection.FontFamily = edge.Style.Font.Value
	}
	if edge.Link != nil {
		connection.Link = edge.Link.Value
	}
	connection.Label = text.Text
	connection.LabelWidth = text.Dimensions.Width
	connection.LabelHeight = text.Dimensions.Height
	connection.Language = edge.Language
	connection.CodeFontColor = edge.Style.FontColor != nil && usesSyntaxHighlighting(edge.Language)

	if edge.LabelPosition != nil {
		connection.LabelPosition = *edge.LabelPosition
		// The layout can move a standalone icon along a wait or crossing
		// message to clear a bar. Preserve the default inline icon elsewhere.
		if edge.IconPosition == nil && edge.Attributes.LabelPosition == nil && !connection.HasLabel() && connection.HasStaticIcon() &&
			(edge.IsSequenceSeparator() || connection.SequenceRole == "message" && *edge.LabelPosition == label.UnlockedMiddle.String()) {
			connection.IconPosition = *edge.LabelPosition
		}
	}
	if edge.LabelPercentage != nil {
		connection.LabelPercentage = float64(float32(*edge.LabelPercentage))
	}
	// Keep the existing routed shape and move each port with its pin. A
	// shared displacement translates every bend and control point rigidly.
	var from, to geo.Point
	if edge.Src.MotionOffset != nil {
		from = *edge.Src.MotionOffset
	}
	if edge.Dst.MotionOffset != nil {
		to = *edge.Dst.MotionOffset
	}
	if edge.SrcEdge != nil {
		from = attachmentOffset(edge.SrcEdge, edge.SrcEdgePosition, theme)
	}
	if edge.DstEdge != nil {
		to = attachmentOffset(edge.DstEdge, edge.DstEdgePosition, theme)
	}
	route := edge.Route
	if connection.SequenceRole == "divider" && len(route) == 2 {
		// Shapes export integer bounds. Join the divider to those exact
		// frame borders even when layout placed a participant on a half pixel.
		x, y := float64(int(edge.Src.TopLeft.X)), float64(int(edge.Dst.TopLeft.Y))
		route = []*geo.Point{geo.NewPoint(x, y), geo.NewPoint(x+float64(int(edge.Src.Width)), y)}
	}
	connection.Route = make([]*geo.Point, 0, len(route))
	for i := range route {
		p := route[i].Copy()
		p.TruncateDecimals()
		p.TruncateFloat32()
		if (from != (geo.Point{}) || to != (geo.Point{})) && len(route) > 1 {
			t := float64(i) / float64(len(route)-1)
			p.X += from.X + (to.X-from.X)*t
			p.Y += from.Y + (to.Y-from.Y)*t
		}
		connection.Route = append(connection.Route, p)
	}

	adj := roundConnectionPorts(connection, edge, theme)
	connection.IsCurve = edge.IsCurve
	// The last turn of a wire may be closer to its endpoint than the
	// corner radius. Keep both terminal tangents pointing forward after
	// the renderer applies its stroke insets.
	if !edge.IsCurve && len(route) > 2 {
		if edge.Src.InCycle() || edge.Dst.InCycle() {
			connection.MotionCorners = true
		} else {
			src, dst := edge.EndpointStrokeWidths()
			connection.MotionCorners = connection.NeedsMotionCorners(connection.Route, src, dst)
		}
	}

	if theme != nil && theme.SpecialRules.C4 {
		// Sequence messages use dashes to distinguish replies and waits.
		if edge.Style.StrokeDash == nil && connection.SequenceRole != "message" {
			connection.StrokeDash = 5
		}
		if edge.Style.Stroke == nil {
			connection.Stroke = color.AA4
		}
		if edge.Style.FontColor == nil {
			connection.Color = color.N2
		}
	}

	if connection.IconAnimation != nil && edge.Label.Value != "" {
		connection.IconLabelInsets = connection.EndpointInsets(edge.EndpointStrokeWidths())
	}
	return adj
}

// Index the vertical extents so a long sequence with many disjoint bars
// only checks the ones that can reach each message's row.
type captionObstacle struct {
	left, right            float64
	top, bottom, maxBottom float64
}

func indexCaptionObstacles(obstacles []captionObstacle) {
	sort.Slice(obstacles, func(i, j int) bool { return obstacles[i].top < obstacles[j].top })
	for i := range obstacles {
		obstacles[i].maxBottom = obstacles[i].bottom
		if i > 0 {
			obstacles[i].maxBottom = max(obstacles[i].maxBottom, obstacles[i-1].maxBottom)
		}
	}
}

func overlapsCaption(c *d2target.Connection, obstacles []captionObstacle) bool {
	if len(obstacles) == 0 || !c.HasLabel() || len(c.Route) < 2 {
		return false
	}
	p := c.GetLabelTopLeft()
	if p == nil {
		return false
	}
	x, y, w, h := c.LabelFillBounds(math.Round(p.X), math.Round(p.Y))
	first := sort.Search(len(obstacles), func(i int) bool { return obstacles[i].maxBottom > y })
	for _, o := range obstacles[first:] {
		if o.top >= y+h {
			break
		}
		if o.bottom > y && o.left < x+w && o.right > x {
			return true
		}
	}
	return false
}

func exportArrowheadLabel(edge *d2graph.Edge, attrs *d2graph.Attributes, theme *d2themes.Theme) *d2target.Text {
	mText := edge.ArrowheadText(attrs)
	label := &d2target.Text{
		Label:       attrs.Label.Value,
		FontSize:    mText.FontSize,
		FontFamily:  "default",
		Color:       d2target.FG_COLOR,
		Bold:        mText.IsBold,
		Italic:      mText.IsItalic,
		LabelWidth:  attrs.LabelDimensions.Width,
		LabelHeight: attrs.LabelDimensions.Height,
	}
	if theme != nil && theme.SpecialRules.Mono {
		label.FontFamily = "mono"
	}
	if attrs.Style.Font != nil {
		label.FontFamily = attrs.Style.Font.Value
	}
	if attrs.Style.Underline != nil {
		label.Underline, _ = strconv.ParseBool(attrs.Style.Underline.Value)
	}
	if attrs.Style.FontColor != nil {
		label.Color = attrs.Style.FontColor.Value
	}

	fillExplicit := attrs.Style.Fill != nil
	fillTransparent := fillExplicit && isTransparentPaint(attrs.Style.Fill.Value)
	strokeExplicit := attrs.Style.Stroke != nil
	strokeTransparent := strokeExplicit && isTransparentPaint(attrs.Style.Stroke.Value)

	strokeWidth := d2target.DEFAULT_ENDPOINT_LABEL_STROKE_WIDTH
	if attrs.Style.StrokeWidth != nil {
		strokeWidth = d2graph.ParseStrokeWidth(attrs.Style.StrokeWidth)
	}

	if !fillExplicit {
		label.LabelFill = color.B5
		if theme != nil && theme.SpecialRules.C4 {
			// C4's B5 is the dark outline of root shapes, not a pale tint.
			label.LabelFill = color.N7
		}
	} else if !fillTransparent {
		label.LabelFill = attrs.Style.Fill.Value
	}

	if strokeExplicit {
		if !strokeTransparent && strokeWidth > 0 {
			label.LabelStroke = attrs.Style.Stroke.Value
			label.LabelStrokeWidth = strokeWidth
		}
	} else if !fillExplicit && strokeWidth > 0 {
		label.LabelStroke = color.B2
		label.LabelStrokeWidth = strokeWidth
	}

	if attrs.Style.BorderRadius != nil {
		r, _ := strconv.ParseFloat(attrs.Style.BorderRadius.Value, 64)
		label.LabelBorderRadius = &r
	} else if theme != nil && theme.SpecialRules.NoCornerRadius {
		r := 0.0
		label.LabelBorderRadius = &r
	}

	if attrs.Style.Opacity != nil {
		o, _ := strconv.ParseFloat(attrs.Style.Opacity.Value, 64)
		label.LabelOpacity = &o
	}

	return label
}

func isTransparentPaint(paint string) bool {
	return paint == "" || strings.EqualFold(paint, color.None) || strings.EqualFold(paint, "transparent")
}

// onDarkFill reports whether the author painted what is behind a shape too dark
// for the blue text of C4.
func onDarkFill(obj *d2graph.Object) bool {
	// The frame around a sequence event is not a parent of the event.
	return darkSurface(obj.Parent) || obj.OuterSequenceDiagram() != nil &&
		len(obj.References) > 0 && darkSurface(obj.References[0].ScopeObj)
}

func darkSurface(obj *d2graph.Object) bool {
	for ; obj != nil; obj = obj.Parent {
		fill := obj.Style.Fill
		if fill == nil || isTransparentPaint(fill.Value) {
			continue
		}
		luminance, err := color.Luminance(fill.Value)
		if gradient, gradientErr := color.ParseGradient(fill.Value); gradientErr == nil {
			luminance, err = 0, nil
			for _, stop := range gradient.ColorStops {
				l, _ := color.Luminance(stop.Color)
				luminance += l / float64(len(gradient.ColorStops))
			}
		}
		if obj.IsSequenceDiagramGroup() {
			// Frames are painted at half strength over what is behind them.
			if err == nil && (1+luminance)/2 < .55 {
				return true
			}
			continue
		} else if obj.SequenceTimelineOwner() != nil && !obj.IsSequenceDiagramActorGroup() {
			// The items on a lifeline are not drawn on its participant.
			continue
		}
		return err == nil && luminance < .55
	}
	return false
}

func isRootFillTransparent(edge *d2graph.Edge) bool {
	if edge == nil || edge.Src == nil || edge.Src.Graph == nil || edge.Src.Graph.Root == nil {
		return false
	}
	if edge.Src.Graph.Root.Style.Fill == nil {
		return false
	}
	return isTransparentPaint(edge.Src.Graph.Root.Style.Fill.Value)
}

// labelWash is the color of the patch behind a connection's label. The theme's
// canvas suits the theme's text and any other that reads on it. A label that is
// lost on the canvas, such as white in a light theme, was matched to the fill
// it is drawn on, so its patch blends into that. The theme's own fills are as
// light as its canvas: look through them.
func labelWash(edge *d2graph.Edge, theme *d2themes.Theme) string {
	if edge.Style.FontColor == nil {
		return color.N7
	}
	luminance, _ := color.Luminance(edge.Style.FontColor.Value)
	if theme != nil && theme.IsDark() {
		luminance = 1 - luminance
	}
	// Past this the contrast falls under 3:1.
	if luminance < .6 {
		return color.N7
	}
	surface := edge.Src
	if refs := edge.References; len(refs) > 0 && refs[0].ScopeObj.OuterSequenceDiagram() != nil {
		// The frame around a message does not contain its actors.
		surface = refs[0].ScopeObj
	}
	for ; surface != nil; surface = surface.Parent {
		fill := surface.Style.Fill
		if fill == nil || isTransparentPaint(fill.Value) {
			continue
		}
		// A group's fill is painted at half strength. Like a gradient or a
		// see-through container it has no one color to blend into.
		if surface.IsSequenceDiagramGroup() {
			return ""
		}
		// Messages are drawn between the actors, not on them.
		if surface.OuterSequenceDiagram() != nil || !edge.Dst.IsDescendantOf(surface) || surface == edge.Src && surface == edge.Dst {
			continue
		}
		if surface.Style.Opacity != nil || color.IsGradient(fill.Value) {
			return ""
		}
		return fill.Value
	}
	return color.N7
}
