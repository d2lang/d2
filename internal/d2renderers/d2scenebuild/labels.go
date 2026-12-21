package d2scenebuild

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"github.com/d2lang/d2/internal/d2renderers/svgtheme"

	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/internal/d2renderers/codestyle"
	"github.com/d2lang/d2/internal/d2renderers/d2scene"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// buildConnectionMask creates one diagram-wide label mask. A label belonging
// to one object can cover an unrelated connection beneath it.
func (b *builder) buildConnectionMask(viewBox d2scene.Box) (*d2scene.Mask, error) {
	black := d2scene.SolidPaint{Color: color.NRGBA{A: 0xff}}
	white := d2scene.SolidPaint{Color: color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}}
	holes := make([]*d2scene.Node, 0)

	for _, targetShape := range b.diagram.Shapes {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		position := label.FromString(targetShape.LabelPosition)
		if targetShape.Label == "" || !position.IsBorder() || targetShape.HasSequenceFrameTitle() {
			continue
		}
		// Class and table shapes do not participate in the ordinary border-label
		// mask stage.
		if targetShape.Type == d2target.ShapeClass || targetShape.Type == d2target.ShapeSQLTable {
			continue
		}
		box, topLeft := shapeLabelPlacement(targetShape)
		holeBox, ok := borderLabelMaskBox(position, topLeft, targetShape.LabelWidth, targetShape.LabelHeight, box, targetShape.StrokeWidth)
		if !ok || holeBox.Width <= 0 || holeBox.Height <= 0 {
			continue
		}
		hole := d2scene.NewNode(d2scene.Rect{Box: holeBox, Fill: black})
		hole.ID = targetShape.ID + ":border-label-mask-hole"
		holes = append(holes, b.placeMotionNode(hole, nil, &targetShape))
	}

	paintVisible := svgtheme.PaintVisibleIn(b.theme)
	for _, connection := range b.diagram.Connections {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		maskCaption := connection.LabelMasksStroke(paintVisible)
		if connection.Opacity == 0 || !maskCaption && !connection.HasStaticIcon() {
			continue
		}
		var holeBox d2scene.Box
		position := connection.IconPosition
		if maskCaption {
			topLeft := connection.GetLabelTopLeft()
			if topLeft == nil {
				return nil, invalidField(fmt.Sprintf("connection %q", connection.ID), "labelPosition", connection.LabelPosition, "does not resolve on the route")
			}
			x := math.Round(topLeft.X) - 2
			y := math.Round(topLeft.Y)
			width := connection.LabelWidth + 4
			height := connection.LabelHeight
			if connection.FillOpacity > 0 && connection.FillOpacity < 1 {
				x -= 2
				width += 4
				y -= 1
				height += 2
			}
			if connection.HasStaticIcon() {
				iconSize := connection.IconSize()
				x -= float64(d2target.CONNECTION_ICON_LABEL_GAP + iconSize)
				width += d2target.CONNECTION_ICON_LABEL_GAP + iconSize
				if connection.IconLabel != "" && iconSize > height {
					y -= float64(iconSize-height) / 2
					height = iconSize
				}
			}
			holeBox = d2scene.Box{
				X: x, Y: y,
				Width: float64(width), Height: float64(height),
			}
			position = connection.LabelPosition
		} else {
			topLeft := connection.GetIconPosition()
			if topLeft == nil {
				return nil, invalidField(fmt.Sprintf("connection %q", connection.ID), "iconPosition", connection.IconPosition, "does not resolve on the route")
			}
			holeBox = d2scene.Box{
				X: topLeft.X - 2, Y: topLeft.Y,
				Width: float64(connection.IconSize() + 4), Height: float64(connection.IconSize()),
			}
		}
		hole := d2scene.NewNode(d2scene.Rect{
			Box:  holeBox,
			Fill: black,
		})
		hole.ID = connection.ID + ":label-mask-hole"
		if !label.FromString(position).IsOnEdge() {
			hole.Opacity *= .75
		}
		if p := connection.MotionLabel; p != nil {
			hole.Opacity *= p.Opacity
		}
		holes = append(holes, hole)
	}

	if len(holes) == 0 {
		return nil, nil
	}
	root := d2scene.NewNode(nil)
	root.ID = "connection-label-mask"
	base := d2scene.NewNode(d2scene.Rect{Box: viewBox, Fill: white})
	base.ID = "connection-label-mask:base"
	root.Children = append(root.Children, base)
	root.Children = append(root.Children, holes...)
	return &d2scene.Mask{Type: d2scene.MaskLuminance, Root: root, Transform: d2scene.Identity()}, nil
}

