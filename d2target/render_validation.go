package d2target

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/internal/color"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

const (
	// Bound raw render targets before they reach recursive hashing and
	// multi-board rendering. Validation itself remains iterative.
	maxRenderTargetBoardDepth = 1_024
	// MaxRenderTargetBoards includes authored boards and their tween samples.
	MaxRenderTargetBoards = 16_384
)

// ValidateRenderTarget checks the invariants required by renderers which
// consume Diagram JSON directly. Compiler output already satisfies these
// invariants, but callers of the public render API can construct a Diagram
// without going through the compiler.
func ValidateRenderTarget(root *Diagram) error {
	if root == nil {
		return fmt.Errorf("render target is nil")
	}

	type boardEntry struct {
		diagram *Diagram
		path    string
		depth   int
	}

	stack := []boardEntry{{diagram: root, path: "root"}}
	seen := map[*Diagram]string{root: "root"}
	boardCount := 1

	for len(stack) > 0 {
		entry := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if err := validateRenderBoard(entry.diagram, entry.path); err != nil {
			return err
		}

		groups := []struct {
			name     string
			children []*Diagram
		}{
			{name: "layers", children: entry.diagram.Layers},
			{name: "scenarios", children: entry.diagram.Scenarios},
			{name: "steps", children: entry.diagram.Steps},
			{name: "tweenFrames", children: entry.diagram.TweenFrames},
		}
		// Push in reverse so errors follow the renderer's layers, scenarios,
		// steps traversal order without using recursive calls.
		for groupIndex := len(groups) - 1; groupIndex >= 0; groupIndex-- {
			group := groups[groupIndex]
			for childIndex := len(group.children) - 1; childIndex >= 0; childIndex-- {
				child := group.children[childIndex]
				childPath := fmt.Sprintf("%s.%s[%d]", entry.path, group.name, childIndex)
				if child == nil {
					return fmt.Errorf("render target board %s is nil", childPath)
				}
				if group.name == "tweenFrames" && (len(child.Layers) != 0 || len(child.Scenarios) != 0 || len(child.Steps) != 0 || len(child.TweenFrames) != 0) {
					return fmt.Errorf("render target tween frame %s must not contain other boards", childPath)
				}
				childDepth := entry.depth + 1
				if childDepth > maxRenderTargetBoardDepth {
					return fmt.Errorf("render target board tree exceeds depth %d at %s", maxRenderTargetBoardDepth, childPath)
				}
				if firstPath, ok := seen[child]; ok {
					return fmt.Errorf("render target board %s reuses board %s", childPath, firstPath)
				}
				boardCount++
				if boardCount > MaxRenderTargetBoards {
					return fmt.Errorf("render target board tree exceeds %d total boards", MaxRenderTargetBoards)
				}
				seen[child] = childPath
				stack = append(stack, boardEntry{diagram: child, path: childPath, depth: childDepth})
			}
		}
	}

	return nil
}

