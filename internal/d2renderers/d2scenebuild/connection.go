package d2scenebuild

import (
	"fmt"
	"image/color"
	"math"
	"time"

	"github.com/d2lang/d2/internal/d2renderers/borderplan"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/internal/d2renderers/d2sketch"
	"github.com/d2lang/d2/internal/svg"
	"github.com/d2lang/d2/lib/geo"
)

type connectionPathProvenance uint8

const (
	connectionPathLine connectionPathProvenance = iota
	connectionPathCubic
	connectionPathSmoothCubic
)

type connectionPathSegment struct {
	kind    connectionPathProvenance
	start   d2scene.Point
	command d2scene.PathCommand
}

// A missing entry leaves the original shaft in place. Each group stores its
// combined path at the first paint position and an empty path at later ones.
// A connection already painted by a shape border also has an empty path.
func (b *builder) sharedShaftCommands(eligible func(int) bool, borderOwned map[int]bool) map[int][]d2scene.PathCommand {
	connections := b.diagram.Connections
	groups := borderplan.SharedShaftGroups(connections, b.idToShape, func(i int) bool { return !borderOwned[i] && eligible(i) })
	if len(groups) == 0 && len(borderOwned) == 0 {
		return nil
	}
	paths := make(map[int][]d2scene.PathCommand)
	for i := range borderOwned {
		paths[i] = []d2scene.PathCommand{}
	}
	for first, group := range groups {
		for _, cmd := range borderplan.SharedShaftPath(connections, b.idToShape, group) {
			var op d2scene.PathCommand
			switch cmd.Kind {
			case 'M':
				op = d2scene.MoveTo(cmd.End.X, cmd.End.Y)
			case 'L':
				op = d2scene.LineTo(cmd.End.X, cmd.End.Y)
			case 'C', 'S':
				op = d2scene.CubicTo(cmd.Control1.X, cmd.Control1.Y, cmd.Control2.X, cmd.Control2.Y, cmd.End.X, cmd.End.Y)
			}
			paths[first] = append(paths[first], op)
		}
		for _, i := range group[1:] {
			paths[i] = []d2scene.PathCommand{}
		}
	}
	return paths
}