// These openings affect only the individual connection stroke.
func connectionStrokeMask(viewBox d2scene.Box, gaps []d2target.ConnectionGap, labelGaps []d2target.SequenceLabelGap) *d2scene.Mask {
	if len(gaps) == 0 && len(labelGaps) == 0 {
		return nil
	}
	root := d2scene.NewNode(nil)
	root.Children = append(root.Children, d2scene.NewNode(d2scene.Rect{
		Box: viewBox, Fill: d2scene.SolidPaint{Color: color.NRGBA{R: 255, G: 255, B: 255, A: 255}},
	}))
	for _, gap := range gaps {
		root.Children = append(root.Children, d2scene.NewNode(d2scene.Ellipse{
			Center:  d2scene.Point{X: gap.Center.X, Y: gap.Center.Y},
			RadiusX: gap.Radius, RadiusY: gap.Radius,
			Fill: d2scene.SolidPaint{Color: color.NRGBA{A: 255}},
		}))
	}
	for _, gap := range labelGaps {
		hole := d2scene.NewNode(d2scene.Rect{
			Box:  d2scene.Box{X: gap.TopLeft.X, Y: gap.TopLeft.Y, Width: gap.Width, Height: gap.Height},
			Fill: d2scene.SolidPaint{Color: color.NRGBA{A: 255}},
		})
		hole.Opacity = gap.Opacity
		root.Children = append(root.Children, hole)
	}
	return &d2scene.Mask{Type: d2scene.MaskLuminance, Root: root, Transform: d2scene.Identity()}
}

func borderLabelMaskBox(position label.Position, topLeft *geo.Point, labelWidth, labelHeight int, shapeBox *geo.Box, strokeWidth float64) (d2scene.Box, bool) {
	var box d2scene.Box
	switch position {
	case label.BorderTopLeft, label.BorderTopCenter, label.BorderTopRight:
		box = d2scene.Box{
			X: topLeft.X - 2, Y: shapeBox.TopLeft.Y - strokeWidth/2,
			Width: float64(labelWidth + 4), Height: strokeWidth,
		}
	case label.BorderBottomLeft, label.BorderBottomCenter, label.BorderBottomRight:
		box = d2scene.Box{
			X: topLeft.X - 2, Y: shapeBox.TopLeft.Y + shapeBox.Height - strokeWidth/2,
			Width: float64(labelWidth + 4), Height: strokeWidth,
		}
	case label.BorderLeftTop, label.BorderLeftMiddle, label.BorderLeftBottom:
		box = d2scene.Box{
			X: shapeBox.TopLeft.X - strokeWidth/2, Y: topLeft.Y - 2,
			Width: strokeWidth, Height: float64(labelHeight + 4),
		}
	case label.BorderRightTop, label.BorderRightMiddle, label.BorderRightBottom:
		box = d2scene.Box{
			X: shapeBox.TopLeft.X + shapeBox.Width - strokeWidth/2, Y: topLeft.Y - 2,
			Width: strokeWidth, Height: float64(labelHeight + 4),
		}
	default:
		return d2scene.Box{}, false
	}
	return box, true
}

func shapeInsideLabelBox(geometry shape.Shape, targetShape d2target.Shape, position label.Position) *geo.Box {
	return targetShape.InsideLabelBox(geometry, position)
}

// shapeLabelBox is the box a shape label at position is placed against:
// the outer box, grown by a 3D or multiple offset, for outside and border
// labels, and the inside label box otherwise.
func shapeLabelBox(targetShape d2target.Shape, position label.Position) *geo.Box {
	return targetShape.LabelBox(position, targetShape.Geometry())
}

func shapeLabelPlacement(targetShape d2target.Shape) (*geo.Box, *geo.Point) {
	position := label.FromString(targetShape.LabelPosition)
	box := shapeLabelBox(targetShape, position)
	return box, targetShape.LabelTopLeft(position, box)
}