func validateRenderBoard(diagram *Diagram, path string) error {
	if diagram.Config != nil {
		if err := ValidateAnimateProgressColor(diagram.Config.AnimateProgressColor); err != nil {
			return fmt.Errorf("render target %s.config.animateProgressColor: %w", path, err)
		}
	}
	if len(diagram.TweenFrames) > MaxTweenFrames {
		return fmt.Errorf("render target %s has more than %d tween frames", path, MaxTweenFrames)
	}
	if diagram.TweenDurationMS > MaxTweenDurationMS || diagram.TweenDurationMS < len(diagram.TweenFrames) || (len(diagram.TweenFrames) == 0 && diagram.TweenDurationMS != 0) {
		return fmt.Errorf("render target %s has inconsistent tween duration %dms for %d frames", path, diagram.TweenDurationMS, len(diagram.TweenFrames))
	}
	if c := diagram.Canvas; c != nil && (c.Width <= 0 || c.Height <= 0) {
		return invalidRenderField(path, "canvas", c, "must have positive dimensions")
	}
	if times := diagram.TweenFrameEndsMS; len(times) > 0 {
		if len(times) != len(diagram.TweenFrames) {
			return fmt.Errorf("render target %s requires one end time per tween frame", path)
		}
		for i, ms := range times {
			if ms <= 0 || ms > diagram.TweenDurationMS || (i > 0 && ms <= times[i-1]) {
				return fmt.Errorf("render target %s has invalid tween frame time %dms at index %d", path, ms, i)
			}
		}
	}
	if err := validateRenderFontFamily(diagram.FontFamily, path+".fontFamily"); err != nil {
		return err
	}
	if err := validateRenderFontFamily(diagram.MonoFontFamily, path+".monoFontFamily"); err != nil {
		return err
	}
	if err := validateRenderShapeNumbers(diagram.Root, path+".root"); err != nil {
		return err
	}
	if err := validateRenderAnnotations(diagram.Root.Annotation, diagram.Root.LeavingAnnotation, path+".root", annotationOnBoard); err != nil {
		return err
	}
	for i, targetShape := range diagram.Shapes {
		shapePath := fmt.Sprintf("%s.shapes[%d]", path, i)
		if err := validateRenderShape(targetShape, shapePath); err != nil {
			return err
		}
		if err := validateRenderAnnotations(targetShape.Annotation, targetShape.LeavingAnnotation, shapePath, annotationOnShape); err != nil {
			return err
		}
	}

	diagram = diagram.WithIconLabelInsets()
	for i, connection := range diagram.Connections {
		connectionPath := fmt.Sprintf("%s.connections[%d]", path, i)
		if err := validateRenderConnection(connection, connectionPath); err != nil {
			return err
		}
		if err := validateRenderAnnotations(connection.Annotation, connection.LeavingAnnotation, connectionPath, annotationOnConnection); err != nil {
			return err
		}
	}

	if diagram.Legend != nil {
		for i, targetShape := range diagram.Legend.Shapes {
			if err := validateRenderLegendShape(targetShape, fmt.Sprintf("%s.legend.shapes[%d]", path, i)); err != nil {
				return err
			}
		}
		for i, connection := range diagram.Legend.Connections {
			connectionPath := fmt.Sprintf("%s.legend.connections[%d]", path, i)
			if err := validateRenderLegendConnection(connection, connectionPath); err != nil {
				return err
			}
		}
	}

	return nil
}

func validateRenderLegendShape(targetShape Shape, path string) error {
	// Legend rendering replaces the icon geometry and suppresses the shape's
	// own label. Validate only the numeric fields which survive that projection.
	targetShape.Pos = Point{}
	targetShape.Width = 1
	targetShape.Height = 1
	targetShape.Text.Label = ""
	targetShape.Text.FontSize = 0
	targetShape.Text.LabelWidth = 0
	targetShape.Text.LabelHeight = 0
	return validateRenderShape(targetShape, path)
}

func validateRenderLegendConnection(connection Connection, path string) error {
	// Legend rendering synthesizes its own two-point route and suppresses the
	// connection label. Project the fields it copies before applying numeric
	// validation so harmless unused JSON fields remain compatible.
	legendConnection := *BaseConnection()
	legendConnection.SrcArrow = connection.SrcArrow
	legendConnection.DstArrow = connection.DstArrow
	legendConnection.StrokeDash = connection.StrokeDash
	legendConnection.StrokeWidth = connection.StrokeWidth
	legendConnection.BorderRadius = connection.BorderRadius
	legendConnection.Opacity = connection.Opacity
	if err := validateRenderConnectionNumbers(legendConnection, path); err != nil {
		return err
	}
	if err := validateRenderArrowhead(connection.SrcArrow, path+".srcArrow"); err != nil {
		return err
	}
	return validateRenderArrowhead(connection.DstArrow, path+".dstArrow")
}

type annotationTarget uint8

const (
	annotationOnBoard annotationTarget = iota
	annotationOnShape
	annotationOnConnection
)

func validateRenderAnnotations(current, leaving *Annotation, path string, target annotationTarget) error {
	if err := validateRenderAnnotation(current, path+".annotation", target); err != nil {
		return err
	}
	return validateRenderAnnotation(leaving, path+".leavingAnnotation", target)
}