func (b *builder) buildConnection(connection d2target.Connection, crossingMask *d2scene.Mask, sharedCommands []d2scene.PathCommand) (*d2scene.Node, error) {
	connection.ResolveGradientAngles()
	strokePaint, err := b.paint(connection.Stroke, fmt.Sprintf("connection %q stroke", connection.ID))
	if err != nil {
		return nil, err
	}
	strokeDash := connection.StrokeDash
	if connection.Animated && strokeDash == 0 {
		// Preserve Connection.CSSStyle's implicit animated dash pattern.
		strokeDash = 5
	}
	stroke, err := b.stroke(connection.Stroke, connection.StrokeWidth, strokeDash, d2scene.CapRound, d2scene.JoinRound, fmt.Sprintf("connection %q stroke", connection.ID))
	if err != nil {
		return nil, err
	}
	srcAdjustment, dstAdjustment := connection.ArrowheadAdjustments(b.idToShape)
	path, segments, start, end, err := connectionPath(connection, srcAdjustment, dstAdjustment)
	if err != nil {
		return nil, fmt.Errorf("scene: connection %q: %w", connection.ID, err)
	}
	if stroke != nil {
		stroke.DashOffset = connection.MotionDashOffset
	}
	path.Stroke = stroke
	var forwardTrack, reverseTrack *d2scene.Track
	if connection.Animated && stroke != nil {
		baseOffset, duration, err := animatedConnectionTiming(connection)
		if err != nil {
			return nil, fmt.Errorf("scene: connection %q animation: %w", connection.ID, err)
		}
		stroke.DashOffset = baseOffset
		forward := animatedConnectionTrack(baseOffset, duration, false)
		reverse := animatedConnectionTrack(baseOffset, duration, true)
		forwardTrack = &forward
		reverseTrack = &reverse
	}
	var srcShaft, dstShaft *d2scene.Node
	if connection.Animated && stroke != nil && sharedCommands == nil {
		srcCover := crowsFootCover(connection.SrcArrow, connection.StrokeWidth, b.options.Sketch)
		dstCover := crowsFootCover(connection.DstArrow, connection.StrokeWidth, b.options.Sketch)
		if srcCover > 0 || dstCover > 0 {
			cmds := make([]d2target.ConnectionPathCommand, 0, len(connection.Route))
			for cmd := range connection.PathCommands(srcAdjustment, dstAdjustment) {
				cmds = append(cmds, cmd)
			}
			middle, srcCmds, dstCmds := d2target.TrimPathEnds(cmds, srcCover, dstCover)
			if len(srcCmds) > 0 || len(dstCmds) > 0 {
				var trimErr error
				path, segments, trimErr = scenePathFromCommands(middle, stroke)
				if trimErr != nil {
					return nil, fmt.Errorf("scene: connection %q animation: %w", connection.ID, trimErr)
				}
				if len(srcCmds) > 0 {
					stub, _, trimErr := scenePathFromCommands(srcCmds, undashedStroke(stroke))
					if trimErr != nil {
						return nil, fmt.Errorf("scene: connection %q animation: %w", connection.ID, trimErr)
					}
					srcShaft = animatedConnectionPathNode(connection.ID+":src-shaft", stub, nil, crossingMask)
				}
				if len(dstCmds) > 0 {
					stub, _, trimErr := scenePathFromCommands(dstCmds, undashedStroke(stroke))
					if trimErr != nil {
						return nil, fmt.Errorf("scene: connection %q animation: %w", connection.ID, trimErr)
					}
					dstShaft = animatedConnectionPathNode(connection.ID+":dst-shaft", stub, nil, crossingMask)
				}
			}
		}
	}
	if b.options.Sketch && !connection.Animated {
		path, err = b.sketchConnectionPath(connection, path)
		if err != nil {
			return nil, err
		}
	}

	group := d2scene.NewNode(nil)
	group.ID = connection.ID
	group.Classes = append([]string(nil), connection.Classes...)
	group.Opacity = connection.Opacity
	if pos := connection.GetIconPosition(); pos != nil {
		radius := float64(connection.IconSize()) / 2
		icon, err := b.connectionIcon(connection, connection.ID+":icon", geo.Point{X: pos.X + radius, Y: pos.Y + radius}, strokePaint)
		if err != nil {
			return nil, err
		}
		group.Children = append(group.Children, icon)
	}
	srcArrow, dstArrow := connection.SrcArrow, connection.DstArrow
	junctions, err := b.takeJunctions(&connection, strokePaint)
	if err != nil {
		return nil, err
	}
	var srcArrowNode, dstArrowNode *d2scene.Node
	if connection.SrcArrow != d2target.NoArrowhead {
		arrow, err := b.arrowhead(connection, connection.SrcArrow, false, start, connection.Route[0].VectorTo(connection.Route[1]), strokePaint)
		if err != nil {
			return nil, err
		}
		srcArrowNode = arrow
	}
	if connection.DstArrow != d2target.NoArrowhead {
		last := len(connection.Route) - 1
		arrow, err := b.arrowhead(connection, connection.DstArrow, true, end, connection.Route[last-1].VectorTo(connection.Route[last]), strokePaint)
		if err != nil {
			return nil, err
		}
		dstArrowNode = arrow
	}

	var geometryChildren []*d2scene.Node
	splitDirections := connection.Animated && (srcArrow == d2target.NoArrowhead) == (dstArrow == d2target.NoArrowhead)
	if splitDirections {
		reversePath, forwardPath, err := b.splitAnimatedConnectionPath(path, segments)
		if err != nil {
			return nil, fmt.Errorf("scene: connection %q animation split: %w", connection.ID, err)
		}
		reverseNode := animatedConnectionPathNode(connection.ID+":path:reverse", reversePath, reverseTrack, crossingMask)
		forwardNode := animatedConnectionPathNode(connection.ID+":path:forward", forwardPath, forwardTrack, crossingMask)
		// SVG paints each path's markers after that path's stroke. Interleave
		// the explicit source arrow with the split paths so a two-arrow
		// connection retains path1/marker-start/path2/marker-end z-order.
		geometryChildren = append(geometryChildren, reverseNode)
		if srcShaft != nil {
			geometryChildren = append(geometryChildren, srcShaft)
		}
		if srcArrowNode != nil {
			geometryChildren = append(geometryChildren, srcArrowNode)
		}
		geometryChildren = append(geometryChildren, forwardNode)
		if dstShaft != nil {
			geometryChildren = append(geometryChildren, dstShaft)
		}
		if dstArrowNode != nil {
			geometryChildren = append(geometryChildren, dstArrowNode)
		}
	} else {
		// A non-nil override is the shared shaft's geometry for this paint
		// position. Other members keep their own arrowheads and metadata.
		if sharedCommands != nil {
			path.Commands = sharedCommands
		}
		if len(path.Commands) != 0 {
			pathNode := animatedConnectionPathNode(connection.ID+":path", path, forwardTrack, crossingMask)
			geometryChildren = append(geometryChildren, pathNode)
		}
		if srcShaft != nil {
			geometryChildren = append(geometryChildren, srcShaft)
		}
		if dstShaft != nil {
			geometryChildren = append(geometryChildren, dstShaft)
		}
		if srcArrowNode != nil {
			geometryChildren = append(geometryChildren, srcArrowNode)
		}
		if dstArrowNode != nil {
			geometryChildren = append(geometryChildren, dstArrowNode)
		}
	}
	switch strokePaint.(type) {
	case d2scene.LinearGradient, d2scene.RadialGradient:
		box := connection.GradientBounds()
		transform := d2scene.Translate(box.TopLeft.X, box.TopLeft.Y).Mul(d2scene.Scale(box.Width, box.Height))
		for _, node := range append(geometryChildren, junctions) {
			if err := applyConnectionGradient(node, transform); err != nil {
				return nil, fmt.Errorf("scene: connection %q gradient: %w", connection.ID, err)
			}
		}
	}
	hollowMask, err := b.hollowArrowheadsMask(connection, start, end)
	if err != nil {
		return nil, err
	}
	if hollowMask != nil {
		// Only this connection's own route is cut out of its hollow arrowheads.
		masked := d2scene.NewNode(nil)
		masked.ID = connection.ID + ":hollow-arrowheads"
		masked.Mask = hollowMask
		masked.Children = geometryChildren
		geometryChildren = []*d2scene.Node{masked}
	}
	connection.SrcArrow, connection.DstArrow = srcArrow, dstArrow
	geometry := group
	if b.connectionMask != nil && sharedCommands == nil {
		geometry = d2scene.NewNode(nil)
		geometry.ID = connection.ID + ":geometry"
		geometry.Mask = b.connectionMask
		group.Children = append(group.Children, geometry)
	}
	geometry.Children = append(geometry.Children, geometryChildren...)
	if junctions != nil {
		group.Children = append(group.Children, junctions)
	}
	if connection.IconAnimation != nil {
		if junctions != nil && geometry != group {
			// Moving icons pass over the junctions but stay behind labels.
			geometry = d2scene.NewNode(nil)
			geometry.ID = connection.ID + ":moving-icons"
			geometry.Mask = b.connectionMask
			group.Children = append(group.Children, geometry)
		}
		if err := b.addMovingConnectionIcons(geometry, connection, strokePaint); err != nil {
			return nil, err
		}
	}
	labels, err := b.buildConnectionLabels(connection)
	if err != nil {
		return nil, err
	}
	group.Children = append(group.Children, labels...)
	return group, nil
}