func (b *builder) buildConnectionLabels(connection d2target.Connection) ([]*d2scene.Node, error) {
	nodes := make([]*d2scene.Node, 0, 5)
	if connection.Language == "" {
		connection.Label = connection.VisualCaption()
	}
	if connection.HasLabel() {
		topLeft := connection.GetLabelTopLeft()
		if topLeft == nil {
			return nil, invalidField(fmt.Sprintf("connection %q", connection.ID), "labelPosition", connection.LabelPosition, "does not resolve on the route")
		}
		topLeft = geo.NewPoint(math.Round(topLeft.X), math.Round(topLeft.Y))
		if (connection.Language == "" || connection.Language == "latex" && connection.SequenceRole == "message") && connection.Fill != "" && connection.Opacity != 0 {
			fill, err := b.paint(connection.Fill, fmt.Sprintf("connection %q label fill", connection.ID))
			if err != nil {
				return nil, err
			}
			x, y, width, height := connection.LabelFillBounds(topLeft.X, topLeft.Y)
			rx := d2target.DEFAULT_LABEL_FILL_RADIUS
			if connection.BorderRadius == 0 {
				rx = 0
			}
			background := d2scene.NewNode(d2scene.Rect{
				Box:     d2scene.Box{X: x, Y: y, Width: width, Height: height},
				RadiusX: rx, RadiusY: rx, Fill: fill,
			})
			if connection.FillOpacity > 0 && connection.FillOpacity < 1 {
				background.Opacity = connection.FillOpacity
			}
			background.ID = connection.ID + ":label-fill"
			nodes = append(nodes, background)
		}
		if ordinal := connection.RichNumber(); ordinal != "" && !codestyle.IsMessageLabel(&connection) {
			plain := connection.Text
			plain.Language = ""
			font, err := b.font(plain)
			if err != nil {
				return nil, err
			}
			fill, err := b.paint(connection.GetFontColor(), "sequence number")
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, centeredTextRuns(connection.ID+":number", ordinal, topLeft,
				connection.SequenceNumberWidth-d2target.SequenceNumberGap, connection.LabelHeight, connection.FontSize,
				font, fill, false, nil)...)
			topLeft.X += float64(connection.SequenceNumberWidth)
			connection.LabelWidth -= connection.SequenceNumberWidth
		}
		// Code panels and Markdown position the number in their own layout.
		// Reserve the measured column even if a transparent font hides it.
		var badge *d2target.SequenceBadge
		content := *topLeft
		indent := 0
		if d2target.IsSequenceBadge(connection.SequenceNumberStyle) && !codestyle.IsMessageLabel(&connection) {
			badge = connection.SequenceBadge()
			indent = connection.SequenceNumberWidth
			content.X += float64(indent)
		}
		if connection.Language == "latex" {
			latex, err := b.buildLatexLabelNode(
				fmt.Sprintf("connection %q", connection.ID), connection.ID+":label:0",
				connection.Label, connection.Color, &content, 1,
			)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, latex)
		} else if connection.Language == "markdown" || codestyle.IsMessageLabel(&connection) {
			markdown, err := b.buildConnectionMarkdown(connection, topLeft)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, markdown)
		} else if connection.Language != "" {
			object := fmt.Sprintf("connection %q", connection.ID)
			codeStyle, err := b.activeCodeStyle(object)
			if err != nil {
				return nil, err
			}
			runs, err := b.buildCodeTextRuns(
				object, connection.ID+":code", connection.Text, codeStyle,
				d2scene.Point{X: topLeft.X, Y: topLeft.Y},
			)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, runs...)
		} else {
			if connection.Label != "" {
				// The background covers the entire caption. Center only the
				// authored text and its decorations in the remaining column.
				text := connection.Text
				text.LabelWidth -= indent
				font, err := b.font(text)
				if err != nil {
					return nil, fmt.Errorf("scene: connection %q label: %w", connection.ID, err)
				}
				fontColor := connection.GetFontColor()
				if connection.UsesLinkColor() {
					fontColor = "blue"
				}
				if connection.Link != "" {
					text.Underline = true
					text.UnderlineProgress = nil
				}
				fill, err := b.paint(fontColor, fmt.Sprintf("connection %q label color", connection.ID))
				if err != nil {
					return nil, err
				}
				nodes = append(nodes, centeredTextRuns(
					connection.ID+":label", text.Label, &content,
					text.LabelWidth, text.LabelHeight, text.FontSize,
					font, fill, text.Underline, text.UnderlineProgress,
				)...)
				nodes = appendPlainStrikes(nodes, text, &content, fill)
			}
		}
		if badge != nil {
			number, err := b.buildSequenceBadge(&connection, badge, topLeft.X, topLeft.Y)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, number...)
		}
		if p := connection.MotionLabel; p != nil {
			caption := d2scene.NewNode(nil)
			caption.Opacity, caption.Children = p.Opacity, nodes
			nodes = []*d2scene.Node{caption}
		}
	}

	for _, endpoint := range []struct {
		name  string
		text  *d2target.Text
		isDst bool
	}{
		{name: "src", text: connection.SrcLabel},
		{name: "dst", text: connection.DstLabel, isDst: true},
	} {
		if endpoint.text == nil || endpoint.text.Label == "" {
			continue
		}
		fontSize := endpoint.text.FontSize
		if fontSize <= 0 {
			fontSize = connection.FontSize
		}
		fontText := *endpoint.text
		fontText.FontSize = fontSize
		if fontText.FontFamily == "" {
			fontText.FontFamily = "default"
		}
		font, err := b.font(fontText)
		if err != nil {
			return nil, fmt.Errorf("scene: connection %q %s arrowhead label: %w", connection.ID, endpoint.name, err)
		}
		colorValue := d2target.FG_COLOR
		if endpoint.text.Color != "" {
			colorValue = endpoint.text.Color
		}
		fill, err := b.paint(colorValue, fmt.Sprintf("connection %q %s arrowhead label color", connection.ID, endpoint.name))
		if err != nil {
			return nil, err
		}
		topLeft := connection.GetArrowheadLabelPosition(endpoint.isDst)
		var endpointNodes []*d2scene.Node
		if endpoint.text.HasEndpointLabelPill() {
			var pillFill d2scene.Paint
			if endpoint.text.LabelFill != "" && !strings.EqualFold(endpoint.text.LabelFill, "none") && !strings.EqualFold(endpoint.text.LabelFill, "transparent") {
				pillFill, err = b.paint(endpoint.text.LabelFill, fmt.Sprintf("connection %q %s arrowhead label fill", connection.ID, endpoint.name))
				if err != nil {
					return nil, err
				}
			}
			var pillStroke *d2scene.Stroke
			if endpoint.text.LabelStroke != "" && !strings.EqualFold(endpoint.text.LabelStroke, "none") && !strings.EqualFold(endpoint.text.LabelStroke, "transparent") && endpoint.text.LabelStrokeWidth > 0 {
				strokePaint, err := b.paint(endpoint.text.LabelStroke, fmt.Sprintf("connection %q %s arrowhead label stroke", connection.ID, endpoint.name))
				if err != nil {
					return nil, err
				}
				pillStroke = &d2scene.Stroke{
					Paint:      strokePaint,
					Width:      endpoint.text.LabelStrokeWidth,
					Cap:        d2scene.CapButt,
					Join:       d2scene.JoinRound,
					MiterLimit: 4,
				}
			}
			rx := endpoint.text.EndpointLabelPillRadius(fontSize)
			pill := d2scene.NewNode(d2scene.Rect{
				Box:     d2scene.Box{X: topLeft.X, Y: topLeft.Y, Width: float64(endpoint.text.LabelWidth), Height: float64(endpoint.text.LabelHeight)},
				RadiusX: rx,
				RadiusY: rx,
				Fill:    pillFill,
				Stroke:  pillStroke,
			})
			pill.ID = fmt.Sprintf("%s:%s-label-fill", connection.ID, endpoint.name)
			endpointNodes = append(endpointNodes, pill)
		}
		padX, padY := endpoint.text.EndpointLabelPadding()
		textTopLeft := geo.NewPoint(topLeft.X+float64(padX), topLeft.Y+float64(padY))
		endpointNodes = append(endpointNodes, centeredTextRuns(
			fmt.Sprintf("%s:%s-label", connection.ID, endpoint.name), endpoint.text.Label, textTopLeft,
			endpoint.text.LabelWidth-2*padX, endpoint.text.LabelHeight-2*padY, fontSize,
			font, fill, endpoint.text.Underline, nil,
		)...)
		if endpoint.text.LabelOpacity != nil && *endpoint.text.LabelOpacity != 1 {
			group := d2scene.NewNode(nil)
			group.ID = fmt.Sprintf("%s:%s-label-group", connection.ID, endpoint.name)
			group.Opacity = *endpoint.text.LabelOpacity
			group.Children = endpointNodes
			nodes = append(nodes, group)
		} else {
			nodes = append(nodes, endpointNodes...)
		}
	}
	return nodes, nil
}