// A mark must be one its target can carry, and a sampled frame must show a
// forward-running part of it.
func validateRenderAnnotation(a *Annotation, path string, target annotationTarget) error {
	if a == nil {
		return nil
	}
	valid := false
	switch target {
	case annotationOnBoard:
		valid = a.Shape == ""
	case annotationOnShape:
		switch a.Shape {
		case AnnotationCircle, AnnotationBox, AnnotationUnderline, AnnotationBrace, AnnotationCross,
			AnnotationHighlight, AnnotationArrow, AnnotationLasso:
			valid = true
		}
	case annotationOnConnection:
		switch a.Shape {
		case AnnotationTrace, AnnotationCross, AnnotationHighlight, AnnotationArrow:
			valid = true
		}
	}
	if !valid {
		return invalidRenderField(path, "shape", a.Shape, "is not a mark this target can carry")
	}
	// A pen is one color. A gradient or a paint server has no place in a stroke
	// that both renderers draw point by point.
	for field, paint := range map[string]string{"stroke": a.Stroke, "fontColor": a.FontColor} {
		if paint != "" && !color.IsThemeColor(paint) && (color.IsGradient(paint) || !color.ValidColor(paint)) {
			return invalidRenderField(path, field, paint, "must be a named color or a hex code")
		}
	}
	if len(a.Members) > 0 && (target != annotationOnShape || a.Shape != AnnotationLasso) {
		return invalidRenderField(path, "members", a.Members, "belong to a lasso on a shape")
	}
	switch a.Position {
	case "", "top-center", "center-left", "center-right", "bottom-center":
	default:
		return invalidRenderField(path, "position", a.Position, "must be a side of the target")
	}
	if a.LabelWidth < 0 || a.LabelHeight < 0 {
		return invalidRenderField(path, "labelWidth", a.LabelWidth, "and labelHeight must be non-negative")
	}
	if d := a.Drawn; d != nil && !(d[0] >= 0 && d[0] <= d[1] && d[1] <= 1) {
		return invalidRenderField(path, "drawn", *d, "must be an ordered pair of fractions within [0,1]")
	}
	return nil
}

func validateRenderShape(targetShape Shape, path string) error {
	if err := validateRenderShapeNumbers(targetShape, path); err != nil {
		return err
	}
	if targetShape.PortMarker != "" {
		allowed := FindShapeOption(ShapePort, "icon").Values.Allowed
		if !slices.Contains(allowed, targetShape.PortMarker) {
			return invalidRenderField(path, "portMarker", targetShape.PortMarker, "must be one of "+strings.Join(allowed, ", "))
		}
	}
	if targetShape.Type == ShapeImage && targetShape.Icon == nil {
		return fmt.Errorf("render target %s image is missing an icon", path)
	}
	if !targetShape.ImageFit.Valid() {
		return invalidRenderField(path, "imageFit", targetShape.ImageFit, "must be a supported image fit")
	}
	if _, _, ok := targetShape.ImagePosition.Alignment(); !ok {
		return invalidRenderField(path, "imagePosition", targetShape.ImagePosition, "must be a supported image position")
	}
	return nil
}