// takeJunctions replaces the arrowheads of connection that are round junctions
// with dots or circles which straddle the host, as in the SVG renderer. That
// holds for sketch strokes and dashed lines too.
func (b *builder) takeJunctions(connection *d2target.Connection, strokePaint d2scene.Paint) (*d2scene.Node, error) {
	var junctions *d2scene.Node
	for _, target := range [...]bool{false, true} {
		if !connection.CenteredJunction(target) {
			continue
		}
		end, at := &connection.SrcArrow, connection.Route[0]
		if target {
			end, at = &connection.DstArrow, connection.Route[len(connection.Route)-1]
		}
		arrow := *end
		*end = d2target.NoArrowhead
		if connection.StrokeWidth <= 0 {
			continue
		}
		radius := arrow.JunctionRadius(connection.StrokeWidth)
		dot := d2scene.Ellipse{Center: d2scene.Point{X: at.X, Y: at.Y}, Fill: strokePaint}
		if arrow == d2target.CircleArrowhead {
			background, err := b.paint(d2target.BG_COLOR, connection.ID)
			if err != nil {
				return nil, err
			}
			dot.Fill = background
			dot.Stroke = &d2scene.Stroke{Paint: strokePaint, Width: connection.StrokeWidth}
			radius -= connection.StrokeWidth / 2
		}
		dot.RadiusX, dot.RadiusY = radius, radius
		if junctions == nil {
			junctions = d2scene.NewNode(nil)
			junctions.ID = connection.ID + ":junctions"
		}
		junctions.Children = append(junctions.Children, d2scene.NewNode(dot))
	}
	return junctions, nil
}

// The shaft and markers all sample the same gradient in connection space.
// Express it in each primitive's local coordinates, including rotated markers
// and the extra transforms inside multipart arrowheads.
func applyConnectionGradient(node *d2scene.Node, transform d2scene.Matrix) error {
	if node == nil {
		return nil
	}
	inverse, err := node.Transform.Inverse()
	if err != nil {
		return err
	}
	transform = inverse.Mul(transform)
	paint := func(p d2scene.Paint) d2scene.Paint { return gradientInSpace(p, transform) }
	var stroke *d2scene.Stroke
	switch p := node.Primitive.(type) {
	case d2scene.Path:
		p.Fill = paint(p.Fill)
		stroke = p.Stroke
		node.Primitive = p
	case d2scene.Ellipse:
		p.Fill = paint(p.Fill)
		stroke = p.Stroke
		node.Primitive = p
	}
	if stroke != nil {
		stroke.Paint = paint(stroke.Paint)
	}
	for _, child := range node.Children {
		if err := applyConnectionGradient(child, transform); err != nil {
			return err
		}
	}
	return nil
}

func crowsFootCover(arrow d2target.Arrowhead, strokeWidth float64, sketch bool) float64 {
	if sketch {
		return d2sketch.SketchCrowsFootCover(arrow, strokeWidth)
	}
	return arrow.CrowsFootCover(strokeWidth)
}

func undashedStroke(stroke *d2scene.Stroke) *d2scene.Stroke {
	solid := *stroke
	solid.Dashes = nil
	solid.DashOffset = 0
	return &solid
}

func scenePathFromCommands(commands []d2target.ConnectionPathCommand, stroke *d2scene.Stroke) (d2scene.Path, []connectionPathSegment, error) {
	var path d2scene.Path
	path.Stroke = stroke
	var current d2scene.Point
	segments := make([]connectionPathSegment, 0, len(commands))
	for _, command := range commands {
		end := d2scene.Point{X: command.End.X, Y: command.End.Y}
		switch command.Kind {
		case 'M':
			current = end
			path.Commands = append(path.Commands, d2scene.MoveTo(end.X, end.Y))
		case 'L':
			op := d2scene.LineTo(end.X, end.Y)
			segments = append(segments, connectionPathSegment{kind: connectionPathLine, start: current, command: op})
			path.Commands = append(path.Commands, op)
			current = end
		case 'C', 'S':
			kind := connectionPathCubic
			if command.Kind == 'S' {
				kind = connectionPathSmoothCubic
			}
			op := d2scene.CubicTo(command.Control1.X, command.Control1.Y, command.Control2.X, command.Control2.Y, end.X, end.Y)
			segments = append(segments, connectionPathSegment{kind: kind, start: current, command: op})
			path.Commands = append(path.Commands, op)
			current = end
		default:
			return d2scene.Path{}, nil, fmt.Errorf("unexpected connection path command %q", command.Kind)
		}
	}
	if len(path.Commands) == 0 || path.Commands[0].Kind != d2scene.MoveCommand {
		return d2scene.Path{}, nil, fmt.Errorf("trimmed connection path is empty")
	}
	return path, segments, nil
}