// A sequence badge has its own face and paint, independent of the caption's
// link, highlighting and decorations. Its stroke stays inside the measured box.
func (b *builder) buildSequenceBadge(c *d2target.Connection, badge *d2target.SequenceBadge, x, y float64) ([]*d2scene.Node, error) {
	fill, err := b.paint(badge.Fill, "sequence badge fill")
	if err != nil {
		return nil, err
	}
	ink, err := b.paint(badge.Ink, "sequence badge text")
	if err != nil {
		return nil, err
	}
	family := "default"
	if strings.EqualFold(c.FontFamily, "mono") {
		family = "mono"
	}
	font, err := b.font(d2target.Text{FontSize: badge.FontSize, FontFamily: family, Bold: true})
	if err != nil {
		return nil, err
	}
	box := d2scene.Box{X: x + badge.X, Y: y + badge.Y, Width: badge.Width, Height: badge.Height}
	var stroke *d2scene.Stroke
	if badge.StrokeWidth > 0 {
		stroke = &d2scene.Stroke{Paint: ink, Width: badge.StrokeWidth, Cap: d2scene.CapButt, Join: d2scene.JoinRound, MiterLimit: 4}
		box.X += stroke.Width / 2
		box.Y += stroke.Width / 2
		box.Width -= stroke.Width
		box.Height -= stroke.Width
	}
	r := box.Height / 2
	background := d2scene.NewNode(d2scene.Rect{Box: box, RadiusX: r, RadiusY: r, Fill: fill, Stroke: stroke})
	background.ID = c.ID + ":number-fill"
	number := d2scene.NewNode(d2scene.TextRun{
		Text: badge.Text, Origin: d2scene.Point{X: box.X + box.Width/2, Y: y + badge.Baseline},
		Font: font, Anchor: d2scene.AnchorMiddle, Fill: ink, Ink: box.Bounds(),
	})
	number.ID = c.ID + ":number:0"
	if badge.TintOpacity > 0 {
		tint := d2scene.NewNode(d2scene.Rect{Box: box, RadiusX: r, RadiusY: r, Fill: ink})
		tint.ID, tint.Opacity = c.ID+":number-tint", badge.TintOpacity
		return []*d2scene.Node{background, tint, number}, nil
	}
	return []*d2scene.Node{background, number}, nil
}