func validateRenderConnection(connection Connection, path string) error {
	if err := validateRenderConnectionNumbers(connection, path); err != nil {
		return err
	}
	if err := validateRenderArrowhead(connection.SrcArrow, path+".srcArrow"); err != nil {
		return err
	}
	if err := validateRenderArrowhead(connection.DstArrow, path+".dstArrow"); err != nil {
		return err
	}
	if len(connection.Route) < 2 {
		return fmt.Errorf("render target %s.route must contain at least two points", path)
	}
	if connection.IsCurve && (len(connection.Route)-1)%3 != 0 {
		return fmt.Errorf("render target %s.route must contain 1+3n points for a cubic connection", path)
	}
	routeExtent := connection.StrokeWidth
	if connection.IconAnimation != nil {
		routeExtent = max(routeExtent, float64(connection.IconSize()))
	}
	for i, point := range connection.Route {
		if point == nil {
			return fmt.Errorf("render target %s.route[%d] is nil", path, i)
		}
		if !finiteRenderNumber(point.X) || !finiteRenderNumber(point.Y) {
			return fmt.Errorf("render target %s.route[%d] must contain finite coordinates", path, i)
		}
		pointPath := fmt.Sprintf("%s.route[%d]", path, i)
		if err := validateRenderRouteCoordinate(pointPath, "x", point.X, routeExtent); err != nil {
			return err
		}
		if err := validateRenderRouteCoordinate(pointPath, "y", point.Y, routeExtent); err != nil {
			return err
		}
		if i > 0 {
			previous := connection.Route[i-1]
			dx, dy := point.X-previous.X, point.Y-previous.Y
			lengthSquared := dx*dx + dy*dy
			if !finiteRenderNumber(lengthSquared) || lengthSquared == 0 {
				return fmt.Errorf("render target %s.route[%d:%d] must have a finite, non-zero segment length", path, i-1, i)
			}
		}
	}

	if connection.Label != "" {
		position := label.FromString(connection.LabelPosition)
		if !position.IsEdgePosition() {
			return fmt.Errorf("render target %s.labelPosition %q is not a connection label position", path, connection.LabelPosition)
		}
		if !finiteRenderNumber(connection.LabelPercentage) {
			return fmt.Errorf("render target %s.labelPercentage must be finite", path)
		}
		labelTopLeft := connection.GetLabelTopLeft()
		if labelTopLeft == nil || !finiteRenderNumber(labelTopLeft.X) || !finiteRenderNumber(labelTopLeft.Y) {
			return fmt.Errorf("render target %s.labelPosition does not resolve to a finite point on the route", path)
		}
	}

	for _, endpoint := range []struct {
		name  string
		label *Text
		isDst bool
	}{
		{name: "srcLabel", label: connection.SrcLabel},
		{name: "dstLabel", label: connection.DstLabel, isDst: true},
	} {
		if err := endpoint.label.ValidateEndpointLabelPosition(path + "." + endpoint.name); err != nil {
			return err
		}
		if endpoint.label == nil || endpoint.label.Label == "" {
			continue
		}
		labelTopLeft := connection.GetArrowheadLabelPosition(endpoint.isDst)
		if labelTopLeft == nil || !finiteRenderNumber(labelTopLeft.X) || !finiteRenderNumber(labelTopLeft.Y) {
			return fmt.Errorf("render target %s.%s does not resolve to a finite point on the route", path, endpoint.name)
		}
	}

	return nil
}

func validateRenderArrowhead(arrowhead Arrowhead, path string) error {
	switch arrowhead {
	case NoArrowhead,
		ArrowArrowhead,
		UnfilledTriangleArrowhead,
		TriangleArrowhead,
		LineArrowhead,
		FilledDiamondArrowhead,
		DiamondArrowhead,
		FilledCircleArrowhead,
		CircleArrowhead,
		CrossArrowhead,
		FilledBoxArrowhead,
		BoxArrowhead,
		CfOne,
		CfMany,
		CfOneRequired,
		CfManyRequired:
		return nil
	default:
		return fmt.Errorf("render target %s uses unsupported arrowhead %q", path, arrowhead)
	}
}

func validateRenderFontFamily(family *d2fonts.FontFamily, path string) error {
	if family == nil || *family == "" {
		return nil
	}
	for _, style := range d2fonts.FontStyles {
		font := d2fonts.Font{Family: *family, Style: style}
		face, ok := d2fonts.LookupFace(font)
		if !ok || len(face) == 0 {
			return fmt.Errorf("render target %s %q is not a registered font family", path, *family)
		}
	}
	return nil
}

func validateMotionClip(c *MotionClip, path string) error {
	if c != nil && (c.Width <= 0 || c.Height <= 0) {
		return invalidRenderField(path, "motionClip", c, "must have positive dimensions")
	}
	return nil
}