func animatedConnectionPathNode(id string, path d2scene.Path, track *d2scene.Track, crossingMask *d2scene.Mask) *d2scene.Node {
	node := d2scene.NewNode(path)
	node.ID = id
	node.Mask = crossingMask
	if track != nil {
		node.Animations = []d2scene.Track{*track}
	}
	return node
}

func validateAnimatedConnection(object string, connection d2target.Connection) error {
	strokeDash := connection.StrokeDash
	if strokeDash == 0 {
		strokeDash = 5
	}
	if err := validateDash(object, strokeDash, connection.StrokeWidth); err != nil {
		return err
	}
	if connection.StrokeWidth == 0 {
		return nil
	}
	if _, _, err := animatedConnectionTiming(connection); err != nil {
		return invalidField(object, "strokeDash", connection.StrokeDash, err.Error())
	}
	return nil
}

const dashPeriodsPerCycle = 10

func animatedConnectionTiming(connection d2target.Connection) (float64, time.Duration, error) {
	strokeDash := connection.StrokeDash
	if strokeDash == 0 {
		strokeDash = 5
	}
	dashSize, gapSize := svg.GetStrokeDashAttributes(connection.StrokeWidth, strokeDash)
	period := dashSize + gapSize
	if !finite(period) || period < 0 {
		return 0, 0, fmt.Errorf("must produce a finite non-negative dash period")
	}
	direction := -float64(dashPeriodsPerCycle)
	if connection.SrcArrow != d2target.NoArrowhead && connection.DstArrow == d2target.NoArrowhead {
		direction = dashPeriodsPerCycle
	}
	baseOffset := direction * period
	if !finite(baseOffset) {
		return 0, 0, fmt.Errorf("must produce a finite dash offset")
	}
	durationNanoseconds := gapSize * .5 * float64(time.Second)
	if !finite(durationNanoseconds) || durationNanoseconds < 1 || durationNanoseconds > float64(math.MaxInt64) {
		return 0, 0, fmt.Errorf("must produce an animation duration within [1ns,%s]", time.Duration(math.MaxInt64))
	}
	duration := time.Duration(durationNanoseconds)
	if duration <= 0 {
		return 0, 0, fmt.Errorf("must produce a positive animation duration")
	}
	return baseOffset, duration, nil
}

func animatedConnectionTrack(baseOffset float64, duration time.Duration, reverse bool) d2scene.Track {
	start, end := 0.0, baseOffset
	if reverse {
		start, end = end, start
	}
	return d2scene.Track{
		Property: d2scene.AnimateStrokeDashOffset,
		Duration: duration,
		Repeat:   true,
		Keyframes: []d2scene.Keyframe{
			{Offset: 0, Value: d2scene.NumberValue(start), Easing: d2scene.Easing{Kind: d2scene.EaseLinear}},
			{Offset: 1, Value: d2scene.NumberValue(end)},
		},
	}
}