// The scene owns its text runs independently of the sampled render target.
func copyUnderlineProgress(progress *float64) *float64 {
	if progress == nil {
		return nil
	}
	visible := *progress
	return &visible
}

func appendPlainStrikes(nodes []*d2scene.Node, label d2target.Text, topLeft *geo.Point, fill d2scene.Paint) []*d2scene.Node {
	label.MarkdownStrike.PlainRules(topLeft.X, topLeft.Y+float64(label.FontSize), float64(label.LabelWidth), float64(label.FontSize), func(x, y, width, height float64) {
		nodes = append(nodes, d2scene.NewNode(d2scene.Rect{Box: d2scene.Box{X: x, Y: y, Width: width, Height: height}, Fill: fill}))
	})
	return nodes
}

// gradientInSpace gives all the primitives in a label or connection one paint box.
func gradientInSpace(paint d2scene.Paint, transform d2scene.Matrix) d2scene.Paint {
	switch g := paint.(type) {
	case d2scene.LinearGradient:
		g.Units, g.Transform = d2scene.UserSpaceOnUse, transform
		return g
	case d2scene.RadialGradient:
		g.Units, g.Transform = d2scene.UserSpaceOnUse, transform
		return g
	default:
		return paint
	}
}

func labelGradient(paint d2scene.Paint, x, y float64, width, height int) d2scene.Paint {
	if width <= 0 || height <= 0 {
		return paint
	}
	return gradientInSpace(paint, d2scene.Translate(x, y).Mul(d2scene.Scale(float64(width), float64(height))))
}

func normalizeLabelCarriageReturns(text string) string {
	if !strings.ContainsRune(text, '\r') {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", " ")
}

func centeredTextRuns(idPrefix, text string, topLeft *geo.Point, width, height, fontSize int, font d2scene.Font, fill d2scene.Paint, underline bool, progress *float64) []*d2scene.Node {
	lines := strings.Split(normalizeLabelCarriageReturns(text), "\n")
	if len(lines) > 1 {
		fill = labelGradient(fill, topLeft.X, topLeft.Y, width, height)
	}
	lineAdvance := float64(height) / float64(len(lines))
	nodes := make([]*d2scene.Node, 0, len(lines))
	for index, line := range lines {
		lineTop := topLeft.Y + float64(index)*lineAdvance
		run := d2scene.TextRun{
			Text: line,
			Origin: d2scene.Point{
				X: topLeft.X + float64(width)/2,
				Y: topLeft.Y + float64(fontSize) + float64(index)*lineAdvance,
			},
			Anchor:            d2scene.AnchorMiddle,
			Font:              font,
			Fill:              fill,
			Underline:         underline,
			UnderlineProgress: copyUnderlineProgress(progress),
			Ink:               d2scene.NewBounds(topLeft.X, lineTop, topLeft.X+float64(width), lineTop+lineAdvance),
		}
		node := d2scene.NewNode(run)
		node.ID = fmt.Sprintf("%s:%d", idPrefix, index)
		nodes = append(nodes, node)
	}
	return nodes
}