func validateRenderShapeNumbers(targetShape Shape, path string) error {
	if len(targetShape.PrimaryKey) != 0 {
		if targetShape.Type != ShapeSQLTable || len(targetShape.PrimaryKey) < 2 || len(targetShape.PrimaryKey) > len(targetShape.Columns) {
			return invalidRenderField(path, "primaryKey length", len(targetShape.PrimaryKey), "must contain at least two distinct SQL table column indices")
		}
		seen := make(map[int]bool, len(targetShape.PrimaryKey))
		for _, index := range targetShape.PrimaryKey {
			if index < 0 || index >= len(targetShape.Columns) || seen[index] {
				return invalidRenderField(path, "primaryKey index", index, "must name a distinct SQL table column in range")
			}
			seen[index] = true
		}
		for _, column := range targetShape.Columns {
			if column.HasConstraint(SQLConstraintPrimaryKey) {
				return invalidRenderField(path, "primaryKey", column.Name.Label, "cannot be used with a primary-key column constraint")
			}
		}
	}
	if targetShape.PrimaryKeyLabelWidth < 0 {
		return invalidRenderField(path, "primaryKeyLabelWidth", targetShape.PrimaryKeyLabelWidth, "must be non-negative")
	}
	if r := targetShape.RowReveal; r != nil {
		if targetShape.Type != ShapeSQLTable || r.FullHeight <= 0 || targetShape.Width <= 0 || r.FullHeight < targetShape.Height ||
			len(targetShape.Columns) == 0 || targetShape.Height <= 0 || targetShape.SQLRowHeight() > float64(targetShape.Height) {
			return invalidRenderField(path, "rowReveal", r, "must describe rows within a growing SQL table")
		}
	}
	if b := targetShape.MotionLabelBox; b != nil && (b.Width <= 0 || b.Height <= 0) {
		return invalidRenderField(path, "motionLabelBox", b, "must have positive dimensions")
	}
	if p := targetShape.OutlineProgress; p != nil {
		if err := validateInkProgress(path, "outlineProgress", *p); err != nil {
			return err
		}
	}
	if t := targetShape.SketchFillTransition; t != nil {
		if !validSketchFillPaint(t.From) || !validSketchFillPaint(t.To) {
			return fmt.Errorf("render target %s sketchFillTransition requires solid fills", path)
		}
		if err := validateInkProgress(path, "sketchFillTransition.progress", t.Progress); err != nil {
			return err
		}
	}
	if p := targetShape.MotionOffset; !ValidMotionOffset(p) {
		return invalidRenderField(path, "motionOffset", p, "must be a finite subpixel translation")
	}
	if !finiteRenderNumber(targetShape.MotionScale) || targetShape.MotionScale < 0 || targetShape.MotionScale > 1 {
		return invalidRenderField(path, "motionScale", targetShape.MotionScale, "must be between zero and one")
	}
	if err := validateMotionClip(targetShape.MotionClip, path); err != nil {
		return err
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
			return invalidRenderField(path, field.name, field.value, "must be non-negative")
		}
	}
	if err := validateRenderOpacity(path, targetShape.Opacity); err != nil {
		return err
	}
	if !ValidStrokeWidth(targetShape.StrokeWidth) {
		return invalidRenderField(path, "strokeWidth", targetShape.StrokeWidth, "must be finite, non-negative, and in range")
	}
	if err := validateRenderDash(path, targetShape.StrokeDash, targetShape.StrokeWidth); err != nil {
		return err
	}
	if targetShape.ContentAspectRatio != nil && (!finiteRenderNumber(*targetShape.ContentAspectRatio) || *targetShape.ContentAspectRatio <= 0) {
		return invalidRenderField(path, "contentAspectRatio", *targetShape.ContentAspectRatio, "must be finite and greater than zero")
	}
	if err := validateRenderTextNumbers(path, "", targetShape.Text); err != nil {
		return err
	}
	return validateRenderShapeIntegerBounds(path, targetShape)
}