// splitAnimatedConnectionPath is the typed equivalent of svg.SplitPath at
// 50%. That svg helper intentionally uses endpoint chord lengths, always
// bisects a C command at t=.5, and does not bisect an S command. Retaining the
// C/S provenance here is therefore required even though both serialize into a
// d2scene cubic command.
func (b *builder) splitAnimatedConnectionPath(path d2scene.Path, segments []connectionPathSegment) (d2scene.Path, d2scene.Path, error) {
	if len(path.Commands) == 0 || path.Commands[0].Kind != d2scene.MoveCommand || len(path.Commands) != len(segments)+1 {
		return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("invalid typed connection path")
	}
	totalLength := 0.0
	lengths := make([]float64, len(segments))
	for i, segment := range segments {
		if err := b.ctx.Err(); err != nil {
			return d2scene.Path{}, d2scene.Path{}, err
		}
		end, err := connectionSegmentEndpoint(segment.command)
		if err != nil {
			return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("segment %d: %w", i, err)
		}
		length := math.Hypot(end.X-segment.start.X, end.Y-segment.start.Y)
		if !finite(length) {
			return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("segment %d has non-finite chord length", i)
		}
		lengths[i] = length
		totalLength += length
		if !finite(totalLength) {
			return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("cumulative chord length is non-finite")
		}
	}
	if totalLength <= 0 {
		return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("path has zero painted length")
	}

	first := d2scene.Path{FillRule: path.FillRule, Fill: path.Fill, Stroke: path.Stroke}
	second := d2scene.Path{FillRule: path.FillRule, Fill: path.Fill, Stroke: path.Stroke}
	first.Commands = append(first.Commands, path.Commands[0])
	halfLength := totalLength * .5
	cumulative := 0.0
	pastHalf := false
	for i, segment := range segments {
		if err := b.ctx.Err(); err != nil {
			return d2scene.Path{}, d2scene.Path{}, err
		}
		length := lengths[i]
		cumulative += length
		if pastHalf {
			second.Commands = append(second.Commands, segment.command)
			continue
		}
		if cumulative < halfLength {
			first.Commands = append(first.Commands, segment.command)
			continue
		}

		end, err := connectionSegmentEndpoint(segment.command)
		if err != nil {
			return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("segment %d: %w", i, err)
		}
		switch segment.kind {
		case connectionPathLine:
			if length == 0 {
				return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("line split has zero chord length")
			}
			t := (halfLength - cumulative + length) / length
			if !finite(t) || t < 0 || t > 1 {
				return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("line split parameter %v is outside [0,1]", t)
			}
			split := d2scene.Point{
				X: segment.start.X + (end.X-segment.start.X)*t,
				Y: segment.start.Y + (end.Y-segment.start.Y)*t,
			}
			first.Commands = append(first.Commands, d2scene.LineTo(split.X, split.Y))
			second.Commands = append(second.Commands, d2scene.MoveTo(split.X, split.Y), d2scene.LineTo(end.X, end.Y))
		case connectionPathCubic:
			if segment.command.Kind != d2scene.CubicCommand {
				return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("C provenance has non-cubic command")
			}
			p1 := geo.Point{X: segment.start.X, Y: segment.start.Y}
			p2 := geo.Point{X: segment.command.P1.X, Y: segment.command.P1.Y}
			p3 := geo.Point{X: segment.command.P2.X, Y: segment.command.P2.Y}
			p4 := geo.Point{X: end.X, Y: end.Y}
			_, q2, q3, q4 := svg.BezierCurveSegment(&p1, &p2, &p3, &p4, 0, .5)
			first.Commands = append(first.Commands, d2scene.CubicTo(q2.X, q2.Y, q3.X, q3.Y, q4.X, q4.Y))
			q1, q2, q3, q4 := svg.BezierCurveSegment(&p1, &p2, &p3, &p4, .5, 1)
			second.Commands = append(second.Commands,
				d2scene.MoveTo(q1.X, q1.Y),
				d2scene.CubicTo(q2.X, q2.Y, q3.X, q3.Y, q4.X, q4.Y),
			)
		case connectionPathSmoothCubic:
			// svg.SplitPath keeps the complete S command in the first path
			// and starts the second path at its endpoint.
			first.Commands = append(first.Commands, segment.command)
			second.Commands = append(second.Commands, d2scene.MoveTo(end.X, end.Y))
		default:
			return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("segment %d has unknown provenance %d", i, segment.kind)
		}
		pastHalf = true
	}
	if !pastHalf || len(second.Commands) == 0 {
		return d2scene.Path{}, d2scene.Path{}, fmt.Errorf("path did not cross its halfway point")
	}
	return first, second, nil
}

func connectionSegmentEndpoint(command d2scene.PathCommand) (d2scene.Point, error) {
	switch command.Kind {
	case d2scene.LineCommand:
		return command.P1, nil
	case d2scene.CubicCommand:
		return command.P3, nil
	default:
		return d2scene.Point{}, fmt.Errorf("unsupported path command %d", command.Kind)
	}
}

// Retain the original command kind for the bidirectional animation split.
func connectionPath(connection d2target.Connection, srcAdjustment, dstAdjustment *geo.Point) (d2scene.Path, []connectionPathSegment, d2scene.Point, d2scene.Point, error) {
	var path d2scene.Path
	var start, current d2scene.Point
	segments := make([]connectionPathSegment, 0, len(connection.Route))
	for command := range connection.PathCommands(srcAdjustment, dstAdjustment) {
		end := d2scene.Point{X: command.End.X, Y: command.End.Y}
		var kind connectionPathProvenance
		var op d2scene.PathCommand
		switch command.Kind {
		case 'M':
			start, current = end, end
			path.Commands = append(path.Commands, d2scene.MoveTo(end.X, end.Y))
			continue
		case 'L':
			kind = connectionPathLine
			op = d2scene.LineTo(end.X, end.Y)
		case 'C', 'S':
			kind = connectionPathCubic
			if command.Kind == 'S' {
				kind = connectionPathSmoothCubic
			}
			op = d2scene.CubicTo(command.Control1.X, command.Control1.Y, command.Control2.X, command.Control2.Y, end.X, end.Y)
		default:
			return d2scene.Path{}, nil, start, current, fmt.Errorf("unexpected connection path command %q", command.Kind)
		}
		segments = append(segments, connectionPathSegment{kind: kind, start: current, command: op})
		path.Commands = append(path.Commands, op)
		current = end
	}
	return path, segments, start, current, nil
}

// arrowPoint is an arrowhead outline vertex as a linear combination of the
// arrowhead's width, height and stroke width: (xw*w + xs*s, yh*h + ys*s).
type arrowPoint struct{ xw, xs, yh, ys float64 }

// arrowOutlines holds the source and target outlines of the arrowheads whose
// geometry is a polygon or polyline.
var arrowOutlines = [...]struct {
	arrowhead      d2target.Arrowhead
	source, target []arrowPoint
}{
	{d2target.ArrowArrowhead,
		[]arrowPoint{{0, 0, .5, 0}, {1, 0, 0, 0}, {.75, 0, .5, 0}, {1, 0, 1, 0}},
		[]arrowPoint{{0, 0, 0, 0}, {1, 0, .5, 0}, {0, 0, 1, 0}, {.25, 0, .5, 0}},
	},
	{d2target.TriangleArrowhead,
		[]arrowPoint{{1, 0, 0, 0}, {0, 0, .5, 0}, {1, 0, 1, 0}},
		[]arrowPoint{{0, 0, 0, 0}, {1, 0, .5, 0}, {0, 0, 1, 0}},
	},
	// Outlined arrowheads keep their stroke inside the arrowhead box.
	{d2target.UnfilledTriangleArrowhead,
		[]arrowPoint{{1, -.5, 0, .5}, {0, .5, .5, 0}, {1, -.5, 1, -.5}},
		[]arrowPoint{{0, .5, 0, .5}, {1, -.5, .5, 0}, {0, .5, 1, -.5}},
	},
	{d2target.LineArrowhead,
		[]arrowPoint{{1, -.5, 0, .5}, {0, .5, .5, 0}, {1, -.5, 1, -.5}},
		[]arrowPoint{{0, .5, 0, .5}, {1, -.5, .5, 0}, {0, .5, 1, -.5}},
	},
	// Filled diamonds use the full height; inset outline geometry belongs only
	// to the unfilled diamond.
	{d2target.FilledDiamondArrowhead,
		[]arrowPoint{{0, 0, .5, 0}, {.5, 0, 0, 0}, {1, 0, .5, 0}, {.5, 0, 1, 0}},
		[]arrowPoint{{0, 0, .5, 0}, {.5, 0, 0, 0}, {1, 0, .5, 0}, {.5, 0, 1, 0}},
	},
	{d2target.DiamondArrowhead,
		[]arrowPoint{{.125, 0, .5, 0}, {.6, 0, .125, 0}, {1.1, 0, .5, 0}, {.6, 0, .875, 0}},
		[]arrowPoint{{0, 0, .5, 0}, {.5, 0, .125, 0}, {1, 0, .5, 0}, {.5, 0, .9, 0}},
	},
	{d2target.FilledBoxArrowhead,
		[]arrowPoint{{0, 0, 0, 0}, {0, 0, 1, 0}, {1, 0, 1, 0}, {1, 0, 0, 0}},
		[]arrowPoint{{0, 0, 0, 0}, {0, 0, 1, 0}, {1, 0, 1, 0}, {1, 0, 0, 0}},
	},
	{d2target.BoxArrowhead,
		[]arrowPoint{{0, .5, 0, .5}, {0, .5, 1, -.5}, {1, -.5, 1, -.5}, {1, -.5, 0, .5}},
		[]arrowPoint{{0, .5, 0, .5}, {0, .5, 1, -.5}, {1, -.5, 1, -.5}, {1, -.5, 0, .5}},
	},
	// The cross is drawn unrotated around the arrowhead center and its
	// stem runs from that center to the endpoint.
	{d2target.CrossArrowhead,
		[]arrowPoint{{.5, 0, .5, 0}, {0, 0, .5, 0}},
		[]arrowPoint{{.5, 0, .5, 0}, {1, 0, .5, 0}},
	},
}

// hollowArrowhead reports whether the arrowhead outlines an area that the
// connection's own stroke would otherwise run through. Keep it in step with
// the SVG renderer.
func hollowArrowhead(arrowhead d2target.Arrowhead) bool {
	switch arrowhead {
	case d2target.UnfilledTriangleArrowhead, d2target.DiamondArrowhead, d2target.CircleArrowhead,
		d2target.BoxArrowhead, d2target.CfOne, d2target.CfMany:
		return true
	}
	return false
}