func validateRenderConnectionNumbers(connection Connection, path string) error {
	if v := connection.SequenceReplyInset; v != 0 && (connection.SequenceRole != "message" || !finiteRenderNumber(v) || v < 0) {
		return invalidRenderField(path, "sequenceReplyInset", v, "requires a finite, non-negative inset on a sequence message")
	}
	if tip := connection.MotionTip; tip != "" && (tip != TraceSource && tip != TraceDestination || connection.IsCurve) {
		return invalidRenderField(path, "motionTip", tip, "requires the source or destination of a polyline trace")
	}
	if v := connection.MotionDashOffset; v != 0 && (!finiteRenderNumber(v) || connection.StrokeDash <= 0 || connection.Animated) {
		return invalidRenderField(path, "motionDashOffset", v, "requires a finite offset on a dashed, non-animated stroke")
	}
	if p := connection.MotionLabel; p != nil {
		if connection.Label == "" {
			return invalidRenderField(path, "motionLabel", p, "requires a connection caption")
		}
		// Caption backgrounds can extend four pixels past the text box.
		caption := Shape{Pos: p.Point, Width: connection.LabelWidth, Height: connection.LabelHeight, StrokeWidth: 8}
		if err := validateRenderShapeIntegerBounds(path+".motionLabel", caption); err != nil {
			return err
		}
		if err := validateRenderOpacity(path+".motionLabel", p.Opacity); err != nil {
			return err
		}
	}
	if err := validateMotionClip(connection.MotionClip, path); err != nil {
		return err
	}
	if !ValidStrokeWidth(connection.StrokeWidth) {
		return invalidRenderField(path, "strokeWidth", connection.StrokeWidth, "must be finite, non-negative, and in range")
	}
	if err := validateRenderOpacity(path, connection.Opacity); err != nil {
		return err
	}
	if err := validateRenderDash(path, connection.StrokeDash, connection.StrokeWidth); err != nil {
		return err
	}
	if !finiteRenderNumber(connection.BorderRadius) || connection.BorderRadius < 0 {
		return invalidRenderField(path, "borderRadius", connection.BorderRadius, "must be finite and non-negative")
	}
	if err := connection.ValidateIconMotion(path); err != nil {
		return err
	}
	if !finiteRenderNumber(connection.IconBorderRadius) || connection.IconBorderRadius < 0 {
		return invalidRenderField(path, "iconBorderRadius", connection.IconBorderRadius, "must be finite and non-negative")
	}
	if !finiteRenderNumber(connection.LabelPercentage) || connection.LabelPercentage < 0 || connection.LabelPercentage > 1 {
		return invalidRenderField(path, "labelPercentage", connection.LabelPercentage, "must be finite and within [0,1]")
	}
	if err := validateRenderTextNumbers(path, "", connection.Text); err != nil {
		return err
	}
	if connection.SrcLabel != nil {
		if err := validateRenderTextNumbers(path, "srcLabel.", *connection.SrcLabel); err != nil {
			return err
		}
	}
	if connection.DstLabel != nil {
		if err := validateRenderTextNumbers(path, "dstLabel.", *connection.DstLabel); err != nil {
			return err
		}
	}
	return nil
}

func validateRenderOpacity(path string, opacity float64) error {
	if !finiteRenderNumber(opacity) || opacity < 0 || opacity > 1 {
		return invalidRenderField(path, "opacity", opacity, "must be finite and within [0,1]")
	}
	return nil
}

// ValidateIconMotion checks retained artwork and the bounded particles used
// by SVG, the native scene builder, and callers constructing targets directly.
func (connection *Connection) ValidateIconMotion(path string) error {
	if connection.IconShape != "" {
		if !slices.Contains(ConnectionIconShapes, connection.IconShape) {
			return invalidRenderField(path, "iconShape", connection.IconShape, "must be one of "+strings.Join(ConnectionIconShapes, ", "))
		}
		if connection.Icon != nil {
			return invalidRenderField(path, "iconShape", connection.IconShape, "cannot be combined with an image URL")
		}
	}
	if connection.IconLabel != "" {
		if err := ValidateConnectionIconLabel(connection.IconLabel); err != nil {
			return invalidRenderField(path, "iconLabel", connection.IconLabel, "must be a single letter or one or two digits")
		}
		if connection.Icon != nil {
			return invalidRenderField(path, "iconLabel", connection.IconLabel, "cannot be combined with an image URL")
		}
	}
	if connection.HasStaticIcon() && connection.Label == "" && !label.FromString(connection.IconPosition).IsEdgePosition() {
		return invalidRenderField(path, "iconPosition", connection.IconPosition, "must identify a connection icon position")
	}
	if a := connection.IconAnimation; a != nil {
		if a.Rate != nil && (!finiteRenderNumber(*a.Rate) || *a.Rate < 0) {
			return invalidRenderField(path, "iconAnimation.rate", *a.Rate, "must be finite and non-negative")
		}
		if a.DurationMS < 0 || a.DurationMS > math.MaxInt64/int64(time.Millisecond) {
			return invalidRenderField(path, "iconAnimation.durationMs", a.DurationMS, "must be a non-negative representable duration in milliseconds")
		}
		if a.Rate != nil && a.DurationMS > 0 {
			return fmt.Errorf("render target %s.iconAnimation: specify either rate or durationMs", path)
		}
	}
	if s := connection.IconSchedule; s != nil && (!s.valid() || connection.IconAnimation == nil || connection.IconPositions != nil) {
		return invalidRenderField(path, "iconSchedule", "invalid", "requires a bounded schedule on a moving connection icon")
	}
	if len(connection.IconPositions) > MaxMovingIconsPerConnection {
		return invalidRenderField(path, "iconPositions", len(connection.IconPositions), "exceeds the maximum simultaneous icon count")
	}
	for i, p := range connection.IconPositions {
		if !finiteRenderNumber(p.X) || !finiteRenderNumber(p.Y) {
			return fmt.Errorf("render target %s.iconPositions[%d] must contain finite coordinates", path, i)
		}
	}
	return nil
}

// ValidMotionOffset reports whether a sampled translation fits inside one
// layout unit on each axis. A nil offset uses the integer layout position.
func ValidMotionOffset(p *geo.Point) bool {
	return p == nil || math.Abs(p.X) < 1 && math.Abs(p.Y) < 1
}

// ValidStrokeWidth checks that a stroke width is finite, nonnegative, and
// produces an outward integer extent representable as an int.
func ValidStrokeWidth(width float64) bool {
	return finiteRenderNumber(width) && width >= 0 && math.Ceil(width) < float64(uint(1)<<(bits.UintSize-1))
}

// StrokeWidthExtent rounds a validated stroke outward for integer layout bounds.
func StrokeWidthExtent(width float64) int {
	return int(math.Ceil(width))
}

func validateRenderDash(path string, dash, strokeWidth float64) error {
	if !finiteRenderNumber(dash) || dash < 0 {
		return invalidRenderField(path, "strokeDash", dash, "must be finite and non-negative")
	}
	if dash > 0 && strokeWidth > 0 {
		dashSize, gapSize := svg.GetStrokeDashAttributes(strokeWidth, dash)
		if !finiteRenderNumber(dashSize) || !finiteRenderNumber(gapSize) || dashSize < 0 || gapSize < 0 {
			return invalidRenderField(path, "strokeDash", dash, "must produce finite non-negative dash lengths with strokeWidth")
		}
	}
	return nil
}

func validateInkProgress(path, field string, progress float64) error {
	if !(progress >= 0 && progress <= 1) {
		return invalidRenderField(path, field, progress, "must be finite and within [0,1]")
	}
	return nil
}

// ValidateEndpointLabelPosition checks sampled positions before a renderer uses
// them to compute integer canvas bounds.
func (text *Text) ValidateEndpointLabelPosition(path string) error {
	if text == nil || text.MotionTopLeft == nil {
		return nil
	}
	pos := text.MotionTopLeft
	if !finiteRenderNumber(pos.X) || !finiteRenderNumber(pos.Y) {
		return invalidRenderField(path, "motionTopLeft", pos, "must contain finite coordinates")
	}
	if err := validateRenderRouteCoordinate(path, "motionTopLeft.x", pos.X, 2*float64(text.LabelWidth)); err != nil {
		return err
	}
	return validateRenderRouteCoordinate(path, "motionTopLeft.y", pos.Y, 2*float64(text.LabelHeight))
}