// hollowArrowheadsMask is a mask for one connection's route and arrowheads.
// It keeps the route out of the connection's own hollow arrowheads and leaves
// every other object alone. It is nil without such an arrowhead. Each hole is
// the arrowhead's own outline: black inside, with a white stroke that leaves
// the outline itself at full width.
func (b *builder) hollowArrowheadsMask(connection d2target.Connection, start, end d2scene.Point) (*d2scene.Mask, error) {
	if b.options.Sketch || !hollowArrowhead(connection.SrcArrow) && !hollowArrowhead(connection.DstArrow) {
		return nil, nil
	}
	black := d2scene.SolidPaint{Color: color.NRGBA{A: 0xff}}
	white := d2scene.SolidPaint{Color: color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}}
	cut := func(node *d2scene.Node) {
		switch outline := node.Primitive.(type) {
		case d2scene.Path:
			outline.Fill = black
			node.Primitive = outline
		case d2scene.Ellipse:
			outline.Fill = black
			node.Primitive = outline
		}
	}
	last := len(connection.Route) - 1
	reach := connection.StrokeWidth
	var holes []*d2scene.Node
	for _, side := range []struct {
		arrowhead d2target.Arrowhead
		target    bool
		endpoint  d2scene.Point
		tangent   geo.Vector
	}{
		{connection.SrcArrow, false, start, connection.Route[0].VectorTo(connection.Route[1])},
		{connection.DstArrow, true, end, connection.Route[last-1].VectorTo(connection.Route[last])},
	} {
		if !hollowArrowhead(side.arrowhead) {
			continue
		}
		hole, err := b.arrowhead(connection, side.arrowhead, side.target, side.endpoint, side.tangent, white)
		if err != nil {
			return nil, err
		}
		hole.ID += ":mask-hole"
		cut(hole)
		// Only the crow's foot circle is hollow, not its other marks.
		var outlines []*d2scene.Node
		for _, child := range hole.Children {
			if _, ok := child.Primitive.(d2scene.Ellipse); ok {
				cut(child)
				outlines = append(outlines, child)
			}
		}
		hole.Children = outlines
		holes = append(holes, hole)
		width, height := side.arrowhead.Dimensions(connection.StrokeWidth)
		reach = max(reach, math.Hypot(width, height))
	}
	// Nothing outside a mask's base is painted. Cover the route and its
	// arrowheads at any angle, with room for the stroke.
	reach = math.Ceil(reach + connection.StrokeWidth)
	tl, br := *connection.Route[0], *connection.Route[0]
	for _, p := range connection.Route {
		tl.X, tl.Y = min(tl.X, p.X), min(tl.Y, p.Y)
		br.X, br.Y = max(br.X, p.X), max(br.Y, p.Y)
	}
	root := d2scene.NewNode(nil)
	root.ID = connection.ID + ":hollow-arrowhead-mask"
	root.Children = append(root.Children, d2scene.NewNode(d2scene.Rect{
		Box:  d2scene.Box{X: math.Floor(tl.X - reach), Y: math.Floor(tl.Y - reach), Width: math.Ceil(br.X-tl.X+2*reach) + 1, Height: math.Ceil(br.Y-tl.Y+2*reach) + 1},
		Fill: white,
	}))
	root.Children = append(root.Children, holes...)
	return &d2scene.Mask{Type: d2scene.MaskLuminance, Root: root, Transform: d2scene.Identity()}, nil
}

func arrowOutline(arrowhead d2target.Arrowhead, target bool) []arrowPoint {
	for _, o := range arrowOutlines {
		if o.arrowhead == arrowhead {
			if target {
				return o.target
			}
			return o.source
		}
	}
	return nil
}

var crossArrowOutline = []arrowPoint{
	{0, 0, .5, .125}, {.5, -.125, .5, .125}, {.5, -.125, 1, 0}, {.5, .125, 1, 0},
	{.5, .125, .5, .125}, {1, 0, .5, .125}, {1, 0, .5, -.125}, {.5, .125, .5, -.125},
	{.5, .125, 0, 0}, {.5, -.125, 0, 0}, {.5, -.125, .5, -.125}, {0, 0, .5, -.125},
}

func (b *builder) arrowhead(connection d2target.Connection, arrowhead d2target.Arrowhead, target bool, endpoint d2scene.Point, tangent geo.Vector, strokePaint d2scene.Paint) (*d2scene.Node, error) {
	if tangent.Length() == 0 {
		return nil, fmt.Errorf("scene: connection %q has zero-length arrowhead tangent", connection.ID)
	}
	if b.options.Sketch {
		return b.sketchArrowhead(connection, arrowhead, target, endpoint, tangent)
	}
	strokeWidth := connection.StrokeWidth
	width, height := arrowhead.Dimensions(strokeWidth)
	refX := 1.5 * strokeWidth
	if target {
		refX = width - 1.5*strokeWidth
	}
	background, err := b.paint(d2target.BG_COLOR, fmt.Sprintf("connection %q arrowhead background", connection.ID))
	if err != nil {
		return nil, err
	}
	// A hollow arrowhead shows what is behind it. The connection's own mask
	// keeps its stroke out of the outline.
	hollowFill := background
	if hollowArrowhead(arrowhead) {
		hollowFill = nil
	}
	endpointName := "src"
	if target {
		endpointName = "dst"
	}
	arrowID := fmt.Sprintf("%s:%s-arrowhead", connection.ID, endpointName)
	var primitive d2scene.Primitive
	var children []*d2scene.Node
	var clip *d2scene.Clip
	// path joins points with lines; a closed path is filled with the stroke paint.
	path := func(closed bool, points ...d2scene.Point) d2scene.Path {
		commands := []d2scene.PathCommand{d2scene.MoveTo(points[0].X, points[0].Y)}
		for _, point := range points[1:] {
			commands = append(commands, d2scene.LineTo(point.X, point.Y))
		}
		if !closed {
			return d2scene.Path{Commands: commands}
		}
		return d2scene.Path{Commands: append(commands, d2scene.ClosePath()), Fill: strokePaint}
	}
	outline := func(table []arrowPoint) []d2scene.Point {
		points := make([]d2scene.Point, len(table))
		for i, p := range table {
			points[i] = d2scene.Point{X: p.xw*width + p.xs*strokeWidth, Y: p.yh*height + p.ys*strokeWidth}
		}
		return points
	}
	points := outline(arrowOutline(arrowhead, target))
	outlineStroke := func() *d2scene.Stroke {
		return &d2scene.Stroke{Paint: strokePaint, Width: strokeWidth, Cap: d2scene.CapButt, Join: d2scene.JoinMiter, MiterLimit: 4}
	}
	child := func(suffix string, childPrimitive d2scene.Primitive, transform d2scene.Matrix) *d2scene.Node {
		node := d2scene.NewNode(childPrimitive)
		node.ID = arrowID + ":" + suffix
		node.Transform = transform
		return node
	}
	switch arrowhead {
	case d2target.ArrowArrowhead, d2target.TriangleArrowhead, d2target.FilledDiamondArrowhead, d2target.FilledBoxArrowhead:
		primitive = path(true, points...)
	case d2target.UnfilledTriangleArrowhead, d2target.DiamondArrowhead:
		p := path(true, points...)
		p.Fill = hollowFill
		p.Stroke = &d2scene.Stroke{Paint: strokePaint, Width: strokeWidth, Join: d2scene.JoinRound}
		if arrowhead == d2target.DiamondArrowhead {
			if target {
				refX = width - .6*strokeWidth
			} else {
				refX = width/8 + .6*strokeWidth
			}
		}
		primitive = p
	case d2target.LineArrowhead:
		p := path(false, points...)
		p.Stroke = outlineStroke()
		primitive = p
	case d2target.BoxArrowhead:
		p := path(true, points...)
		p.Fill = hollowFill
		p.Stroke = outlineStroke()
		primitive = p
	case d2target.FilledCircleArrowhead, d2target.CircleArrowhead:
		radius := width / 2
		centerX := radius - strokeWidth/2
		if target {
			centerX = radius + strokeWidth/2
		}
		ellipse := d2scene.Ellipse{Center: d2scene.Point{X: centerX, Y: radius}, RadiusX: radius - strokeWidth/2, RadiusY: radius - strokeWidth/2, Fill: strokePaint}
		if arrowhead == d2target.CircleArrowhead {
			ellipse.RadiusX = radius - strokeWidth
			ellipse.RadiusY = radius - strokeWidth
			ellipse.Fill = hollowFill
			ellipse.Stroke = &d2scene.Stroke{Paint: strokePaint, Width: strokeWidth, Join: d2scene.JoinRound}
		}
		primitive = ellipse
	case d2target.CrossArrowhead:
		cross := path(true, outline(crossArrowOutline)...)
		cross.Fill = background
		cross.Stroke = outlineStroke()
		origin := d2scene.Point{X: width / 2, Y: height / 2}
		rotatedOrigin := d2scene.Rotate(math.Pi / 4).Point(origin)
		crossTransform := d2scene.Translate(-rotatedOrigin.X+width/2, -rotatedOrigin.Y+height/2).Mul(d2scene.Rotate(math.Pi / 4))
		stem := path(false, points...)
		stem.Fill = background
		stem.Stroke = outlineStroke()
		children = append(children, child("cross", cross, crossTransform), child("stem", stem, d2scene.Identity()))
	case d2target.CfOne, d2target.CfMany, d2target.CfOneRequired, d2target.CfManyRequired:
		// The marks extend past the tip to set the angle of the claws.
		// Match the SVG marker viewport in local coordinates, before the
		// arrowhead is rotated and placed at either end of the connection.
		clip = boxClip(d2scene.Box{Width: width, Height: height})
		offset := 3 + strokeWidth*1.8
		internalTransform := d2scene.Identity()
		if !target {
			internalTransform = d2scene.Scale(-1, -1).Mul(d2scene.Translate(-width, -height))
		}

		if arrowhead == d2target.CfOneRequired || arrowhead == d2target.CfManyRequired {
			modifier := path(false, d2scene.Point{X: offset}, d2scene.Point{X: offset, Y: height})
			modifier.Fill = background
			modifier.Stroke = outlineStroke()
			children = append(children, child("modifier", modifier, internalTransform))
		} else {
			modifier := d2scene.Ellipse{
				Center:  d2scene.Point{X: offset/2 + 2, Y: height / 2},
				RadiusX: offset / 2,
				RadiusY: offset / 2,
				Fill:    hollowFill,
				Stroke:  outlineStroke(),
			}
			children = append(children, child("modifier", modifier, internalTransform))
		}

		var marks d2scene.Path
		if arrowhead == d2target.CfMany || arrowhead == d2target.CfManyRequired {
			marks = d2scene.Path{Commands: []d2scene.PathCommand{
				d2scene.MoveTo(width-3, height/2), d2scene.LineTo(width+offset, height/2),
				d2scene.MoveTo(offset+3, height/2), d2scene.LineTo(width+offset, 0),
				d2scene.MoveTo(offset+3, height/2), d2scene.LineTo(width+offset, height),
			}}
		} else {
			marks = d2scene.Path{Commands: []d2scene.PathCommand{
				d2scene.MoveTo(width-3, height/2), d2scene.LineTo(width+offset, height/2),
				d2scene.MoveTo(offset*2, 0), d2scene.LineTo(offset*2, height),
			}}
		}
		marks.Fill = background
		marks.Stroke = outlineStroke()
		children = append(children, child("marks", marks, internalTransform))
	default:
		return nil, unsupported(fmt.Sprintf("connection %q", connection.ID), "arrowhead "+string(arrowhead))
	}
	angle := math.Atan2(tangent[1], tangent[0])
	node := d2scene.NewNode(primitive)
	node.ID = arrowID
	node.Children = children
	node.Clip = clip
	node.Transform = d2scene.Translate(endpoint.X, endpoint.Y).Mul(d2scene.Rotate(angle)).Mul(d2scene.Translate(-refX, -height/2))
	return node, nil
}