func validateRenderTextNumbers(path, prefix string, text Text) error {
	if p := text.UnderlineProgress; p != nil {
		if err := validateInkProgress(path, prefix+"underlineProgress", *p); err != nil {
			return err
		}
	}
	if t := text.MarkdownStrike; t != nil {
		if err := validateInkProgress(path, prefix+"markdownStrike.progress", t.Progress); err != nil {
			return err
		}
		if len(t.PlainRanges) > len(text.Label) {
			return fmt.Errorf("render target %s.%smarkdownStrike has more ranges than label bytes", path, prefix)
		}
		last := 0.
		for _, span := range t.PlainRanges {
			if !(span[0] >= last && span[1] > span[0] && span[1] <= 1) {
				return fmt.Errorf("render target %s.%smarkdownStrike.plainRanges must be ordered, nonoverlapping fractions within [0,1]", path, prefix)
			}
			last = span[1]
		}
	}
	for _, field := range []struct {
		name  string
		value int
	}{
		{name: prefix + "fontSize", value: text.FontSize},
		{name: prefix + "labelWidth", value: text.LabelWidth},
		{name: prefix + "labelHeight", value: text.LabelHeight},
	} {
		if field.value < 0 {
			return invalidRenderField(path, field.name, field.value, "must be non-negative")
		}
	}
	if !ValidStrokeWidth(text.LabelStrokeWidth) {
		return invalidRenderField(path, prefix+"labelStrokeWidth", text.LabelStrokeWidth, "must be finite and non-negative")
	}
	if r := text.LabelBorderRadius; r != nil && (!finiteRenderNumber(*r) || *r < 0) {
		return invalidRenderField(path, prefix+"labelBorderRadius", *r, "must be finite and non-negative")
	}
	if o := text.LabelOpacity; o != nil && (!finiteRenderNumber(*o) || *o < 0 || *o > 1) {
		return invalidRenderField(path, prefix+"labelOpacity", *o, "must be finite and within [0,1]")
	}
	return nil
}

func validateRenderShapeIntegerBounds(path string, targetShape Shape) error {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	stroke := StrokeWidthExtent(targetShape.StrokeWidth)
	halfStroke := int64(stroke/2 + stroke%2)
	dx, dy := 0., 0.
	if p := targetShape.MotionOffset; p != nil {
		dx, dy = p.X, p.Y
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
		if _, ok := checkedRenderSub(int64(axis.position), halfStroke-int64(math.Floor(axis.offset)), minInt, maxInt); !ok {
			return invalidRenderField(path, axis.name, axis.position, "must fit bounds arithmetic with strokeWidth")
		}
		end, ok := checkedRenderAdd(int64(axis.position), int64(axis.dimension), minInt, maxInt)
		if !ok {
			return invalidRenderField(path, axis.name, axis.position, "must fit bounds arithmetic with its dimension")
		}
		if _, ok := checkedRenderAdd(end, halfStroke+int64(math.Ceil(axis.offset)), minInt, maxInt); !ok {
			return invalidRenderField(path, axis.name, axis.position, "must fit bounds arithmetic with strokeWidth")
		}
	}
	return nil
}

func validateRenderRouteCoordinate(path, field string, coordinate, strokeWidth float64) error {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	halfStroke := math.Ceil(strokeWidth / 2)
	// BoundingBox floors/ceils route coordinates and converts them to int.
	// Strict comparisons avoid the rounded float64 representation of MaxInt.
	if math.Floor(coordinate)-halfStroke <= float64(minInt) || math.Ceil(coordinate)+halfStroke >= float64(maxInt) {
		return invalidRenderField(path, field, coordinate, "must fit integer bounds arithmetic")
	}
	return nil
}

func checkedRenderAdd(a, value, minInt, maxInt int64) (int64, bool) {
	if value > 0 && a > maxInt-value || value < 0 && a < minInt-value {
		return 0, false
	}
	return a + value, true
}

func checkedRenderSub(a, value, minInt, maxInt int64) (int64, bool) {
	if value > 0 && a < minInt+value || value < 0 && a > maxInt+value {
		return 0, false
	}
	return a - value, true
}

func invalidRenderField(path, field string, value any, requirement string) error {
	return fmt.Errorf("render target %s.%s has invalid value %v: %s", path, field, value, requirement)
}

func finiteRenderNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
